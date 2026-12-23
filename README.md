# Lowlight Programming Language (v1.0)

**Lowlight** is a lightweight, expression-oriented, low-level systems programming language that compiles directly to pure **LLVM IR** (default) or portable **ISO C11** (and native binaries via LLVM/Clang or your system C compiler).

It is designed around a deliberate balance:
* **Lightweight to read and write**: No lifetime annotations (`'a`), clean delimiter separation (`{ ... }` for code blocks, `[ ... ]` for data literals and type definitions), optional semicolons, expression-oriented `if` / `for` / `match` / `{}` blocks, and uniform method call syntax (UFCS).
* **Genuinely low-level systems power**: Zero garbage collection, zero reference counting, single ownership with deterministic LIFO `Drop` destructors, monomorphized generics, stack arrays (`[N: T]` / `Array[N, T]`), dynamic vectors (`[T]` / `List[T]`), lexical region bump allocators (`Arena` + `Ref[T]`) for safe pointer-speed graphs without GC, packed structs, raw pointers (`raw.Ptr[T]`, from `std/raw`) inside `unsafe { ... }`, and zero-overhead C ABI FFI (`extern`).

> [!NOTE]
> **Branch Organization**:
> * **`auto-v1-prototype`**: Contains the complete, finalized v1.0 specification ([`SPECIFICATION.md`](./SPECIFICATION.md)), style guide ([`CONVENTIONS.md`](./CONVENTIONS.md)), implementation guide ([`IMPLEMENTATION.md`](./IMPLEMENTATION.md)), full changelog ([`VERSION_HISTORY.md`](./VERSION_HISTORY.md)), Go reference compiler, `std/` library, showcase examples, and strict ASan/UBSan + zero-leak test suite.
> * **`main`**: Preserved untouched at Draft v0.5 / Critique v0.7 (`f82b473`) so open design questions can later be revisited step-by-step from scratch.

---

## Quickstart

### Prerequisites
* **Go 1.22+** (zero external Go dependencies; uses only the Go standard library)
* **Clang / LLVM** (for direct LLVM IR compilation) or any **ISO C11** compiler (`cc`, `clang`, or `gcc`)

### Build
```sh
make            # the ./lowlight compiler and the docs site
make all        # the same, plus the VS Code and JetBrains packages
make help       # every target, including tests and editor installs
```

To build only the compiler, run `make compiler`, or `go build -o lowlight ./cmd/lowlight` without make.

### Run Showcase Programs
```sh
./lowlight run examples/hello.ll
./lowlight run examples/control_flow_unwinds.ll
./lowlight run examples/ownership_and_borrows.ll
./lowlight run examples/interfaces_shapes.ll
./lowlight run examples/generics_and_pool.ll
./lowlight run examples/arena_graph.ll
./lowlight run examples/unsafe_and_ffi.ll
./lowlight run examples/mini_lexer_eval.ll
./lowlight run examples/http_server_and_client.ll
```

Verify **zero heap memory leaks** at exit on any program by setting `LOWLIGHT_CHECK_LEAKS=1`:
```sh
LOWLIGHT_CHECK_LEAKS=1 ./lowlight run examples/http_server_and_client.ll
```

---

## Documentation

The full documentation (a tour, tutorials, guides, Lowlight by Example, the specification, the standard library reference, and the implementation guide) is a static website generated from this repository:

```sh
make docs
open docs/index.html
```

API documentation for your own project comes from `lowlight doc`.

---

## CLI Reference

