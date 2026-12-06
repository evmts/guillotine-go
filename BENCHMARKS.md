# Cloudflare benchmarks

The optimized build was **2.11× faster cold** and **1.40× faster warm** than milestone 3 by geometric mean of paired workload medians. It improved 43 of 45 cold medians and 41 of 45 warm medians. Across the same workloads, the geometric-mean Go execution time was 6.24× Zig’s cold time and 4.02× Zig’s warm time.

Both Go binaries matched Zig on success, gas and output bytes in every row. The table measures the optimized execution and sampling paths before the final CLI change to report failed preflights. Job `ce4e8a2f71cbafe0933f90d4` then verified all 90 successful comparisons again and matched the Zig failure record for a reverting workload. The release run also passed the 66,652 Frontier–Osaka state-test post cases in all three execution modes.

## Method

Cloudflare job `b2b11673a7663716614526cb` used four AMD EPYC vCPUs, Linux amd64 and Go 1.27.4. Each median below covers 15 timed samples following five requested warmups. The Zig runner applies its own slow-workload warmup cap. The comparison script ran Zig, optimized Go and baseline Go sequentially in the same container for each workload and mode. Relative timings vary between container allocations.

The baseline is the milestone 3 binary from `baf53084`, built with the default amd64 target and no PGO profile. Its SHA-256 is `6af3d471bb72cbe481ba0f1b988cdb9ee7197f6c5b25d90c105c3dc1c7e52d6e`. The optimized build uses `GOAMD64=v3` and the checked-in CPU profile trained on eight of the 45 comparison workloads. The speedups include both code and compiler changes.

Cold samples create a new VM and code cache, with process-level scratch storage and crypto initialization reusable. Warm samples reuse the VM, bytecode schedules and frame slabs. Both time the call and state rollback. JSON parsing and initial trie construction happen outside the sample.

## Median wall time in nanoseconds

| Workload | M3 cold | Final cold | Zig cold | M3 warm | Final warm | Zig warm |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| `snailtracer` | 273,396,723 | 223,616,940 | 45,315,648 | 232,973,938 | 188,602,221 | 36,986,032 |
| `erc20_transfer` | 32,717,588 | 23,330,660 | 6,338,805 | 27,004,193 | 17,301,624 | 5,684,505 |
| `hash_10k` | 12,049,330 | 9,863,088 | 3,626,683 | 9,665,528 | 8,270,758 | 3,392,542 |
| `fibonacci` | 237,061 | 148,220 | 14,720 | 165,370 | 111,860 | 16,530 |
| `factorial` | 234,610 | 152,810 | 18,660 | 198,350 | 147,900 | 12,160 |
| `bswap64` | 24,980 | 10,320 | 1,190 | 5,990 | 3,860 | 1,071 |
| `counter` | 24,240 | 12,400 | 980 | 6,250 | 3,440 | 731 |
| `weth` | 35,120 | 21,070 | 2,560 | 13,470 | 8,040 | 3,270 |
| `usdc_proxy` | 89,060 | 14,549 | 1,190 | 7,840 | 6,180 | 640 |
| `fiat_token` | 22,550 | 9,460 | 880 | 4,909 | 2,840 | 610 |
| `uniswap_v2_pair` | 24,960 | 13,120 | 1,060 | 6,470 | 3,420 | 650 |
| `uniswap_v3_pool` | 800,541 | 117,241 | 20,580 | 68,760 | 53,950 | 10,609 |
| `seaport` | 27,990 | 13,831 | 1,200 | 7,560 | 3,520 | 920 |
| `curve_stableswap` | 437,730 | 336,980 | 57,980 | 329,231 | 188,440 | 36,890 |
| `burntpix` | 215,836,034 | 174,841,729 | 31,638,827 | 200,812,671 | 161,497,297 | 29,708,126 |
| `push0_proxy` | 24,770 | 13,420 | 1,029 | 8,440 | 4,780 | 471 |
| `precompile_ecrecover` | 68,711 | 62,080 | 35,180 | 45,849 | 60,300 | 33,500 |
| `precompile_sha256` | 13,630 | 9,720 | 1,170 | 7,300 | 3,670 | 1,070 |
| `precompile_modexp` | 1,763,692 | 1,798,201 | 1,340,392 | 1,857,322 | 1,794,631 | 1,270,091 |
| `precompile_bn254_pairing` | 776,551 | 703,320 | 555,111 | 663,290 | 714,841 | 726,981 |
| `precompile_bls12_381` | 21,750 | 13,790 | 4,360 | 13,890 | 8,670 | 3,420 |
| `precompile_kzg` | 1,318,782 | 1,270,611 | 968,791 | 1,310,061 | 1,313,391 | 1,251,161 |
| `precompile_p256verify` | 111,009 | 83,410 | 52,990 | 93,801 | 88,180 | 57,370 |
| `onchain_lm_v2` | 1,616,006,758 | 1,172,842,380 | 178,797,832 | 1,584,941,631 | 1,105,646,523 | 175,787,920 |
| `aggregation_router_v6` | 4,212,494 | 2,012,361 | 287,760 | 474,340 | 314,171 | 126,610 |
| `universal_router` | 1,243,190 | 709,371 | 110,780 | 97,100 | 92,480 | 44,910 |
| `entry_point_v0_7` | 2,618,622 | 1,841,791 | 204,010 | 360,160 | 274,270 | 136,970 |
| `curve_tricrypto2` | 1,580,411 | 1,118,401 | 70,080 | 208,070 | 143,760 | 22,380 |
| `balancer_vault` | 2,033,772 | 1,339,401 | 63,461 | 96,870 | 85,060 | 33,620 |
| `succinct_staking` | 1,978,602 | 59,870 | 16,750 | 36,710 | 24,730 | 6,010 |
| `uniswap_v4_pool_manager` | 863,941 | 68,290 | 7,370 | 37,630 | 21,830 | 7,900 |
| `curve_3pool` | 900,561 | 122,570 | 21,110 | 94,630 | 71,350 | 12,320 |
| `usdt` | 304,861 | 31,210 | 3,880 | 20,890 | 11,691 | 3,060 |
| `univ2_router` | 474,841 | 16,800 | 1,560 | 7,930 | 3,910 | 1,290 |
| `airdrop` | 23,701 | 14,710 | 1,050 | 5,030 | 3,380 | 610 |
| `bswap64_opt` | 25,610 | 18,530 | 1,120 | 7,190 | 3,440 | 760 |
| `loop_arithmetic` | 560,561 | 446,301 | 51,680 | 541,610 | 471,580 | 51,040 |
| `loop_memory` | 526,240 | 351,870 | 39,900 | 481,260 | 383,541 | 40,211 |
| `loop_storage` | 775,801 | 539,620 | 38,940 | 673,331 | 440,320 | 36,210 |
| `loop_staticcall` | 272,500 | 228,881 | 39,630 | 326,180 | 214,660 | 23,269 |
| `cold_large_contract` | 22,350 | 7,420 | 540 | 3,480 | 2,250 | 440 |
| `loop_keccak_unique` | 1,238,381 | 1,263,121 | 695,830 | 1,219,621 | 1,172,711 | 606,880 |
| `loop_transient_storage` | 1,064,741 | 864,181 | 82,429 | 809,071 | 700,621 | 90,010 |
| `deep_call_revert` | 662,611 | 100,890 | 115,071 | 113,520 | 68,420 | 20,010 |
| `loop_create2_deploy` | 379,030 | 365,500 | 76,109 | 300,221 | 301,970 | 61,910 |

