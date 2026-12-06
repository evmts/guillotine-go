package vm

import (
	"bytes"
	"encoding/binary"
	"math/bits"
	"math/rand/v2"
	"sync"
	"unsafe"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/core/tracing"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/params"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/holiman/uint256"
)

// FlatState holds transaction-local storage values and warmth in dense,
// pointer-free entries. Persistent writes reach the trie backend immediately.
// A journal refers to dense indices, which survive rehashing.
//
// Every account and code mutation must go through the wrapper: it caches
// contract code until a mutation or a rollback invalidates the cache.
type FlatState struct {
	StateDB
	buffered       bool
	secret         [5]uint64
	buckets        []uint32
	entries        []slotEntry
	undo           []slotUndo
	checkpoints    []checkpoint
	logs           []logRecord
	logData        []byte
	published      int
	accountChanges uint64
	debit, credit  cleanBalance
	// epoch advances at every snapshot and rollback.
	epoch uint64
	// Memo entries hold one plus a stable dense index.
	lastAddress  int
	slotMemo     [64]int
	materialized int // checkpoints with an underlying trie-backend revision
	// Active precompiles below 0x200 are warm without a table entry. The
	// bitmap is rebuilt only when the list passed to Prepare changes.
	precompiles [8]uint64
	active      []common.Address
	high        []common.Address // active precompiles outside the bitmap
	code        codeCache
}
type slotKey struct {
	address     common.Address
	key         common.Hash
	addressOnly bool
}
type slotValue struct {
	current, original   common.Hash
	transient           U256
	warm, loaded, dirty bool
}
type slotEntry struct {
	key   slotKey
	value slotValue
	// saved is the journal epoch that last recorded this entry. A second
	// write in the same epoch needs no second record.
	saved uint64
}
type slotUndo struct {
	index int
	prev  slotValue
}
type checkpoint struct {
	snapshot, undo, logs, data, published int
	accountChanges, epoch                 uint64
}
type cleanBalance struct {
	addr  common.Address
	value uint256.Int
	valid bool
}

func (s *FlatState) changeAccount() {
	s.accountChanges++
	s.debit.valid, s.credit.valid = false, false
}

type logRecord struct {
	block      uint64
	start, end int
}

// appendRLPHeader appends the string (0x80) or list (0xc0) length prefix.
func appendRLPHeader(dst []byte, tag byte, n int) []byte {
	if n < 56 {
		return append(dst, tag+byte(n))
	}
	var length [8]byte
	binary.BigEndian.PutUint64(length[:], uint64(n))
	width := (bits.Len(uint(n)) + 7) / 8
	return append(append(dst, tag+55+byte(width)), length[8-width:]...)
}

// appendLog encodes [address, topics, data] straight into the transaction
// buffer. Rollback truncates it and only committed receipts need Go objects.
func (s *FlatState) appendLog(address common.Address, block uint64, stack *Stack, topics int, data []byte) {
	start := len(s.logData)
	topicsSize := uint64(topics * 33)
	payload := uint64(21) + rlp.ListSize(topicsSize) + rlp.BytesSize(data)
	buf := appendRLPHeader(s.logData, 0xc0, int(payload))
	buf = append(append(buf, 0x94), address[:]...)
	buf = appendRLPHeader(buf, 0xc0, int(topicsSize))
	for i := 0; i < topics; i++ {
		word := stack.pop()
		topic := word.Bytes32()
		buf = append(append(buf, 0xa0), topic[:]...)
	}
	if len(data) != 1 || data[0] >= 0x80 {
		buf = appendRLPHeader(buf, 0x80, len(data))
	}
	s.logData = append(buf, data...)
	s.logs = append(s.logs, logRecord{block, start, len(s.logData)})
}

// codeCache maps an address to its code, including the empty code of an
// absent account, which the trie backend looks up again on every read.
type codeCache struct {
	buckets []uint32
	entries []codeEntry
	last    int // one plus the index of the most recent entry
	// A code mutation happened since the last transaction boundary, so a
	// rollback may restore different code.
	mutated bool
}
type codeEntry struct {
	address common.Address
	hashed  bool
	hash    common.Hash
	code    []byte
}

// flatBuffers recycles the tables of released states.
var flatBuffers = sync.Pool{New: func() any { return new(FlatState) }}

