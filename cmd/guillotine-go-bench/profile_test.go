package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// BenchmarkCorpus exercises dispatch, state access, memory expansion, and
// Keccak under the same call/rollback boundary as the command.
func BenchmarkCorpus(b *testing.B) {
	for _, name := range []string{"loop_arithmetic", "loop_memory", "loop_storage", "loop_keccak_unique", "erc20_transfer", "deep_call_revert", "uniswap_v3_pool", "cold_large_contract"} {
		b.Run(name, func(b *testing.B) {
			data, err := os.ReadFile(filepath.Join("/tmp/workloads", name+".json"))
			if err != nil {
				b.Fatal(err)
			}
			var w workload
			if err = json.Unmarshal(data, &w); err != nil {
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
			b.ReportAllocs()
			for b.Loop() {
				if r := s.call(e); !r.success {
					b.Fatal("profile workload failed")
				}
			}
		})
	}
}
