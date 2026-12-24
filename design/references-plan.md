# References, loans and raw memory: implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: use superpowers:executing-plans to work through this plan task by task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** build everything in [references.md](references.md) on the branch `references`, with the test suite passing after each task.

**Architecture:** the checker learns two general ideas and loses several special cases. A *pointer type* is any struct with the `Pointer` hook. The lowerer calls its `target` method and hands the result to code generation as the existing `types.Ref`, which becomes an internal type that no source program can name, so neither backend changes. A *loan* is a `scoped T` result whose type can't hold a borrow. It is tracked with the lend state that already exists, plus an end that can come before the block's.

**Tech stack:** Go 1.25 compiler (`internal/`), Lowlight standard library (`std/`), LLVM and C11 backends, Go test suites in `internal/*` and `tests/`.

**Spec:** [references.md](references.md). Section numbers below refer to it.

## Global constraints

- Work only on the branch `references`. Nothing from it reaches `main` without the author's word: it fixes LOW-715, LOW-743 and LOW-749, which wait for LOW-597.
- Don't edit `std/json/json.ll` or the hand-written files in `std/collections`.
- `docs/` is generated and never committed.
- Old names are removed, not deprecated.
- Both backends, `llvm` and `c11`, behave the same, in debug and `--release`.
- Every task updates `SPECIFICATION.md` for what it changes.
- Error messages say *scoped to* and *borrowed*. New ones never say anchor, pinned, lent, tethered.
- The compiler has no check for the names `Arena`, `Ref` or `SliceRef`, apart from what `&x` and `&xs[a..b]` create.
- `Arena.alloc` may be at most 5% slower.
- The one test that is expected to fail is `TestStandardLibraryInlineSuites/{llvm,c11}/json`.

**Checking a task.** These four run at the same time, and a task is finished when all pass:

```bash
go vet ./...
go test ./internal/... ./cmd/... ./compiler/...
go test -skip '^TestStandardLibraryInlineSuites$' ./tests
go test -run '^TestStandardLibraryInlineSuites$' ./tests      # only json may fail
```

New programs that must not touch freed memory also run under AddressSanitizer with leak checking on both backends.

## Review focus

What the design implies but doesn't spell out, most likely to hurt first. Each has a test in the task named.

1. A loan inside a loop body, `for(...): { println(d.owner().name); d.touch() }`: it must end with the statement on every turn, and not be carried to the next one (task 4).
2. A reference inside another type: `Ref[T]` in a tuple, an optional, a map value or an enum payload still gives access to its value, and is still stopped from escaping (task 2).
3. Two generic instances: the by-field rule must treat `Box[int].items` and `Box[string].items` as different fields, and a field of a type parameter as whatever it is in each instance (task 3).
4. A `panic` or an early return while a loan or a taken `&x` is live: no double free and no leak (tasks 4 and 6).
5. A closure that changes a field through a captured reference, called while the caller loops over that field (task 3).

## Files

| File | Responsibility |
|---|---|
| `internal/types/pointer.go` (new) | `PointerElem(t) (Type, bool)`: what a pointer type points at |
| `internal/sema/pointer.go` (new) | the `Pointer` hook: recognising it, coercions to `T` and `&T`, who may call `target` |
| `internal/sema/field_rule.go` (new) | the by-field rule: what each function changes, what is being read, the final check |
| `internal/sema/loans.go` (new) | lending results, `let scoped`, when a loan ends |
| `internal/sema/scoped_from.go` (new) | `scoped(a, b)` on results and `scoped(x)` on parameters and fields |
| `internal/sema/raw_names.go` (new) | which files see the `std/raw` names |
| `std/raw/*.ll` (new) | section 10 |
| `std/core/ref.ll` (new) | `Pointer[T]`, `Ref[T]`, `PlaceIndexable[K, T]` |
| `std/core/slice_ref.ll` (renamed from `mut_view.ll`) | `SliceRef[T]` |
| `tests/{pointer_hook,field_rule,loans,raw,outside_arena,take_ref,pool_in_place,sibling_scope}_test.go` (new) | end-to-end tests of tasks 1 to 8 |
| `benchmarks/lowlight/arena.ll` (new) | builds and walks a large tree |

