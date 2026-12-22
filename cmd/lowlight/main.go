// Command lowlight is the Lowlight v1.0 compiler and package manager CLI.
package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"lowlight/internal/driver"
	"lowlight/internal/lsp"
	"lowlight/internal/manifest"
)

func main() {
	os.Exit(runCLI(os.Args[1:]))
}

func runCLI(args []string) int {
	if len(args) == 0 {
		printUsage(os.Stderr)
		return 1
	}

	sub := args[0]
	rest := args[1:]

	switch sub {
	case "help", "-h", "--help":
		printUsage(os.Stdout)
		return 0

	case "version", "-v", "--version":
		backendDesc := "direct LLVM IR backend"
		if (driver.Options{}).EffectiveBackend() == driver.BackendC11 {
			backendDesc = "C11 backend"
		}
		fmt.Printf("lowlight %s (v1.0 specification, %s)\n", driver.Version, backendDesc)
		return 0

	case "env":
		return runEnv(rest, os.Stdout, os.Stderr)

	case "check":
		opts, _, err := parseCommonFlags(rest, false, false, true)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		if opts.AllTargets && opts.TargetTriple != "" {
			fmt.Fprintln(os.Stderr, "error: cannot combine --all-targets with --target")
			return 1
		}
		if opts.Workspace {
			return runWorkspaceCheck(opts)
		}
		if opts.AllTargets {
			warnings, err := driver.CheckAllTargets(opts)
			if warnings != "" {
				fmt.Fprint(os.Stderr, warnings)
			}
			if err != nil {
				fmt.Fprint(os.Stderr, err.Error())
				if !strings.HasSuffix(err.Error(), "\n") {
					fmt.Fprintln(os.Stderr)
				}
				return 1
			}
			return 0
		}
		_, warnings, err := driver.Check(opts)
		if err != nil {
			fmt.Fprint(os.Stderr, err.Error())
			if !strings.HasSuffix(err.Error(), "\n") {
				fmt.Fprintln(os.Stderr)
			}
			return 1
		}
		if warnings != "" {
			fmt.Fprint(os.Stderr, warnings)
		}
		return 0

	case "expand":
		opts, _, err := parseCommonFlags(rest, true, false, false)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		expanded, warnings, err := driver.Expand(opts)
		if warnings != "" {
			fmt.Fprint(os.Stderr, warnings)
		}
		if err != nil {
			fmt.Fprint(os.Stderr, err.Error())
			if !strings.HasSuffix(err.Error(), "\n") {
				fmt.Fprintln(os.Stderr)
			}
			return 1
		}
		if opts.OutPath != "" {
			if err := os.WriteFile(opts.OutPath, []byte(expanded), 0o644); err != nil {
				fmt.Fprintf(os.Stderr, "error writing %s: %v\n", opts.OutPath, err)
				return 1
			}
		} else {
			fmt.Print(expanded)
		}
		return 0

	case "emit-c":
		opts, _, err := parseCommonFlags(rest, true, false, false)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		cSrc, _, err := driver.EmitC(opts)
		if err != nil {
			fmt.Fprint(os.Stderr, err.Error())
			if !strings.HasSuffix(err.Error(), "\n") {
				fmt.Fprintln(os.Stderr)
			}
			return 1
		}
		if opts.OutPath != "" {
			if err := os.WriteFile(opts.OutPath, []byte(cSrc), 0o644); err != nil {
				fmt.Fprintf(os.Stderr, "error writing %s: %v\n", opts.OutPath, err)
				return 1
			}
		} else {
			fmt.Print(cSrc)
		}
		return 0

	case "emit-llvm":
		opts, _, err := parseCommonFlags(rest, true, false, false)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		opts.Backend = driver.BackendLLVM
		llvmSrc, _, err := driver.EmitLLVM(opts)
		if err != nil {
			fmt.Fprint(os.Stderr, err.Error())
			if !strings.HasSuffix(err.Error(), "\n") {
				fmt.Fprintln(os.Stderr)
			}
			return 1
		}
		if opts.OutPath != "" {
			if err := os.WriteFile(opts.OutPath, []byte(llvmSrc), 0o644); err != nil {
				fmt.Fprintf(os.Stderr, "error writing %s: %v\n", opts.OutPath, err)
				return 1
			}
		} else {
			fmt.Print(llvmSrc)
		}
		return 0

	case "build":
		opts, _, err := parseCommonFlags(rest, true, false, false)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		opts.DebugDefault = true
		if opts.Workspace {
			return runWorkspaceBuild(opts)
		}
		if _, err := driver.Build(opts); err != nil {
			printStderrLine(err.Error())
			return 1
		}
		return 0

	case "run":
		opts, progArgs, err := parseCommonFlags(rest, false, true, false)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		code, err := driver.Run(opts, progArgs, os.Stdout, os.Stderr)
		if err != nil {
			printStderrLine(err.Error())
			return 1
		}
		return code

	case "test":
		opts, err := parseTestFlags(rest)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		code, err := driver.Test(opts, os.Stdout, os.Stderr)
		if err != nil {
			printStderrLine(err.Error())
			return 1
		}
		return code

	case "debug":
		return runDebug(rest)

	case "dap":
		return runDap(rest)

	case "init":
		return runInit(rest, os.Stdout, os.Stderr)

	case "new":
		return runNew(rest, os.Stdout, os.Stderr)

	case "add":
		return runAdd(rest, os.Stdout, os.Stderr)

	case "remove":
		return runRemove(rest, os.Stdout, os.Stderr)

	case "fetch":
		return runFetch(rest, os.Stdout, os.Stderr)

	case "update":
		return runUpdate(rest, os.Stdout, os.Stderr)

	case "vendor":
		return runVendor(rest, os.Stdout, os.Stderr)

	case "tree":
		return runTree(rest, os.Stdout, os.Stderr)

	case "lsp":
		return runLSP(rest)

	case "fmt":
		return runFmt(rest)

	case "doc":
		return runDoc(rest)

	default:
		fmt.Fprintf(os.Stderr, "error: unknown subcommand %q\n\n", sub)
		printUsage(os.Stderr)
		return 1
	}
}

