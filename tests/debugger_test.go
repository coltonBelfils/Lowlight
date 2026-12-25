package tests

import (
	"debug/dwarf"
	"debug/elf"
	"debug/macho"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"

	"lowlight/internal/driver"
)

// debugSample marks each line that has code with `//*`.
const debugSample = `define Box[T] struct [
	item: T,
]

bind Box[T].get = fn(self) int: {
	// a comment
	1 //*
} //*

bind twice[T] = fn(x: T, f: scoped cl(T) T): {
	f(f(x)) //*
} //*

bind one = fn() int: 1

bind pick = fn(n: int) int: {
	let total = 0 //*
	for(i in 0..n): { //*
		let label = "v${i}" //*

		total += label.len() //*
	} //*
	if(total > 100): { //*
		func <- total //*
	} else:
		total += 1 //*
	while(total < 8): //*
		total += 3 //*
	let kind = match(total): //*
		when 1:
			"one" //*
		default:
			"many" //*

	let add = cl(x: int) int: { //*
		x + total //*
	} //*
	twice( //*
		one(), //*
		add,
	)
	total //*
} //*

bind main = fn(): {
	let b = Box[item: 5] //*
	println("${pick(2) + b.get()}") //*
} //*
`

// buildDebug builds src, saved as app.ll, with debug info.
func buildDebug(t *testing.T, src string) (bin, file string) {
	t.Helper()
	return buildDebugWith(t, src, false, driver.BackendLLVM)
}

// buildDebugRelease builds src with debug info, optimized when release is set.
func buildDebugRelease(t *testing.T, src string, release bool) (bin, file string) {
	t.Helper()
	return buildDebugWith(t, src, release, driver.BackendLLVM)
}

func buildDebugWith(t *testing.T, src string, release bool, backend driver.BackendKind) (bin, file string) {
	t.Helper()
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("clang not found")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	file = filepath.Join(dir, "app.ll")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	bin, err = driver.Build(driver.Options{
		EntryPath: file, OutPath: filepath.Join(dir, "app"), Backend: backend,
		DebugInfo: true, Release: release, ReleaseSet: release, CacheRoot: filepath.Join(dir, "cache"), ProjectRoot: projectRoot(t),
	})
	if err != nil {
		t.Fatal(err)
	}
	return bin, file
}

func readDWARF(t *testing.T, bin string) *dwarf.Data {
	t.Helper()
	var f interface{ DWARF() (*dwarf.Data, error) }
	var err error
	if runtime.GOOS == "darwin" {
		f, err = macho.Open(filepath.Join(bin+".dSYM", "Contents", "Resources", "DWARF", filepath.Base(bin)))
	} else {
		f, err = elf.Open(bin)
	}
	if err != nil {
		t.Fatal(err)
	}
	d, err := f.DWARF()
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func lineOf(t *testing.T, src, text string) int {
	t.Helper()
	i := strings.Index(src, text)
	if i < 0 {
		t.Fatalf("%q is not in the sample", text)
	}
	return 1 + strings.Count(src[:i], "\n")
}

func TestDebugInfoLinesAndFunctions(t *testing.T) {
	bin, file := buildDebug(t, debugSample)
	data := readDWARF(t, bin)
	got := map[int]bool{}
	funcs := map[string]int{}
	for r := data.Reader(); ; {
		e, err := r.Next()
		if err != nil {
			t.Fatal(err)
		}
		if e == nil {
			break
		}
		switch e.Tag {
		case dwarf.TagCompileUnit:
			lr, err := data.LineReader(e)
			if err != nil {
				t.Fatal(err)
			}
			if lr == nil {
				continue
			}
			for {
				var le dwarf.LineEntry
				if err := lr.Next(&le); errors.Is(err, io.EOF) {
					break
				} else if err != nil {
					t.Fatal(err)
				}
				// A function's own line only holds its prologue.
				if le.File != nil && le.File.Name == file && le.Line > 0 && le.IsStmt && !le.EndSequence {
					got[le.Line] = true
				}
			}
		case dwarf.TagSubprogram:
			// The C entry point is also main, and has no line.
			if name, ok := e.Val(dwarf.AttrName).(string); ok && e.Val(dwarf.AttrArtificial) == nil {
				line, _ := e.Val(dwarf.AttrDeclLine).(int64)
				funcs[name] = int(line)
			}
		}
	}

	for name, want := range map[string]int{
		"one":          lineOf(t, debugSample, "bind one"),
		"main":         lineOf(t, debugSample, "bind main"),
		"pick":         lineOf(t, debugSample, "bind pick"),
		"twice[int]":   lineOf(t, debugSample, "bind twice"),
		"Box[int].get": lineOf(t, debugSample, "bind Box[T].get"),
		fmt.Sprintf("pick.closure at line %d", lineOf(t, debugSample, "let add")): lineOf(t, debugSample, "let add"),
	} {
		if funcs[name] != want {
			t.Errorf("function %q is at line %d, want %d", name, funcs[name], want)
		}
	}
	var wrong []string
	for i, text := range strings.Split(debugSample, "\n") {
		n := i + 1
		if want := strings.HasSuffix(text, "//*"); want != got[n] && !strings.HasPrefix(text, "bind ") {
			wrong = append(wrong, fmt.Sprintf("line %d: has code = %t, want %t: %s", n, got[n], want, text))
		}
	}
	if len(wrong) > 0 {
		sort.Strings(wrong)
		t.Error(strings.Join(wrong, "\n"))
	}
}

// lldbPath finds lldb, or skips the test.
func lldbPath(t *testing.T) string {
	t.Helper()
	path, err := exec.LookPath("lldb")
	if err != nil {
		t.Skip("lldb not found: skipping debugger test")
	}
	return path
}

// runLLDB runs commands in lldb on bin and returns its output.
func runLLDB(t *testing.T, bin string, commands ...string) string {
	t.Helper()
	args := []string{"--no-lldbinit", "--batch"}
	for _, c := range append([]string{"settings set stop-line-count-before 0", "settings set stop-line-count-after 0"}, commands...) {
		args = append(args, "-o", c)
	}
	out, err := exec.Command(lldbPath(t), append(args, bin)...).CombinedOutput()
	if err != nil {
		t.Fatalf("lldb: %v\n%s", err, out)
	}
	return string(out)
}

var stopLineRe = regexp.MustCompile(`(?m)^    frame #0: .* at (\w+\.ll):(\d+)`)

// stopLines lists the source lines lldb stopped at.
func stopLines(out string) []string {
	var lines []string
	for _, m := range stopLineRe.FindAllStringSubmatch(out, -1) {
		lines = append(lines, m[2])
	}
	return lines
}

func TestDebuggerSteps(t *testing.T) {
	lldbPath(t)
	for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
		t.Run(string(backend), func(t *testing.T) { testDebuggerSteps(t, backend) })
	}
}

