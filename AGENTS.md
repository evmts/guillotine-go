# `evmts/guillotine-go` — Agent Instructions

Open-source **Go** implementation of the **Guillotine EVM interpreter** — designed to crush traditional Go EVMs (like `go-ethereum`) by bringing Guillotine's two-tier execution architecture, bytecode analysis/fusion, flat zero-GC-pressure memory & stack slabs, and Go best practices (PGO, `GOAMD64=v3`, `unsafe` zero-bounds hot loops, custom 4-limb `Uint256`, `sync.Pool` / reusable arenas) to Go!

## Hard Rules

1. **Cloudflare Containers ONLY (`./scripts/cf_run.sh`):**
   - NEVER compile Go locally or download EEST fixtures onto the Mac!
   - ALWAYS run `go test`, `go build`, EEST (`NEED_EEST=1 ./scripts/cf_run.sh '...'`), and benchmarks (`NEED_BENCH=1 ./scripts/cf_run.sh '...'`) inside Cloudflare Containers via `./scripts/cf_run.sh`.
2. **Use `jj` ONLY (never raw `git`):**
   - Always commit and push verified milestones directly to `main` via `jj` (`jj --no-pager describe -m "..."`, `jj --no-pager bookmark set main -r @`, `jj --no-pager git push --bookmark main`, `jj --no-pager new`).
3. **Zero Tolerance:**
   - Zero stubs, zero skipped EEST cases, zero ignored errors, zero parity diffs.
   - Mission-critical financial infrastructure: every consensus rule (Frontier through Osaka) must be exact.

## Reference Code & Cloudflare Environment

- **Zig Guillotine Reference EVM (read-only):** `/Users/williamcory/Guillotine/` (consensus rules, Tier 0 lazy JUMPDEST + Tier 1 fused dispatch architecture, compare runner JSON contract in `bench/compare/runners/guillotine/main.zig`).
- **Prebuilt Native Crypto Deps (`/opt/evm-deps` inside `cf_run.sh`):**
  - `libsecp256k1.a`, `libblst.a`, `libckzg.a`, `libmcl.a`, `libyyjson.a`, `trusted_setup.txt` + headers in `/opt/evm-deps/include` + system `libgmp-dev` (`-lgmp`) and `libssl-dev` (`-lcrypto`).
  - You can use **pure Go** crypto packages (e.g., `golang.org/x/crypto/sha3`, `crypto/sha256`, `crypto/ecdsa`, `github.com/consensys/gnark-crypto` for BN254/BLS12-381/KZG, `github.com/decred/dcrd/dcrec/secp256k1/v4` or cgo to `/opt/evm-deps`!). Note: cgo has ~40–60ns call overhead, whereas pure Go `gnark-crypto` (assembly!) + `dcrd/secp256k1` + `crypto/elliptic` P-256 + `sha256` (SHA-NI!) + pure-Go Keccak-f[1600] have **ZERO cgo overhead** AND beat C wrappers on many precompiles! Benchmark and choose whichever is fastest and cleanest (and cache `go.mod` / `go.sum` / `/root/go/pkg/mod` in R2 `cache/guillotine-go-cache.tzst` via `r2_put.mjs` if using Go modules!).
- **EEST Fixtures (`NEED_EEST=1`):** `/tmp/eest/fixtures/state_tests/` (`tests@v21.0.3`, **66,652** Frontier..Osaka state-test post cases across 10,693 JSON files; ignore `Amsterdam` which is outside Frontier..Osaka).
- **Benchmark Harness (`NEED_BENCH=1`):**
  - Zig reference binary: `/tmp/bins/guillotine-compare`
  - 45 cross-EVM workloads: `/tmp/workloads/manifest.json` and `/tmp/workloads/*.json`

## Architecture Goals (Guillotine in High-Performance Go)

