// Command guillotine-go-bench measures simulated calls on the cross-EVM corpus.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math/big"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	gm "github.com/ethereum/go-ethereum/common/math"
	"github.com/ethereum/go-ethereum/core"
	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/params"
	"github.com/evmts/guillotine-go/chain"
	"github.com/evmts/guillotine-go/vm"
	"github.com/holiman/uint256"
)

type account struct {
	Address common.Address
	Balance gm.HexOrDecimal256
	Nonce   uint64
	Code    hexutil.Bytes
	Storage [][]gm.HexOrDecimal256
}
type tx struct {
	Caller, To common.Address
	Value      gm.HexOrDecimal256
	Input      hexutil.Bytes
	GasLimit   gm.HexOrDecimal64  `json:"gas_limit"`
	GasPrice   gm.HexOrDecimal256 `json:"gas_price"`
	AccessList []struct {
		Address     common.Address
		StorageKeys []gm.HexOrDecimal256 `json:"storage_keys"`
	} `json:"access_list"`
}
type workload struct {
	Name, Hardfork string
	Accounts       []account
	Tx             tx
	Block          struct {
		Number, Timestamp, Basefee gm.HexOrDecimal64
		Coinbase                   common.Address
		Prevrandao                 gm.HexOrDecimal256
		GasLimit                   gm.HexOrDecimal64 `json:"gas_limit"`
		ChainID                    gm.HexOrDecimal64 `json:"chain_id"`
	}
}
type simulation struct {
	w                *workload
	db               *state.StateDB
	block            vm.BlockContext
	cfg              *params.ChainConfig
	rules            params.Rules
	accesses         types.AccessList
	value            *uint256.Int
	intrinsic, floor uint64
}

func (w *workload) prepare() (*simulation, func() error, error) {
	fork := map[string]string{"CANCUN": "Cancun", "PRAGUE": "Prague", "OSAKA": "Osaka"}[w.Hardfork]
	cfg, err := chain.Fork(fork)
	if err != nil {
		return nil, nil, err
	}
	if w.Name == "" || w.Accounts == nil || w.Tx.GasLimit == 0 {
		return nil, nil, errors.New("incomplete workload")
	}
	cfg.ChainID = new(big.Int).SetUint64(uint64(w.Block.ChainID))
	alloc := make(types.GenesisAlloc)
	for _, a := range w.Accounts {
		storage := make(map[common.Hash]common.Hash, len(a.Storage))
		for _, pair := range a.Storage {
			if len(pair) != 2 {
				return nil, nil, errors.New("invalid storage pair")
			}
			storage[common.BigToHash((*big.Int)(&pair[0]))] = common.BigToHash((*big.Int)(&pair[1]))
		}
		alloc[a.Address] = types.Account{Balance: (*big.Int)(&a.Balance), Nonce: a.Nonce, Code: a.Code, Storage: storage}
	}
	random := common.BigToHash((*big.Int)(&w.Block.Prevrandao))
	block := vm.BlockContext{CanTransfer: core.CanTransfer, Transfer: core.Transfer, GetHash: func(uint64) common.Hash { return common.Hash{} }, BlockNumber: new(big.Int).SetUint64(uint64(w.Block.Number)), Time: uint64(w.Block.Timestamp), GasLimit: uint64(w.Block.GasLimit), BaseFee: new(big.Int).SetUint64(uint64(w.Block.Basefee)), BlobBaseFee: big.NewInt(1), Coinbase: w.Block.Coinbase, Random: &random, Difficulty: new(big.Int)}
	s := &simulation{w: w, block: block, cfg: cfg, rules: cfg.Rules(block.BlockNumber, true, block.Time), value: uint256.MustFromBig((*big.Int)(&w.Tx.Value))}
	for _, a := range w.Tx.AccessList {
		entry := types.AccessTuple{Address: a.Address}
		for i := range a.StorageKeys {
			entry.StorageKeys = append(entry.StorageKeys, common.BigToHash((*big.Int)(&a.StorageKeys[i])))
		}
		s.accesses = append(s.accesses, entry)
	}
	s.intrinsic, err = core.IntrinsicGas(w.Tx.Input, s.accesses, nil, false, true, true, true)
	if err != nil {
		return nil, nil, err
	}
	if s.rules.IsPrague {
		s.floor, err = core.FloorDataGas(w.Tx.Input)
		if err != nil {
			return nil, nil, err
		}
	}
	db, trie, err := chain.PreState(alloc)
	if err != nil {
		return nil, nil, errors.Join(err, trie.Close())
	}
	s.db = db
	return s, trie.Close, nil
}
func (s *simulation) machine() *vm.EVM {
	e := vm.NewEVM(s.block, vm.NewBufferedState(s.db), s.cfg, vm.Config{})
	e.SetTxContext(vm.TxContext{Origin: s.w.Tx.Caller, GasPrice: (*big.Int)(&s.w.Tx.GasPrice)})
	return e
}

// release recycles the frame slabs and the flat state tables of a machine.
func release(e *vm.EVM) {
	e.Release()
	e.StateDB.(*vm.FlatState).Release()
}

