package vm_test

import (
	"fmt"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core"
	"github.com/ethereum/go-ethereum/core/tracing"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/evmts/guillotine-go/chain"
	"github.com/evmts/guillotine-go/vm"
	"github.com/holiman/uint256"
	"math/big"
	"testing"
)

func TestFlatStateRollback(t *testing.T) {
	var addr common.Address
	key := common.HexToHash("0x1")
	orig := common.HexToHash("0xab")
	next := common.HexToHash("0xcd")
	db, trie, err := chain.PreState(types.GenesisAlloc{addr: {Balance: big.NewInt(1), Storage: map[common.Hash]common.Hash{key: orig}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := trie.Close(); err != nil {
			t.Error(err)
		}
	})
	s := vm.NewFlatState(db)
	outer := s.Snapshot()
	s.AddSlotToAccessList(addr, key)
	s.SetState(addr, key, next)
	inner := s.Snapshot()
	s.SetTransientState(addr, key, next)
	for i := int64(0); i < 300; i++ {
		s.AddSlotToAccessList(addr, common.BigToHash(big.NewInt(i)))
	}
	s.RevertToSnapshot(inner)
	if s.GetTransientState(addr, key) != (common.Hash{}) || s.GetState(addr, key) != next {
		t.Fatal("inner rollback")
	}
	s.RevertToSnapshot(outer)
	a, b := s.SlotInAccessList(addr, key)
	if a || b || s.GetState(addr, key) != orig || db.GetState(addr, key) != orig {
		t.Fatal("outer rollback")
	}
}

func TestBufferedStorageCommit(t *testing.T) {
	addr := common.Address{19: 42}
	key := common.Hash{31: 1}
	value := common.Hash{31: 2}
	db, trie, err := chain.PreState(types.GenesisAlloc{addr: {Balance: big.NewInt(1)}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := trie.Close(); err != nil {
			t.Error(err)
		}
	})
	s := vm.NewBufferedState(db)
	cfg, err := chain.Fork("Osaka")
	if err != nil {
		t.Fatal(err)
	}
	rules := cfg.Rules(big.NewInt(1), true, 1)
	before := s.Snapshot()
	s.Prepare(rules, addr, addr, &addr, nil, nil)
	s.SetState(addr, key, value)
	s.RevertToSnapshot(before)
	if s.GetState(addr, key) != (common.Hash{}) || s.AddressInAccessList(addr) {
		t.Fatal("pre-transaction snapshot")
	}
	s.SetState(addr, key, value)
	if db.GetState(addr, key) != (common.Hash{}) {
		t.Fatal("early trie write")
	}
	s.Finalise(true)
	if db.GetState(addr, key) != value {
		t.Fatal("missing committed slot")
	}
}

// v21.0.3 carries historical cases for ConstantinopleFix but no posts
// labelled Constantinople. Exercise both sides of the EIP-1283 rollback.
func TestConstantinopleStorageMetering(t *testing.T) {
	code := []byte{0x60, 1, 0x60, 0, 0x55, 0x60, 0, 0x60, 0, 0x55, 0}
	addr := common.Address{19: 0x20}
	for _, tc := range []struct {
		name        string
		gas, refund uint64
	}{{"Constantinople", 20212, 19800}, {"ConstantinopleFix", 25012, 15000}} {
		for _, tier := range []vm.Tier{vm.Adaptive, vm.Tier0, vm.Tier1} {
			t.Run(fmt.Sprintf("%s/%d", tc.name, tier), func(t *testing.T) {
				db, trie, err := chain.PreState(types.GenesisAlloc{addr: {Balance: big.NewInt(1), Code: code}})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					if err := trie.Close(); err != nil {
						t.Error(err)
					}
				})
				cfg, err := chain.Fork(tc.name)
				if err != nil {
					t.Fatal(err)
				}
				s := vm.NewBufferedState(db)
				block := vm.BlockContext{BlockNumber: big.NewInt(1), CanTransfer: core.CanTransfer, Transfer: core.Transfer}
				e := vm.NewEVM(block, s, cfg, vm.Config{Tier: tier})
				defer e.Release()
				_, left, err := e.Call(common.Address{}, addr, nil, 100000, new(uint256.Int))
				if err != nil || 100000-left != tc.gas || s.GetRefund() != tc.refund {
					t.Fatalf("used=%d refund=%d err=%v", 100000-left, s.GetRefund(), err)
				}
			})
		}
	}
}

func TestCleanBalancesAfterRollback(t *testing.T) {
	addr := common.Address{19: 42}
	db, trie, err := chain.PreState(types.GenesisAlloc{addr: {Balance: big.NewInt(7)}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := trie.Close(); err != nil {
			t.Error(err)
		}
	})
	s := vm.NewBufferedState(db)
	defer s.Release()
	zero := new(uint256.Int)
	reason := tracing.BalanceChangeUnspecified
	read := func(want uint64) {
		t.Helper()
		credit := s.AddBalance(addr, zero, reason)
		debit := s.SubBalance(addr, zero, reason)
		if credit.Uint64() != want || debit.Uint64() != want || !s.Exist(addr) {
			t.Fatalf("balance want %d, got %v and %v", want, credit, debit)
		}
	}
	read(7)
	outer := s.JournalSnapshot()
	s.SubBalance(addr, uint256.NewInt(2), reason)
	read(5)
	inner := s.JournalSnapshot()
	s.AddBalance(addr, uint256.NewInt(4), reason)
	read(9)
	inner.Revert()
	read(5)
	outer.Revert()
	read(7)
}
