// Copyright (c) 2006-2017, CRYPTOGAMS by <appro@openssl.org>
// Copyright (c) 2017 Ronny Van Keer. All rights reserved.
// Adapted from XKCP's KeccakP-1600-AVX2.s. See LICENSE.keccak-avx2.

//go:build amd64 && !purego

#include "textflag.h"

// The packed lane order puts the four nonzero columns into Y1, Y3..Y6
// and the four remaining lanes of column zero into Y2. Y0 broadcasts A00.
// One theta/rho/pi/chi/iota round keeps all 25 lanes in registers.
#define ROUND(offset)  \
	VPSHUFD $0x4e, Y2, Y13; \
	VPXOR Y3, Y5, Y12; \
	VPXOR Y6, Y4, Y9; \
	VPXOR Y1, Y12, Y12; \
	VPXOR Y9, Y12, Y12; \
	VPERMQ $0x93, Y12, Y11; \
	VPXOR Y2, Y13, Y13; \
	VPERMQ $0x4e, Y13, Y7; \
	VPSRLQ $63, Y12, Y8; \
	VPADDQ Y12, Y12, Y9; \
	VPOR Y9, Y8, Y8; \
	VPERMQ $0x39, Y8, Y15; \
	VPXOR Y11, Y8, Y14; \
	VPERMQ $0x0, Y14, Y14; \
	VPXOR Y0, Y13, Y13; \
	VPXOR Y7, Y13, Y13; \
	VPSRLQ $63, Y13, Y7; \
	VPADDQ Y13, Y13, Y8; \
	VPOR Y7, Y8, Y8; \
	VPXOR Y14, Y2, Y2; \
	VPXOR Y14, Y0, Y0; \
	VPBLENDD $0xc0, Y8, Y15, Y15; \
	VPBLENDD $0x3, Y13, Y11, Y11; \
	VPXOR Y11, Y15, Y15; \
	VPSLLVQ 0(R8), Y2, Y10; \
	VPSRLVQ 0(R9), Y2, Y2; \
	VPOR Y10, Y2, Y2; \
	VPXOR Y15, Y3, Y3; \
	VPSLLVQ 64(R8), Y3, Y11; \
	VPSRLVQ 64(R9), Y3, Y3; \
	VPOR Y11, Y3, Y3; \
	VPXOR Y15, Y4, Y4; \
	VPSLLVQ 96(R8), Y4, Y12; \
	VPSRLVQ 96(R9), Y4, Y4; \
	VPOR Y12, Y4, Y4; \
	VPXOR Y15, Y5, Y5; \
	VPSLLVQ 128(R8), Y5, Y13; \
	VPSRLVQ 128(R9), Y5, Y5; \
	VPOR Y13, Y5, Y5; \
	VPXOR Y15, Y6, Y6; \
	VPERMQ $0x8d, Y2, Y10; \
	VPERMQ $0x8d, Y3, Y11; \
	VPSLLVQ 160(R8), Y6, Y14; \
	VPSRLVQ 160(R9), Y6, Y8; \
	VPOR Y14, Y8, Y8; \
	VPXOR Y15, Y1, Y1; \
	VPERMQ $0x1b, Y4, Y12; \
	VPERMQ $0x72, Y5, Y13; \
	VPSLLVQ 32(R8), Y1, Y15; \
	VPSRLVQ 32(R9), Y1, Y9; \
	VPOR Y15, Y9, Y9; \
	VPSRLDQ $8, Y8, Y14; \
	VPANDN Y14, Y8, Y7; \
	VPBLENDD $0xc, Y13, Y9, Y3; \
	VPBLENDD $0xc, Y9, Y11, Y15; \
	VPBLENDD $0xc, Y11, Y10, Y5; \
	VPBLENDD $0xc, Y10, Y9, Y14; \
	VPBLENDD $0x30, Y11, Y3, Y3; \
	VPBLENDD $0x30, Y12, Y15, Y15; \
	VPBLENDD $0x30, Y9, Y5, Y5; \
	VPBLENDD $0x30, Y13, Y14, Y14; \
	VPBLENDD $0xc0, Y12, Y3, Y3; \
	VPBLENDD $0xc0, Y13, Y15, Y15; \
	VPBLENDD $0xc0, Y13, Y5, Y5; \
	VPBLENDD $0xc0, Y11, Y14, Y14; \
	VPANDN Y15, Y3, Y3; \
	VPANDN Y14, Y5, Y5; \
	VPBLENDD $0xc, Y9, Y12, Y6; \
	VPBLENDD $0xc, Y12, Y10, Y15; \
	VPXOR Y10, Y3, Y3; \
	VPBLENDD $0x30, Y10, Y6, Y6; \
	VPBLENDD $0x30, Y11, Y15, Y15; \
	VPXOR Y12, Y5, Y5; \
	VPBLENDD $0xc0, Y11, Y6, Y6; \
	VPBLENDD $0xc0, Y9, Y15, Y15; \
	VPANDN Y15, Y6, Y6; \
	VPXOR Y13, Y6, Y6; \
	VPERMQ $0x1e, Y8, Y4; \
	VPBLENDD $0x30, Y0, Y4, Y15; \
	VPERMQ $0x39, Y8, Y1; \
	VPBLENDD $0xc0, Y0, Y1, Y1; \
	VPANDN Y15, Y1, Y1; \
	VPBLENDD $0xc, Y12, Y11, Y2; \
	VPBLENDD $0xc, Y11, Y13, Y14; \
	VPBLENDD $0x30, Y13, Y2, Y2; \
	VPBLENDD $0x30, Y10, Y14, Y14; \
	VPBLENDD $0xc0, Y10, Y2, Y2; \
	VPBLENDD $0xc0, Y12, Y14, Y14; \
	VPANDN Y14, Y2, Y2; \
	VPXOR Y9, Y2, Y2; \
	VPERMQ $0x0, Y7, Y7; \
	VPERMQ $0x1b, Y3, Y3; \
	VPERMQ $0x8d, Y5, Y5; \
	VPERMQ $0x72, Y6, Y6; \
	VPBLENDD $0xc, Y10, Y13, Y4; \
	VPBLENDD $0xc, Y13, Y12, Y14; \
	VPBLENDD $0x30, Y12, Y4, Y4; \
	VPBLENDD $0x30, Y9, Y14, Y14; \
	VPBLENDD $0xc0, Y9, Y4, Y4; \
	VPBLENDD $0xc0, Y10, Y14, Y14; \
	VPANDN Y14, Y4, Y4; \
	VPXOR Y7, Y0, Y0; \
	VPXOR Y8, Y1, Y1; \
	VPXOR Y11, Y4, Y4; \
	VPBROADCASTQ offset(AX), Y15; \
	VPXOR Y15, Y0, Y0

