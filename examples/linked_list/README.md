# Designing Data Structures in Lowlight: 9 Linked List Implementations

This guide walks through **9 distinct, idiomatic linked list implementations** in Lowlight — **8 compiled, formatted, doc-linted, and dual-backend leak-checked** on current `main` (LLVM & C11, debug & `--release`, 0 leaks), plus **1 forward-looking Managed Lowlight blueprint** faithful to `design/managed.md` (on the `managed` branch).

All 9 self-contained example packages live under `examples/linked_list/` so [std/collections/linked_list.ll](../../std/collections/linked_list.ll) remains untouched. Run any of the 8 owned packages (`01_arena` through `08_unrolled_metal`) directly with:

```sh
lowlight test examples/linked_list/01_arena
lowlight test --backend c11 --release examples/linked_list/08_unrolled_metal
lowlight doc --check-links --check-panics examples/linked_list/05_pool
```

---

## 1. Quick Comparison Matrix

| # | Package / File | Memory Model | `unsafe`? | Non-`Copyable` `T`? | `Collectable`? | O(1) Cursor Ops | Stale-Cursor Safe? | Stack-Safe `Drop`? | `Sendable` / `Shareable`? | `comptime`? | Best `std/collections` Fit |
| :---: | :--- | :--- | :---: | :---: | :---: | :---: | :---: | :---: | :---: | :---: | :--- |
| 1 | [arena_list.ll](./01_arena/arena_list.ll) | Owned `Arena` + `scoped(_arena)` | No | Lend/mutate yes; pop needs `Copyable` | No (`Arena` needs `.new()`) | Internal freelist only | N/A | Yes | Conditional (`Arena` rule) | No | `Trie`, `Rope`, `Graph`, AST/IR builders |
| 2 | [ref_list.ll](./02_refs/ref_list.ll) | Intrusive `scoped struct` of `Ref[T]` | No | Yes | No (non-owning) | Yes (`unlink`, `splice_back`, `move_to_front`) | Compile-time scoped | Yes | No (`Ref` is `!Sendable`) | No | Intrusive `LruCache` / scheduler queues sharing an `Arena` |
| 3 | [cons_list.ll](./03_recursive/cons_list.ll) | Recursive boxed `?_Node[T]` | No | Yes (`cons` / `into_head` / `into_tail`) | Yes | No (head-only O(1)) | N/A | No (`LOW-718`) | Conditional | **Yes** | Small trees, ASTs, `Rope` (balanced depth) |
| 4 | [slab_list.ll](./04_slab/slab_list.ll) | Compact `[ _Slot[T] ]` + `swap_remove` | No | Yes | Yes | No (slots relocate) | N/A | Yes | Conditional | **Yes** | **`LinkedList`**, `DisjointSet`, `FenwickTree`, `SegmentTree`, `IntervalTree` |
| 5 | [pool_list.ll](./05_pool/pool_list.ll) | `std/pool` + `NodeId[T]` | No | Yes | Yes | Yes (`insert_before`, `remove_node`, `move_to_front`) | **Yes** (generation check) | Yes | Conditional | No | **`LruCache`**, **`Graph`**, `SkipList`, `Trie`, `LinkedList` with cursors |
| 6 | [rc_list.ll](./06_rc_weak/rc_list.ll) | Custom `Rc[T]` + `Weak[T]` (`Pointer` hook) | Internal only | Yes (`try_unwrap`) | Yes | Head/tail (extendable) | Yes (`Weak.upgrade`) | Yes (iterative `drop`) | No (`Ptr`) | No | Shared ownership graphs in owned Lowlight |
| 7 | [raw_list.ll](./07_raw_ptr/raw_list.ll) | Raw `Ptr[_RawNode[T]]` | Internal only | Yes | Yes | O(1) `append` / `reverse` | N/A | Yes (iterative `drop`) | Conditional (`@unsafe_guarantee`) | No | Minimal-overhead node structures, `SkipList` |
| 8 | [unrolled_list.ll](./08_unrolled_metal/unrolled_list.ll) | FAM raw chunks (header + 8 inline `T`) | Internal only | Yes (`copy_bytes` moves) | Yes | Chunk split & coalesce | N/A | Yes (iterative `drop`) | Conditional (`@unsafe_guarantee`) | No | High-throughput `RingBuffer` / **`LinkedList`**, `Rope` leaf chunks |
| 9 | [managed_list.ll](./09_managed/managed_list.ll) ([lowlight.toml](./09_managed/lowlight.toml)) | Managed `shared struct` + COW / shared list | No | N/A (all ref-counted) | Value: Yes / Shared: No | Yes (`SharedLinkedList`) | Yes (automatic cycle GC) | Yes (worklist) | No (`shared` stays on thread) | No | Blueprint once `LOW-888` lands |

