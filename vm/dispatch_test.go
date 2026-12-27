package vm

import (
	"bytes"
	"fmt"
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
			if y[1]|y[2]|y[3] == 0 {
				d := prepareDivisor(y[0])
				z := x
				z.divPrepared(&d)
				if (*uint256.Int)(&z).ToBig().Cmp(q) != 0 {
					t.Fatalf("prepared division %x / %x = %x, want %x", x, y, z, q)
				}
			}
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

func TestMemoryFusions(t *testing.T) {
	patterns := []struct {
		ops []byte
		tag uint16
	}{
		{[]byte{0x80, 0x01, 0x51}, dupAddMload},
		{[]byte{0x51, 0x60, 0x04, 0x1d}, mloadSar},
		{append(append([]byte{0x73}, bytes.Repeat([]byte{0xff}, 20)...), 0x16), andK},
		{[]byte{0x60, 0x40, 0x51, 0x01}, mloadK},
		{[]byte{0x60, 0x07, 0x90, 0x04}, divRecipK},
		{[]byte{0x60, 0x07, 0x90, 0x03}, subK},
		{[]byte{0x80, 0x15, 0x61, 0x00, 0x00, 0x57}, dupJumpi},
		{[]byte{0x80, 0x10, 0x15, 0x61, 0x00, 0x00, 0x57}, ltJumpi},
		{[]byte{0x80, 0x91, 0x50}, swapPop},
		{[]byte{0x80, 0x91, 0x02}, dupSwapMul},
		{[]byte{0x80, 0x91, 0x01}, dupSwapAdd},
		{[]byte{0x80, 0x81, 0x10, 0x60, 0, 0x57}, dupCompareJumpi},
	}
	for _, tc := range patterns {
		// Store 0x80 at word zero, leave an offset on the stack, apply the
		// sequence and return the resulting word.
		code := append([]byte{0x60, 0x80, 0x5f, 0x52, 0x5f, 0x5b}, tc.ops...)
		code = append(code, 0x5f, 0x52, 0x60, 32, 0x5f, 0xf3)
		sched := newSchedule(code, &osakaInstructionSet)
		scheduleEntry(silent{}, sched, 0, true)
		found := false
		for _, it := range sched.items {
			found = found || it.op == tc.tag
		}
		if !found {
			t.Fatalf("missing fusion in %x", code)
		}
		for _, gas := range []uint64{12, 21, 31, 1000} {
			var left uint64
			var got []byte
			var fault error
			for _, tier := range []Tier{Tier0, Tier1} {
				e := &EVM{Config: Config{Tier: tier}, table: &osakaInstructionSet}
				c := NewContract(common.Address{}, common.Address{}, new(uint256.Int), gas)
				c.SetCallCode(crypto.Keccak256Hash(code), code)
				out, err := e.Run(c, nil, false)
				e.Release()
				if tier == Tier0 {
					got, left, fault = out, c.Gas, err
					continue
				}
				if fmt.Sprint(err) != fmt.Sprint(fault) || !bytes.Equal(got, out) || (err == nil && c.Gas != left) {
					t.Fatalf("tier mismatch code=%x gas=%d: %v, %v", code, gas, err, fault)
				}
			}
		}
	}
}

// Random programs over the opcodes the compiled loop handles inline must
// behave identically in the baseline loop: same error, output and gas.
func TestTierEquivalence(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 5))
	plain := []OpCode{POP, ADD, SUB, MUL, DIV, MOD, SDIV, SMOD, ADDMOD, MULMOD, SIGNEXTEND, LT, GT, SLT, SGT, EQ, ISZERO, AND, OR, XOR, NOT, BYTE, SHL, SHR, SAR,
		MLOAD, MSTORE, MSTORE8, MSIZE, GAS, PC, JUMPDEST, CALLDATALOAD, CALLDATASIZE, CALLVALUE, CALLER, ADDRESS, RETURNDATASIZE, PUSH0, MCOPY,
		DUP1, DUP2, DUP3, DUP4, DUP5, SWAP1, SWAP2, SWAP3, SWAP4, ISZERO, ADD, SUB, DUP1, DUP2, SWAP1, POP, JUMPDEST, LT, GT, EQ}
	input := bytes.Repeat([]byte{0xa5, 0x01}, 40)
	for round := 0; round < 4000; round++ {
		var code []byte
		var dests, jumps []int
		for i := 0; i < 6; i++ {
			code = append(code, byte(PUSH1), byte(r.IntN(70)))
		}
		for n := 5 + r.IntN(60); n > 0; n-- {
			switch k := r.IntN(10); {
			case k < 3:
				code = append(code, byte(PUSH1), byte(r.IntN(256)))
				if r.IntN(4) == 0 {
					code[len(code)-1] = byte(r.IntN(8) * 32)
				}
			case k == 3:
				size := 1 + r.IntN(32)
				code = append(code, byte(PUSH1)+byte(size-1))
				for ; size > 0; size-- {
					code = append(code, byte(r.Uint32()))
				}
			case k == 4:
				// A two-byte destination, patched once the layout is known.
				jumps = append(jumps, len(code)+1)
				code = append(code, byte(PUSH2), 0, 0, byte(JUMPI)-byte(r.IntN(8)/7))
			default:
				op := plain[r.IntN(len(plain))]
				if op == JUMPDEST {
					dests = append(dests, len(code))
				}
				code = append(code, byte(op))
			}
		}
		code = append(code, byte(PUSH0), byte(MSTORE), byte(PUSH1), 64, byte(PUSH0), byte(RETURN)+byte(r.IntN(2)*10))
		for _, at := range jumps {
			dest := r.IntN(len(code) + 3)
			if len(dests) > 0 && r.IntN(4) != 0 {
				dest = dests[r.IntN(len(dests))]
			}
			code[at], code[at+1] = byte(dest>>8), byte(dest)
		}
		gas := uint64(20 + r.IntN(3000))
		hash := crypto.Keccak256Hash(code)
		var want string
		for _, tier := range []Tier{Tier0, Tier1, Adaptive, Adaptive, Adaptive, Adaptive} {
			e := &EVM{Config: Config{Tier: tier}, table: &osakaInstructionSet}
			var got string
			for range 1 + 3*int(1-tier%2) {
				c := NewContract(common.Address{1}, common.Address{2}, uint256.NewInt(7), gas)
				c.SetCallCode(hash, code)
				out, err := e.Run(c, input, false)
				got = fmt.Sprintf("%v %x", err, out)
				if err == nil || err == ErrExecutionReverted {
					got += fmt.Sprint(" ", c.Gas)
				}
				if tier != Tier0 && got != want {
					t.Fatalf("round %d tier %d code %x gas %d:\n got %s\nwant %s", round, tier, code, gas, got, want)
				}
			}
			e.Release()
			want = got
		}
	}
}

