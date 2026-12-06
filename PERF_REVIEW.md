# Performance review

This review diagnoses the gap between `8a73b4f0` and Zig Guillotine: 6.24× cold and 4.02× warm by geometric mean over 45 workloads. Every claim below comes from a CPU profile taken in a Cloudflare container (jobs `8c95858cfe56ccad23a3a7bf` and `132c88050e84c698827aa1e3`, `GOAMD64=v3`, PGO off, `scripts/profile.sh`). The fixes and their measured results are in [BENCHMARKS.md](BENCHMARKS.md).

## Where the time went

```
workload (warm)            ns/call   top frames (flat % of samples)
loop_arithmetic            408,608   scheduled 45, U256.div 14, executeOp 10, Stack.dup 8, U256.mul 6
fibonacci                  121,212   scheduled 67, Stack.dup 10, Stack.pop 8
snailtracer            193,450,256   scheduled 32, executeOp cum 46, Stack.dup 9, Stack.pop 8
loop_storage               431,321   FlatState.index cum 39, storage cum 27, SSTORE gas cum 28, memHashAES 9
loop_transient_storage     625,721   scheduled 22, opTload cum 26, opTstore cum 22, index cum 17
loop_memory                376,040   scheduled 29, executeOp cum 45, Stack.pop 11, opMcopy cum 12
loop_staticcall            218,754   StaticCall cum 59, mapaccess2 cum 20, GetCode cum 15, 769 allocs
counter                      3,166   FlatState.Prepare cum 47, index cum 36
usdc_proxy                   8,183   StateDB.GetCode cum 41, keccakF1600 21, Prepare cum 22
hash_10k                 8,498,988   keccakF1600 46, scheduled 21, executeOp cum 63

workload (cold)            ns/call   top frames
balancer_vault           1,492,896   compile cum 53, memmove 11, GC scan and clear 25; 2.3 MB/call
entry_point_v0_7         2,247,110   compile cum 48, memmove 10, GC 20; 2.8 MB/call
cold_large_contract          8,826   Prepare cum 36, GC and allocation 40; 12 KB and 17 allocs/call
```

## Diagnosis

### 1. Tier 1 dispatch and stack traffic

The scheduled loop ran every operand through `Stack`, a slice header in the frame slab. Each push was an `append` (capacity check, length store), each pop copied 32 bytes out and stored the length back, and only ADD, SUB, MUL, AND, ISZERO, POP and the fused items had inline cases. DUP and SWAP fell through the switch into a range test. LT, GT, EQ, XOR, OR, SHL, SHR, MLOAD, MSTORE, CALLDATALOAD and every other opcode paid for `executeOp`: a jump-table load, an undefined check, a memory-opcode test, a dynamic-gas test, a second switch and an indirect call. `loop_arithmetic` ran 21 opcodes per iteration at 9.5 ns per opcode; Zig runs the iteration in 25 ns.

`U256.div` always performed four `bits.Div64` calls, even when the dividend had two limbs. MSTORE, KECCAK256 and SLOAD ended the gas block, so real contracts paid a block guard every few opcodes.

Fix: hold the stack pointer and the gas counter in locals, address operands with `unsafe.Add`, give every pure opcode an inline case, keep MLOAD, MSTORE, MSTORE8, SLOAD, TLOAD, TSTORE and KECCAK256 inside gas blocks, store small immediates in the item, skip zero limbs in division, and fuse the sequences these loops execute.

The dispatch item was already 16 pointer-free bytes and the schedule slices were already pointer-free. The garbage collector did not scan them. That was not a hotspot.

### 2. Storage, transient storage, memory and calls

`FlatState.index` hashed a 53-byte key with `maphash.Comparable` on every lookup, and the EIP-2929 path performed four to five lookups per SLOAD or SSTORE: address warmth, slot warmth, the slot again to mark it warm, the committed value for gas, and the value again for the opcode. Each went through the `StateDB` interface.

`StaticCall` cost about 840 ns per iteration against 90 ns in Zig. It made three `GetCode` calls and one `GetCodeHash` call into go-ethereum (each a Go map lookup on a 20-byte key), looked the callee up in the precompile map, looked the code hash up in the heat map, allocated two zero words and one return buffer, and ran three deferred closures.

The proxy workloads read an account that the prestate does not contain. go-ethereum does not cache absent accounts, so every call hashed the address and walked the trie: 41% of `usdc_proxy`.

Fix: a seeded multiply-mix hash, one-entry caches for the last address and the last slot, a single-lookup SLOAD, a code cache in `FlatState` that covers absent accounts, a prefix test in front of the precompile map, a small direct-mapped heat cache, and reusable return buffers for nested frames.

### 3. Cold start and per-transaction cost

`Prepare` inserted every active precompile address into the slot table: 19 hashed insertions and a rehash from 32 to 64 buckets per transaction. That was 47% of `counter` and 72% of warm `cold_large_contract`.

A cold sample allocated a new slot table, journal, EVM and Keccak state: 12 KB and 17 allocations, and the garbage collector took 40% of the profile.

A loop back edge compiled the entire contract. For a 24 KB contract that cost 0.7 ms and 2.3 MB, 53% of a cold `balancer_vault` call, to speed up one loop.

Fix: answer precompile warmth from a bitmap, pool the flat tables, and compile lazily by region. A schedule starts empty. A jump to an uncompiled destination proves the destination with the local backstep proof, compiles the straight-line region that starts there and patches the jump.

### 4. Arithmetic and Keccak

`keccakF1600` took 46% of `hash_10k`, about 390 ns per hash; Zig runs the whole iteration in 339 ns. The sponge wrapper added a reset, a buffered write and a buffered read per hash. Fix: hash memory directly into a local state with an unrolled scalar permutation, and keep whichever permutation measures faster.

### 5. Compiler profile

`default.pgo` was trained on the old dispatch loop. It has to be regenerated from the new binary before the final measurement.

## Rejected

- **Top-of-stack in four register locals.** Go has no way to pin locals to registers across a 100-case switch; the register allocator spills live values around every call in any case and reconciles them with moves at the loop head. The loop keeps operands in the frame slab and relies on store-to-load forwarding. The measured result decides whether this is revisited.
- **Interpreter in C or assembly.** Out of scope by instruction. Handlers stay in Go.
