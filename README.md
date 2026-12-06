# Guillotine Go

Guillotine Go executes Ethereum bytecode from Frontier through Osaka with a cold interpreter and a compiled dispatch schedule. It includes signed transaction execution, fork-specific precompiles at addresses 0x01–0x11 and 0x100, and RLP and Merkle Patricia trie integration.

## Verification

One Cloudflare job on Go 1.27.4 with four vCPUs (`06c3210dd3f8e27152240521`) ran the whole gate: a `gofmt` check, `go vet`, the unit tests, the race tests for `vm`, the state tests and the timed comparison.

The state-test runner passed **66,652 / 66,652** Ethereum execution spec post cases in each of adaptive, forced Tier 0, and forced Tier 1 execution. The runner reads the signed envelope for every post, recovers the sender, executes it against the fixture prestate, and compares the exception, state root, and log hash. The v21.0.3 archive contains 10,693 state-test JSON files. The archive has no posts labelled Constantinople. A focused VM test checks EIP-1283 gas and refunds on both sides of the ConstantinopleFix change. Amsterdam lies outside this interpreter's fork range.

The benchmark CLI matched Zig Guillotine on **90 / 90** comparisons across 45 workloads in cold and warm modes, in each of three interleaved rounds. Each comparison checks success, gas used, and every output byte. These workloads simulate unsigned calls and include intrinsic gas, refunds, and the applicable calldata floor in the result.

A differential unit test runs 4,000 random programs through Tier 0, Tier 1 and adaptive execution and requires the same error, output and gas from each.

## Performance

By geometric mean over the 45 workloads, Guillotine Go takes **1.93× Zig Guillotine's time cold and 1.72× warm**. The previous release took 6.02× and 3.51× in the same job, and this release is **3.12× faster cold and 2.04× faster warm** by geometric mean of paired medians. It is within 2× of Zig on 26 workloads cold and 32 warm; the previous release managed 7 and 12.

```
Go time / Zig time    before   after
cold                    6.02    1.93
warm                    3.51    1.72
```

[BENCHMARKS.md](BENCHMARKS.md) has the per-workload timings, allocation counts and reproduction commands. [PERF_REVIEW.md](PERF_REVIEW.md) has the profile-backed diagnosis and what remains.

## Execution

- Tier 0 executes bytecode directly, with inline handlers for the common opcodes and the stack pointer and gas counter in locals. A jump to a 0x5b byte decodes forward from a nearby instruction boundary that execution has already established. With none nearby it walks backward through possible covering PUSH instructions in 32-byte windows, then decodes forward from a proven boundary.
- Adaptive execution counts calls and backward jumps per code hash and fork table. The third call of a contract runs compiled from its entry point. Before that, a contract that has taken eight back edges compiles each loop it enters and leaves straight-line code in Tier 0. The tiers hand a frame to each other through a driver loop, without nesting.
- Tier 1 compiles lazily by region: only the blocks that execution reaches, and only their jump destinations that are taken. Its 16-byte dispatch items contain no pointers. A block header records the static gas charge and the legal entry stack range. Opcodes that observe the gas left, and control transfers, terminate blocks. If a block fails its entry check, execution replays from that byte offset in Tier 0 to preserve the first observable fault.
- The Tier 1 loop addresses operands through an unsafe stack pointer and has inline cases for arithmetic, comparison, shifts, memory, calldata, storage and transient storage. Fused items cover a literal with arithmetic, a shift or a memory access; comparisons with static branches; DUP with a branch, ADD or MSTORE; and SWAP with POP. The 1,024-word frame stack uses little-endian four-limb words. Arithmetic uses `math/bits` and the holiman wide-integer routines. Frames and memory slabs survive sibling calls, and a nested frame returns into a buffer its slab owns.
- Buffered state uses open addressing for storage and warmth, with a seeded multiply-mix hash and one lookup per SLOAD or SSTORE. Dense integer indices keep the undo journal valid when the table grows, and an entry is journaled once per snapshot epoch. The wrapper caches contract code until a code mutation or rollback. Call snapshots cover storage, transient storage, warmth, and logs. Finalisation publishes surviving writes and receipt logs to the trie backend.

The VM adapts go-ethereum v1.16.9 opcode semantics, gas tables and transaction handling. The pinned library supplies trie persistence, RLP, and cryptographic precompiles. See [NOTICE.md](NOTICE.md) for provenance and licensing.

## Run on Cloudflare

The wrapper restores the toolchain, fixtures, and workloads inside the container. Set `USE_BUILD_CACHE=1` to restore the shared Go cache, or `SAVE_BUILD_CACHE=1` to publish a refreshed cache after a successful command.

```sh
USE_BUILD_CACHE=1 ./scripts/cf_run.sh 'go test ./...'

# Every state test in adaptive, Tier 0 and Tier 1 execution.
NEED_EEST=1 USE_BUILD_CACHE=1 ./scripts/cf_run.sh 'scripts/eest.sh'

NEED_BENCH=1 USE_BUILD_CACHE=1 ./scripts/cf_run.sh '
  GOAMD64=v3 go build -o /tmp/guillotine-go-bench ./cmd/guillotine-go-bench
  /tmp/guillotine-go-bench --workload /tmp/workloads/counter.json \
    --engine guillotine-go --mode warm --warmup 5 \
    --min-samples 15 --max-samples 100 --target-ms 100
  python3 scripts/compare.py
'

# The release gate: all of the above, with race tests and timing rounds.
NEED_EEST=1 NEED_BENCH=1 USE_BUILD_CACHE=1 ./scripts/cf_run.sh 'scripts/verify.sh'
```

The benchmark command automatically uses the checked-in CPU profile. Build with `-pgo=off` for an unprofiled binary. A successful benchmark emits one JSON record with verification results and sample statistics. A failed preflight emits the Zig failure record before sampling.

## Embed the VM

Construct a `vm.BlockContext` with block fields, transfer callbacks and historical block hashes. Pass the chain configuration and a `vm.NewBufferedState(db)` to `vm.NewEVM`. Execute a signed envelope with `transition.ApplyTransaction`, a decoded message with `transition.ApplyMessage`, or a frame with `evm.Call`. For direct calls, set the transaction context and prepare the access list first.

Use one EVM and state wrapper per goroutine. Finalise accepted transactions through the state wrapper before computing the trie root. On a transaction validation error, restore the pre-transaction state snapshot and gas pool. `evm.Release()` returns frame slabs and the schedules of the EVM's own code cache to shared pools, and `(*vm.FlatState).Release()` does the same for the state tables; use neither object afterwards. Route every code and account mutation through the state wrapper, which caches contract code. A `vm.CodeCache` may be shared across sequential EVM instances on one goroutine.