---

## 2. The Lowlight Data Structure Design Playbook

### Choosing a Backing Representation

```text
Do you need arbitrary O(1) deletion/reordering with caller-held handles?
├── No  -> Does it have a flat / tree / fixed-index shape?
│          ├── Yes -> Use `[T]` / `[Slot[T]]` (like SlabList, BTreeMap, PriorityQueue).
│          │          Pure `const`, zero `unsafe`, comptime-ready, cache-friendly.
│          └── Need max control / zero `?T` / custom chunk layout?
│              -> Use `std/raw` (`Buffer[T]` or `alloc_uninit` + iterative `Drop`).
└── Yes -> Who owns the nodes?
           ├── Collection owns nodes, callers need stale-safe handles -> `std/pool` (`Pool[T]` + `Handle[T]`).
           ├── Collection owns nodes, one bulk teardown, no pops of non-Copyable T -> `Arena` + `scoped(_arena)`.
           ├── Caller owns nodes (graph / multi-list splice) -> `scoped struct` holding `Ref[Node]`.
           └── Managed package (once LOW-888 ships) -> `shared struct` (+ hand-written `copy` if COW!).
```

For your remaining `std/collections` tasks:
- **Flat arrays / index-based (`[T]` / `raw.Buffer[T]`):** `RingBuffer`, `DisjointSet`, `BloomFilter`, `FenwickTree`, `SegmentTree`, `IntervalTree`, `Multiset` (wrapping `#[T: int]`).
- **Generational `Pool` or slab:** `Graph`, `LruCache` (`#[K: NodeId[V]]` + `PoolList`), `Trie`, `SkipList`, `LinkedList`.
- **Recursive or chunked:** `Rope` (balanced tree of chunks or `Arena` + `scoped(_arena)`).

### Standard `std/collections` API & Interface Checklist

- **Constructors:** `new()`, `with_capacity(...)` (no `try_` prefix; fallible APIs return `?T`, `Result[T]`, `Status`, or a custom `result`).
- **Queries:** `len()`, `is_empty()`, `cap()` (no `get_` prefix on accessors).
- **Access modes:**
  - `get` / `must_get`: returns a copy (`?T` / `T`).
  - `at` / `must_at`: lends without copying (`scoped ?T` / `scoped T`).
  - `ref` / `must_ref`: returns a mutable reference (`scoped ?Ref[T]` / `scoped Ref[T]`).
- **Standard interfaces (structural in Lowlight):**
  - `PlaceIndexable[K, V]` (`must_at` + `must_ref`) for zero-copy `c[k]` reads and in-place writes.
  - `Containable[T]` (`contains`) so `when in c:` works in `match`.
  - `Iterable[T]` (`iter() Iterator[T]`), `Collectable[T]` (`push(&self, item: own T)`).
  - `Equatable` (`eq`), `Copyable` (`copy`), `Printable` (`to_string`), `Drop` (`drop` only when freeing raw resources).
- **Attributes & bindings:**
  - `const` on pure methods (no `unsafe`, `Arena`, `Pool`, or `std/raw`) so they run at compile time too.
  - `bind` on methods using `Arena`/`Pool`/`unsafe`, tests, and non-mutated locals; `let` only when reassigned or `&`-borrowed.
  - `@track_caller` on every `must_*` helper, and document every panicking public function under `# Panics` (enforced by `lowlight doc --check-panics`).
  - Keep internal fields `_private` when maintaining invariants.