```text
Usage:
  lowlight build     [-o <bin>] [-p <pkg>|--workspace] [--locked] [--offline] [--backend <llvm|c11>] [--target <triple>] [--release] [--cc <compiler>] [<path>]
  lowlight run       [-p <pkg>] [--locked] [--offline] [--backend <llvm|c11>] [--target <triple>] [--release] [--cc <compiler>] [<path>] [-- <args...>]
  lowlight test      [-p <pkg>|--workspace] [--locked] [--offline] [-run <regex>] [--list] [--json] [--backend <llvm|c11>] [--target <triple>] [--release] [--cc <compiler>] [<path...>]
  lowlight check     [-p <pkg>|--workspace] [--locked] [--offline] [--target <triple>|--all-targets] [<path>]
  lowlight expand    [-o <file>] [-p <pkg>|--workspace] [--locked] [--offline] [--target <triple>] [<path>]
  lowlight emit-llvm [-o <file.ll>] [-p <pkg>] [--locked] [--offline] [--target <triple>] [--release] [<path>]
  lowlight emit-c    [-o <file.c>]  [-p <pkg>] [--locked] [--offline] [--target <triple>] [--release] [<path>]

Package Management:
  lowlight init      [--lib|--bin] [--name <name>] [<dir>]
  lowlight new       <dir> [--lib|--bin] [--name <name>]
  lowlight add       <name> (--path <dir> | --url <url> [--hash <sha256>] | --index <url> --version <constraint>) [--dev] [--override] [--offline]
  lowlight remove    <name> [--dev] [--override] [--offline]
  lowlight fetch     [--locked] [--offline] [--target <triple>]
  lowlight update    [<pkg>...] [--offline] [--target <triple>]
  lowlight vendor    [--offline] [--target <triple>]
  lowlight tree      [--locked] [--offline] [--target <triple>]

Tooling:
  lowlight fmt       [-w] [--check] [--indent tabs|spaces] [--tab-width N] [--line-width N] [<path...>]
  lowlight doc       [-o <dir>] [--format html|md] [--check-links] [--check-panics] [<path...>]
  lowlight lsp       [--stdio] [--log <file>]
  lowlight version
  lowlight help

Flags:
  -o <path>         Output executable, LLVM IR, or C11 source path
  -p, --package <p> Select a workspace member package
  --workspace       Operate across all workspace member packages
  --locked          Require lowlight.lock to match lowlight.toml without modification
  --offline         Disallow network requests (use local cache and/or ./vendor/)
  --backend <kind>  Codegen backend: "llvm" (default) or "c11" (ISO C11 backend)
  --target <triple> Target triple for cross-compilation (e.g. "aarch64-unknown-linux-gnu")
  --all-targets     Check every canonical platform target (`lowlight check`)
  --release         Optimize (-O2); bounds, division, and shift checks stay on
  --cc <compiler>   C/LLVM compiler executable (default: $LOWLIGHT_CC, $CC, or clang/cc)
  --debug-prefix-map OLD=NEW  Record paths under OLD as under NEW in debug info (repeatable); std sources are always recorded under /lowlight/std
  --stdio           Run Language Server Protocol (LSP 3.17) over stdin/stdout
  --log <file>      Append JSON-RPC LSP trace logs to <file>
```

* **Debug builds (default)**: Compile with `-g -O0` and deterministic runtime bounds/shift checks with Lowlight `.ll:line` panic locations.
* **Release builds (`--release`)**: Compile with `-O2`. Bounds, division, and shift checks stay on, so release builds trap exactly like debug builds.

---

## VS Code Extension & Language Server (LSP)

Lowlight ships with a built-in, zero-dependency **LSP 3.17** server (`lowlight lsp --stdio`) and ready-to-install editor integrations for **VS Code / Cursor** ([`editors/vscode/`](./editors/vscode)), **Neovim** ([`editors/nvim/`](./editors/nvim)), and **JetBrains IDEs** ([`editors/jetbrains/`](./editors/jetbrains)):

* **Real-time diagnostics** as you type (syntax, types, generics, Model 2A ownership/moves/borrows, `Arena` escapes, `const`/`comptime` evaluation, and `?T` / `name?` optional rules).
* **Context-aware autocomplete** for `.` / `?.` fields & UFCS methods (with auto-`?` insertion on optional chains), `Struct[...]` remaining fields, `: Type` annotations, `comp.*`/`type.*` namespaces, `import "..."` modules, narrowed `if(x?)` locals, intrinsics, and snippets.
* **Hover inspector** (including evaluated `const` values), **cross-module Go-to-Definition**, **UFCS signature help**, **expand preview** (`lowlight expand`), **target switcher**, **document outline symbols**, **quick-fix code actions** (`Cmd+.`), syntax highlighting, and an editor **Run (`▶`)** button.

### Drop-In Install into VS Code
* **From VS Code UI**: Press `Cmd+Shift+P` → **`Extensions: Install from VSIX...`** → select the packaged `.vsix` in `editors/vscode/` (or regenerate anytime with `python3 editors/vscode/package_vsix.py`).
* **One-line installer**:
  ```sh
  ./editors/vscode/install.sh
  ```

---

## Language Highlights

### 1. Explicit Mutability, Compile-Time `const`, & Transparent Ownership (Model 2A)
* `const` marks compile-time values (baked into static `.rodata` with zero startup work) and pure functions callable at both compile time and runtime; `bind` is deeply immutable at runtime; `let` is mutable.
* Parameters **borrow read-only** (`x: T`) by default, **borrow mutably** (`x: &T`, requiring `&` at direct call sites so mutations are never hidden), or **consume ownership** (`x: own T`, requiring `own` when moving a named Resource variable).

```lowlight
define Buffer struct [
	tag: string,
	bytes: [u8],
]

bind Buffer.drop = fn(&self): {
	println("closing ${self.tag} (${self.bytes.len()} bytes)")
}

bind append_header = fn(buf: &Buffer, magic: u8): {
	buf.bytes.push(magic)
}

bind main = fn(): {
	let pkt = Buffer[tag: "net", bytes: [0x01, 0x02]]
	append_header(&pkt, 0xFF) // `&` makes mutation visible at the call site
} // `pkt` deterministically runs `Buffer.drop`, then frees `bytes` and `tag`
```

