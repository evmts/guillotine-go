package vm_test

import (
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/evmts/guillotine-go/chain"
	"github.com/evmts/guillotine-go/vm"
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
