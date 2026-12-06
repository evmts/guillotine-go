package vm

import (
	"bytes"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/rlp"
)

type refundBackend struct {
	StateDB
	revisions []uint64
	refund    uint64
	calls     int
}

func (db *refundBackend) Snapshot() int {
	db.calls++
	db.revisions = append(db.revisions, db.refund)
	return len(db.revisions) - 1
}
func (db *refundBackend) RevertToSnapshot(i int) {
	db.refund = db.revisions[i]
	db.revisions = db.revisions[:i]
}
func (db *refundBackend) AddRefund(n uint64) { db.refund += n }

func TestCleanCallCheckpoints(t *testing.T) {
	db := new(refundBackend)
	s := NewBufferedState(db)
	defer s.Release()
	key := common.Hash{31: 3}
	addr := common.Address{19: 12}
	outer := s.beginCall()
	s.SetTransientState(addr, key, key)
	child := s.beginCall()
	s.SetTransientState(addr, key, common.Hash{})
	s.revertCall(child)
	if db.calls != 0 || s.GetTransientState(addr, key) != key {
		t.Fatal("clean rollback")
	}

	child = s.beginCall()
	s.AddRefund(42)
	s.finishCall(child)
	if db.calls != 2 || db.refund != 42 {
		t.Fatal("child refund")
	}
	child = s.beginCall()
	s.AddRefund(9)
	s.revertCall(child)
	if db.refund != 42 {
		t.Fatal("dirty child rollback")
	}
	s.revertCall(outer)
	if db.refund != 0 || s.GetTransientState(addr, key) != (common.Hash{}) {
		t.Fatal("dirty outer rollback")
	}
}

func TestBufferedLogRLP(t *testing.T) {
	s := NewBufferedState(nil)
	defer s.Release()
	addr := common.Address{0: 0xab}
	for _, size := range []int{0, 1, 55, 56, 255, 256, 1024} {
		for _, fill := range []byte{0x7f, 0x80} {
			for count := 0; count <= 4; count++ {
				data := bytes.Repeat([]byte{fill}, size)
				topics := make([]common.Hash, count)
				var st Stack
				for i := 0; i < count; i++ {
					v := U256{uint64(i + 1)}
					st.data = append(st.data, v)
					topics[count-1-i][31] = byte(i + 1)
				}
				start := len(s.logData)
				s.appendLog(addr, 1, &st, count, data)
				want, err := rlp.EncodeToBytes(&types.Log{Address: addr, Topics: topics, Data: data})
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(s.logData[start:], want) {
					t.Fatalf("log size %d, fill %x, topics %d", size, fill, count)
				}
			}
		}
	}
}

func TestExpiredJournalRevision(t *testing.T) {
	s := NewBufferedState(new(refundBackend))
	defer s.Release()
	stale := s.JournalSnapshot()
	stale.Revert()
	current := s.JournalSnapshot()
	defer current.Revert()
	defer func() {
		if recover() == nil {
			t.Fatal("expired revision rolled back the new call")
		}
	}()
	stale.Revert()
}
