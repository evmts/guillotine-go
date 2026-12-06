package vm

import (
	"fmt"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/math"
	"github.com/holiman/uint256"
	"sync"
	"unsafe"
)

type frameSlab struct {
	contract Contract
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
	for i, f := range evm.frames {
		f.scope = ScopeContext{}
		f.contract = Contract{}
		if cap(f.memory.store) > 256<<10 {
			f.memory.store = nil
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
	return f
}
func (evm *EVM) heat(c *Contract, local *heatEntry) *heatEntry {
	if c.CodeHash == (common.Hash{}) {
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
	if cache.entries == nil {
		cache.entries = make(map[codeKey]*heatEntry)
	}
	entry := cache.entries[k]
	if entry == nil {
		if len(cache.entries) >= 1024 {
			clear(cache.entries)
		}
		entry = new(heatEntry)
		cache.entries[k] = entry
	}
	return entry
}
func (evm *EVM) runFast(f *frameSlab) ([]byte, error) {
	c := f.scope.Contract
	var local heatEntry
	var heat *heatEntry
	if evm.Config.Tier != Tier0 && uint64(len(c.Code)) <= 1<<30 {
		heat = evm.heat(c, &local)
		if evm.Config.Tier == Tier1 || heat.plan != nil || heat.calls >= 3 {
			if heat.plan == nil {
				heat.plan = compile(c.Code, evm.table)
			}
			c.schedule = heat.plan
			return evm.scheduled(f, 0)
		}
		heat.calls++
	}
	return evm.baseline(f, heat)
}
func stackCheck(st *Stack, low, high int) error {
	if st.len() < low {
		return &ErrStackUnderflow{stackLen: st.len(), required: low}
	}
	if st.len() > high {
		return &ErrStackOverflow{stackLen: st.len(), limit: high}
	}
	return nil
}
func (evm *EVM) baseline(f *frameSlab, heat *heatEntry) ([]byte, error) {
	c := f.scope.Contract
	for f.pc < uint64(len(c.Code)) {
		pc := f.pc
		op := OpCode(c.Code[pc])
		rule := evm.table[op]
		if err := stackCheck(&f.stack, rule.minStack, rule.maxStack); err != nil {
			return nil, err
		}
		if c.Gas < rule.constantGas {
			return nil, ErrOutOfGas
		}
		c.Gas -= rule.constantGas
		result, err := evm.executeOp(f, op)
		if err == errStopToken {
			return result, nil
		}
		if err != nil {
			return result, err
		}
		f.pc++
		if heat != nil && f.pc <= pc && (op == JUMP || op == JUMPI) {
			heat.backedges++
			// Compilation scans the entire bytecode. Charge more loop
			// visits for large contracts whose cold path runs a tiny prefix.
			if heat.backedges >= 3+len(c.Code)/256 {
				if heat.plan == nil {
					heat.plan = compile(c.Code, evm.table)
				}
				c.schedule = heat.plan
				return evm.scheduled(f, int(c.schedule.labels[f.pc])-1)
			}
		}
	}
	return nil, nil
}
func (evm *EVM) scheduled(f *frameSlab, ip int) ([]byte, error) {
	c := f.scope.Contract
	s := c.schedule
	st := &f.stack
	for {
		// Every jump target resolves to a block header. Fallthrough always
		// terminates at the STOP sentinel emitted by compile.
		item := *(*DispatchItem)(unsafe.Add(unsafe.Pointer(unsafe.SliceData(s.items)), uintptr(ip)*unsafe.Sizeof(DispatchItem{})))
		ip++
		switch item.op {
		case blockOp:
			if st.len() < int(item.low) || st.len() > int(item.high) || c.Gas < uint64(item.arg) {
				// Replay just this failing path in order so an earlier side effect or
				// a more specific error has the same behavior as the baseline.
				f.pc = uint64(item.pc)
				return evm.baseline(f, nil)
			}
			c.Gas -= uint64(item.arg)
			continue
		case uint16(JUMPDEST):
			continue
		case uint16(POP):
			st.pop()
			continue
		case uint16(ADD), uint16(SUB), uint16(MUL):
			a := U256(st.pop())
			v := (*U256)(st.peek())
			switch OpCode(item.op) {
			case ADD:
				*v = a.add(*v)
			case SUB:
				*v = a.sub(*v)
			case MUL:
				*v = a.mul(*v)
			}
			continue
		case uint16(ISZERO):
			v := st.peek()
			if v.IsZero() {
				v.SetOne()
			} else {
				v.Clear()
			}
			continue
		case uint16(AND):
			a := st.pop()
			v := st.peek()
			v.And(v, &a)
			continue
		case literalOp:
			st.push(&s.words[item.arg])
			continue
		case literalPair:
			word := s.words[item.arg]
			var top *uint256.Int
			if OpCode(item.sub) != MLOAD {
				top = st.peek()
			}
			switch OpCode(item.sub) {
			case ADD:
				*(*U256)(top) = U256(word).add(U256(*top))
				continue
			case SUB:
				*(*U256)(top) = U256(word).sub(U256(*top))
				continue
			case MUL:
				*(*U256)(top) = U256(word).mul(U256(*top))
				continue
			case AND:
				top.And(top, &word)
				continue
			case SHL, SHR:
				if !word.LtUint64(256) {
					top.Clear()
				} else if OpCode(item.sub) == SHL {
					top.Lsh(top, uint(word[0]))
				} else {
					top.Rsh(top, uint(word[0]))
				}
				continue
			}
			st.push(&word)
			item.op = item.sub
		case staticBranch, compareBranch:
			if evm.Cancelled() {
				return nil, nil
			}
			take := true
			if item.op == compareBranch {
				a := st.pop()
				switch OpCode(item.sub) {
				case ISZERO:
					take = a.IsZero()
				case EQ:
					b := st.pop()
					take = a == b
				case LT:
					b := st.pop()
					take = a.Lt(&b)
				case GT:
					b := st.pop()
					take = a.Gt(&b)
				}
			} else if OpCode(item.sub) == JUMPI {
				v := st.pop()
				take = !v.IsZero()
			}
			if take {
				if item.arg == 0 {
					return nil, ErrInvalidJump
				}
				ip = int(item.arg) - 1
			}
			continue
		case mask160:
			v := st.peek()
			v[3] = 0
			v[2] &= 0xffffffff
			continue
		case dupAddLoad:
			a := U256(*st.Back(int(item.sub)))
			v := (*U256)(st.peek())
			*v = a.add(*v)
			item.op = uint16(MLOAD)
		case loadShiftSigned:
			if _, err := evm.executeOp(f, MLOAD); err != nil {
				return nil, err
			}
			shift := s.words[item.arg]
			n := uint(255)
			if shift.LtUint64(256) {
				n = uint(shift[0])
			}
			v := st.peek()
			v.SRsh(v, n)
			continue
		case dupStore:
			st.dup(2)
			item.op = uint16(MSTORE)
		case swapPop:
			a := st.pop()
			*st.peek() = a
			continue
		}
		op := OpCode(item.op)
		if op >= DUP1 && op <= DUP16 {
			st.dup(int(op-DUP1) + 1)
			continue
		}
		if op >= SWAP1 && op <= SWAP16 {
			i := st.len() - 1
			j := i - int(op-SWAP1) - 1
			st.data[i], st.data[j] = st.data[j], st.data[i]
			continue
		}
		f.pc = uint64(item.pc)
		result, err := evm.executeOp(f, op)
		if err == errStopToken {
			return result, nil
		}
		if err != nil {
			return result, err
		}
		if (op == JUMP || op == JUMPI) && f.pc != uint64(item.pc) {
			ip = int(s.labels[f.pc+1]) - 1
		}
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
