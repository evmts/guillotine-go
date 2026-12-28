# Guillotine Go

> **Project notice.** Guillotine Go passes **100% of the official Ethereum state tests** for Frontier–Osaka in EEST v21.0.3 (66,652/66,652 post cases). Its primary purpose is to serve as an experimental cross-language testbed for improving the official Zig Guillotine EVM. Anyone is welcome to fork it. [Official Zig Guillotine EVM](https://github.com/evmts/guillotine)

Guillotine Go executes Ethereum bytecode from Frontier through Osaka with a cold interpreter and a compiled dispatch schedule. It includes signed transaction execution, fork-specific precompiles at addresses 0x01–0x11 and 0x100, and RLP and Merkle Patricia trie integration.

## Verification

Cloudflare job `ca77250a68fee32359a88193` ran the release gate with Go 1.27.4 on four vCPUs. It checked formatting, `go vet`, unit tests, race tests for `vm`, EEST, trace schemas and timed Zig parity.

The state-test runner passed **66,652 / 66,652** Ethereum execution spec post cases in each of adaptive, forced Tier 0, and forced Tier 1 execution. The runner reads the signed envelope for every post, recovers the sender, executes it against the fixture prestate, and compares the exception, state root, and log hash. The v21.0.3 archive contains 10,693 state-test JSON files. The archive has no posts labelled Constantinople. A focused VM test checks EIP-1283 gas and refunds on both sides of the ConstantinopleFix change. Amsterdam lies outside this interpreter's fork range.

The benchmark CLI matched Zig Guillotine on **90 / 90** comparisons across 45 workloads in cold and warm modes, in each of three interleaved rounds. Each comparison checks success, gas used, and every output byte. These workloads simulate unsigned calls and include intrinsic gas, refunds, and the applicable calldata floor in the result.

A differential unit test runs 4,000 random programs through Tier 0, Tier 1 and adaptive execution and requires the same error, output and gas from each.

## Performance

Across 45 workloads, Guillotine Go ran at **0.544× Zig's speed cold and 0.627× warm**. The previous Go build (`64540d44`) measured 0.538× cold and 0.623× warm in the same comparison. On the 214-workload fleet suite, all 428 output and gas comparisons matched Zig. The fleet's weighted composite scores were 0.679× cold and 0.585× warm.

The benchmark report includes the paired timings, trace comparisons and reproduction commands. The earlier performance review documents the changes leading up to `64540d44`. [Benchmarks](BENCHMARKS.md) · [Earlier performance review](PERF_REVIEW.md)

## Execution

- Tier 0 executes bytecode directly, with inline handlers for the common opcodes and the stack pointer and gas counter in locals. A jump to a 0x5b byte decodes forward from a nearby instruction boundary that execution has already established. With none nearby it walks backward through possible covering PUSH instructions in 32-byte windows, then decodes forward from a proven boundary.
- Adaptive execution counts calls and backward jumps per code hash and fork table. The third call of a contract runs compiled from its entry point. Before that, a contract that has taken eight back edges compiles each loop it enters and leaves straight-line code in Tier 0. The tiers hand a frame to each other through a driver loop, without nesting.
- Tier 1 compiles lazily by region: only the blocks that execution reaches, and only their jump destinations that are taken. Its 16-byte dispatch items contain no pointers. A block header records the static gas charge and the legal entry stack range. Opcodes that observe the gas left, and control transfers, terminate blocks. If a block fails its entry check, execution replays from that byte offset in Tier 0 to preserve the first observable fault.
- The Tier 1 loop addresses operands through an unsafe stack pointer and has inline cases for arithmetic, comparison, shifts, memory, calldata, storage and transient storage. Fused items cover a literal with arithmetic, a shift or a memory access; comparisons with static branches; DUP with a branch, ADD or MSTORE; and SWAP with POP. The 1,024-word frame stack uses little-endian four-limb words. Arithmetic uses `math/bits` and the holiman wide-integer routines. Frames and memory slabs survive sibling calls, and a nested frame returns into a buffer its slab owns.
- Buffered state uses open addressing for storage and warmth, with a seeded multiply-mix hash and one lookup per SLOAD or SSTORE. Dense integer indices keep the undo journal valid when the table grows, and an entry is journaled once per snapshot epoch. The wrapper caches contract code until a code mutation or rollback. Call snapshots cover storage, transient storage, warmth, and logs. Buffered child calls take a trie-backend snapshot on the first backend write. A 64-entry slot memo and frame-local indices avoid repeated lookups. LOG instructions append RLP directly to the transaction buffer. Finalisation publishes surviving writes and receipt logs to the trie backend.

The VM adapts go-ethereum v1.16.9 opcode semantics, gas tables and transaction handling. The pinned library supplies trie persistence, RLP, and cryptographic precompiles. See [NOTICE.md](NOTICE.md) for provenance and licensing.

## DUP comparison branches

[The Z3 model](verify/dup_compare_jumpi.smt2) compares two sequential DUP
operations with the fused operand reads for arbitrary 256-bit words and
legal heights. The second DUP reads the first copy at depth one and the
original stack at depth minus one otherwise. Expect `sat` for the alias
and distinct-operand witnesses, then `unsat` for a counterexample.

`TestDupCompareJumpi` runs all 256 depth pairs with LT, GT and EQ in each
tier. Ordered, reversed, equal and seeded random inputs exercise both branch
outcomes where possible. At heights 16 and 1,022 it checks the branch,
top 16 words and gas. Heights 1,023 and 1,024 must fault on stack overflow.
The test also requires Tier 1 to emit the fusion.

Run Z3 in a container with Z3 installed. Run the Go checks with the wrapper.

```sh
z3 verify/dup_compare_jumpi.smt2
./scripts/cf_run.sh 'go test ./vm -run "TestTierEquivalence|TestDupCompareJumpi"'
```

## Run on Cloudflare

The wrapper restores the toolchain, fixtures, and workloads inside the container. If the toolchain archive is missing from R2, it downloads Go 1.27.4 and verifies its SHA-256 digest. The standard build uses Go modules and can run without the optional native archive. The commands below work without a shared Go build cache. Only set `USE_BUILD_CACHE=1` if that archive exists. A missing build cache stops the wrapper before it runs the tests. Set `SAVE_BUILD_CACHE=1` to publish a refreshed cache after a successful command.

```sh
./scripts/cf_run.sh 'go test ./...'

# Every state test in adaptive, Tier 0 and Tier 1 execution.
NEED_EEST=1 ./scripts/cf_run.sh 'scripts/eest.sh'

NEED_BENCH=1 ./scripts/cf_run.sh '
  GOAMD64=v3 go build -o /tmp/guillotine-go-bench ./cmd/guillotine-go-bench
  /tmp/guillotine-go-bench --workload /tmp/workloads/counter.json \
    --engine guillotine-go --mode warm --warmup 5 \
    --min-samples 15 --max-samples 100 --target-ms 100
  python3 scripts/compare.py
'

# The release gate: all of the above, with race tests and timing rounds.
NEED_EEST=1 NEED_BENCH=1 ./scripts/cf_run.sh 'scripts/verify.sh'
```

The benchmark command automatically uses the checked-in CPU profile. Build with `-pgo=off` for an unprofiled binary. A successful benchmark emits one JSON record with verification results and sample statistics. A failed preflight emits the Zig failure record before sampling.

## Trace a workload

`--trace` executes one call and writes one JSON record before each opcode, followed by a summary. The stack runs from bottom to top. Gas and refund are the pre-opcode values, and `gasCost` is the static charge. A precompile called directly can produce a summary with zero steps.

`--trace-profile` times an ordinary call, then replays it to count adaptive dispatches and individual opcodes. A warm profile uses the same preflight and warmups for timing and dispatch counting. Trigrams stay within their call frame. Both flags accept a file path or `-` for stdout.

```sh
NEED_BENCH=1 ./scripts/cf_run.sh '
  GOAMD64=v3 go build -o /tmp/bench ./cmd/guillotine-go-bench
  /tmp/bench --workload factorial --trace /tmp/factorial.ndjson
  head -n 2 /tmp/factorial.ndjson
  tail -n 1 /tmp/factorial.ndjson
  /tmp/bench --workload factorial --mode warm --warmup 5 --trace-profile -
'
```

## Embed the VM

Construct a `vm.BlockContext` with block fields, transfer callbacks and historical block hashes. Pass the chain configuration and a `vm.NewBufferedState(db)` to `vm.NewEVM`. Execute a signed envelope with `transition.ApplyTransaction`, a decoded message with `transition.ApplyMessage`, or a frame with `evm.Call`. For direct calls, set the transaction context and prepare the access list first.

Use one EVM and state wrapper per goroutine. Finalise accepted transactions through the state wrapper before computing the trie root. On a transaction validation error, restore the pre-transaction state snapshot and gas pool. `evm.Release()` returns frame slabs and the schedules of the EVM's own code cache to shared pools, and `(*vm.FlatState).Release()` does the same for the state tables; use neither object afterwards. Route every code and account mutation through the state wrapper, which caches contract code. A `vm.CodeCache` may be shared across sequential EVM instances on one goroutine.

## Checking documented behavior

The [dispatch tests](vm/dispatch_test.go) run 4,000 seeded programs through all three execution modes. The [jump tests](vm/dup_compare_jumpi_test.go) check that Tier 1 emits the fused operation. The [memory tests](vm/memory_history_test.go) include overlapping intervals.

Run the selected checks in a Cloudflare Container from the repository root.

```sh
./scripts/cf_run.sh 'go test -count=1 -v ./...'
```

Update this page in the same change as a [linked test](.smithers/doc-tests.json). The [Smithers check](https://github.com/smithersai/action/blob/201f5da6e2334d60b13ad220f33c391a5403cbab/docs/impact.md) on GitHub checks that dependency. Compilation and test execution stay in Cloudflare.