func printStderrLine(msg string) {
	if strings.HasSuffix(msg, "\n") {
		fmt.Fprint(os.Stderr, msg)
	} else {
		fmt.Fprintln(os.Stderr, msg)
	}
}

func sortedMembers(ctx *manifest.ProjectContext) []*manifest.Manifest {
	if ctx == nil {
		return nil
	}
	if len(ctx.WorkspaceMembers) == 0 {
		if ctx.ActiveManifest != nil {
			return []*manifest.Manifest{ctx.ActiveManifest}
		}
		return nil
	}
	names := make([]string, 0, len(ctx.WorkspaceMembers))
	for n := range ctx.WorkspaceMembers {
		names = append(names, n)
	}
	sort.Strings(names)
	out := make([]*manifest.Manifest, 0, len(names))
	for _, n := range names {
		out = append(out, ctx.WorkspaceMembers[n])
	}
	return out
}

func runWorkspaceCheck(opts driver.Options) int {
	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	ctx, err := manifest.DiscoverProject(cwd)
	if err != nil || ctx == nil {
		fmt.Fprintf(os.Stderr, "error: --workspace requires a lowlight.toml workspace\n")
		return 1
	}
	members := sortedMembers(ctx)
	exitCode := 0
	for _, m := range members {
		mOpts := opts
		mOpts.Workspace = false
		mOpts.Package = m.Package.Name
		mOpts.EntryPath = ""
		mOpts.ManifestCtx = &manifest.ProjectContext{
			ActiveManifest:    m,
			WorkspaceManifest: ctx.WorkspaceManifest,
			WorkspaceMembers:  ctx.WorkspaceMembers,
		}
		if opts.AllTargets {
			warnings, checkErr := driver.CheckAllTargets(mOpts)
			if warnings != "" {
				fmt.Fprint(os.Stderr, warnings)
			}
			if checkErr != nil {
				printStderrLine(checkErr.Error())
				exitCode = 1
			}
			continue
		}
		_, warnings, checkErr := driver.Check(mOpts)
		if warnings != "" {
			fmt.Fprint(os.Stderr, warnings)
		}
		if checkErr != nil {
			printStderrLine(checkErr.Error())
			exitCode = 1
		}
	}
	return exitCode
}

