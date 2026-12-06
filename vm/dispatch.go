package vm

import (
	"encoding/binary"
	"errors"
	"fmt"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/math"
	"github.com/ethereum/go-ethereum/params"
	"github.com/holiman/uint256"
	"sync"
	"unsafe"
)

type frameSlab struct {
	heat     heatEntry // analysis state of init code, which no cache holds
	contract Contract
	slots    frameSlots
	words    [1024]U256
	stack    Stack
	memory   Memory
	scope    ScopeContext
	pc       uint64
}

var framePool = sync.Pool{New: func() any { return new(frameSlab) }}

func (evm *EVM) slab(depth int) *frameSlab {
	if depth == len(evm.frames) {
		evm.frames = append(evm.frames, framePool.Get().(*frameSlab))
	}
	return evm.frames[depth]
}

// Release returns frame storage after the owner finishes using the EVM.
func (evm *EVM) Release() {
	evm.cache.firstHeat.plan.release()
	for _, entry := range evm.cache.entries {
		entry.plan.release()
	}
	evm.cache = CodeCache{}
	for i, f := range evm.frames {
		f.scope = ScopeContext{}
		f.contract = Contract{}
		if cap(f.memory.store) > 256<<10 {
			f.memory.store = nil
		}
		if cap(f.memory.out) > 256<<10 {
			f.memory.out = nil
		}
		framePool.Put(f)
		evm.frames[i] = nil
	}
	evm.frames = evm.frames[:0]
}
func (evm *EVM) callContract(caller, addr common.Address, value *uint256.Int, gas uint64) *Contract {
	c := &evm.slab(evm.depth).contract
	*c = Contract{caller: caller, address: addr, value: value, Gas: gas}
	return c
}
func (evm *EVM) frame(c *Contract) *frameSlab {
	f := evm.slab(evm.depth - 1)
	f.stack.data = f.words[:0]
	f.memory.store = f.memory.store[:0]
	f.memory.lastGasCost = 0
	f.scope = ScopeContext{&f.memory, &f.stack, c}
	f.pc = 0
	f.slots.valid = 0
	return f
}

// heat returns the analysis state for a contract's code. Init code has no
// stable identity, so it gets the frame's own entry, reset for this run.
func (evm *EVM) heat(c *Contract, local *heatEntry) *heatEntry {
	if c.CodeHash == (common.Hash{}) {
		*local = heatEntry{}
		return local
	}
	cache := evm.Config.Cache
	if cache == nil {
		cache = &evm.cache
	}
	k := codeKey{c.CodeHash, evm.table}
	if cache.first.table == nil {
		cache.first = k
	}
	if k == cache.first {
		return &cache.firstHeat
	}
	recent := &cache.recent[k.hash[31]&7]
	if recent.key == k {
		return recent.entry
	}
	if cache.entries == nil {
		cache.entries = make(map[codeKey]*heatEntry)
	}
	entry := cache.entries[k]
	if entry == nil {
		if len(cache.entries) >= 1024 {
			clear(cache.entries)
			cache.recent = [8]recentHeat{}
		}
		entry = new(heatEntry)
		cache.entries[k] = entry
	}
	*recent = recentHeat{k, entry}
	return entry
}

// errTier asks runFast to continue at f.pc in the other tier.
var errTier = errors.New("switch execution tier")

// runFast drives a frame without tracing. Tier 0 and the compiled schedule
// hand the frame to each other by returning errTier, so that a contract
// that alternates between them cannot grow the Go stack.
func runFast[P probeMode](probe P, evm *EVM, f *frameSlab) ([]byte, error) {
	c := f.scope.Contract
	heat := evm.heat(c, &f.heat)
	c.schedule, c.jumps = nil, &heat.anchors
	if evm.Config.Tier == Tier0 || uint64(len(c.Code)) > 1<<30 {
		return baseline(probe, evm, f, nil)
	}
	// A warm contract compiles eagerly from its entry point. A cold one
	// starts in Tier 0 and compiles only the loops that prove hot.
	eager := evm.Config.Tier == Tier1 || heat.calls >= hotCalls
	if !eager {
		heat.calls++
	}
	var res []byte
	err := errTier
	for compiled := eager; err == errTier; compiled = !compiled {
		if compiled {
			// Count a mid-frame transition or the first compiled entry when
			// the call threshold is reached between frames.
			if len(probe) != 0 && (!eager || heat.plan == nil) {
				probe.counters().Promotions++
			}
			if heat.plan == nil {
				heat.plan = newSchedule(c.Code, evm.table)
				if len(probe) != 0 {
					delete(probe.counters().names, heat.plan)
				}
			}
			c.schedule = heat.plan
			res, err = scheduled(probe, evm, f, scheduleEntry(probe, heat.plan, int(f.pc), eager), eager)
		} else {
			res, err = baseline(probe, evm, f, heat)
		}
	}
	if heat == &f.heat && heat.plan != nil {
		// Nothing else can reach the schedule of init code.
		c.schedule = nil
		heat.plan.recycle()
		heat.plan = nil
	}
	return res, err
}

