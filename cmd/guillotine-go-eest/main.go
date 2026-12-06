// Command guillotine-go-eest replays the signed transaction of every selected
// state-test post case against its fixture prestate.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"math/big"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	gethmath "github.com/ethereum/go-ethereum/common/math"
	"github.com/ethereum/go-ethereum/consensus/misc/eip4844"
	"github.com/ethereum/go-ethereum/core"
	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/core/tracing"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/params"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/evmts/guillotine-go/chain"
	"github.com/evmts/guillotine-go/transition"
	"github.com/evmts/guillotine-go/vm"
	"github.com/holiman/uint256"
)

type environment struct {
	Coinbase   common.Address            `json:"currentCoinbase"`
	Number     gethmath.HexOrDecimal64   `json:"currentNumber"`
	Time       gethmath.HexOrDecimal64   `json:"currentTimestamp"`
	GasLimit   gethmath.HexOrDecimal64   `json:"currentGasLimit"`
	Difficulty *gethmath.HexOrDecimal256 `json:"currentDifficulty"`
	Random     *gethmath.HexOrDecimal256 `json:"currentRandom"`
	BaseFee    *gethmath.HexOrDecimal256 `json:"currentBaseFee"`
	Excess     gethmath.HexOrDecimal64   `json:"currentExcessBlobGas"`
}

func (e environment) context(cfg *params.ChainConfig) vm.BlockContext {
	b := vm.BlockContext{Coinbase: e.Coinbase, BlockNumber: new(big.Int).SetUint64(uint64(e.Number)), Time: uint64(e.Time), GasLimit: uint64(e.GasLimit), Difficulty: (*big.Int)(e.Difficulty), CanTransfer: core.CanTransfer, Transfer: core.Transfer,
		GetHash: func(n uint64) common.Hash { return crypto.Keccak256Hash(strconv.AppendUint(nil, n, 10)) }}
	if b.Difficulty == nil {
		b.Difficulty = new(big.Int)
	}
	if cfg.IsLondon(b.BlockNumber) {
		b.BaseFee = (*big.Int)(e.BaseFee)
		if b.BaseFee == nil {
			b.BaseFee = big.NewInt(10)
		}
	}
	if cfg.TerminalTotalDifficulty != nil {
		var random common.Hash
		if e.Random != nil {
			random = common.BigToHash((*big.Int)(e.Random))
		}
		b.Random = &random
	}
	if cfg.IsCancun(b.BlockNumber, b.Time) {
		excess := uint64(e.Excess)
		b.BlobBaseFee = eip4844.CalcBlobFee(cfg, &types.Header{Time: b.Time, ExcessBlobGas: &excess})
	}
	return b
}

type post struct {
	Hash, Logs      common.Hash
	TxBytes         hexutil.Bytes
	ExpectException string
}
type fixture struct {
	Env         environment
	Pre         types.GenesisAlloc
	Post        map[string][]post
	Transaction struct{ Sender *common.Address }
}