func runWorkspaceBuild(opts driver.Options) int {
	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	ctx, err := manifest.DiscoverProject(cwd)
	if err != nil || ctx == nil {
		fmt.Fprintf(os.Stderr, "error: --workspace requires a lowlight.toml workspace\n")
		return 1
	}
	members := sortedMembers(ctx)
	exitCode := 0
	for _, m := range members {
		mOpts := opts
		mOpts.Workspace = false
		mOpts.Package = m.Package.Name
		mOpts.EntryPath = ""
		mOpts.OutPath = ""
		mOpts.ManifestCtx = &manifest.ProjectContext{
			ActiveManifest:    m,
			WorkspaceManifest: ctx.WorkspaceManifest,
			WorkspaceMembers:  ctx.WorkspaceMembers,
		}
		if _, buildErr := driver.Build(mOpts); buildErr != nil && !errors.Is(buildErr, driver.ErrNoMain) {
			printStderrLine(buildErr.Error())
			exitCode = 1
		}
	}
	return exitCode
}

// addDebugPrefixMap adds an OLD=NEW pair from --debug-prefix-map.
func addDebugPrefixMap(opts *driver.Options, m string) error {
	if old, _, ok := strings.Cut(m, "="); !ok || old == "" {
		return fmt.Errorf("--debug-prefix-map needs OLD=NEW, not %q", m)
	}
	opts.DebugPrefixMap = append(opts.DebugPrefixMap, m)
	return nil
}

