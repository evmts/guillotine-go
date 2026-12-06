# Cloudflare benchmarks

## Canonical tracing and cross-port optimizations

Cloudflare job `ca77250a68fee32359a88193` measured the release against `64540d44` and Zig on the same four-vCPU container with Go 1.27.4, PGO and `GOAMD64=v3`. The table reports the geometric mean of paired workload speeds. A speed of 1.0× matches Zig. Each cell in the timing table is the median of three runs of 15 samples, with five requested warmups per run.

| Mode | Previous speed vs Zig | Current speed vs Zig | Speedup vs previous | Faster workloads vs previous |
| --- | ---: | ---: | ---: | ---: |
| Cold | 0.538× | **0.544×** | 1.012× | 27/45 |
| Warm | 0.623× | **0.627×** | 1.006× | 23/45 |

Against the previous Go build, the warm transient-storage loop sped up 2.75×, storage and STATICCALL each sped up 1.17×, and the two Keccak workloads sped up 1.10–1.12×. Warm factorial rose from 24.44 to 27.81 µs and Fibonacci from 20.51 to 29.05 µs. The corpus-wide speeds remain below the 0.75× Zig target in both modes.

All three timing rounds matched Zig on success, gas used and output for 90/90 workload/mode pairs. The release passed 66,652/66,652 EEST v21.0.3 Frontier–Osaka post cases in each of adaptive, forced Tier 0 and forced Tier 1. The release binary's SHA-256 is `748043f8c5687a292d6a6e9b5208e0555022b0bb40b8ecbfa1fe0a994fb0131d`. Job `c5c4fa47b4ddaedc74180b1d` trained the checked-in profile with `scripts/pgo.sh`.

Buffered calls now take a local journal checkpoint. A backend write materializes its outstanding trie snapshots in nesting order. Storage and transient accesses use a 64-entry memo, and short keys can reuse an integer slot index throughout a frame. The schedule fuses numeric and memory trigrams, static comparisons and constant returns. One-limb literal divisors carry an analysis-time reciprocal. Empty Keccak returns the protocol constant. Fixed 32- and 64-byte hashes use a single padded block with an unrolled amd64 permutation and AVX2 dispatch on supported CPUs.

<details>
<summary>All 45 paired timing medians in nanoseconds</summary>