var exceptions = []struct {
	err  error
	code string
}{
	{types.ErrInvalidChainId, "INVALID_CHAINID"}, {types.ErrInvalidSig, "INVALID_SIGNATURE_VRS"},
	{core.ErrIntrinsicGas, "INTRINSIC_GAS_TOO_LOW"}, {core.ErrFloorDataGas, "INTRINSIC_GAS_BELOW_FLOOR_GAS_COST"}, {core.ErrInsufficientFunds, "INSUFFICIENT_ACCOUNT_FUNDS"}, {core.ErrInsufficientFundsForTransfer, "INSUFFICIENT_ACCOUNT_FUNDS"},
	{core.ErrGasLimitTooHigh, "GAS_LIMIT_EXCEEDS_MAXIMUM"}, {core.ErrGasLimitReached, "GAS_ALLOWANCE_EXCEEDED"},
	{core.ErrNonceMax, "NONCE_IS_MAX"}, {core.ErrNonceTooHigh, "NONCE_MISMATCH_TOO_HIGH"}, {core.ErrNonceTooLow, "NONCE_MISMATCH_TOO_LOW"}, {core.ErrSenderNoEOA, "SENDER_NOT_EOA"},
	{core.ErrFeeCapTooLow, "INSUFFICIENT_MAX_FEE_PER_GAS"}, {core.ErrTipAboveFeeCap, "PRIORITY_GREATER_THAN_MAX_FEE_PER_GAS"},
	{core.ErrMissingBlobHashes, "TYPE_3_TX_ZERO_BLOBS"}, {core.ErrBlobFeeCapTooLow, "INSUFFICIENT_MAX_FEE_PER_BLOB_GAS"},
	{core.ErrTooManyBlobs, "TYPE_3_TX_BLOB_COUNT_EXCEEDED"}, {core.ErrBlobTxCreate, "TYPE_3_TX_CONTRACT_CREATION"},
	{core.ErrSetCodeTxCreate, "TYPE_4_TX_CONTRACT_CREATION"}, {core.ErrEmptyAuthList, "TYPE_4_EMPTY_AUTHORIZATION_LIST"},
	{core.ErrMaxInitCodeSizeExceeded, "INITCODE_SIZE_EXCEEDED"}, {transition.ErrBlobVersion, "TYPE_3_TX_INVALID_BLOB_VERSIONED_HASH"},
}

func exception(err error) string {
	if err == nil {
		return ""
	}
	var t transition.UnsupportedType
	if errors.As(err, &t) {
		return fmt.Sprintf("TransactionException.TYPE_%d_TX_PRE_FORK", t.Type)
	}
	for _, e := range exceptions {
		if errors.Is(err, e.err) {
			return "TransactionException." + e.code
		}
	}
	return err.Error()
}
func decode(raw []byte, tx *types.Transaction) error {
	err := tx.UnmarshalBinary(raw)
	if err != nil && len(raw) > 0 && (raw[0] == 3 || raw[0] == 4) {
		// These typed Go transactions have a non-null address field. Identify
		// forbidden CREATE envelopes from their actual RLP destination.
		var fields []rlp.RawValue
		if rlp.DecodeBytes(raw[1:], &fields) == nil && len(fields) > 5 && len(fields[5]) == 1 && fields[5][0] == 0x80 {
			if raw[0] == 3 {
				return core.ErrBlobTxCreate
			}
			return core.ErrSetCodeTxCreate
		}
	}
	return err
}
func verify(pre *state.StateDB, b vm.BlockContext, cfg *params.ChainConfig, tier vm.Tier, sender *common.Address, p post) error {
	db := pre.Copy()
	evm := vm.NewEVM(b, vm.NewBufferedState(db), cfg, vm.Config{Tier: tier})
	defer evm.Release()
	snapshot := db.Snapshot()
	var tx types.Transaction
	err := decode(p.TxBytes, &tx)
	if err == nil {
		// A wrong recovered signer is an invalid signature in a fixture that
		// specifies the signing account.
		if sender != nil {
			got, sigErr := types.Sender(types.MakeSigner(cfg, b.BlockNumber, b.Time), &tx)
			if sigErr == nil && got != *sender {
				err = types.ErrInvalidSig
			}
		}
		if err == nil {
			_, err = transition.ApplyTransaction(evm, &tx, new(core.GasPool).AddGas(b.GasLimit))
		}
	}
	if err != nil {
		db.RevertToSnapshot(snapshot)
	} else {
		db.AddBalance(b.Coinbase, new(uint256.Int), tracing.BalanceChangeUnspecified)
	}
	actual := exception(err)
	ok := false
	for _, allowed := range strings.Split(p.ExpectException, "|") {
		if actual == allowed {
			ok = true
			break
		}
	}
	if !ok {
		return fmt.Errorf("exception got %q want %q", actual, p.ExpectException)
	}
	// Invalid transactions leave even an initially empty account untouched.
	deleteEmpty := err == nil && cfg.IsEIP158(b.BlockNumber)
	if err == nil {
		evm.StateDB.Finalise(deleteEmpty)
	}
	root := db.IntermediateRoot(deleteEmpty)
	if db.Error() != nil {
		return db.Error()
	}
	if root != p.Hash {
		return fmt.Errorf("state root got %s want %s", root, p.Hash)
	}
	data, err := rlp.EncodeToBytes(db.Logs())
	if err != nil {
		return err
	}
	if h := crypto.Keccak256Hash(data); h != p.Logs {
		return fmt.Errorf("logs got %s want %s", h, p.Logs)
	}
	return nil
}

