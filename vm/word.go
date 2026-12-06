package vm

import (
	"github.com/holiman/uint256"
	"math/bits"
)

// U256 stores one stack word, least significant limb first.
type U256 [4]uint64

func (x U256) add(y U256) (z U256) {
	var carry uint64
	z[0], carry = bits.Add64(x[0], y[0], 0)
	z[1], carry = bits.Add64(x[1], y[1], carry)
	z[2], carry = bits.Add64(x[2], y[2], carry)
	z[3], _ = bits.Add64(x[3], y[3], carry)
	return
}
func (x U256) sub(y U256) (z U256) {
	var borrow uint64
	z[0], borrow = bits.Sub64(x[0], y[0], 0)
	z[1], borrow = bits.Sub64(x[1], y[1], borrow)
	z[2], borrow = bits.Sub64(x[2], y[2], borrow)
	z[3], _ = bits.Sub64(x[3], y[3], borrow)
	return
}
func (x U256) mul(y U256) (z U256) {
	hi, lo := bits.Mul64(x[0], y[0])
	if x[1]|x[2]|x[3]|y[1]|y[2]|y[3] == 0 {
		return U256{lo, hi}
	}
	for i := 0; i < 4; i++ {
		var carry uint64
		for j := 0; j < 4-i; j++ {
			hi, lo = bits.Mul64(x[i], y[j])
			lo, c := bits.Add64(lo, z[i+j], 0)
			hi += c
			lo, c = bits.Add64(lo, carry, 0)
			z[i+j], carry = lo, hi+c
		}
	}
	return
}
func (x U256) div(y U256, remainder bool) (z U256) {
	if y[1]|y[2]|y[3] == 0 {
		if y[0] == 0 {
			return z
		}
		var r uint64
		for i := 3; i >= 0; i-- {
			z[i], r = bits.Div64(r, x[i], y[0])
		}
		if remainder {
			return U256{r}
		}
		return z
	}
	a, b := (*uint256.Int)(&x), (*uint256.Int)(&y)
	if remainder {
		(*uint256.Int)(&z).Mod(a, b)
	} else {
		(*uint256.Int)(&z).Div(a, b)
	}
	return
}
