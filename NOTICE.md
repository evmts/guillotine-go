The opcode definitions, gas tables, call and creation semantics, and transaction
transition in `vm` and `transition` are adapted from go-ethereum v1.16.9.
Files carrying the go-ethereum copyright header are licensed under LGPL-3.0-or-later.
The incorporated GPLv3 terms and the LGPLv3 additional permissions accompany the source. [GPLv3](vm/COPYING) · [LGPLv3](vm/COPYING.LESSER)
The pinned upstream module supplies cryptographic precompiles, trie state,
transaction decoding, and RLP. Original Guillotine Go code uses the root MIT license.

The unrolled amd64 Keccak-f[1600] assembly in `vm/keccak_amd64.s` comes from Go 1.26.0's `crypto/internal/fips140/sha3` package. [Go Authors' BSD license](vm/LICENSE.keccak)

The AVX2 Keccak-f[1600] round in `vm/keccak_avx2_amd64.s` adapts the CRYPTOGAMS permutation distributed by XKCP. [Upstream assembly](https://github.com/XKCP/XKCP/blob/master/lib/low/KeccakP-1600/AVX2/KeccakP-1600-AVX2.s) · [CRYPTOGAMS license](vm/LICENSE.keccak-avx2)
