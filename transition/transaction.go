package transition

import (
	"errors"
	"fmt"

	"github.com/ethereum/go-ethereum/consensus/misc/eip4844"
	"github.com/ethereum/go-ethereum/core"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/evmts/guillotine-go/vm"
)

var ErrBlobVersion = errors.New("invalid blob versioned hash")

type UnsupportedType struct{ Type uint8 }

func (e UnsupportedType) Error() string {
	return fmt.Sprintf("transaction type %d is inactive", e.Type)
}

// ApplyTransaction validates the signed envelope and executes its message.
// As with ApplyMessage the caller discards state and gas-pool changes on a
// consensus error and finalises state on success.
func ApplyTransaction(evm *vm.EVM, tx *types.Transaction, gp *core.GasPool) (*core.ExecutionResult, error) {
	cfg := evm.ChainConfig()
	b := evm.Context
	r := cfg.Rules(b.BlockNumber, b.Random != nil, b.Time)
	t := tx.Type()
	if (t == 1 && !r.IsBerlin) || (t == 2 && !r.IsLondon) || (t == 3 && !r.IsCancun) || (t == 4 && !r.IsPrague) {
		return nil, UnsupportedType{t}
	}
	signer := types.MakeSigner(cfg, b.BlockNumber, b.Time)
	msg, err := core.TransactionToMessage(tx, signer, b.BaseFee)
	if err != nil {
		// TransactionToMessage only fails during sender recovery. Both native
		// and pure Go recovery can return backend-specific errors.
		if !errors.Is(err, types.ErrInvalidChainId) && !errors.Is(err, types.ErrTxTypeNotSupported) {
			return nil, errors.Join(types.ErrInvalidSig, err)
		}
		return nil, err
	}
	if t == types.BlobTxType && len(msg.BlobHashes) > eip4844.MaxBlobsPerBlock(cfg, b.Time) {
		return nil, core.ErrTooManyBlobs
	}
	return ApplyMessage(evm, msg, gp)
}
