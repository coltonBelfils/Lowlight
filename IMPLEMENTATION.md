# Lowlight Implementation Guide: Architecture, Runtime, & Toolchain

**Implementation Targets:** Direct LLVM IR Backend (Default) & Portable ISO C11 Codegen  
**Compiler Implementation Language:** Go (Standard Library Only, Zero 3rd-Party Dependencies)  
**Document Status:** Complete Implementation Specification  

---

## 1. Overview & Architectural Philosophy

The canonical implementation of the Lowlight language is an optimizing compiler and developer toolchain written in Go. It compiles Lowlight source files (`.ll`) directly to portable **LLVM IR** (the default high-performance path) or into single-translation-unit **ISO C11** source code (for maximum portability and inspection), which is then assembled into native machine binaries via Clang or any system C compiler (such as GCC).

The architectural philosophy of this implementation centers on four strict tenets:

1. **Zero External Dependencies:** The entire Lowlight compiler, standard library, Language Server Protocol (LSP) server, and VS Code extension require zero third-party Go packages and zero NPM dependencies. The toolchain compiles with standard Go 1.22+ and runs everywhere.
2. **Deterministic, Hermetic Compilation:** The compilation process is entirely self-contained. The compiler directly emits LLVM IR modules with explicit data layouts and target triples, and the C code generator bundles its own minimal, header-only runtime (`runtime_h.go`), requiring no external shared libraries or runtime daemons. Dynamic capabilities (such as TLS via OpenSSL) load dynamically at runtime via `dlopen`/`dlsym` without build-time header dependencies.
3. **Strict Memory & UB Verification:** The compiler and its test suite enforce zero undefined behavior and zero memory leaks. Every end-to-end test compiles with Clang's AddressSanitizer (`-fsanitize=address,undefined`) and executes with runtime leak detection enabled (`LOWLIGHT_CHECK_LEAKS=1`), verifying exact 0-leak heap balance upon program termination across both LLVM and C11 backends.
4. **Safety Traps in All Optimization Modes:** Unlike standard C compilers that treat boundary violations as undefined behavior under optimization, Lowlight emits explicit trap guards that are strictly preserved in both debug (`-O0`) and release (`-O2`) modes. Bounds violations, division by zero, and invalid bit-shifts always trap deterministically.

---

## 2. Repository Layout & Package Architecture

The compiler codebase is structured into cleanly decoupled packages under `internal/`, with entry points in `cmd/` and tooling in `editors/`:

```
Lowlight/
├── cmd/
│   ├── lowlight/                  # Main CLI (main.go, pkg.go, fmt.go, doc.go)
│   └── lowlight-site/             # Website generator (`go run ./cmd/lowlight-site`)
├── internal/
│   ├── diag/                      # Source positions, spans, error reporting, structured codes
│   ├── token/                     # Token definitions, keywords, operator precedence
│   ├── lexer/                     # UTF-8 tokenizer & Automatic Semicolon Insertion (ASI)
│   ├── ast/                       # Abstract Syntax Tree node definitions
│   ├── parser/                    # Recursive-descent & Pratt expression parser
│   ├── types/                     # Semantic type system definitions & Plain/Resource logic
│   ├── manifest/                  # Zero-dep TOML parser/editor, lowlight.toml/lock, SemVer MVS, HTTPS/SHA-256 cache & vendor
│   ├── sema/                      # Package loader, comptime interpreter/expansion, type/borrow/move checking
│   ├── ir/                        # Mid-Level Intermediate Representation (MIR) & static data lowering
│   ├── codegen/                   # Direct LLVM IR (llvmgen.go), ISO C11 (cgen.go), & two-phase split units (split.go)
│   ├── driver/                    # Manifest orchestration, `lowlight expand`/`--all-targets`, two-phase `.o` cache, test runner
│   ├── format/                    # Source formatter (`.lowlightfmt` + `[format]` in `lowlight.toml`)
│   ├── docgen/                    # Doc-comment symbol index, intra-doc link resolution/validation, Markdown output
│   ├── markdown/                  # Dependency-free Markdown renderer (blocks, GFM tables, doc-link hooks)
│   ├── site/                      # Static documentation sites: `lowlight doc` package pages and the Lowlight website
│   └── lsp/                       # Built-in Language Server Protocol (LSP 3.17) server
├── compiler/                      # Self-hosted compiler port in progress (`diag.ll`, `token.ll`; `testdata/` holds Go-parity goldens)
├── std/                           # Standard library package directories (`std/<pkg>/`)
│   ├── core/                      # Implicit prelude (`core.ll`, `interfaces.ll`, `comp.ll`, `target.ll`, `tuples.ll`, collections, `result.ll`, `error.ll`, `primitives.ll`)
│   ├── derive/                    # Generic `@derivable` implementations (`Equatable`, `Comparable`, `Hashable`, `Copyable`, `Printable`)
│   ├── chars/                     # Character classification & UTF-8 helpers (`const`)
│   ├── strings/                   # Extended string searching, splitting, trimming, and transformations (`const`)
│   ├── fs/                        # File system operations (`File`, `read_file`, `write_file`, `exists`)
│   ├── os/                        # OS processes, environment, and paths
│   ├── process/                   # `Command`: run programs directly (fork/execve), args, cwd, env
│   ├── io/                        # `Reader`, `Writer`, `Seeker`, `Closer`; `copy`, `read_all`, `write_all`
│   ├── flag/                      # Command-line flag parsing (`FlagSet`, `Flags`)
│   ├── math/                      # Math functions and constants (`const PI`, `E`, `INF`, `NAN`, trig, rounding)
│   ├── pool/                      # Safe generational handle pool (`Pool[T]`, `Handle[T]`)
│   ├── sort/                      # In-place sorting, comparators, binary search
│   ├── strconv/                   # Overflow-checked integer and float parsing/formatting (`const`)
│   ├── strfmt/                    # String and number formatting utilities (`const`)
│   ├── time/                      # `Instant`, `Duration`, `DateTime` engine (pure calendar/formatting `const`)
│   ├── unicode/                   # Full Unicode case mapping & folding (`const` tables generated by `gen_tables.py`)
│   ├── net/                       # TCP stream, listener, and socketpair networking
│   ├── http/                      # Full HTTP/1.1 and HTTPS client/server stack
│   ├── json/                      # JSON values (hand-written, work in progress)
│   └── test/                      # `@test` assertion & diff helpers
├── editors/
│   ├── vscode/                    # Zero-NPM VS Code / Cursor extension with test controller
│   ├── nvim/                      # Neovim syntax, indentation, LSP attach, neotest adapter
│   └── jetbrains/                 # IntelliJ-platform plugin (native LSP or LSP4IJ, test runner)
├── website/                       # Website content (Markdown) and Lowlight by Example programs
├── tests/                         # E2E test suites, ASan/UBSan harness, package & unit tests
└── benchmarks/                    # Benchmark suite (fib, sieve, mandelbrot, matmul)
```

### Compiler Pipeline Flow

```
                      +-----------------------------+
                      |   Lowlight Source (*.ll)    |
                      +-----------------------------+
                                     |
                                     v
                      +-----------------------------+
                      |      internal/lexer         |  Two-pass scanning &
                      |   (Tokenization & ASI)      |  delimiter-stack ASI
                      +-----------------------------+
                                     |
                                     v
                      +-----------------------------+
                      |      internal/parser        |  Pratt parsing &
                      |     (AST Construction)      |  speculative lookahead
                      +-----------------------------+
                                     |
                                     v
                      +-----------------------------+
                      |      internal/sema          |  5-stage header analysis,
                      | (Type Checking & Analysis)  |  monomorphization, borrow
                      +-----------------------------+  & affine move checking
                                     |
                                     v
                      +-----------------------------+
                      |       internal/ir           |  Topological sort, C naming,
                      |     (MIR Lowering)          |  LIFO drop lowering,
                      +-----------------------------+  closure envs & vtables
                                     |
                                     +-----------------------+
                                     |                       |
                                     v                       v
                      +-----------------------------+ +-----------------------------+
                      |     internal/codegen        | |     internal/codegen        |
                      |   (Direct LLVM IR Gen)      | |     (ISO C11 Emitter)       |
                      +-----------------------------+ +-----------------------------+
                                     |                               |
                                     v                               v
                      +-----------------------------+ +-----------------------------+
                      |      Clang / LLVM           | |      System C Compiler      |
                      |   (Target machine code)     | |    (Clang / GCC / MSVC)     |
                      +-----------------------------+ +-----------------------------+
                                     |                               |
                                     +---------------+---------------+
                                                     |
                                                     v
                                      +-----------------------------+
                                      |    Native Executable / OS   |
                                      +-----------------------------+
```
```

---

## 3. Frontend Subsystems

### 3.1 Diagnostics (`internal/diag`)

Error reporting is centralized in `internal/diag`. The `Reporter` records errors, warnings, and hints. Each diagnostic captures:
- `Span`: Start and End positions (`diag.Pos`), recording byte offset, line number, and column number.
- `Message`: Human-readable error description.
- `Hint`: Optional suggested fix or explanation (e.g., `"prefix the argument with '&'"`).

The reporter prints ANSI-colorized snippets with line numbers, source excerpts, and caret (`^---`) underlines pinpointing the exact offending token span.

**Focused spans (`internal/sema/diag_focus.go`).** A type mismatch underlines the smallest sub-expression that has the wrong type (the branch of an `if`, the arm of a `match`, the operand of an operator) rather than the whole expression, and a non-exhaustive `match` or result chain underlines only its header up to the colon. The language server reports the same spans.

### 3.2 Lexer & Automatic Semicolon Insertion (`internal/lexer`)

Lexical analysis operates in two distinct passes:

#### Pass 1: Raw Scanning
- Reads UTF-8 source bytes.
- Identifies single-line comments (`//`) and multi-line comments (`/* ... */`).
- Scans identifiers and joins name suffixes: a `?` directly after an identifier becomes part of it (an `OptIdent`) unless it begins `??`; a `!` directly after an identifier becomes part of it unless it begins `!=` (Lowlight has no prefix `!`, so `cfg!.is_ok()` and `a!=b` are both unambiguous).
- Scans numeric literals: decimal, hexadecimal (`0x`), and binary (`0b`).
- Handles string literals and expands escape codes (`\n`, `\r`, `\t`, `\\`, `\'`, `\"`, `\0`, `\xHH`, `\u{HEX}`, `\$`).
- Identifies string interpolation (`$ident`, `$self`, and `${expr}`). Inside `${...}`, the lexer pushes an interpolation delimiter onto its delimiter stack.
- Disambiguates `<-`: lexed as `token.Unwind` if bounded by whitespace or delimiters; otherwise lexed as relational `<` followed by unary `-`.