func parseCommonFlags(args []string, allowOut, allowProgArgs, allowAllTargets bool) (driver.Options, []string, error) {
	var opts driver.Options
	if cflags := os.Getenv("LOWLIGHT_CFLAGS"); cflags != "" {
		opts.ExtraCFlags = append(opts.ExtraCFlags, strings.Fields(cflags)...)
	}
	var progArgs []string

flagLoop:
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" && allowProgArgs {
			progArgs = append(progArgs, args[i+1:]...)
			break
		}
		switch arg {
		case "--release":
			opts.Release = true
			opts.ReleaseSet = true
		case "--native":
			opts.Native = true
		case "--strict-fp":
			opts.StrictFP = true
		case "-g", "--debug-info":
			opts.DebugInfo = true
		case "--workspace":
			opts.Workspace = true
		case "--locked":
			opts.Locked = true
		case "--offline":
			opts.Offline = true
		case "--no-incremental":
			opts.NoIncremental = true
		case "-p", "--package":
			if i+1 >= len(args) {
				return opts, nil, fmt.Errorf("missing argument for %s", arg)
			}
			i++
			opts.Package = args[i]
		case "--backend":
			if i+1 >= len(args) {
				return opts, nil, fmt.Errorf("missing argument for --backend")
			}
			i++
			switch strings.ToLower(args[i]) {
			case "llvm", "ll":
				opts.Backend = driver.BackendLLVM
			case "c", "c11":
				opts.Backend = driver.BackendC11
			default:
				return opts, nil, fmt.Errorf("unknown backend %q (expected 'c11' or 'llvm')", args[i])
			}
		case "--opt":
			if i+1 >= len(args) {
				return opts, nil, fmt.Errorf("missing argument for --opt")
			}
			i++
			if err := setOptLevel(&opts, args[i]); err != nil {
				return opts, nil, err
			}
		case "--cc":
			if i+1 >= len(args) {
				return opts, nil, fmt.Errorf("missing argument for --cc")
			}
			i++
			opts.CC = args[i]
		case "--target":
			if i+1 >= len(args) {
				return opts, nil, fmt.Errorf("missing argument for --target")
			}
			i++
			opts.TargetTriple = args[i]
		case "--debug-prefix-map":
			if i+1 >= len(args) {
				return opts, nil, fmt.Errorf("missing argument for --debug-prefix-map")
			}
			i++
			if err := addDebugPrefixMap(&opts, args[i]); err != nil {
				return opts, nil, err
			}
		case "--all-targets":
			if !allowAllTargets {
				return opts, nil, fmt.Errorf("--all-targets is only supported on `lowlight check`")
			}
			opts.AllTargets = true
		case "-o":
			if !allowOut {
				return opts, nil, fmt.Errorf("-o is not supported for this command")
			}
			if i+1 >= len(args) {
				return opts, nil, fmt.Errorf("missing argument for -o")
			}
			i++
			opts.OutPath = args[i]
		default:
			if strings.HasPrefix(arg, "--backend=") {
				val := strings.TrimPrefix(arg, "--backend=")
				switch strings.ToLower(val) {
				case "llvm", "ll":
					opts.Backend = driver.BackendLLVM
				case "c", "c11":
					opts.Backend = driver.BackendC11
				default:
					return opts, nil, fmt.Errorf("unknown backend %q (expected 'c11' or 'llvm')", val)
				}
				continue
			}
			if strings.HasPrefix(arg, "--opt=") {
				if err := setOptLevel(&opts, strings.TrimPrefix(arg, "--opt=")); err != nil {
					return opts, nil, err
				}
				continue
			}
			if strings.HasPrefix(arg, "--cc=") {
				opts.CC = strings.TrimPrefix(arg, "--cc=")
				continue
			}
			if strings.HasPrefix(arg, "--target=") {
				opts.TargetTriple = strings.TrimPrefix(arg, "--target=")
				continue
			}
			if m, ok := strings.CutPrefix(arg, "--debug-prefix-map="); ok {
				if err := addDebugPrefixMap(&opts, m); err != nil {
					return opts, nil, err
				}
				continue
			}
			if strings.HasPrefix(arg, "--package=") {
				opts.Package = strings.TrimPrefix(arg, "--package=")
				continue
			}
			if strings.HasPrefix(arg, "-p=") {
				opts.Package = strings.TrimPrefix(arg, "-p=")
				continue
			}
			if len(arg) > 0 && arg[0] == '-' {
				return opts, nil, fmt.Errorf("unknown flag %q", arg)
			}
			if opts.EntryPath == "" {
				opts.EntryPath = arg
				if allowProgArgs {
					// All remaining arguments after <path> in `lowlight run` belong to the program.
					if i+1 < len(args) {
						if args[i+1] == "--" {
							progArgs = append(progArgs, args[i+2:]...)
						} else {
							progArgs = append(progArgs, args[i+1:]...)
						}
					}
					break flagLoop
				}
			} else {
				return opts, nil, fmt.Errorf("unexpected extra argument %q", arg)
			}
		}
	}
	if opts.Native && opts.TargetTriple != "" {
		return opts, nil, errNativeCross
	}

	if opts.EntryPath == "" && opts.Package == "" && !opts.Workspace {
		// Allow zero-arg invocation inside a `lowlight.toml` project or workspace (§14.7).
		if cwd, err := os.Getwd(); err == nil {
			if ctx, derr := manifest.DiscoverProject(cwd); derr == nil && ctx != nil {
				return opts, progArgs, nil
			}
		}
		return opts, nil, fmt.Errorf("missing <file.ll|dir> path (or run inside a directory containing lowlight.toml)")
	}
	return opts, progArgs, nil
}

var errNativeCross = fmt.Errorf("--native tunes for the build machine's CPU and cannot be combined with --target")

// setOptLevel validates and stores an --opt level.
func setOptLevel(opts *driver.Options, level string) error {
	level = strings.TrimPrefix(strings.TrimSpace(level), "-O")
	if !driver.ValidOptLevel(level) {
		return fmt.Errorf("invalid --opt level %q (expected 0, 1, 2, 3, s or z)", level)
	}
	opts.OptLevel = level
	return nil
}

