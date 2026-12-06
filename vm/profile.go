package vm

import (
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/tracing"
)

// The compiler specializes the hot loops for the two array lengths. Every
// counter access is guarded by a constant false in the ordinary instance.
type silent [0]*DispatchProfile
type observed [1]*DispatchProfile
type probeMode interface {
	silent | observed
	counters() *DispatchProfile
}

func (silent) counters() *DispatchProfile     { return nil }
func (p observed) counters() *DispatchProfile { return p[0] }

// DispatchProfile measures the actual adaptive execution, including the
// instructions replayed by Tier 0 after a block guard fails.
type DispatchProfile struct {
	Dispatches, Tier0Ops, Promotions, Blocks, CompileNS, Proofs uint64
	Fusions                                                     map[string]uint64
	Precompiles                                                 map[common.Address]uint64
	// Item indices survive schedule growth and recursive compilation.
	names map[*schedule]map[int]string
}

func (p *DispatchProfile) Reset() {
	*p = DispatchProfile{names: p.names, Fusions: make(map[string]uint64), Precompiles: make(map[common.Address]uint64)}
}

type countedPrecompile struct {
	PrecompiledContract
	address common.Address
	p       *DispatchProfile
}

func (c countedPrecompile) RequiredGas(input []byte) uint64 {
	c.p.Precompiles[c.address]++
	return c.PrecompiledContract.RequiredGas(input)
}

// ProfileDispatch instruments a dedicated replay VM before its first call.
// Reset the returned counters after warmup to retain the compiled schedules.
func (evm *EVM) ProfileDispatch() *DispatchProfile {
	p := &DispatchProfile{names: make(map[*schedule]map[int]string)}
	p.Reset()
	evm.profile = p
	evm.Config.Tracer = &tracing.Hooks{}
	pre := make(PrecompiledContracts, len(evm.precompiles))
	for addr, c := range evm.precompiles {
		pre[addr] = countedPrecompile{c, addr, p}
	}
	evm.SetPrecompiles(pre)
	return p
}
func (p *DispatchProfile) recordFusion(s *schedule, ops []pending) {
	names := make([]string, len(ops))
	for i, part := range ops {
		op := part.op
		switch {
		case op >= PUSH0 && op <= PUSH32:
			names[i] = "PUSH"
		case op >= DUP1 && op <= DUP16 && (len(ops) == 5 || len(ops) == 3 && ops[2].op == MLOAD):
			names[i] = "DUP"
		default:
			names[i] = op.String()
		}
	}
	if p.names[s] == nil {
		p.names[s] = make(map[int]string)
	}
	p.names[s][len(s.items)-1] = strings.Join(names, "_")
}