---

## 3. Verified Lowlight-Specific Gotchas & Idioms

Every item below was hit directly while writing and verifying packages `01`–`08` on `main`:

1. **`Collectable` comprehensions zero-initialize (`ExprLitZero`), they never call `.new()`.**
   Only implement `push(&self, item: own T)` when all-zero bytes represent a valid empty container — which is why 7 of the 9 types do (`03_recursive`–`08_unrolled_metal` and value `LinkedList` in `09_managed`: 1-based indices in `SlabList`, `?T` in `ConsList`/`PoolList`, null `raw.Ptr` in `RawLinkedList`/`UnrolledList`, and optional `_head?`/`_tail?` in `LinkedList`). Three types intentionally omit `push`:
   - **`ArenaList` (`01_arena`):** a zero-initialized `Arena` has a null `Cell` pointer (crashing on the first `alloc` and on `drop`), and `scoped(_arena)` sibling fields require a direct `Arena` field rather than `?Arena`.
   - **`RefList` (`02_refs`):** intrusive and non-owning — it holds no allocator of its own, so `push(&self, item: own T)` cannot allocate a `ListNode[T]` that outlives the call (even with `.new()`). Although `RefList` is zero-init-valid and could accept `push(&self, node: Ref[ListNode[T]])`, it omits `push` and uses explicit `push_front_node` / `push_back_node` names.
   - **`SharedLinkedList` (`09_managed`):** a `shared struct` requires heap allocation rather than all-zero `ExprLitZero` initialization, and `push_front` / `push_back` return a `ListNode[T]` handle.
   *Same hazard in `std/collections` today:* `PriorityQueue[T]` implements `push(&self, item: own T)` while requiring an `_order` closure in `new(order)`, so a collecting `for` loop into `PriorityQueue[T]` compiles with a null `_order` and crashes on the second `push` (`LOW-990`). Planned fix: static functions in interfaces and constructor-backed comprehensions (`LOW-987`).
   *Bonus `comptime` gotcha found:* on `main`, calling methods on a `for(...) MyStruct[T]: ...` comprehension result inside `comptime { ... }` failed with `cannot access member "..." on *types.Struct` in both `03_recursive` and `04_slab`. Starting with `MyStruct[T].new()` inside `comptime` works cleanly; comprehensions work fine at runtime.

2. **Any method named `insert` disables `PlaceIndexable`!**
   In `SlabList` and `UnrolledList`, originally naming middle insertion `insert(pos, item) Status` caused `list[15] = 150` to **call `insert(15, 150)`** instead of `must_ref(15) = 150` (and disabled `list[i].method()` mutation!). Renaming sequence middle insertion to **`insert_at` / `must_insert_at`** immediately restores full `PlaceIndexable[int, T]`.

3. **No `while(opt? as val):` syntax.**
   Optional binding works in `if(opt? as val):`, not `while(...)`. Write:
   ```lowlight
   while(true): {
   	bind node = cur? ?? while <-
   	...
   }
   ```

4. **Moving `T` out of nodes without `unsafe` (`own self` & `LOW-259`).**
   Moving one field out of `own self` consumes `self`, so read all plain sibling fields (`len`, `prev`, `next`) first, then move `own self.value` (e.g., `_Slot.into_value`, `_PoolNode.into_value`, `ConsList.cons` / `into_head` / `into_tail`). For `&self` extraction of non-`Copyable` `T`:
   - `List.must_swap_remove` (`SlabList`) and `Pool.take` (`PoolList`) are 100% safe.
   - `Rc.try_unwrap` (`RcLinkedList`) and `raw.Ptr.read` (`RawLinkedList` / `UnrolledList`) extract with zero copy inside `unsafe`.
   - Safe `ArenaList` cannot move out of a `Ref`, so `pop_front`/`pop_back` require `Copyable`.