| Workload | Previous cold | Current cold | Zig cold | Previous warm | Current warm | Zig warm |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| `snailtracer` | 75,233,365 | 81,948,645 | 33,546,088 | 50,472,057 | 53,605,886 | 28,723,818 |
| `erc20_transfer` | 8,711,790 | 7,884,089 | 5,501,710 | 8,537,299 | 7,748,669 | 5,120,690 |
| `hash_10k` | 6,280,369 | 5,518,819 | 3,088,550 | 5,052,100 | 4,614,130 | 3,092,450 |
| `fibonacci` | 24,010 | 28,000 | 10,160 | 20,509 | 29,050 | 9,540 |
| `factorial` | 25,610 | 30,500 | 8,920 | 24,440 | 27,810 | 8,209 |
| `bswap64` | 1,820 | 1,840 | 960 | 800 | 770 | 660 |
| `counter` | 1,460 | 1,910 | 840 | 590 | 530 | 671 |
| `weth` | 4,120 | 4,010 | 2,190 | 3,051 | 2,880 | 1,790 |
| `usdc_proxy` | 4,130 | 3,080 | 1,009 | 1,090 | 1,010 | 580 |
| `fiat_token` | 1,510 | 2,120 | 770 | 650 | 860 | 520 |
| `uniswap_v2_pair` | 1,860 | 2,080 | 940 | 760 | 700 | 600 |
| `uniswap_v3_pool` | 27,710 | 28,700 | 11,550 | 12,680 | 13,460 | 9,330 |
| `seaport` | 1,940 | 1,940 | 1,080 | 1,540 | 1,000 | 850 |
| `curve_stableswap` | 95,640 | 79,780 | 43,240 | 54,730 | 61,670 | 25,600 |
| `burntpix` | 46,596,678 | 50,935,837 | 21,239,369 | 36,048,629 | 38,815,228 | 18,310,128 |
| `push0_proxy` | 2,000 | 2,490 | 500 | 660 | 769 | 390 |
| `precompile_ecrecover` | 36,990 | 34,950 | 28,070 | 32,730 | 33,100 | 22,170 |
| `precompile_sha256` | 3,880 | 2,871 | 1,030 | 2,810 | 2,840 | 1,160 |
| `precompile_modexp` | 1,408,440 | 1,415,419 | 1,144,150 | 1,460,530 | 1,421,100 | 1,090,030 |
| `precompile_bn254_pairing` | 519,220 | 521,590 | 551,200 | 522,910 | 495,590 | 548,760 |
| `precompile_bls12_381` | 5,751 | 4,950 | 2,900 | 4,690 | 4,680 | 2,809 |
| `precompile_kzg` | 942,180 | 962,060 | 752,250 | 986,730 | 947,200 | 745,930 |
| `precompile_p256verify` | 58,830 | 57,590 | 39,860 | 55,960 | 63,120 | 39,920 |
| `onchain_lm_v2` | 279,740,203 | 269,964,514 | 125,177,933 | 261,075,495 | 261,080,565 | 129,064,462 |
| `aggregation_router_v6` | 405,930 | 399,480 | 242,820 | 173,970 | 178,800 | 129,420 |
| `universal_router` | 94,380 | 88,211 | 69,780 | 45,540 | 44,730 | 34,050 |
| `entry_point_v0_7` | 239,020 | 235,420 | 185,080 | 178,380 | 182,489 | 127,150 |
| `curve_tricrypto2` | 122,100 | 111,471 | 60,950 | 33,760 | 47,420 | 19,070 |
| `balancer_vault` | 81,831 | 104,540 | 61,520 | 38,640 | 39,640 | 31,670 |
| `succinct_staking` | 20,130 | 19,010 | 21,709 | 7,340 | 7,240 | 3,760 |
| `uniswap_v4_pool_manager` | 29,200 | 28,360 | 6,230 | 6,440 | 7,810 | 5,900 |
| `curve_3pool` | 36,130 | 50,360 | 12,440 | 19,140 | 16,330 | 8,100 |
| `usdt` | 9,610 | 9,240 | 4,760 | 4,710 | 4,490 | 3,500 |
| `univ2_router` | 2,780 | 2,660 | 1,860 | 880 | 1,180 | 620 |
| `airdrop` | 1,870 | 1,760 | 1,350 | 720 | 760 | 530 |
| `bswap64_opt` | 1,660 | 2,380 | 1,010 | 810 | 1,110 | 910 |
| `loop_arithmetic` | 91,660 | 83,700 | 59,430 | 88,951 | 100,170 | 54,600 |
| `loop_memory` | 41,011 | 65,120 | 32,890 | 39,620 | 48,350 | 35,920 |
| `loop_storage` | 57,230 | 47,420 | 33,010 | 53,020 | 45,340 | 19,010 |
| `loop_staticcall` | 59,160 | 54,090 | 19,400 | 56,200 | 48,000 | 18,750 |
| `cold_large_contract` | 1,300 | 980 | 450 | 390 | 310 | 340 |
| `loop_keccak_unique` | 892,800 | 783,969 | 574,490 | 856,090 | 766,850 | 503,620 |
| `loop_transient_storage` | 164,630 | 75,030 | 67,620 | 170,440 | 62,049 | 74,180 |
| `deep_call_revert` | 24,210 | 20,600 | 105,540 | 19,690 | 15,950 | 13,170 |
| `loop_create2_deploy` | 220,440 | 214,630 | 53,791 | 181,671 | 179,950 | 54,030 |

</details>

### Trace verification