func parseTestFlags(args []string) (driver.Options, error) {
	var opts driver.Options
	if cflags := os.Getenv("LOWLIGHT_CFLAGS"); cflags != "" {
		opts.ExtraCFlags = append(opts.ExtraCFlags, strings.Fields(cflags)...)
	}
	opts.TestMode = true
	var targets []string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch arg {
		case "--release":
			opts.Release = true
			opts.ReleaseSet = true
		case "--native":
			opts.Native = true
		case "--strict-fp":
			opts.StrictFP = true
		case "-g", "--debug-info":
			opts.DebugInfo = true
		case "--json":
			opts.TestJSON = true
		case "--list":
			opts.TestList = true
		case "--workspace":
			opts.Workspace = true
		case "--locked":
			opts.Locked = true
		case "--offline":
			opts.Offline = true
		case "--no-incremental":
			opts.NoIncremental = true
		case "-p", "--package":
			if i+1 >= len(args) {
				return opts, fmt.Errorf("missing argument for %s", arg)
			}
			i++
			opts.Package = args[i]
		case "--backend":
			if i+1 >= len(args) {
				return opts, fmt.Errorf("missing argument for --backend")
			}
			i++
			switch strings.ToLower(args[i]) {
			case "llvm", "ll":
				opts.Backend = driver.BackendLLVM
			case "c", "c11":
				opts.Backend = driver.BackendC11
			default:
				return opts, fmt.Errorf("unknown backend %q (expected 'c11' or 'llvm')", args[i])
			}
		case "--opt":
			if i+1 >= len(args) {
				return opts, fmt.Errorf("missing argument for --opt")
			}
			i++
			if err := setOptLevel(&opts, args[i]); err != nil {
				return opts, err
			}
		case "--cc":
			if i+1 >= len(args) {
				return opts, fmt.Errorf("missing argument for --cc")
			}
			i++
			opts.CC = args[i]
		case "--target":
			if i+1 >= len(args) {
				return opts, fmt.Errorf("missing argument for --target")
			}
			i++
			opts.TargetTriple = args[i]
		case "--debug-prefix-map":
			if i+1 >= len(args) {
				return opts, fmt.Errorf("missing argument for --debug-prefix-map")
			}
			i++
			if err := addDebugPrefixMap(&opts, args[i]); err != nil {
				return opts, err
			}
		case "-run", "--run":
			if i+1 >= len(args) {
				return opts, fmt.Errorf("missing argument for %s", arg)
			}
			i++
			opts.TestFilter = args[i]
		default:
			if strings.HasPrefix(arg, "--backend=") {
				val := strings.TrimPrefix(arg, "--backend=")
				switch strings.ToLower(val) {
				case "llvm", "ll":
					opts.Backend = driver.BackendLLVM
				case "c", "c11":
					opts.Backend = driver.BackendC11
				default:
					return opts, fmt.Errorf("unknown backend %q (expected 'c11' or 'llvm')", val)
				}
				continue
			}
			if strings.HasPrefix(arg, "--opt=") {
				if err := setOptLevel(&opts, strings.TrimPrefix(arg, "--opt=")); err != nil {
					return opts, err
				}
				continue
			}
			if strings.HasPrefix(arg, "--cc=") {
				opts.CC = strings.TrimPrefix(arg, "--cc=")
				continue
			}
			if strings.HasPrefix(arg, "-run=") {
				opts.TestFilter = strings.TrimPrefix(arg, "-run=")
				continue
			}
			if strings.HasPrefix(arg, "--run=") {
				opts.TestFilter = strings.TrimPrefix(arg, "--run=")
				continue
			}
			if strings.HasPrefix(arg, "--target=") {
				opts.TargetTriple = strings.TrimPrefix(arg, "--target=")
				continue
			}
			if m, ok := strings.CutPrefix(arg, "--debug-prefix-map="); ok {
				if err := addDebugPrefixMap(&opts, m); err != nil {
					return opts, err
				}
				continue
			}
			if strings.HasPrefix(arg, "--package=") {
				opts.Package = strings.TrimPrefix(arg, "--package=")
				continue
			}
			if strings.HasPrefix(arg, "-p=") {
				opts.Package = strings.TrimPrefix(arg, "-p=")
				continue
			}
			if len(arg) > 0 && arg[0] == '-' {
				return opts, fmt.Errorf("unknown flag %q", arg)
			}
			targets = append(targets, arg)
		}
	}

	if len(targets) == 0 && opts.Package == "" && !opts.Workspace {
		targets = []string{"."}
	}
	opts.Targets = targets
	if len(targets) == 1 {
		opts.EntryPath = targets[0]
	}
	if opts.Native && opts.TargetTriple != "" {
		return opts, errNativeCross
	}
	return opts, nil
}

