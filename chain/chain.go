// Package chain constructs fork configurations and in-memory trie states for replay.
package chain

import (
	"fmt"
	"github.com/ethereum/go-ethereum/core/rawdb"
	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/core/tracing"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/params"
	"github.com/ethereum/go-ethereum/triedb"
	"github.com/holiman/uint256"
	"math/big"
)

var forks = [...]string{"Frontier", "Homestead", "TangerineWhistle", "SpuriousDragon", "Byzantium", "Constantinople", "ConstantinopleFix", "Istanbul", "Berlin", "London", "Paris", "Shanghai", "Cancun", "Prague", "Osaka"}

func Fork(name string) (*params.ChainConfig, error) {
	cfg := &params.ChainConfig{ChainID: big.NewInt(1)}
	z := new(big.Int)
	var genesis uint64
	for _, f := range forks {
		switch f {
		case "Homestead":
			cfg.HomesteadBlock = z
		case "TangerineWhistle":
			cfg.EIP150Block = z
		case "SpuriousDragon":
			cfg.EIP155Block = z
			cfg.EIP158Block = z
		case "Byzantium":
			cfg.ByzantiumBlock = z
		case "Constantinople":
			cfg.ConstantinopleBlock = z
			cfg.PetersburgBlock = new(big.Int).Lsh(big.NewInt(1), 128)
		case "ConstantinopleFix":
			cfg.PetersburgBlock = z
		case "Istanbul":
			cfg.IstanbulBlock = z
		case "Berlin":
			cfg.BerlinBlock = z
		case "London":
			cfg.LondonBlock = z
		case "Paris":
			cfg.TerminalTotalDifficulty = z
		case "Shanghai":
			cfg.ShanghaiTime = &genesis
		case "Cancun":
			cfg.CancunTime = &genesis
			cfg.BlobScheduleConfig = &params.BlobScheduleConfig{Cancun: params.DefaultCancunBlobConfig}
		case "Prague":
			cfg.PragueTime = &genesis
			cfg.BlobScheduleConfig.Prague = params.DefaultPragueBlobConfig
		case "Osaka":
			cfg.OsakaTime = &genesis
			cfg.BlobScheduleConfig.Osaka = params.DefaultOsakaBlobConfig
		}
		if f == name {
			return cfg, nil
		}
	}
	return nil, fmt.Errorf("unknown fork %q", name)
}
func PreState(alloc types.GenesisAlloc) (*state.StateDB, *triedb.Database, error) {
	trie := triedb.NewDatabase(rawdb.NewMemoryDatabase(), nil)
	db := state.NewDatabase(trie, nil)
	s, err := state.New(types.EmptyRootHash, db)
	if err != nil {
		return nil, trie, err
	}
	for addr, a := range alloc {
		balance, overflow := uint256.FromBig(a.Balance)
		if overflow || balance == nil || a.Balance.Sign() < 0 {
			return nil, trie, fmt.Errorf("invalid balance for %s", addr)
		}
		s.SetBalance(addr, balance, tracing.BalanceChangeUnspecified)
		s.SetNonce(addr, a.Nonce, tracing.NonceChangeUnspecified)
		s.SetCode(addr, a.Code, tracing.CodeChangeUnspecified)
		for k, v := range a.Storage {
			s.SetState(addr, k, v)
		}
	}
	root, err := s.Commit(0, false, false)
	if err != nil {
		return nil, trie, err
	}
	s, err = state.New(root, db)
	return s, trie, err
}