## Task 0: prototypes

Throwaway code, on branches named `proto/...` that are deleted afterwards. Each ends with an answer in ptm, and the design's fallback applies if the answer is no.

- [x] **0a, arena in a cell.** Add `benchmarks/lowlight/arena.ll`: a binary tree of depth 20 built with one `alloc` per node, walked ten times, printing a checksum. Move `Arena`'s fields behind a `RawCell`, with `alloc` taking a read-only `self`. Compare `--release` builds, best of ten runs each, alternating. Pass: at most 5% slower.
- [x] **0b, by-field rule.** Implement section 7 on today's `ref[T]` as a report-only pass. Run it on std, `examples/` and the test programs, and on the five programs in LOW-715. Pass: the five are reported and nothing else is. Anything else that is reported goes to the author.
- [x] **0c, loans that end early.** `scoped User` results on both backends, with the example from section 6 under AddressSanitizer. Pass: it behaves as its comments say, without a leak or a double free.
- [x] **0d, the hook.** `Ref[T]` as a std struct with a `target` method. Compare the optimised LLVM code of a tree walk with today's. Pass: the same instructions in the walk's loop.

## Task 1: `std/raw`

**Produces:** the names in section 10's table, visible after `import "std/raw"`. `raw.Ptr[T]` is `*types.Ptr`, printed as `raw.Ptr[T]`.

- [x] **1a.** The loader compiles `std/raw` and `std/core` as one unit. `core` and `raw` files see each other's names unqualified. Everyone else sees the raw names only through the import. Tests: using `raw.alloc` without the import is an error that suggests it; a user type called `Ptr` or `Lock` doesn't clash.
- [x] **1b.** `Ptr[T]` methods `add`, `cast[U]`, `addr`, `is_null`, `read`, `write`, and the functions of `ptr.ll`, `memory.ll`, `atomic.ll` and `c.ll`. The compiler's old built-in names go away.
- [x] **1c.** `*p = v` and `p[i] = v` both destroy the old value (LOW-746). Test: a type whose `drop` prints, for all three spellings, on both backends. Check every `*p = v` in std, and use `p.write(v)` where the slot is empty.
- [x] **1d.** `Cell`, `Buffer`, `Lock`, `Condvar`, `ThreadLocal`, `Parker`, `WaitList` in `std/raw`. Move std, examples and tests over.
- [x] **1e.** The nine public functions of section 10 that change. Test: a scan of std's public signatures finds a raw pointer only in `std/raw` and in the hooks `acquire`, `acquire_shared` and `target`.
- [x] **1f.** Specification section 10, language server lists, editor grammars.

## Task 2: `Ref[T]` in std

**Consumes:** `raw.Ptr[T]`. **Produces:** `types.PointerElem`, `@unsafe_guarantee(Pointer)`, `Ref[T]`, `raw.ref_at(p) Ref[T]`.

- [x] **2a.** The hook, with section 3.1's table: one accepted test per row, one rejected test per error, for `Ref` and for a user-written pointer type with an extra method. A call to `target` from another package is an error.
- [x] **2b.** `ref[T]` becomes `Ref[T]` in std, examples and tests. References are hashable. `types.Ref` can no longer be written in source.
- [x] **2c.** Passing references through functions without a word (section 5, last row): `leaf` and `Node.up` compile, `up` doesn't lock the node, and returning a borrow of `self` without `scoped` is an error. `types.ContainsArenaRef` goes away.
- [x] **2d.** LOW-749: list, map, `Cell` and `Mutex` of values that hold a `Ref` can be changed in place, and a reference still can't escape through any of them.
- [x] **2e.** Specification section 7.6, language server, editor grammars.

## Task 3: the by-field rule

**Consumes:** `types.PointerElem`. **Produces:** `(a *Analyzer) checkFieldRule()`, run after every body is checked.

