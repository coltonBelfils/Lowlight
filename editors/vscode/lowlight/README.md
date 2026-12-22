# Lowlight Language Support for VS Code

Official **Lowlight v1.0** language extension powered by the native Go `lowlight lsp` server (zero external Node/npm dependencies).

## Features

- **Real-Time Diagnostics** (as you type, no save required):
  - Lexer & parser syntax errors (including multiline trailing-comma checks and string interpolation)
  - Full type checking, generics monomorphization, and interface structural/method satisfaction
  - **Model 2A Ownership & Borrow Safety**: use-after-move, `&` mutable borrow exclusivity, `bind` deep immutability, and `Arena` `Ref[T]` lexical escape detection
  - **Visual Optional Safety**: `?T` / `name?` identifier rules, `if(x?)` flow narrowing, and `?.` optional chaining
- **Context-Aware Autocomplete & Rendered Docs**:
  - `.` and `?.` member fields, methods (UFCS & generic templates), enum variants (`Color.red`), imported module exports (`math.lerp`), `Arena.alloc` / `reset`, and built-in slice/map/string methods (with automatic `?` insertion on optional chains!)
  - Rich Markdown docs with ``[`Symbol`]`` intra-doc links, `# Arguments`/`# Returns`/`# Errors`/`# Panics` sections, and clickable `[View source]` links across hover, completion, and signature help
- **Semantic Tokens, References & Cross-File Navigation**:
  - AST semantic highlighting (`declaration`, `readonly`, `documentation`, `defaultLibrary` modifiers)
  - Cross-file Find All References (`Shift+F12`), Go to Type Definition, Go to Declaration, Go to Implementation (`Cmd+F12`), Workspace Symbol Search (`Cmd+T`), Folding & Selection Ranges, and scope-isolated / cross-file Rename (`F2`)
- **Code Actions, Generators & Refactorings (`Cmd+.` / `Ctrl+.`)**:
  - Quick fixes for `&`, `own`/`.copy()`, `?` and `!` name suffixes (renaming every use), `!` -> `not `, trailing commas, `?.`, missing `match` arms, top-level `let` -> `bind`, `unsafe`, `@must_use`, missing struct fields, missing interface methods, and auto-imports
  - Code generators (`Implement <Iface> for <Type>`, `Derive <Iface> for <Type>`, `<Type>.new`, Iteration B doc skeleton, `@test` scaffolding for functions and methods)
  - Refactorings (extract variable, extract function, toggle `{ ... }` single-expr block, flip `if/else`, add explicit `: Type`)
  - Generated code is formatted: on code that was already formatted, every action leaves exactly what `lowlight fmt` would write
- **Canonical Formatting (`Shift+Alt+F`)**:
  - Built-in AST formatter respecting `.lowlightfmt` or VS Code `lowlight.format.*` settings (`\t` tabs, 100-char line width, `if(`/single-expression block unwrapping)
- **Run Button (`▶`)**: Run the active `.ll` file directly from the editor title bar (`Lowlight: Run Current File`)
- **Debugging**: set breakpoints in `.ll` files and press `F5` to debug the open file (no `launch.json` needed), or use `Debug` beside `▶ Run` on `main` and on each test, the debug button in the editor title bar, or the `Debug` profile in the Test Explorer. Variables show Lowlight values (strings, lists, maps, optionals, enums, results, interfaces) and the program stops where it panics, with the message (turn this off under **Breakpoints → Panics**). Needs `lldb-dap`: on macOS it comes with the Xcode Command Line Tools; on Linux install `lldb` (LLVM 16 or newer). `lowlight env` shows which one is used. A `launch.json` configuration of type `lowlight` takes `program` (a file or package directory), `args`, `env`, `cwd`, `release`, `target`, `test` and `run` (debug tests matching a regular expression), `stopOnEntry`, `runInTerminal` (for programs that read input) and `showRegisters`; `"request": "attach"` takes a `pid`.
- **Rich TextMate Highlighting & Snippets**: Full syntax coloring for `?` optional and `!` result identifiers, `define Name result [...]`, `default panic`, `${...}` string interpolation, `<-` targeted unwinds, `Arena`/`own`/`unsafe`, the `fn`/`cl` function keywords, the interfaces inside `@derive(...)`, and built-in code snippets that expand to exactly what `lowlight fmt` produces (`fn`, `fne`, `fnl`, `cl`, `meth`, `struct`, `derive`, `enum`, `result`, `interface`, `if`, `if?`, `ifas`, `forr`, `forin`, `fori`, `while`, `match`, `chain`, `chainw`, `unwrap`, `test`, `unsafe`)
- **Smart Enter Indentation**: Pressing Enter after a header ending in `:` (`if(x):`, `bind f = fn(x: int) int:`, `else:`, `when X:`, a result chain `load(path):`) indents the body; after a single-expression body the next line returns to the header's level, ready for `else:` or the next statement. Splitting a `//` comment continues it on the new line.
- **Result Types**: hover, go to definition, semantic highlighting, and completion for `define Name result [...]`, a chain's bare failure names (`when missing(why):`), and members after `!.` (`!.value(x)`, `!.err(e)`); quick fixes rename a result variable to end in `!` everywhere it is used

## Commands

| Command | Description |
| :--- | :--- |
| `Lowlight: Run Current File` | Compiles and runs the active `.ll` file in the integrated terminal |
| `Lowlight: Debug Current File` | Builds the active `.ll` file with debug info and starts debugging it (`lowlight.debugFile`) |
| `Lowlight: Expand Document (Comptime & Derives)` | Opens a virtual preview showing the `comptime` and `@derive`-expanded source (`lowlight.expandDocument`) |
| `Lowlight: Switch Compilation Target` | Switches the active IDE target triple via `lowlight/setTarget` (`lowlight.setTarget`) |
| `Lowlight: Restart Language Server` | Restarts the `lowlight lsp --stdio` background process |
| `Lowlight: Show Language Server Output` | Opens the Lowlight Language Server log panel |

## Extension Settings

| Setting | Default | Description |
| :--- | :--- | :--- |
| `lowlight.serverPath` | `""` | Custom path to the `lowlight` binary (auto-detects bundled `bin/lowlight`, workspace `./lowlight`, or `PATH` when empty) |
| `lowlight.stdlibPath` | `""` | Custom directory containing `std/*.ll` (uses bundled `std/` or workspace `std/` when empty) |
| `lowlight.trace` | `false` | Log raw JSON-RPC LSP traffic to the Output panel |
| `lowlight.format.indent` | `"tabs"` | Default indentation (`"tabs"` or `"spaces"`) when `.lowlightfmt` is absent |
| `lowlight.format.tabWidth` | `4` | Visual tab width / spaces-per-indent when `.lowlightfmt` is absent |
| `lowlight.format.lineWidth` | `100` | Maximum formatter line width when `.lowlightfmt` is absent |
| `lowlight.inlayHints.types` | `true` | Display inferred type inlay hints |
| `lowlight.inlayHints.parameters` | `true` | Display parameter name inlay hints on calls |
| `lowlight.target` | `""` | Target triple for IDE checking and `comptime` evaluation (`lowlight/setTarget`) |
| `lowlight.test.useTerminal` | `false` | Run tests via the integrated terminal instead of VS Code's native Testing UI |
