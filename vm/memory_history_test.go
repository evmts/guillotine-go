package vm

import (
	"bytes"
	"testing"

	"github.com/holiman/uint256"
)

// MCOPY reads from the state before the instruction. Distinct source bytes
// expose both directions of overlap even when the ranges differ by one byte.
func TestMemoryCopyAllIntervals(t *testing.T) {
	const size = 65 // two words plus an unaligned tail
	var initial [size]byte
	for i := range initial {
		initial[i] = byte(i + 1)
	}
	m := NewMemory()
	defer m.Free()
	m.Resize(size)
	for n := 0; n <= size; n++ {
		for src := 0; src+n <= size; src++ {
			for dst := 0; dst+n <= size; dst++ {
				want := initial
				for i := range n {
					want[dst+i] = initial[src+i]
				}
				m.Set(0, size, initial[:])
				m.Copy(uint64(dst), uint64(src), uint64(n))
				if !bytes.Equal(m.Data(), want[:]) {
					t.Fatalf("copy(%d,%d,%d): got %x, want %x", dst, src, n, m.Data(), want)
				}
			}
		}
	}
}

// A zero-length range requires no expansion, even at the largest offset.
func TestMemoryEmptyRanges(t *testing.T) {
	const end = ^uint64(0)
	m := NewMemory()
	defer m.Free()
	m.Set(end, 0, nil)
	m.Copy(end, end, 0)
	if m.Len() != 0 || m.GetPtr(end, 0) != nil || m.GetCopy(end, 0) != nil {
		t.Fatal("an empty range must not allocate or expose bytes")
	}
}

// Each four-byte instruction operates on the previous state. Restrict the
// addresses to a small arena so that revisits and aliases are frequent.
func FuzzMemoryHistory(f *testing.F) {
	f.Add([]byte{0, 0, 0, 7, 1, 1, 0, 31, 2, 0, 0, 0, 3, 1, 0, 0})
	f.Add([]byte{4, 255, 0, 0, 0, 31, 0, 255, 1, 0, 31, 32, 5, 0, 0, 0})
	f.Add([]byte{3, 255, 0, 0, 4, 0, 0, 0, 2, 223, 0, 1})
	f.Fuzz(func(t *testing.T, program []byte) {
		m := NewMemory()
		defer func() { m.Free() }()
		var model [288]byte
		size := 0
		grow := func(end int) {
			m.Resize(uint64(end))
			size = max(size, end)
		}
		for pc := 0; pc+4 <= min(len(program), 1024); pc += 4 {
			a, b, c := int(program[pc+1]), int(program[pc+2]), program[pc+3]
			off := uint64(a)
			switch program[pc] % 6 {
			case 0: // Set a word, including high bytes and leading zeros.
				grow(a + 32)
				var word uint256.Int
				value := program[pc:min(pc+32, len(program))]
				word.SetBytes(value)
				m.Set32(off, &word)
				clear(model[a : a+32])
				copy(model[a+32-len(value):a+32], value)
			case 1:
				n := int(c % 33)
				if n > 0 {
					grow(max(a, b) + n)
				}
				old := model
				m.Copy(off, uint64(b), uint64(n))
				for i := range n {
					model[a+i] = old[b+i]
				}
			case 2, 3: // A snapshot is independent. A view writes through.
				grow(a + 1)
				snapshot := m.GetCopy(off, 1)
				view := m.GetPtr(off, 1)
				if snapshot[0] != model[a] || view[0] != model[a] {
					t.Fatalf("pc %d: read at %d", pc, a)
				}
				if program[pc]%6 == 2 {
					snapshot[0] ^= 0xff
				} else {
					view[0] ^= 0xff
					model[a] ^= 0xff
				}
			case 4:
				grow(a)
			case 5:
				m.Free()
				m = NewMemory()
				clear(model[:])
				size = 0
			}
			if m.Len() != size || !bytes.Equal(m.Data(), model[:size]) {
				t.Fatalf("pc %d: got %x, want %x", pc, m.Data(), model[:size])
			}
		}
	})
}

// A write extending one byte past expanded memory must fail before changing
// the bytes already present. Both setters require the caller to expand first.
func TestMemoryWriteRequiresExpansion(t *testing.T) {
	for _, test := range []struct {
		name  string
		write func(*Memory)
	}{
		{"bytes", func(m *Memory) { m.Set(31, 2, []byte{1, 2}) }},
		{"word", func(m *Memory) { m.Set32(1, uint256.NewInt(1)) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			m := NewMemory()
			defer m.Free()
			m.Resize(32)
			initial := bytes.Repeat([]byte{0x55}, 32)
			m.Set(0, 32, initial)
			defer func() {
				if got := recover(); got != "invalid memory: store empty" {
					t.Fatalf("unexpected panic value: %v", got)
				}
				if !bytes.Equal(m.Data(), initial) {
					t.Fatalf("partial write: %x", m.Data())
				}
			}()
			test.write(m)
		})
	}
}