### 2. Visual Optional Safety (`?T` and `name?`)
Every variable, parameter, or struct field of type `?T` **must** end with `?` (`user?`). Any identifier without `?` (`user`) is guaranteed at a glance to be non-null:

```lowlight
const parse_port = fn(raw: string) ?int: {
	let n = parse_int(raw) ?? func <- none
	if(n > 0 and n <= 65535): n else: none
}

bind main = fn(): {
	let port? = parse_port("8080")
	if(port?): {
		println("Listening on $port") // `port` (no `?`) is narrowed to `int`!
	}
}
```

### 3. First-Class Compile-Time Execution (`const`, `comptime`, & Reflection)
Evaluate pure Lowlight functions, generate static `.rodata` tables with zero startup cost, parameterize types by values (`[N: const int]`), branch per target (`comptime if(comp.TARGET.os == ...)`), and inspect types via `@comptime_only` reflection (`comp.fields_of[T]()`, `@derivable`) with `lowlight expand` inspection:

```lowlight
const fib = fn(n: int) int:
	if(n <= 1): n else: fib(n - 1) + fib(n - 2)

const FIB_12 = fib(12)
```

### 4. Expression Control Flow & Targeted Unwinding (`<-`)
`{ ... }`, `if`, `for`, `while`, and `match` are expressions, and `target <- [val]` unwinds cleanly across any lexical scope while running all intermediate `Drop` destructors in reverse declaration order:
* `<- val` (enclosing `{}` block), `if <- val`, `match <- val`
* `for <- val` (break loop with value), `next <-` / `next <- val` (continue loop)
* `label <- val` / `next label <-` (labeled loops & blocks)
* `func <- val` (early function/lambda return)

### 5. Cyclic Graphs Without GC: `Arena` & `Ref[T]` + Generational `Pool[T]`
* **`Arena` & `Ref[T]`**: Bump-allocates graph/AST nodes (`let n = arena.alloc(Node[...])`), runs destructors on any heap fields inside arena objects when `arena` resets or drops, and statically prevents `Ref[T]` from escaping the arena's lexical scope.
* **`std/pool/pool.ll`**: Provides generic `Pool[T]` and `Handle[T]` (`index` + `generation`) for dynamic entity graphs with $O(1)$ slot reuse and safe stale-handle detection. `pool[h].name = "b"` changes a value in place.

### 6. Low-Level `unsafe`, Raw Pointers & C ABI FFI
```lowlight
import "std/raw"

extern "string.h"
extern memcmp as c_memcmp: fn(a: raw.Ptr[u8], b: raw.Ptr[u8], n: u64) i32

define packed WireHeader struct [
	magic: u16,
	version: u8,
	flags: u8,
	payload_len: u32,
]
```

---

## Repository Structure (Compiler Blueprint)

The Go compiler is structured with clean, explicit data structures and zero external dependencies so it serves as a direct 1-to-1 blueprint for porting to C and eventual self-hosting in Lowlight:

