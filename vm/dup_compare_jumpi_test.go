package vm

import (
	"bytes"
	"encoding/binary"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/holiman/uint256"
)

// Each exit returns a branch marker followed by the original top 16 words.
// This makes a stack-pointer error visible even when the branch is correct.
func dupBranchExit(marker byte) []byte {
	code := []byte{byte(PUSH1), marker, byte(PUSH0), byte(MSTORE)}
	for i := 1; i <= 16; i++ {
		code = append(code, byte(PUSH2), byte(i*32>>8), byte(i*32), byte(MSTORE))
	}
	return append(code, byte(PUSH2), 2, 32, byte(PUSH0), byte(RETURN))
}

func TestDupCompareJumpi(t *testing.T) {
	rng := rand.New(rand.NewPCG(1227, 17))
	for _, tc := range []struct {
		height int
		order  string
	}{{16, "ascending"}, {16, "descending"}, {16, "equal"}, {1022, "random"}, {1023, "random"}, {1024, "random"}} {
		// A zero prefix sets the height cheaply. The high and low bytes
		// disagree on ordering so truncation cannot pass the ordered cases.
		code := bytes.Repeat([]byte{byte(PUSH0)}, tc.height-16)
		var words [16][32]byte
		for i := range words {
			w := &words[i]
			switch tc.order {
			case "ascending":
				w[0], w[31] = byte(i*16), byte(15-i)
			case "descending":
				w[0], w[31] = byte((15-i)*16), byte(i)
			case "equal":
				w[0] = 0xff
			case "random":
				for j := 0; j < 32; j += 8 {
					binary.BigEndian.PutUint64(w[j:], rng.Uint64())
				}
			}
			code = append(code, byte(PUSH32))
			code = append(code, w[:]...)
		}
		code = append(code, byte(JUMPDEST))
		for a := 1; a <= 16; a++ {
			for b := 1; b <= 16; b++ {
				// Model each DUP against the slice as it exists at that step.
				stack := append(words[:], words[len(words)-a])
				stack = append(stack, stack[len(stack)-b])
				cmp := bytes.Compare(stack[17][:], stack[16][:])
				for _, op := range []OpCode{LT, GT, EQ} {
					taken := op == LT && cmp < 0 || op == GT && cmp > 0 || op == EQ && cmp == 0
					program := append(code, byte(DUP1)+byte(a-1), byte(DUP1)+byte(b-1), byte(op), byte(PUSH2), 0, 0, byte(JUMPI))
					program = append(program, dupBranchExit(0)...)
					binary.BigEndian.PutUint16(program[len(code)+4:], uint16(len(program)))
					program = append(program, byte(JUMPDEST))
					program = append(program, dupBranchExit(1)...)
					want := make([]byte, 32)
					if taken {
						want[31] = 1
					}
					for i := len(words) - 1; i >= 0; i-- {
						want = append(want, words[i][:]...)
					}
					// Setup, two DUPs + compare + PUSH2 + JUMPI, marker,
					// 16 stores, RETURN arguments and 17 words of memory.
					gas := 2*(tc.height-16) + 16*3 + 1 + 22 + 8 + 16*6 + 5 + 17*3
					if taken {
						gas++ // target JUMPDEST
					}
					for _, tier := range []Tier{Adaptive, Tier0, Tier1} {
						e := &EVM{Config: Config{Tier: tier}, table: &osakaInstructionSet}
						c := NewContract(common.Address{}, common.Address{}, new(uint256.Int), 10000)
						// Each EVM sees one program. A nonzero key retains its schedule.
						c.SetCallCode(common.Hash{1}, program)
						out, err := e.Run(c, nil, false)
						if tier == Tier1 && (c.schedule == nil || !slices.ContainsFunc(c.schedule.items, func(it DispatchItem) bool {
							return it.op == dupCompareJumpi
						})) {
							t.Fatalf("missing fusion height=%d DUP%d DUP%d %v", tc.height, a, b, op)
						}
						if tc.height > 1022 {
							if _, ok := err.(*ErrStackOverflow); !ok || len(out) != 0 {
								t.Fatalf("tier=%d height=%d DUP%d DUP%d %v: want stack overflow, got %v output=%x", tier, tc.height, a, b, op, err, out)
							}
						} else if err != nil || !bytes.Equal(out, want) || c.Gas != 10000-uint64(gas) {
							t.Fatalf("tier=%d height=%d order=%s DUP%d DUP%d %v taken=%t: err=%v gas left=%d want=%d output=%x want=%x",
								tier, tc.height, tc.order, a, b, op, taken, err, c.Gas, 10000-gas, out, want)
						}
						e.Release()
					}
				}
			}
		}
	}
}