#### Pass 2: Delimiter-Stack ASI Engine
The lexer maintains a delimiter stack tracking open `{`, `(`, `[`, `#[`, and `${`:
- The variable `blockLevelAfter` is true only when the stack is empty or the top element is `{`.
- On encountering a newline or EOF when `blockLevelAfter` is true, the lexer inspects the previous token. If it is a value-ending token (identifier, literal, `)`, `]`, `}`, `none`, `true`, `false`, `self`, `Self`, `<-`) and the following token is not a continuation token (`else`, `when`, `.`, `?.`), it emits a synthetic `token.AutoSemi`.
- The parser inspects the token kind: explicit `token.Semi` discards block tail values (yielding `void`), whereas `token.AutoSemi` preserves block tail return expressions.

### 3.3 Parser & AST (`internal/ast`, `internal/parser`)

**`@derive` & `@derivable` (`internal/sema/derivable.go`, `std/derive/derive.ll`, `std/core/tuples.ll`).** Interfaces declare `@derivable(method: impl_path, ...)` pointing to generic Lowlight functions using compile-time reflection (`comp.kind_of`, `comp.fields_of`, `comp.variants_of`, `comp.elems_of`, `v.field(f)`, `variant_index`, `make_variant`, etc.). When a `struct`, `enum`, or `result` carries `@derive(...)`, `internal/sema/derivable.go` attaches synthetic method instantiations (`Type.eq = derive.eq[Type]`, or custom user `@derivable` helpers) with private-member authorization (`@derive` bypass for `_` fields/variants) and upgrades each derived method to `const` whenever every field/variant operation it invokes is `const` (falling back to `bind` otherwise). Generic methods over `comp.elems_of[T]()` in `std/core/tuples.ll` provide tuple `eq`, `cmp`, `hash`, `copy`, and `to_string` directly in Lowlight instead of synthesized backend helpers.


The parser combines top-down recursive descent for declarations and control structures with a Pratt operator-precedence parser for expressions.

#### Speculative Lookahead
The parser resolves grammatical ambiguities with bounded lookahead and, where needed, backtracking with a temporary diagnostic reporter (`SPECIFICATION.md` §16 gives the normative rules):
1. **Square brackets after an expression** (`looksLikeStructLitFields`, `looksLikeGenericTypeArgs`): `Type[field: ...]` or `Type[]` on a capitalized name is a struct literal; a bracket that parses as a list of types followed by `(`, a struct literal, or `.name` is type arguments (`size_of[int]()`, `List[int].new()`); anything else is an index or slice.
2. **Parentheses** (`looksLikeFuncLit`): `(` followed by `)`, `name:` (other than a label before `{`, `for`, or `while`), or a receiver starts a function literal.
3. **Result chains** (`isResultChainStart`, `isChainDefaultAt`): after a postfix expression, `:` starts a chain only when followed by `when`, or by `default` and then `:`, `panic` (not a call), or failure patterns ending in `:`.
4. **Match arms** (`isMatchDefaultAt`): `default` begins the final arm when followed by `:` or by one pattern per subject and `:`; the `match` ends after that arm, so nested matches and chains never absorb an outer `match`'s arms.
5. **Empty collections:** `#[]` produces an `ast.EmptyHashLit`; semantic analysis decides between an empty set and an empty map from the expected type.

---

## 4. Semantic Analysis & Type System (`internal/sema`)

Semantic analysis is performed by `Analyzer`: a package loader followed by ordered declaration passes and body checking.

### 4.1 Semantic Passes & Directory-as-Package Loader

1. **Pass 1: Package Graph, Manifest Discovery, & File Filtering:**
   - **Directory-as-Package:** Inside a `lowlight.toml` project/workspace, `std/<pkg>/`, or directory target, all active `.ll` files in a directory compile into one shared `Package` namespace (`Types`, `Symbols`, `Generic*` maps aliased across sibling `*Module`s), enabling mutual cross-file recursion and package-wide `_` privacy while keeping `import` bindings file-scoped. Standalone `.ll` scripts outside manifests remain isolated single-file packages.
   - **Target Pruning & Test/Suffix Filtering:** Evaluates top-level `comptime if(comp.TARGET...)` against `comp.TARGET` before type/signature registration and drops untaken branches (disallowing `import` inside branches). Single-file `comptime if(comp.TARGET...)` is preferred for platform selection, while OS/arch suffix filtering (`_linux.ll`, `_darwin.ll`, `_windows.ll`, `_unix.ll`, `_amd64.ll`, `_arm64.ll`, `<stem>_<os>_<arch>.ll`) remains supported alongside `*_test.ll` exclusion outside `TestMode`.
   - **Strict Extensionless Qualified Imports & DAG Cycles:** Resolves extensionless directory imports (`"std/math"`, `"myapp/lexer"`, `"dep/subpkg"`, or relative `"./dir"` for standalone scripts), rejects `.ll` suffixes with migration hints, enforces unique per-file qualifiers (normalizing `-` to `_`), rejects importing binary (`main`) packages, enforces `[dev-dependencies]` isolation in production code, and reports full inter-package import cycle chains (`a -> b -> a`).
   - **Canonical `PackageID` Mangling:** Assigns collision-free sanitized C/LLVM prefixes derived from canonical `PackageID` + deterministic SHA-256 disambiguation so identically named directories (`a/util` vs `b/util`) never collide at link time.
2. **Declaration passes (`types_pass.go`):**
   - *1A, constants & early consts:* resolves target metadata (`comp.TARGET`) and evaluates constant expressions needed for array sizes, explicit enum values, and top-level `comptime if` conditions;
   - *1B, type headers:* registers every `struct`, `enum`, `result`, `interface`, and distinct type in every package, so declarations are order-independent;
   - *1C, type bodies:* resolves distinct bases, enum variants, result members (`checkResultDecl`: exactly one `value` member and at least one failure), interface signatures (`@derivable`), and struct fields;
   - *1D, recursion:* rejects types that contain themselves by value and marks structs reachable from themselves through `?T` as `BoxedOptional`;
   - *1E, signatures:* registers functions (`const` and `bind`), methods (including cross-package extension methods, rejecting duplicate method names with both sites reported), `@derive`-attached methods (`derivable.go`), constants, `@comptime_only` flags, and `extern` declarations, and enforces the `?`/`!` naming rules (`checkOptionalIdentRule`, `checkResultIdentRule`) and `_` privacy.
3. **Constant ordering & CTFE (`comptime.go`):** topologically orders `const` and `bind` initializers (reporting cycles with full chains), evaluates `const` initializers and generic const arguments (`[N: const Type]`) in the compile-time interpreter, and checks `@comptime_only` / runtime crossing rules.
4. **Body checking, worklist monomorphization, & comptime expansion:** type-checks every function and method body, evaluates `comptime` blocks/expressions, prunes local `comptime if` / `comptime match`, unrolls `comptime for` (including collecting `comptime for(...) T:`), evaluates `type.*` / `comp.*` reflection queries, tracks ownership (§4.3–4.5), checks exhaustiveness, and instantiates generic & const-generic templates on demand.

### 4.2 Worklist Monomorphization

Generic functions, structs, and enums are represented as AST templates (`GenericFuncTemplate`, `GenericStructTemplate`, `GenericEnumTemplate`).
- When a generic call or instantiation is encountered (e.g., `Result[string].value(...)` or `print_all[int](list)`), the analyzer computes concrete type arguments.
- It queries the cache (`Instantiations`). If not present, it creates a new concrete `FuncInstance` or `types.Struct`/`types.Enum`, assigns a mangled C name, adds it to the worklist, and type-checks the monomorphized body.
- **Recursion Depth Guard:** `const MaxMonomorphDepth = 128`. If nested generic instantiations exceed 128 levels, compilation aborts with a recursion limit error, preventing infinite compile-time expansion.

### 4.3 Move State Machine & Affine Tracking

The `funcChecker` maintains a `MoveState` for every local resource variable:
- **`MoveAlive`:** the variable owns its value.
- **`MoveMoved`:** the value was moved on every path; reads, borrows, and moves are errors until the variable is assigned again.
- **`MoveMaybeMoved`:** the value was moved on some paths; it is treated as unusable, but still destroyed on the paths where it was not moved.
- **Branch Merging:** at the join after `if`/`else`, `match`, and result chains, the incoming states are merged (moved everywhere gives `MoveMoved`, somewhere gives `MoveMaybeMoved`). Paths that end in `never` (an unwind, `panic`, `exit`) are excluded from the merge.
- **Fields:** a field can be moved out only of an `own self` receiver, which consumes `self`.
- **Loop Move Restrictions:** Moving an outer Resource variable inside a loop body without immediate reassignment is a compile error, as the second iteration would encounter an uninitialized value.

### 4.4 Borrow Exclusivity & Alias Checker

During call-site verification (`checkSignatureArgs`):
- For parameters marked `&T`, the caller must supply `&expr`. The analyzer evaluates `rootSymbolOfExpr(expr)` to find the underlying variable root.
- **Multiple Mutable Borrows:** If the same root symbol appears more than once as a mutable borrow in the same call (`foo(&x, &x)`), the call is rejected.
- **Read/Write Conflict:** If a variable is borrowed mutably (`&x`) while another argument reads or moves `x` (`foo(&x, x)`), the call is rejected unless `x` is a Plain type copied by value before the call executes.

### 4.5 Scoped Results: Lending & Escape Analysis

The rules for `scoped` (SPECIFICATION §7.6, §7.7) are driven by signatures: nothing in the compiler names `Arena`, `Ref` or `Scope`. The parser wraps a type after `scoped` as `ast.ScopedType`, with the names in its list as `Sources`, and `resolveParamType`/`resolveReturnType` unwrap it. `types.Func.From` (a `ParamSet`, the receiver first) says which parameters a `scoped` result is borrowed from, and `types.FuncParam.KeptBy` which ones keep a `scoped own cl()` parameter. `sema/sources.go` checks these lists once per declaration.