The C++ comparison covered every step of factorial (18,018) and the CLOB matching engine (24,781), including static gas cost, gas left, stack, depth, memory size and refund. Both final summaries agreed on success, gas and output. The release gate also checked both profile modes against the opcode stream on factorial, storage, transient storage, nested static calls and a direct SHA-256 precompile call. The latter has zero EVM opcodes and one precompile invocation.

`wall_ns` measures a call on the ordinary VM. Separate replays collect the adaptive counters and the per-frame opcode trigrams. Tier 1 dispatches include block guards and links. Cumulative compile time comes from the instrumented replay. The Go compiler emits separate ordinary and observed loops. An object-code check verified that the counter increments compile out of the ordinary Tier 0 and Tier 1 loops.

### 214-workload fleet suite

Cloudflare job `5385212f78fcd3a7946f6ef4` compared the release, `64540d44` and Zig across all 214 development workloads, with three warmups and seven samples. All 428 cold/warm comparisons matched. The fleet composite weights micro, combination and realistic tiers and clips individual ratios. The flat speed column uses the unweighted geometric mean.

| Mode | Previous composite | Current composite | Previous flat speed | Current flat speed | Current wins vs Zig |
| --- | ---: | ---: | ---: | ---: | ---: |
| Warm | 0.562× | 0.585× | 0.447× | 0.459× | 23/214 |
| Cold | 0.670× | 0.679× | 0.491× | 0.481× | 24/214 |

Direct receipt-log RLP encoding and the other changes together improved the three log workloads by 1.024× warm and 1.042× cold against the previous Go build. Warm payload-size sweeps fell from 22,013 to 17,796 ns. The warm topic sweep rose from 52,759 to 56,315 ns and the warm revert/discard case rose from 49,264 to 53,200 ns.

## Earlier performance sprint at `64540d44`

Commit `64540d44` ran the 45-workload corpus at **1.93× Zig Guillotine's time cold and 1.72× warm**, down from 6.02× and 3.51× for the previous release. By geometric mean of paired workload medians it is **3.12× faster cold and 2.04× faster warm** than that release.

One Cloudflare job produced every number in the summary and the timing table: `06c3210dd3f8e27152240521`. It checked `gofmt`, then ran `go vet`, the unit tests, the race tests for `vm`, all 66,652 Frontier–Osaka state-test post cases in each of the three execution modes, and three interleaved timing rounds. All three rounds matched Zig on success, gas and output bytes for 90 of 90 workload and mode pairs. The new build was faster than the previous release in 42 of 45 cold medians and 43 of 45 warm medians. The five exceptions are four precompile medians and cold `loop_keccak_unique`, whose time is spent inside the same cryptographic code in both builds.

```
Go time / Zig time, geometric mean over 45 workloads (lower is better)

cold  before  ████████████████████████████████████████████████████████████   6.02
cold  after   ███████████████████                                            1.93
warm  before  ███████████████████████████████████                            3.51
warm  after   █████████████████                                              1.72
              0         1         2         3         4         5         6

Workloads within 2× of Zig:   cold 7 → 26 of 45    warm 12 → 32 of 45
Workloads beyond 3× of Zig:   cold 36 → 5 of 45    warm 28 → 4 of 45
```

[PERF_REVIEW.md](PERF_REVIEW.md) holds the profile-backed diagnosis behind each change and the list of what remains.

### Method

The job used four AMD EPYC vCPUs, Linux amd64 and Go 1.27.4. Each round ran Zig, the new build and the previous release back to back for every workload and mode, so all three saw the same machine conditions. Each run took 15 timed samples after five requested warmups; the Zig runner applies its own slow-workload warmup cap. The table reports the median over three rounds of the per-run median. Absolute times vary between container allocations. Ratios within one job are the comparable figures.