5. **By-field aliasing rule (§7.4) with `Ref[T]` and `Drop`.**
   - Always copy or bind `next?` before mutating the same field on any `Ref` or calling a callback.
   - In test helpers, never use a bare `Ref[int]` drop counter alongside a struct containing `int` fields — the by-field rule sees `drop` mutating `int` and rejects borrowing `node.value` during `Pool.ref` (seen in `05_pool`!). Wrap the counter in a dedicated struct (`define _DropLog struct [count: int]`).
   - In `02_refs`, taking `&n1` and `&n2` simultaneously on mutable locals of a self-referential struct `ListNode[T]` is conservatively rejected (`n1` may already point at `n2`). Use an `Arena` for multiple linked `Ref` nodes.

6. **Recursive `?_Node[T]` traversal (`03_recursive`).**
   Lexical scopes forbid advancing an outer `Ref` to `if(&cur.next? as next): cur = &next`. Use recursive methods on `_Node[T]` (with explicit return types like `void` on recursive methods), and expose `update(idx, f: scoped cl(&T))` for in-place mutation. Note `LOW-718`: recursive `Drop` currently uses one stack frame per node.

7. **Sibling-scoped fields (`scoped(_arena)`, §7.6).**
   - Declare `_arena: Arena` **before** every `scoped(_arena)` field.
   - Returning a `Ref[_Node[T]]` from a `&self` helper like `_alloc_node` locks all of `self` for the block — inline the allocation at the top of `push_front`/`push_back` instead.
   - `clear()` replaces `self = ArenaList[T].new()`, because `_arena.reset()` cannot be called directly on a sibling-scoped field.

8. **Low-level `std/raw` invariants (`06`–`08`).**
   - `p.write(own v)` initializes empty memory without running `Drop`; `*p = own v` destroys the old value first.
   - `raw.free` never runs destructors — read out `T` under `comptime if(not type.is_plain[T]())` in a flat loop so long lists never overflow the stack.
   - Use `_align_up(type.size_of[_ChunkHdr](), max(type.align_of[T](), 1))` for flexible-array-member chunks (`08_unrolled_metal`) so both LLVM and C11 + UBSan stay strictly aligned.
   - `std/raw.copy_bytes` handles overlapping ranges (`memmove`).

9. **Managed Lowlight's Value-vs-Shared trap (`09_managed`).**
   Per `design/managed.md` §4 & §9 (on the `managed` branch), a non-`shared` struct holding `shared` nodes **must** implement a hand-written `copy` method to get Copy-on-Write isolation on `let b = a`. Without `copy`, `b.push_back(...)` would silently mutate `a`'s `_Node` chain! Conversely, marking both the list and node `shared struct` (`SharedLinkedList` + `ListNode`) gives intentional reference aliasing and O(1) cursor splicing without `Weak`.

