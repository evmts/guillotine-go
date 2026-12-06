package vm

import (
	"bytes"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/params"
	"testing"
)

// Compare the cgo and no-cgo secp256k1 implementations through precompile 1.
func BenchmarkRecover(b *testing.B) {
	key, err := crypto.HexToECDSA("0000000000000000000000000000000000000000000000000000000000000001")
	if err != nil {
		b.Fatal(err)
	}
	hash := crypto.Keccak256([]byte("Guillotine"))
	sig, err := crypto.Sign(hash, key)
	if err != nil {
		b.Fatal(err)
	}
	input := make([]byte, 128)
	copy(input, hash)
	input[63] = 27 + sig[64]
	copy(input[64:], sig[:64])
	addr := crypto.PubkeyToAddress(key.PublicKey)
	pc := activePrecompiledContracts(params.Rules{})[common.Address{19: 1}]
	for b.Loop() {
		v, err := pc.Run(input)
		if err != nil || len(v) != 32 || !bytes.Equal(v[12:], addr[:]) {
			b.Fatal("recovery mismatch", err)
		}
	}
}