- **Lending (`fc.lent`, `fc.lend`).** A call with a `scoped` result lends each of its sources (`callSources`), in the mode of its parameter, until the end of the current block. `fc.lent` maps a root variable to `[]lendState`, each with a `path` (from `placePath`: field names, `[]` = any element, `*` = unknown step), and `lentAt(root, path, exclusiveOnly)` tests for overlap (one path is a prefix of the other). An `&self` lend is exclusive: reads are checked with their field path (`checkMemberExpr` and `checkCallExpr` record the syntactic path of a member chain's root identifier in `fc.readPaths` via `registerReadPath`, and the identifier check passes it to `checkSymReadableAt`), so `c.count` is readable while `c.shelf` is lent but `c.shelf.x`, `c.total()` and a bare `c` are not. A read-only lend is shared: `checkMutablePlaceImpl` (with the place's path), the move sites (whole variable, or the field's path for a field move) and the check of a reassignment reject mutation, moves and reassignment.
- **Lends that outlive their block.** Three things make a lend last longer than the block it was made in. `noteStored` and `keepLent` (`sema/stored_tethers.go`) extend a parameter's lends when a value made from it leaves its block, which only values made from a returnable parameter can do. `keepClosures` (below) lends what a kept closure borrows until its keeper ends. References (`Ref[T]`) are left to the link pass: `checkHolds` (`sema/link_holds.go`) compares every store of a reference (`linkHold`: from the store until the end of what it was stored in) with the changes and moves that `noteUse` recorded in `BodyMaps.Changes`.
- **`&` bindings (`fc.lendToBinding`).** `for(&v in xs)`, `if(&x?)` and `when a(&p)` lend the borrowed place exclusively to the binding for its block, so nothing else may use it meanwhile (§7.4), not even to read; sibling fields stay usable.
- **Loop-carried borrows (`loop_borrows.go`).** A loop body is checked once, so each open loop records the uses that lends could conflict with (`noteUse`). When the body ends, `checkLoopCarried` reports those that conflict with a lend the body made and that outlives it, since the next iteration starts with it held. Any new check that consults `fc.lent` must call `noteUse` too.
- **Where a value can go (`arenaDepthOfExpr`).** Every expression has a depth: the deepest block whose variables it is borrowed from, or 0. It is not 0 only for a type that may hold a borrow (`typeMayHoldArenaRef`: a struct/enum with `types.Struct.Borrowing` / `types.Enum.Borrowing` set by `define Name scoped ...`, closures, interfaces, or anything containing one). `arenaDepthOfExpr` wraps `arenaDepthOfExprRaw` and drops the depth to 0 for any other type (type parameters excepted), so `v.first` and `v.len()` are free while `id(v)` and `Wrap.held(v)` keep `v`'s depth. The depth of a call is the maximum of:
  - for a `scoped` result, the depth of the block that its sources are lent in (0 when the source is one of the function's own that its result names, `IsLendSource`); a result that is only made of references gets the depth of the source's own block instead (`onlyRefs`);
  - its operands' depths.
- **Lent values (`sema/loans.go`, `sema/sources.go`).** A `scoped` result whose type can't hold a borrow is a loan (`Func.Loan`). The caller gets a bitwise copy that it never destroys, as for a read-only parameter, so lowering treats a loan like a borrowed operand. `markLent`/`checkLent` say which uses may take one (`lentUse`); everything else is "lent, not given". `checkLoanVar` checks `let scoped`: `lenders` lists what each possible result of the value (`BodyMaps.results`) is lent by, those places get a shared lend until the end of the block, and the variable is a `loanVar`. A lent value without a name holds its source only until the statement or construct ends (`lock`/`unlock`). In a function with a loan result, `notSource` checks that every returned value belongs to a source.
- **Escape checks.** A value whose depth is greater than a target's block cannot be yielded, returned, stored outward or captured by an escaping closure. `fc.scopedReturnOK` (the result is `scoped`) lets a function return what is borrowed from the sources its signature names. References in parameters have depth 0 in the function, so they can be returned and stored in its result without `scoped`.
- **Pointer types (§7.6, `sema/pointer.go`, `ir/pointer.go`).** `pointerType` recognizes a type marked `@unsafe_guarantee(Pointer)` with a fitting `target` method; `Ref[T]` (`std/core/ref.ll`) is one, and nothing in the compiler names it. Where an expression of such a type stands for the value it points at, `follow` records a `PointerUse` in its `ExprInfo`: `Type` becomes the pointee's type, `OwnType()` still gives the pointer's. `through` does this for member access, calls, indexing, loops and matches, and stops at a type that has the member itself; `throughArg` for arguments whose parameter doesn't take the pointer, `throughAssigned` for values assigned to a place of a known type (`Copied`: the result borrows nothing), `throughSame` for the operands of `==`, and `checkOperandPairWithAdaptation` for those of other operators. An optional pointer whose value is copied out (`refs.first() ?? 0`) gets the type `?T` and is converted by `followedOpt`, before the statement's temporaries are destroyed. Lowering (`followedAddr`) calls `target`, or reads the field that `target` returns, and uses the result as a place.
- **Borrows that end early (`sema/lend_ends.go`).** What a `scoped` result is borrowed from is lent until the block ends (`lend`). `endResult(at, e)` ends that sooner, once the value `e` has been used up by `at`: a plain copy, an operator, an assignment, a statement or a call. `resultCalls` finds the calls that `e` comes from, skipping those that could have stored an argument somewhere (`mayStore`). For a value that `if ... as`, `match` or `for` names, `endNamed` does the same after the construct, unless `leavings` shows that something of that depth was stored outside it or left it. `BodyMaps.LendEnds` and `LendEnd` tell the by-field rule and the links where each borrow ends.
- **References to places (`&place`, `sema/taken_refs.go`).** `checkTakenRef` checks `&place` as a value as a call of the prelude's `_ref_to` (`@lang("ref_to")`), an ordinary function `fn(place: &T) scoped(place) Ref[T]`, and keeps that call in `ExprInfo.RefCall`. Everything that follows calls then handles it: lends, depths, links, the by-field rule, lowering and compile-time evaluation. `takenRef` and `stripArg` tell it from a `&` argument. Two things are special. A place that only fields lead to from another reference (`leadsByFields`) stays as long as that reference's value does, so nothing is lent and `link.stays` keeps the result from being tied to the block. And the by-field rule only holds the containers on the way (`fieldPlace.shell`, `lendRef`), since a value inside one may change but not go away; loops, `if` and `match` with `&` bindings do the same. `&xs[a..b]` (`checkTakenSlice`) stands for a call of the private method `_slice_ref` in the same way, marked with `ExprInfo.RefSlice`. A loop over a `&xs[a..b]` ends its borrow in the same way (`loopHeaderInfo.part`).
- **Stores behind pointers (`checkStoresBehindRecv`, `leadsToBorrowSlot`, `storesBehind`, `fitsBehind`).** A callee may store one argument behind another that is only read, since a pointer gives write access to what it points at. A call is rejected if an argument with a greater depth could be stored behind one with a smaller depth: the second leads, through pointers and cells, to a place of a type that can hold the first.

- **Scoped closures (§7.7).** `checkSignatureArgs` marks a `*ast.FuncLit` argument of a `scoped` parameter in `fc.scopedLits`; `checkFuncLit` then builds a `lambdaFrame` with `scoped` set; the body's marks fill its `mutSyms` / `ownSyms`. The parser strips the marks into the AST: `AssignStmt.MutMark` for `&x += v`, `MemberExpr.BaseMark` (`token.Amp` / `token.KwOwn`) for `(&x).m()` / `(own x).m()`. `fc.placeMarked` is set while a marked place is checked (`checkMarkedPlace`: `&` arguments, `if(&x?)`, `for(&v in xs)`, `&`-pattern matches, marked receivers and assignments), and `analyzePlace` lets a capture change only then and only when every enclosing frame is scoped (`markMutCapture`, which records it in each frame's `mutSyms`). `own x` / `(own x)` on a capture of the innermost scoped frame records `ownSyms` (`markOwnCapture`); as a place, `analyzeOwnCapture` lets the closure change its own copy and records `ownChanged`, which sets `Capture.Mut`; consuming a scoped capture is rejected in `consumeValue`. Captures not taken `own` that are resources or changed become borrows (`checkScopedBorrowCapture`): `Capture.Borrowed`, `Capture.Mut`, `Capture.Elem`, and `Capture.Type = raw.Ptr[Elem]`. The LSP shows `Capture` modes as an inlay hint after `cl` (`captureHint`, `inlayHints.captures`). The call's borrow-exclusivity check sees `&` captures as mutable roots (flagged `isRecv` so they skip store-escape checks) and borrowed reads as read roots. Inside the callee a scoped parameter has `IsScopedParam` and `ArenaDepth = 1`, so it cannot escape; the escape checks of stores (method-arg stores in `checkSignatureArgs` / `checkMutatingMethodRecvEscape`, assignments, unpack) are skipped under `fc.unsafeDepth > 0`, which is how std's Scope keeps its tasks (LOW-357). IR: a borrowed capture's env field holds the address (`captureAddress`: `&local`, the referent of a `&` parameter, or an enclosing closure's pointer), and the lambda body reads it through `ExprDeref`.
- **Kept closures (§7.7, `sema/kept_closures.go`).** `keepClosures` runs for a call with a `KeptBy` parameter. What the closure borrows must be declared before the keeper (`endsBefore`) and is lent (`lendState.task`) until the end of the keeper's block. For a borrowed value that the closure takes with it, the lends of its sources are extended to that block, or it is an error if a source is declared after the keeper. The keeper itself gets a shared lend for its own block (`lendState.keeps`), so it can't be moved or returned. A keeper that the caller owns (a parameter, or something behind a reference) can only keep what lives longer than the function, or a `scoped` parameter whose signature names the same keeper (`keepScopedParam`).
- **Closure re-entry (§7.7 rule 7, `sema/reentry.go`).** A scoped closure can only be re-entered through its parameters, so only a `lambdaFrame` with a parameter that may hold a changing closure (`reenter`) is checked. `noteReentry` runs on every use of a local that may hold one and records the captured variables in `activeBorrows` or `lent` at that point; `noteReentrantCall` handles calls that take both a borrow and such a value. `reportReentries` runs after the body, when the changed captures are known. `wholeBorrows` marks locks that are only a pointer to a whole variable, so `(&out).push(g())` is accepted.
- **Sendable scoped closures (§7.7 rule 8, `sema/sendable_scoped.go`).** Only a `scoped` parameter, or a local it was moved into (`Symbol.HoldsScoped`), can hold one in safe code: `checkKeepScoped` rejects storing it (`storeValue` replaces `consumeValue` wherever a value becomes part of another) and passing it to a parameter that isn't `scoped`. So two parameters are never the same closure, and `checkSentOnce` only has to look at one call. Copies can't be tracked through generics, so both backends emit a panicking environment copy function when `LambdaInfo.CopyPanics`.

### 4.6 Compile-Time Evaluation, Simulated Heap, & Expansion (`comptime.go`, `expand.go`, `embed_open_*.go`)

