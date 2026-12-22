package tests

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"lowlight/internal/driver"
)

func TestDebuggerFindsPackagesWithoutObjectCache(t *testing.T) {
	lldbPath(t)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, src := range map[string]string{
		"lowlight.toml": "[package]\nname = \"app\"\nversion = \"0.1.0\"\n",
		"main.ll":       "import \"app/dep\"\n\nbind main = fn(): {\n\tprintln(\"${dep.double(4)}\")\n}\n",
		"dep/dep.ll":    "bind double = fn(n: int) int: {\n\tn * 2\n}\n",
	} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cache := filepath.Join(dir, "cache")
	opts := driver.Options{EntryPath: dir, OutPath: filepath.Join(dir, "app"), Backend: driver.BackendLLVM, DebugInfo: true, CacheRoot: cache}
	// The second build links cached objects.
	for i := 0; i < 2; i++ {
		if _, err := driver.Build(opts); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.RemoveAll(cache); err != nil {
		t.Fatal(err)
	}
	out := runLLDB(t, opts.OutPath, "breakpoint set -f main.ll -l 4", "breakpoint set -f dep.ll -l 2", "run", "continue")
	if got := fmt.Sprint(stopLines(out)); got != "[4 2]" {
		t.Errorf("stopped at %s, want [4 2]:\n%s", got, out)
	}

	opts.DebugInfo = false
	if _, err := driver.Build(opts); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(opts.OutPath + ".dSYM"); err == nil {
		t.Error("a build without debug info left the old .dSYM")
	}
}