type result struct {
	success bool
	gas     uint64
	out     []byte
}

func (s *simulation) call(e *vm.EVM) result {
	tx := &s.w.Tx
	limit := uint64(tx.GasLimit)
	if limit < max(s.intrinsic, s.floor) {
		return result{gas: limit}
	}
	db := e.StateDB.(*vm.FlatState)
	db.Prepare(s.rules, tx.Caller, s.block.Coinbase, &tx.To, vm.ActivePrecompiles(s.rules), s.accesses)
	checkpoint := db.JournalSnapshot()
	out, left, err := e.Call(tx.Caller, tx.To, tx.Input, limit-s.intrinsic, s.value)
	used := limit - left
	used -= min(used/5, db.GetRefund())
	checkpoint.Revert()
	return result{err == nil, max(used, s.floor), out}
}

type summary struct {
	Status   string  `json:"status"`
	Engine   string  `json:"engine"`
	Workload string  `json:"workload"`
	Mode     string  `json:"mode"`
	Success  bool    `json:"success"`
	Gas      uint64  `json:"gas_used"`
	Output   string  `json:"output_hex"`
	Samples  int     `json:"samples"`
	Median   float64 `json:"median_ns"`
	Mean     float64 `json:"mean_ns"`
	Min      int64   `json:"min_ns"`
	P95      int64   `json:"p95_ns"`
}

// The reference exits before sampling a failed preflight. Emit its failure
// record so callers can distinguish a rejected workload from timing data.
type failure struct {
	Engine      string `json:"engine"`
	Workload    string `json:"workload"`
	Mode        string `json:"mode"`
	Status      string `json:"status"`
	Hardfork    string `json:"hardfork"`
	Success     bool   `json:"success"`
	Gas         uint64 `json:"gas_used"`
	OutputBytes int    `json:"output_bytes"`
	Reason      string `json:"reason"`
}

func run() (err error) {
	path := flag.String("workload", "", "path to workload JSON")
	engine := flag.String("engine", "guillotine-go", "engine identifier")
	mode := flag.String("mode", "warm", "cold or warm")
	warm := flag.Int("warmup", 20, "warmup iterations")
	low := flag.Int("min-samples", 15, "minimum samples")
	high := flag.Int("max-samples", 200, "maximum samples")
	target := flag.Int("target-ms", 1500, "target sampled time in milliseconds")
	steps := flag.String("trace", "", "write canonical opcode NDJSON to path or -")
	profile := flag.String("trace-profile", "", "write a dispatch and opcode profile to path or -")
	flag.Parse()
	if flag.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q", flag.Arg(0))
	}
	if *steps != "" && *profile != "" {
		return errors.New("select one trace format")
	}
	if *engine != "guillotine-go" || (*mode != "warm" && *mode != "cold") || *warm < 0 || *low < 1 || *high < *low || *target < 0 {
		return errors.New("invalid benchmark options")
	}
	p := *path
	if p == "" {
		return errors.New("missing workload")
	}
	if !strings.Contains(p, "/") && !strings.HasSuffix(p, ".json") {
		p = "/tmp/workloads/" + p + ".json"
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	var w workload
	if err = json.Unmarshal(data, &w); err != nil {
		return err
	}
	s, closeDB, err := w.prepare()
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, closeDB()) }()
	if *steps != "" {
		return writeTrace(*steps, func(enc *json.Encoder) error { return s.steps(enc) })
	}
	if *profile != "" {
		return writeTrace(*profile, func(enc *json.Encoder) error { return s.profile(enc, *mode, *warm) })
	}
	machine := s.machine()
	defer func() { release(machine) }()
	ref := s.call(machine)
	if !ref.success {
		return json.NewEncoder(os.Stdout).Encode(failure{
			Engine: *engine, Workload: w.Name, Mode: *mode, Status: "failed", Hardfork: w.Hardfork,
			Gas: ref.gas, OutputBytes: len(ref.out), Reason: "preflight execution reverted or failed",
		})
	}
	samples := make([]int64, 0)
	var total int64
	for i := -*warm; i < *high; i++ {
		if *mode == "cold" {
			release(machine)
		}
		start := time.Now()
		if *mode == "cold" {
			machine = s.machine()
		}
		r := s.call(machine)
		ns := time.Since(start).Nanoseconds()
		if ref.success != r.success || ref.gas != r.gas || !bytes.Equal(ref.out, r.out) {
			return errors.New("inconsistent simulation result")
		}
		if i >= 0 {
			samples = append(samples, ns)
			total += ns
			if len(samples) >= *low && total/1e6 >= int64(*target) {
				break
			}
		}
	}
	sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
	n := len(samples)
	return json.NewEncoder(os.Stdout).Encode(summary{"ok", *engine, w.Name, *mode, ref.success, ref.gas, hexutil.Encode(ref.out), n, float64(samples[(n-1)/2]+samples[n/2]) / 2, float64(total) / float64(n), samples[0], samples[(n*95-1)/100]})
}
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
