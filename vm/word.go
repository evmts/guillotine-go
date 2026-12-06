package vm

import (
	"encoding/binary"
	"math/bits"
	"unsafe"

	"github.com/holiman/uint256"
)

// U256 stores one stack word, least significant limb first.
type U256 [4]uint64

func (x U256) add(y U256) (z U256) {
	z.sum(&x, &y)
	return
}
func (x U256) sub(y U256) (z U256) {
	z.diff(&x, &y)
	return
}
func (x U256) mul(y U256) (z U256) {
	z.product(&x, &y)
	return
}
func (x U256) div(y U256, remainder bool) (z U256) {
	if remainder {
		z.remainder(&x, &y)
	} else {
		z.quotient(&x, &y)
	}
	return
}

// The three-operand forms below accept aliased operands.

func (z *U256) sum(x, y *U256) {
	var c uint64
	z[0], c = bits.Add64(x[0], y[0], 0)
	z[1], c = bits.Add64(x[1], y[1], c)
	z[2], c = bits.Add64(x[2], y[2], c)
	z[3], _ = bits.Add64(x[3], y[3], c)
}
func (z *U256) diff(x, y *U256) {
	var b uint64
	z[0], b = bits.Sub64(x[0], y[0], 0)
	z[1], b = bits.Sub64(x[1], y[1], b)
	z[2], b = bits.Sub64(x[2], y[2], b)
	z[3], _ = bits.Sub64(x[3], y[3], b)
}
func (z *U256) product(x, y *U256) {
	x0, x1, x2, x3 := x[0], x[1], x[2], x[3]
	y0, y1, y2, y3 := y[0], y[1], y[2], y[3]
	h0, l0 := bits.Mul64(x0, y0)
	if x1|x2|x3|y1|y2|y3 == 0 {
		*z = U256{l0, h0}
		return
	}
	h1a, l1a := bits.Mul64(x0, y1)
	h1b, l1b := bits.Mul64(x1, y0)
	r1, c1 := bits.Add64(h0, l1a, 0)
	r1, c2 := bits.Add64(r1, l1b, 0)
	h2a, l2a := bits.Mul64(x0, y2)
	h2b, l2b := bits.Mul64(x1, y1)
	h2c, l2c := bits.Mul64(x2, y0)
	r2, c3 := bits.Add64(h1a, h1b, c1)
	r2, c4 := bits.Add64(r2, l2a, c2)
	r2, c5 := bits.Add64(r2, l2b, 0)
	r2, c6 := bits.Add64(r2, l2c, 0)
	r3 := h2a + h2b + h2c + c3 + c4 + c5 + c6 + x0*y3 + x1*y2 + x2*y1 + x3*y0
	*z = U256{l0, r1, r2, r3}
}

// short divides x by one nonzero limb. It skips leading zero limbs, and a
// leading limb below the divisor becomes the first remainder for free.
func (x *U256) short(d uint64) (q U256, r uint64) {
	i := 3
	for i >= 0 && x[i] == 0 {
		i--
	}
	if i >= 0 && x[i] < d {
		r = x[i]
		i--
	}
	for ; i >= 0; i-- {
		q[i], r = bits.Div64(r, x[i], d)
	}
	return
}
func (z *U256) quotient(x, y *U256) {
	if y[1]|y[2]|y[3] == 0 {
		if y[0] == 0 {
			*z = U256{}
			return
		}
		*z, _ = x.short(y[0])
		return
	}
	a, b := *x, *y
	(*uint256.Int)(z).Div((*uint256.Int)(&a), (*uint256.Int)(&b))
}
func (z *U256) remainder(x, y *U256) {
	if y[1]|y[2]|y[3] == 0 {
		if y[0] == 0 {
			*z = U256{}
			return
		}
		_, r := x.short(y[0])
		*z = U256{r}
		return
	}
	a, b := *x, *y
	(*uint256.Int)(z).Mod((*uint256.Int)(&a), (*uint256.Int)(&b))
}

// set copies a word limb by limb. A whole-array assignment between two
// pointers that may alias compiles to a memmove call.
func (z *U256) set(x *U256) {
	z[0], z[1], z[2], z[3] = x[0], x[1], x[2], x[3]
}
func (x *U256) zero() bool { return x[0]|x[1]|x[2]|x[3] == 0 }

// less reports x < y as 0 or 1.
func (x *U256) less(y *U256) uint64 {
	_, b := bits.Sub64(x[0], y[0], 0)
	_, b = bits.Sub64(x[1], y[1], b)
	_, b = bits.Sub64(x[2], y[2], b)
	_, b = bits.Sub64(x[3], y[3], b)
	return b
}
func (x *U256) equal(y *U256) bool {
	return (x[0]^y[0])|(x[1]^y[1])|(x[2]^y[2])|(x[3]^y[3]) == 0
}
func flag(b bool) U256 {
	if b {
		return U256{1}
	}
	return U256{}
}

// slot addresses the n-th word below a stack pointer; slot(sp, 1) is the top.
func slot(sp unsafe.Pointer, n int) *U256 { return (*U256)(unsafe.Add(sp, -32*n)) }

// loadWord reads the 32 big-endian bytes at p.
func (z *U256) loadWord(p unsafe.Pointer) {
	b := (*[32]byte)(p)
	z[3] = binary.BigEndian.Uint64(b[0:8])
	z[2] = binary.BigEndian.Uint64(b[8:16])
	z[1] = binary.BigEndian.Uint64(b[16:24])
	z[0] = binary.BigEndian.Uint64(b[24:32])
}

// storeWord writes the word as 32 big-endian bytes at p.
func (x *U256) storeWord(p unsafe.Pointer) {
	b := (*[32]byte)(p)
	binary.BigEndian.PutUint64(b[0:8], x[3])
	binary.BigEndian.PutUint64(b[8:16], x[2])
	binary.BigEndian.PutUint64(b[16:24], x[1])
	binary.BigEndian.PutUint64(b[24:32], x[0])
}
func (z *U256) setAddress(a *[20]byte) {
	*z = U256{binary.BigEndian.Uint64(a[12:]), binary.BigEndian.Uint64(a[4:]), uint64(binary.BigEndian.Uint32(a[:])), 0}
}

// A one-limb constant is normalized once during analysis. The other limbs
// hold its Möller–Granlund reciprocal and normalization shift.
func prepareDivisor(d uint64) U256 {
	shift := uint(bits.LeadingZeros64(d))
	d <<= shift
	recip, _ := bits.Div64(^d, ^uint64(0), d)
	return U256{d, recip, uint64(shift)}
}
func (z *U256) divPrepared(divisor *U256) {
	d, v, shift := divisor[0], divisor[1], divisor[2]
	i := 3
	for i > 0 && z[i] == 0 {
		i--
	}
	rem := z[i] >> (64 - shift)
	for ; i >= 0; i-- {
		x := z[i] << shift
		if i > 0 {
			x |= z[i-1] >> (64 - shift)
		}
		hi, lo := bits.Mul64(v, rem)
		lo, carry := bits.Add64(lo, x, 0)
		q := hi + rem + carry + 1
		rem = x - q*d
		if rem > lo {
			q--
			rem += d
		}
		if rem >= d {
			q++
			rem -= d
		}
		z[i] = q
	}
}