func runLSP(args []string) int {
	var logW io.Writer
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--stdio":
			// Default transport; accepted for compatibility with VS Code / LSP clients
		case "--log":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "error: missing file path for --log")
				return 1
			}
			i++
			f, err := os.OpenFile(args[i], os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
			if err != nil {
				fmt.Fprintf(os.Stderr, "error opening LSP log %s: %v\n", args[i], err)
				return 1
			}
			defer f.Close()
			logW = f
		default:
			fmt.Fprintf(os.Stderr, "error: unknown `lowlight lsp` flag %q\n", args[i])
			return 1
		}
	}
	srv := lsp.NewServer(os.Stdin, os.Stdout, logW)
	return srv.Serve()
}

func printUsage(w *os.File) {
	// Keep filepath referenced if needed in future expansions.
	_ = filepath.Separator
	fmt.Fprint(w, `Lowlight v1.0 Compiler & Package Manager

Usage:
  lowlight build     [-o <bin>] [-p <pkg>|--workspace] [--locked] [--offline] [--backend <llvm|c11>] [--target <triple>] [--release] [-g] [--opt <level>] [--native] [--strict-fp] [--cc <compiler>] [<path>]
  lowlight run       [-p <pkg>] [--locked] [--offline] [--backend <llvm|c11>] [--target <triple>] [--release] [-g] [--opt <level>] [--native] [--strict-fp] [--cc <compiler>] [<path>] [-- <args...>]
  lowlight test      [-p <pkg>|--workspace] [--locked] [--offline] [-run <regex>] [--list] [--json] [--backend <llvm|c11>] [--target <triple>] [--release] [-g] [--opt <level>] [--native] [--strict-fp] [--cc <compiler>] [<path...>]
  lowlight debug     [build flags] [<path>] [-- <args...>]   run a program in lldb
  lowlight debug     --test [-run <regex>] [test flags] [<path>]
  lowlight debug     --attach <pid> | --core <file> <binary>
  lowlight dap                                               debug adapter for editors (stdio)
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
  lowlight env       [--json] [<path>]   show the toolchain and which std/ a build of <path> uses
  lowlight version
  lowlight help

Flags:
  -o <path>         Output executable, LLVM IR, or C11 source path
  -p, --package <p> Select a workspace member package
  --workspace       Operate across all workspace member packages
  --locked          Require lowlight.lock to match lowlight.toml without modification
  --offline         Disallow network requests (use local cache and/or ./vendor/)
  --no-incremental  Disable incremental per-package object caching
  --backend <kind>  Codegen backend: "llvm" (default) or "c11" (ISO C11 backend)
  --target <triple> Target triple for cross-compilation (e.g. "aarch64-unknown-linux-gnu")
  --all-targets     Check across all canonical platform targets (lowlight check)
  --release         Optimize (-O2); bounds, division, and shift checks stay on
  -g, --debug-info  Include debug info (default for lowlight build without --release)
  --debug-prefix-map OLD=NEW  Record paths under OLD as under NEW in debug info (repeatable)
  --strict-fp       Never fuse float multiply-add into FMA (on by default only in --release)
  --native          Tune code for this machine's CPU (-mcpu=native / -march=native); not with --target
  --opt <level>     C/LLVM optimization level: 0, 1, 2, 3, s or z (default: 2 with --release, else 0)
  --cc <compiler>   C/LLVM compiler executable (default: $LOWLIGHT_CC, $CC, or clang/cc)
  --stdio           Run Language Server Protocol (LSP 3.17) over stdin/stdout
  --log <file>      Append JSON-RPC LSP trace logs to <file>
`)
}
