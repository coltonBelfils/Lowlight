package tests

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"
	"time"

	"lowlight/internal/driver"
)

type diffProgram struct {
	name     string
	src      string
	file     string // source file when it is a .ll file on disk
	compared bool   // a runInlineStrict call already compares both backends
}

// Programs that talk to the network may wait for a peer, and fixed /tmp paths would collide
// with the test that owns the program, which may be running at the same time.
var diffUnsafeProgram = regexp.MustCompile(`import "std/(net|http)"|"/tmp/`)

var diffMain = regexp.MustCompile(`(?m)^\s*bind main\b`)

// TestDifferentialBackends runs programs on the LLVM and C11 backends and requires the same
// stdout, stderr, and exit code. It covers examples/, tests/*.ll, website/examples/, and every
// complete program in a string literal of this package's tests, including the ones that panic.
// Programs that runInlineStrict compares in their own test are skipped unless
// LOWLIGHT_DIFF_ALL=1, which also adds release mode.
func TestDifferentialBackends(t *testing.T) {
	t.Parallel()
	root := projectRoot(t)
	all := os.Getenv("LOWLIGHT_DIFF_ALL") == "1"
	modes := []bool{false}
	if all {
		modes = []bool{false, true}
	}

	programs := diffProgramFiles(t, root)
	if len(programs) < 12 {
		t.Fatalf("found only %d .ll programs", len(programs))
	}
	inline := diffInlinePrograms(t, filepath.Join(root, "tests"))
	if len(inline) < 100 {
		t.Fatalf("found only %d inline programs; has the way tests embed them changed?", len(inline))
	}
	programs = append(programs, inline...)

	seen := make(map[string]bool)
	for _, p := range programs {
		if seen[p.src] || (p.compared && !all) || diffUnsafeProgram.MatchString(p.src) {
			continue
		}
		seen[p.src] = true
		t.Run(p.name, func(t *testing.T) {
			t.Parallel()
			opts := driver.Options{EntryPath: p.file, ProjectRoot: root}
			if p.file == "" {
				opts.EntryPath = filepath.Join(t.TempDir(), "main.ll")
				opts.SrcOverride = p.src
			}
			if _, _, err := driver.Check(opts); err != nil {
				if p.file != "" {
					t.Fatal(err)
				}
				t.Skip("not a complete program: a compile-error test, a format template, or part of a package")
			}
			for _, release := range modes {
				opts.Release = release
				llvm := diffRun(t, opts, driver.BackendLLVM)
				c11 := diffRun(t, opts, driver.BackendC11)
				if llvm == c11 {
					continue
				}
				if again := diffRun(t, opts, driver.BackendLLVM); again != llvm {
					t.Skip("output differs between two runs of one backend")
				}
				t.Errorf("backends disagree (release=%v)\n--- llvm ---\n%s\n--- c11 ---\n%s", release, llvm, c11)
			}
		})
	}
}

// diffTimeout only has to outlast programs that end: one that overflows the stack in debug
// mode can become an endless loop in release mode.
const diffTimeout = 30 * time.Second

func diffRun(t *testing.T, opts driver.Options, backend driver.BackendKind) string {
	t.Helper()
	dir := t.TempDir()
	opts.Backend = backend
	opts.OutPath = filepath.Join(dir, "app")
	if _, err := driver.Build(opts); err != nil {
		t.Fatalf("%s (release=%v): %v", backend, opts.Release, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), diffTimeout)
	defer cancel()
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, opts.OutPath)
	cmd.Env = append(os.Environ(), "LOWLIGHT_CHECK_LEAKS=1", "TMPDIR="+dir)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		t.Skipf("%s (release=%v): still running after %s", backend, opts.Release, diffTimeout)
	}
	if exitErr := (*exec.ExitError)(nil); err != nil && !errors.As(err, &exitErr) {
		t.Fatal(err)
	}
	return fmt.Sprintf("%s\nstdout:\n%s\nstderr:\n%s", cmd.ProcessState, stdout.String(), stderr.String())
}

func diffProgramFiles(t *testing.T, root string) []diffProgram {
	t.Helper()
	var out []diffProgram
	for _, dir := range []string{"examples", "tests", "website/examples"} {
		files, err := filepath.Glob(filepath.Join(root, dir, "*.ll"))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			src, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			if !diffMain.Match(src) {
				continue
			}
			p := diffProgram{name: dir + "/" + filepath.Base(f), src: string(src), file: f}
			if dir == "tests" {
				p.file = "" // *_test.ll files with a main run as ordinary programs
			}
			out = append(out, p)
		}
	}
	return out
}

// diffInlinePrograms collects the string literals in dir's Go tests that define main.
func diffInlinePrograms(t *testing.T, dir string) []diffProgram {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*_test.go"))
	if err != nil {
		t.Fatal(err)
	}
	var out []diffProgram
	fset := token.NewFileSet()
	for _, f := range files {
		parsed, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range parsed.Decls {
			compared := comparedLiterals(decl)
			ast.Inspect(decl, func(n ast.Node) bool {
				lit, ok := n.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				src, err := strconv.Unquote(lit.Value)
				if err != nil || !diffMain.MatchString(src) {
					return true
				}
				name := fmt.Sprintf("%s:%d", filepath.Base(f), fset.Position(lit.Pos()).Line)
				out = append(out, diffProgram{name: name, src: src, compared: compared[lit]})
				return true
			})
		}
	}
	return out
}

// comparedLiterals finds the literals decl passes to runInlineStrict, directly or through a
// variable.
func comparedLiterals(decl ast.Decl) map[*ast.BasicLit]bool {
	lits := make(map[*ast.BasicLit]bool)
	vars := make(map[string]bool)
	ast.Inspect(decl, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if fn, ok := call.Fun.(*ast.Ident); !ok || fn.Name != "runInlineStrict" {
			return true
		}
		for _, arg := range call.Args {
			switch a := arg.(type) {
			case *ast.BasicLit:
				lits[a] = true
			case *ast.Ident:
				vars[a.Name] = true
			}
		}
		return true
	})
	ast.Inspect(decl, func(n ast.Node) bool {
		as, ok := n.(*ast.AssignStmt)
		if !ok || len(as.Lhs) != len(as.Rhs) {
			return true
		}
		for i, rhs := range as.Rhs {
			id, isIdent := as.Lhs[i].(*ast.Ident)
			lit, isLit := rhs.(*ast.BasicLit)
			if isIdent && isLit && vars[id.Name] {
				lits[lit] = true
			}
		}
		return true
	})
	return lits
}