// The C11 backend places lines the same way, but functions and variables keep their C names.
func testDebuggerSteps(t *testing.T, backend driver.BackendKind) {
	bin, _ := buildDebugWith(t, debugSample, false, backend)
	line := func(text string) int { return lineOf(t, debugSample, text) }
	want := func(texts ...string) string {
		var nums []string
		for _, s := range texts {
			nums = append(nums, fmt.Sprint(line(s)))
		}
		return strings.Join(nums, " ")
	}

	t.Run("over", func(t *testing.T) {
		cmds := []string{fmt.Sprintf("breakpoint set -f app.ll -l %d", line("let total")), "run"}
		path := []string{"let total", "for(i", "let label", "total += label", "} //*\n	if", "for(i", "let label", "total += label", "} //*\n	if", "for(i",
			"if(total", "total += 1 ", "while(", "total += 3", "while(", "let kind", `"many"`, "let add"}
		for range path[1:] {
			cmds = append(cmds, "next")
		}
		out := runLLDB(t, bin, cmds...)
		if got := strings.Join(stopLines(out), " "); got != want(path...) {
			t.Errorf("stopped at %s\nwant       %s\n%s", got, want(path...), out)
		}
	})

	t.Run("into and out", func(t *testing.T) {
		out := runLLDB(t, bin, fmt.Sprintf("breakpoint set -f app.ll -l %d", line("println")), "run", "step", "finish")
		if got := strings.Join(stopLines(out), " "); got != want("println", "let total", "println") {
			t.Errorf("stopped at %s\n%s", got, out)
		}
	})

	t.Run("backtrace", func(t *testing.T) {
		out := runLLDB(t, bin, fmt.Sprintf("breakpoint set -f app.ll -l %d", line("x + total")), "run", "bt")
		frames := []string{
			fmt.Sprintf("pick.closure at line %d(x=1) at app.ll:%d", line("let add"), line("x + total")),
			fmt.Sprintf(") at app.ll:%d:4\n", line("f(f(x))")), "twice[int](x=1, ",
			fmt.Sprintf("pick(n=2) at app.ll:%d", line("twice( ")),
			fmt.Sprintf("main at app.ll:%d", line("println")),
		}
		if backend == driver.BackendC11 {
			frames = []string{
				fmt.Sprintf(" at app.ll:%d\n", line("x + total")),
				fmt.Sprintf(" at app.ll:%d\n", line("f(f(x))")),
				fmt.Sprintf("ll_fn_pick(ll_n_1=2) at app.ll:%d\n", line("twice( ")),
				fmt.Sprintf("ll_user_main at app.ll:%d\n", line("println")),
			}
		}
		for _, frame := range frames {
			if !strings.Contains(out, frame) {
				t.Errorf("backtrace lacks %q:\n%s", frame, out)
			}
		}
	})
}