func NewFlatState(db StateDB) *FlatState {
	s := flatBuffers.Get().(*FlatState)
	s.StateDB = db
	s.epoch = 1
	// Secret multipliers keep chosen storage keys from colliding.
	for i := range s.secret {
		s.secret[i] = rand.Uint64() | 1
	}
	return s
}

// NewBufferedState owns storage, warmth and transient slots for a transaction.
// Use the wrapper for all VM operations. Finalise publishes surviving writes
// before trie commitment. A reverted simulation needs no trie writes.
func NewBufferedState(db StateDB) *FlatState {
	s := NewFlatState(db)
	s.buffered = true
	return s
}

// Release recycles the tables. The state must not be used afterwards.
func (s *FlatState) Release() {
	s.reset()
	s.dropCode()
	*s = FlatState{buckets: s.buckets, entries: s.entries, undo: s.undo, checkpoints: s.checkpoints, logs: s.logs, logData: s.logData, active: s.active[:0], high: s.high[:0],
		code: codeCache{buckets: s.code.buckets, entries: s.code.entries}}
	flatBuffers.Put(s)
}
func (s *FlatState) flush() {
	if !s.buffered {
		return
	}
	for i := range s.entries {
		e := &s.entries[i]
		if e.value.dirty {
			s.beforeBackendWrite()
			s.StateDB.SetState(e.key.address, e.key.key, e.value.current)
		}
	}
}

// Materialize receipt objects only when publishing surviving log records.
func (s *FlatState) publishLogs() {
	for ; s.published < len(s.logs); s.published++ {
		r := &s.logs[s.published]
		s.beforeBackendWrite()
		var log types.Log
		if err := rlp.DecodeBytes(s.logData[r.start:r.end], &log); err != nil {
			panic(err) // appendLog is the sole producer.
		}
		log.BlockNumber = r.block
		s.StateDB.AddLog(&log)
	}
}
func (s *FlatState) AddLog(log *types.Log) {
	s.publishLogs()
	s.beforeBackendWrite()
	s.StateDB.AddLog(log)
}
func sameAddress(a, b *common.Address) bool {
	return binary.LittleEndian.Uint64(a[:]) == binary.LittleEndian.Uint64(b[:]) &&
		binary.LittleEndian.Uint64(a[8:]) == binary.LittleEndian.Uint64(b[8:]) &&
		binary.LittleEndian.Uint32(a[16:]) == binary.LittleEndian.Uint32(b[16:])
}

// is compares keys a word at a time, starting with the low-order bytes of
// the slot number, where neighbouring slots differ.
func (k *slotKey) is(o *slotKey) bool {
	return binary.LittleEndian.Uint64(k.key[24:]) == binary.LittleEndian.Uint64(o.key[24:]) &&
		binary.LittleEndian.Uint64(k.key[16:]) == binary.LittleEndian.Uint64(o.key[16:]) &&
		binary.LittleEndian.Uint64(k.key[8:]) == binary.LittleEndian.Uint64(o.key[8:]) &&
		binary.LittleEndian.Uint64(k.key[:]) == binary.LittleEndian.Uint64(o.key[:]) &&
		k.addressOnly == o.addressOnly && sameAddress(&k.address, &o.address)
}
func mix(a, b uint64) uint64 {
	hi, lo := bits.Mul64(a, b)
	return hi ^ lo
}
func (s *FlatState) hash(k *slotKey) uint64 {
	a, w := k.address[:], k.key[:]
	tail := uint64(binary.LittleEndian.Uint32(a[16:]))
	if k.addressOnly {
		tail |= 1 << 32
	}
	h := mix(binary.LittleEndian.Uint64(a)^s.secret[0], binary.LittleEndian.Uint64(a[8:])^s.secret[1])
	h = mix(h^binary.LittleEndian.Uint64(w), binary.LittleEndian.Uint64(w[8:])^s.secret[2])
	h = mix(h^binary.LittleEndian.Uint64(w[16:]), binary.LittleEndian.Uint64(w[24:])^s.secret[3])
	return mix(h^tail, s.secret[4])
}
func (s *FlatState) bucket(k *slotKey) int {
	mask := len(s.buckets) - 1
	i := int(s.hash(k)) & mask
	for s.buckets[i] != 0 && !s.entries[s.buckets[i]-1].key.is(k) {
		i = (i + 1) & mask
	}
	return i
}
func (s *FlatState) index(k *slotKey) int {
	last := &s.slotMemo[(k.key[31]^k.address[19])&63]
	if k.addressOnly {
		last = &s.lastAddress
	}
	if i := *last - 1; i >= 0 && s.entries[i].key.is(k) {
		return i
	}
	if len(s.entries)*2 >= len(s.buckets) {
		s.buckets = make([]uint32, max(64, len(s.buckets)*2))
		for i := range s.entries {
			s.buckets[s.bucket(&s.entries[i].key)] = uint32(i + 1)
		}
	}
	b := s.bucket(k)
	i := int(s.buckets[b]) - 1
	if i < 0 {
		s.entries = append(s.entries, slotEntry{key: *k})
		s.buckets[b] = uint32(len(s.entries))
		i = len(s.entries) - 1
	}
	*last = i + 1
	return i
}
func (s *FlatState) save(i int) {
	if len(s.checkpoints) > 0 {
		if e := &s.entries[i]; e.saved != s.epoch {
			e.saved = s.epoch
			s.undo = append(s.undo, slotUndo{i, e.value})
		}
	}
}

