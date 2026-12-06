package vm

import (
	"hash/maphash"
	"sort"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/params"
)

// FlatState holds transaction-local storage values and warmth in dense,
// pointer-free entries. Persistent writes reach the trie backend immediately.
// A journal refers to dense indices, which survive rehashing.
type FlatState struct {
	StateDB
	seed        maphash.Seed
	buckets     []uint32
	entries     []slotEntry
	undo        []slotUndo
	checkpoints []checkpoint
}
type slotKey struct {
	address     common.Address
	key         common.Hash
	addressOnly bool
}
type slotValue struct {
	current, original, transient common.Hash
	warm, loaded                 bool
}
type slotEntry struct {
	key   slotKey
	value slotValue
}
type slotUndo struct {
	index int
	prev  slotValue
}
type checkpoint struct{ snapshot, undo int }

func NewFlatState(db StateDB) *FlatState { return &FlatState{StateDB: db, seed: maphash.MakeSeed()} }
func (s *FlatState) bucket(k slotKey) int {
	mask := len(s.buckets) - 1
	i := int(maphash.Comparable(s.seed, k)) & mask
	for s.buckets[i] != 0 && s.entries[s.buckets[i]-1].key != k {
		i = (i + 1) & mask
	}
	return i
}
func (s *FlatState) index(k slotKey) int {
	if len(s.entries)*2 >= len(s.buckets) {
		s.buckets = make([]uint32, max(32, len(s.buckets)*2))
		for i := range s.entries {
			s.buckets[s.bucket(s.entries[i].key)] = uint32(i + 1)
		}
	}
	b := s.bucket(k)
	if v := s.buckets[b]; v != 0 {
		return int(v) - 1
	}
	s.entries = append(s.entries, slotEntry{key: k})
	s.buckets[b] = uint32(len(s.entries))
	return len(s.entries) - 1
}
func (s *FlatState) save(i int) {
	if len(s.checkpoints) > 0 {
		s.undo = append(s.undo, slotUndo{i, s.entries[i].value})
	}
}
func (s *FlatState) Snapshot() int {
	id := s.StateDB.Snapshot()
	s.checkpoints = append(s.checkpoints, checkpoint{id, len(s.undo)})
	return id
}
func (s *FlatState) RevertToSnapshot(id int) {
	i := sort.Search(len(s.checkpoints), func(i int) bool { return s.checkpoints[i].snapshot >= id })
	if i == len(s.checkpoints) || s.checkpoints[i].snapshot != id {
		panic("unknown flat state snapshot")
	}
	s.StateDB.RevertToSnapshot(id)
	n := s.checkpoints[i].undo
	for j := len(s.undo) - 1; j >= n; j-- {
		u := s.undo[j]
		s.entries[u.index].value = u.prev
	}
	s.undo = s.undo[:n]
	s.checkpoints = s.checkpoints[:i]
}
func (s *FlatState) reset() {
	clear(s.buckets)
	s.entries = s.entries[:0]
	s.undo = s.undo[:0]
	s.checkpoints = s.checkpoints[:0]
}
func (s *FlatState) Finalise(deleteEmpty bool) { s.StateDB.Finalise(deleteEmpty); s.reset() }
func (s *FlatState) Prepare(r params.Rules, sender, coinbase common.Address, dest *common.Address, pre []common.Address, list types.AccessList) {
	s.reset()
	s.StateDB.Prepare(r, sender, coinbase, dest, pre, list)
	if !r.IsBerlin {
		return
	}
	s.AddAddressToAccessList(sender)
	if dest != nil {
		s.AddAddressToAccessList(*dest)
	}
	for _, a := range pre {
		s.AddAddressToAccessList(a)
	}
	if r.IsShanghai {
		s.AddAddressToAccessList(coinbase)
	}
	for _, tuple := range list {
		s.AddAddressToAccessList(tuple.Address)
		for _, k := range tuple.StorageKeys {
			s.AddSlotToAccessList(tuple.Address, k)
		}
	}
}
func (s *FlatState) warm(k slotKey) {
	i := s.index(k)
	if !s.entries[i].value.warm {
		s.save(i)
		s.entries[i].value.warm = true
	}
}
func (s *FlatState) AddAddressToAccessList(a common.Address) {
	s.warm(slotKey{address: a, addressOnly: true})
}
func (s *FlatState) AddSlotToAccessList(a common.Address, k common.Hash) {
	s.AddAddressToAccessList(a)
	s.warm(slotKey{address: a, key: k})
}
func (s *FlatState) AddressInAccessList(a common.Address) bool {
	i := s.index(slotKey{address: a, addressOnly: true})
	return s.entries[i].value.warm
}
func (s *FlatState) SlotInAccessList(a common.Address, k common.Hash) (bool, bool) {
	warm := s.AddressInAccessList(a)
	i := s.index(slotKey{address: a, key: k})
	return warm, s.entries[i].value.warm
}
func (s *FlatState) GetTransientState(a common.Address, k common.Hash) common.Hash {
	i := s.index(slotKey{address: a, key: k})
	return s.entries[i].value.transient
}
func (s *FlatState) SetTransientState(a common.Address, k, v common.Hash) {
	i := s.index(slotKey{address: a, key: k})
	if s.entries[i].value.transient != v {
		s.save(i)
		s.entries[i].value.transient = v
	}
}
func (s *FlatState) storage(a common.Address, k common.Hash) int {
	i := s.index(slotKey{address: a, key: k})
	v := &s.entries[i].value
	if !v.loaded {
		s.save(i)
		v.current, v.original = s.StateDB.GetStateAndCommittedState(a, k)
		v.loaded = true
	}
	return i
}
func (s *FlatState) GetStateAndCommittedState(a common.Address, k common.Hash) (common.Hash, common.Hash) {
	i := s.storage(a, k)
	v := &s.entries[i].value
	return v.current, v.original
}
func (s *FlatState) GetState(a common.Address, k common.Hash) common.Hash {
	i := s.storage(a, k)
	return s.entries[i].value.current
}
func (s *FlatState) SetState(a common.Address, k, v common.Hash) common.Hash {
	i := s.storage(a, k)
	prev := s.entries[i].value.current
	if prev != v {
		s.save(i)
		s.StateDB.SetState(a, k, v)
		s.entries[i].value.current = v
	}
	return prev
}
func (s *FlatState) CreateAccount(a common.Address) {
	s.StateDB.CreateAccount(a)
	for i := range s.entries {
		e := &s.entries[i]
		if e.key.address == a && e.value.loaded {
			s.save(i)
			e.value.loaded = false
		}
	}
}
