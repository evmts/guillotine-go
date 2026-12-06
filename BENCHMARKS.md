# Cloudflare benchmarks

Guillotine Go now runs the 45-workload corpus at **1.93× Zig Guillotine's time cold and 1.72× warm**, down from 6.02× and 3.51× for the previous release. By geometric mean of paired workload medians it is **3.12× faster cold and 2.04× faster warm** than that release.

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

## Method

The job used four AMD EPYC vCPUs, Linux amd64 and Go 1.27.4. Each round ran Zig, the new build and the previous release back to back for every workload and mode, so all three saw the same machine conditions. Each run took 15 timed samples after five requested warmups; the Zig runner applies its own slow-workload warmup cap. The table reports the median over three rounds of the per-run median. Absolute times vary between container allocations. Ratios within one job are the comparable figures.

"Before" is commit `8a73b4f0`, built in the same job from its own source tree with its own profile and `GOAMD64=v3`. Its SHA-256 is `5e6377cb157ecfaac6cdef3f5792ab01b08b64e6c460f0a63febdbf8d38d22b7`. "After" is this commit with the retrained profile and `GOAMD64=v3`. Its SHA-256 is `5debeafc561f2168d6ab35b506a0e1aaad74ae7f21fc6c6cdd24669cea446498`.

Cold samples create a new VM, code cache and state wrapper. Frame slabs, flat-state tables and schedule buffers come from process-level pools, emptied before reuse; no analysis survives between samples. Warm samples reuse the VM, its compiled schedules and its code cache. Both time the call and the state rollback. JSON parsing and initial trie construction happen outside the sample.

## Median wall time in nanoseconds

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

## The gaps this sprint targeted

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

## Allocation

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

## Compiler profile

`cmd/guillotine-go-bench/default.pgo` was retrained on this code in job `8cb0ca6b096313be4b111b8e` with `scripts/pgo.sh`. It merges warm profiles of 12 workloads with cold profiles of four, so the Tier 0 loop and the lazy compiler carry weight alongside the Tier 1 loop. `go build` applies it to the benchmark command automatically. An unprofiled build measured 1.91× cold and 1.68× warm against Zig in job `bf156e927cd67cb54a1f926a`. The profile's effect is within the noise between container allocations.

## Crypto selection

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
