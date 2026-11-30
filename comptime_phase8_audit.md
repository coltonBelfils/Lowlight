# Lowlight Post-Phase 8 Codebase Audit

**Scope:** Full static audit of the Lowlight compiler (`internal/`), CLI (`cmd/`), standard library (`std/`), official documentation (`SPECIFICATION.md`, `CONVENTIONS.md`, `IMPLEMENTATION.md`, `COMPTIME_DESIGN.md`, `README.md`), website (`website/`, `internal/site/`), and editor plugins (`editors/vscode`, `editors/nvim`, `editors/jetbrains`) following Phase 8 of `COMPTIME_IMPLEMENTATION_PLAN.md`.  
**Note on Verification:** Go is not installed in this audit environment, so every finding below was verified directly against the uploaded source files (line numbers match the current snapshot).

## Executive Summary & Phase 8 Completion Status

Most of the Phase 7 hardening landed cleanly — including `C1` (`List.reserve` CoW overflow), `C2` (`emitEnumTagAssert` negative discriminants), `C4` (LLVM `align 8` & `@packed` field drops), `C5` (`comptime for` privacy), `C7` (`diskASTCache` race & AST mutation), `C8` (IDE wall-clock & warning caps), `C10` (`@derive` in `lowlight expand`), `H1`, `H2`, `H6`, `H8`, `H10`, `H16`, and the Phase 8 `std/` `const` and Unicode table migrations.

However, the audit uncovered **6 Critical**, **20 High**, **24 Medium**, and **15 Low** issues across four main themes:

1. **Memory-safety & soundness bugs (5 Critical):**
   - The Phase 7 `H9` `@packed` fix introduced a **use-after-free / double-free regression** in `lowerEnumVariantCondBind` on `if (packed.e! as v)`.
   - `isAddressable` omits `List[T]`, `Array[T]`, and `Tuple` indexing, causing **multi-site double-frees** across `own xs[0].field(f)`, `if (xs[0]? as v)`, `if (xs[0]! as v)`, `match (xs[0])`, and interface boxing.
   - Four mutable-place lowering paths skip `lowerLValueAddrMut`, writing directly into `.rodata` (`SIGSEGV`) on `cap <= 0` `const` `List[T]` views.
   - `types.ContainsArenaRef` fails to traverse `*Ptr` / `Struct.TypeArgs`, allowing `List[ref[T]]`, `Set[ref[T]]`, and `Map[K, ref[T]]` to escape an `Arena` (dangling `ref[T]` UAF).
   - LLVM `emitCastOp` sign-extends `bool` (`int(true) == -1`, `float(true) == -1.0`) and emits invalid IR (`i1` used as `i8`) for `u8(true)` / `i8(true)` / `bool(u8)`.
2. **Website link-rewriting regression (1 Critical):**
   - `internal/site/site.go:293-301` looks up relative `.html` links in `s.byPath` without resolving against `path.Dir(p.Path)`, silently turning **30 relative `.html` links** across `website/content/` subdirectories (including every Tour/Start "Next →" link) into unclickable `<span class="repo-link">` elements that `checkLinks` misses.
3. **New IDE memoization & stdlib correctness bugs:**
   - The new `ide_cache.go` corrupts non-tagged `StaticEnum` values on cache hit (`Status.NotFound = 404` becomes `1`) and loses transitive `EmbeddedFiles` dependencies (serving permanently stale constants when an embedded file changes).
   - `std/json/json.ll` serializes `float` and sized integers (`u8`–`u64`, `i8`–`i32`) as quoted JSON strings; `std/math/math.ll` turns `NaN` into `0.0` in `atan2`/`asin`/`acos`; `std/strfmt/strfmt.ll` `pad_int_zeros` emits `"00-5"` for negative values (breaking negative years in `std/time/time.ll`).
4. **Remaining Phase 7 residuals:**
   - `docgen` still omits evaluated `ConstVal` / `ConstFail` downgrade status and false-flags links in inactive `comptime if` branches; `manifest.Resolve` ignores `[build].target`; `manifest/target.go` endianness/32-bit `PtrSize`/`MatchesSelector` bugs remain unfixed; `comp.*`/`type.*` lack LSP signature help; `README.md` still contains removed pre-v1.0 syntax.

| Area | Critical | High | Medium | Low |
| :--- | :---: | :---: | :---: | :---: |
| IR, Backends (`cgen`/`llvmgen`), & Runtime | 4 | 6 | 5 | 2 |
| Sema, Comptime, Types, Parser, & Formatter | 1 | 5 | 7 | 4 |
| LSP, Driver, `docgen`, `manifest`, & Editors | 0 | 5 | 7 | 4 |
| Stdlib (`std/`), Docs, & Website (`internal/site/`) | 1 | 4 | 5 | 5 |
| **Total** | **6** | **20** | **24** | **15** |

## Status of Prior Phase 7 Audit Items