DATA rotateLeft<>+0(SB)/8, $3
DATA rotateLeft<>+8(SB)/8, $18
DATA rotateLeft<>+16(SB)/8, $36
DATA rotateLeft<>+24(SB)/8, $41
DATA rotateLeft<>+32(SB)/8, $1
DATA rotateLeft<>+40(SB)/8, $62
DATA rotateLeft<>+48(SB)/8, $28
DATA rotateLeft<>+56(SB)/8, $27
DATA rotateLeft<>+64(SB)/8, $45
DATA rotateLeft<>+72(SB)/8, $6
DATA rotateLeft<>+80(SB)/8, $56
DATA rotateLeft<>+88(SB)/8, $39
DATA rotateLeft<>+96(SB)/8, $10
DATA rotateLeft<>+104(SB)/8, $61
DATA rotateLeft<>+112(SB)/8, $55
DATA rotateLeft<>+120(SB)/8, $8
DATA rotateLeft<>+128(SB)/8, $2
DATA rotateLeft<>+136(SB)/8, $15
DATA rotateLeft<>+144(SB)/8, $25
DATA rotateLeft<>+152(SB)/8, $20
DATA rotateLeft<>+160(SB)/8, $44
DATA rotateLeft<>+168(SB)/8, $43
DATA rotateLeft<>+176(SB)/8, $21
DATA rotateLeft<>+184(SB)/8, $14
GLOBL rotateLeft<>(SB), RODATA|NOPTR, $192