// A clean call only needs the local journal. Realize outstanding backend
// revisions in nesting order before the first write that can reach the trie.
func (s *FlatState) beforeBackendWrite() {
	for s.materialized < len(s.checkpoints) {
		s.checkpoints[s.materialized].snapshot = s.StateDB.Snapshot()
		s.materialized++
	}
}
func (s *FlatState) beginCall() int {
	i := len(s.checkpoints)
	s.epoch++
	s.checkpoints = append(s.checkpoints, checkpoint{-1, len(s.undo), len(s.logs), len(s.logData), s.published, s.accountChanges, s.epoch})
	return i
}
func (s *FlatState) finishCall(i int) {
	s.checkpoints = s.checkpoints[:i]
	s.materialized = min(s.materialized, i)
	if i == 0 {
		s.undo = s.undo[:0]
	}
}

// JournalRevision identifies a rollback point for writes through one
// FlatState. A revision expires when it or an ancestor is reverted.
type JournalRevision struct {
	state *FlatState
	index int
	epoch uint64
}

// JournalSnapshot defers the backend snapshot for a buffered simulation.
func (s *FlatState) JournalSnapshot() JournalRevision {
	i := s.beginCall()
	if !s.buffered {
		s.beforeBackendWrite()
	}
	return JournalRevision{s, i, s.epoch}
}