func TestColdFrameAllocations(t *testing.T) {
	e := &EVM{Config: Config{Tier: Tier0}, table: &osakaInstructionSet}
	defer e.Release()
	c := NewContract(common.Address{}, common.Address{}, new(uint256.Int), 100)
	c.SetCallCode(common.Hash{}, []byte{0x60, 0x01, 0x60, 0x02, 0x01, 0x5f, 0x52, 0x00})
	allocations := testing.AllocsPerRun(100, func() {
		c.Gas = 100
		if _, err := e.Run(c, nil, false); err != nil {
			t.Fatal(err)
		}
	})
	if allocations != 0 {
		t.Fatalf("cold execution with reusable slab allocated %.1f objects", allocations)
	}
}

func TestMCOPYTierEquivalence(t *testing.T) {
	word := make([]byte, 32)
	for i := range word {
		word[i] = byte(i + 1)
	}
	// PUSH32, PUSH0, MSTORE cost 11 including the first memory word.
	init := append(append([]byte{0x7f}, word...), 0x5f, 0x52)
	// Size zero, PUSH32 max, DUP1, MCOPY. Neither offset expands memory.
	zero := append([]byte{0x5f, 0x7f}, bytes.Repeat([]byte{0xff}, 32)...)
	zero = append(zero, 0x80, 0x5e)
	for _, tc := range []struct {
		name string
		ops  []byte
		want []byte
		gas  uint64
	}{
		{"overlap", []byte{0x60, 32, 0x5f, 0x60, 1, 0x5e}, append([]byte{1}, word...), 11 + 8 + 6 + 3 + 5},
		{"zero at maximum offsets", zero, word, 11 + 8 + 3 + 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code := append(bytes.Clone(init), tc.ops...)
			code = append(code, 0x60, byte(len(tc.want)), 0x5f, 0xf3)
			for _, tier := range []Tier{Tier0, Tier1} {
				e := &EVM{Config: Config{Tier: tier}, table: &osakaInstructionSet}
				c := NewContract(common.Address{}, common.Address{}, new(uint256.Int), tc.gas)
				c.SetCallCode(crypto.Keccak256Hash(code), code)
				out, err := e.Run(c, nil, false)
				e.Release()
				if err != nil || c.Gas != 0 || !bytes.Equal(out, tc.want) {
					t.Fatalf("tier %v: output %x, gas left %d, error %v", tier, out, c.Gas, err)
				}
			}
		})
	}
}
