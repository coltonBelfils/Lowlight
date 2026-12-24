# Pre-merge audit: `references` branch

**Date:** 2026-12-23
**Branch:** `references` @ `9570a9b` vs `main` @ `5d8736f` (29 commits, 261 files, +24,710 / −7,392 lines)
**ptm:** epic `LOW-741`, audit task `LOW-803`, merge decision `LOW-799`
**Spec:** [references.md](references.md) and [references-plan.md](references-plan.md)

## Verdict

The design and overall architecture are strong and represent a substantial improvement over `main`. Moving `Ref[T]` to a normal `std/core` type via the `Pointer[T]` hook, isolating raw pointers in `std/raw`, replacing `view[T]` with signature-driven loans (`scoped T` and `let scoped`), removing `pin`, enforcing the by-field rule, and adding inter-arena link and `drop`-order checks in `internal/sema/links.go` plus sibling-scoped fields in `internal/sema/sibling_fields.go` all fit together cleanly and close `LOW-715`, `LOW-743`, and `LOW-749`.

**However, the branch is not ready to merge into `main` as-is.** Adversarial auditing uncovered **10 newly introduced soundness and memory-safety issues (`S1`–`S10`)** — most reproduced live on 100% safe Lowlight code under AddressSanitizer (`heap-use-after-free`, `attempting double-free`, or `malloc` heap corruption) — along with **19 functional, codegen, comptime, stdlib, and tooling bugs (`B1`–`B19`)** and the 10 unreviewed design choices in [references.md §15](references.md#15-choices-to-check).

Every soundness hole found is localized and straightforward to fix; none indicates a fatal flaw in the design.

---

## Status after the fixes

Everything in sections 1 to 3 is fixed on this branch, with a test for every change in behaviour (tasks under `LOW-805`, which also has the bugs found on the way). One of those was that destructors that run at exit could use a top-level value that is already gone, on `main` too: such a value is now destroyed later (`LOW-854`, as decided in `LOW-855`). The checklist in section 7 names the commits. `P1` to `P3` from section 4 are fixed too. For `P2`, the author chose to refuse the send (`LOW-857`, `LOW-833`).

Some findings turned out differently than described:

- **B9:** the missing NUL byte was a bug. Memory that is still allocated when a panic ends the process isn't, since a panic never runs destructors.
- **B13:** signature help for a method of the value behind a `Ref` (`r.grow(`) worked. It was missing for the pointer type's own methods (`r.eq(`) and behind an optional reference (`o?.grow(`).
- **B19:** the debugger already refused to change a `SliceRef` or a `raw.Ptr`. It couldn't change a `bool` at all.
- **Section 3, `arena.ll`:** doubling a chunk's size can't overflow in practice, because allocating 2^62 bytes fails first. Values that a destructor puts in the arena were leaked, though.
- **P2:** `raw.Cell` is `Sendable` now, so the example needs a type with a `raw.Ptr` instead. The problem is the same.

Checked at `20b473b`, with the same parts as `make ci`:

| Check | Result |
|---|---|
| `go vet ./...` | pass |
| `go test ./internal/... ./cmd/...` | pass |
| `go test -race ./internal/lsp` | pass |
| `go test ./tests` (both backends, sanitizers, leak checks) | pass, except `json` and one timeout, see below |
| std suites on LLVM and C11 | pass, except `json` |
| examples, strict website build | pass |

`std/json` is known to fail and belongs to the author. `TestDebugCommandPanics/stack_overflow` ran into its limit of 2 minutes, because the parts ran side by side on a busy machine. Alone it passes in 5 seconds. It behaves the same on `main`: 5 seconds idle, 20 under load.

The rest of this document describes the branch as it was at `9570a9b`.

---

## Verification Summary

All commands below were run on `.worktrees/references` at `9570a9b`:

| Check | Result | Notes |
|---|---|---|
| `go vet ./...` | **PASS** | Clean |
| `go test ./internal/... ./cmd/... ./compiler/...` | **PASS** | All packages green (`./compiler/...` matched no Go packages) |
| `go test -race ./internal/lsp` | **PASS** | Clean (315.7s) |
| `go test -skip '^TestStandardLibraryInlineSuites$' ./tests` | **PASS** | Dual-backend (LLVM + C11), ASan/UBSan + `LOWLIGHT_CHECK_LEAKS=1` (336.6s) |
| `go test -run '^TestStandardLibraryInlineSuites$' ./tests` | **EXPECTED FAIL** | Only the known author-owned `json` suite (`std/json/json.ll`) failed |

### Repository Hygiene

- **Author-owned files:** Zero edits to `std/json/` or the hand-written `std/collections/` stubs (`deque.ll` and `btree_map.ll` are agent-written and were updated; see §5). Zero edits to `docs/`.
- **`gofmt`:** Zero newly introduced formatting drift. The 10 touched `.go` files flagged by `gofmt` were already unformatted on `main` (`internal/codegen/llvmgen_runtime.go`, `internal/diag/diag.go`, `internal/driver/driver.go`, `internal/ir/ir.go`, `internal/sema/comptime.go`, `internal/sema/comptime_test.go`, `internal/sema/concurrency_lock_when_test.go`, `internal/sema/program.go`, `internal/sema/types_pass.go`, `tests/comptime_parity_test.go`).
- **Compiler name checks (`references.md` §13):** Zero hardcoded checks for the names `Arena` or `Ref` in `internal/sema`, `internal/ir`, `internal/codegen`, `internal/types`, or `internal/parser`. (`SliceRef` uses `@lang("slice_ref")`, plus one string-name check noted in §3.)

---

## 1. Merge Blockers: Newly Introduced Soundness & Memory-Safety Bugs (`S1`–`S10`)

Every item marked **[ASan-verified]** or **[Repro-verified]** passed `lowlight check` on the `references` branch compiler with no `unsafe` (except where noted in `S10`) and crashed, corrupted memory, failed C11 compilation, or violated a safety boundary.

### S1. `*r` on a safe `Ref[T]` is treated as an untracked raw pointer (`sym: nil`), allowing dangling loans

- **Severity:** Critical
- **Verification:** `[ASan-verified: heap-use-after-free on LLVM & C11]`
- **Locations:** `internal/sema/loans.go:314-318`
- **Root cause:** In `ownLenders`, every `*e` unary dereference returns `[]lender{{place: e}}` with `sym: nil`, assuming it is a `raw.Ptr`. Because `notSource` and `addToLoanVar` treat `sym == nil` as always valid (as if it came from unmanaged `unsafe` memory), dereferencing a safe `Ref[T]` loses the link to its local variable or arena.
- **Reproducers (all pass `lowlight check` and trigger ASan `heap-use-after-free`):**

  ```lowlight
  // 1. Returning lent *r from a local variable in a lending method
  define S struct [ x: int, ]
  bind S.bad = fn(self) scoped string: {
  	let local = "hello" + " world long heap string from local"
  	let r = &local
  	*r
  }
  bind main = fn(): {
  	let s = S[x: 1]
  	println(s.bad())
  }
  ```

  ```lowlight
  // 2. `let scoped` borrowing *r from a local destroyed inside an inner block
  bind main = fn(): {
  	let scoped s = {
  		let local = "hello" + " world long heap string from inner block"
  		let r = &local
  		*r
  	}
  	println(s)
  }
  ```

  ```lowlight
  // 3. Returning lent (*n).s from a local Arena in a lending method
  define Node struct [ s: string, ]
  define S struct [ x: int, ]
  bind S.bad = fn(self) scoped string: {
  	let a = Arena.new()
  	let n = a.alloc(Node[s: "hello" + " world long heap string in local arena"])
  	(*n).s
  }
  bind main = fn(): {
  	let s = S[x: 1]
  	println(s.bad())
  }
  ```

  *(Note: `let scoped s = *(&n.s)` followed by `a.reset()` was already rejected by the borrow checker's `.alloc()` lend, so the gap is specifically `sym: nil` allowing `*r` to outlive locals and local arenas.)*
- **Fix:** In `ownLenders`, return `[]lender{{place: e}}` with `sym: nil` only when `v.Operand` has raw pointer type `*types.Ptr`. For any safe `Pointer` type, delegate to the operand's lenders (preserving the underlying variable/arena source).
- **Regression tests:** Add compile-fail tests for all three forms above (and for a user-defined `Pointer` type) in `internal/sema/loans_test.go`.

### S2. Unwrapping a lent `result` with expression-level `??` double-frees the failure payload

- **Severity:** Critical
- **Verification:** `[ASan-verified: attempting double-free]`
- **Locations:** `internal/sema/loans.go:592-605`, `internal/sema/check_stmt_expr.go:10654-10682`, `internal/ir/lower_ops.go:3072-3100`
- **Root cause:** `markLent` marks both sides of `??` as lent (`lentVar` / `lentResult`). In `checkResultFallback` (`check_stmt_expr.go:10675`), `fc.consumeValue(b.Left, lty, false)` sees `fc.lentExprs[b.Left] != notLent` and accepts `b.Left` without moving or rejecting it (unlike `checkLoanVar`'s statement-level `?? <unwind>`, which only allows `*types.Optional`). In IR lowering (`lowerResultFallback`, `lower_ops.go:3077-3090`), `fl.lowerExprOwned(b.Left, en)` sees `inf.Lent` and copies `b.Left`'s bits into `resultSlot` without moving/zeroing the owner, then line 3090 unconditionally emits `InstrDrop` on `resultSlot` in the failure branch:

  ```go
  // internal/ir/lower_ops.go:3088-3090
  // Else: drop the failure, then evaluate the fallback.
  fl.pushInstrBuf()
  fl.emit(&InstrDrop{Var: resultSlot, VarName: resultSlot.CName, Type: en, MovedFlag: resultSlot.MovedFlag})
  ```

  This also contradicts [references.md §17](references.md#17-as-built) (*"Result types can be lent, but not unwrapped while they are"*).
- **Reproducer (passes `lowlight check`, ASan `attempting double-free` in `ll_drop__ll_e_MyRes` -> `ll_drop__ll_s_Box`):**

  ```lowlight
  define MyRes result [
  	value: string,
  	err: string,
  ]
  define Box struct [
  	r!: MyRes,
  	fallback: string,
  ]
  bind main = fn(): {
  	let b = Box[r!: MyRes.err("boom" + " long heap error string!"), fallback: "ok" + " fallback"]
  	let scoped s = b.r! ?? b.fallback
  	println(s)
  }
  ```

  *(Same bug applies to `let scoped x = box.get_res() ?? box.fallback` and `fn(self) scoped string: self.res! ?? self.fallback`.)*
- **Fix:** Reject unwrapping a lent `result` with expression-level `??` in `checkResultFallback` (or in `markLent` for `result`-typed `b.Left`), matching statement-level `?? <unwind>` and §17.
- **Regression tests:** Add compile-fail tests covering `let scoped` from a field result, a lending call returning a result, and a lending function body returning `self.res! ?? self.fallback`.

### S3. Loan coercion bugs: invalid C11/LLVM IR for `let scoped p: Interface`, plus boxed `?T` / interface heap leaks

- **Severity:** Critical (broken codegen + leaks in safe code)
- **Verification:** `S3a` `[Repro-verified: C11 compile error]`; `S3b`–`S3d` `[Code-inspection verified]`
- **Locations:**
  - **S3a:** `internal/sema/loans.go:451,461-463,473`, `internal/ir/lower_expr.go:394-506`
  - **S3b:** `internal/ir/lower_expr.go:69,354-377`
  - **S3c:** `internal/ir/loans.go:47`, `internal/ir/lower.go:1018-1033`
  - **S3d:** `internal/ir/lower_calls.go:318-329`
- **Reproducer for S3a (passes `lowlight check`, fails C11 compilation with incompatible type `ll_s_User` -> `ll_iface_Printable`):**

  ```lowlight
  define User struct [ name: string, ]
  bind User.to_string = fn(self) string: self.name.copy()
  define Holder struct [ owner: User, ]
  bind main = fn(): {
  	let h = Holder[owner: User[name: "Ada".copy()]]
  	let scoped p: Printable = h.owner
  	println(p.to_string())
  }
  ```

- **Root causes:**
  - **S3a:** `checkLoanVar` (`loans.go:473`) calls `fc.markViewIfApplicable(value, valTy)` passing `valTy` (`User`) instead of `ty` (`Printable`), so `BorrowAsView` is never set. `lowerLoanVar` calls `lowerExprRead`, which only handles `inf.BoxInterface` inside `if inf.BorrowAsView` (`lower_expr.go:394`), emitting a raw `User` assignment to a `Printable` local.
  - **S3b:** `lowerExprOwned` only short-circuits to `lowerExprRead` when `inf.Lent && !hasResults(...)` (`lower_expr.go:69`). When a lent `BlockExpr`/`IfExpr`/`MatchExpr`/`??` (`hasResults == true`) yields a `T` that wraps into a boxed `?T` (e.g. `let scoped x?: ?Node = if(cond): { h.a } else: none`, `match(c): when true: { h.a } default: none`, or `func <- { self.a }` in a `scoped ?Node` function), `applyOwnedCoercions` calls `fl.wrapInOptionalExpr(valExpr, optTy)` (`lower_expr.go:370,375`), heap-allocating a `Node*` box instead of calling `fl.wrapLent` (`Borrowed: true`). Neither `let scoped` nor `returnSlot` frees it -> heap leak on both LLVM and C11. *(Note: the simple `if(cond): { h.a } else: none` repro passed ASan without tripping a leak exit in the C harness because `LOWLIGHT_CHECK_LEAKS` only runs with the compiler's leak runtime; codegen inspection confirmed the unfreed allocation path.)*
  - **S3c:** `lowerLoanVar` with `FallbackUnwind` (`internal/ir/loans.go:47`) calls `fl.coerceUnpackedElem(...)` (`internal/ir/lower.go:1018-1033`), which calls `wrapInOptionalExpr` / `boxConcreteIntoInterface` (`Owned: true`) for boxed `?Node` or `Interface` targets (`let scoped x?: ?Node = h.find_node() ?? func <-`), leaking the heap box because `loc` is not in `ownedLocals`.
  - **S3d:** Unlike `lowerDirectFuncCall:180` and `lowerInterfaceMethodCall:486` (which call `fl.optChainResult`), `lowerClosureValueCall` (`internal/ir/lower_calls.go:320-325`) still calls `fl.wrapInOptionalExpr(callExpr, resOpt)` directly. When `calleeTy.Loan` is true and `calleeTy.Ret` is a boxed recursive struct (`opt_holder?.get_node(box)`), the heap box allocated by `wrapInOptionalExpr` leaks.
- **Fix:** Pass `ty` (not `valTy`) to `markViewIfApplicable` in `checkLoanVar`; route lent boxed-optional and interface coercions in `applyOwnedCoercions`, `lowerLoanVar` (`FallbackUnwind`), and `lowerClosureValueCall` through non-owning `wrapLent` / `optChainResult` (or borrow-flag interface boxing) consistently.
- **Regression tests:** E2E tests on both backends with `LOWLIGHT_CHECK_LEAKS=1` for `let scoped p: Printable = h.owner`, lent `if`/`match`/block producing boxed `?Node`, `let scoped` with `FallbackUnwind` into boxed `?Node`/`Printable`, and optional-chained lending closure calls.

### S4. By-field rule misses `drop` effects from literal temporaries, callee `own` parameters, and closures owning `Drop` values

- **Severity:** Critical
- **Verification:** `[ASan-verified: 3× heap-use-after-free on LLVM & C11]`
- **Locations:**
  - `internal/sema/field_rule.go:570-590` (literal temporaries)
  - `internal/sema/field_rule.go:193-204` (`own` parameters)
  - `internal/sema/field_places.go:269-313` (`holdsByValue` missing `*types.Func`)
- **Root causes:**
  1. **S4a (literal temporaries):** `StructLit`, `VecLit`, `ArrayLit`, `TupleLit`, `MapLit`, and `SetLit` emit no `drops` event when constructed and discarded (or dropped as temporaries).
  2. **S4b (`own` parameters):** `walkFunc` emits no `drops` event for `own` parameters destroyed when a callee returns.
  3. **S4c (closures owning `Drop` values):** `holdsByValue` has no `*types.Func` case, so `droppers(cl())` ignores resources captured by value inside a closure environment.
- **Reproducers (all 3 pass `lowlight check` and trigger ASan `heap-use-after-free` in `ll_print_str`):**

  ```lowlight
  // S4a: StructLit temporary dropped inside loop
  define Node struct [ kids: [string], ]
  define Bomb struct [ r: Ref[Node], ]
  bind Bomb.drop = fn(&self): { self.r.kids.clear() }
  bind main = fn(): {
  	let a = Arena.new()
  	let n = a.alloc(Node[kids: ["hello" + " world long heap string"]])
  	for(k in n.kids): {
  		Bomb[r: n]
  		println(k)
  	}
  }
  ```

  ```lowlight
  // S4b: callee `own` parameter dropped on return
  define Node struct [ kids: [string], ]
  define Bomb struct [ r: Ref[Node], ]
  bind Bomb.drop = fn(&self): { self.r.kids.clear() }
  bind consume = fn(x: own Bomb): {}
  bind main = fn(): {
  	let a = Arena.new()
  	let n = a.alloc(Node[kids: ["hello" + " world long heap string"]])
  	let b = Bomb[r: n]
  	let flag = true
  	for(k in n.kids): {
  		if(flag): {
  			consume(own b)
  			println(k)
  			for <-
  		}
  	}
  }
  ```

  ```lowlight
  // S4c: closure capturing Bomb dropped via `own cl()`
  define Node struct [ kids: [string], ]
  define Bomb struct [ r: Ref[Node], ]
  bind Bomb.drop = fn(&self): { self.r.kids.clear() }
  bind main = fn(): {
  	let a = Arena.new()
  	let n = a.alloc(Node[kids: ["hello" + " world long heap string"]])
  	let b = Bomb[r: n]
  	let f: cl() = cl(): { let _ = b.r }
  	let drop_cl = fn(g: own cl()): {}
  	for(k in n.kids): {
  		drop_cl(own f)
  		println(k)
  		for <-
  	}
  }
  ```

- **Fix:** Emit `drops` events for non-plain literal expressions (when not moved into a longer-lived binding, or conservatively at creation like `VarStmt` does), emit `drops` events for non-plain `own` parameters in `walkFunc`, and teach `holdsByValue` (and `droppers`) about `*types.Func` closure captures.
- **Regression tests:** Add all three cases (plus `VecLit`/`TupleLit`/`MapLit` temporary variants) to `internal/sema/field_rule_test.go`.

### S5. By-field rule `match` does not hold scrutinees while evaluating subsequent scrutinees or pattern expressions

- **Severity:** Critical
- **Verification:** `[ASan-verified: 2× heap-use-after-free]`
- **Locations:** `internal/sema/field_rule.go:849-875`
- **Root cause:** `fieldWalker.match` walks all scrutinees without holding earlier scrutinees while later scrutinees run, and then walks pattern expressions (`ExprPattern`, `ContainsPattern`, `MethodPattern`) without holding the scrutinees being matched against. Lowering takes `_ll_scrutp = &n.xs[0]` before evaluating later scrutinees or patterns, then reads freed memory in `ll_m_string_eq`.
- **Reproducers (both pass `lowlight check` and trigger ASan `heap-use-after-free` in `ll_m_string_eq`):**

  ```lowlight
  // S5a: pattern expression clears m.xs while matching n.xs[0]
  define Node struct [ xs: [string], ]
  bind main = fn(): {
  	let a = Arena.new()
  	let n = a.alloc(Node[xs: ["hello" + " world long heap string"]])
  	let m = n
  	match(n.xs[0]):
  		when { m.xs.clear(); "nope" }: println("matched 1")
  		when "hello world long heap string": println("matched 2")
  		default: println("default")
  }
  ```

  ```lowlight
  // S5b: second scrutinee clears m.xs while first scrutinee n.xs[0] is held
  define Node struct [ xs: [string], ]
  bind wipe = fn(r: Ref[Node]) int: { r.xs.clear(); 1 }
  bind main = fn(): {
  	let a = Arena.new()
  	let n = a.alloc(Node[xs: ["hello" + " world long heap string"]])
  	let m = n
  	match(n.xs[0], wipe(m)):
  		when "hello world long heap string", 1: println("matched!")
  		default: println("default")
  }
  ```

- **Fix:** Hold each non-plain (or indexed/unstable) scrutinee place across subsequent scrutinees and across all pattern evaluations in `fieldWalker.match` (and ensure `when in` / `ExprPattern` blocks see those holds).
- **Regression tests:** Add both reproducers plus a `when in` `ContainsPattern` variant to `internal/sema/field_rule_test.go`.

### S6. `IndexExpr` fails to hold `v.Base` in `placeParts`, causing write-after-free heap corruption in `m.xs[grow(n)] = 999`

- **Severity:** Critical
- **Verification:** `[Repro-verified: SIGABRT malloc heap corruption on both LLVM & C11]`
- **Locations:** `internal/sema/field_rule.go:473-478`
- **Root cause:** In `placeParts` for `*ast.IndexExpr`, `v.Base` is only held when `p.upToUnstable()` returns `part == true`. For `m.xs` (`steps: ["xs"]`, no intermediate `[]`, `?`, or `*`), `upToUnstable()` returns `false`, so `m.xs` is **not** held while `v.Index` (`grow(n)`) runs. On both LLVM and C11, lowering loads `m.xs.data` before running `grow(n)` (which reallocates and frees the backing buffer), and writes `999` into freed heap metadata.
- **Reproducer (passes `lowlight check`, aborts with `malloc: Heap corruption detected, free list is damaged ... *** Incorrect guard value: 999` on both LLVM and C11):**

  ```lowlight
  define Node struct [ xs: [int], ]
  bind grow = fn(r: Ref[Node]) int: {
  	for(i in 0..64): r.xs.push(i)
  	0
  }
  bind main = fn(): {
  	let a = Arena.new()
  	let n = a.alloc(Node[xs: [10]])
  	let m = n
  	m.xs[grow(n)] = 999
  	println("after assign: ${m.xs[0]}")
  	m.xs[grow(n)] += 1
  	println("after +=: ${m.xs[0]}")
  	println("read: ${m.xs[grow(n)]}")
  }
  ```

- **Fix:** In `placeParts` for `*ast.IndexExpr`, hold `p` itself (or its shell when `v.Base` is a list/slice) across `v.Index` regardless of whether `upToUnstable()` shortened the path, and verify lowering evaluates `v.Index` before caching `data` for `=`, `op=`, and reads.
- **Regression tests:** Add `m.xs[grow(n)] = 999`, `m.xs[grow(n)] += 1`, and `m.xs[grow(n)]` read cases to `internal/sema/field_rule_test.go` and an accepted variant to `tests/by_field_test.go`.

### S7. Scoped closure mutating captured `&Param` while reading an aliased `Param` bypasses `clash`

- **Severity:** Critical
- **Verification:** `[ASan-verified: heap-use-after-free on LLVM & C11]`
- **Locations:** `internal/sema/field_rule.go:1538-1542,1572-1579,1598`
- **Root cause:** When a scoped closure captures an outer `&Node` parameter `x` and accepts a `y: Node` parameter passed from an aliased `r: Ref[Node]`:
  - Inside the closure, both `x` and `y` have `baseParam`, so `clash(baseParam, baseParam)` returns `false` (assuming the caller prevents aliasing two parameters).
  - `f.uses` only flags conflicts when `e.place.base == baseRef`.
  - At the call site `run(cl(y: Node): { ... }, r)`, line 1598 skips the conflict (`e.arg < 0 && isWhole(arg.place) && sameType(arg.place.root(), e.place.root())`), assuming the callee checked it internally.
- **Reproducer (passes `lowlight check`, ASan `heap-use-after-free` in `ll_print_str` inside `ll_lambda_5`):**

  ```lowlight
  define Node struct [ kids: [string], ]
  bind run = fn(f: scoped cl(Node), r: Ref[Node]): f(r)
  bind bad = fn(x: &Node, r: Ref[Node]): {
  	run(cl(y: Node): {
  		(&x).kids.clear()
  		println(y.kids[0])
  	}, r)
  }
  bind main = fn(): {
  	let a = Arena.new()
  	let n = a.alloc(Node[kids: ["hello" + " world long heap string"]])
  	let m = n
  	bad(&n, m)
  }
  ```

- **Fix:** In `clash` (or in `callConflicts` for closure arguments), do not treat a closure's captured outer parameter as guaranteed disjoint from the closure's own parameter when the closure is called through a reference or indirect helper, and do not skip `e.arg < 0` in line 1598 for changes made by a passed closure (`e.lit`).
- **Regression tests:** Add the reproducer (plus a direct `c(r)` variant and a method variant) to `internal/sema/field_rule_test.go`.

### S8. `hasPointerTypes()` skips `Distinct` pointer types, bypassing both `checkFieldRule()` and `checkLinks()`

- **Severity:** Critical
- **Verification:** `[ASan-verified: heap-use-after-free]`
- **Locations:** `internal/sema/pointer.go:48-60` (compare line 87)
- **Root cause:** `pointerType()` supports `*types.Struct`, `*types.Enum`, and `*types.Distinct`, but `hasPointerTypes()` only iterates `a.Prog.Structs` and `a.Prog.Enums`. Any program using `@unsafe_guarantee(Pointer)` on a `distinct` type (without also instantiating `Ref[T]`) skips both `checkFieldRule()` and `checkLinks()` completely.
- **Reproducer (passes `lowlight check`, ASan `heap-use-after-free` in `ll_print_str`):**

  ```lowlight
  import "std/raw"
  define Node struct [ kids: [string], ]
  define RawBox struct [ p: raw.Ptr[Node], ]
  @unsafe_guarantee(Pointer)
  define MyPtr RawBox
  bind MyPtr.target = fn(self) raw.Ptr[Node]: RawBox(self).p
  bind main = fn(): {
  	let node = Node[kids: ["hello" + " world long heap string"]]
  	let p = MyPtr(RawBox[p: unsafe raw.addr_of(node)])
  	let q = p
  	for(k in p.kids): {
  		q.kids.clear()
  		println(k)
  	}
  }
  ```

- **Fix:** Also loop over `a.Prog.Distincts` in `hasPointerTypes()`.
- **Regression tests:** Add the reproducer to `internal/sema/pointer_test.go` (without `Ref[T]` in the program).

### S9. `Pointer[T].target()` can be called from safe code via interface dispatch

- **Severity:** Critical (breaks `Pointer[T]` encapsulation and [references.md §3.1](references.md#31-the-hook))
- **Verification:** `[Repro-verified on LLVM & C11]`
- **Locations:** `internal/sema/check_calls.go:1535` (compare `checkTargetUse` on direct calls at line 39)
- **Root cause:** Interface method call checking blocks `Lockable` hooks via `fc.a.isLockInterface(ifc) && !fc.inLockHook`, but does **not** check `fc.a.isPointerInterface(ifc)`. Any safe function in any package can accept `Pointer[T]` (or `[T, P: Pointer[T]]`) and call `.target()` to obtain a `raw.Ptr[T]` from a `Ref[T]`.
- **Reproducer (passes `lowlight check` and prints `stole ptr val=42` on both LLVM and C11; `steal_boxed` itself needs no `unsafe`):**

  ```lowlight
  import "std/raw"
  bind steal_boxed = fn(p: Pointer[int]) raw.Ptr[int]: p.target()
  bind main = fn(): {
  	let x = 42
  	let r = &x
  	let p = steal_boxed(r)
  	println("stole ptr val=${unsafe *p}")
  }
  ```

- **Fix:** Reject calls to `target` when `fc.a.isPointerInterface(ifc)` in `check_calls.go:1535` (mirroring `isLockInterface`), and also verify generic interface bounds cannot bypass `checkTargetUse`.
- **Regression tests:** Add compile-fail tests for both `p: Pointer[int]` and generic `P: Pointer[T]` calling `p.target()` outside the pointer type's package in `internal/sema/pointer_test.go`.

### S10. Dangerous `std/raw/sync.ll` functions are callable without `unsafe`

- **Severity:** Critical
- **Verification:** `[Code-inspection verified]`
- **Locations:** `internal/sema/check_raw.go:45-49`, `std/raw/sync.ll:35,38,40,145,149,199`
- **Root cause:** `takesRawPtr` only requires `unsafe` for Lowlight-written `std/raw` functions that have a `*types.Ptr` parameter:

  ```go
  // internal/sema/check_raw.go:45-49
  func (a *Analyzer) takesRawPtr(fi *FuncInstance) bool {
  	return fi.Intrinsic == "" && a.inRaw(fi.Mod) && slices.ContainsFunc(fi.Sig.Params, func(p types.FuncParam) bool {
  		_, ok := p.Type.(*types.Ptr)
  		return ok
  	})
  }
  ```

  This leaves safe code that writes `import "std/raw"` able to call without `unsafe`:
  1. `raw.drop_thread_locals()` (0 args): destroys every `ThreadLocal` value on the calling thread, causing a use-after-free if any library holds a `Ptr[T]` from its `ThreadLocal` across a callback into safe user code.
  2. `raw.Lock.unlock()` / `raw.Condvar.wait(unlocked_lock)` / dropping a locked `raw.Lock`: invokes `pthread_mutex_unlock` on an unlocked mutex or `pthread_mutex_destroy` on a locked mutex (POSIX undefined behavior; `ll_sync_check` only catches it if the OS returns an error on default mutexes, which glibc and macOS do not guarantee).
  3. Methods on `Buffer`, `Cell`, `Parker`, `WaitList`, and `ThreadLocal` also do not require `unsafe`, conflicting with `std/raw/ptr.ll:3-4`'s doc comment (though those cannot cause UB without dereferencing a `Ptr`).
- **Fix:** At minimum, require `unsafe` for `raw.drop_thread_locals`, `raw.Lock.lock`/`unlock`, and `raw.Condvar.wait`/`wait_timeout` (e.g., via an explicit `unsafe` gate in `check_raw.go`, or clarify `std/raw/ptr.ll:3-4` for the safe handle types and gate the UB-capable ones).
- **Regression tests:** Add compile-fail tests in `internal/sema/raw_test.go` verifying safe code cannot call `raw.drop_thread_locals()`, `raw.Lock.unlock()`, or `raw.Condvar.wait()`.

---

## 2. Functional, Codegen, Comptime, Stdlib & Tooling Bugs Introduced on This Branch (`B1`–`B19`)

### Compiler, IR & Comptime (`B1`–`B8`)

| ID | Verification | Location | Summary & Fix |
|---|---|---|---|
| **B1** | `[Repro-verified]` | `internal/sema/pointer.go:318-329` | **Generic `r.copy()` misresolution.** `methodIsOwn` checks whether `t` equals *any* substituted type arg in `fc.subst`, rather than whether the receiver came from a type parameter. In `bind test_gen[T] = fn(v: T, r: Ref[Box]) Box: { let _ = v; r.copy() }` called with `T = Ref[Box]`, `r.copy()` wrongly resolves to `Ref[Box]` instead of `Box` (failing with type mismatch: expected `Box`, got `Ref[Box]`). Track whether the receiver expression's pre-substitution type is a type param instead. |
| **B2** | `[Repro-verified]` (4a), `[Code-inspection verified]` (4b) | `internal/sema/comptime.go:4640-4655, 5018-5035, 8038-8066`, `internal/sema/comptime_pointer.go:21-24` | **Comptime `Pointer[T]` failures.** (a) Passing `r: Ref[int]` to `fn(x?: ?int)` aborts with `cannot access member "_at" on *types.Optional` because `evalExpr` calls `evalPointer` before `wrap`, `evalOwn(r)` wraps `Ref[int]` itself in `ctOpt`, and `evalPointer` returns before wrapping the dereferenced `int`. (b) Optional-chained mutation `opt_ref?.mut_method()` skips `followSteps` (`comptime.go:8050-8066`), and `evalPlace` (`comptime.go:4641`) still checks `inner.kind == ctPointer` (leftover from before `Ref` became `ctStruct`), breaking `opt_ref?.field.mut_method()`. |
| **B3** | `[Code-inspection verified]` | `internal/sema/comptime.go:6291, 6370-6381, 8099, 8116, 8169, 8189, 8217-8246` | **Comptime `let scoped` registers local for drop.** `evalVarStmt` ignores `vs.Scoped` and calls `s.registerDropLocal(sym, sl, sym.Type)` on `val.clone()`, so `let scoped` over a `const drop` struct runs the destructor twice (and can trigger `double free in raw.free` on simulated `raw.alloc` values). Related: `isCtLvalueExpr` (`8217-8246`) does not treat `inf.Loan` or `inf.through()` as non-owning places, so discarding or passing `dir.get_owner()` / `get_ref()` puts it into `tempDrops`. *(Note: a simple `List` repro exited 0 because `sharesLiveSlotAlloc` shielded the list buffer, so test with a custom `const drop` struct with non-heap fields.)* |
| **B4** | `[Code-inspection verified]` | `internal/ir/lower.go:1187-1244` vs `internal/sema/comptime.go:6491-6504` | **Compound assignment (`op=`) eval-order mismatch.** Comptime and `=` unconditionally evaluate RHS before LHS for all types, but `internal/ir/lower.go:1187` gates RHS-first on `valTy.IsPlain()`. For non-plain types (e.g. `string` `+=`), `xs[i] += f()` where `f` modifies `i` mutates `xs[0]` at runtime vs `xs[1]` at comptime. Always evaluate RHS first to match `=`, comptime, and `LOW-782`. |
| **B5** | `[Code-inspection verified]` | `internal/ir/lower_ops.go:2489-2503`, `internal/ir/lower_expr.go:609, 632`, `internal/ir/pointer.go:54`, `internal/ir/lower.go:719` | **Double evaluation of open-ended slices `[lo..]` on lending calls and `PlaceIndexable` indexes.** `isAddressable` returns `true` and `isFreshResourceRValue` returns `false` for `inf.Loan` and `inf.IndexPlace`, so `lowerSliceExpr` leaves `baseRef` as an unspilled `&ExprCall` and evaluates it twice — once for `.len` (when `sl.High == nil`) and once for `_slice` (e.g. `dir.get_items()[1..]`, `pool[next()][1..]`, or `(*get_raw_ptr_to_ref())[1..]`). Spill `baseRef` to a temporary pointer when the base is non-pure. |
| **B6** | `[Code-inspection verified]` | `internal/types/types.go:1029, 1062-1070, 1407-1412`, `internal/ir/ir.go:467` | **`Func.Mangled()` omits `f.Loan`.** `SameSignature` and `Equals` distinguish `f.Loan`, and `ABIRet()` changes the ABI return type for boxed `?T` (`T*` vs `+[bool, T]`), yet `Func.Mangled()` only encodes `f.From` (`scoped%x_`). Two signatures differing only in `Loan` can collide in `typeCollector.fnSeen`, `split.go` `usedTypes`, and C11 `typedef`s. |
| **B7** | `[Code-inspection verified]` | `internal/ir/lower.go:74` (compare `:444`) | **Missing `ABIRet()` type visit.** Line 74 calls `tc.visit(fi.Sig.Ret)` instead of `tc.visit(fi.Sig.ABIRet())`. An uncalled diverging lending function returning boxed `?Node` omits the `+[bool, Node]` tuple `typedef` in C11 and fails to compile. |
| **B8** | `[Code-inspection verified]` | `internal/ir/pointer.go:63-65, 79, 88`, `internal/sema/pointer.go:95-100`, `internal/ir/lower_calls.go:456`, `internal/parser/parser.go:1946`, `internal/sema/loans.go:475` | **Wrapper panics & `let scoped _`.** (a) `targetOf` panics if `@track_caller` is put on a `Pointer`'s `target` method (not rejected in sema). (b) `followPayload`, `payloadVal`, and `lowerInterfaceMethodCall:456` check `fl.info(e).Pointer` without `unwrapASTWrappers`, causing wrong deref on `(unsafe opt_ref)?.field` and a failed `*types.Interface` type-assertion panic on `(unsafe opt_ref)?.iface_method()`. (c) `let scoped _ = dir.get_owner()` declares a real symbol named `"_"` (rejecting a second one as redeclared), whereas `let _ = lent()` is rejected. |

### Standard Library (`B9`–`B12`)

| ID | Verification | Location | Summary & Fix |
|---|---|---|---|
| **B9** | `[Code-inspection verified]` | `std/thread/thread.ll:13-17`, `internal/codegen/runtime_h.go:520-521` | **`thread.spawn_named` passes non-NUL-terminated `raw.c_str(name)` to C `strlen`.** Passing a string slice (e.g. `s[0..3]`) reads past the slice end (unlike `std/fs`, `std/os`, `std/net`, `std/env`, which call `._nul_terminated()` or `.copy()`). Also leaks `arg`/`run` before panicking if `_thread_start` returns null. |
| **B10** | `[Code-inspection verified]` | `std/core/slice_ref.ll:182, 186`, `internal/ir/lower_calls.go:1062` | **`null.add(0)` on empty lists.** `&xs[0..0]` and `xs.split_at_mut(0)` on an empty list (`data == null`) evaluate `(T*)NULL + 0`, which is UB in C11 / UBSan `pointer-overflow`. Guard `lo == 0` / `mid == 0` like `std/core/list.ll:458` and `std/core/primitives.ll:1158`. |
| **B11** | `[Code-inspection verified]` | `std/raw/sync.ll:231-265` | **Re-entrant `ThreadLocal[T].get()` leaks duplicate nodes.** If `self._init()` calls `self.get()` on the same `ThreadLocal`, two `_Local` nodes are prepended with the same `_key`. `drop` breaks after removing only the first match, stranding the second (and leaking it on the main thread). |
| **B12** | `[Code-inspection verified]` | `std/process/process.ll:69-107`, `internal/codegen/cgen.go:1999-2009`, `internal/codegen/llvmgen.go:4039-4049` | **`process.Kept[T]` exit teardown UAF & re-entrancy.** `ll_end_if_detached` runs only *before* the global destructor loop. If a top-level `bind` (e.g. `sync.Mutex[?thread.Thread[int]]`) detaches a still-running thread during teardown while that thread reads `process.Kept[T]`, `process._kept` still drops underneath it. Secondary hazard: if a kept value's `drop` calls `process.keep(...)` inside `_KeptList.drop`, it re-enters `_kept`'s `Mutex` during destruction. |

### LSP, Website, Editors, Docs & Wording (`B13`–`B19`)

| ID | Verification | Location | Summary & Fix |
|---|---|---|---|
| **B13** | `[Code-inspection verified]` | `internal/lsp/features.go:2786-2793` | **LSP signature help broken through `Ref[T]` / `Pointer`.** `computeSignatureHelp` reads `bInf` from the shadow sentinel program `sProg` but calls `prog.Behind(bInf.Type)` instead of `sProg.Behind(bInf.Type)`. Because `PointerTo` (`internal/sema/pointer.go:142`) keys on `*types.Struct` pointer identity, it always misses. It also skips methods defined on the pointer type itself (e.g. `Ref[Node].eq(`). |
| **B14** | `[Code-inspection verified]` | `internal/lsp/code_actions.go:1992-2060` | **"Convert `let` to `bind`" code action breaks `let scoped` and `&xs[a..b]`.** `tryToggleBindLetAction` omits `vs.Scoped` and offers rewriting `let scoped boss = ...` into invalid `bind scoped boss = ...`. `exprRootSym` misses `case *ast.SliceExpr: e = v.Base`, so it offers converting `let xs` to `bind xs` on `&xs[1..3]`. `isMutatingBuiltinMethod` still contains stale `"alloc"`. |
| **B15** | `[Code-inspection verified]` | `internal/lsp/builtins.go:73, 337`, `internal/lsp/rename.go:25, 61, 91` | **Contextual `scoped` in `BuiltinKeywords` breaks rename; stale `comp.TypeKind` doc.** Putting `scoped` in `BuiltinKeywords` blocks renaming valid identifiers named `scoped` (`let scoped = 1`) and renaming to `scoped`. Handle it like `result` (via `contextualKeywordHover` or `token.LookupKeyword`). Also `comp.TypeKind` summary (`builtins.go:337`) still lists `ref` and old variant names instead of `std/core/comp.ll:6-26` (`primitive_kind`, `struct_kind`, `ptr_kind`, etc.). |
| **B16** | `[Code-inspection verified]` | `internal/lsp/completion.go:2883-2960`, `internal/lsp/features.go:1089-1642`, `internal/lsp/semantic_tokens.go:646-700, 845-849`, `internal/lsp/references.go`, `internal/lsp/docs_render.go:341` | **LSP drops `scoped` / `scoped(...)` / `let scoped`.** `formatFullFuncSig`, `formatMethodInstanceSig`, and `formatInterfaceMethodSig` omit `ScopedRet`, `From`, `p.Scoped`, `p.KeptBy`. `formatSymbolHover` shows `bind who: string` instead of `let scoped who: string` (`sym.IsLoan` ignored). Struct/enum/field hovers omit `scoped` and `scoped(arena)` and hardcode `"Resource struct"` even for Plain `Ref[T]`. Semantic tokens miss `scoped` on `define Name scoped struct/enum`. Navigation/rename for `scoped(...)` is not wired for `InterfaceDecl` methods or `FuncType`. `let scoped scoped = ...` highlights/links the keyword instead of the identifier. |
| **B17** | `[Code-inspection verified]` | `internal/site/highlight.go:84-101` | **Website syntax highlighter omits `scoped`.** No contextual rule exists for `scoped`, so `let scoped`, `fn(self) scoped User`, and `define View scoped struct` go unhighlighted, and `scoped(a, b) T` / `scoped(arena) ?Ref[Node]` hit line 99 and highlight `scoped` as a **function call**. |
| **B18** | `[Code-inspection verified]` | `website/content/guides/ownership.md:63-70, 145`, `website/content/tour/ownership.md:108`, `website/content/guides/coming-from.md:50`, `website/content/about/faq.md:18`, `website/content/guides/collections.md:130`, `SPECIFICATION.md:1918, 1922, 2094, 3356` | **Website docs contradict the new model.** Four website pages still state that borrows last at most one call, loop, or branch and can never be stored or returned. `let scoped`, lending functions, and the by-field rule are not explained anywhere under `website/`. `guides/collections.md:130` omits `Ref[T]` from `Hashable` types. Minor `SPECIFICATION.md` gaps: §7.4 rule 4 (`:1918`) omits *"except via `scoped`"*; `:3356` omits the by-field rule and link pass; `:1922, 2094` write `if(&a.one? as &v)` while `lowlight fmt` normalizes to `as v`. |
| **B19** | `[Code-inspection verified]` | `editors/vscode/lowlight/syntaxes/lowlight.tmLanguage.json:373`, `editors/nvim/syntax/lowlight.vim:30`, `editors/jetbrains/.../LowlightLexer.kt:57`, `internal/sema/check_stmt_expr.go:10997-11053`, `internal/sema/loop_borrows.go:115`, `SPECIFICATION.md:2145-2231, 2431, 3356`, `tests/reference_words_test.go`, `std/core/primitives.ll:972, 1183`, `std/process/process.ll:462`, `std/sync/cancel.ll:119`, `internal/debugger/dap.go:556-563`, `internal/debugger/lowlight_lldb.py:902-906, 1150-1157` | **Editor grammars, wording, word-scan tests, doc comments & debugger polish.** (a) All three editor grammars omit `?` from the `scoped(...)` source list (missing `scoped(a?, b)`) and `(` from the following type-start class (missing `scoped (Shape + Sendable)`). (b) Fallback borrow diagnostics and `SPECIFICATION.md` still mix `"is lent to"` with `"is borrowed by"` for general `scoped` results (and `website/content/guides/memory.md:56`, `ownership.md:59, 65`). (c) `tests/reference_words_test.go` does not scan for removed names (`RawCell`, `RawLock`, `view_from_ptr`, `ref_from_ptr`, `str_from_cstr`, `str_from_raw`, `raw_strlen`, `raw_memcmp`, `fn_from_ptr`, `.c_str(`, `alloc_raw`, `free_raw`, `realloc_raw`, `null_ptr`, `ptr_*`, bare `MutView`), omits `internal/docgen`, `internal/site`, `cmd` from message scans, and omits `IMPLEMENTATION.md`, `CONVENTIONS.md`, `editors/` from doc scans. (d) Stale `.c_str()` comments in `primitives.ll` / `process.ll` and `[WaitList]` link in `cancel.ll`. (e) `dap.go:556-563` `settable` does not exclude empty `SliceRef[`, `raw.Ptr[`, or `Arena`; `lowlight_lldb.py` `*r` dereferences nested `Ref[Ref[int]]` all levels at once via `while` in `followed()`. |

---

## 3. Hardening Concerns & Minor Nits

- **`std/core/arena.ll:40-43, 72-92, 113-122`:** `start`, `next`, and `end` store pointer addresses in signed `int` instead of `u64`/`Ptr[u8]` (fragile if bit 63 is set, e.g. ARM64 TBI/MTE, or if `at + size` wraps signed `i64`); chunk doubling `cap * 2` and `need * 2` lack overflow checks; `_ArenaState.run_drops` iterates `self.drops` in place before `clear()` rather than moving it out into a local list first.
- **`std/thread/thread.ll:189-201, 234-243`:** Worker threads in `TryScope.spawn` dereference `(*state).source.cancel()` concurrently with `&mut _ScopeState` on the spawning thread (cloning the `CancelSource` handle avoids aliasing). `_ScopeState.join` frees each `_Task` while `self.tasks` still contains the freed pointers until loop end.
- **`std/channel/channel.ll:376` & `std/sync/barrier.ll:21`:** Call `tok.remove_waiter` while still holding another lock (compare `Sender._send` at `channel.ll:280-281`, which unlocks first). Currently acyclic, but breaks the single-lock-at-a-time convention noted in `std/raw/sync.ll:5-8`.
- **`std/sync/once_cell.ll:68` & `std/raw/sync.ll:251`:** Unconditionally calling `_note_kept()` increments `ll_rt_kept`, suppressing the per-test leak check even for short-lived local `OnceCell` or `ThreadLocal` values (exit leak check still runs).
- **`internal/ir/lower_ops.go:2306, 2437`:** `lowerIndexExpr` passes `Loan: m.Loan` on line 2436 for interface `m_get`, but returns `&ExprCall{..., Typ: m.Ret}` without `fl.callResult(..., m.Loan)` (likewise line 2306 for `inf.TargetFunc`). Latent until `Indexable`/`KeyIndexable` lends.
- **`internal/sema/check_calls.go:69-82`:** `checkSliceRefElem` special-cases `std/core` method names `"split_at_mut"`, `"chunks_mut"`, and `"_slice_ref"` by string name.
- **`internal/sema/types_pass.go:1232, 1566, 4050`:** Stale `@lang` diagnostic lists still include `"arena"` and omit `"slice_ref"`, `"ptr"`, `"raw_cell"`, `"pointer"`, and `"ref_to"`.
- **`internal/types/types.go:920-928`:** `ParamSet.Has(i)` and `With(i)` check `i < MaxParamSet` without `i >= 0`.
- **`internal/ir/lower.go:910-922`:** `lowerVarStmt` allocates unused `MovedFlag` / `MovedLocal` for `let scoped` custom-`Drop` structs before delegating to `lowerLoanVar`.
- **`internal/sema/comptime_raw.go:71`:** `ptr.add(0)` returns early before checking `p.frameAlive` at line 77 (dereferencing still catches use-after-return).
- **`std/pool/pool.ll:221`:** `Pool.take` uses `raw.zero_bytes` to write `none`; `p.write(none)` is safer against future niche optimizations.
- **`std/core/map.ll:251`:** Stale comment claims writing through a raw pointer does not drop what it overwrites (`*p = v` and `p[i] = v` do drop; only `p.write(v)` skips dropping). The code itself (`read()` + `write()`) is correct.
- **`std/core/arena.ll:86`, `std/raw/cell.ll:24`, `std/collections/deque.ll:51`, `std/core/list.ll:43`, `std/raw/sync.ll:237`:** Use zero-init `alloc` before immediate `.write()`. Safe, minor perf nit.
- **`internal/format/printer.go:1303` & test coverage:** `*ast.PropType` wrapping `*ast.ScopedType` (`(scoped T) + Sendable`) prints without parens, reparsing as `ScopedType(PropType(...))`. Format tests lack explicit cases for sibling-scoped struct fields, `&place`, and `&xs[a..b]`.
- **`internal/docgen/std_pointers_test.go:26`:** Regex omits `raw.ThreadLocal`.

---

## 4. Pre-Existing Issues on `main` Surfaced During the Audit (`P1`–`P3`)

These already exist on `main` (`5d8736f`) and are **not** regressions introduced by `references`, so they do not strictly have to block this merge — though `P1` directly undermines [references.md §1](references.md#goals) Goal #4 (*"Raw pointers exist only at the lowest level, in `std/raw`"*).

### P1. `List`, `Array`, `Map`, and `Set` expose public mutable `raw.Ptr` and length/capacity fields in safe code

- **Verification:** `[Repro-verified: SIGSEGV / exit 101]`
- **Locations:** `std/core/list.ll:22-29`, `std/core/array.ll:13-18`, `std/core/map.ll:33-46`, `std/core/set.ll:30-43`, `internal/sema/check_stmt_expr.go:1971-1983, 5344-5358`
- **Reproducer (no `unsafe`, no `import "std/raw"`):**

  ```lowlight
  bind main = fn(): {
  	let xs = [1, 2, 3]
  	xs.len = 100000
  	println(xs[99999])
  }
  ```

- **Notes:** Safe code can read `.data`, `.buckets`, and `.entries` (`raw.Ptr[T]`) and overwrite `.len`, `.cap`, `.data`, or `.ent_len`. Closing this requires internal/unsafe accessors for `std/net`, `std/fs`, `std/sort`, `std/http`, and `std/process`, which currently read `xs.data`/`xs.len`/`xs.cap`. (By contrast, `SliceRef`, `Deque`, `raw.Buffer`, `Ref`, and `Kept` properly unexport their internal fields.)

### P2. `Arena` claims unconditional `Sendable` despite accepting non-`Sendable` values

- **Verification:** `[Repro-verified: prints "dropped NotSend on worker thread!"]`
- **Locations:** `std/core/arena.ll:31, 98`, `internal/types/props.go:93`
- **Reproducer:**

  ```lowlight
  import "std/thread"
  import "std/raw"
  define NotSend struct [ c: raw.Cell[int], ]
  bind NotSend.drop = fn(&self): {
  	println("dropped NotSend on worker thread!")
  }
  bind main = fn(): {
  	let a = Arena.new()
  	{ let _ = a.alloc(NotSend[c: raw.Cell.new(1)]) }
  	let t = thread.spawn(own cl() int: {
  		let _ = a.alloc(1)
  		0
  	})
  	let _ = t.join()
  }
  ```

- **Notes:** `Arena` has no type parameters, so `@unsafe_guarantee(Sendable, Stable)` makes it unconditionally `Sendable`. `Arena.alloc[T]` has no `T: Sendable` bound and type-erases `T`'s destructor, allowing `!Sendable` values to be dropped on a worker thread. (`Arena` is properly **not** `Shareable`.)

### P3. `sync.Atomic[raw.Ptr[U]]` is neither `Sendable` nor `Shareable`

- **Verification:** `[Repro-verified: compile error on top-level bind GLOBAL: sync.Atomic[raw.Ptr[u8]]]`
- **Locations:** `std/sync/atomic.ll:16, 26-27`, `internal/types/props.go:84-99, 171`
- **Notes:** Unqualified `@unsafe_guarantee(Sendable, Shareable)` requires every type argument `T` to be `Sendable`/`Shareable`. Because `raw.Ptr[U]` is neither, `sync.Atomic[raw.Ptr[U]]` cannot be shared between threads or stored in a top-level `bind`, contradicting its documented contract.

---

## 5. Design Alignment & Author Decisions Needed (`LOW-799`)

1. **[references.md §15](references.md#15-choices-to-check) — 10 choices still awaiting author review.** The design was tentatively approved without a full read (`LOW-750`). Before merging, review §15 — especially the five choices that differ from earlier discussion:
   1. `Arena.alloc` keeps the word `scoped`.
   2. Changing a pool element is `pool.ref(h)`, not `pool.at(h)`.
   3. Reading numbers from bytes is `read_le` / `read_be`, integers and floats only.
   4. `raw.ref_at` has one form (no read-only form).
   5. `raw.Condvar` works with `raw.Lock`, and `std/raw` is compiled together with `std/core`.
   (Plus items 6–10: `*r` without `unsafe`, naming of `Pointer`/`target`/`PlaceIndexable`/`Stable`/`process.Kept`/`at`/`must_at`/`ref`/`must_ref`, signature-driven `let scoped`, references as set elements/map keys, and the 5% `Arena.alloc` threshold.)
2. **[references.md §17](references.md#17-as-built) — "As built" accuracy.** Every major divergence is documented accurately. Two small unnoted discrepancies:
   - §12 says *"the hand-written files in `std/collections` are not touched"*; `std/collections/deque.ll` (migrated to `raw.Ptr[T]`) and `std/collections/btree_map.ll` (added `at`/`must_at`/`ref`/`must_ref`) were modified (both are agent-written; `std/json/json.ll` and the author-owned stubs were untouched).
   - In generic code where type parameter `T` is instantiated as `Ref[X]`, `v.copy()` copies the `Ref[X]` itself rather than `X` (`internal/sema/pointer.go:258-267`), which is necessary for generic `Copyable` containers such as `List[Ref[Node]].get`.
3. **[references.md §18](references.md#18-measured) — `lowlight check` time.** Runtime benchmarks are within noise (all within the 5% bar). `lowlight check` takes +13% to +26% more instructions (roughly 15% from `std/core + std/raw` growing by 864 lines; the rest from by-field and link analysis on programs with references).
4. **Open follow-up tasks under `LOW-741` (non-blocking):** `LOW-774` (relaxing over-conservative tether call checks using `links.go`) and `LOW-790` (letting `Stable` sibling-scoped fields hold references to values outside the struct) are improvements rather than regressions and can stay post-merge.

---

## 6. What Looks Solid

- **Sibling-scoped fields (`internal/sema/sibling_fields.go`):** Escape via `&b1.items` (`r.push(n2)`) and struct reassignment while an extracted reference lives (`out? = b.head?; b = Bag[...]`) were both cleanly rejected during adversarial probing.
- **`endNamed` borrow termination (`internal/sema/lend_ends.go`):** Attempted premature lend-end attacks (`if(c.make_opt(...) as n): keep? = n; d.arena.reset()`) were cleanly rejected both inside and outside inner blocks.
- **`*p = v` vs `p.write(v)` across all of `std/`:** Every `Ptr.write`, `*p = v`, and `p[i] = v` in `std/` was audited. Zero uninitialized `*p = v`/`p[i] = v` writes to non-Plain memory and zero leaking `p.write(v)` overwrites of initialized non-Plain memory. Lowering evaluates RHS into a protected temp before dropping the old value on both LLVM and C11 (and comptime matches).
- **No legacy vocabulary in `std/`:** Zero occurrences of `ptr[`, `ref[`, `view[`, `MutView`, or `pin` in `std/`.
- **`std/raw` import isolation & public pointer hygiene:** User code cannot see `std/raw` names without `import "std/raw"`. All `@lang("raw.*")`/`@lang("ptr.*")`, `atomic_*`, `*p`, `p[i]`, and `Ptr`-taking helpers require `unsafe`. `TestStdHasNoPublicPointers` confirms no public non-raw std function/method exposes `raw.Ptr` except `Ref.target`, `Mutex.acquire`, and `RwLock.acquire`/`acquire_shared`.
- **`std/core/bytes.ll` & `std/core/slice_ref.ll`:** Overflow-free bounds checks, full int/float coverage with unaligned endian-explicit access, rejects `bool`/`char`/`enums`/`Ref`/`structs`; `copy_from` uses `memmove` (safe for overlap and empty slices); `SliceRef` and `MutChunks` are non-copyable via `Drop`.
- **`tests/region_test.go`:** User-defined `Region` passes `Arena`'s accepted, rejected, `test_arena`, and `arena_graph` suites on both backends under ASan/UBSan + leak checking.
- **No `Arena`/`Ref` name special-cases in the compiler.**
- **Parser, formatter, AST cloning, split builds, packed structs, and debugger:** `scoped(a, b) T` vs `scoped (T)` disambiguation and `pin` migration errors are clean; `printer.go` and `ast/clone.go` preserve all new syntax idempotently; packed structs through `Pointer[T]` handle unaligned fields without taking their address; `lowlight_lldb.py` supports `Ref[T]`, `SliceRef[T]`, `raw.Ptr[T]`, and the new `Arena._state` layout.
- **Locks, atomics, channels, sort, OS/FS/Net:** `when(...) timeout(...)` re-checks conditions after `wait()`; ref-counted drops use `Ordering.acq_rel`; `sort.ll` stays in bounds even with `NaN`; OS/FS/Net/UDP/Process validate interior NULs, handle `EINTR`, cap chunk sizes, and call `._nul_terminated()` before `raw.c_str()` (except `thread.ll:16`, `B9`).

---

## 7. Recommended Pre-Merge Checklist

### Required before merging into `main` (soundness / safety)

- [x] (`647f61e`) **S1:** Fix `ownLenders` for `*r` on safe `Pointer` types (`internal/sema/loans.go:314-318`) + regression tests.
- [x] (`3fb66ba`) **S2:** Reject unwrapping lent `result` values with `??` (`internal/sema/loans.go:592-605`, `check_stmt_expr.go:10675`, `ir/lower_ops.go:3072-3100`) + regression tests.
- [x] (`437b130`) **S3:** Fix `let scoped p: Interface` (`loans.go:473`) and the three boxed-`?T`/interface leak paths (`ir/lower_expr.go:69,354-377`, `ir/loans.go:47`, `ir/lower_calls.go:318-329`) + dual-backend leak-checked tests.
- [x] (`560df4b`) **S4:** Emit `drop` effects in the by-field rule for literal temporaries, callee `own` params, and closures owning `Drop` values (`field_rule.go:193-204,570-590`, `field_places.go:269-313`) + regression tests.
- [x] (`ffa1fc9`) **S5:** Hold `match` scrutinees across later scrutinees and pattern expressions (`field_rule.go:849-875`) + regression tests.
- [x] (`ffa1fc9`) **S6:** Hold `IndexExpr.Base` in `placeParts` regardless of `upToUnstable()` and verify index-before-`data` lowering (`field_rule.go:473-478`) + regression tests.
- [x] (`1a02a81`) **S7:** Close scoped-closure captured `&Param` vs aliased `Param` bypass (`field_rule.go:1538-1542,1572-1579,1598`) + regression tests.
- [x] (`c29e14e`) **S8:** Include `a.Prog.Distincts` in `hasPointerTypes()` (`internal/sema/pointer.go:48-60`) + regression test.
- [x] (`c29e14e`) **S9:** Block `Pointer[T].target()` through interface dispatch (`internal/sema/check_calls.go:1535`) + regression tests.
- [x] (`c29e14e`) **S10:** Gate `raw.drop_thread_locals`, `raw.Lock.lock`/`unlock`, and `raw.Condvar.wait`/`wait_timeout` behind `unsafe` (`internal/sema/check_raw.go:45-49`) + regression tests.

### Recommended in the same cleanup pass

- [x] (`f8da69e`) **B1–B3:** Fix generic `r.copy()`, comptime `WrapOptional` + `Pointer` and `?Ref[T]` optional chaining, and comptime `let scoped` drop registration / `isCtLvalueExpr`.
- [x] (`f8da69e`) **B4–B8:** Fix non-plain compound-assign eval order, `[lo..]` double-eval on lending/`PlaceIndexable` bases, `Func.Mangled()` omitting `Loan`, `lower.go:74` `ABIRet()` visit, `@track_caller` / `(unsafe opt_ref)?.` panics, and `let scoped _`.
- [x] (`d43e3c5`) **B9–B12:** Fix `thread.spawn_named` NUL termination, `slice_ref.ll` `null.add(0)`, `ThreadLocal.get` re-entrancy, and `process.Kept` exit teardown order.
- [x] (`92f3c8d`, `76e0201`) **B13–B17:** Fix LSP signature help (`sProg.Behind`), `let`->`bind` code action, `scoped` in `BuiltinKeywords` + stale `comp.TypeKind`, LSP `scoped` display/semantic tokens, and `internal/site/highlight.go`.
- [x] (`cf0cf6a`, `317c527`) **B18–B19:** Update contradicting website pages and document `let scoped` / loans / by-field rule; fix editor regexes (`?` and `(`); finish `"is lent to"` -> `"is borrowed by"` wording and broaden `tests/reference_words_test.go`.

### Author sign-off (`LOW-799`)

- [ ] Review [references.md §15](references.md#15-choices-to-check) (10 choices, especially #1–#5), [§17](references.md#17-as-built), and [§18](references.md#18-measured) (`lowlight check` +13% to +26% instructions).
- [x] Decide how an `Arena` should treat values that must be destroyed on their own thread (`P2`, `LOW-857`): an arena that can hold one can't go to another thread (`LOW-833`). `P1` and `P3` are fixed.