func (r JournalRevision) Revert() {
	if r.index >= len(r.state.checkpoints) || r.state.checkpoints[r.index].epoch != r.epoch {
		panic("expired flat state revision")
	}
	r.state.revertCall(r.index)
}
func (s *FlatState) Snapshot() int {
	i := s.beginCall()
	s.beforeBackendWrite()
	return s.checkpoints[i].snapshot
}
func (s *FlatState) RevertToSnapshot(id int) {
	for i := s.materialized - 1; i >= 0; i-- {
		if s.checkpoints[i].snapshot == id {
			s.revertCall(i)
			s.changeAccount()
			return
		}
	}
	panic("unknown flat state snapshot")
}
func (s *FlatState) revertCall(i int) {
	if i < s.materialized {
		s.StateDB.RevertToSnapshot(s.checkpoints[i].snapshot)
		s.materialized = i
	}
	s.epoch++
	if s.code.mutated {
		s.dropCode()
	}
	mark := s.checkpoints[i]
	if mark.accountChanges != s.accountChanges {
		s.changeAccount()
	}
	s.logs = s.logs[:mark.logs]
	s.logData = s.logData[:mark.data]
	s.published = mark.published
	n := mark.undo
	for j := len(s.undo) - 1; j >= n; j-- {
		u := s.undo[j]
		s.entries[u.index].value = u.prev
	}
	s.undo = s.undo[:n]
	s.checkpoints = s.checkpoints[:i]
}
func (s *FlatState) reset() {
	s.logs = s.logs[:0]
	s.logData = s.logData[:0]
	s.published = 0
	if len(s.entries) != 0 {
		clear(s.buckets)
	}
	s.entries = s.entries[:0]
	s.undo = s.undo[:0]
	s.checkpoints = s.checkpoints[:0]
	s.lastAddress, s.materialized = 0, 0
	clear(s.slotMemo[:])
}
func (s *FlatState) Finalise(deleteEmpty bool) {
	s.changeAccount()
	s.flush()
	s.publishLogs()
	s.StateDB.Finalise(deleteEmpty)
	s.reset()
	s.settleCode()
}
func (s *FlatState) Prepare(r params.Rules, sender, coinbase common.Address, dest *common.Address, pre []common.Address, list types.AccessList) {
	s.flush()
	s.publishLogs()
	if len(s.checkpoints) == 0 {
		s.reset()
		s.settleCode()
	} else {
		// An application may snapshot before validating the transaction.
		// Keep the dense indices and journal its transaction boundary too.
		for i := range s.entries {
			s.save(i)
			s.entries[i].value = slotValue{}
		}
	}
	if !s.buffered {
		s.StateDB.Prepare(r, sender, coinbase, dest, pre, list)
	}
	if !r.IsBerlin {
		s.precompiles, s.active, s.high = [8]uint64{}, s.active[:0], s.high[:0]
		return
	}
	if !bytes.Equal(addressBytes(pre), addressBytes(s.active)) {
		s.precompiles, s.active, s.high = [8]uint64{}, append(s.active[:0], pre...), s.high[:0]
		for i := range pre {
			if n, ok := lowAddress(&pre[i]); ok {
				s.precompiles[n>>6] |= 1 << (n & 63)
			} else {
				s.high = append(s.high, pre[i])
			}
		}
	}
	s.AddAddressToAccessList(sender)
	if dest != nil {
		s.AddAddressToAccessList(*dest)
	}
	for _, a := range s.high {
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
func addressBytes(a []common.Address) []byte {
	return unsafe.Slice((*byte)(unsafe.Pointer(unsafe.SliceData(a))), len(a)*common.AddressLength)
}

// lowAddress reports the value of an address below 0x200.
func lowAddress(a *common.Address) (uint, bool) {
	if binary.LittleEndian.Uint64(a[:])|binary.LittleEndian.Uint64(a[8:])|uint64(binary.LittleEndian.Uint16(a[16:])) != 0 || a[18] > 1 {
		return 0, false
	}
	return uint(a[18])<<8 | uint(a[19]), true
}
func (s *FlatState) precompile(a *common.Address) bool {
	n, ok := lowAddress(a)
	return ok && s.precompiles[n>>6]>>(n&63)&1 != 0
}
func (s *FlatState) warm(k *slotKey) {
	i := s.index(k)
	if !s.entries[i].value.warm {
		s.save(i)
		s.entries[i].value.warm = true
	}
}
func (s *FlatState) AddAddressToAccessList(a common.Address) {
	if s.precompile(&a) {
		return
	}
	s.warm(&slotKey{address: a, addressOnly: true})
}
func (s *FlatState) AddSlotToAccessList(a common.Address, k common.Hash) {
	s.AddAddressToAccessList(a)
	s.warm(&slotKey{address: a, key: k})
}
func (s *FlatState) AddressInAccessList(a common.Address) bool {
	if s.precompile(&a) {
		return true
	}
	i := s.index(&slotKey{address: a, addressOnly: true})
	return s.entries[i].value.warm
}
func (s *FlatState) SlotInAccessList(a common.Address, k common.Hash) (bool, bool) {
	warm := s.AddressInAccessList(a)
	i := s.index(&slotKey{address: a, key: k})
	return warm, s.entries[i].value.warm
}
func (s *FlatState) GetTransientState(a common.Address, k common.Hash) common.Hash {
	i := s.index(&slotKey{address: a, key: k})
	return (*uint256.Int)(&s.entries[i].value.transient).Bytes32()
}
func (s *FlatState) SetTransientState(a common.Address, k, v common.Hash) {
	i := s.index(&slotKey{address: a, key: k})
	var word U256
	word.loadWord(unsafe.Pointer(&v))
	s.setTransient(i, &word)
}
func (s *FlatState) setTransient(i int, v *U256) {
	if !s.entries[i].value.transient.equal(v) {
		s.save(i)
		s.entries[i].value.transient.set(v)
	}
}
func (s *FlatState) storage(a common.Address, k common.Hash) int {
	i := s.index(&slotKey{address: a, key: k})
	v := &s.entries[i].value
	if !v.loaded {
		s.save(i)
		v.current, v.original = s.StateDB.GetStateAndCommittedState(a, k)
		v.loaded = true
	}
	return i
}

// A frame's address is constant and dense indices survive child reverts
// and table growth. For short keys a local memo needs no key comparison.
type frameSlots struct {
	valid   uint64
	indices [64]uint32
}

func (memo *frameSlots) lookup(s *FlatState, addr *common.Address, key *U256) int {
	if key[1]|key[2]|key[3] == 0 && key[0] < 64 {
		bit := uint64(1) << key[0]
		if memo.valid&bit != 0 {
			return int(memo.indices[key[0]])
		}
		i := s.index(&slotKey{address: *addr, key: (*uint256.Int)(key).Bytes32()})
		memo.indices[key[0]] = uint32(i)
		memo.valid |= bit
		return i
	}
	return s.index(&slotKey{address: *addr, key: (*uint256.Int)(key).Bytes32()})
}

// load reads a slot for SLOAD with one table lookup and reports whether the
// slot was cold. With access lists active it also warms the slot.
func (s *FlatState) load(i int, a *common.Address, lists bool) (common.Hash, bool) {
	k := &s.entries[i].key.key
	cold := !s.entries[i].value.warm
	if cold && lists {
		s.AddAddressToAccessList(*a)
	}
	v := &s.entries[i].value
	if !v.loaded || cold && lists {
		s.save(i)
		if !v.loaded {
			v.current, v.original = s.StateDB.GetStateAndCommittedState(*a, *k)
			v.loaded = true
		}
		v.warm = v.warm || lists
	}
	return v.current, cold
}

// slot returns what SSTORE pricing needs from one table lookup.
func (s *FlatState) slot(a common.Address, k common.Hash) (current, original common.Hash, warm bool) {
	v := &s.entries[s.storage(a, k)].value
	return v.current, v.original, v.warm
}

// store performs an SSTORE priced by EIP-2929 with one table lookup. It
// returns the gas cost and the refund counter changes; the caller applies
// the subtraction before the addition.
func (s *FlatState) store(i int, a *common.Address, v *common.Hash, clearingRefund uint64) (cost, add, sub uint64) {
	k := &s.entries[i].key.key
	if !s.entries[i].value.warm {
		s.AddAddressToAccessList(*a)
	}
	s.save(i)
	e := &s.entries[i].value
	if !e.loaded {
		e.current, e.original = s.StateDB.GetStateAndCommittedState(*a, *k)
		e.loaded = true
	}
	if !e.warm {
		e.warm = true
		cost = params.ColdSloadCostEIP2929
	}
	price, add, sub := sstoreCost(&e.current, &e.original, v, clearingRefund)
	if !sameHash(&e.current, v) {
		if s.buffered {
			e.dirty = true
		} else {
			s.beforeBackendWrite()
			s.StateDB.SetState(*a, *k, *v)
		}
		e.current = *v
	}
	return cost + price, add, sub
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
		if s.buffered {
			s.entries[i].value.dirty = true
		} else {
			s.beforeBackendWrite()
			s.StateDB.SetState(a, k, v)
		}
		s.entries[i].value.current = v
	}
	return prev
}
func (s *FlatState) CreateAccount(a common.Address) {
	s.mutateCode()
	s.StateDB.CreateAccount(a)
	for i := range s.entries {
		e := &s.entries[i]
		if e.key.address == a && e.value.loaded {
			s.save(i)
			e.value.loaded = false
			e.value.dirty = false
		}
	}
}

func (s *FlatState) dropCode() {
	if len(s.code.entries) != 0 {
		clear(s.code.buckets)
		clear(s.code.entries)
		s.code.entries = s.code.entries[:0]
		s.code.last = 0
	}
}

// mutateCode precedes every change to an account's code or existence.
func (s *FlatState) mutateCode() {
	s.changeAccount()
	s.beforeBackendWrite()
	s.code.mutated = true
	s.dropCode()
}

// settleCode marks a transaction boundary with no open snapshots: no
// rollback can restore earlier code any more.
func (s *FlatState) settleCode() {
	if s.code.mutated {
		s.code.mutated = false
		s.dropCode()
	}
}
func (s *FlatState) codeEntry(a *common.Address) *codeEntry {
	c := &s.code
	if i := c.last - 1; i >= 0 && sameAddress(&c.entries[i].address, a) {
		return &c.entries[i]
	}
	if len(c.entries)*2 >= len(c.buckets) {
		c.buckets = make([]uint32, max(16, len(c.buckets)*2))
		for i := range c.entries {
			c.buckets[s.codeBucket(&c.entries[i].address)] = uint32(i + 1)
		}
	}
	b := s.codeBucket(a)
	if c.buckets[b] == 0 {
		c.entries = append(c.entries, codeEntry{address: *a, code: s.StateDB.GetCode(*a)})
		c.buckets[b] = uint32(len(c.entries))
	}
	c.last = int(c.buckets[b])
	return &c.entries[c.last-1]
}
func (s *FlatState) codeBucket(a *common.Address) int {
	c := &s.code
	mask := len(c.buckets) - 1
	h := mix(binary.LittleEndian.Uint64(a[:])^s.secret[0], binary.LittleEndian.Uint64(a[8:])^s.secret[1])
	i := int(mix(h^uint64(binary.LittleEndian.Uint32(a[16:])), s.secret[4])) & mask
	for c.buckets[i] != 0 && !sameAddress(&c.entries[c.buckets[i]-1].address, a) {
		i = (i + 1) & mask
	}
	return i
}
func (s *FlatState) GetCode(a common.Address) []byte { return s.codeEntry(&a).code }

// executable returns an account's code and the hash that identifies it for
// bytecode analysis. Empty code has no analysis and reports the empty hash.
func (s *FlatState) executable(a *common.Address) ([]byte, common.Hash) {
	e := s.codeEntry(a)
	if len(e.code) == 0 {
		return nil, types.EmptyCodeHash
	}
	if !e.hashed {
		e.hash, e.hashed = s.StateDB.GetCodeHash(*a), true
	}
	return e.code, e.hash
}
func (s *FlatState) SetCode(a common.Address, code []byte, reason tracing.CodeChangeReason) []byte {
	s.mutateCode()
	return s.StateDB.SetCode(a, code, reason)
}
func (s *FlatState) CreateContract(a common.Address) {
	s.mutateCode()
	s.StateDB.CreateContract(a)
}
func (s *FlatState) SelfDestruct(a common.Address) uint256.Int {
	s.mutateCode()
	return s.StateDB.SelfDestruct(a)
}
func (s *FlatState) SelfDestruct6780(a common.Address) (uint256.Int, bool) {
	s.mutateCode()
	return s.StateDB.SelfDestruct6780(a)
}

// A successful zero debit proves existence. A zero credit to a nonempty
// account also has no touch to journal. Cache the returned balance for
// repeated calls until an account mutation, its rollback or finalisation.
func (s *FlatState) Exist(a common.Address) bool {
	return s.credit.valid && s.credit.addr == a || s.debit.valid && s.debit.addr == a || s.StateDB.Exist(a)
}
func (s *FlatState) AddBalance(a common.Address, v *uint256.Int, reason tracing.BalanceChangeReason) uint256.Int {
	if s.buffered && v.IsZero() {
		if s.credit.valid && s.credit.addr == a {
			return s.credit.value
		}
		if db, ok := s.StateDB.(*state.StateDB); ok && !db.Empty(a) {
			s.credit = cleanBalance{a, *db.GetBalance(a), true}
			return s.credit.value
		}
	}
	s.changeAccount()
	s.beforeBackendWrite()
	return s.StateDB.AddBalance(a, v, reason)
}
func (s *FlatState) SubBalance(a common.Address, v *uint256.Int, reason tracing.BalanceChangeReason) uint256.Int {
	if s.buffered && v.IsZero() {
		if s.debit.valid && s.debit.addr == a {
			return s.debit.value
		}
		if db, ok := s.StateDB.(*state.StateDB); ok && db.Exist(a) {
			s.debit = cleanBalance{a, *db.GetBalance(a), true}
			return s.debit.value
		}
	}
	s.changeAccount()
	s.beforeBackendWrite()
	return s.StateDB.SubBalance(a, v, reason)
}
func (s *FlatState) SetNonce(a common.Address, n uint64, reason tracing.NonceChangeReason) {
	s.changeAccount()
	s.beforeBackendWrite()
	s.StateDB.SetNonce(a, n, reason)
}
func (s *FlatState) AddPreimage(hash common.Hash, data []byte) {
	s.beforeBackendWrite()
	s.StateDB.AddPreimage(hash, data)
}
func (s *FlatState) AddRefund(v uint64) {
	s.beforeBackendWrite()
	s.StateDB.AddRefund(v)
}
func (s *FlatState) SubRefund(v uint64) {
	s.beforeBackendWrite()
	s.StateDB.SubRefund(v)
}