10. **Smaller syntax reminders:**
    - Optional parameters must end in `?` (`slot?: &?U`).
    - Call `own self` methods without `(own x)` — just `list.cons(...)`, `rc.try_unwrap()`.
    - Generic static calls require explicit type args: `ListNode[string].alloc(...)`.
    - Captured mutable variables inside closures require `&`: `&sum += x`, `(&words).push(...)`, `&first = s.copy()`.
    - Bind iterators before calling `&self` `next()`: `let it = list.iter(); assert(it.next() == ...)`.
    - `lowlight doc --check-links` only resolves exported symbols in the current package and prelude (don't bracket-link private `_Node` or unimported module paths like `std/pool`).

---

## 4. Per-Implementation Highlights & Verified Test Timings

All timings come verbatim from `lowlight test` (leak checking enabled automatically, **0 leaks** across every test):

| Package | `fmt --check` | `doc --check-links --check-panics` | Scale Test | LLVM Debug | LLVM Release | C11 Debug | C11 Release |
| :--- | :---: | :---: | :--- | :---: | :---: | :---: | :---: |
| `01_arena` | Pass | Pass | 10k nodes + clear | 422µs | **67µs** | 450µs | **65µs** |
| `02_refs` | Pass | Pass | cursor + LRU + stack node | 83µs | 7µs | 39µs | 6µs |
| `03_recursive` | Pass | Pass | `cons`/drops/`comptime` | 45µs (C11) | 5µs | 45µs | 6µs |
| `04_slab` | Pass | Pass | 20k push + 10k `pop_front` | 2483µs | **139µs** | 1651µs | **150µs** |
| `05_pool` | Pass | Pass | 10k nodes + clear | 1706µs | **165µs** | 1710µs | **187µs** |
| `06_rc_weak` | Pass | Pass | 50k iterative `drop` | 9767µs | **2061µs** | 12017µs | **1803µs** |
| `07_raw_ptr` | Pass | Pass | 100k nodes + lookup + clear | 7753µs | **3956µs** | 3805µs | **2176µs** |
| `08_unrolled_metal` | Pass | Pass | 50k ints (6,250 chunks) | 1050µs | **246µs** | 1251µs | **251µs** |
| `09_managed` | Blueprint | N/A | N/A (`LOW-888` pending) | — | — | — | — |

### What Each Implementation Demonstrates
1. [arena_list.ll](./01_arena/arena_list.ll) (`ArenaList[T]`): Safe owned arena with an intrusive `_free?` freelist that keeps `bytes_used()` flat across 500 push/pop cycles; omits `Collectable` `push` because `ExprLitZero` leaves `Arena`'s `Cell` null.
2. [ref_list.ll](./02_refs/ref_list.ll) (`ListNode[T]` + `RefList[T]`): Non-owning intrusive `scoped struct` with O(1) `insert_before`, `insert_after`, `unlink`, `move_to_front`, `splice_back`, and a mini-LRU index (`#[string: Ref[ListNode[string]]]`); omits `Collectable` `push` because callers own node storage (`push_front_node` / `push_back_node`).
3. [cons_list.ll](./03_recursive/cons_list.ll) (`ConsList[T]`): Pure `const` recursive value-owned list with O(1) non-copying `cons`, `into_head`, `into_tail`, and `comptime` execution.
4. [slab_list.ll](./04_slab/slab_list.ll) (`SlabList[T]`): Zero-`unsafe`, zero-hole compact slot list using 1-based integer links and `must_swap_remove` relocation. Pure `const`, `comptime`-evaluable, `Collectable`, and `PlaceIndexable[int, T]`.
5. [pool_list.ll](./05_pool/pool_list.ll) (`PoolList[T]` + `NodeId[T]`): Generational handles safe against use-after-free and slot reuse, `Hashable`/`Equatable`/`Printable` cursors, `PlaceIndexable[NodeId[T], T]`, and safe non-`Copyable` removal via `Pool.take`.
6. [rc_list.ll](./06_rc_weak/rc_list.ll) (`Rc[T]` + `Weak[T]` + `RcLinkedList[T]`): Custom owning `@unsafe_guarantee(Pointer)` smart pointers with cycle-free `Weak` back-links, zero-copy `try_unwrap` pops on both ends, and iterative `Drop`.
7. [raw_list.ll](./07_raw_ptr/raw_list.ll) (`RawLinkedList[T]`): Minimal `{prev, next, value}` heap nodes, O(1) pointer-stitching `append`, `each_rev`, `PlaceIndexable[int, T]`, and comptime-specialized iterative `Drop`.
8. [unrolled_list.ll](./08_unrolled_metal/unrolled_list.ll) (`UnrolledList[T]`): Single-allocation flexible-array-member chunks (24-byte header + 8 aligned inline `T`), chunk splitting on `insert_at`, neighbor coalescing on `remove`, and ~8× fewer allocations than node-per-element lists.
9. [managed_list.ll](./09_managed/managed_list.ll) (`LinkedList[T]` + `SharedLinkedList[T]`): Shows both the COW Value design (with mandatory hand-written `copy` and `Collectable` `push`) and the reference-identity `shared struct` cursor design (omitting `push` since `shared struct` needs allocation and returns `ListNode[T]`) with zero `own`, `unsafe`, or `Weak`.
