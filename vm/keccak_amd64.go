//go:build amd64 && !purego

package vm

import (
	"github.com/ethereum/go-ethereum/common"
	"golang.org/x/sys/cpu"
)

//go:noescape
func keccakF1600(a *[200]byte)

//go:noescape
func keccakDigestAVX2(packed *[200]byte)

// Both EVM mapping preimages fit a single 136-byte legacy Keccak rate block.
func fixedKeccak(data []byte, out *common.Hash) bool {
	if len(data) != 32 && len(data) != 64 {
		return false
	}
	if cpu.X86.HasAVX2 {
		var packed [200]byte
		copy(packed[:32], data[:32])
		if len(data) == 32 {
			packed[32] = 1
		} else {
			copy(packed[32:40], data[32:40])
			copy(packed[7*8:8*8], data[40:48])
			copy(packed[21*8:22*8], data[48:56])
			copy(packed[10*8:11*8], data[56:64])
			packed[15*8] = 1
		}
		packed[9*8+7] = 0x80
		keccakDigestAVX2(&packed)
		copy(out[:], packed[:32])
		return true
	}
	var state [200]byte
	copy(state[:], data)
	state[len(data)] = 1
	state[135] = 0x80
	keccakF1600(&state)
	copy(out[:], state[:32])
	return true
}
