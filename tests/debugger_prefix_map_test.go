package tests

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"lowlight/internal/driver"
)

// buildMapped builds a two-package project in a fresh directory with that directory recorded
// as /src in debug info, and returns the directory and the binary.
func buildMapped(t *testing.T, backend driver.BackendKind) (dir, bin string) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, src := range map[string]string{
		"lowlight.toml": "[package]\nname = \"app\"\nversion = \"0.1.0\"\n",
		"main.ll":       "import \"app/dep\"\n\nbind main = fn(): {\n\tprintln(\"${dep.double(4)}\")\n}\n",
		"dep/more.ll":   "bind double = fn(n: int) int: {\n\tn * 2\n}\n",
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		writeSource(t, dir, name, src)
	}
	opts := driver.Options{
		EntryPath:      dir,
		OutPath:        filepath.Join(dir, "app"),
		Backend:        backend,
		DebugInfo:      true,
		CacheRoot:      filepath.Join(dir, "cache"),
		DebugPrefixMap: []string{dir + "=/src"},
	}
	if _, err := driver.Build(opts); err != nil {
		t.Fatal(err)
	}
	return dir, opts.OutPath
}

func TestDebugPrefixMap(t *testing.T) {
	lldbPath(t)
	for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
		t.Run(string(backend), func(t *testing.T) {
			dir1, bin1 := buildMapped(t, backend)
			_, bin2 := buildMapped(t, backend)
			b1, err := os.ReadFile(bin1)
			if err != nil {
				t.Fatal(err)
			}
			b2, err := os.ReadFile(bin2)
			if err != nil {
				t.Fatal(err)
			}
			if runtime.GOOS == "linux" && !bytes.Equal(b1, b2) {
				t.Error("builds in two directories differ")
			}
			// macOS links a UUID into each binary, so only the paths are checked there.
			files := []string{bin1}
			if dsym, _ := filepath.Glob(bin1 + ".dSYM/Contents/Resources/DWARF/*"); len(dsym) > 0 {
				files = append(files, dsym...)
			}
			var all []byte
			for _, f := range files {
				data, err := os.ReadFile(f)
				if err != nil {
					t.Fatal(err)
				}
				if bytes.Contains(data, []byte(dir1)) {
					t.Errorf("%s records the build directory %s", filepath.Base(f), dir1)
				}
				all = append(all, data...)
			}
			for _, want := range []string{"/src/dep", driver.StdPrefix + "/"} {
				if !bytes.Contains(all, []byte(want)) {
					t.Errorf("debug info doesn't record any path under %s", want)
				}
			}

			out := runLLDB(t, bin1, "settings set target.source-map /src "+dir1,
				"breakpoint set -f more.ll -l 2", "run", "settings set stop-line-count-after 1", "frame select 0")
			if got := stopLines(out); len(got) != 1 || got[0] != "2" {
				t.Errorf("stopped at %v, want [2]:\n%s", got, out)
			}
			if !strings.Contains(out, "n * 2") {
				t.Errorf("lldb didn't find the source through the map:\n%s", out)
			}
		})
	}
}
