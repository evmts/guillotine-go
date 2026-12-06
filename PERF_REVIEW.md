# Performance review

Guillotine Go at commit `8a73b4f0` took 6.02× Zig Guillotine's time cold and 3.51× warm, by geometric mean over 45 workloads. This sprint brought that to 1.93× and 1.72×. The suite still passes 66,652 of 66,652 state-test cases in each of three execution modes and matches Zig on 90 of 90 workload and mode pairs.

The diagnosis comes from CPU profiles of `8a73b4f0` taken in Cloudflare containers (jobs `8c95858cfe56ccad23a3a7bf` and `132c88050e84c698827aa1e3`, `GOAMD64=v3`, PGO off, `scripts/profile.sh`). The ratios come from the release gate, job `06c3210dd3f8e27152240521`, and the after-profiles from job `989c0d036e90588de46b7e95`. [BENCHMARKS.md](BENCHMARKS.md) has the full table and the method.

```
Go time / Zig time             before   after      before → after profile (flat %)
loop_arithmetic   warm           4.99    1.90      scheduled 45, div 14, executeOp 10 → div 51, scheduled 30
fibonacci         warm           5.86    2.17      scheduled 67, Stack.dup 10, pop 8  → scheduled 66, word copies 8
factorial         warm           7.04    2.88
snailtracer       warm           4.61    2.01      executeOp cum 46                   → scheduled 54
loop_storage      warm          18.57    3.01      FlatState.index cum 39, 5 lookups  → index cum 17, 1 lookup
loop_transient    warm           7.13    3.07
loop_memory       warm           8.08    2.05      executeOp cum 45                   → scheduled 70
loop_staticcall   warm           8.08    4.04      769 allocations per call           → 1
counter           warm           3.12    0.92      Prepare cum 47                     → scheduled cum 45, load cum 18
usdc_proxy        warm           7.38    1.41      StateDB.GetCode cum 41             → gone
cold_large        cold          13.09    1.96      Prepare 36, GC 40                  → NewEVM 26, GC 9
balancer_vault    cold          24.96    1.54      compile cum 53, 2.3 MB per call    → 2.6 KB per call
hash_10k          warm           2.28    1.68      keccakF1600 46                     → keccakF1600 65
```

## What was wrong, and what changed

### 1. Tier 1 dispatch and stack traffic

**Finding.** The scheduled loop ran every operand through `Stack`, a slice header in the frame slab. A push was an `append` with a capacity check and a length store. A pop copied 32 bytes out and stored the length back. Only ADD, SUB, MUL, AND, ISZERO, POP and the fused items had inline cases. DUP and SWAP fell out of the switch into a range test. Every other opcode paid for `executeOp`: a table load, an undefined check, a memory-opcode test, a dynamic-gas test, a second switch and an indirect call. `loop_arithmetic` spent 9.5 ns per opcode. `U256.div` ran four hardware divisions whatever the dividend's size. MSTORE, KECCAK256 and SLOAD ended the gas block, so real contracts paid a block guard every few opcodes.

**Change.** The loop in `vm/dispatch.go` keeps the stack pointer, the gas counter and the item pointer in locals and addresses operands with `unsafe.Add`; no handler has a bounds check. It writes the stack length and gas back to the frame only before code outside the loop can observe them. More than seventy opcodes have inline cases, including comparisons, shifts, memory access, CALLDATALOAD, SLOAD, SSTORE, TLOAD, TSTORE and MCOPY. Opcodes whose dynamic price does not depend on the gas left now stay inside a gas block. Immediates below 2³² live in the item. Division skips zero limbs and takes a leading limb below the divisor as the first remainder.

New fused items: PUSH with ADD, SUB, MUL, AND, DIV, SHL, SHR, SAR, MLOAD or MSTORE, in either operand order where the opcode is not commutative; a comparison, an optional ISZERO, PUSH and JUMPI; DUPn with a branch on zero or non-zero; DUPn with ADD or MSTORE; SWAPn with POP. Static jump targets resolve to an item index once.

The dispatch item was already 16 pointer-free bytes. The collector never scanned schedules, and that was not a hotspot.

### 2. Storage, transient storage, memory and calls

**Finding.** `FlatState.index` hashed a 53-byte key with `maphash.Comparable` and compared it with `memequal`. The EIP-2929 path looked a slot up four or five times per SLOAD or SSTORE, each time through the `StateDB` interface. Every journal write copied a 99-byte record, even for the thousandth write to one slot in one call frame. `StaticCall` made four trie-backend lookups, two map lookups and three allocations, and ran three deferred closures. The proxy workloads read an account the prestate does not contain; go-ethereum does not cache absence, so each call hashed the address and walked the trie.

