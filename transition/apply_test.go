package transition

import (
	"errors"
	"math"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/evmts/guillotine-go/chain"
	"github.com/evmts/guillotine-go/vm"
	"github.com/holiman/uint256"
)

func TestApplyMessageRejectsMaxNonceBeforeMutation(t *testing.T) {
	target := common.Address{19: 0xcc}
	for _, tc := range []struct {
		name string
		to   *common.Address
	}{
		{name: "call", to: &target},
		{name: "creation"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			from := common.Address{19: 0xaa}
			db, trie, err := chain.PreState(types.GenesisAlloc{
				from: {Balance: big.NewInt(100_000), Nonce: math.MaxUint64},
			})
			t.Cleanup(func() {
				if err := trie.Close(); err != nil {
					t.Error(err)
				}
			})

			if err != nil {
				t.Fatal(err)
			}

			cfg, err := chain.Fork("Frontier")
			if err != nil {
				t.Fatal(err)
			}
			state := vm.NewBufferedState(db)
			defer state.Release()
			evm := vm.NewEVM(vm.BlockContext{
				BlockNumber: big.NewInt(1),
				CanTransfer: core.CanTransfer,
				Transfer:    core.Transfer,
			}, state, cfg, vm.Config{})
			defer evm.Release()

			pool := new(core.GasPool).AddGas(50_000)
			msg := &core.Message{
				From:     from,
				To:       tc.to,
				Nonce:    math.MaxUint64,
				GasLimit: 50_000,
				GasPrice: big.NewInt(1),
				Value:    new(big.Int),
			}
			result, err := ApplyMessage(evm, msg, pool)
			if result != nil {
				t.Fatal("rejected nonce produced an execution result")
			}
			if !errors.Is(err, core.ErrNonceMax) {
				t.Fatalf("error = %v, want %v", err, core.ErrNonceMax)
			}
			if got := state.GetNonce(from); got != math.MaxUint64 {
				t.Fatalf("sender nonce changed to %d", got)
			}
			if got := state.GetBalance(from); got.Cmp(uint256.NewInt(100_000)) != 0 {
				t.Fatalf("sender balance changed to %s", got)
			}
			if got := pool.Gas(); got != 50_000 {
				t.Fatalf("gas pool changed to %d", got)
			}
		})
	}
}
