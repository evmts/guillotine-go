package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"sort"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/tracing"
	"github.com/ethereum/go-ethereum/params"
	"github.com/evmts/guillotine-go/vm"
)

func writeTrace(path string, write func(*json.Encoder) error) (err error) {
	f := os.Stdout
	if path != "-" {
		f, err = os.Create(path)
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, f.Close()) }()
	}
	buf := bufio.NewWriterSize(f, 65536)
	return errors.Join(write(json.NewEncoder(buf)), buf.Flush())
}

type step struct {
	Step   uint64    `json:"step"`
	PC     uint64    `json:"pc"`
	Op     vm.OpCode `json:"op"`
	Name   string    `json:"opName"`
	Gas    uint64    `json:"gas"`
	Cost   uint64    `json:"gasCost"`
	Depth  int       `json:"depth"`
	Stack  []string  `json:"stack"`
	Memory int       `json:"memSize"`
	Refund uint64    `json:"refund"`
	Tier   int       `json:"tier"`
}

func opName(op vm.OpCode, undefined bool) string {
	if undefined && op != vm.CLZ {
		return "INVALID"
	}
	if op == vm.PREVRANDAO {
		return "PREVRANDAO"
	} // All benchmark forks are post-merge.
	return op.String()
}
func (s *simulation) steps(enc *json.Encoder) error {
	e := s.machine()
	defer release(e)
	var n uint64
	var err error
	e.Config.Tracer = &tracing.Hooks{}
	e.Config.OnStep = func(pc, gas, cost uint64, op vm.OpCode, undefined bool, scope *vm.ScopeContext, depth int) {
		if err != nil {
			return
		}
		// The geth gas calculators include these fixed minima in their
		// dynamic charge. The fleet trace reports their static component.
		switch {
		case op == vm.SLOAD:
			cost = params.WarmStorageReadCostEIP2929
		case op == vm.EXP:
			cost = params.ExpGas
		case op >= vm.LOG0 && op <= vm.LOG4:
			cost = params.LogGas + uint64(op-vm.LOG0)*params.LogTopicGas
		}
		words := scope.StackData()
		stack := make([]string, len(words))
		for i := range words {
			stack[i] = words[i].Hex()
		}
		err = enc.Encode(step{n, pc, op, opName(op, undefined), gas, cost, depth, stack, len(scope.MemoryData()), e.StateDB.GetRefund(), 0})
		n++
	}
	r := s.call(e)
	if err != nil {
		return err
	}
	return enc.Encode(map[string]any{"summary": true, "engine": "guillotine-go", "workload": s.w.Name, "success": r.success, "gas_used": r.gas, "output_hex": hexutil.Encode(r.out), "steps": n})
}

type census struct {
	total    uint64
	ops      [256]uint64
	names    [256]string
	trigrams map[uint32]uint64
}

func (s *simulation) opcodeCensus() (census, result) {
	e := s.machine()
	defer release(e)
	c := census{trigrams: make(map[uint32]uint64)}
	type history struct {
		key   uint32
		count int
	}
	// Each frame has its own sliding window. A child returning preserves
	// the parent's last two opcodes, including its CALL.
	var frames [1027]history
	e.Config.Tracer = &tracing.Hooks{OnEnter: func(depth int, _ byte, _, _ common.Address, _ []byte, _ uint64, _ *big.Int) {
		frames[depth+1] = history{}
	}}
	e.Config.OnStep = func(_, _, _ uint64, op vm.OpCode, undefined bool, _ *vm.ScopeContext, depth int) {
		c.total++
		c.ops[op]++
		if c.names[op] == "" {
			c.names[op] = opName(op, undefined)
		}
		h := &frames[depth]
		h.key = (h.key<<8 | uint32(op)) & 0xffffff
		if h.count == 2 {
			c.trigrams[h.key]++
		} else {
			h.count++
		}
	}
	r := s.call(e)
	return c, r
}

func ranking(counts map[string]uint64) [][2]any {
	names := make([]string, 0, len(counts))
	for name := range counts {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		if counts[names[i]] == counts[names[j]] {
			return names[i] < names[j]
		}
		return counts[names[i]] > counts[names[j]]
	})
	rows := make([][2]any, len(names))
	for i, name := range names {
		rows[i] = [2]any{name, counts[name]}
	}
	return rows
}

// Match the benchmark's successful preflight and requested warmups in
// both replays. Cold samples always start with a fresh machine.
func (s *simulation) prime(e *vm.EVM, warm int) {
	s.call(e)
	for range warm {
		s.call(e)
	}
}

func (s *simulation) measuredCall(mode string, warm int) (result, int64) {
	var e *vm.EVM
	if mode == "warm" {
		e = s.machine()
		s.prime(e, warm)
	}
	start := time.Now()
	if mode == "cold" {
		e = s.machine()
	}
	r := s.call(e)
	ns := time.Since(start).Nanoseconds()
	release(e)
	return r, ns
}
func (s *simulation) profile(enc *json.Encoder, mode string, warm int) error {
	r, wall := s.measuredCall(mode, warm)
	e := s.machine()
	defer release(e)
	p := e.ProfileDispatch()
	if mode == "warm" {
		s.prime(e, warm)
	}
	p.Reset()
	measured := s.call(e)
	c, raw := s.opcodeCensus()
	for _, replay := range []result{measured, raw} {
		if r.gas != replay.gas || r.success != replay.success || !bytes.Equal(r.out, replay.out) {
			return errors.New("trace replay diverged from measured call")
		}
	}
	if p.Tier0Ops > c.total {
		return errors.New("dispatch replay exceeds opcode census")
	}
	pre := make(map[string]uint64, len(p.Precompiles))
	for addr, count := range p.Precompiles {
		pre[fmt.Sprintf("0x%02x", addr.Big())] = count
	}
	ops := make(map[string]uint64)
	for op, n := range c.ops {
		if n != 0 {
			ops[c.names[op]] += n
		}
	}
	trigrams := make(map[string]uint64)
	for key, n := range c.trigrams {
		name := c.names[byte(key>>16)] + "," + c.names[byte(key>>8)] + "," + c.names[byte(key)]
		trigrams[name] += n
	}
	return enc.Encode(map[string]any{
		"schema_version": 1, "engine": "guillotine-go", "workload": s.w.Name, "mode": mode, "success": r.success, "gas_used": r.gas, "output_hex": hexutil.Encode(r.out),
		"wall_ns": wall, "total_evm_ops": c.total, "total_dispatches": p.Dispatches, "tier0_ops": p.Tier0Ops, "tier1_ops": c.total - p.Tier0Ops, "tier_promotions": p.Promotions, "blocks_compiled": p.Blocks, "compile_ns": p.CompileNS, "jumpdest_proofs": p.Proofs,
		"sload_count": c.ops[vm.SLOAD], "sstore_count": c.ops[vm.SSTORE], "tload_count": c.ops[vm.TLOAD], "tstore_count": c.ops[vm.TSTORE], "keccak_count": c.ops[vm.KECCAK256],
		"call_count": c.ops[vm.CALL] + c.ops[vm.CALLCODE] + c.ops[vm.DELEGATECALL] + c.ops[vm.STATICCALL], "create_count": c.ops[vm.CREATE] + c.ops[vm.CREATE2],
		"log_count": c.ops[vm.LOG0] + c.ops[vm.LOG1] + c.ops[vm.LOG2] + c.ops[vm.LOG3] + c.ops[vm.LOG4], "precompile_calls": pre,
		"top_opcodes": ranking(ops), "top_fusions": ranking(p.Fusions), "top_trigrams": ranking(trigrams),
	})
}
