//go:build amd64 && !purego

package vm

import (
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"math/rand/v2"
	"testing"
)

func TestFixedKeccak(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for i := 0; i < 512; i++ {
		data := make([]byte, 32+32*(i%2))
		for j := range data {
			data[j] = byte(rng.Uint32())
		}
		var out common.Hash
		if !fixedKeccak(data, &out) || out != crypto.Keccak256Hash(data) {
			t.Fatalf("keccak(%x) = %x", data, out)
		}
	}
}
func BenchmarkFixedKeccak(b *testing.B) {
	var in [64]byte
	var out common.Hash
	for b.Loop() {
		fixedKeccak(in[:], &out)
		copy(in[:32], out[:])
	}
}