// baseline is Tier 0. It decodes one opcode at a time from f.pc, checks its
// stack and gas rules, and runs the common opcodes inline against the frame
// slab. It needs no analysis: a jump proves its own destination. A loop that
// keeps taking back edges moves to the compiled schedule.
func baseline[P probeMode](probe P, evm *EVM, f *frameSlab, heat *heatEntry) ([]byte, error) {
	var (
		c     = f.scope.Contract
		st    = &f.stack
		mem   = &f.memory
		code  = c.Code
		table = evm.table
		base  = unsafe.Pointer(&f.words[0])
		sp    = unsafe.Add(base, len(st.data)*32)
		gas   = c.Gas
		pc    = f.pc
	)
	for pc < uint64(len(code)) {
		op := OpCode(code[pc])
		if len(probe) != 0 {
			p := probe.counters()
			p.Dispatches++
			p.Tier0Ops++
		}
		rule := table[op]
		n := int(uintptr(sp)-uintptr(base)) >> 5
		if n < rule.minStack {
			return nil, &ErrStackUnderflow{stackLen: n, required: rule.minStack}
		}
		if n > rule.maxStack {
			return nil, &ErrStackOverflow{stackLen: n, limit: rule.maxStack}
		}
		if gas < rule.constantGas {
			return nil, ErrOutOfGas
		}
		gas -= rule.constantGas
		if rule.undefined {
			return nil, &ErrInvalidOpCode{opcode: op}
		}
		if op >= PUSH0 && op <= SWAP16 {
			switch {
			case op >= SWAP1:
				a, b := slot(sp, 1), slot(sp, int(op-SWAP1)+2)
				a[0], a[1], a[2], a[3], b[0], b[1], b[2], b[3] = b[0], b[1], b[2], b[3], a[0], a[1], a[2], a[3]
			case op >= DUP1:
				(*U256)(sp).set(slot(sp, int(op-DUP1)+1))
				sp = unsafe.Add(sp, 32)
			case op == PUSH0:
				*(*U256)(sp) = U256{}
				sp = unsafe.Add(sp, 32)
			default:
				size := uint64(op-PUSH1) + 1
				if size <= 8 && pc+9 <= uint64(len(code)) {
					// One load covers the immediate; shift out the bytes after it.
					word := binary.BigEndian.Uint64(code[pc+1 : pc+9])
					*(*U256)(sp) = U256{word >> (64 - 8*size)}
				} else {
					*(*U256)(sp) = U256(immediate(code, int(pc), int(size)))
				}
				sp = unsafe.Add(sp, 32)
				pc += size
			}
			pc++
			continue
		}
		switch op {
		case JUMPDEST:
			pc++
			continue
		case POP:
			sp = unsafe.Add(sp, -32)
			pc++
			continue
		case ADD:
			slot(sp, 2).sum(slot(sp, 1), slot(sp, 2))
			sp = unsafe.Add(sp, -32)
			pc++
			continue
		case SUB:
			slot(sp, 2).diff(slot(sp, 1), slot(sp, 2))
			sp = unsafe.Add(sp, -32)
			pc++
			continue
		case MUL:
			slot(sp, 2).product(slot(sp, 1), slot(sp, 2))
			sp = unsafe.Add(sp, -32)
			pc++
			continue
		case DIV:
			slot(sp, 2).quotient(slot(sp, 1), slot(sp, 2))
			sp = unsafe.Add(sp, -32)
			pc++
			continue
		case LT:
			*slot(sp, 2) = U256{slot(sp, 1).less(slot(sp, 2))}
			sp = unsafe.Add(sp, -32)
			pc++
			continue
		case GT:
			*slot(sp, 2) = U256{slot(sp, 2).less(slot(sp, 1))}
			sp = unsafe.Add(sp, -32)
			pc++
			continue
		case SLT:
			*slot(sp, 2) = flag((*uint256.Int)(slot(sp, 1)).Slt((*uint256.Int)(slot(sp, 2))))
			sp = unsafe.Add(sp, -32)
			pc++
			continue
		case SGT:
			*slot(sp, 2) = flag((*uint256.Int)(slot(sp, 1)).Sgt((*uint256.Int)(slot(sp, 2))))
			sp = unsafe.Add(sp, -32)
			pc++
			continue
		case EQ:
			*slot(sp, 2) = flag(slot(sp, 1).equal(slot(sp, 2)))
			sp = unsafe.Add(sp, -32)
			pc++
			continue
		case ISZERO:
			*slot(sp, 1) = flag(slot(sp, 1).zero())
			pc++
			continue
		case AND:
			a, b := slot(sp, 1), slot(sp, 2)
			b[0], b[1], b[2], b[3] = a[0]&b[0], a[1]&b[1], a[2]&b[2], a[3]&b[3]
			sp = unsafe.Add(sp, -32)
			pc++
			continue
		case OR:
			a, b := slot(sp, 1), slot(sp, 2)
			b[0], b[1], b[2], b[3] = a[0]|b[0], a[1]|b[1], a[2]|b[2], a[3]|b[3]
			sp = unsafe.Add(sp, -32)
			pc++
			continue
		case NOT:
			a := slot(sp, 1)
			a[0], a[1], a[2], a[3] = ^a[0], ^a[1], ^a[2], ^a[3]
			pc++
			continue
		case SHL:
			a, b := slot(sp, 1), (*uint256.Int)(slot(sp, 2))
			if a[1]|a[2]|a[3] == 0 && a[0] < 256 {
				b.Lsh(b, uint(a[0]))
			} else {
				b.Clear()
			}
			sp = unsafe.Add(sp, -32)
			pc++
			continue
		case SHR:
			a, b := slot(sp, 1), (*uint256.Int)(slot(sp, 2))
			if a[1]|a[2]|a[3] == 0 && a[0] < 256 {
				b.Rsh(b, uint(a[0]))
			} else {
				b.Clear()
			}
			sp = unsafe.Add(sp, -32)
			pc++
			continue
		case MLOAD:
			a := slot(sp, 1)
			if have := uint64(len(mem.store)); a[1]|a[2]|a[3] != 0 || a[0] >= have || have-a[0] < 32 {
				if a[1]|a[2]|a[3] != 0 {
					return nil, ErrGasUintOverflow
				}
				var err error
				if gas, err = mem.expand(a[0], 32, gas); err != nil {
					return nil, err
				}
			}
			a.loadWord(unsafe.Add(unsafe.Pointer(unsafe.SliceData(mem.store)), a[0]))
			pc++
			continue
		case MSTORE:
			a := slot(sp, 1)
			if have := uint64(len(mem.store)); a[1]|a[2]|a[3] != 0 || a[0] >= have || have-a[0] < 32 {
				if a[1]|a[2]|a[3] != 0 {
					return nil, ErrGasUintOverflow
				}
				var err error
				if gas, err = mem.expand(a[0], 32, gas); err != nil {
					return nil, err
				}
			}
			slot(sp, 2).storeWord(unsafe.Add(unsafe.Pointer(unsafe.SliceData(mem.store)), a[0]))
			sp = unsafe.Add(sp, -64)
			pc++
			continue
		case CALLDATASIZE:
			*(*U256)(sp) = U256{uint64(len(c.Input))}
			sp = unsafe.Add(sp, 32)
			pc++
			continue
		case CALLVALUE:
			(*U256)(sp).set((*U256)(c.value))
			sp = unsafe.Add(sp, 32)
			pc++
			continue
		case CALLER:
			(*U256)(sp).setAddress((*[20]byte)(&c.caller))
			sp = unsafe.Add(sp, 32)
			pc++
			continue
		case CALLDATALOAD:
			a := slot(sp, 1)
			if have := uint64(len(c.Input)); a[1]|a[2]|a[3] == 0 && a[0] < have && have-a[0] >= 32 {
				a.loadWord(unsafe.Add(unsafe.Pointer(unsafe.SliceData(c.Input)), a[0]))
			} else if a[1]|a[2]|a[3] == 0 {
				(*uint256.Int)(a).SetBytes(getData(c.Input, a[0], 32))
			} else {
				*a = U256{}
			}
			pc++
			continue
		case JUMP, JUMPI:
			if evm.abort.Load() {
				c.Gas = gas
				return nil, nil
			}
			// The byte after a jump opcode starts an instruction.
			if c.jumps != nil {
				c.jumps.add(pc + 1)
			}
			dest := slot(sp, 1)
			sp = unsafe.Add(sp, -32)
			if op == JUMPI {
				sp = unsafe.Add(sp, -32)
				if (*U256)(sp).zero() {
					pc++
					continue
				}
			}
			if !validJumpdest(probe, c, (*uint256.Int)(dest)) {
				return nil, ErrInvalidJump
			}
			back := dest[0] <= pc
			pc = dest[0]
			if back && heat != nil {
				heat.backedges++
				if heat.backedges >= hotEdges {
					st.data, c.Gas, f.pc = f.words[:int(uintptr(sp)-uintptr(base))>>5], gas, pc
					return nil, errTier
				}
			}
			continue
		}
		// Every other opcode runs through its table entry.
		st.data, c.Gas, f.pc = f.words[:n], gas, pc
		res, err := evm.executeOp(f, op)
		if err != nil {
			if err == errStopToken {
				err = nil
			}
			return res, err
		}
		sp, gas, pc = unsafe.Add(base, len(st.data)*32), c.Gas, f.pc+1
	}
	c.Gas = gas
	return nil, nil
}

