package vm

import (
	"bytes"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/holiman/uint256"
	"math/big"
	"math/rand/v2"
	"testing"
	"unsafe"
)

func TestWordArithmetic(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 9))
	mask := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 256), big.NewInt(1))
	for i := 0; i < 3000; i++ {
		var x, y U256
		for j := range x {
			x[j] = r.Uint64()
			y[j] = r.Uint64()
		}
		if i%2 == 0 {
			y = U256{r.Uint64()}
		}
		if i%19 == 0 {
			y = U256{}
		}
		a, b := (*uint256.Int)(&x).ToBig(), (*uint256.Int)(&y).ToBig()
		q, rem := new(big.Int), new(big.Int)
		if b.Sign() != 0 {
			q.QuoRem(a, b, rem)
		}
		for _, v := range []struct {
			got  U256
			want *big.Int
		}{{x.add(y), new(big.Int).Add(a, b)}, {x.sub(y), new(big.Int).Sub(a, b)}, {x.mul(y), new(big.Int).Mul(a, b)}, {x.div(y, false), q}, {x.div(y, true), rem}} {
			if (*uint256.Int)(&v.got).ToBig().Cmp(v.want.And(v.want, mask)) != 0 {
				t.Fatalf("word mismatch %x %x", x, y)
			}
		}
	}
}
func TestJumpProof(t *testing.T) {
	r := rand.New(rand.NewPCG(17, 21))
	for n := 1; n < 800; n += 7 {
		code := make([]byte, n)
		boundary := make([]bool, n)
		for i := range code {
			code[i] = byte(0x58 + r.IntN(42))
		}
		for pc := 0; pc < n; {
			boundary[pc] = true
			pc += 1 + pushSize(OpCode(code[pc]))
		}
		for i := range code {
			if instructionBoundary(code, i) != boundary[i] {
				t.Fatalf("boundary at %d in %x", i, code)
			}
		}
	}
}
func TestExecutionTiers(t *testing.T) {
	if unsafe.Sizeof(DispatchItem{}) != 16 {
		t.Fatal("dispatch item layout changed")
	}
	for _, tier := range []Tier{Adaptive, Tier0, Tier1} {
		evm := &EVM{Config: Config{Tier: tier}, table: &osakaInstructionSet}
		for _, tc := range []struct {
			code  []byte
			gas   uint64
			want  byte
			fault bool
		}{
			{[]byte{0x60, 3, 0x60, 4, 2, 0x5f, 0x52, 0x60, 32, 0x5f, 0xf3}, 100, 12, false},
			{[]byte{0x60, 3, 0x56, 0x5b, 0x60, 1, 0x5f, 0x52, 0x60, 32, 0x5f, 0xf3}, 100, 1, false},
			{[]byte{0x60, 4, 0x56, 0x60, 0x5b}, 100, 0, true},
			{[]byte{0x5f, 0x60, 0xff, 0x57, 0}, 15, 0, false},
			{[]byte{0x60, 1, 0x60, 2, 1}, 8, 0, true},
			{[]byte{0x5f, 1}, 100, 0, true},
		} {
			c := NewContract(common.Address{}, common.Address{}, new(uint256.Int), tc.gas)
			c.SetCallCode(crypto.Keccak256Hash(tc.code), tc.code)
			out, err := evm.Run(c, nil, false)
			if (err != nil) != tc.fault {
				t.Fatalf("tier=%d code=%x err=%v", tier, tc.code, err)
			}
			if tc.want != 0 && !bytes.Equal(out, common.LeftPadBytes([]byte{tc.want}, 32)) {
				t.Fatalf("tier=%d output=%x", tier, out)
			}
		}
	}
}