"Before" is commit `8a73b4f0`, built in the same job from its own source tree with its own profile and `GOAMD64=v3`. Its SHA-256 is `5e6377cb157ecfaac6cdef3f5792ab01b08b64e6c460f0a63febdbf8d38d22b7`. "After" is commit `64540d44` with the retrained profile and `GOAMD64=v3`. Its SHA-256 is `5debeafc561f2168d6ab35b506a0e1aaad74ae7f21fc6c6cdd24669cea446498`.

Cold samples create a new VM, code cache and state wrapper. Frame slabs, flat-state tables and schedule buffers come from process-level pools, emptied before reuse; no analysis survives between samples. Warm samples reuse the VM, its compiled schedules and its code cache. Both time the call and the state rollback. JSON parsing and initial trie construction happen outside the sample.

### Median wall time in nanoseconds

| Workload | Before cold | After cold | Zig cold | Before warm | After warm | Zig warm |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| `snailtracer` | 190,950,458 | 90,578,010 | 40,055,475 | 159,975,131 | 69,788,421 | 34,693,300 |
| `erc20_transfer` | 22,986,201 | 11,878,181 | 6,565,786 | 16,737,284 | 9,452,088 | 6,163,296 |
| `hash_10k` | 9,330,098 | 7,393,496 | 3,681,673 | 7,452,447 | 5,514,955 | 3,275,373 |
| `fibonacci` | 86,270 | 34,410 | 10,820 | 82,460 | 30,520 | 14,060 |
| `factorial` | 100,011 | 29,821 | 14,540 | 90,710 | 37,100 | 12,890 |
| `bswap64` | 12,590 | 2,900 | 1,520 | 3,750 | 1,390 | 950 |
| `counter` | 12,640 | 2,120 | 1,180 | 2,590 | 760 | 830 |
| `weth` | 25,620 | 4,550 | 3,390 | 5,511 | 3,330 | 2,410 |
| `usdc_proxy` | 17,520 | 4,350 | 1,620 | 5,820 | 1,110 | 789 |
| `fiat_token` | 11,390 | 2,260 | 810 | 2,330 | 1,040 | 751 |
| `uniswap_v2_pair` | 12,870 | 2,709 | 1,440 | 2,980 | 1,120 | 889 |
| `uniswap_v3_pool` | 109,921 | 44,290 | 17,870 | 47,060 | 19,500 | 7,510 |
| `seaport` | 12,700 | 2,990 | 1,570 | 3,000 | 1,570 | 1,190 |
| `curve_stableswap` | 369,751 | 81,840 | 46,730 | 175,860 | 86,060 | 38,520 |
| `burntpix` | 137,000,740 | 60,704,183 | 25,306,492 | 110,585,387 | 45,208,440 | 23,559,210 |
| `push0_proxy` | 16,340 | 2,790 | 760 | 4,950 | 920 | 610 |
| `precompile_ecrecover` | 48,270 | 43,930 | 28,109 | 50,740 | 45,840 | 26,330 |
| `precompile_sha256` | 11,530 | 3,830 | 1,100 | 3,890 | 3,320 | 1,210 |
| `precompile_modexp` | 1,818,561 | 1,783,802 | 1,315,851 | 1,724,442 | 1,879,722 | 1,209,261 |
| `precompile_bn254_pairing` | 663,290 | 799,351 | 639,540 | 839,550 | 737,211 | 599,291 |
| `precompile_bls12_381` | 15,510 | 7,740 | 3,070 | 6,900 | 6,160 | 3,590 |
| `precompile_kzg` | 1,102,981 | 1,350,471 | 845,351 | 1,079,531 | 1,204,272 | 1,068,061 |
| `precompile_p256verify` | 84,370 | 78,000 | 55,000 | 90,680 | 74,440 | 45,440 |
| `onchain_lm_v2` | 745,673,836 | 348,372,926 | 150,492,273 | 744,269,354 | 335,977,315 | 149,361,501 |
| `aggregation_router_v6` | 2,595,403 | 580,161 | 315,480 | 258,400 | 214,400 | 131,270 |
| `universal_router` | 750,981 | 103,820 | 89,891 | 74,500 | 54,080 | 38,010 |
| `entry_point_v0_7` | 2,347,532 | 304,550 | 220,070 | 254,830 | 226,300 | 155,780 |
| `curve_tricrypto2` | 1,238,401 | 125,520 | 88,649 | 124,830 | 36,560 | 21,160 |
| `balancer_vault` | 1,971,192 | 121,740 | 78,960 | 69,309 | 45,310 | 38,750 |
| `succinct_staking` | 60,060 | 29,910 | 22,360 | 20,180 | 7,950 | 3,810 |
| `uniswap_v4_pool_manager` | 60,700 | 30,820 | 6,300 | 15,420 | 9,170 | 8,800 |
| `curve_3pool` | 117,611 | 56,120 | 19,569 | 42,210 | 20,960 | 10,610 |
| `usdt` | 32,340 | 9,700 | 5,040 | 11,120 | 5,800 | 4,190 |
| `univ2_router` | 13,190 | 4,200 | 1,411 | 3,700 | 1,280 | 650 |
| `airdrop` | 14,070 | 2,580 | 1,030 | 2,710 | 770 | 769 |
| `bswap64_opt` | 11,870 | 2,740 | 1,489 | 2,740 | 1,270 | 660 |
| `loop_arithmetic` | 325,141 | 100,070 | 60,060 | 297,301 | 113,190 | 59,590 |
| `loop_memory` | 304,070 | 72,800 | 41,000 | 289,751 | 73,590 | 35,840 |
| `loop_storage` | 492,390 | 74,151 | 46,920 | 387,931 | 62,820 | 20,890 |
| `loop_staticcall` | 254,811 | 76,089 | 30,120 | 183,350 | 91,591 | 22,690 |
| `cold_large_contract` | 9,031 | 1,350 | 690 | 1,731 | 640 | 571 |
| `loop_keccak_unique` | 1,147,871 | 1,180,231 | 770,031 | 1,168,321 | 968,301 | 820,921 |
| `loop_transient_storage` | 810,740 | 196,950 | 76,550 | 502,691 | 216,440 | 70,530 |
| `deep_call_revert` | 111,050 | 29,780 | 142,021 | 60,520 | 25,500 | 14,190 |
| `loop_create2_deploy` | 425,750 | 242,540 | 63,820 | 338,280 | 238,881 | 66,860 |