| Path | Description |
| :--- | :--- |
| [`SPECIFICATION.md`](./SPECIFICATION.md) | Authoritative Lowlight v1.0 Language Specification |
| [`CONVENTIONS.md`](./CONVENTIONS.md) | Idiomatic Lowlight Style Guide & Naming Conventions |
| [`IMPLEMENTATION.md`](./IMPLEMENTATION.md) | Architecture, Runtime, LLVM IR & ISO C11 Backends, and Toolchain Guide |
| [`AGENTS.md`](./AGENTS.md) / [`.ptm-project`](./.ptm-project) | Project task, dependency & roadmap tracking via `ptm` (project `LOW`) |
| [`README.md`](./README.md) | Quickstart, CLI reference, language tour & compiler overview |
| [`VERSION_HISTORY.md`](./VERSION_HISTORY.md) | Complete version history, archive index, and changelog |
| [`cmd/lowlight/`](./cmd/lowlight) | CLI entrypoint (`build`, `run`, `test`, `check`, `expand`, `emit-llvm`, `emit-c`, `init`, `new`, `add`, `remove`, `fetch`, `update`, `vendor`, `tree`, `fmt`, `doc`, `lsp`, `version`, `help`) |
| [`cmd/lowlight-site/`](./cmd/lowlight-site) | Static documentation site generator ([`website/`](./website)) |
| [`internal/diag/`](./internal/diag) | Source spans, structured error codes, and caret diagnostics with hints |
| [`internal/token/`](./internal/token) & [`internal/lexer/`](./internal/lexer) | Lexer (`name?` optional idents, string interpolation, contextual Go-style semicolon insertion) |
| [`internal/ast/`](./internal/ast) & [`internal/parser/`](./internal/parser) | Recursive-descent + Pratt expression parser with multiline trailing-comma enforcement |
| [`internal/types/`](./internal/types) | Type representations, Plain vs. Resource classification, unified `List[T]` / `Array[T]` hooks |
| [`internal/sema/`](./internal/sema) | Multi-module imports, monomorphization, Model 2A move/drop tracking, borrow exclusivity, `Arena` escape analysis, tolerant IDE check mode |
| [`internal/lsp/`](./internal/lsp) | Zero-dependency LSP 3.17 server (live diagnostics, autocomplete, hover, definition, signature help, outline, quick fixes) |
| [`internal/ir/`](./internal/ir) | Mid-Level IR (MIR) lowering with explicit scope unwind drop edges, closure environments, and vtables |
| [`internal/codegen/`](./internal/codegen) | Direct LLVM IR generator (`llvmgen.go`) + ISO C11 emitter (`cgen.go`) + embedded UB-free runtime header |
| [`internal/driver/`](./internal/driver) | End-to-end compilation, cross-compilation target plumbing, and LLVM/C11 toolchain driver |
| [`internal/format/`](./internal/format), [`internal/docgen/`](./internal/docgen), [`internal/markdown/`](./internal/markdown), [`internal/manifest/`](./internal/manifest), & [`internal/site/`](./internal/site) | AST formatter, API doc generator, CommonMark parser/renderer, `lowlight.toml` / `lowlight.lock` manifest resolver, and site builder |
| [`editors/`](./editors) | Official IDE integrations: [VS Code](./editors/vscode), [Neovim](./editors/nvim), and [JetBrains](./editors/jetbrains) |
| [`std/`](./std) | Standard library (`std/<pkg>/<pkg>.ll`): [`core/`](./std/core), [`raw/`](./std/raw), [`chars/`](./std/chars/chars.ll), [`collections/`](./std/collections), [`derive/`](./std/derive/derive.ll), [`env/`](./std/env/env.ll), [`fs/`](./std/fs/fs.ll), [`http/`](./std/http/http.ll), [`json/`](./std/json/json.ll), [`math/`](./std/math/math.ll), [`net/`](./std/net/net.ll), [`os/`](./std/os/os.ll), [`path/`](./std/path/path.ll), [`process/`](./std/process/process.ll), [`thread/`](./std/thread/thread.ll), [`sync/`](./std/sync), [`channel/`](./std/channel/channel.ll), [`select/`](./std/select/select.ll), [`io/`](./std/io/io.ll), [`flag/`](./std/flag/flag.ll), [`pool/`](./std/pool/pool.ll), [`sort/`](./std/sort/sort.ll), [`strconv/`](./std/strconv/strconv.ll), [`strfmt/`](./std/strfmt/strfmt.ll), [`strings/`](./std/strings/strings.ll), [`term/`](./std/term/term.ll), [`test/`](./std/test/test.ll), [`time/`](./std/time/time.ll), [`unicode/`](./std/unicode/unicode.ll) |
| [`examples/`](./examples) | 12 end-to-end showcase programs covering every language subsystem |
| [`tests/`](./tests) | Strict test suites covering both LLVM and C11 backends, ASan/UBSan & zero-leak verification |

---

## Running the Test Suite

```sh
make test       # go test ./... and the std suites on both backends
make ci         # everything CI runs
```

The test suite runs:
1. Lexer unit tests (unwind `<-` vs `< -`, string interpolation, auto-semicolon rules).
2. Parser unit tests (full grammar, trailing-comma rules, unwind placement restrictions).
3. Semantic safety tests (use-after-move, `bind` deep immutability, `&` borrow conflicts, `Arena` escapes, `name?` rules, exhaustiveness, `unsafe` gating).
4. LSP end-to-end tests (JSON-RPC framing, real-time syntax/ownership/optional diagnostics, all autocomplete contexts, hover, cross-file go-to-definition, UFCS signature help, document symbols, and quick fixes).
5. Strict end-to-end native compilation & execution across both LLVM and C11 backends under **`-std=c11 -Wall -Wextra -Werror -fsanitize=address,undefined`** and **`LOWLIGHT_CHECK_LEAKS=1`**.

## AI Agent Setup

Tasks are tracked with `ptm`. Its config files for AI coding tools are not in git, so run `ptm setup` once in each new clone, for the tool you use:

```bash
ptm setup claude -p LOW --remote https://<your-ptm-server>   # or: ptm setup antigravity ...
```

Leave out `--remote` to use a local ptm database.
