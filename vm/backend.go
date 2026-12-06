package vm

import (
	reference "github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/params"
)

type StateDB = reference.StateDB
type PrecompiledContract = reference.PrecompiledContract
type PrecompiledContracts = reference.PrecompiledContracts

var RunPrecompiledContract = reference.RunPrecompiledContract
var ActivePrecompiles = reference.ActivePrecompiles

func activePrecompiledContracts(r params.Rules) PrecompiledContracts {
	switch {
	case r.IsVerkle:
		return reference.PrecompiledContractsVerkle
	case r.IsOsaka:
		return reference.PrecompiledContractsOsaka
	case r.IsPrague:
		return reference.PrecompiledContractsPrague
	case r.IsCancun:
		return reference.PrecompiledContractsCancun
	case r.IsBerlin:
		return reference.PrecompiledContractsBerlin
	case r.IsIstanbul:
		return reference.PrecompiledContractsIstanbul
	case r.IsByzantium:
		return reference.PrecompiledContractsByzantium
	default:
		return reference.PrecompiledContractsHomestead
	}
}
