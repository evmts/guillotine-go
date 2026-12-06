#!/usr/bin/env bash
# Train the profile that `go build` applies to guillotine-go-bench and print
# it as base64 between markers. Run inside NEED_BENCH=1 cf_run.sh, then decode
# the marked block into cmd/guillotine-go-bench/default.pgo.
set -euo pipefail
export GOAMD64=v3
warm="loop_arithmetic,loop_memory,loop_storage,loop_keccak_unique,erc20_transfer,deep_call_revert,uniswap_v3_pool,cold_large_contract,snailtracer,weth,usdc_proxy,loop_staticcall"
cold="uniswap_v3_pool,balancer_vault,weth,cold_large_contract"
go test -c -pgo=off -o /tmp/train.test ./cmd/guillotine-go-bench
BENCH_WORKLOADS=$warm /tmp/train.test -test.run '^$' -test.bench '^BenchmarkCorpus$' -test.benchtime=1s -test.cpuprofile=/tmp/warm.cpu >/dev/null
BENCH_WORKLOADS=$cold /tmp/train.test -test.run '^$' -test.bench '^BenchmarkCold$' -test.benchtime=1s -test.cpuprofile=/tmp/cold.cpu >/dev/null
go tool pprof -proto /tmp/warm.cpu /tmp/cold.cpu > /tmp/default.pgo 2>/dev/null
echo "-----BEGIN PGO-----"
base64 -w 76 /tmp/default.pgo
echo "-----END PGO-----"