- **Tree-Walking CTFE & Simulated Heap (`internal/sema/comptime.go`):** Executes `const` declarations, `comptime` blocks/expressions, `comptime if`/`match`/`for`, and reflection helpers under resource caps (default `1_000_000` steps, depth `1024`, `64 MB` heap, or `@comptime_limit(steps: N, memory: M)`). Built-in `std/` `unsafe` memory/pointer primitives used by `string`, `[T]`, `#[T]`, and `#[K: V]` execute over a bounds- and lifetime-checked simulated heap (use-after-free, double-free, and out-of-bounds accesses abort compile-time evaluation cleanly with `diag.RelatedInfo` call-stack traces).
- **Sandboxed Asset Embedding (`embed_open_unix.go`, `embed_open_other.go`):** `comp.embed_str(path)` and `comp.embed_bytes(path)` resolve relative paths safely within the declaring package/project sandbox (blocking symlink escapes via `O_NOFOLLOW` / `openat` traversal on Unix) and record `CheckedProgram.EmbeddedFiles` hashes for incremental `.o` and LSP cache invalidation.
- **`lowlight expand` & `--all-targets` (`internal/sema/expand.go`, `internal/driver/expand.go`):** Reconstructs formatted readable Lowlight showing evaluated `const`s, pruned `comptime if` branches, unrolled `comptime for` loops, and `@derive` instantiations, while `CheckAllTargets` validates `comp.TARGET` branches across all canonical targets.

---

## 5. Mid-Level Intermediate Representation (`internal/ir`)

- **Static `.rodata` Baking & `@comptime_only` Stripping (`internal/ir`, `internal/codegen`):** Compile-time `string` and `[T]` values that cross to runtime lower as static immutable `.rodata` slices (`cap == 0`, promoted copy-on-write on mutation via safe `std/core` APIs) rather than startup heap allocations. Declarations and types marked `@comptime_only` are excluded from MIR lowering, `UnitPackage`, and `UnitLinkMain`.

### 5.1 Direct LLVM IR Backend Architecture (`internal/codegen/llvmgen.go`)

### 5.1 Type Collector & Topological Sort

C requires types to be declared before they are used by value. The `typeCollector` in `internal/ir`:
- Traverses all types used in the program.
- Distinguishes value dependencies (struct $A$ contains struct $B$ inline) from pointer dependencies (struct $A$ contains `?B` or `raw.Ptr[B]`).
- Performs a topological sort on value dependencies, guaranteeing that all C structs and unions are defined in valid dependency order.

### 5.2 Local Slots, Move Zeroing, & Drop Flags

Every local variable and temporary is an `ir.Local`.
- **Move zeroing:** a move writes the inert value into its source (null data with `cap = 0` for strings and vectors, tag `0` for tagged unions, `has_value = false` for optionals), so the scope-exit drop of a moved or maybe-moved variable is a no-op. No runtime bookkeeping is needed for most types.
- **Drop flags:** a struct with a custom `Drop`, whose zeroed form could still be meaningful, gets a boolean `MovedFlag` local recording whether it was moved.
- **Zero-initialization:** locals start zeroed so drops and moves see an inert value. A plain-typed temporary that is always written before it is read, such as the right-hand side of an assignment, is marked `NoZeroInit` and left uninitialized. When the address of a zeroed temporary reaches a call (a struct returned through a hidden pointer), the C compiler cannot prove the zeroing dead and pays for a `memset` on every loop iteration.

### 5.3 Moving Payloads Out of Enums

When lowering a `match` arm that moves a payload out with `own` (e.g., `when data(own payload):`):
1. The IR moves the active payload into the binding `payload`.
2. It zeroes the subject's tag to `0` so the enum's destructor will not free the payload again.
3. For result chains, the implicit success arm moves the `value` payload out the same way.

### 5.4 LIFO Unwind Lowering

The 8 unwind forms (`<-`, `func <-`, `for <-`, `next <-`, etc.) are lowered into explicit cleanup blocks:
- The IR walks the active scope stack from the unwind point to the target construct.
- For each scope exited, it emits destructor calls for all active, un-moved Resource variables in strict LIFO order.
- It places the result value (if any) into the target's result slot before emitting destructors, ensuring the yield value is preserved.
- It emits a `goto` to the destination label.

---

## 6. Code Generation Subsystems (`internal/codegen`)

Lowlight provides two complete, decoupled code generation backends:

1. **Direct LLVM IR Backend (`llvmgen.go` - Default):** Generates pure, portable LLVM IR (.ll) text with platform datalayouts and target triples. Directly optimized and assembled into machine code via LLVM/Clang.
2. **ISO C11 Code Generator (`cgen.go`):** Emits a single, self-contained `.c` translation unit organized into 10 structured sections with an embedded runtime header.

### 6.1 Direct LLVM IR Backend Architecture (`internal/codegen/llvmgen.go`)

The LLVM emitter constructs SSA LLVM IR directly from lowered MIR:
- **Header:** Emits `target datalayout` and `target triple` configured via CLI `--target <triple>` or detected from host platform.
- **Type Definitions:** Emits LLVM struct types for structs, tagged enums, closures (`cl`, `{ ptr, ptr, ptr, ptr }`), fat interfaces (`{ ptr, ptr, i1 }`), and collections (`{ ptr, i64, i64 }`). An `fn` value is a bare `ptr` to an entry function that takes an unused environment pointer first, so calling it passes `null`, and converting it to a `cl` (`ExprFnToClosure`) stores the pointer with a null environment. In C it is a function-pointer typedef with the same signature as a closure's `fn` field.
- **Alloca Entry Hoisting:** Function entry allocates local storage with alignment and generates SSA registers.
- **Synthesized Intrinsics:** Generates SSA bounds checks, division checks, shift checks, string interpolation, and collection helpers directly in LLVM IR.

### 6.2 ISO C11 Code Generator (`internal/codegen/cgen.go`)

The C11 code generator (`cEmitter`) emits a single, self-contained `.c` file organized into 10 structured sections:

```
+---------------------------------------------------------------+
| SECTION 1: Standard POSIX / C11 Headers & Compiler Pragmas    |
+---------------------------------------------------------------+
| SECTION 2: Embedded Lowlight C Runtime Header (runtime_h.go)   |
+---------------------------------------------------------------+
| SECTION 3: Forward Declarations of Structs, Unions, Functions |
+---------------------------------------------------------------+
| SECTION 4: Virtual Method Table (VTable) Structures & Globals |
+---------------------------------------------------------------+
| SECTION 5: Concrete Type Definitions (Structs, Enums, Arrays) |
+---------------------------------------------------------------+
| SECTION 6: Synthesized Drop Functions (LIFO Destructors)       |
+---------------------------------------------------------------+
| SECTION 7: Synthesized Deep Copy Functions (.copy())          |
+---------------------------------------------------------------+
| SECTION 8: Synthesized Equality & Hash Functions (==, hash)   |
+---------------------------------------------------------------+
| SECTION 9: Lowered Function & Method Implementations          |
+---------------------------------------------------------------+
| SECTION 10: Global Initializers, Cleanup & C main() Function  |
+---------------------------------------------------------------+
```

### 6.3 Lowlight Type Mapping to LLVM & C11

| Lowlight Type | Generated C11 Representation |
| :--- | :--- |
| `int`, `i64` | `int64_t` |
| `i8`, `i16`, `i32` | `int8_t`, `int16_t`, `int32_t` |
| `u8`, `u16`, `u32`, `u64` | `uint8_t`, `uint16_t`, `uint32_t`, `uint64_t` |
| `float`, `f64` | `double` |
| `f32` | `float` |
| `bool` | `bool` (`<stdbool.h>`) |
| `char` | `uint32_t` |
| `string` | `ll_string` (`{ uint8_t* data; int64_t len; int64_t cap; }`; `cap == 0` is borrowed) |
| `[T]` | per-element-type struct `{ T* data; int64_t len; int64_t cap; }` |
| `[N: T]` | `struct { T data[N]; }` (wrapped in a struct for value semantics) |
| `#[T]` | the std/core struct `Set[T]` (`{ buckets, buck_cap, entries, ent_cap, ent_len, len }`) |
| `#[K: V]` | the std/core struct `Map[K, V]` (same fields; entries also hold the value) |
| `?T` (Plain $T$) | `struct { bool has_value; T value; }` |
| `?T` (Boxed $T$) | `T*` (pointer with `NULL` representing `none`) |
| Tag Enum | the declared integer type (default `int64_t`) |
| Tagged Enum / result | `struct { int32_t tag; union { ... } data; }`, tags numbered from 1, tag 0 inert |
| Interface | `struct { void* data; const VTable* vtable; bool owned; }` |
| Function Type | `struct { Ret (*fn)(void* env, ...); void* env; void* (*copy_env)(const void*); void (*drop_env)(void*); }` |
| `Arena` | `ll_arena` (chunked bump pointer list with destructor list) |
| `Ref[T]` | `struct { T* _at; }`, an ordinary generic struct |
| `raw.Ptr[T]` | `T*` |