## CPU and allocation profiles

The milestone 3 CPU profile attributed 16.1% of samples directly to opcode execution and 11.1% to the scheduled loop. The allocation profile attributed 41.7% of sampled bytes to the backend access list’s address insertions. The optimized backend owns warmth and transient slots, journals changes by dense index, and publishes surviving storage changes and logs at finalisation. Simulations can roll those changes back in the flat arrays. Scheduled arithmetic and in-bounds memory operations have direct fast paths.

These Go benchmark results cover one simulated call with rollback on a reused VM. The paired CLI medians above measure the release comparison. The profiling runs used separate containers and the Go benchmark driver's iteration counts. The per-call averages include first-use buffer growth amortized across those iterations.

| Workload | M3 bytes/call | Final bytes/call | M3 allocations/call | Final allocations/call |
| --- | ---: | ---: | ---: | ---: |
| `loop_arithmetic` | 2,432 | 55 | 11 | 1 |
| `loop_memory` | 2,434 | 50 | 11 | 1 |
| `loop_storage` | 199,396 | 225 | 1,548 | 1 |
| `loop_keccak_unique` | 2,467 | 86 | 11 | 1 |
| `erc20_transfer` | 5,825,045 | 138,817 | 50,034 | 2 |
| `deep_call_revert` | 33,472 | 1,175 | 269 | 34 |
| `uniswap_v3_pool` | 2,862 | 432 | 13 | 3 |
| `cold_large_contract` | 2,409 | 32 | 11 | 1 |

The Tier 0 allocation regression test measures a straight-line arithmetic and memory program after its slab is acquired. It requires zero allocations per frame. Returned byte slices and committed receipt objects have independent ownership.

## Crypto selection

The three-run median for ECRECOVER was 35,856 ns/op with cgo secp256k1 and 145,635 ns/op in the no-cgo build. For the KZG workload the Go backend measured 1,513,795 ns/op versus 1,610,481 ns/op for c-kzg. The default build uses cgo recovery and Go KZG. These measurements cover the two backends on this host. Other precompiles use the pinned fork-specific implementations.

## Reproduce

```sh
NEED_BENCH=1 USE_BUILD_CACHE=1 ./scripts/cf_run.sh '
  export GOAMD64=v3
  go build -o /tmp/guillotine-go-bench ./cmd/guillotine-go-bench
  curl -fsS "$BENCH_BASELINE_URL" -o /tmp/milestone3
  chmod +x /tmp/milestone3
  python3 scripts/compare.py --baseline /tmp/milestone3 --warmup 5 --samples 15
'
NEED_BENCH=1 USE_BUILD_CACHE=1 ./scripts/cf_run.sh '
  export GOAMD64=v3
  go test -pgo=off ./cmd/guillotine-go-bench -run "^$" -bench BenchmarkCorpus \
    -benchtime=2s -cpuprofile=/tmp/train.cpu -memprofile=/tmp/train.mem
  go tool pprof -top /tmp/train.cpu
  go tool pprof -top -alloc_space /tmp/train.mem
'
```

Unit and race tests passed in Cloudflare job `6b3f3e4411ffafcf9c980f20`. The v3 release run also passed `go vet ./...`.

Cloudflare jobs `a35e0ff59d7c33464e10dec4` and `d2cdfdbbfd4a7d0e3ce4fa88` generated the baseline profiles and PGO training profile. Jobs `38a904439d9cee5e13459f8e` and `b96c5cd131d2a4eae352df4d` compared the cryptographic backends.