| Phase 7 ID | Summary | Current Status | Verification Notes |
| :--- | :--- | :--- | :--- |
| **C1** | `List.reserve` / `ll_vec_reserve` CoW heap overflow | **Fixed** | `std/core/list.ll:88-90` and `internal/codegen/cgen_collections.go:17-18` clamp to `max(want, len)` on `cap <= 0`. |
| **C2** | `emitEnumTagAssert` negative discriminants | **Fixed** | `internal/ir/lower_calls.go:695` uses `NewLitInt64(vr.Value)`. |
| **C3** | Chained `own outer.inner.field(f)` double-free | **Partially Fixed** | Struct/tuple/array chains fixed (`lower_expr.go:160-280`); `own xs[0].field(f)` on `List[T]` still double-frees (**C2**). |
| **C4** | Hardcoded LLVM `align 8` & `@packed` field drops | **Fixed** | `llvmgen.go:2400-2405, 2576-2590, 2681-2698, 2720-2734`; aligned temp drops in `cgen.go:750-755` & `llvmgen_runtime.go:2855-2884`. |
| **C5** | Struct-collecting `comptime for` privacy bypass | **Fixed** | `internal/sema/check_stmt_expr.go:6653-6666` enforces `ensureStructFieldsForLayout` and `samePkg \|\| hasDeriveAccess`. |
| **C6** | `newCtSome` flattening & `evalUnary` nil panic | **Partially Fixed** | Sema `comptime.go:906-908, 5685-5687` fixed; IR `enum.as_variant` (`lower_calls.go:916, 929-933`) still flattens (**H4**). |
| **C7** | `diskASTCache` data race & AST mutation | **Fixed** | `program.go:26-35, 1334-1379` uses `f.Stat()` + SHA-256; `check_calls.go:230-239` stores `inf.ResolvedCallee`. |
| **C8** | IDE comptime wall-clock & non-fatal warnings | **Partially Fixed** | Wall-clock deadline and `diag.Warning` landed in `comptime.go:307-358, 418-480`; `evalCompEmbed` (`8932, 8964, 8974`) still emits `diag.Error` (**M7**). |
| **C9** | `CheckForIDE` memoization, target switcher, expand preview | **Partially Fixed** | `ide_cache.go`, `lowlight.setTarget`, `lowlight/expandDocument` landed; new bugs in **H7**, **H8**, **M16**. |
| **C10** | `@derive(...)` omitted from `lowlight expand` | **Fixed** | `internal/sema/expand.go:48-98`, `internal/driver/expand.go:36-90`, `cmd/lowlight/main.go:84-108`. |
| **H1, H2, H6, H8, H10, H16, M1–M3, M10, M13** | Evaluator OOM/`evalConstInt`/`castWriteVal`, C11 `StaticFn`, `types.Equals`, `.o` cache keys, Phase 7 tests | **Fixed** | Verified against current source. |
| **H3, H4, H5, H7, H11, H12–H15, H17, H18** | Residuals in `validateCrossVal`, `isStdLibFile`, `Distinct.drop`, `derivable.go`, `comptime for else`, `expand.go` generics, LSP walkers/sighelp, `docgen`, `manifest.Resolve`, editors | **Partially Fixed** | Tracked below in **H3**, **H10–H15**, **M6–M19**. |
| **H9** | `@packed` borrows, `Map.push` double-drop, `split.go` | **Regressed** | `Map.push` and `split.go` fixed, but `lower_expr.go:1343` introduced a `@packed` UAF/double-free (**C1**). |
| **M12** | `manifest/target.go` endianness, 32-bit `PtrSize`, `MatchesSelector` | **Unfixed** | Tracked in **H16**. |

---

## Part 1 — Critical Findings (Memory Safety, Soundness, Miscompilation, & Broken Site Navigation)

### C1. Regression from `H9`: Use-After-Free & Double-Free on `if (packed.e! as v)` / `if (packed.e.as_variant(vr) as p)`
- **Locations:** `internal/ir/lower_expr.go:1343-1370`, `internal/ir/lower_expr.go:1245-1248`
- **Root Cause:** To avoid taking `&packed->e`, `lowerEnumVariantCondBind` (`line 1343`) excludes `fl.involvesPackedStruct(recvExpr)` from the borrow path and falls through to `lines 1364-1370`. That fallback shallow-copies `recvExpr` into `holdSlot` via `fl.lowerRawExpr(recvExpr, en, true)` and returns `holdSlot` as `bindHoldSlot`. `lowerIfExpr` (`lines 1245-1248`) then appends `bindHoldSlot` to `ownedLocals` and drops it when the `if` exits (`line 1317`), freeing the payload's heap allocations while `packed.e` still owns them.
- **Trigger / Repro:**
  ```lowlight
  @packed
  define P struct [ e: Result[string, int] ]
  let p = P[e: Result.Ok("hello".copy())]
  if (p.e! as s):
      println(s)
  // `holdSlot` dropped here -> frees `p.e`'s string; `p` double-frees at scope exit.
  ```
- **Recommended Fix:** In `lowerEnumVariantCondBind`, only return `holdSlot` as `bindHoldSlot` (to be dropped) when `fl.isFreshResourceRValue(recvExpr, fl.info(recvExpr))` is true. For addressable `@packed` lvalues, keep `holdSlot` as a non-owned aligned staging copy and return `nil` for `bindHoldSlot`.

### C2. `isAddressable` Omits `List[T]`, `Array[T]`, and `Tuple` Indexing — Causing Multi-Site Double-Frees
- **Locations:** `internal/ir/lower_expr.go:503-514` (cascading into `lower_expr.go:176-184, 342-349, 1217-1239, 1343-1370` and `internal/ir/lower_ops.go:978-999`)
- **Root Cause:** `isAddressable` for `*ast.IndexExpr` only returns `true` for `*types.Vector`, `*types.StackArray`, and `*types.Ptr`. It returns `false` for `List[T]` (`*types.Struct` with `Lang == "list"`), `Array[T]` (`*types.Struct`), and `*types.Tuple` — even though `lowerLValueAddrMode` (`lower_expr.go:713`) and `indexElementPtr` (`lower_expr.go:833-861`) explicitly address them. Every caller branching on `isAddressable` treats `xs[i]` as a fresh owned rvalue, shallow-copies it into a temporary, and drops the temporary while `xs[i]` still owns the heap buffers:
  1. `own xs[0].field(f)` (`lower_expr.go:176-184`): shallow-copies `xs[0]` into `allocStmtTemp` and drops all sibling fields of `xs[0]`.
  2. Passing `xs[0]` to a read-only `Interface` parameter (`lower_expr.go:342-349`): shallow-copies into `allocStmtTemp` and drops at statement end.
  3. `if (xs[0]? as v)` (`lower_expr.go:1217-1239`) and `if (xs[0]! as v)` (`lower_expr.go:1343-1370`): shallow-copies into `bindHoldSlot` and drops after the `if`.
  4. `match (xs[0]): ...` (`lower_ops.go:978-999`): shallow-copies into `scrutHoldSlot` and drops after the `match`.
- **Trigger / Repro:**
  ```lowlight
  let xs: List[?string] = ["owned".copy()]
  if (xs[0]? as s):
      println(s)
  // `xs[0]` was shallow-copied into `_ll_ifbind` and freed -> UAF / double-free.
  ```
