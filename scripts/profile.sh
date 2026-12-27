#!/usr/bin/env bash
# Print a CPU profile per workload. Run inside NEED_BENCH=1 cf_run.sh.
# usage: scripts/profile.sh <BenchmarkCorpus|BenchmarkCold> <lines> <workload>...
set -euo pipefail
bench=$1; lines=$2; shift 2
export GOAMD64=v3
go test -c -pgo=off -o /tmp/bench.test ./cmd/guillotine-go-bench
for w in "$@"; do
  echo "=== $bench $w"
  if output=$(BENCH_WORKLOADS=$w /tmp/bench.test -test.run '^$' -test.bench "^$bench\$" -test.benchtime=2s -test.cpuprofile=/tmp/$w.cpu); then
    printf '%s\n' "$output" | sed -n '/^Benchmark/p'
  else
    status=$?
    printf '%s\n' "$output" >&2
    exit "$status"
  fi
  go tool pprof -top -nodecount="$lines" /tmp/bench.test /tmp/$w.cpu 2>/dev/null | tail -n +5
done