func TestDebuggerThreadNames(t *testing.T) {
	lldbPath(t)
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("clang not found")
	}
	src := `import "std/thread"

bind main = fn(): {
	let t = thread.spawn_named("worker-with-a-long-name", cl() int: {
		panic("in worker")
	})
	println("${t.join()}")
}
`
	// Linux keeps 15 bytes of a thread's name.
	want := "name = 'worker-with-a-long-name'"
	if runtime.GOOS == "linux" {
		want = "name = 'worker-with-a-l'"
	}
	for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
		t.Run(string(backend), func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, "app.ll")
			if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
				t.Fatal(err)
			}
			bin, err := driver.Build(driver.Options{
				EntryPath: file, OutPath: filepath.Join(dir, "app"), Backend: backend,
				CacheRoot: filepath.Join(dir, "cache"), ProjectRoot: projectRoot(t),
			})
			if err != nil {
				t.Fatal(err)
			}
			out := runLLDB(t, bin, "breakpoint set -n ll_debug_panic", "run", "thread list")
			if !strings.Contains(out, want) {
				t.Errorf("no %s in:\n%s", want, out)
			}
		})
	}
}

// An optimized build keeps the lines of the functions inlined into main, and shows each as a frame.
func TestDebuggerReleaseInlinedFrames(t *testing.T) {
	lldbPath(t)
	src := `bind helper = fn(x: int) int: {
	let doubled = x * 2
	if(doubled > 1000):
		panic("too big: ${doubled}")
	doubled + 1
}

bind main = fn(): {
	let total = 0
	for(i in 0..args().len() * 600):
		total += helper(i)
	println("${total}")
}
`
	bin, _ := buildDebugRelease(t, src, true)
	out := runLLDB(t, bin, loadFormatters(t), "breakpoint set -n ll_debug_panic", "run", "bt",
		"script print([(f.GetDisplayFunctionName(), f.IsInlined()) for f in lldb.thread])")
	// Before lldb 21, its own frame format would say only `main` here, so the lldb module adds the
	// name; lldb 21 says `helper` itself.
	if !regexp.MustCompile("main \\[inlined\\] helper\\(x=|`helper at app\\.ll:.*\\[inlined\\]").MatchString(out) {
		t.Errorf("no inlined helper in:\n%s", out)
	}
	for _, want := range []string{
		"at app.ll:" + strconv.Itoa(lineOf(t, src, "panic(")),
		"at app.ll:" + strconv.Itoa(lineOf(t, src, "total += helper")),
		"('helper', True), ('main', False)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
}

// lldb shows top-level values: a bind, a const list and a struct from another package.
func TestDebuggerGlobals(t *testing.T) {
	lldbPath(t)
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("clang not found")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, src := range map[string]string{
		"lowlight.toml": "[package]\nname = \"app\"\nversion = \"0.1.0\"\n",
		"main.ll":       "import \"app/dep\"\n\nconst primes = [2, 3, 5, 7]\nbind greeting = \"hello ${args().len()}\"\n\nbind main = fn(): {\n\tprintln(\"${greeting} ${primes[1]} ${dep.origin.x}\")\n}\n",
		"dep/dep.ll":    "define Point struct [\n\tx: int,\n\ty: int,\n]\n\nbind origin = Point[x: 3, y: 4]\n",
	} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	bin, err := driver.Build(driver.Options{EntryPath: dir, OutPath: filepath.Join(dir, "app"), Backend: driver.BackendLLVM,
		DebugInfo: true, CacheRoot: filepath.Join(dir, "cache"), ProjectRoot: projectRoot(t)})
	if err != nil {
		t.Fatal(err)
	}
	out := runLLDB(t, bin, "breakpoint set -f main.ll -l 7", "run", loadFormatters(t), "target variable greeting primes origin")
	for _, want := range []string{`(string) greeting = "hello 1"`, "([int]) primes = len 4 {", "[3] = 7", "(Point) origin = {", "x = 3", "y = 4"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
}

// emit-c output is for reading and compiling by hand, so its lines stay its own.
func TestEmitCHasNoLineDirectives(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "app.ll")
	if err := os.WriteFile(file, []byte(debugSample), 0o644); err != nil {
		t.Fatal(err)
	}
	src, _, err := driver.EmitC(driver.Options{EntryPath: file, DebugInfo: true, ProjectRoot: projectRoot(t)})
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"#line", "LL_NODEBUG"} {
		if strings.Contains(src, bad) {
			t.Errorf("emit-c output has %s", bad)
		}
	}
}
