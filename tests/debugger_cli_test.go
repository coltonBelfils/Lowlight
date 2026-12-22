package tests

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// debugCLI returns a function that runs `lowlight debug` in dir with lldb commands on its stdin.
func debugCLI(t *testing.T, dir string) func(args []string, commands ...string) string {
	t.Helper()
	lldbPath(t)
	bin := filepath.Join(t.TempDir(), "lowlight")
	build := exec.Command("go", "build", "-o", bin, "./cmd/lowlight")
	build.Dir = projectRoot(t)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	cache := t.TempDir()
	return func(args []string, commands ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, append([]string{"debug"}, args...)...)
		cmd.Dir = dir
		cmd.WaitDelay = time.Second
		cmd.Env = append(os.Environ(), "LOWLIGHT_CACHE="+cache, "LOWLIGHT_ROOT="+projectRoot(t))
		commands = append([]string{"settings set stop-line-count-before 0", "settings set stop-line-count-after 0"}, commands...)
		cmd.Stdin = strings.NewReader(strings.Join(commands, "\n") + "\n")
		out, err := cmd.CombinedOutput()
		if ctx.Err() != nil {
			t.Fatalf("the debugger hung\n%s", out)
		}
		if err != nil {
			t.Logf("lowlight debug: %v", err)
		}
		return string(out)
	}
}

func writeSource(t *testing.T, dir, name, src string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
}

func wantOutput(t *testing.T, out string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !regexp.MustCompile(w).MatchString(out) {
			t.Errorf("no match for %s in:\n%s", w, out)
		}
	}
}

func TestDebugCommand(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeSource(t, dir, "app.ll", `

define Shape interface [
	area: fn(self) int,
]

define Sq struct [
	w: int,
]

bind Sq.area = fn(self) int: {
	self.w * self.w
}

bind main = fn(): {
	let count = args().len()
	let s = Shape(Sq[w: count])
	let a = s.area()
	println("area $a")
	println("done")
}
`)
	debug := debugCLI(t, dir)

	t.Run("main", func(t *testing.T) {
		out := debug([]string{"app.ll", "--", "x", "--y"}, "b main", "run", "n", "frame variable count", "c")
		wantOutput(t, out, `\(int\) count = 3`, `area 9\b`, `exited with status = 0`)
		if got := strings.Join(stopLines(out), " "); got != "16 17" {
			t.Errorf("stopped at %s\n%s", got, out)
		}
	})
	t.Run("step into", func(t *testing.T) {
		out := debug([]string{"app.ll"}, "b app.ll:18", "run", "s", "finish", "n", "s")
		if got := strings.Join(stopLines(out), " "); got != "18 12 18 19 20" {
			t.Errorf("stopped at %s\n%s", got, out)
		}
	})
	t.Run("std sources", func(t *testing.T) {
		out := debug([]string{"app.ll"}, "settings show target.source-map")
		wantOutput(t, out, `"/lowlight/std" -> ".+/std"`)
	})
}

func TestDebugCommandTests(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeSource(t, dir, "app.ll", `bind double = fn(x: int) int: {
	x * 2
}

@test("first")
bind test_first = fn(): {
	println("ran first")
}

@test("second")
bind test_second = fn(): {
	let d = double(4)
	assert(d == 9, "d is off")
}

bind main = fn(): {}
`)
	out := debugCLI(t, dir)([]string{"--test", "-run", "second", "app.ll"}, "b app.ll:2", "run", "frame variable x", "c", "frame variable d")
	wantOutput(t, out, `\(int\) x = 4`, `panic: .*d is off`, `\(int\) d = 8`)
	if strings.Contains(out, "ran first") {
		t.Errorf("another test ran:\n%s", out)
	}
}

func TestDebugCommandPanics(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeSource(t, dir, "app.ll", `
import "std/fs"

bind pick = fn(xs: [int], i: int) int: {
	xs[i]
}

bind deep = fn(n: int) int: {
	deep(n + 1) + 1
}

bind main = fn(): {
	let kind = args().len()
	if(kind == 1): {
		panic("no good")
	}
	if(kind == 2): {
		println("${pick([1, 2], kind)}")
	}
	if(kind == 3): {
		fs.write_file("/nowhere/at/all", "x"): default panic
	}
	println("${deep(0)}")
}
`)
	debug := debugCLI(t, dir)
	for _, c := range []struct {
		name, args, message, line string
	}{
		{"panic", "", "no good", "15"},
		{"bounds", "a", "index 2 out of bounds", "5"},
		{"default panic", "a b", ".", "21"},
		{"stack overflow", "a b c", "stack overflow", "[89]"},
	} {
		t.Run(c.name, func(t *testing.T) {
			out := debug(append([]string{"app.ll", "--"}, strings.Fields(c.args)...), "run", "frame info")
			wantOutput(t, out, `(?m)^panic: .*`+c.message, `\(lldb\) frame info\nframe #\d+: .* at app\.ll:`+c.line+`\b`)
		})
	}
}
