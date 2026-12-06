# Guillotine Go

Guillotine Go executes Ethereum bytecode from Frontier through Osaka with a cold interpreter and a compiled dispatch schedule. It includes signed transaction execution, fork-specific precompiles at addresses 0x01–0x11 and 0x100, and RLP and Merkle Patricia trie integration.

## Verification

On Go 1.27.4 in four-vCPU Cloudflare Containers, the state-test runner passed **66,652 / 66,652** Ethereum execution spec post cases in each of adaptive, forced Tier 0, and forced Tier 1 execution. The runner reads the signed envelope for every post, recovers the sender, executes it against the fixture prestate, and compares the exception, state root, and log hash. The v21.0.3 archive contains 10,693 state-test JSON files. The archive has no posts labelled Constantinople. A focused VM test checks EIP-1283 gas and refunds on both sides of the ConstantinopleFix change. Amsterdam lies outside this interpreter's fork range.

The benchmark CLI matched Zig Guillotine on **90 / 90** comparisons across 45 workloads in cold and warm modes. Each comparison checks success, gas used, and every output byte. These workloads simulate unsigned calls and include intrinsic gas, refunds, and the applicable calldata floor in the result.

## Performance

The optimized build was **2.11× faster cold** and **1.40× faster warm** than milestone 3 by geometric mean of paired workload medians. It improved 43 of 45 cold medians and 41 of 45 warm medians. Across the same workloads, the geometric-mean Go execution time was 6.24× Zig’s cold time and 4.02× Zig’s warm time. The full timings, allocation profiles and reproduction commands are in [BENCHMARKS.md](BENCHMARKS.md).

## Execution

- Tier 0 executes bytecode directly. A jump to a 0x5b byte walks backward through possible covering PUSH instructions in 32-byte windows, then decodes forward from a proven instruction boundary. The frame caches its last proven destination.
- Adaptive execution counts calls and backward jumps per code hash and fork table. Repeated calls promote the code on the fourth invocation. Loop promotion scales with code length so small cold paths in large contracts can finish without compiling the contract.
- Tier 1 decodes bytecode in one pass and fixes up forward branches after the pass. Its 16-byte dispatch items contain no pointers. A block header records the static gas charge and the legal entry stack range. Gas-observing operations and control transfers terminate blocks. If a block fails its entry check, execution replays from that byte offset to preserve the first observable fault.
- Fused operations cover literal arithmetic and shifts, 160-bit address masks, conditional comparisons with static branches, stack shuffles, and memory operations. The 1,024-word frame stack uses little-endian four-limb words. Arithmetic uses `math/bits` and the holiman wide-integer routines. Frames and memory slabs survive sibling calls.
- Buffered state uses open addressing for storage and warmth. Dense integer indices keep the undo journal valid when the table grows. Call snapshots cover storage, transient storage, warmth, and logs. Finalisation publishes surviving writes and receipt logs to the trie backend.

The VM adapts go-ethereum v1.16.9 opcode semantics, gas tables and transaction handling. The pinned library supplies trie persistence, RLP, and cryptographic precompiles. See [NOTICE.md](NOTICE.md) for provenance and licensing.

## Run on Cloudflare

The wrapper restores the toolchain, fixtures, and workloads inside the container. Set `USE_BUILD_CACHE=1` to restore the shared Go cache, or `SAVE_BUILD_CACHE=1` to publish a refreshed cache after a successful command.

```sh
USE_BUILD_CACHE=1 ./scripts/cf_run.sh 'go test ./...'

NEED_EEST=1 USE_BUILD_CACHE=1 ./scripts/cf_run.sh '
  go build -o /tmp/eest-go ./cmd/guillotine-go-eest
  for tier in adaptive tier0 tier1; do
    /tmp/eest-go -tier "$tier" -workers 4
  done
'

NEED_BENCH=1 USE_BUILD_CACHE=1 ./scripts/cf_run.sh '
  GOAMD64=v3 go build -o /tmp/guillotine-go-bench ./cmd/guillotine-go-bench
  /tmp/guillotine-go-bench --workload /tmp/workloads/counter.json \
    --engine guillotine-go --mode warm --warmup 5 \
    --min-samples 15 --max-samples 100 --target-ms 100
  python3 scripts/compare.py
'
```

The benchmark command automatically uses the checked-in CPU profile. Build with `-pgo=off` for an unprofiled binary. A successful benchmark emits one JSON record with verification results and sample statistics. A failed preflight emits the Zig failure record before sampling.

## Embed the VM

Construct a `vm.BlockContext` with block fields, transfer callbacks and historical block hashes. Pass the chain configuration and a `vm.NewBufferedState(db)` to `vm.NewEVM`. Execute a signed envelope with `transition.ApplyTransaction`, a decoded message with `transition.ApplyMessage`, or a frame with `evm.Call`. For direct calls, set the transaction context and prepare the access list first.

Use one EVM and state wrapper per goroutine. Finalise accepted transactions through the state wrapper before computing the trie root. On a transaction validation error, restore the pre-transaction state snapshot and gas pool. `evm.Release()` returns frame slabs to the shared pool. A `vm.CodeCache` may be shared across sequential EVM instances on one goroutine.
