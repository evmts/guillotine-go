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

func TestFixedKeccakUnsupportedLengths(t *testing.T) {
	for _, size := range []int{0, 1, 31, 33, 63, 65, 135, 136, 137, 200} {
		want := common.Hash{0: 0xa5, 31: 0x5a}
		out := want
		if fixedKeccak(make([]byte, size), &out) {
			t.Fatalf("fixedKeccak accepted input length %d", size)
		}
		if out != want {
			t.Fatalf("fixedKeccak changed output for input length %d: got %x, want %x", size, out, want)
		}
	}
}
