//go:build ckzg

package main

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/ethereum/go-ethereum/crypto/kzg4844"
)

// Both backends use the same verification key and transaction workload.
func BenchmarkKZGBackends(b *testing.B) {
	data, err := os.ReadFile("/tmp/workloads/precompile_kzg.json")
	if err != nil {
		b.Fatal(err)
	}
	var w workload
	if err = json.Unmarshal(data, &w); err != nil {
		b.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		native bool
	}{{"Go", false}, {"C", true}} {
		b.Run(tc.name, func(b *testing.B) {
			if err := kzg4844.UseCKZG(tc.native); err != nil {
				b.Fatal(err)
			}
			s, closeDB, err := w.prepare()
			if err != nil {
				b.Fatal(err)
			}
			b.Cleanup(func() {
				if err := closeDB(); err != nil {
					b.Error(err)
				}
			})
			e := s.machine()
			defer e.Release()
			for b.Loop() {
				if !s.call(e).success {
					b.Fatal("KZG verification failed")
				}
			}
		})
	}
}
