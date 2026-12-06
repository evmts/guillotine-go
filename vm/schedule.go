package vm

import (
	"github.com/ethereum/go-ethereum/common"
	"github.com/holiman/uint256"
)

// Tier selects instruction-at-a-time execution, compiled execution, or promotion by heat.
type Tier uint8

const (
	Adaptive Tier = iota
	Tier0
	Tier1
)

// CodeCache is owned by one goroutine. The table is part of the key because
// identical code has different stack and gas rules across forks.
type CodeCache struct{ entries map[codeKey]*heatEntry }
type codeKey struct {
	hash  common.Hash
	table *JumpTable
}
type heatEntry struct {
	heat int
	plan *schedule
}

const (
	blockOp uint16 = 256 + iota
	literalOp
	literalPair
	staticBranch
	compareBranch
	dupStore
	swapPop
)

type DispatchItem struct {
	pc, arg   uint32
	op, sub   uint16
	low, high int16
}
type schedule struct {
	items  []DispatchItem
	words  []uint256.Int
	labels []uint32 // JUMPDEST byte offset to block item index plus one
}

func pushSize(op OpCode) int {
	if op >= PUSH1 && op <= PUSH32 {
		return int(op-PUSH1) + 1
	}
	return 0
}

// Walk through possible covering PUSHes until reaching a provable opcode
// boundary, then decode forward to disambiguate PUSH bytes inside immediates.
func instructionBoundary(code []byte, target int) bool {
	at := target
	for {
		prev := at
		for d := 1; d <= min(32, at); d++ {
			if pushSize(OpCode(code[at-d])) >= d {
				at -= d
				break
			}
		}
		if at == prev {
			break
		}
	}
	for at < target {
		at += 1 + pushSize(OpCode(code[at]))
	}
	return at == target
}
func immediate(code []byte, pc, n int) (v uint256.Int) {
	end := min(len(code), pc+1+n)
	v.SetBytes(code[pc+1 : end])
	if missing := pc + 1 + n - end; missing > 0 {
		v.Lsh(&v, uint(8*missing))
	}
	return
}
func isPair(op OpCode) bool {
	switch op {
	case ADD, SUB, MUL, AND, SHL, SHR, MLOAD, MSTORE:
		return true
	}
	return false
}
func compile(code []byte, table *JumpTable) *schedule {
	s := &schedule{labels: make([]uint32, len(code))}
	var branches []int
	for pc := 0; pc < len(code); {
		start := len(s.items)
		s.items = append(s.items, DispatchItem{op: blockOp, pc: uint32(pc), high: 1024})
		if OpCode(code[pc]) == JUMPDEST {
			s.labels[pc] = uint32(start + 1)
		}
		delta := 0
		for {
			op := OpCode(code[pc])
			spec := table[op]
			item := DispatchItem{op: uint16(op), pc: uint32(pc)}
			b := &s.items[start]
			b.low = max(b.low, int16(spec.minStack-delta))
			b.high = min(b.high, int16(spec.maxStack-delta))
			b.arg += uint32(spec.constantGas)
			delta += 1024 - spec.maxStack
			n := pushSize(op)
			items := len(s.items)
			prev := items - 1
			if n > 0 || op == PUSH0 && !spec.undefined {
				item.op = literalOp
				item.arg = uint32(len(s.words))
				s.words = append(s.words, immediate(code, pc, n))
				s.items = append(s.items, item)
			} else if !spec.undefined && prev > start && s.items[prev].op == literalOp && (op == JUMP || op == JUMPI) {
				jump := &s.items[prev]
				jump.op = staticBranch
				jump.sub = uint16(op)
				if op == JUMPI && prev-1 > start {
					cond := s.items[prev-1].op
					if cond == uint16(ISZERO) || cond == uint16(LT) || cond == uint16(GT) || cond == uint16(EQ) {
						jump.op = compareBranch
						jump.sub = cond
						s.items[prev-1] = *jump
						s.items = s.items[:prev]
						prev--
					}
				}
				branches = append(branches, prev)
			} else if !spec.undefined && prev > start && s.items[prev].op == literalOp && isPair(op) {
				s.items[prev].op = literalPair
				s.items[prev].sub = uint16(op)
			} else if op == MSTORE && prev > start && s.items[prev].op == uint16(DUP2) {
				s.items[prev].op = dupStore
			} else if op == POP && prev > start && s.items[prev].op == uint16(SWAP1) {
				s.items[prev].op = swapPop
			} else {
				s.items = append(s.items, item)
			}
			pc += 1 + n
			if pc >= len(code) || OpCode(code[pc]) == JUMPDEST || spec.undefined || spec.dynamicGas != nil || op == JUMP || op == JUMPI || op == GAS || op == STOP || op >= CREATE || len(s.items)-start >= 128 {
				break
			}
		}
	}
	for _, i := range branches {
		item := &s.items[i]
		target, overflow := s.words[item.arg].Uint64WithOverflow()
		item.arg = 0
		if !overflow && target < uint64(len(s.labels)) {
			item.arg = s.labels[target]
		}
	}
	s.items = append(s.items, DispatchItem{op: uint16(STOP), pc: uint32(len(code))})
	return s
}