### The gaps this sprint targeted

Go time divided by Zig time, from the table above.

| Area | Workload | Mode | Before | After |
| --- | --- | --- | ---: | ---: |
| Tier 1 dispatch | `loop_arithmetic` | warm | 4.99 | 1.90 |
|  | `fibonacci` | warm | 5.86 | 2.17 |
|  | `factorial` | warm | 7.04 | 2.88 |
|  | `onchain_lm_v2` | warm | 4.98 | 2.25 |
|  | `snailtracer` | warm | 4.61 | 2.01 |
|  | `burntpix` | warm | 4.69 | 1.92 |
| State, memory and calls | `loop_storage` | warm | 18.57 | 3.01 |
|  | `loop_transient_storage` | warm | 7.13 | 3.07 |
|  | `loop_memory` | warm | 8.08 | 2.05 |
|  | `loop_staticcall` | warm | 8.08 | 4.04 |
|  | `usdc_proxy` | warm | 7.38 | 1.41 |
|  | `push0_proxy` | warm | 8.11 | 1.51 |
| Per-transaction cost | `counter` | warm | 3.12 | 0.92 |
|  | `cold_large_contract` | warm | 3.03 | 1.12 |
| Cold start | `cold_large_contract` | cold | 13.09 | 1.96 |
|  | `fiat_token` | cold | 14.06 | 2.79 |
|  | `univ2_router` | cold | 9.35 | 2.98 |
|  | `balancer_vault` | cold | 24.96 | 1.54 |
|  | `curve_tricrypto2` | cold | 13.97 | 1.42 |
|  | `entry_point_v0_7` | cold | 10.67 | 1.38 |
| Keccak | `hash_10k` | warm | 2.28 | 1.68 |
|  | `loop_keccak_unique` | warm | 1.42 | 1.18 |