// expand charges for and performs the memory growth an n-byte access at
// offset needs. It returns the gas left.
func (m *Memory) expand(offset, n, gas uint64) (uint64, error) {
	if offset > 0x1fffffffe0-n {
		return gas, ErrGasUintOverflow
	}
	size := (offset + n + 31) &^ 31
	cost, err := memoryGasCost(m, size)
	if err != nil {
		return gas, err
	}
	if gas < cost {
		return gas, ErrOutOfGas
	}
	m.Resize(size)
	return gas - cost, nil
}

// scheduled runs compiled items from item index ip. The stack pointer and
// the gas counter live in locals; the frame's Stack and the contract's Gas
// are written back before any code outside this loop can observe them.
// A lazy run returns errTier at the first visit to an uncompiled jump
// destination.
func scheduled[P probeMode](probe P, evm *EVM, f *frameSlab, ip int, eager bool) ([]byte, error) {
	var (
		c       = f.scope.Contract
		s       = c.schedule
		st      = &f.stack
		mem     = &f.memory
		flat, _ = evm.StateDB.(*FlatState)
		lists   = evm.table[SLOAD].dynamicGas != nil // EIP-2929 prices SLOAD by warmth
		refund  = evm.table[SSTORE].clearingRefund
		base    = unsafe.Pointer(&f.words[0])
		sp      = unsafe.Add(base, len(st.data)*32)
		gas     = c.Gas
		items   = unsafe.Pointer(unsafe.SliceData(s.items))
		words   = unsafe.Pointer(unsafe.SliceData(s.words))
		labels  = unsafe.Pointer(unsafe.SliceData(s.labels))
		page    *[256]uint32
		size    = uint64(len(s.code))
		next    = unsafe.Add(items, ip*16)
		item    *DispatchItem
		dest    *U256
		taken   bool
		op      OpCode
		n       int
		at      int
		err     error
		res     []byte
	)
	for {
		item = (*DispatchItem)(next)
		if len(probe) != 0 {
			p := probe.counters()
			p.Dispatches++
			if name := p.names[s][int(uintptr(next)-uintptr(items))>>4]; name != "" {
				p.Fusions[name]++
			}
		}
		next = unsafe.Add(next, 16)
		switch item.op {
		case blockOp:
			n = int(uintptr(sp)-uintptr(base)) >> 5
			if n < int(item.low) || n > int(item.high) || gas < uint64(item.arg) {
				// Replay the failing block one opcode at a time so that an
				// earlier side effect or a more specific error is preserved.
				st.data, c.Gas, f.pc = f.words[:n], gas, uint64(item.pc)
				return baseline(probe, evm, f, nil)
			}
			gas -= uint64(item.arg)
			continue
		case smallOp:
			*(*U256)(sp) = U256{uint64(item.arg)}
			sp = unsafe.Add(sp, 32)
			continue
		case wordOp:
			(*U256)(sp).set((*U256)(unsafe.Add(words, uintptr(item.arg)*32)))
			sp = unsafe.Add(sp, 32)
			continue
		case uint16(POP):
			sp = unsafe.Add(sp, -32)
			continue
		case uint16(DUP1), uint16(DUP2), uint16(DUP3), uint16(DUP4), uint16(DUP5), uint16(DUP6), uint16(DUP7), uint16(DUP8),
			uint16(DUP9), uint16(DUP10), uint16(DUP11), uint16(DUP12), uint16(DUP13), uint16(DUP14), uint16(DUP15), uint16(DUP16):
			(*U256)(sp).set(slot(sp, int(item.op)-int(DUP1)+1))
			sp = unsafe.Add(sp, 32)
			continue
		case uint16(SWAP1), uint16(SWAP2), uint16(SWAP3), uint16(SWAP4), uint16(SWAP5), uint16(SWAP6), uint16(SWAP7), uint16(SWAP8),
			uint16(SWAP9), uint16(SWAP10), uint16(SWAP11), uint16(SWAP12), uint16(SWAP13), uint16(SWAP14), uint16(SWAP15), uint16(SWAP16):
			a, b := slot(sp, 1), slot(sp, int(item.op)-int(SWAP1)+2)
			a[0], a[1], a[2], a[3], b[0], b[1], b[2], b[3] = b[0], b[1], b[2], b[3], a[0], a[1], a[2], a[3]
			continue
		case swapPop:
			slot(sp, int(item.high)+1).set(slot(sp, 1))
			sp = unsafe.Add(sp, -32)
			continue
		case uint16(ADD):
			slot(sp, 2).sum(slot(sp, 1), slot(sp, 2))
			sp = unsafe.Add(sp, -32)
			continue
		case uint16(SUB):
			slot(sp, 2).diff(slot(sp, 1), slot(sp, 2))
			sp = unsafe.Add(sp, -32)
			continue
		case uint16(MUL):
			slot(sp, 2).product(slot(sp, 1), slot(sp, 2))
			sp = unsafe.Add(sp, -32)
			continue
		case uint16(DIV):
			slot(sp, 2).quotient(slot(sp, 1), slot(sp, 2))
			sp = unsafe.Add(sp, -32)
			continue
		case uint16(MOD):
			slot(sp, 2).remainder(slot(sp, 1), slot(sp, 2))
			sp = unsafe.Add(sp, -32)
			continue
		case uint16(SDIV):
			a, b := (*uint256.Int)(slot(sp, 1)), (*uint256.Int)(slot(sp, 2))
			b.SDiv(a, b)
			sp = unsafe.Add(sp, -32)
			continue
		case uint16(SMOD):
			a, b := (*uint256.Int)(slot(sp, 1)), (*uint256.Int)(slot(sp, 2))
			b.SMod(a, b)
			sp = unsafe.Add(sp, -32)
			continue
		case uint16(ADDMOD):
			a, b, m := (*uint256.Int)(slot(sp, 1)), (*uint256.Int)(slot(sp, 2)), (*uint256.Int)(slot(sp, 3))
			m.AddMod(a, b, m)
			sp = unsafe.Add(sp, -64)
			continue
		case uint16(MULMOD):
			a, b, m := (*uint256.Int)(slot(sp, 1)), (*uint256.Int)(slot(sp, 2)), (*uint256.Int)(slot(sp, 3))
			m.MulMod(a, b, m)
			sp = unsafe.Add(sp, -64)
			continue
		case uint16(SIGNEXTEND):
			a, b := (*uint256.Int)(slot(sp, 1)), (*uint256.Int)(slot(sp, 2))
			b.ExtendSign(b, a)
			sp = unsafe.Add(sp, -32)
			continue
		case addK:
			slot(sp, 1).sum(slot(sp, 1), (*U256)(unsafe.Add(words, uintptr(item.arg)*32)))
			continue
		case subK:
			slot(sp, 1).diff(slot(sp, 1), (*U256)(unsafe.Add(words, uintptr(item.arg)*32)))
			continue
		case rsubK:
			slot(sp, 1).diff((*U256)(unsafe.Add(words, uintptr(item.arg)*32)), slot(sp, 1))
			continue
		case mulK:
			slot(sp, 1).product(slot(sp, 1), (*U256)(unsafe.Add(words, uintptr(item.arg)*32)))
			continue
		case divRecipK:
			slot(sp, 1).divPrepared((*U256)(unsafe.Add(words, uintptr(item.arg)*32)))
			continue
		case dupSwapMul, dupSwapAdd:
			x, y := slot(sp, 1), slot(sp, 2)
			prior := *y
			y.set(x)
			if item.op == dupSwapMul {
				x.product(x, &prior)
			} else {
				x.sum(x, &prior)
			}
			continue
		case divK:
			slot(sp, 1).quotient(slot(sp, 1), (*U256)(unsafe.Add(words, uintptr(item.arg)*32)))
			continue
		case andK:
			a, b := slot(sp, 1), (*U256)(unsafe.Add(words, uintptr(item.arg)*32))
			a[0], a[1], a[2], a[3] = a[0]&b[0], a[1]&b[1], a[2]&b[2], a[3]&b[3]
			continue
		case dupAdd:
			slot(sp, 1).sum(slot(sp, 1), slot(sp, int(item.high)))
			continue
		case uint16(LT):
			*slot(sp, 2) = U256{slot(sp, 1).less(slot(sp, 2))}
			sp = unsafe.Add(sp, -32)
			continue
		case uint16(GT):
			*slot(sp, 2) = U256{slot(sp, 2).less(slot(sp, 1))}
			sp = unsafe.Add(sp, -32)
			continue
		case uint16(SLT):
			*slot(sp, 2) = flag((*uint256.Int)(slot(sp, 1)).Slt((*uint256.Int)(slot(sp, 2))))
			sp = unsafe.Add(sp, -32)
			continue
		case uint16(SGT):
			*slot(sp, 2) = flag((*uint256.Int)(slot(sp, 1)).Sgt((*uint256.Int)(slot(sp, 2))))
			sp = unsafe.Add(sp, -32)
			continue
		case uint16(EQ):
			*slot(sp, 2) = flag(slot(sp, 1).equal(slot(sp, 2)))
			sp = unsafe.Add(sp, -32)
			continue
		case uint16(ISZERO):
			*slot(sp, 1) = flag(slot(sp, 1).zero())
			continue
		case uint16(AND):
			a, b := slot(sp, 1), slot(sp, 2)
			b[0], b[1], b[2], b[3] = a[0]&b[0], a[1]&b[1], a[2]&b[2], a[3]&b[3]
			sp = unsafe.Add(sp, -32)
			continue
		case uint16(OR):
			a, b := slot(sp, 1), slot(sp, 2)
			b[0], b[1], b[2], b[3] = a[0]|b[0], a[1]|b[1], a[2]|b[2], a[3]|b[3]
			sp = unsafe.Add(sp, -32)
			continue
		case uint16(XOR):
			a, b := slot(sp, 1), slot(sp, 2)
			b[0], b[1], b[2], b[3] = a[0]^b[0], a[1]^b[1], a[2]^b[2], a[3]^b[3]
			sp = unsafe.Add(sp, -32)
			continue
		case uint16(NOT):
			a := slot(sp, 1)
			a[0], a[1], a[2], a[3] = ^a[0], ^a[1], ^a[2], ^a[3]
			continue
		case uint16(BYTE):
			(*uint256.Int)(slot(sp, 2)).Byte((*uint256.Int)(slot(sp, 1)))
			sp = unsafe.Add(sp, -32)
			continue
		case uint16(SHL):
			a, b := slot(sp, 1), (*uint256.Int)(slot(sp, 2))
			if a[1]|a[2]|a[3] == 0 && a[0] < 256 {
				b.Lsh(b, uint(a[0]))
			} else {
				b.Clear()
			}
			sp = unsafe.Add(sp, -32)
			continue
		case uint16(SHR):
			a, b := slot(sp, 1), (*uint256.Int)(slot(sp, 2))
			if a[1]|a[2]|a[3] == 0 && a[0] < 256 {
				b.Rsh(b, uint(a[0]))
			} else {
				b.Clear()
			}
			sp = unsafe.Add(sp, -32)
			continue
		case uint16(SAR):
			a, b := slot(sp, 1), (*uint256.Int)(slot(sp, 2))
			if a[1]|a[2]|a[3] == 0 && a[0] < 256 {
				b.SRsh(b, uint(a[0]))
			} else if b.Sign() >= 0 {
				b.Clear()
			} else {
				b.SetAllOne()
			}
			sp = unsafe.Add(sp, -32)
			continue
		case shlK:
			a := (*uint256.Int)(slot(sp, 1))
			a.Lsh(a, uint(item.arg))
			continue
		case shrK:
			a := (*uint256.Int)(slot(sp, 1))
			a.Rsh(a, uint(item.arg))
			continue
		case sarK:
			a := (*uint256.Int)(slot(sp, 1))
			a.SRsh(a, uint(item.arg))
			continue
		case dupAddMload, mloadSar, uint16(MLOAD):
			a := slot(sp, 1)
			if item.op == dupAddMload {
				a.sum(a, slot(sp, int(item.high)))
			}
			if have := uint64(len(mem.store)); a[1]|a[2]|a[3] != 0 || a[0] >= have || have-a[0] < 32 {
				if a[1]|a[2]|a[3] != 0 {
					return nil, ErrGasUintOverflow
				}
				if gas, err = mem.expand(a[0], 32, gas); err != nil {
					return nil, err
				}
			}
			addr := unsafe.Add(unsafe.Pointer(unsafe.SliceData(mem.store)), a[0])
			if item.op == mloadSar && item.arg >= 192 {
				top := int64(binary.BigEndian.Uint64((*[8]byte)(addr)[:]))
				sign := uint64(top >> 63)
				*a = U256{uint64(top >> (item.arg - 192)), sign, sign, sign}
			} else {
				a.loadWord(addr)
				if item.op == mloadSar {
					word := (*uint256.Int)(a)
					word.SRsh(word, uint(item.arg))
				}
			}
			continue
		case mloadK:
			if uint64(item.arg)+32 > uint64(len(mem.store)) {
				if gas, err = mem.expand(uint64(item.arg), 32, gas); err != nil {
					return nil, err
				}
			}
			(*U256)(sp).loadWord(unsafe.Add(unsafe.Pointer(unsafe.SliceData(mem.store)), item.arg))
			sp = unsafe.Add(sp, 32)
			continue
		case uint16(MSTORE):
			a := slot(sp, 1)
			if have := uint64(len(mem.store)); a[1]|a[2]|a[3] != 0 || a[0] >= have || have-a[0] < 32 {
				if a[1]|a[2]|a[3] != 0 {
					return nil, ErrGasUintOverflow
				}
				if gas, err = mem.expand(a[0], 32, gas); err != nil {
					return nil, err
				}
			}
			slot(sp, 2).storeWord(unsafe.Add(unsafe.Pointer(unsafe.SliceData(mem.store)), a[0]))
			sp = unsafe.Add(sp, -64)
			continue
		case mstoreK:
			if uint64(item.arg)+32 > uint64(len(mem.store)) {
				if gas, err = mem.expand(uint64(item.arg), 32, gas); err != nil {
					return nil, err
				}
			}
			slot(sp, 1).storeWord(unsafe.Add(unsafe.Pointer(unsafe.SliceData(mem.store)), item.arg))
			sp = unsafe.Add(sp, -32)
			continue
		case dupMstore:
			a := slot(sp, int(item.high))
			if have := uint64(len(mem.store)); a[1]|a[2]|a[3] != 0 || a[0] >= have || have-a[0] < 32 {
				if a[1]|a[2]|a[3] != 0 {
					return nil, ErrGasUintOverflow
				}
				if gas, err = mem.expand(a[0], 32, gas); err != nil {
					return nil, err
				}
			}
			slot(sp, 1).storeWord(unsafe.Add(unsafe.Pointer(unsafe.SliceData(mem.store)), a[0]))
			sp = unsafe.Add(sp, -32)
			continue
		case uint16(MSTORE8):
			a := slot(sp, 1)
			if a[1]|a[2]|a[3] != 0 || a[0] >= uint64(len(mem.store)) {
				if a[1]|a[2]|a[3] != 0 {
					return nil, ErrGasUintOverflow
				}
				if gas, err = mem.expand(a[0], 1, gas); err != nil {
					return nil, err
				}
			}
			*(*byte)(unsafe.Add(unsafe.Pointer(unsafe.SliceData(mem.store)), a[0])) = byte(slot(sp, 2)[0])
			sp = unsafe.Add(sp, -64)
			continue
		case uint16(MSIZE):
			*(*U256)(sp) = U256{uint64(len(mem.store))}
			sp = unsafe.Add(sp, 32)
			continue
		case uint16(GAS):
			*(*U256)(sp) = U256{gas}
			sp = unsafe.Add(sp, 32)
			continue
		case uint16(CALLDATASIZE):
			*(*U256)(sp) = U256{uint64(len(c.Input))}
			sp = unsafe.Add(sp, 32)
			continue
		case uint16(RETURNDATASIZE):
			*(*U256)(sp) = U256{uint64(len(evm.returnData))}
			sp = unsafe.Add(sp, 32)
			continue
		case uint16(CALLDATALOAD):
			a := slot(sp, 1)
			if have := uint64(len(c.Input)); a[1]|a[2]|a[3] == 0 && a[0] < have && have-a[0] >= 32 {
				a.loadWord(unsafe.Add(unsafe.Pointer(unsafe.SliceData(c.Input)), a[0]))
			} else if a[1]|a[2]|a[3] == 0 {
				(*uint256.Int)(a).SetBytes(getData(c.Input, a[0], 32))
			} else {
				*a = U256{}
			}
			continue
		case uint16(CALLVALUE):
			(*U256)(sp).set((*U256)(c.value))
			sp = unsafe.Add(sp, 32)
			continue
		case uint16(CALLER):
			(*U256)(sp).setAddress((*[20]byte)(&c.caller))
			sp = unsafe.Add(sp, 32)
			continue
		case uint16(ADDRESS):
			(*U256)(sp).setAddress((*[20]byte)(&c.address))
			sp = unsafe.Add(sp, 32)
			continue
		case uint16(SLOAD):
			if flat == nil {
				break
			}
			i := f.slots.lookup(flat, &c.address, slot(sp, 1))
			value, cold := flat.load(i, &c.address, lists)
			if lists {
				cost := params.WarmStorageReadCostEIP2929
				if cold {
					cost = params.ColdSloadCostEIP2929
				}
				if gas < cost {
					return nil, ErrOutOfGas
				}
				gas -= cost
			}
			slot(sp, 1).loadWord(unsafe.Pointer(&value))
			continue
		case uint16(SSTORE):
			if flat == nil || refund == 0 {
				break
			}
			if gas <= params.SstoreSentryGasEIP2200 {
				return nil, ErrOutOfGas
			}
			if evm.readOnly {
				return nil, ErrWriteProtection
			}
			i := f.slots.lookup(flat, &c.address, slot(sp, 1))
			value := common.Hash((*uint256.Int)(slot(sp, 2)).Bytes32())
			cost, add, sub := flat.store(i, &c.address, &value, refund)
			if sub != 0 {
				flat.SubRefund(sub)
			}
			if add != 0 {
				flat.AddRefund(add)
			}
			if gas < cost {
				return nil, ErrOutOfGas
			}
			gas -= cost
			sp = unsafe.Add(sp, -64)
			continue
		case uint16(KECCAK256):
			offset, length := slot(sp, 1), slot(sp, 2)
			var data []byte
			if !length.zero() {
				have := uint64(len(mem.store))
				if offset[1]|offset[2]|offset[3]|length[1]|length[2]|length[3] != 0 || length[0] > have || offset[0] > have-length[0] {
					break
				}
				cost := (length[0] + 31) / 32 * params.Keccak256WordGas
				if gas < cost {
					return nil, ErrOutOfGas
				}
				gas -= cost
				data = mem.store[offset[0] : offset[0]+length[0]]
			}
			if err = evm.hashPreimage(data, length); err != nil {
				return nil, err
			}
			sp = unsafe.Add(sp, -32)
			continue
		case uint16(MCOPY):
			// Copy within the current memory size; growth takes the table entry.
			d, src, l, have := slot(sp, 1), slot(sp, 2), slot(sp, 3), uint64(len(mem.store))
			if d[1]|d[2]|d[3]|src[1]|src[2]|src[3]|l[1]|l[2]|l[3] != 0 || l[0] == 0 || l[0] > have || d[0] > have-l[0] || src[0] > have-l[0] {
				break
			}
			if cost := (l[0] + 31) / 32 * params.CopyGas; gas < cost {
				return nil, ErrOutOfGas
			} else {
				gas -= cost
			}
			copy(mem.store[d[0]:d[0]+l[0]], mem.store[src[0]:src[0]+l[0]])
			sp = unsafe.Add(sp, -96)
			continue
		case uint16(TLOAD):
			if flat == nil {
				break
			}
			i := f.slots.lookup(flat, &c.address, slot(sp, 1))
			slot(sp, 1).set(&flat.entries[i].value.transient)
			continue
		case uint16(TSTORE):
			if flat == nil {
				break
			}
			if evm.readOnly {
				return nil, ErrWriteProtection
			}
			i := f.slots.lookup(flat, &c.address, slot(sp, 1))
			flat.setTransient(i, slot(sp, 2))
			sp = unsafe.Add(sp, -64)
			continue
		case uint16(JUMPI):
			sp = unsafe.Add(sp, -64)
			if (*U256)(sp).zero() {
				continue
			}
			dest = (*U256)(unsafe.Add(sp, 32))
			goto jump
		case uint16(JUMP):
			sp = unsafe.Add(sp, -32)
			dest = (*U256)(sp)
			goto jump
		case jumpOp:
			goto branch
		case jumpiOp:
			sp = unsafe.Add(sp, -32)
			if (*U256)(sp).zero() {
				continue
			}
			goto branch
		case zeroJumpi:
			sp = unsafe.Add(sp, -32)
			taken = (*U256)(sp).zero()
			goto compare
		case ltJumpi:
			taken = slot(sp, 1).less(slot(sp, 2)) != 0
			sp = unsafe.Add(sp, -64)
			goto compare
		case gtJumpi:
			taken = slot(sp, 2).less(slot(sp, 1)) != 0
			sp = unsafe.Add(sp, -64)
			goto compare
		case sltJumpi:
			taken = (*uint256.Int)(slot(sp, 1)).Slt((*uint256.Int)(slot(sp, 2)))
			sp = unsafe.Add(sp, -64)
			goto compare
		case sgtJumpi:
			taken = (*uint256.Int)(slot(sp, 1)).Sgt((*uint256.Int)(slot(sp, 2)))
			sp = unsafe.Add(sp, -64)
			goto compare
		case eqJumpi:
			taken = slot(sp, 1).equal(slot(sp, 2))
			sp = unsafe.Add(sp, -64)
			goto compare
		case dupCompareJumpi:
			left, right := slot(sp, int(item.low)), slot(sp, int(item.high))
			switch OpCode(item.sub) {
			case LT:
				taken = left.less(right) != 0
			case GT:
				taken = right.less(left) != 0
			case EQ:
				taken = left.equal(right)
			}
			if !taken {
				continue
			}
			goto branch
		case dupJumpi:
			// sub is 1 when an ISZERO precedes the branch.
			if slot(sp, int(item.high)).zero() != (item.sub != 0) {
				continue
			}
			goto branch
		case linkOp:
			if item.arg == 0 {
				at = int(uintptr(unsafe.Pointer(item))-uintptr(items)) >> 4
				n = scheduleEntry(probe, s, int(item.pc), eager)
				s.items[at].arg = uint32(n + 1)
				goto moved
			}
			next = unsafe.Add(items, uintptr(item.arg-1)*16)
			continue
		case invalidOp:
			return nil, &ErrInvalidOpCode{opcode: OpCode(item.arg)}
		case returnK, revertK:
			offset, length := uint64(item.pc), uint64(item.arg)
			if length != 0 && offset+length > uint64(len(mem.store)) {
				if gas, err = mem.expand(offset, length, gas); err != nil {
					return nil, err
				}
			}
			c.Gas = gas
			out := evm.output(&f.scope, offset, length)
			if item.op == revertK {
				evm.returnData = out
				return out, ErrExecutionReverted
			}
			return out, nil
		case uint16(STOP):
			c.Gas = gas
			return nil, nil
		}
		// Every other opcode runs through its table entry.
		op = OpCode(item.op)
		at = int(uintptr(next)-uintptr(items)) >> 4
		st.data, c.Gas = f.words[:int(uintptr(sp)-uintptr(base))>>5], gas
		res, err = evm.executeOp(f, op)
		if err != nil {
			if err == errStopToken {
				err = nil
			}
			return res, err
		}
		sp, gas = unsafe.Add(base, len(st.data)*32), c.Gas
		// A nested frame may have compiled more of this schedule.
		items, words = unsafe.Pointer(unsafe.SliceData(s.items)), unsafe.Pointer(unsafe.SliceData(s.words))
		next = unsafe.Add(items, at*16)
		continue
	compare:
		// sub is 1 when an ISZERO between comparison and branch inverts it.
		if taken == (item.sub != 0) {
			continue
		}
	branch:
		if evm.abort.Load() {
			c.Gas = gas
			return nil, nil
		}
		if item.arg != 0 {
			next = unsafe.Add(items, uintptr(item.arg-1)*16)
			continue
		}
		at = int(uintptr(unsafe.Pointer(item))-uintptr(items)) >> 4
		if n = scheduleTarget(probe, s, uint64(item.pc), eager); n < 0 {
			f.pc = uint64(item.pc)
			goto unresolved
		}
		s.items[at].arg = uint32(n + 1)
		goto moved
	jump:
		if evm.abort.Load() {
			c.Gas = gas
			return nil, nil
		}
		if dest[1]|dest[2]|dest[3] != 0 {
			return nil, ErrInvalidJump
		}
		if dest[0] < size {
			if page = *(**[256]uint32)(unsafe.Add(labels, dest[0]>>8*8)); page != nil {
				if l := page[dest[0]&255]; l >= jumpdestLabel {
					next = unsafe.Add(items, uintptr(l-jumpdestLabel-1)*16)
					continue
				}
			}
		}
		if n = scheduleTarget(probe, s, dest[0], eager); n < 0 {
			f.pc = dest[0]
			goto unresolved
		}
	moved:
		// Compilation may have reallocated the schedule.
		items, words = unsafe.Pointer(unsafe.SliceData(s.items)), unsafe.Pointer(unsafe.SliceData(s.words))
		next = unsafe.Add(items, n*16)
		continue
	unresolved:
		if n == invalidTarget {
			return nil, ErrInvalidJump
		}
		// Tier 0 takes over at the destination in f.pc.
		st.data, c.Gas = f.words[:int(uintptr(sp)-uintptr(base))>>5], gas
		return nil, errTier
	}
}
func (evm *EVM) executeOp(f *frameSlab, op OpCode) ([]byte, error) {
	rule := evm.table[op]
	st := &f.stack
	if rule.undefined {
		return nil, &ErrInvalidOpCode{opcode: op}
	}
	if op == MLOAD || op == MSTORE || op == MSTORE8 {
		offset := st.peek()
		n := uint64(32)
		if op == MSTORE8 {
			n = 1
		}
		length := uint64(f.memory.Len())
		if !offset.IsUint64() || offset[0] > length || length-offset[0] < n {
			if !offset.IsUint64() || offset[0] > 0x1fffffffe0-n {
				return nil, ErrGasUintOverflow
			}
			size := (offset[0] + n + 31) &^ uint64(31)
			cost, err := memoryGasCost(&f.memory, size)
			if err != nil {
				return nil, err
			}
			if f.scope.Contract.Gas < cost {
				return nil, ErrOutOfGas
			}
			f.scope.Contract.Gas -= cost
			f.memory.Resize(size)
		}
		switch op {
		case MSTORE:
			return opMstore(&f.pc, evm, &f.scope)
		case MLOAD:
			return opMload(&f.pc, evm, &f.scope)
		default:
			return opMstore8(&f.pc, evm, &f.scope)
		}
	}
	if rule.dynamicGas != nil {
		var size uint64
		if rule.memorySize != nil {
			n, overflow := rule.memorySize(st)
			if overflow {
				return nil, ErrGasUintOverflow
			}
			size, overflow = math.SafeMul(toWordSize(n), 32)
			if overflow {
				return nil, ErrGasUintOverflow
			}
		}
		cost, err := rule.dynamicGas(evm, f.scope.Contract, st, &f.memory, size)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrOutOfGas, err)
		}
		if f.scope.Contract.Gas < cost {
			return nil, ErrOutOfGas
		}
		f.scope.Contract.Gas -= cost
		if size != 0 {
			f.memory.Resize(size)
		}
	}
	switch {
	case op >= PUSH1 && op <= PUSH32:
		n := pushSize(op)
		v := immediate(f.scope.Contract.Code, int(f.pc), n)
		st.push(&v)
		f.pc += uint64(n)
	case op == PUSH0:
		st.data = append(st.data, U256{})
	case op >= DUP1 && op <= DUP16:
		st.dup(int(op-DUP1) + 1)
	case op >= SWAP1 && op <= SWAP16:
		i := len(st.data) - 1
		j := i - int(op-SWAP1) - 1
		st.data[i], st.data[j] = st.data[j], st.data[i]
	default:
		switch op {
		case ADD, SUB, MUL, DIV, MOD:
			a := U256(st.pop())
			b := &st.data[len(st.data)-1]
			switch op {
			case ADD:
				*b = a.add(*b)
			case SUB:
				*b = a.sub(*b)
			case MUL:
				*b = a.mul(*b)
			case DIV, MOD:
				*b = a.div(*b, op == MOD)
			}
		case AND:
			a := st.pop()
			b := st.peek()
			b.And(b, &a)
		case POP:
			st.pop()
		case JUMPDEST:
		case MLOAD:
			return opMload(&f.pc, evm, &f.scope)
		case MSTORE:
			return opMstore(&f.pc, evm, &f.scope)
		case SHL:
			return opSHL(&f.pc, evm, &f.scope)
		case SHR:
			return opSHR(&f.pc, evm, &f.scope)
		default:
			return rule.execute(&f.pc, evm, &f.scope)
		}
	}
	return nil, nil
}