### 6.4 Core Built-in Interfaces & Dynamic Dispatch
The standard library defines universal interfaces in `std/core/interfaces.ll` hooked directly into the compiler via `@lang(...)`:
- **`@lang("indexable") Indexable[T]`**: Exposes `len: fn(self): int`, `get: fn(self, idx: int): ?T`, and the panicking `must_get: fn(self, idx: int): T`. Implemented inherently by `List[T]` / `[T]`, `Array` / `[N: T]`, `string` (`Indexable[u8]`), and custom sequence types with integer index.
- **`@lang("key_indexable") KeyIndexable[K, V]`**: Exposes `len: fn(self): int`, `has: fn(self, key: K): bool`, `get: fn(self, key: K): ?V`, and the panicking `must_get: fn(self, key: K): V`. Implemented inherently by `Map[K, V]` / `#[K: V]` and custom associative types, avoiding accidental structural collision with positional sequence indexing.
- **`IndexAssignable[T]`** and **`KeyIndexAssignable[K, V]`** (no `@lang` hook): `set` / `must_set`, and `insert`. Satisfied structurally by `List[T]` / `Map[K, V]` and user types.
- **`PlaceIndexable[K, V]`** (no `@lang` hook, `sema/places.go`): `must_at` and `must_ref`, which make `x[k]` a place, on `Pool[T]` and user types. `indexesPlace` looks for the two methods and the absence of `insert`. `checkIndexPlace` checks `x[k]` as the call `x.must_at(k)`, kept in `ExprInfo.IndexCall` with `ExprInfo.IndexPlace` set. When the place turns out to be changed (`checkMutablePlaceImpl`, before anything else), `changePlace` replaces that call by `x.must_ref(k)`, whose result is followed one step. The call is marked `ExprInfo.PlaceCall` and lends nothing itself: the borrow checker treats `x[k]` like an element of a list, so all of `x` is in use for as long as such an element would be. Lowering takes the address of `x[k]` from the call (`lowerLValueAddrMode`), and the compile-time evaluator, the links and the by-field rule go through it in the same way.
- **Mutable interface arguments**: A concrete value passed to a `&Interface` parameter is lowered to a non-owning stack fat pointer (`data` = the value's address) and the callee receives that slot's address, so vtable calls on `&self` methods mutate the caller's value in place.
- **Synthesized VTables**: For native runtime structures like `[N: T]`, `string`, and `#[K: V]`, method wrappers for `len` and `get` are synthesized directly in code generation (C11 and LLVM IR) to provide zero-overhead dispatch without requiring runtime indirection or conversions.
- **Indexing as method calls**: On anything but lists, arrays, strings, tuples, and raw pointers, sema checks a read of `c[k]` as a synthesized `c.must_get(k)` call (`ExprInfo.IndexCall`) and `c[k] = v` as `c.must_set(k, own v)` or `c.insert(own k, own v)` (`ExprInfo.IndexAssignCall`, on the target). The synthesized nodes live only in the per-body side tables; the shared AST is never rewritten. IR lowering and the compile-time evaluator lower or run that call, so concrete types, interface vtables, and generic bounds all dispatch the same way. Because such an element is a copy, `analyzePlace` rejects it as a mutable place. Built-in `m[k] = v` keeps its direct `Map.insert` lowering. Zero-allocation stack borrowing avoids heap allocation when passing arguments to read-only interface parameters.

---

### 6.5 Debug Info (`ir/debug_lines.go`, `codegen/debuginfo.go`)

`-g` (the default for `lowlight build` without `--release`) sets `ir.Program.DebugInfo`. Without it, output is unchanged.

- **Positions.** Lowering emits `InstrLine` markers at statements, branch and loop bodies, match arms and closing braces; an `ExprCall` also carries its own position, for calls spread over several lines. A `Resume` marker returns to an enclosing construct after its body: the result copies and temporary drops that follow get line 0, which debuggers step over, so stepping never jumps back to an `if` after its branch.
- **LLVM.** While a function body is built, lines starting with `\x01` record the current `!DILocation`; `endFunction` turns them into `!dbg` suffixes. Parameter stores and zero-initialization have none, which makes them the prologue. Runtime helpers and thunks have no `DISubprogram`.
- **Language.** The compile unit says C11: lldb warns about languages it doesn't know, and with C11 it accepts names such as `next?` and `?int`. There is no `linkageName`, or lldb would show `ll_fn_pick` in place of `pick`.
- **Variables and types (`codegen/debugtypes.go`).** `bindLocal` gives a local its source name and `DebugScope`; temporaries have none and stay hidden. Each slot gets one `dbg.declare`, with a dereference for `&` variables and an offset into the environment for captured ones. Types carry Lowlight names and the layout of `typeSize`/`typeAlign`. A tagged enum is a tag enumeration plus a union, because lldb shows nothing for `DW_TAG_variant_part` in a C unit. Aggregate return types are left out, since functions don't return them the way lldb's C ABI expects.
- **macOS.** With `-g`, clang runs dsymutil after linking, which writes `BIN.dSYM` next to the binary with the debug info of cached objects too. A build without debug info removes an old one.

## 7. Embedded C11 Runtime (`runtime_h.go`)

The runtime is an inlined C library embedded into every compiled binary.

### 7.1 Memory Allocator & Leak Checker

All allocations route through runtime macros:
- `ll_alloc(size)`: Wraps `calloc` (zeroed memory); `ll_alloc_uninit` wraps `malloc`. Every allocation increments `ll_rt_live_allocs`. On allocation failure the runtime flushes standard output, prints `lowlight panic: out of memory (requested N bytes)`, and aborts.
- `ll_free(p)`: Wraps `free` and decrements `ll_rt_live_allocs`.
- `ll_check_leaks_at_exit()`: Invoked at the very end of `main()`. If `LOWLIGHT_CHECK_LEAKS=1` is set and `ll_rt_live_allocs != 0`, it prints an error detailing the leak count and aborts with exit code `99`.

### 7.2 Safety Traps & Boundary Macros

Arithmetic macros prevent undefined behavior:
- `LL_DIV(a, b)`: Traps with panic message if `b == 0`. Handles `INT64_MIN / -1` by wrapping to `INT64_MIN`.
- `LL_MOD(a, b)`: Traps if `b == 0`. Handles `INT64_MIN % -1` by returning `0`.
- `LL_LSHIFT(a, s)` / `LL_RSHIFT(a, s)`: Traps if $s < 0$ or $s \ge 64$.
- `ll_check_bounds(idx, len, file, line)`: Traps if `idx < 0 || idx >= len` with `index I out of bounds for length L`.
- Slice checks trap if `lo < 0 || hi < lo || hi > len` with `vector slice bounds out of range` or `string slice bounds out of range`.

Every trap prints `lowlight panic at FILE:LINE: message` after flushing standard output and exits with status 1; under the test runner it `longjmp`s back to the runner, which records the failure and continues (`SPECIFICATION.md` §19 and Appendix D).

### 7.3 Strings & Vectors

- **Zero-Copy Views:** String and vector slices use `cap = 0` as a sentinel indicating a borrowed, non-owning view. The destructor checks `if (v.cap > 0) ll_free(v.data);`, ensuring borrowed views are never freed.
- **Copy-on-Write (CoW) Mutation:** Mutating operations (`push`, `insert`, string append) check if the backing buffer is a view (`cap == 0`). If so, they immediately allocate an independent heap buffer and copy the data before mutating.
- **String buffer methods in Lowlight:** `push`, `push_byte`, `push_char`, `clear`, `reserve`, `cap`, and `string.with_capacity` are ordinary prelude methods in `std/core/primitives.ll`. Like `List`, they view the string as its raw `{ data, len, cap }` layout through a `raw.Ptr` cast. Each method's no-growth path is small enough to inline; growth is in separate helpers (`_string_grow`, `_string_push_grow`) that take and return the layout by value, so a local string never has its address taken and the optimizer keeps its fields in registers. The string code the compiler generates calls these methods too: interpolation lowers to `string.push`, `a + b` and `a += b` to `string.add` and `string.add_assign` (through the `Addable` and `AddAssignable` operator interfaces, which sema resolves into `ExprInfo.OpMethod` for any non-numeric type), `s[lo..hi]` to `string._slice` (or `string._slice_view` when the slice is only borrowed; both are `@track_caller`, so a bad range panics at the slice), and copies to `string.copy`. The runtime keeps `ll_str_push` and its helpers only for the `to_string` helpers it synthesizes for tuples and optionals.

### 7.4 Insertion-Ordered Hash Tables

`#[T]` and `#[K: V]` are the `@lang("set")` and `@lang("map")` structs `Set[T]` and `Map[K, V]` from `std/core/set.ll` and `std/core/map.ll`: type syntax resolves to those struct instances (`types.Struct.Lang` is `"set"` or `"map"`), and the compiler generates no hash-table code of its own. Literals lower to `with_capacity` plus `insert`, `m[k]` to `get`, `m[k] = v` to `insert`, `x in s` to `has`, and set and map comprehensions to `insert`. `for` loops over a set or map are lowered inline over the entry array, so the loop variable borrows each element instead of copying it. Checks that only care about element types go through `types.CollView`, which presents the structs as structural `*types.Set` / `*types.Map` descriptors.

Both are open-addressing tables with two arrays:
- **Entries** are appended in insertion order (`{ alive, hash, key[, val] }`), which makes iteration order deterministic: `for(k, v in map)` visits keys in the order they were first inserted.
- **Buckets** hold indexes into the entry array, found by linear probing from `hash & mask`. Deleting marks the entry dead and its bucket as a tombstone (`-2`).
- The bucket array doubles when the load passes 70%; tombstones are compacted when the table rehashes.
- Hashes come from the `Hashable` implementations in `std/core/hash.ll` (SplitMix64 mixing for integers) and user `hash` methods. Hashable types without a `hash` method of their own (tuples, pointers, distinct types) get a built-in `.hash()`: tuples use a synthesized per-type helper, and the others hash their address or base value. Structs and enums hash only through a `hash` method (`@derive(Hashable)`).
- Generic structs that declare `drop` are recorded before any type is instantiated, so a `#[K: V]` written in a struct field or signature (instantiated before methods are registered) is still a resource, and its `drop` is instantiated once methods exist.

### 7.5 Chunked Bump Arena

`ll_arena` implements high-performance region allocation:
- Allocates memory in exponential chunks (4KB to 64KB).
- Maintains a pointer to the active chunk offset; allocation is a pointer bump.
- Maintains an intrusive singly-linked list of destructors for allocated Resource objects.
- `arena.reset()` executes all registered destructors in LIFO order and resets chunk offsets without returning memory to the OS, enabling fast buffer reuse.

### 7.6 Dynamic OpenSSL Loader

The runtime provides HTTPS networking without static dependencies:
- On POSIX platforms, `std/http.ll` invokes runtime helpers that call `dlopen()` on `libssl.so`, `libssl.dylib`, or `libcrypto.so`.
- Function pointers (`SSL_CTX_new`, `SSL_connect`, etc.) are resolved via `dlsym()`.
- If OpenSSL is not present on the host system, calls to HTTPS return a runtime error result, but HTTP/1.1 over plain TCP remains fully functional.

---

## 8. Manifest Pipeline, Package CLI, & Two-Phase Incremental Driver (`internal/manifest`, `internal/driver`)

### 8.1 Zero-Dependency TOML, Lockfile, Index, & MVS Pipeline (`internal/manifest`)

All package metadata (`lowlight.toml`, `lowlight.lock`, and decentralized static package indexes) shares one zero-dependency TOML parser, canonical formatter, and comment-preserving surgical mutator (`internal/manifest/toml.go`):
- **Root & Workspace Discovery (`manifest.go`):** Walks upward to locate `lowlight.toml` and any enclosing `[workspace]` root (`members` glob expansion + `exclude`), strictly decoupled from `LOWLIGHT_ROOT` / `StdDir` standard-library lookup.
- **SemVer & Decentralized Static Index (`semver.go`, `lock_index.go`):** Parses SemVer 2.0 versions and comparator constraints (`^`, `~`, `=`, `<`, `<=`, `>`, `>=`, `*`, intersections), fetches remote static TOML indexes (`[versions."<semver>"]` with `yanked`), and selects versions deterministically via **Minimal Version Selection (MVS)**.
- **Safe Fetching, Caching, & Precedence (`fetch.go`, `resolve.go`):** Enforces HTTPS for remote endpoints (allowing loopback HTTP for local testing), verifies exact `sha256:<64-hex>` digests, extracts `.tar.gz`/`.tgz`/`.zip` archives rejecting path traversal (`..`), absolute paths, and symlinks, stores canonical immutable trees in `$LOWLIGHT_CACHE/sha256/<hex>/` (default `~/.lowlight/cache`), and enforces strict resolution precedence: root `[overrides]` -> `[workspace]` members -> `./vendor/` -> `lowlight.lock` + cache. Compiler/LSP invocations never perform implicit network I/O.
- **Target & Format Integration (`target.go`, `internal/format/config.go`):** Matches `--target` triples against `[target.<selector>]` and OS/arch filename suffixes, and loads `[format]` defaults from `lowlight.toml` while preserving `.lowlightfmt` for manifest-free directories and subdirectory overrides.

### 8.2 CLI Commands (`cmd/lowlight`)

Inside a `lowlight.toml` project or `[workspace]`, compilation commands default to the current package or workspace root (`-p <pkg>`, `--workspace`, `--locked`, `--offline`), while standalone single-file invocation remains zero-config:

```bash
lowlight build     [-o <bin>] [-p <pkg>|--workspace] [--locked] [--offline] [<path>]
lowlight run       [-p <pkg>] [--locked] [--offline] [<path>] [-- <args...>]
lowlight test      [-p <pkg>|--workspace] [--locked] [--offline] [-run <regex>] [<path...>]
lowlight check     [-p <pkg>|--workspace] [--locked] [--offline] [--target <t>|--all-targets] [<path>]
lowlight expand    [-o <file.ll>] [-p <pkg>] [--locked] [--offline] [--target <t>] [<path>]
lowlight emit-llvm [-o <file.ll>] [-p <pkg>] [<path>]
lowlight emit-c    [-o <file.c>]  [-p <pkg>] [<path>]
lowlight init      [--lib|--bin] [--name <name>] [<dir>]
lowlight new       <dir> [--lib|--bin] [--name <name>]
lowlight add       <name> (--path <dir> | --url <url> [--hash <sha256>] | --index <url> --version <c>) [--dev] [--override]
lowlight remove    <name> [--dev] [--override]
lowlight fetch     [--locked] [--offline]
lowlight update    [<pkg>...] [--offline]
lowlight vendor    [--offline]
lowlight tree      [--locked] [--offline]
lowlight fmt       [-w] [--check] [<path...|lowlight.toml>]
lowlight doc       [-o <dir>] [--format html|md] [--check-links] [<path...>]
lowlight lsp       [--stdio] [--log <file>]
lowlight version
```

### 8.3 Two-Phase Package Incremental Compilation & `.o` Caching (`internal/codegen/split.go`, `internal/driver/incremental.go`)

For multi-package builds on both the LLVM IR and ISO C11 backends, the driver partitions lowered MIR into two phases:
1. **Phase 1 — Per-Package Concrete Units (`UnitPackage`):** Each non-entry library package's concrete non-generic functions emit into a hermetic filtered translation unit containing only types and external declarations reachable from that package (isolated from downstream `main` edits). Units are keyed by SHA-256 over `(backend, cc, targetTriple, release, compileFlags, PackageID, unitSource, embeddedAssetDigests)`, compiled once via `clang -c` / `cc -c`, and atomically cached under `<root>/.lowlight/cache/obj/` (or `$LOWLIGHT_CACHE/obj/`). Unchanged dependencies and unchanged embedded assets hit the `.o` cache directly without re-invoking the backend compiler.
2. **Phase 2 — Shared Specialization & Link Unit (`UnitLinkMain`):** Monomorphized generic instantiations, lambdas, static closure thunks, structural interface vtables, unified runtime state globals (`ll_rt_live_allocs`, `ll_rt_argc/argv`, test panic buffers, TLS dispatch), top-level globals, and entry/`main`/test-runner code emit into a single link unit compiled and linked alongside all cached Phase 1 `.o` objects.

### 8.4 Compiler Discovery, Cross-Targeting, & Flags
1. **Manifest `[build]` & `[target.<selector>]`:** Applies default `backend`, `release`, `target`, `cc`, `c_flags`, and `c_libs` from `lowlight.toml` (and transitive dependencies), with explicit CLI flags taking precedence.
2. **Target Triple (`--target <triple>`):** Passes the target triple to OS/arch suffix filtering, `[target.<selector>]` matching, LLVM emission (`target triple = "..."`), and `clang`/`cc` (`--target=...`).
3. **Backend Selection (`--backend <llvm|c11>`):** LLVM IR is the default backend; ISO C11 can be selected for portable C compilation.
4. Checks `LOWLIGHT_CC`, then `CC`, then probes `PATH` for `clang` / `cc`.
5. Invokes the compiler in Debug (`-g -O0`) or Release (`-O2`) mode while preserving deterministic safety traps in both modes.
6. Compiles generated C with `-fno-strict-aliasing`: `p.cast[T]()` on a `raw.Ptr` lets Lowlight code view memory as another type (`List` and `string` rely on it), which C's type-based aliasing rules would otherwise let the optimizer assume never happens. The LLVM backend emits no type-based alias metadata, so it needs no flag.

---

## 9. Standard Library Implementation Architecture (`std/`)

The Lowlight standard library is organized as directory-as-package modules under `std/<pkg>/` implemented in pure Lowlight (with pure functions, constants, and lookup tables marked `const`), imported via extensionless qualified paths (`import "std/<pkg>"`):

| Package | Description |
| :--- | :--- |
| `std/core/` | Implicit prelude: `Printable`, `Copyable`, `Drop`, `Equatable`, `Comparable`, `Hashable`, `comp.*`, `comp.Target`, `tuples.ll`, `Error`, `Result[T]`, `List[T]`, `Array[T]`, `Set[T]`, `Map[K, V]`, `Range[T]` |
| `std/derive/` | Pure Lowlight `@derivable` reflection generators for `Equatable`, `Comparable`, `Hashable`, `Copyable`, and `Printable` |
| `std/chars/` | `const` character classification, ASCII case folding, radix digits, and UTF-8 lengths |
| `std/strings/` | Extended `const` string searching, splitting, trimming, replacement, transformations, and `ByteBuffer` |
| `std/fs/` | Safe file operations (`File`, `read_file`, `write_file`, `exists`, `copy_file`, `remove_file`) |
| `std/os/` | Subprocesses (`exec`, `system_run`), directories (`mkdir_p`, `remove_all`), env, system info |
| `std/process/` | `Command` builder run with fork/execve: args, working directory, environment edits, `ExitStatus`; `spawn`/`Child` with captured output and piped stdin (`ChildStdin`); `keep`; `interrupt_token` |
| `std/thread/` | `spawn`, `Scope`, `TryScope`, `ThreadLocal` |
| `std/sync/` | `Parker` and `WaitList`, `Mutex`, `RwLock`, `Condvar`, `Atomic`, `CancelToken`, `Barrier`, `Latch`, `Once`, `OnceCell`, `Lazy` |
| `std/channel/`, `std/select/` | Channels, and waiting on several of them |
| `std/io/` | Stream interfaces `Reader`, `Writer`, `Seeker`, `Closer`, generic `copy`, `read_all`, `write_all`, and `stdin`/`stdout`/`stderr` handles |
| `std/flag/` | `FlagSet`/`Flags`: long and short bool/value/int/float flags, required flags, nested subcommands, positionals, `--`, usage and generated `--help` text |
| `std/math/` | `const` mathematical constants (`PI`, `E`, `INF`, `NAN`), trig, exp, log, clamp, and rounding |
| `std/pool/` | Generational index pool (`Pool[T]`, `Handle[T]`) with recycled slots and ABA protection |
| `std/sort/` | In-place sorting, custom comparators, binary search, and `Set`/`Map` sorted helpers |
| `std/strconv/` | `const` overflow-checked integer parsing/formatting (bases 2..36), floats, and booleans |
| `std/strfmt/` | `const` formatting: commas, bytes, currency, padding, truncation, snake/camel/kebab case |
| `std/time/` | `Instant`, `Duration`, `DateTime`, POSIX `strftime` & Go layout formatters |
| `std/net/` | RAII-managed `TcpStream`, `TcpListener`, and in-memory `SocketPair` |
| `std/http/` | HTTP/1.1 & HTTPS client/server, `ServeMux`, `ResponseWriter`, URL parser, `const` status codes |
| `std/test/` | `@test` assertions (`assert_eq`, `assert_is_ok`, `assert_approx_eq`) with caller-tracked diffs |
| `std/json/` | JSON values and conversion (hand-written work in progress) |
| `std/unicode/` | Full Unicode case mapping, Final_Sigma, and case folding; `tables.ll` holds `const` `.rodata` tables generated by `gen_tables.py` |

---

## 10. Language Server Protocol (LSP 3.17) & IDE Integration

Lowlight includes a high-performance Language Server Protocol 3.17 implementation built directly into the compiler binary (`lowlight lsp --stdio`).

### 10.1 Architecture, Incremental Sync, & Comptime IDE Integration

- **UTF-16 Mapping:** Lowlight source spans operate on byte offsets; the LSP server translates back and forth between byte positions and LSP 0-based UTF-16 code units (`PosToLSP`, `LSPToOffset`), correctly accounting for surrogate pairs (`r > 0xFFFF`).
- **Fault-Tolerant Engine & Comptime Memoization (`CheckForIDE`, `internal/sema/ide_cache.go`):** In IDE mode, the analyzer continues through syntax and type errors, runs comptime evaluation against the active `comp.TARGET` using a responsive `100_000`-step IDE budget, memoizes `const` and `comp.embed_*` results across keystrokes via `ide_cache.go`, and surfaces evaluated `const`/`comptime`/`type.*`/`comp.*` values and `@derive` expansions on hover. Panics during analysis of malformed code are caught via `recover()`, ensuring the server never crashes while the user types.

### 10.2 Phantom Sentinel Member Completion (`__ll_complete__`)

When the user types `expr.` or `expr?.`, the buffer contains incomplete syntax. The LSP server:
1. Injects a phantom identifier `__ll_complete__` immediately following the dot.
2. Re-runs `CheckForIDE` on the shadow buffer.
3. Resolves the semantic type of `MemberExpr.Base` (including chained generics, optionals, and UFCS).
4. Emits matching methods, fields, and snippets.
5. If the receiver is optional (`user?`), it automatically supplies `additionalTextEdits` to convert `.` to `?.`.

### 10.3 Code Actions

Diagnostics carry structured data that code actions turn into edits (`code_actions.go`, `quickfix_data.go`, `codegen_more.go`). Every generated edit is formatted exactly as `lowlight fmt` would format it.
- **Quick fixes:** insert `&` or `own` at a call site, or `.copy()`; remove a redundant `&`; rename a variable to add or remove its `?` or `!` suffix everywhere it is used; replace `!` with `not `; insert a missing trailing comma; use `?.` on an optional; add missing `match` arms or result-chain failures; add missing struct fields; implement missing interface methods; turn a top-level `let` into `bind`; wrap an operation in `unsafe`; add `@must_use`; add a missing import; switch a literal between `fn` and `cl` (an `fn` that captures, or a `cl` that doesn't) or insert the missing keyword; add an interface to a type's `@derive(...)` when `==`, `<`, printing, copying, or hashing isn't defined, and drop one that conflicts with a hand-written method (`fn_derive_actions.go`).
- **Generators:** `Implement <Iface> for <Type>` (not offered for an interface the type derives), `Derive <Iface> for <Type>`, a `<Type>.new` constructor, a doc comment skeleton, and `@test` scaffolds for functions and methods.
- **Refactorings:** extract variable, extract function, toggle a `{ ... }` single-expression body, flip `if`/`else`, add an explicit `: Type`.

- **Attributes:** completion after `@` and inside `@derive(`, and hover for every attribute and derived interface (`attributes.go`). A derived method's definition is its `@derive` attribute.

### 10.4 Editor Integrations (`editors/`)

All editors talk to the same server, and all run tests through `lowlight test --json` (`internal/driver/test_json.go`), which streams one JSON event per test (discovery, start, pass, fail with message and location).
- **Neovim (`editors/nvim/`):** syntax, formatter-matching `indentexpr`, an `ftplugin` that attaches the server in any configuration, and a neotest adapter.
- **JetBrains (`editors/jetbrains/`):** a Kotlin plugin using the platform's native LSP client when available and LSP4IJ otherwise, with run configurations, gutter run markers, and a test runner bridge that shows failures at their source location.

#### VS Code (`editors/vscode/`)

The VS Code extension (`editors/vscode/lowlight/extension.js`) is written in pure CommonJS using only the built-in VS Code API and Node's `child_process`:
- Zero `node_modules` and zero build steps required.
- Implements custom framing over the `lowlight lsp` standard I/O stream.
- Includes a TextMate grammar (`syntaxes/lowlight.tmLanguage.json`), code snippets, language configuration, a Testing-panel controller (`test_controller.js`), and packaging script (`package_vsix.py`).

---

## 11. Documentation Toolchain (`internal/docgen`, `internal/markdown`, `internal/site`)

Documentation has two products built on one generator:

- **`lowlight doc`** documents any Lowlight project: one HTML page per package (overview, index, constants, functions, types with fields, variants, and methods, and methods added to other packages' types), highlighted source pages with line anchors, and client-side search.
- **The Lowlight website** (`go run ./cmd/lowlight-site -o docs`) adds the tour, tutorials, guides, Lowlight by Example, the specification split into one page per chapter, the style guide, this implementation guide, version history, and the standard library reference.

The pieces:

1. **`internal/docgen`** parses and tolerantly type-checks sources (`docgen.Load`), builds the `SymbolIndex` of every documented declaration, resolves ``[`Symbol`]`` links the way names resolve in code, and validates them (`--check-links`). The language server uses the same index for hover documentation. `--format md` output is also written here.
2. **`internal/markdown`** is a dependency-free renderer: ATX headings with GitHub-style ids, paragraphs, nested ordered and unordered lists (tight and loose), block quotes with callout classes, fenced and indented code, GFM tables (with escaped pipes inside code), raw HTML blocks, front matter, and inline code, links, images, emphasis, and strikethrough. Hooks highlight code, rewrite link destinations, and resolve symbol references.
3. **`internal/site`** assembles pages and writes the site:
   - `site.go`: the page model; a two-pass build that first records every document's heading anchors and then renders with links rewritten, so `#61-bodies` in the specification resolves to the page that now holds that chapter; prev/next links; and a post-build link checker that verifies every relative `href` and fragment.
   - `highlight.go`: syntax highlighting using the real Lowlight lexer, plus TOML, shell, and EBNF.
   - `api.go`, `apidocs.go`: package pages from the symbol index, shared by `lowlight doc` and the website.
   - `examples.go`, `run_examples.go`: Lowlight by Example pages from annotated `.ll` files and their `.out` outputs.
   - `website.go`: the website's sections and sources.
   - `theme.go`, `search.go`, `assets/`: the page shell, header navigation, sidebars, on-page table of contents, light and dark themes, copy buttons, and keyboard-driven search over a generated index. Output is static and works from `file://`.

`tests/website_test.go` compiles and runs every complete program in the website's Markdown (comparing against its `output` block), runs every example against its `.out` file, and builds the site with link checking.

---

## 12. Verification, Testing, & Benchmarks

### 12.1 Test Harness & Sanitizers

The test suite in `tests/` executes with Clang sanitizers and exact leak detection:
- `strictCFlags = ["-Wall", "-Wextra", "-Werror", "-fsanitize=address,undefined"]`
- `LOWLIGHT_CHECK_LEAKS=1`: Verifies that `ll_rt_live_allocs == 0` upon process exit.
- `tests/e2e_test.go`: Comprehensive end-to-end showcase tests across both debug and release configurations.
- `tests/language_upgrades_test.go`: Exhaustive positive and negative tests for tagged union destructuring, borrows from arenas, and release trap preservation.
- `tests/website_test.go`: every runnable example in the website and Lowlight by Example, plus a full site build with link checking.
- Tests run with `t.Parallel()`; the full `go test ./...` takes about a minute.

### 12.2 Benchmark Results

Lowlight's benchmark suite (`benchmarks/`) compares native Lowlight against native C (compiled with Clang `-O2` and `-O3`) and Go 1.25 across four compute workloads:

| Workload | Lowlight (`--release`) | Native C (`-O2`) | Go 1.25 | Lowlight vs. C | Lowlight vs. Go |
| :--- | :---: | :---: | :---: | :---: | :---: |
| **`fib_42`** | **870.4 ms** | 879.7 ms | 955.2 ms | **0.99x** (Faster) | **1.10x** (Faster) |
| **`sieve_10m`** | **79.8 ms** | 54.5 ms | 107.2 ms | 1.46x | **1.34x** (Faster) |
| **`mandelbrot_1500`**| **934.5 ms** | 926.9 ms | 1,022.5 ms | **1.01x** (Equal) | **1.09x** (Faster) |
| **`matmul_400`** | **18.0 ms** | 15.5 ms | 41.6 ms | 1.16x | **2.31x** (Faster) |

*Note: In `sieve_10m` and `matmul_400`, Lowlight actively preserves runtime bounds safety checks in `--release`, resulting in a modest ~1.16x–1.46x difference compared to raw unchecked C pointers while delivering memory safety and substantially outperforming Go.*

---

## 13. Concurrency Architecture & Runtime Design

This section is the compiler and runtime design for Lowlight's concurrency model, which `SPECIFICATION.md §21` defines normatively. As of 2026-12-08 type properties, `raw.Cell[T]`, `lock`, and `SliceRef[T]` (§13.1), atomics and thread-local globals (§13.2), the thread runtime (§13.3), and `std/thread`, `std/sync`, `std/channel`, and `std/select` are implemented. The token-aware `lock ... when` is not (LOW-507). The rest is design: the files it names show where each piece is meant to go.

### 13.1 Type Properties & Static Checks (`internal/types`, `internal/sema`)

- **Type properties (`Plain`, `Sendable`, `Shareable`):** Implemented. `types.MissingProp` (`types/props.go`) computes a property from a type's parts and returns the part that lacks it, for diagnostics. Recursive types are assumed to have the property while they are being checked; a failure discards every assumption made under it. A bound is a flag on `TypeParamVar`, separate from `Interface` vtables. `sema/type_props.go` checks bounds, `@guarantee`, closure captures, and top-level `bind`s. `@unsafe_guarantee` becomes `Claims` on the struct, enum, or distinct type.
- **`+` suffixes:** `ast.PropType` in the syntax; `Props` on `types.Func` and `types.Interface`. The suffix is part of type equality and of `Mangled()`, so `[cl() + Sendable]` and `[cl()]` are different types, but it has no run-time form: `types.Rep` strips it wherever MIR and the backends name a type, helper, or vtable. An interface and its suffixed forms come from `Interface.WithProps`, which returns one `*Interface` per property set so interface types still compare by identity.
- **LLVM parameter attributes:** `raw.Cell[T]` (`std/raw/cell.ll`) keeps its value in its own heap allocation, so a read-only parameter never covers the mutable memory and needs no special attributes. If it moves inline (LOW-478), any read-only parameter whose type transitively contains it must suppress LLVM `readonly` and `noalias` attributes so interior mutation through `raw.Cell[T]` cannot be misoptimized.
- **`Lockable[T]` / `SharedLockable[T]` & `lock` blocks:** Implemented in `sema/lock.go`. `checkLockExpr` binds the lock to a hidden read-only variable and checks the hook calls it builds on it, recorded with the bound variable in `BodyMaps.Locks`. The lock's place gets a shared lend for the body, so it can't be changed or moved. A type without `@unsafe_guarantee(Lockable)` does not implement either interface. Calling a hook from another package is an error, reported from `recordTargetFunc`. `heldLocks` catches locking the same place twice in one function; element places such as `ms[i]` are not compared. A `when` condition is checked like a loop condition, with the bound variable read-only; `warnLockCond` warns when it directly uses a `std/time` clock, an atomic, another lock, a channel, or a `CancelToken`.
- **The by-field rule (`sema/field_rule.go`, `sema/field_places.go`, `sema/field_reach.go`, §7.4):** `checkFieldRule` runs after every body is checked, if there are no errors and the program has a pointer type. It looks at every function outside std, and from there at what those can call: `reach` walks a function when something first asks for its facts, so a function of std that nothing calls costs nothing. A summary that grows later has the ones that used it done again (`fieldFacts.users`). `walkFunc` records for each function and closure (`fieldFacts`) what it changes and calls, in order, with what is being read at that moment (`fieldHold`). A `fieldPlace` names a place by the type it starts at and the steps from there, such as `Node.items[]`, because it doesn't matter which value is meant. `summarize` adds what called functions change (`changes`, `params`), what a function reads while it calls a closure parameter (`reads`), and pairs that only the caller can compare (`demands`), until nothing is new (`settleFacts`). A `fieldLend` holds what a `scoped` result is borrowed from until its block ends, or for the whole function if the result can leave the block. If such a result may change its source without a trace (`takes`, for a `SliceRef`), reads conflict too; they are only noted if the program has one (`fieldsTaken`, `seen`). A function value that `knownClosure` can't trace to one closure or function may be any of its type (`closuresLike`): each closure, and each function that `noteFnValue` saw used as a value, here or at compile time. `bodies` also returns the top-level initializers and field defaults, as functions without parameters. `implicitCalls` (`sema/implicit_calls.go`) lists the methods that the lowering calls for an expression by itself, such as `to_string` for `"${x}"`, and both this pass and the links follow them like written calls. When the lowering starts to call another method, add it there. The link pass adds the lends that only it can see (`lendStored`): references that a called function made from an argument and stored somewhere. `checkFacts` then reports the conflicts; `changeCause.next` leads from a call to the change itself, for the notes. In turn, `if`, `match` and loops don't lock a variable that they read through a reference (`lockRoots`).
- **Links between values (`sema/links.go`, §7.6):** a value's depth says where it may go, not what may be stored behind it. `checkLinks` runs after every body is checked, and only if there are no errors. A `link` stands for the values of one type in one home: the variable that owns them (an arena), or a place only the caller knows (argument *i*, what it refers to, what that leads to). For each function, `linkState` maps variables and links to the links they can hold, regardless of statement order, and records what the function returns, which stores it makes between its arguments, and how it calls closures it was given. A call substitutes the arguments into this. Everything is repeated until nothing is new, then the functions that make references are walked once more to report. Its functions are those that the by-field rule looked at. A function that comes from out of sight, such as from a top-level variable or a field default, is `someCode`, and calling it does what any function of its type may do (`codeFor`). Functions with `unsafe` are described by their signature and by the fields they change (`fieldFacts.changes`). `checkDrops` and `dropFollows` check that what a `drop` method follows is destroyed later. The type of an arena doesn't say what is in it, so a link that only the destruction of something follows is marked `dropped`, and goes wherever a value goes that holds functions taking a raw pointer (`destroysAny`). `keptForGood` reports one that ends up in another thread or behind a shared handle. A pointer type that isn't `scoped` (`ownsPointee`) is treated like a container of what it points at.
- **Fields scoped to a sibling (`sema/sibling_fields.go`, §7.6):** reading `s.head?`, declared `scoped(arena)`, borrows `s.arena`. `ExprInfo.SiblingCall` is a call that stands for that, so everything that knows about `scoped` results applies. In the link pass, a link with `sib` set stands for the values in the memory of the named field, and only those may be stored in the fields scoped to it or behind each other (`checkSibling`). That makes a struct with such fields hold nothing from outside (`outerFields`), so it isn't a borrowing type and can go anywhere. `checkSiblingOwner` keeps the named field from changing on its own.
- **The order of top-level values (`sema/exit_order.go`, `sema/body_uses.go`, §19).** `Prog.TopVars` is the order of initialization, and both backends destroy in reverse. `resolveTopVar` orders them by the names written in the initializers. After all bodies are checked, `orderTopVars` sorts them again by what the initializers and destructors reach (`codeReach`), and keeps the order it finds where nothing forbids it. `scanUses` collects what one body uses, including the calls the compiler makes by itself (`implicit_calls.go`), and follows who owns each value, so a value that is returned or stored doesn't count as destroyed. A call that the compiler can't follow goes to the closures, functions and types in a `valuePool`: for an initializer those met on the way and in the initializers it shares a top-level value with (`sharing`), for a destructor those of the whole program. `process.keep` stores closures of a type that nothing else has, so that destroying its list reaches the destructors of the kept types and no others. `Kept.get` names the owner of the memory, `_ended`, which orders it after everything that can call `get`.
- **Values that only one thread may destroy (`sema/thread_bound.go`).** `Arena` is `Sendable` whatever is in it, so the links pass (`sema/links.go`) follows values with a `drop` whose type isn't `Sendable` from where a function with `unsafe` gets one (`withBound`) to where it could reach another thread (`handOver`). They are links of kind `linkBound`. A function's summary says which arguments it hands over (`linkState.sent`) and which closures it calls itself (`runs`): what a closure puts in a captured arena only counts if this thread may call that closure too. Programs without pointer types skip the pass, unless one of their own types can hide values (`mayHideDrops`).
- **Stored and sent borrows:** `sema/stored_tethers.go` gives a place that receives a borrowed value its depth. `sema/detached_sends.go` rejects borrows that a detached thread could keep, which is also why `process.keep` can't keep one: it stores a `cl(...) + Sendable` that owns the value. `sharesBorrowSlot` finds handles to a shared cell (channels), which accept no borrowed value. `sema/repeated_escape.go` checks a loop or closure again when it raised the depth of an outer variable, since depths otherwise follow source order. `sema/kept_params.go` gives a closure's borrowing parameters a depth of their own, records the ones it stores outside itself (`LambdaInfo.Keeps`), and follows the closure to its callers. What functions pass to their closure parameters, and which types stand behind an interface, is known only after every body is checked, so `checkKeptParams` resolves those cases at the end. `sema/global_stores.go` does the same for functions that store a parameter in a top-level cell or a channel: values from a function's parameters have depth 1 (`scoped` ones 2), and `findGlobalKeeps` follows the stores from callee to caller.
- **`SliceRef[T]`:** Implemented in `std/core/slice_ref.ll` as a `scoped` struct holding a pointer and a length; the lending rules for `scoped` results do the rest. An empty `drop` makes it move-only. `@lang("slice_ref")` lets sema and lowering index and iterate it in place (`types.SliceRefElem`, `sliceRefFields`). `checkSliceRefElem` rejects borrowing element types: a value tied to an inner block could otherwise be stored through it into a collection that outlives it. `&xs[a..b]` is described with `&place` (`sema/taken_refs.go`).

### 13.2 MIR & Backend Lowering (`internal/ir`, `internal/codegen`)

- **`lock` lowering:** `ir/lower_lock.go` emits acquire, binds `v` to the returned pointer (or to a read-only view of the value), runs the body, and releases. The release is the scope's `onExit`, which normal completion and every `<-` exit run once, after the body's locals are dropped. `lowerLockWait` emits the `when` loop. It rebinds `v` before each check and calls the type's `wait` hook, with the time left until a fixed deadline (`ll_rt_deadline`, `ll_rt_time_left`) or -1.
- **Atomics:** The `atomic_*` intrinsics are checked in `sema/check_atomics.go` and lowered to one MIR node, `ExprAtomic`, with explicit orderings. `codegen/atomic.go` emits LLVM `load`/`store atomic`, `atomicrmw`, `cmpxchg`, and `fence`, and the compiler's `__atomic_*` builtins in C11, which work on plain objects and so need no `_Atomic` types. A `bool` is operated on as a byte.
- **Thread-local globals:** `Global.ThreadLocal` becomes LLVM `thread_local` and C11 `_Thread_local`. Such a global starts as its `StaticInit` (or zero) on every thread, has no runtime initializer, and is never dropped. Nothing in the language creates one. `ThreadLocal[T]` instead keeps a list per thread (`ll_rt_thread_locals`), which the thread's entry function in `std/thread` destroys before the thread leaves the count of running threads; OS key destructors would run after it. LLVM code names the global directly, which is wrong in a coroutine that resumes on another thread, so `async` lowering will need `llvm.threadlocal.address`.

### 13.3 Runtime Contract & Synchronization (`runtime_h.go`, `llvmgen_threads.go`)

- **Threads & primitives:** Both runtimes define the same `ll_rt_*` functions, which `std` declares with `extern`. They sit on `pthreads`, or on Win32 threads, `SRWLOCK`, and `CONDITION_VARIABLE`. On wasm, starting a thread fails and locks are always free.
  - `ll_rt_thread_start(entry, arg, name)` returns a handle for exactly one `_join` or `_detach`, or null if the OS refuses. `ll_rt_thread_start_service` is the same for a thread that is not counted as running (below). Threads get an 8 MiB stack (macOS defaults to 512 KiB) and their own signal stack, so overflow is reported on any thread. `ll_rt_thread_id` is unique among live threads.
  - `ll_rt_mutex_*`, `ll_rt_rwlock_*`, and `ll_rt_cond_*` work on heap handles, so the Lowlight value holding one can move. Timed waits use the monotonic clock on POSIX. An error from the OS, such as relocking where it is detected, panics rather than continuing without the lock.
- **Shared waiter / parking mechanism:** MPMC + rendezvous channels, `select`, `CancelToken`, timeouts, and `lock ... when` share one waiter-registration and thread-parking mechanism, `Parker` and `WaitList` in `std/raw/sync.ll`. A blocking thread registers its parker with each waker source, then parks. A waker only unparks registered parkers and never acquires another primitive's lock while holding its own; the woken thread re-acquires and re-checks for itself. This rules out lock-order deadlocks between `CancelToken` and `Mutex`.
- **Thread-safe allocator & leak checking:** `ll_rt_live_allocs` is updated with relaxed atomics on every allocation and free (LOW-176 is to skip this in `--release` unless leak checking is on). `ll_rt_note_kept` counts the values that may live until exit: those of `process.keep`, `OnceCell`, `Lazy` and `ThreadLocal`, until they are destroyed. A test that ends with more of them than it started with skips its own leak check; the exit check still covers it. The `interrupt_token` watcher thread is stopped and joined when its top-level value is destroyed. Not built yet: shutting down lazy background threads (default `ThreadPool`, reactor) before the exit leak check. They run the program's own code, so they have to stop before `ll_end_if_running` looks at the count.
- **Running-thread counter:** `ll_rt_running` counts running threads, detached or not; each leaves it as its final action. Services are left out: threads that a top-level value's destructor joins and that use no top-level value needing destruction, such as the `interrupt_token` watcher. When `main` returns and the count is not `0`, `ll_end_if_running` flushes stdout and calls `_Exit`, which skips exit drops, leak checking, and `atexit` handlers. `exit(code)` also uses `_Exit` once the program has started a thread. A test that ends while another thread is running also skips its own leak check.
- **Startup, panics, and process spawning:** An atomic state makes one thread load OpenSSL while others wait. `ll_panic_begin` lets the first panicking thread through and stops the rest for good; the winner flushes stdout, prints one message (`lowlight panic in thread 'NAME' at ...` once any thread has started), and calls `_Exit(1)`. The test runner's jump target is thread-local, so a panic on another thread ends the run. `println` holds the stream lock across the text and its newline once threads exist. `std/process` still uses `fork`, but its child makes only async-signal-safe calls before `execve`.
- **Verification:** Threaded suites should run under ASan/UBSan and `--tsan` (`ThreadSanitizer`) on both backends.

---
*End of Lowlight Implementation Guide.*