### Allocation

Warm figures are per simulated call with rollback on a reused VM, from the Go benchmark driver. Cold figures build a new VM per call. The first seven "before" rows are the figures the previous release recorded for the same driver. The other "before" rows come from profiling jobs `8c95858cfe56ccad23a3a7bf` and `132c88050e84c698827aa1e3` on commit `8a73b4f0`. All "after" figures come from job `989c0d036e90588de46b7e95`.

| Workload | Mode | Before bytes | After bytes | Before allocations | After allocations |
| --- | --- | ---: | ---: | ---: | ---: |
| `loop_arithmetic` | warm | 55 | 34 | 1 | 1 |
| `loop_memory` | warm | 50 | 33 | 1 | 1 |
| `loop_storage` | warm | 225 | 40 | 1 | 1 |
| `loop_keccak_unique` | warm | 86 | 52 | 1 | 1 |
| `erc20_transfer` | warm | 138,817 | 19,920 | 2 | 0 |
| `deep_call_revert` | warm | 1,175 | 50 | 34 | 1 |
| `uniswap_v3_pool` | warm | 432 | 385 | 3 | 3 |
| `loop_staticcall` | warm | 24,623 | 37 | 769 | 1 |
| `balancer_vault` | cold | 2,304,616 | 2,589 | 73 | 12 |
| `entry_point_v0_7` | cold | 2,759,868 | 4,477 | 153 | 42 |
| `cold_large_contract` | cold | 12,160 | 1,620 | 17 | 6 |

The one allocation that remains in most warm calls is the copy of the top-level return data, which the caller owns. The Tier 0 allocation regression test still requires zero allocations per frame.

### Compiler profile

`cmd/guillotine-go-bench/default.pgo` was retrained on this code in job `8cb0ca6b096313be4b111b8e` with `scripts/pgo.sh`. It merges warm profiles of 12 workloads with cold profiles of four, so the Tier 0 loop and the lazy compiler carry weight alongside the Tier 1 loop. `go build` applies it to the benchmark command automatically. An unprofiled build measured 1.91× cold and 1.68× warm against Zig in job `bf156e927cd67cb54a1f926a`. The profile's effect is within the noise between container allocations.

### Crypto selection

Unchanged from the previous release. The three-run median for ECRECOVER was 35,856 ns/op with cgo secp256k1 and 145,635 ns/op in the no-cgo build. For the KZG workload the Go backend measured 1,513,795 ns/op versus 1,610,481 ns/op for c-kzg. The default build uses cgo recovery and Go KZG.

A direct, pure-Go Keccak-256 with an unrolled permutation measured 560 ns per 64-byte hash against 435 ns for the pinned sponge with its assembly permutation (job `ec89f778b6bf6a06b3545ef7`). The sponge stays.

## Reproduce

```sh
# The release gate: vet, tests, race tests, state tests in three tiers and
# timed parity. BEFORE names a checkout of the commit to compare against.
NEED_EEST=1 NEED_BENCH=1 USE_BUILD_CACHE=1 ./scripts/cf_run.sh \
  'BEFORE=.before ROUNDS=3 SAMPLES=15 scripts/verify.sh'

# CPU profile and allocation counts per workload, warm then cold.
NEED_BENCH=1 USE_BUILD_CACHE=1 ./scripts/cf_run.sh '
  scripts/profile.sh BenchmarkCorpus 20 loop_arithmetic loop_storage
  scripts/profile.sh BenchmarkCold 20 balancer_vault cold_large_contract
'

# Retrain the compiler profile, then decode the marked block of the output
# into cmd/guillotine-go-bench/default.pgo.
NEED_BENCH=1 USE_BUILD_CACHE=1 ./scripts/cf_run.sh 'scripts/pgo.sh'
```