type runner struct {
	tier                  vm.Tier
	passed, failed, files atomic.Uint64
}

func (r *runner) file(path string) (err error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var fixtures map[string]json.RawMessage
	if err = json.Unmarshal(data, &fixtures); err != nil {
		return err
	}
	if len(fixtures) == 0 {
		return errors.New("empty fixture file")
	}
	for name, raw := range fixtures {
		var f fixture
		if err = json.Unmarshal(raw, &f); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if len(f.Post) == 0 {
			return fmt.Errorf("%s: missing post", name)
		}
		if _, ok := f.Post["Amsterdam"]; ok && len(f.Post) == 1 {
			continue
		}
		if err := r.fixture(name, &f); err != nil {
			return err
		}
	}
	r.files.Add(1)
	return nil
}
func (r *runner) fixture(name string, f *fixture) (err error) {
	pre, trie, err := chain.PreState(f.Pre)
	defer func() { err = errors.Join(err, trie.Close()) }()
	if err != nil {
		return err
	}
	for fork, posts := range f.Post {
		if fork == "Amsterdam" {
			continue
		}
		cfg, err := chain.Fork(fork)
		if err != nil {
			return err
		}
		b := f.Env.context(cfg)
		for i, p := range posts {
			if err := verify(pre, b, cfg, r.tier, f.Transaction.Sender, p); err != nil {
				if r.failed.Add(1) <= 100 {
					fmt.Fprintf(os.Stderr, "FAIL %s %s #%d: %v\n", name, fork, i, err)
				}
			} else {
				r.passed.Add(1)
			}
		}
	}
	return nil
}
func run() error {
	root := flag.String("dir", "/tmp/eest/fixtures/state_tests", "fixture directory")
	tier := flag.String("tier", "adaptive", "adaptive, tier0 or tier1")
	workers := flag.Int("workers", runtime.GOMAXPROCS(0), "parallel file readers")
	expected := flag.Uint64("expect", 66652, "required post case count")
	flag.Parse()
	modes := map[string]vm.Tier{"adaptive": vm.Adaptive, "tier0": vm.Tier0, "tier1": vm.Tier1}
	mode, ok := modes[*tier]
	if !ok || *workers < 1 || *expected == 0 {
		return errors.New("invalid tier, worker count or expected count")
	}
	r := &runner{tier: mode}
	jobs := make(chan string)
	var wg sync.WaitGroup
	var badFiles atomic.Uint64
	for range *workers {
		wg.Go(func() {
			for p := range jobs {
				if err := r.file(p); err != nil {
					badFiles.Add(1)
					fmt.Fprintf(os.Stderr, "%s: %v\n", p, err)
				}
			}
		})
	}
	err := filepath.WalkDir(*root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && filepath.Ext(p) == ".json" {
			jobs <- p
		}
		return nil
	})
	close(jobs)
	wg.Wait()
	fmt.Printf("tier=%s files=%d file_errors=%d passed=%d failed=%d expected=%d\n", *tier, r.files.Load(), badFiles.Load(), r.passed.Load(), r.failed.Load(), *expected)
	if err != nil {
		return err
	}
	if badFiles.Load() != 0 || r.failed.Load() != 0 || r.passed.Load() != *expected {
		return errors.New("EEST verification failed")
	}
	return nil
}
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