- [x] **3a.** What each function changes: `changes map[fieldKey]cause` per `*FuncInstance`, where `fieldKey{owner types.Type, field string}` and `field == ""` is the whole value. Fixed point over direct calls, interface methods and closure calls.
- [x] **3b.** What is being read: `for`, `if … as`, `match`, `&` and read-only arguments, slices, scoped results. Each is recorded with its span and the calls and changes that happen inside it.
- [x] **3c.** The report names both places: what reads the field, and what changes it, with the chain of calls if it is deeper than one.
- [x] **3d.** Tests: the programs of LOW-715, each row of section 7's table, each numbered point of 7.1, both ways around it in 7.2.
- [x] **3e.** Specification section 7.4 and 7.6.

## Task 4: loans

- [x] **4a.** `scoped(a, b) T` results in the grammar, formatter and checker. `scoped(` is a source list when a type follows the closing parenthesis, and otherwise starts a tuple type.
- [x] **4b.** A lending function may return what section 6.3 lists; anything it owns is an error. The value is passed back as a bitwise copy that the caller never destroys, as for a read-only parameter.
- [x] **4c.** `let scoped`, required and only allowed for a loan or a place. Tests for every item in 6.1, both lists, and the messages of 6.5.
- [x] **4d.** When a loan ends: one test per row of section 5's table, and review focus 1 and 4.
- [x] **4e.** `Lazy.get`, `OnceCell`, `process.Kept[T]`. `view[T]`, `view_from_ptr` and `@lang("keep")` go away.
- [x] **4f.** Specification sections 7.3 and 7.6, formatter, language server, grammars.

## Task 5: no more `pin`

- [x] **5a.** A `scoped own cl()` parameter of a method is kept by its receiver, and `scoped(x) own cl()` by the parameter `x`.
- [x] **5b.** `Arena`, `Scope` and `TryScope` take `self`, with their state in a `raw.Cell`. `Arena` loses `@lang("arena")`, and every `IsArena` and `isArenaRef` check goes away.
- [x] **5c.** `pin` leaves the grammar, checker, formatter, language server and editors. Writing it gives an error that says what to use.
- [x] **5d.** Tests: the programs of LOW-743 are rejected; the arena of section 8.2 lives in `tests/` and passes `Arena`'s tests.

## Task 6: `&x` in a variable, and `SliceRef`

- [x] **6a.** `&place` as an expression of type `Ref[T]`, with the six points of section 3.2, one accepted and one rejected test each.
- [x] **6b.** `MutView` becomes `SliceRef`. `&xs[a..b]`, slicing a `SliceRef`, `copy_from`.
- [x] **6c.** `read_le`, `read_be`, `write_le`, `write_be` on byte slices. Tests: every integer and float width both ways round, out of bounds panics, `bool` is a compile error.

## Task 7: places in `Pool`, `Map` and `BTreeMap`

- [x] **7a.** `PlaceIndexable[K, T]`: `x[k]` is a place when its type has it. Reading uses `must_at`, changing uses `must_ref`.
- [x] **7b.** `Pool.at`, `must_at`, `ref`, `must_ref`, and the same four on `Map` and `BTreeMap`. `m[k]` still copies.

## Task 8: fields scoped to a sibling

- [x] **8a.** `field: scoped(other) T` in a struct, `@unsafe_guarantee(Stable)`, and the four rules of section 8.3. Test: `Stack[T]`, written without `unsafe`, under AddressSanitizer. Dropped if it can't be made sound; the design allows that.

## Task 9: words

- [x] **9a.** The specification, `IMPLEMENTATION.md`, the website and every error message use the words of section 2. A test scans the compiler's messages and the specification for the removed ones.
- [x] **9b.** VS Code, Neovim and JetBrains highlight `let scoped`, `scoped(a, b)`, `Ref` and `raw.Ptr`, and no longer `pin`, `view` and `ref`.
- [x] **9c.** Benchmarks before and after, and section 13's list checked line by line.