**Change.** The table hashes with four multiply-mix steps under per-state random multipliers, compares keys a word at a time, and remembers the last address entry and the last slot entry. SLOAD and SSTORE each take one lookup; both tiers share one SSTORE pricing function. A journal epoch advances at every snapshot and rollback, and an entry is recorded once per epoch. `FlatState` caches contract code, including the empty code of absent accounts, and drops the cache on any code mutation or on a rollback that could restore different code. The precompile map sits behind an address-prefix test. Nested frames return into a buffer their frame slab owns. A static call to an account with code skips the touch, which could not change it. A CREATE asks once whether the target exists and skips three lookups when it does not.

### 3. Cold start and per-transaction cost

**Finding.** `Prepare` inserted 19 precompile addresses into the slot table per transaction, 47% of `counter`. A cold sample allocated 12 KB of tables. The first loop back edge in a contract compiled the whole contract: 0.7 ms and 2.3 MB for 24 KB of code. Tier 0 itself ran everything through `executeOp`.

**Change.** Precompile warmth is a bitmap, rebuilt only when the list changes. Flat-state tables and schedule buffers return to pools on release.

Compilation is lazy by region. A schedule starts empty. A warm contract compiles from its entry point, through conditional branches, as far as execution reaches. A cold contract stays in Tier 0 until it has taken eight back edges; then each loop it enters compiles up to its next conditional branch, and a jump destination outside compiled code goes back to Tier 0 on its first visit and compiles on its second. The two tiers hand a frame to each other through a driver loop, so a contract that alternates between them cannot grow the Go stack.

Tier 0 has its own inline handlers for the common opcodes. It proves a jump destination by decoding forward from a nearby instruction boundary that execution has already established, and falls back to the 32-byte backstep proof when none is within 192 bytes.

### 4. Arithmetic and Keccak

**Finding.** `keccakF1600` took 46% of `hash_10k` at about 390 ns per hash. The sponge wrapper around it took 7%.

**Change.** None to Keccak. A direct pure-Go hash with an unrolled permutation measured 560 ns per 64-byte hash against 435 ns for the pinned sponge, whose permutation is assembly (job `ec89f778b6bf6a06b3545ef7`). The gain on `hash_10k`, from 2.28× to 1.68× of Zig's time, comes from the interpreter around the hash.

### 5. Compiler profile

`default.pgo` was retrained on the new loops with `scripts/pgo.sh`. Its measured effect is within run-to-run noise.

## What remains

The remaining gap is 1.93× cold and 1.72× warm. Its parts:

1. **Keccak.** It is now 58% of `erc20_transfer`, 65% of `hash_10k` and 80% of `loop_keccak_unique`, and the pure-Go replacement was slower. Closing it takes a vector permutation in Go assembly.
2. **Operands in memory.** `fibonacci` and `factorial` are still 2.2× and 2.9×. Each handler loads its operands from the frame slab and stores the result back, and the next handler waits on that store. Holding the top of the stack in four `uint64` locals was not attempted: Go cannot pin locals to registers across a 100-case switch, so the outcome needs an experiment, not an argument.
3. **Calls.** `loop_staticcall` is 4.0×, the worst warm ratio. A call still crosses into go-ethereum for a snapshot and pays the generic opcode path for its seven operands.
4. **State.** `loop_storage` is 3.0×, `loop_transient_storage` 3.1× and `loop_create2_deploy` 3.6×. Every storage and transient access still hashes a 52-byte key and probes the table. A cold slot read goes through go-ethereum's state objects every transaction, and each CREATE2 hashes and walks the trie for an address that does not exist.
5. **Cold compile.** `uniswap_v4_pool_manager` is 4.9× cold, the worst cold ratio. The lazy compiler was 26% of a cold `balancer_vault` call in the final profile.

## Rejected

- **Interpreter in C or assembly.** Out of scope by instruction. Every handler is Go.
- **A cache of fork rules across `NewEVM` calls.** It would save about 220 ns per cold VM, and it would return stale rules if a caller mutated a chain configuration in place.
- **Skipping account creation for calls to absent precompile accounts.** It would remove a trie miss per transaction in the precompile workloads, and it depends on touch semantics that differ before EIP-158.
