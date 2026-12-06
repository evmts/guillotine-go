package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var corpus = []string{"loop_arithmetic", "loop_memory", "loop_storage", "loop_keccak_unique", "erc20_transfer", "deep_call_revert", "uniswap_v3_pool", "cold_large_contract"}

// BENCH_WORKLOADS selects a comma-separated subset of /tmp/workloads for profiling.
func workloads() []string {
	if v := os.Getenv("BENCH_WORKLOADS"); v != "" {
		return strings.Split(v, ",")
	}
	return corpus
}

func load(b *testing.B, name string) *simulation {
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
	return s
}

// BenchmarkCorpus exercises dispatch, state access, memory expansion, and
// Keccak under the same call/rollback boundary as the command.
func BenchmarkCorpus(b *testing.B) {
	for _, name := range workloads() {
		b.Run(name, func(b *testing.B) {
			s := load(b, name)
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

// BenchmarkCold builds a fresh VM and code cache for every call, as the
// command's cold mode does.
func BenchmarkCold(b *testing.B) {
	for _, name := range workloads() {
		b.Run(name, func(b *testing.B) {
			s := load(b, name)
			b.ReportAllocs()
			for b.Loop() {
				e := s.machine()
				if r := s.call(e); !r.success {
					b.Fatal("profile workload failed")
				}
				release(e)
			}
		})
	}
}