DATA rotateRight<>+0(SB)/8, $61
DATA rotateRight<>+8(SB)/8, $46
DATA rotateRight<>+16(SB)/8, $28
DATA rotateRight<>+24(SB)/8, $23
DATA rotateRight<>+32(SB)/8, $63
DATA rotateRight<>+40(SB)/8, $2
DATA rotateRight<>+48(SB)/8, $36
DATA rotateRight<>+56(SB)/8, $37
DATA rotateRight<>+64(SB)/8, $19
DATA rotateRight<>+72(SB)/8, $58
DATA rotateRight<>+80(SB)/8, $8
DATA rotateRight<>+88(SB)/8, $25
DATA rotateRight<>+96(SB)/8, $54
DATA rotateRight<>+104(SB)/8, $3
DATA rotateRight<>+112(SB)/8, $9
DATA rotateRight<>+120(SB)/8, $56
DATA rotateRight<>+128(SB)/8, $62
DATA rotateRight<>+136(SB)/8, $49
DATA rotateRight<>+144(SB)/8, $39
DATA rotateRight<>+152(SB)/8, $44
DATA rotateRight<>+160(SB)/8, $20
DATA rotateRight<>+168(SB)/8, $21
DATA rotateRight<>+176(SB)/8, $43
DATA rotateRight<>+184(SB)/8, $50
GLOBL rotateRight<>(SB), RODATA|NOPTR, $192

DATA iota<>+0(SB)/8, $0x0000000000000001
DATA iota<>+8(SB)/8, $0x0000000000008082
DATA iota<>+16(SB)/8, $0x800000000000808a
DATA iota<>+24(SB)/8, $0x8000000080008000
DATA iota<>+32(SB)/8, $0x000000000000808b
DATA iota<>+40(SB)/8, $0x0000000080000001
DATA iota<>+48(SB)/8, $0x8000000080008081
DATA iota<>+56(SB)/8, $0x8000000000008009
DATA iota<>+64(SB)/8, $0x000000000000008a
DATA iota<>+72(SB)/8, $0x0000000000000088
DATA iota<>+80(SB)/8, $0x0000000080008009
DATA iota<>+88(SB)/8, $0x000000008000000a
DATA iota<>+96(SB)/8, $0x000000008000808b
DATA iota<>+104(SB)/8, $0x800000000000008b
DATA iota<>+112(SB)/8, $0x8000000000008089
DATA iota<>+120(SB)/8, $0x8000000000008003
DATA iota<>+128(SB)/8, $0x8000000000008002
DATA iota<>+136(SB)/8, $0x8000000000000080
DATA iota<>+144(SB)/8, $0x000000000000800a
DATA iota<>+152(SB)/8, $0x800000008000000a
DATA iota<>+160(SB)/8, $0x8000000080008081
DATA iota<>+168(SB)/8, $0x8000000000008080
DATA iota<>+176(SB)/8, $0x0000000080000001
DATA iota<>+184(SB)/8, $0x8000000080008008
GLOBL iota<>(SB), RODATA|NOPTR, $192

// func keccakDigestAVX2(packed *[200]byte)
// The digest comprises the first four lanes; the remaining output is unused.
TEXT ·keccakDigestAVX2(SB), NOSPLIT, $0-8
	MOVQ packed+0(FP), DI
	LEAQ rotateLeft<>(SB), R8
	LEAQ rotateRight<>(SB), R9
	LEAQ iota<>(SB), AX
	VPBROADCASTQ (DI), Y0
	VMOVDQU 8(DI), Y1
	VMOVDQU 40(DI), Y2
	VMOVDQU 72(DI), Y3
	VMOVDQU 104(DI), Y4
	VMOVDQU 136(DI), Y5
	VMOVDQU 168(DI), Y6
	ROUND(0)
	ROUND(8)
	ROUND(16)
	ROUND(24)
	ROUND(32)
	ROUND(40)
	ROUND(48)
	ROUND(56)
	ROUND(64)
	ROUND(72)
	ROUND(80)
	ROUND(88)
	ROUND(96)
	ROUND(104)
	ROUND(112)
	ROUND(120)
	ROUND(128)
	ROUND(136)
	ROUND(144)
	ROUND(152)
	ROUND(160)
	ROUND(168)
	ROUND(176)
	ROUND(184)
	VMOVQ X0, (DI)
	VMOVDQU Y1, 8(DI)
	VZEROUPPER
	RET
