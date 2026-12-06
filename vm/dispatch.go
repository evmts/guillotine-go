package vm

import (
	"fmt"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/math"
)

type frameSlab struct {
	words  [1024]U256
	stack  Stack
	memory Memory
	scope  ScopeContext
	pc     uint64
}

func (evm *EVM) frame(c *Contract) *frameSlab {
	if evm.depth > len(evm.frames) {
		evm.frames = append(evm.frames, new(frameSlab))
	}
	f := evm.frames[evm.depth-1]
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
	if cache.entries == nil {
		cache.entries = make(map[codeKey]*heatEntry)
	}
	k := codeKey{c.CodeHash, evm.table}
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
	if evm.Config.Tier != Tier0 {
		heat = evm.heat(c, &local)
		if evm.Config.Tier == Tier1 || heat.plan != nil || heat.heat >= 3 {
			if heat.plan == nil {
				heat.plan = compile(c.Code, evm.table)
			}
			c.schedule = heat.plan
			return evm.scheduled(f, 0)
		}
		heat.heat++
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
			heat.heat++
			if heat.heat >= 4 {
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
		item := s.items[ip]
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
		case literalOp:
			st.push(&s.words[item.arg])
			continue
		case literalPair:
			st.push(&s.words[item.arg])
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
		case dupStore:
			st.dup(2)
			item.op = uint16(MSTORE)
		case swapPop:
			a := st.pop()
			*st.peek() = a
			continue
		}
		op := OpCode(item.op)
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