1. **Two-Tier Adaptive Interpreter:**
   - **Tier 0 (Cold Baseline):** Lazy local 32-byte backstep JUMPDEST proof (no full-contract scan on cold contracts!), zero-allocation cold execution, direct switch loop, per-region/per-contract heat counter.
   - **Tier 1 (Hot Fused Dispatch Schedule):** Single-pass bytecode analyzer producing a compact flat `[]DispatchItem` (8 or 16 bytes, zero interface boxing, zero heap pointers inside items so Go GC never scans the schedule!) with basic-block gas + stack min/max batching, static jump resolution, and superinstruction fusion (`PUSH+ADD/SUB/MUL/AND/SHL/SHR/MSTORE/MLOAD`, `ISZERO+PUSH+JUMPI`, `LT/GT/EQ+PUSH+JUMPI`, `PUSH+JUMP`, `AND_MASK160`, `DUP2+MSTORE`, `SWAP1+POP`, `MLOAD+PUSH+SAR`, `DUP+ADD+MLOAD`, etc.).
   - **Zero-GC-Pressure Hot Execution:**
     - Reusable per-EVM contiguous EVM stack slice (`[1024]U256` or contiguous call-depth stack region), reusable memory slab, reusable open-addressed `SlotStore` / `AccessList` / `UndoLog` (avoiding Go `map[Key]Val` allocation & pointer-scanning overhead on hot paths!).
     - Custom value-type 4-limb `type U256 [4]uint64` (NO `math/big` in hot opcodes! Use `math/bits.Add64`/`Sub64`/`Mul64`/`Div64` which compile directly to `ADCQ`/`SBBQ`/`MULQ`/`DIVQ` on x86-64!).
     - Pointer-free structs & `unsafe.Pointer` / bounds-check elimination (BCE) in the Tier 1 inner loop, plus **Go Profile-Guided Optimization (PGO)** (`-pgo=...`) and `GOAMD64=v3` (and test Go amd64 assembly if needed for Keccak/U256)!
   - **All Hardforks:** `Frontier` through `Osaka` (all EIPs through EIP-7823/7825/7883/7939 CLZ/7951 P256VERIFY).
   - **All Precompiles:** `0x01..0x11` & `0x100` (P256VERIFY).

2. **CLI Contract (`guillotine-go-bench`):**
   Must match `/tmp/bins/guillotine-compare` exactly:
   ```
   guillotine-go-bench --workload <path.json> --engine guillotine-go --mode <cold|warm> --warmup <N> --min-samples <N> --max-samples <N> --target-ms <N>
   ```
   Outputs a single JSON line with:
   `{"status":"ok","engine":"guillotine-go","workload":"...","mode":"...","success":true,"gas_used":12345,"output_hex":"0x...","samples":N,"median_ns":1234,"mean_ns":1234,"min_ns":1200,"p95_ns":1300}`

## Four Milestones (Commit & Push to `main` via `jj` after EACH milestone!)

1. **Milestone 1:** Complete Go Guillotine EVM (`U256`, Tier 0, Tier 1, State/Journal/AccessList, MPT/RLP, all hardforks Frontier..Osaka, all precompiles) + `go test ./...` passing on Cloudflare.
2. **Milestone 2:** Parallel goroutine `guillotine-go-eest` runner passing **66,652 / 66,652** EEST `tests@v21.0.3` Frontier..Osaka cases on Cloudflare (adaptive + forced Tier 0 + forced Tier 1!).
3. **Milestone 3:** `guillotine-go-bench` CLI verified at **90 / 90 exact parity** (45 cold + 45 warm, 0 diffs on `success`, `gas_used`, `output_hex`) against Zig `/tmp/bins/guillotine-compare` on Cloudflare.
4. **Milestone 4:** Aggressive Go performance optimization (bytecode analysis/fusion, zero-GC slab/flat-table hot path, `math/bits` U256, BCE, `go tool pprof` CPU/alloc profiling, Go PGO, `GOAMD64=v3`) with verified before/after Cloudflare timings in `BENCHMARKS.md` and `README.md`.