- **Recommended Fix:** In `internal/ir/lower_expr.go:503-514`, return `true` for core `List[T]` (`st.Lang == "list"`), core `Array[T]`, and `*types.Tuple` (guarded by `fl.isAddressable(v.Base)` for tuples so rvalue tuple indexing isn't treated as addressable).

### C3. Missing CoW Promotion (`lowerLValueAddr` vs `lowerLValueAddrMut`) Writes Directly Into `.rodata`
- **Locations:** `internal/ir/lower_expr.go:1204`; `internal/ir/lower.go:942`; `internal/ir/lower_ops.go:980, 1309-1314, 2015`
- **Root Cause:** Four mutable-place lowering paths call `lowerLValueAddr` (`mutable = false`) instead of `lowerLValueAddrMut` (`mutable = true`), skipping `ensureVecCoWPtr` on `cap <= 0` `.rodata` `List[T]` views:
  1. `if (&xs[0]? as v): *v = 99` (`lower_expr.go:1204`)
  2. `xs[0][k] = v` where `xs` is a `.rodata` view of maps (`lower.go:942`)
  3. `match (xs[0]): when Result.Ok(&v): ...` and `when Result.Ok(own v): ...` (`lower_ops.go:980`, zeroing `scrutValExpr` at `1313`)
  4. Custom mutable index operator `xs[0][i]` where `Params[0].Mode == ModeMut` (`lower_ops.go:2015`)
- **Trigger / Repro:**
  ```lowlight
  const XS: [?int] = [1, 2]
  let xs = XS
  if (&xs[0]? as v):
      *v = 42 // writes into static const __ll_ro_arr_0 -> SIGSEGV
  ```
- **Recommended Fix:** Replace `lowerLValueAddr` with `lowerLValueAddrMut` at `lower_expr.go:1204`, `lower.go:942`, and `lower_ops.go:2015`. In `lower_ops.go:978-982`, check whether any arm binds a `&` or `own` pattern on scrutinee `i` and use `lowerLValueAddrMut(s)` when it does.

### C4. Arena Escape Use-After-Free Soundness Hole in `types.ContainsArenaRef`
- **Location:** `internal/types/types.go:1286-1338` (enforced at `internal/sema/check_stmt_expr.go:610, 636, 2919, 5190`)
- **Root Cause:** `ContainsArenaRef` is the sole type-level check preventing a function without an `&Arena` parameter from returning an arena `ref[T]`. Because `List[T]`, `Set[T]`, and `Map[K, V]` are `@lang("list"|"set"|"map")` `*types.Struct` values whose backing storage fields are raw pointers (`data: ptr[T]`, `entries: ptr[SetEntry[T]]`, `entries: ptr[MapSlot[K, V]]`), `containsRefVisited` walks only `v.Fields` and hits `default: return false` on `*types.Ptr` without checking `v.TypeArgs` or `*Ptr`. As a result, `ContainsArenaRef` returns `false` for `List[ref[T]]`, `Set[ref[T]]`, `Map[K, ref[T]]`, and any struct containing them.
- **Trigger / Repro:**
  ```lowlight
  bind leak_refs = fn() List[ref[int]]: {
      let a = Arena.new()
      let r = a.alloc(42)
      let out = List[ref[int]].new()
      out.push(r)
      out // compiles without error; `a` drops on return -> dangling `ref[int]` UAF
  }
  ```
- **Recommended Fix:** In `internal/types/types.go:1290-1338`, traverse `v.TypeArgs` on `*Struct` (and `*Enum`) — or explicitly handle `v.Lang == "list" / "set" / "map"` and `*Ptr` — inside `containsRefVisited`.

### C5. LLVM `bool` Cast Miscompilation (`-1` / `-1.0`) and Invalid IR (`i1` vs `i8`)
- **Locations:** `internal/codegen/llvmgen.go:2987-2992`, `internal/codegen/llvmgen.go:3415-3446`
- **Root Cause:**
  1. `g.isUnsigned(types.TypeBool)` returns `false` (`PrimBool` is not `IsUnsignedInt()`). Casting `bool` (`i1`) to any wider integer (`int`, `i32`, `u64`, etc.) hits `llvmgen.go:3441` and emits **`sext i1 %v to i64`**, producing `-1` instead of `1` for `true` (diverging from C11's `(int64_t)(true) == 1`). Casting `bool` to `float`/`f32` (`line 3428`) emits **`sitofp i1 %v to double`**, producing `-1.0`.
  2. Casting `bool` (`i1`, `typeSize == 1`) to `u8`/`i8` (`i8`, `typeSize == 1`) — or `u8`/`i8` to `bool` — hits `if fromSize == toSize { return val }` (`line 3434`) and returns an `i1` where `i8` is required (or vice versa), failing LLVM IR verification.
- **Trigger / Repro:**
  ```lowlight
  let a = int(true)  // LLVM: -1, C11: 1
  let b = u8(true)   // LLVM: invalid IR (i1 used as i8)
  ```
- **Recommended Fix:** Treat `PrimBool` and `PrimChar` as unsigned in `isUnsigned` (`llvmgen.go:2987`), and handle `fromTyStr == "i1"` (`zext i1 %v to <toTyStr>`) and `toTyStr == "i1"` (`icmp ne <fromTyStr> %v, 0`) before comparing byte sizes in `emitCastOp` (`line 3433`).

### C6. Website Generator `rewriteLink` Breaks 30 Relative `.html` Links in Subdirectories
- **Location:** `internal/site/site.go:293-301`
- **Root Cause:** For relative links like `[Packages and tests →](packages-tests.html)` inside `website/content/tour/comptime.md`, `rewriteLink` looks up `s.byPath[target]` (`"packages-tests.html"`) instead of resolving `target` against `path.Dir(p.Path)` (`"tour/packages-tests.html"`). Because `s.byPath` is keyed by full site-relative paths, the lookup misses, falls through to `if s.Root != "" && !strings.HasPrefix(repoRel, "..")`, and returns `"repo:website/content/tour/packages-tests.html"`. Line `166` then replaces `<a href="repo:...">` with a non-clickable `<span class="repo-link">`. Because the `<a>` tag is removed, `checkLinks` (`internal/site/search.go:59-123`) reports zero broken links.
- **Trigger / Repro:** Build the site with `go run ./cmd/lowlight-site -o docs` and open `docs/tour/comptime.html` (or any Tour, Start, Guide, Ref, or About page). All 30 relative `.html` links — including every Tour/Start "Next →" link — render as dead `<span class="repo-link">` text.
- **Recommended Fix:** Resolve relative `.html` targets against `path.Dir(p.Path)` (`relTarget := path.Clean(path.Join(path.Dir(p.Path), target))`) and check `s.byPath[relTarget]` before `s.byPath[target]`. Add a regression test in `internal/site/site_test.go` with `s.Root != ""` asserting that subdirectory relative `.html` links render as `<a href="...">`.

---

## Part 2 — High-Severity Findings

### IR, Backends, & Runtime (`H1`–`H6`)

#### H1. Short-Circuit `and` / `or` Drops Unconstructed `HasCustomDrop` RHS Temporaries
- **Location:** `internal/ir/lower_ops.go:1423-1444`
- **Root Cause:** `lowerBinaryExpr` lowers `b.Right` inside `thenBuf`/`elseBuf` without isolating `fl.stmtTemps`. Any Resource temporary allocated in `b.Right` is appended to the outer `fl.stmtTemps` and dropped unconditionally after the `if`. For types with `NeedsMovedFlag(ty) == true` (custom `Drop`), `_moved` starts `false`, so when short-circuiting skips `b.Right`, `flushStmtTemps()` calls `Drop.drop` on an unconstructed zeroed struct (e.g., `File[fd: 0]`).
- **Fix:** Save/restore `fl.stmtTemps` around `b.Right` and call `fl.flushStmtTemps()` inside `thenBuf`/`elseBuf` before `popInstrBuf()` (matching `??` at `lower_ops.go:1460-1491`).

#### H2. Remaining `@packed` Struct Address-Taking Bypasses & Missing Tuple Indexing
- **Locations:** `internal/ir/lower_expr.go:292, 342, 1217`; `internal/ir/lower.go:1181-1190, 1311-1319`; `internal/ir/lower_ops.go:978-982, 1846-1848, 2056, 2084, 2135, 2275`
- **Root Cause:** `lowerStackArrayAddr`, `BorrowAsView`, `if (packed.opt? as v)`, `match (packed.field)`, optional-chain root, `lowerIndexExpr`, and `lowerSliceExpr` check `fl.isAddressable(...)` without `!fl.involvesPackedStruct(...)`, emitting unaligned `&packed->field` pointers (`-Waddress-of-packed-member` / UB). Additionally, `involvesPackedStruct` and `buildPackedDirectPlace` omit `*types.Tuple` on `*ast.IndexExpr`, so `packed.tup[0] = 1` takes `&packed->tup._0`.
- **Fix:** Add `!fl.involvesPackedStruct(...)` guards (staging reads into an aligned non-owned local), and add `*types.Tuple` support to `involvesPackedStruct` and `buildPackedDirectPlace`.

#### H3. Void `comptime for ... else` Executes `else` Unconditionally (`H11` Residual)
- **Location:** `internal/ir/lower_ops.go:245, 459-492`
- **Root Cause:** For non-collecting (void) `comptime for`, `lower_ops.go:245` unconditionally calls `fl.lowerForElse(fe, false, nil)`, executing `fe.Else` even when `len(uf.Iters) > 0`.
- **Fix:** Guard `lower_ops.go:245` with `if len(uf.Iters) == 0`.

#### H4. Standalone `enum.as_variant` Still Flattens `?(?T)` (`C6` IR Residual)
- **Location:** `internal/ir/lower_calls.go:916, 929-933`
- **Root Cause:** `enum.as_variant` uses `types.NewOptional(vr.Payload)` and skips `wrapInOptionalExpr` when `vr.Payload` is `*types.Optional`, making `E.Some(none).as_variant(Some)` indistinguishable from a non-matching variant (`none`).
- **Fix:** Align IR lowering with `comptime.go`'s non-flattening `newCtSome` (or explicitly forbid/document flattening consistently across sema and IR).

#### H5. C11 `INT64_MIN` Enum Discriminant Emits Overflowing `-9223372036854775808LL`
- **Location:** `internal/codegen/cgen.go:172, 2550`
- **Root Cause:** `#define %s__%s ((%s)%dLL)` (`line 172`) and `formatCStaticScalar` (`line 2550`) format `v.Value` with `%dLL`, overflowing `long long` for `math.MinInt64` under `-std=c11 -Wall -Wextra -Werror`.
- **Fix:** Route both sites through `formatCIntLit` (`(-9223372036854775807LL - 1LL)`).

#### H6. Tagged Enum `tag == 0` Drop Guard Leaks Payloads If Explicit Discriminant `= 0` Is Used
- **Locations:** `internal/codegen/cgen.go:716`; `internal/codegen/llvmgen_runtime.go:2905`
- **Root Cause:** Both backends treat `tag == 0` exclusively as the moved/zeroed sentinel and return early from `ll_drop__E`, leaking any non-Plain payload (or skipping custom `Drop`) on a variant with explicit discriminant `= 0`.
- **Fix:** Either reject explicit `= 0` discriminants on tagged enums in `sema`, or bias stored tags / track moved state when a tagged enum defines a `0` variant.

### Sema, Comptime, & `expand` (`H7`–`H11`)

#### H7. `ide_cache.go` Corrupts Non-Tagged `StaticEnum` Values on IDE Cache Hit
- **Location:** `internal/sema/ide_cache.go:868-881` (paired with `internal/sema/comptime.go:10600-10617`)
- **Root Cause:** When `hydrateStaticToCtVal` restores a cached non-tagged enum (`!en.IsTagged`), it constructs a `ctInt` with `uint64(sd.VariantIdx)` instead of a `ctEnum` (or the variant's discriminant `en.Variants[sd.VariantIdx].Value`). Any explicit discriminant like `NotFound = 404` becomes `1`, and `ctVal.kind` changes from `ctEnum` to `ctInt`.
- **Fix:** Return `&ctVal{kind: ctEnum, ty: ty, en: en, variantIdx: sd.VariantIdx}, true` at `ide_cache.go:873-881` (matching `constValueToCtVal` at `comptime.go:10645`).

#### H8. `pkgConstCache` Loses Transitive `EmbeddedFiles`, Serving Permanently Stale Constants
- **Locations:** `internal/sema/comptime.go:3141-3155, 3217-3252`; `internal/sema/ide_cache.go:552-637, 974-1058`
- **Root Cause:** `evalComptimeTopVar` records `localEmbeds` only for `comp.embed_str`/`comp.embed_bytes` executed directly inside that `const`. When `const A = comp.embed_str("msg.txt")` is evaluated before `const B = A.len()`, `B` reads `A.Sym.ConstVal` directly without propagating `A`'s embed dependencies into `B`'s `localEmbeds`. Editing `msg.txt` invalidates `A` while `B` serves a stale cached value.
- **Fix:** Track per-symbol `embeds`/`attemptedEmbeds`, propagate them into `a.activeTopVarEmbeds`/`a.activeTopVarAttempted` whenever a top-level `const` is read (including cache hits), and validate them on `pkgConstCache` lookup.

#### H9. `typeParamHasBound` Matches Interface Bounds by Bare Name
- **Location:** `internal/sema/collections.go:31-42`
- **Root Cause:** `if b == ifc || b.Name == ifc.Name { return true }` ignores package identity, allowing a user-defined `define Equatable interface []` (or `Hashable`/`Copyable`) to satisfy internal checks against `std/core`'s interfaces.
- **Fix:** Compare interface identity (`b.Equals(ifc)` or `b == ifc`), removing the bare `b.Name == ifc.Name` fallback.

#### H10. `typeExprFromInterfaceType` Drops Module Qualification for Generic `Self`-Containing Types (`H7` Residual)
- **Location:** `internal/sema/derivable.go:762-783`
- **Root Cause:** For generic `*types.Struct` or `*types.Enum` containing `Self` in `TypeArgs`, `typeExprFromInterfaceType` returns `&ast.NamedType{Name: v.Name, TypeArgs: args}` with `Module: ""` and no `synthTypeExprs` binding, breaking cross-package `@derive` when the generic type is not imported unqualified into the deriving module.
- **Fix:** Resolve the defining module alias or store a `synthGenericTypeExprs` binding pointing to the generic template.

#### H11. `lowlight expand` Leaves Unbound Type Parameters `T` Inside Generic Specialization Bodies (`H12` Residual)
- **Location:** `internal/sema/expand.go:507-635` (and `expandExprWithBM` at `712, 745, 864, 875, 932, 995, 1074, 1095-1098, 1114`)
- **Root Cause:** `prependSpecTypeSubst` only emits `const N = ...` for `*types.ConstValue` parameters and never substitutes non-const type parameters (`T`) inside body type expressions (`VarStmt.Type`, `StructLit.TypeArgs`, `CallExpr.TypeArgs`, `MemberExpr.BaseTypeArgs`, `EvalType`, nested `FuncLit` signatures).
- **Fix:** Pass `fi.TypeSubst` into `astExpander` while expanding a specialization body and substitute matching `ast.NamedType` references via `ex.typeToASTTypeExpr`.

### LSP, Driver, `docgen`, & `manifest` (`H12`–`H16`)

#### H12. `comp.*` and `type.*` Still Have Zero LSP Signature Help (`H14` Residual)
- **Location:** `internal/lsp/features.go:2616-2739`
- **Root Cause:** `computeSignatureHelp` Case 1 rejects `token.KwType` (`type` is not `token.Ident`) and never checks `recvIdent == "comp" || recvIdent == "type"` against `LookupBuiltinFunc(recvIdent + "." + calleeName)`.
- **Fix:** Accept `token.KwType` at `features.go:2616` and look up `LookupBuiltinFunc(recvIdent + "." + calleeName)` before `mod.Aliased`.

#### H13. `code_actions.go` and `navigation.go` AST Walkers Skip `ComptimeExpr`, `DeclStmt`, and `TopComptimeIfDecl` (`H13` Residual)
- **Locations:** `internal/lsp/code_actions.go:1122, 1342, 1530-1547, 1618, 1828, 1998-2067, 2332-2338, 2422, 2482, 2537, 2591-2655`; `internal/lsp/navigation.go:231-285, 537-605`
- **Root Cause:** `navigation.go` omits `*ast.ComptimeExpr` from folding and selection ranges; `code_actions.go` omits `*ast.ComptimeExpr`, `*ast.DeclStmt`, and most `*ast.TopComptimeIfDecl` handling, returning empty actions inside `comptime { ... }` blocks and local declarations.
- **Fix:** Add `*ast.ComptimeExpr` to `navigation.go`, and add `*ast.ComptimeExpr`, `*ast.DeclStmt`, and `*ast.TopComptimeIfDecl` (or `mod.ActiveDecls()`) across `code_actions.go`.

#### H14. `manifest.Resolve` Ignores `[build].target`, Breaking Target-Scoped Dependency Resolution (`H17(3)` Residual)
- **Locations:** `internal/manifest/resolve.go:63-65`; `cmd/lowlight/pkg.go:564, 633, 699, 765`
- **Root Cause:** When `opts.Target.OS == ""`, `manifest.Resolve` falls back directly to `ParseTarget("")` (host) instead of checking `ctx.ActiveManifest.Build.Target`, causing `lowlight fetch`, `add`, `update`, and `vendor` to ignore `[build].target`.
- **Fix:** Fall back to `ParseTarget(ctx.ActiveManifest.Build.Target)` when `ctx.ActiveManifest != nil && ctx.ActiveManifest.Build.Target != ""`.

#### H15. `docgen` Omits `ConstVal`/`ConstFail`, Discards `p.Funcs`, and False-Flags Inactive `comptime if` Links (`H15`/`M7` Residuals)
- **Locations:** `internal/docgen/docgen.go:115-150, 388-394`; `internal/docgen/links.go:44-60, 568-574`; `internal/docgen/markdown_out.go:163-210`
- **Root Cause:** (1) `SymbolEntry` and `markdown_out.go` never capture or render evaluated `ConstVal` or `FuncInstance.ConstFail` downgrade status; (2) `docgen.Load` discards `p.Funcs` for every disconnected module after `files[0]`; (3) `ValidateLinks` walks all branches of `TopComptimeIfDecl` while `BuildSymbolIndex` indexes only `m.ActiveDecls()`, false-flagging links in inactive branches.
- **Fix:** Merge `p.Funcs` in `docgen.Load`, populate/render `ConstVal` and `ConstFail`, and walk only `ActiveDecls()` in `ValidateLinks` for checked modules.

#### H16. `manifest/target.go` Endianness, 32-Bit `PtrSize`, and `MatchesSelector` Bugs (`M12` Unfixed)
- **Location:** `internal/manifest/target.go:56, 96-99, 141-155, 248-270`
- **Root Cause:** (1) `isBigEndianTriple` matches any `-`-segment ending in `"eb"` (e.g. `wasm32-web-wasi` becomes big-endian), and `ParseTarget("")` hardcodes `"little"` instead of checking `runtime.GOARCH`; (2) `ptrSize` assigns `8` to 32-bit arches (`arm`, `mips`, `riscv32`, `ppc`); (3) `MatchesSelector` fails on aliases (`x86_64`, `aarch64`, `macos`), underscore `os_arch` (`linux_amd64`), and `unix-amd64`, and falsely matches when both sides are `unknown`.
- **Fix:** Restrict `isBigEndianTriple` to the arch token (and check `runtime.GOARCH` for host); handle 32-bit arches in `ptrSize`; normalize selectors via `normalizeOS`/`normalizeArch`, split `_`/`-` pairs, and reject `unknown` matches.

### Stdlib & Documentation (`H17`–`H20`)

#### H17. `std/json/json.ll` Serializes `float` and Sized Integers as JSON Strings
- **Location:** `std/json/json.ll:987-1001`
- **Root Cause:** Copy-paste from `char.to_json` (`:985`): `float.to_json` and `u8`/`u16`/`u32`/`u64`/`i8`/`i16`/`i32.to_json` return `Json.string(self.to_string())` instead of `Json.number(...)`. `(3.14).to_json().to_string()` returns `"\"3.14\""`.
- **Fix:** Return `Json.number(Number.float(self))` for `float` (handling non-finite values) and `Json.number(Number.int(int(self)))` for sized integers.

#### H18. `std/math/math.ll` `atan2`, `asin`, and `acos` Return `0.0` on `NaN` (and `NaN` on `(±Inf, ±Inf)`)
- **Location:** `std/math/math.ll:653-676`
- **Root Cause:** `atan2(y, x)` has no `is_nan` guard and falls through to `0.0` when all ordered comparisons are false; `asin`/`acos` delegate to `atan2` without checking `is_nan(x)`. `atan2(INF, INF)` computes `atan(INF / INF) = NaN` instead of `PI / 4`.
- **Fix:** Add `if(is_nan(x) or is_nan(y)): func <- NAN` and `is_inf(x) and is_inf(y)` quadrant handling (`±PI/4`, `±3*PI/4`) at the top of `atan2`, plus `is_nan(x)` guards in `asin` and `acos`.

#### H19. `std/strfmt/strfmt.ll` `pad_int_zeros` Emits `"00-5"` for Negative Numbers (Breaking `std/time/time.ll`)
- **Location:** `std/strfmt/strfmt.ll:148-156` (propagating to `std/time/time.ll:763, 766, 869, 882, 894, 907, 915, 925, 937, 949, 961, 971, 989, 1061, 1076`)
- **Root Cause:** `pad_int_zeros(val, width)` prepends `'0'` in front of `"$val"`, placing zeros before `'-'`. Negative years in `DateTime` (valid down to `MIN_YEAR = -999999`) format as `"00-5-01-01"`, and `self.year % 100` is also negative for two-digit year fields.
- **Fix:** Extract the leading `'-'` before zero-padding (handling `INT64_MIN`), and use `abs(self.year) % 100` in `std/time/time.ll`.

#### H20. `README.md` Uses Removed Pre-v1.0 Syntax and Stale CLI Reference
- **Location:** `README.md:60-158`
- **Root Cause:** Lines `118-146` use removed `->` function arrows and braceless `if` syntax that fail to parse; lines `60-82` omit `expand`, `check --all-targets`, `fmt`, `doc`, and all `pkg` subcommands; lines `108-110` omit `const`/comptime; line `158` references `std/pool.ll` instead of `std/pool/pool.ll`.
- **Fix:** Update code snippets to current v1.0 syntax, sync the CLI block with `cmd/lowlight/main.go:618-661`, add `const`/comptime highlights, and fix `std/pool/pool.ll`.

---

## Part 3 — Medium-Severity Findings

### IR & Backends (`M1`–`M5`)

- **M1 — `ll_str_ensure_owned_cap` `cap <= 0` buffer-overflow trap & LLVM `cap == 0` check (`internal/codegen/runtime_h.go:379-399`; `internal/codegen/llvmgen_runtime.go:847-895, 3489`):** Sizes `new_cap` solely from `needed`, then copies `s->len` bytes + `'\0'` on `cap <= 0` (overflowing if `needed < s->len + 1`). LLVM also checks `icmp eq i64 %cap, 0` instead of `icmp sle i64 %cap, 0` in both `ll_str_ensure_owned_cap` and `ll_vec_ensure_owned_cap`. Clamp `needed` to `>= s->len + 1` on `cap <= 0` and use `icmp sle`.
- **M2 — Bare `Name == "List"` / `"Array"` checks in IR & codegen (`internal/ir/ir.go:386`; `lower_expr.go:554, 834, 848`; `lower_ops.go:2123, 2154`; `cgen.go:187, 271, 1696`; `llvmgen.go:450`; `split.go:292`):** User-defined structs named `List` or `Array` get rewritten to `ll_vec_T`. Gate on `st.Lang == "list"` / core-package identity.
- **M3 — Zero-length StackArray `[0: T]` non-standard C11 `data[0]` & wrong `is_empty()` (`internal/codegen/cgen.go:296, 2612-2614`; `internal/ir/lower_calls.go:999-1000`):** `cgen.go:296` emits non-standard `T data[0];` (ISO C11 §6.7.6.2 violation), and `lower_calls.go:1000` hardcodes `arr.is_empty` to `false` instead of `arrTy.Size == 0`.
- **M4 — Unchecked `*types.Struct` type assertions in `lowerLValueAddrMode` (`internal/ir/lower_expr.go:627, 703, 760`):** Panics when taking a mutable lvalue address of a field on a `distinct` struct type. Unwrap with `types.UnwrapDistinct(...)`.
- **M5 — Inclusive slice `s[lo..=hi]` signed `hi + 1` overflow & asymmetric float `min`/`max` on `NaN` (`internal/ir/lower_ops.go:2218-2220, 2248-2250, 2286-2288`; `internal/ir/lower_calls.go:603-621`):** `hi == INT64_MAX` wraps `hi + 1` to `INT64_MIN`; float `min`/`max` lower to `if (ta < tb) ta else tb` (`min(NaN, 1.0) == 1.0`, `min(1.0, NaN) == NaN`).

### Sema, Comptime, Parser, & Formatter (`M6`–`M12`)

- **M6 — `validateCrossVal` bypasses `elemTy` validation on `listStructBytes` (`H3` residual, `internal/sema/comptime.go:3454-3457, 3522-3525`):** Returns `""` immediately when `listStructBytes(val)` succeeds, skipping `validateCrossTypeOnly(elemTy, seen)`.
- **M7 — `evalCompEmbed` emits fatal `diag.Error` on IDE memory cap (`C8` residual, `internal/sema/comptime.go:8932, 8964, 8974`):** Uses `abortSig(...)` (`isIDECap: false`) instead of `isIDECap: s.ideMemCapped`.
- **M8 — `isStdLibFile` false-positives on user directories named `std/` (`H4` residual, `internal/sema/comptime.go:660-673, 706`):** Still matches substring `"/std/"` instead of checking `fr.mod.Pkg.IsStd` / `s.a.Prog.StdDir`.
- **M9 — `dropValue` on custom-`Drop` `Distinct` drops stale `val` instead of `cur` (`H5` residual, `internal/sema/comptime.go:2685-2702`):** Line `2699` passes `val` instead of mutated `cur`.
- **M10 — `expand.go` discards values in general `comptime for` and skips multi-case `comptime match` bindings (`M6` residual, `internal/sema/expand.go:849-858, 1243-1282`):** Non-array/list/struct collecting `comptime for` emits discarded `*ast.ExprStmt`s; `extractMatchArmConstStmts` bails out when `len(arm.Cases) != 1`.
- **M11 — `isBracketIndexableType` matches bare user struct names `List`/`Array` (`internal/sema/check_calls.go:84-87`):** Check `v.Lang == "list" || v.Lang == "array"` instead of `v.Name`.
- **M12 — Parser strips const receiver type params (`M11(3)` unfixed) & formatter quotes underscored attribute ints (`internal/parser/parser.go:853-862`; `internal/format/printer.go:648-680`):** `MethodDecl` silently discards `t.IsConst`/`t.ConstType`; `printAttributes` uses `isPlainIntLit` (digits only), corrupting multi-line `@comptime_limit(steps: 1_000_000)` into `steps: "1_000_000"`.

### LSP, Driver, & Editors (`M13`–`M19`)

- **M13 — `completeTypeNames` offers value `comp.TARGET`, and `let x: comp.|` fails (`H14(3)` residual, `internal/lsp/completion.go:1473-1497`; `builtins.go:333`):** Skip `KindVariable` in `completeTypeNames` and handle `comp.` in type-annotation context.
- **M14 — `DiagnosticRelatedInformation` drops empty-span notes and ignores `s.docURIs` (`M5(2)` residual, `internal/lsp/server.go:867-891, 963`):** Append empty-span related notes to `fullMsg` and resolve URIs through `s.docURIs` before `PathToURI`.
- **M15 — LSP `server.go` invalidation, watcher sync, and FIFO eviction bugs (`M4` residuals, `internal/lsp/server.go:1143-1212, 1283-1294, 1310-1331`):** `getOrCheckProgram` skips `syncEmbeddedFileWatchers`; `invalidateDependentsLocked` scans only `EntryMod.File.Decls` instead of `ActiveDecls()` across `p.Modules` and scopes editor-saved `lowlight.toml` only to subdirectories; `storeCachedProgLocked` drops `abs` from `cachedProgOrder` when `oldest == abs`.
- **M16 — Target switcher protocol mismatch & VS Code premature setting write (`internal/lsp/server.go:204, 758-765`; `editors/vscode/lowlight/extension.js:2084-2099`):** No `lowlight/setTarget` custom LSP request (only `workspace/executeCommand`), and VS Code writes `cfg.update('target', nextTriple)` *before* server validation, persisting invalid triples to `settings.json`.
- **M17 — `driver.Check` bundles warnings into `CompileError` (`M8(3)` unfixed, `internal/driver/driver.go:391-395`):** Separate warnings from errors to match `CheckAllTargets` (`driver/expand.go:185-208`).
- **M18 — JetBrains plugin lacks `comp.*`/`type.*` highlighting and expands on-disk files only (`H18` residual, `editors/jetbrains/.../LowlightLexer.kt:33-42`, `LowlightRunActions.kt:196-218`):** Keeps stale bare `size_of`/`align_of`/`is_plain`, omits `comp.*`/`type.*`, and shells out to `lowlight expand` on disk instead of `lowlight/expandDocument`.
- **M19 — Neovim `LowlightIndent` omits `const`/`comptime` and `lowlight.vim` cross-matches `comp.*`/`type.*` (`H18` residual, `editors/nvim/init.lua:538-540`; `syntax/lowlight.vim:55-58`):** Add `const`/`comptime` to top-level indent reset and split `comp\.` vs `type\.` syntax patterns.

### Stdlib, Docs, & Website (`M20`–`M24`)

- **M20 — `internal/site/highlight.go:199-203` corrupts non-ASCII UTF-8 bytes into Latin-1 mojibake:** `highlightRegex` (used for `toml`, `bash`/`sh`/`console`, `ebnf`) converts single bytes via `string(code[i])`, corrupting multi-byte UTF-8 characters like `—` or `→`. Decode runes with `utf8.DecodeRuneInString`.
- **M21 — `std/http/http.ll:873, 376, 380` silent fallback on malformed HTTP status codes and URL ports:** `Response.parse` falls back to `200` on garbage status codes (`HTTP/1.1 bogus OK`); `parse_url` accepts `0x50` / negative ports and silently falls back to `scheme_port` on invalid ports. Parse base-10 and validate ranges (`100..=999` / `1..=65535`).
- **M22 — `std/strfmt/strfmt.ll:49-90` `float.format_commas` corrupts scientific notation:** `(1.0e20).format_commas(-1)` turns `"1e+20"` into `"1e,+20"`. Bypass grouping for non-finite strings or strings containing `'e'`/`'E'`.
- **M23 — `std/time/time.ll:478-480` `DateTime.new(..., is_local: true)` shifts by 1 hour near DST transitions:** Queries `_query_local_tz(utc_sec)` once instead of re-querying at `utc_sec - off` before building the epoch.
- **M24 — Documentation omissions & discrepancies vs compiler implementation:**
  - `@comptime_limit` omits `unroll:` across `SPECIFICATION.md:452, 1203`, `COMPTIME_DESIGN.md:198`, `CONVENTIONS.md:124`, and `website/content/guides/comptime.md:33` (implemented in `internal/sema/types_pass.go:277-291`).
  - `COMPTIME_DESIGN.md:80` uses non-existent `const fn` instead of `const f = fn(...)`.
  - `website/content/ref/cli.md:39` omits `expand` from `--workspace`-capable commands (`cmd/lowlight/main.go:83-107`).
  - `website/content/guides/comptime.md:106-115` omits `comp.underlying_of[T]()` and `d.underlying()` (`internal/sema/comptime.go:9170, 9775`).

---

## Part 4 — Low-Severity & Cleanup Findings

- **L1 (`L1` residual dead backend code):** Remove unused `emitCopyVal` composite branches (`internal/codegen/llvmgen.go:1819-1917`), pre-Phase-6 `ll_set_insert__`/`remove__`/`ll_map_insert__`/`remove__` interceptors (`llvmgen.go:3722-3764`), and unconditional `_hash_mix_u64` / protocol-method pulls in `internal/codegen/split.go:213-219, 270-276`.
- **L2 (Test-mode leak on non-Copyable vector view panic):** `internal/codegen/llvmgen_runtime.go:3499, 3525-3530` allocates `%nd` before checking Copyable and calling `@ll_panic_cstr`, leaking `%nd` under `longjmp` in test mode.
- **L3 (Double step/memory charge in `evalCompElemsOf`):** `internal/sema/comptime.go:10916-10935` charges `StackArray` elements twice.
- **L4 (Lexer `popDelim` ASI fragility, `L8` unfixed):** `internal/lexer/lexer.go:135-139` leaves `l.delims` corrupted on a single stray `)` or `]`.
- **L5 (Formatter comment before braced loop `else:`, `L8` unfixed):** `internal/format/printer.go:1312-1322, 2786-2808` misaligns `else:` when a comment precedes a braced loop body.
- **L6 (Sema hygiene & lock contention):** `lookupIDEProgCache` (`internal/sema/ide_cache.go:367-461`) holds global `ideProgMu` across synchronous disk I/O; `supportsEqVisited` (`internal/types/types.go:1262-1283`) allocates an unused `seen` map; `nominalTypeToValueExpr` (`internal/sema/expand.go:1678, 1697`) has an unused `typeArgs` param.
- **L7 (`DocumentSymbol` hardcodes `"bind"`, `L5(1)` unfixed):** `internal/lsp/features.go:2464-2467` labels top-level `const` and `let` as `"bind"`.
- **L8 (`MatchesTargetSuffix` omits `x86_64`/`aarch64`, `L8(4)` unfixed):** `internal/manifest/target.go:35-43, 285-325` omits `x86_64` and `aarch64` from `knownArch` (file-suffix filtering was intentionally retained in Phase 8).
- **L9 (Driver/CLI minor polish, `L7` residuals):** `collectObjCacheInputs` (`internal/driver/incremental.go:100-156`) misses `-isystem`/`-iquote` and transitive `#include`s; `EmitC`/`EmitLLVM`/`Expand` call `ResolveOptions` twice (`driver.go:400, 422`, `expand.go:32, 64`); `cmd/lowlight/main.go:169, 291` prints a double newline on `CompileError`.
- **L10 (`ideEntryValid` & LSP shutdown):** `internal/sema/ide_cache.go:396-402` misses a newly created `lowlight.toml` when `projectRoot` is supplied.
- **L11 (`std/math/math.ll` `-0.0` sign & dead helper):** `abs_float(-0.0)` (`:39-40`) returns `-0.0`, `atan(-0.0)` (`:645`) returns `+0.0`, and `_reduce_angle` (`:558-564`) is unused dead code.
- **L12 (`std/` `const` stragglers & leaked helper):** `SEEK_SET`/`SEEK_CUR`/`SEEK_END` (`std/fs/fs.ll:42-48`) and `_T` (`std/collections/btree_map.ll:18`) are still `bind`; pure `std/http` helpers (`default_port`, `url_encode`, `url_decode`, `header_name_eq`, `is_redirect`, etc.) can be `const`; `std/http/http.ll:534` leaks unprefixed `string_from_byte`.
- **L13 (`std/strfmt/strfmt.ll:236-245` UTF-8 split):** `string.truncate_with` slices at a raw byte offset `self[0..keep]`, potentially splitting multi-byte UTF-8 sequences.
- **L14 (`internal/site/highlight.go:33-35` & `examples.go:169-178`):** `looksLikeLowlight` omits `"const "` and `"comptime "`; `examplesIndexBody` emits duplicate `<h2 id="...">` headings if category orders become non-contiguous; `parseExample` ignores `Summary:`.
- **L15 (Host-dependent golden output):** `website/examples/66-comptime-generics-and-targets.out` hardcodes `64-bit little-endian`, which will fail example tests on 32-bit or big-endian hosts.

---

## Recommended Fix Sequence

1. **PR 1 — Memory Safety, Soundness, & Backend Correctness:** Fix **C1** (`@packed` `if (e! as v)` UAF/double-free), **C2** (`isAddressable` for `List`/`Array`/`Tuple`), **C3** (missing `lowerLValueAddrMut` CoW promotion), **C4** (`ContainsArenaRef` for collections/`*Ptr`), **C5** (LLVM `bool` casts), and **H1–H6** (`and`/`or` custom-drop temps, remaining `@packed` bypasses, void `comptime for else`, `as_variant`, `INT64_MIN` discriminants, `tag == 0` drop).
2. **PR 2 — Sema, IDE Cache, & `expand`:** Fix **H7–H11** (`ide_cache.go` non-tagged `StaticEnum` & transitive embeds, `typeParamHasBound`, `derivable.go` generic `Self` qualification, `expand.go` body type-param substitution) and **M6–M12**.
3. **PR 3 — Website, Stdlib, & Docs:** Fix **C6** (`site.go` relative `.html` links), **H17–H20** (`std/json` numbers, `std/math` `NaN`/`Inf`, `std/strfmt` negative zero-padding, `README.md`), and **M20–M24**.
4. **PR 4 — LSP, Driver, `docgen`, `manifest`, & Editors:** Fix **H12–H16** (`comp.*`/`type.*` signature help, `code_actions`/`navigation` walkers, `manifest.Resolve` `[build].target`, `docgen` `ConstVal`/`ConstFail`/inactive links, `target.go`), **M13–M19**, and **L1–L15**.
