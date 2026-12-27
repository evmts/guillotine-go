package chain

import (
	"math/big"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
)

func TestPreStateBalance(t *testing.T) {
	limit := new(big.Int).Lsh(big.NewInt(1), 256)
	addr := common.Address{19: 1}
	for _, tc := range []struct {
		name    string
		balance *big.Int
		valid   bool
	}{
		{"nil", nil, false},
		{"negative", big.NewInt(-1), false},
		{"zero", new(big.Int), true},
		{"max", new(big.Int).Sub(limit, big.NewInt(1)), true},
		{"overflow", limit, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, trie, err := PreState(types.GenesisAlloc{addr: {Balance: tc.balance}})
			t.Cleanup(func() {
				if err := trie.Close(); err != nil {
					t.Error(err)
				}
			})
			if !tc.valid {
				if err == nil || !strings.Contains(err.Error(), "invalid balance for "+addr.String()) {
					t.Fatalf("expected invalid balance error for %v, got %v", tc.balance, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := s.GetBalance(addr).ToBig(); got.Cmp(tc.balance) != 0 {
				t.Fatalf("balance = %v, want %v", got, tc.balance)
			}
		})
	}
}
