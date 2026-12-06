package vm

import (
	"encoding/binary"
	"sync"
	"time"
	"unsafe"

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
type CodeCache struct {
	first     codeKey
	firstHeat heatEntry
	recent    [8]recentHeat
	entries   map[codeKey]*heatEntry
}
type recentHeat struct {
	key   codeKey
	entry *heatEntry
}
type codeKey struct {
	hash  common.Hash
	table *JumpTable
}
type heatEntry struct {
	calls, backedges int
	plan             *schedule
	anchors          anchors
}

// anchors remembers instruction boundaries that execution has established:
// for each 64-byte bucket of code, direct-mapped, one plus the lowest known
// boundary. A jump destination near an anchor is proven by decoding forward
// from it, which is cheaper than the backward proof from nothing.
type anchors [64]uint32

func (a *anchors) add(pc uint64) {
	i := pc >> 6 & 63
	if at := uint64(a[i]) - 1; a[i] == 0 || at>>6 != pc>>6 || at > pc {
		a[i] = uint32(pc + 1)
	}
}

// prove decodes forward to dest from an anchor in its bucket or the two
// before it. It reports known as false when none is that close.
func (a *anchors) prove(code []byte, dest uint64) (boundary, known bool) {
	for b, n := dest>>6, 0; n < 3; b, n = b-1, n+1 {
		at, ok := uint64(a[b&63])-1, a[b&63] != 0
		if b == 0 && (!ok || at>>6 != 0) {
			at, ok = 0, true // the first byte is always an instruction
		}
		if ok && at>>6 == b && at <= dest {
			for at < dest {
				at += 1 + uint64(pushLen[code[at]])
			}
			return at == dest, true
		}
		if b == 0 {
			break
		}
	}
	return false, false
}

// pushLen is the immediate size of each opcode.
var pushLen = func() (t [256]uint8) {
	for op := PUSH1; op <= PUSH32; op++ {
		t[op] = uint8(op-PUSH1) + 1
	}
	return
}()

// Promotion thresholds. Compilation is lazy, so its cost follows the code
// that runs and not the size of the contract.
const (
	hotCalls = 2
	hotEdges = 8
)

// Items above the opcode range. A K suffix marks a constant operand folded
// into the item: a table index in arg, or the value itself where noted.
const (
	blockOp   uint16 = 256 + iota // gas and stack guard for one basic block
	smallOp                       // push arg
	wordOp                        // push words[arg]
	invalidOp                     // opcode arg is undefined in this fork
	linkOp                        // continue at item arg-1, compiling pc first when arg is zero
	jumpOp                        // static JUMP
	jumpiOp                       // static JUMPI
	zeroJumpi                     // ISZERO, PUSH, JUMPI
	ltJumpi                       // LT, PUSH, JUMPI
	gtJumpi                       // GT, PUSH, JUMPI
	sltJumpi                      // SLT, PUSH, JUMPI
	sgtJumpi                      // SGT, PUSH, JUMPI
	eqJumpi                       // EQ, PUSH, JUMPI
	dupJumpi                      // DUPn, [ISZERO,] PUSH, JUMPI
	addK                          // PUSH, [SWAP1,] ADD
	subK                          // PUSH, SWAP1, SUB
	rsubK                         // PUSH, SUB
	mulK                          // PUSH, [SWAP1,] MUL
	divK                          // PUSH, SWAP1, DIV
	andK                          // PUSH, [SWAP1,] AND
	shlK                          // PUSH, SHL with the shift in arg
	shrK                          // PUSH, SHR with the shift in arg
	sarK                          // PUSH, SAR with the shift in arg
	mloadK                        // PUSH, MLOAD with the offset in arg
	mstoreK                       // PUSH, MSTORE with the offset in arg
	dupAdd                        // DUPn, ADD
	dupMstore                     // DUPn, MSTORE
	swapPop                       // SWAPn, POP
	mloadSar
	dupAddMload
	dupSwapMul
	dupSwapAdd
	dupCompareJumpi
	divRecipK
	returnK
	revertK
)

// Static branches keep the target byte offset in pc and resolve it to an
// item index in arg on first use. A constant too large for the field can
// never be a valid destination.
const noTarget = ^uint32(0)

// A label is one plus the item index of the block header compiled for a
// byte offset. The high bit marks a JUMPDEST. A label that carries only the
// visited bit belongs to a proven jump destination that lazy execution
// declined to compile on its first visit.
const (
	jumpdestLabel = 1 << 31
	visitedLabel  = 1 << 30
)

type DispatchItem struct {
	pc, arg   uint32
	op, sub   uint16
	low, high int16
}

// A schedule compiles on demand. It starts empty; execution compiles the
// region behind each entry point and jump destination it reaches. Compiled
// items keep their numbering, though a later compilation may reallocate the
// backing arrays.
//
// An eager caller compiles through conditional branches, so fallthrough
// costs no extra dispatch. A lazy caller is promoting one hot loop out of
// Tier 0: it compiles up to the next conditional branch and leaves a jump
// destination uncompiled until its second visit.
type schedule struct {
	code  []byte
	table *JumpTable
	items []DispatchItem
	words []U256
	// labels maps a byte offset to its label through pages of 256 offsets,
	// allocated when a region is first compiled.
	labels []*[256]uint32
	free   []*[256]uint32 // cleared pages of a recycled schedule
	ops    []pending
}

// pending is one decoded opcode awaiting fusion.
type pending struct {
	op      OpCode
	literal bool
	invalid bool
	pc      uint32
}

// schedules recycles the buffers of schedules whose owner released them.
var schedules = sync.Pool{New: func() any { return new(schedule) }}

func newSchedule(code []byte, table *JumpTable) *schedule {
	s := schedules.Get().(*schedule)
	s.code, s.table = code, table
	if n := len(code)>>8 + 1; cap(s.labels) < n {
		s.labels = make([]*[256]uint32, n)
	} else {
		s.labels = s.labels[:n]
	}
	if s.items == nil {
		s.items = make([]DispatchItem, 0, 128)
	}
	return s
}

// release recycles the schedule of a cache entry, if it has one.
func (s *schedule) release() {
	if s != nil {
		s.recycle()
	}
}

// recycle returns the buffers once no frame or cache refers to the schedule.
func (s *schedule) recycle() {
	for i, page := range s.labels {
		if page != nil {
			*page = [256]uint32{}
			s.free, s.labels[i] = append(s.free, page), nil
		}
	}
	s.items, s.words, s.ops, s.code, s.table = s.items[:0], s.words[:0], s.ops[:0], nil, nil
	schedules.Put(s)
}
func (s *schedule) label(pc int) uint32 {
	if page := s.labels[pc>>8]; page != nil {
		return page[pc&255]
	}
	return 0
}
func (s *schedule) setLabel(pc int, l uint32) {
	page := s.labels[pc>>8]
	if page == nil {
		if n := len(s.free); n > 0 {
			page, s.free = s.free[n-1], s.free[:n-1]
		} else {
			page = new([256]uint32)
		}
		s.labels[pc>>8] = page
	}
	page[pc&255] = l
}

// proven reports whether a compilation or an earlier jump has shown that a
// JUMPDEST byte at pc is an instruction.
func (s *schedule) proven(pc int) bool { return s.label(pc) != 0 }

// entry returns the item index for a known instruction boundary.
func scheduleEntry[P probeMode](probe P, s *schedule, pc int, eager bool) int {
	if l := s.label(pc) &^ (jumpdestLabel | visitedLabel); l != 0 {
		return int(l) - 1
	}
	return scheduleCompile(probe, s, pc, eager)
}

// Results of target other than an item index.
const (
	invalidTarget  = -1
	deferredTarget = -2 // valid, but left to Tier 0 on this first visit
)

// target returns the item index for a jump destination.
func scheduleTarget[P probeMode](probe P, s *schedule, dest uint64, eager bool) int {
	if dest >= uint64(len(s.code)) || OpCode(s.code[dest]) != JUMPDEST {
		return invalidTarget
	}
	l := s.label(int(dest))
	if l &^= jumpdestLabel; l&^visitedLabel != 0 {
		return int(l) - 1
	}
	if l == 0 {
		if len(probe) != 0 {
			probe.counters().Proofs++
		}
		if !instructionBoundary(s.code, int(dest)) {
			return invalidTarget
		}
		if !eager {
			s.setLabel(int(dest), visitedLabel)
			return deferredTarget
		}
	}
	return scheduleCompile(probe, s, int(dest), eager)
}

// compile emits consecutive blocks from an uncompiled instruction boundary
// until control cannot fall through or reaches compiled code. A link item
// defers the rest once the region is long enough, or, for a lazy caller,
// at the first conditional branch.
func scheduleCompile[P probeMode](probe P, s *schedule, pc int, eager bool) int {
	if len(probe) != 0 {
		p := probe.counters()
		start := time.Now()
		defer func() { p.CompileNS += uint64(time.Since(start).Nanoseconds()) }()
	}
	first := len(s.items)
	for limit := first + 384; ; {
		if l := s.label(pc) &^ (jumpdestLabel | visitedLabel); l != 0 {
			s.items = append(s.items, DispatchItem{op: linkOp, arg: l})
			break
		}
		if pc == len(s.code) {
			s.setLabel(pc, uint32(len(s.items)+1))
			s.items = append(s.items, DispatchItem{op: uint16(STOP)})
			break
		}
		if len(s.items) >= limit {
			s.items = append(s.items, DispatchItem{op: linkOp, pc: uint32(pc)})
			break
		}
		var falls, forks bool
		if pc, falls, forks = scheduleBlock(probe, s, pc); !falls {
			break
		}
		if forks && !eager {
			s.items = append(s.items, DispatchItem{op: linkOp, pc: uint32(pc)})
			break
		}
	}
	// The dispatch loop steps its item pointer before it decodes an item, so
	// keep the address after the last item inside the allocation.
	if len(s.items) == cap(s.items) {
		s.items = append(s.items, DispatchItem{})[:len(s.items)]
	}
	return first
}

// inBlock reports whether a dynamically priced opcode may sit inside a gas
// block: its price must not depend on the gas left, because the block guard
// has already charged the constant gas of the opcodes that follow it.
func inBlock(op OpCode) bool {
	switch op {
	case MLOAD, MSTORE, MSTORE8, KECCAK256, SLOAD, MCOPY, CALLDATACOPY, CODECOPY, RETURNDATACOPY, LOG0, LOG1, LOG2, LOG3, LOG4:
		return true
	}
	return false
}

// block compiles the basic block at pc. It returns the offset after the
// block, whether control can fall through to it, and whether the block ends
// in a conditional branch.
func scheduleBlock[P probeMode](probe P, s *schedule, pc int) (next int, falls, forks bool) {
	if len(probe) != 0 {
		probe.counters().Blocks++
	}
	code, table := s.code, s.table
	head := len(s.items)
	label := uint32(head + 1)
	if OpCode(code[pc]) == JUMPDEST {
		label |= jumpdestLabel
	}
	s.setLabel(pc, label)
	s.items = append(s.items, DispatchItem{op: blockOp, pc: uint32(pc)})
	ops := s.ops[:0]
	low, high, delta, gas := 0, 1024, 0, uint64(0)
	falls = true
	for {
		op := OpCode(code[pc])
		spec := table[op]
		low = max(low, spec.minStack-delta)
		high = min(high, spec.maxStack-delta)
		delta += 1024 - spec.maxStack
		gas += spec.constantGas
		n := pushSize(op)
		if op != JUMPDEST || spec.undefined {
			ops = append(ops, pending{op: op, invalid: spec.undefined, pc: uint32(pc),
				literal: !spec.undefined && (n > 0 || op == PUSH0 || op == PC)})
		}
		pc = min(pc+1+n, len(code))
		if spec.undefined || op == JUMP || op == STOP || op == RETURN || op == REVERT || op == SELFDESTRUCT {
			falls = false
			break
		}
		if op == JUMPI {
			forks = true
			break
		}
		if pc == len(code) || OpCode(code[pc]) == JUMPDEST || op == GAS || op >= CREATE || spec.dynamicGas != nil && !inBlock(op) || len(ops) >= 128 {
			break
		}
	}
	s.items[head].low, s.items[head].high, s.items[head].arg = int16(low), int16(high), uint32(gas)
	scheduleFuse(probe, s, ops)
	s.ops = ops
	return pc, falls, forks
}

// literal returns the constant a PUSH or PC opcode leaves on the stack.
func (s *schedule) literal(p *pending) U256 {
	switch {
	case p.op == PUSH0:
		return U256{}
	case p.op == PC:
		return U256{uint64(p.pc)}
	}
	return pushed(s.code, uint64(p.pc), uint64(p.op-PUSH1)+1)
}

// pushed decodes the immediate of the PUSH at pc. Bytes past the end of the
// code read as zero.
func pushed(code []byte, pc, size uint64) (v U256) {
	switch {
	case size <= 8 && pc+9 <= uint64(len(code)):
		// One load covers the immediate; shift out the bytes after it.
		return U256{binary.BigEndian.Uint64(code[pc+1:pc+9]) >> (64 - 8*size)}
	case size == 32 && pc+33 <= uint64(len(code)):
		v.loadWord(unsafe.Pointer(&code[pc+1]))
		return v
	}
	return U256(immediate(code, int(pc), int(size)))
}
func (s *schedule) word(v U256) uint32 {
	s.words = append(s.words, v)
	return uint32(len(s.words) - 1)
}
func (s *schedule) emit(op uint16, arg uint32) *DispatchItem {
	s.items = append(s.items, DispatchItem{op: op, arg: arg})
	return &s.items[len(s.items)-1]
}

// branch emits a static branch to the constant destination v.
func (s *schedule) branch(op uint16, v U256) *DispatchItem {
	it := s.emit(op, 0)
	it.pc = noTarget
	if v[1]|v[2]|v[3] == 0 && v[0] < uint64(noTarget) {
		it.pc = uint32(v[0])
	}
	return it
}

func map2(c bool, a, b uint16) uint16 {
	if c {
		return a
	}
	return b
}
func compareBranch(op OpCode) uint16 {
	switch op {
	case LT:
		return ltJumpi
	case GT:
		return gtJumpi
	case SLT:
		return sltJumpi
	case SGT:
		return sgtJumpi
	case EQ:
		return eqJumpi
	}
	return zeroJumpi
}

// fuse emits the items of one block, folding constants and common
// sequences. The longest pattern at each position wins.
func scheduleFuse[P probeMode](probe P, s *schedule, ops []pending) {
	at := func(i int) OpCode {
		if i < len(ops) && !ops[i].invalid {
			return ops[i].op
		}
		return INVALID
	}
	// literalJumpi reports a PUSH, JUMPI pair at i.
	literalJumpi := func(i int) bool { return i+1 < len(ops) && ops[i].literal && at(i+1) == JUMPI }
	value := func(i int) U256 { return s.literal(&ops[i]) }
	for start, i := 0, 0; ; {
		if len(probe) != 0 {
			if i-start > 1 {
				probe.counters().recordFusion(s, ops[start:i])
			}
			start = i
		}
		if i == len(ops) {
			break
		}
		p := &ops[i]
		op := p.op
		switch {
		case p.invalid:
			s.emit(invalidOp, uint32(op))
			i++
		case op == MLOAD && i+2 < len(ops) && ops[i+1].literal && at(i+2) == SAR:
			v := value(i + 1)
			n := uint32(255)
			if v[1]|v[2]|v[3] == 0 && v[0] < 255 {
				n = uint32(v[0])
			}
			s.emit(mloadSar, n)
			i += 3
		case p.literal:
			v := value(i)
			if i+2 < len(ops) && ops[i+1].literal && (at(i+2) == RETURN || at(i+2) == REVERT) {
				offset := value(i + 1)
				if offset[1]|offset[2]|offset[3]|v[1]|v[2]|v[3] == 0 && offset[0] <= 0xffffffff && v[0] <= 0xffffffff {
					s.emit(map2(at(i+2) == RETURN, returnK, revertK), uint32(v[0])).pc = uint32(offset[0])
					i += 3
					continue
				}
			}
			small := v[1]|v[2]|v[3] == 0 && v[0] <= 0xffffffff
			next, fused, arg := at(i+1), uint16(0), uint32(0)
			if next == SWAP1 {
				switch at(i + 2) {
				case ADD:
					fused = addK
				case SUB:
					fused = subK
				case MUL:
					fused = mulK
				case DIV:
					fused = divK
					if v[0] != 0 && v[1]|v[2]|v[3] == 0 {
						fused, v = divRecipK, prepareDivisor(v[0])
					}
				case AND:
					fused = andK
				}
				if fused != 0 {
					s.emit(fused, s.word(v))
					i += 3
					continue
				}
			}
			switch next {
			case JUMP, JUMPI:
				s.branch(map2(next == JUMP, jumpOp, jumpiOp), v)
				i += 2
				continue
			case ADD:
				fused = addK
			case SUB:
				fused = rsubK
			case MUL:
				fused = mulK
			case AND:
				fused = andK
			case SHL, SHR, SAR:
				if small && v[0] < 256 {
					fused, arg = shlK+uint16(next-SHL), uint32(v[0])
				}
			case MLOAD:
				if small {
					fused, arg = mloadK, uint32(v[0])
				}
			case MSTORE:
				if small {
					fused, arg = mstoreK, uint32(v[0])
				}
			}
			switch {
			case fused == 0 && small:
				s.emit(smallOp, uint32(v[0]))
				i++
			case fused == 0:
				s.emit(wordOp, s.word(v))
				i++
			case fused >= shlK && fused <= mstoreK:
				s.emit(fused, arg)
				i += 2
			default:
				s.emit(fused, s.word(v))
				i += 2
			}
		case op == ISZERO || op == LT || op == GT || op == SLT || op == SGT || op == EQ:
			// An ISZERO between the comparison and the branch inverts it.
			j, invert := i+1, uint16(0)
			if at(j) == ISZERO && literalJumpi(j+1) {
				j, invert = j+1, 1
			}
			if !literalJumpi(j) {
				s.emit(uint16(op), 0)
				i++
				continue
			}
			s.branch(compareBranch(op), value(j)).sub = invert
			i = j + 2
		case op >= DUP1 && op <= DUP16:
			n := int16(op-DUP1) + 1
			j, zero := i+1, uint16(0)
			if at(j) == ISZERO && literalJumpi(j+1) {
				j, zero = j+1, 1
			}
			switch {
			case op == DUP1 && at(i+1) == SWAP2 && (at(i+2) == MUL || at(i+2) == ADD):
				s.emit(map2(at(i+2) == MUL, dupSwapMul, dupSwapAdd), 0)
				i += 3
			case at(i+1) >= DUP1 && at(i+1) <= DUP16 && (at(i+2) == LT || at(i+2) == GT || at(i+2) == EQ) && literalJumpi(i+3):
				it := s.branch(dupCompareJumpi, value(i+3))
				it.high, it.low, it.sub = n, int16(at(i+1)-DUP1), uint16(at(i+2))
				if it.low == 0 {
					it.low = n
				}
				i += 5
			case literalJumpi(j):
				it := s.branch(dupJumpi, value(j))
				it.sub, it.high = zero, n
				i = j + 2
			case at(i+1) == ADD && at(i+2) == MLOAD:
				s.emit(dupAddMload, 0).high = n
				i += 3
			case at(i+1) == ADD:
				s.emit(dupAdd, 0).high = n
				i += 2
			case at(i+1) == MSTORE:
				s.emit(dupMstore, 0).high = n
				i += 2
			default:
				s.emit(uint16(op), 0)
				i++
			}
		case op >= SWAP1 && op <= SWAP16 && at(i+1) == POP:
			s.emit(swapPop, 0).high = int16(op-SWAP1) + 1
			i += 2
		default:
			s.emit(uint16(op), 0)
			i++
		}
	}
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
			if int(pushLen[code[at-d]]) >= d {
				at -= d
				break
			}
		}
		if at == prev {
			break
		}
	}
	for at < target {
		at += 1 + int(pushLen[code[at]])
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
