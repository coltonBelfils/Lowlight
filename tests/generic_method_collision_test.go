package tests

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"lowlight/internal/driver"
)

func TestGenericMethodTableCollision(t *testing.T) {
	t.Parallel()
	root := projectRoot(t)

	for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
		backend := backend
		t.Run(string(backend), func(t *testing.T) {
			t.Parallel()
			proj := t.TempDir()
			outBin := filepath.Join(t.TempDir(), "app")

			writeTestFile(t, proj, "lowlight.toml", "[package]\nname = \"gmcol\"\nversion = \"0.1.0\"\n")
			writeTestFile(t, proj, "a/a.ll", `
define Box[T] struct [
	v: int,
	item: T,
]

bind Box[T].tag = fn(self) int: 100 + self.v

bind Box[T].drop = fn(&self): {
	println("drop")
}
`)
			writeTestFile(t, proj, "b/b.ll", `
define Box[T] struct [
	v: int,
	item: T,
]

bind Box[T].tag = fn(self) int: 200 + self.v
`)
			writeTestFile(t, proj, "main.ll", `
import "gmcol/a"
import "gmcol/b"

bind main = fn(): {
	{
		let ba = a.Box[v: 5, item: "hi"]
		let bb = b.Box[v: 7, item: "lo"]
		assert(ba.tag() == 105)
		assert(bb.tag() == 207)
	}
	println("ok")
}
`)
			_, _, err := driver.BuildWithStats(driver.Options{
				EntryPath:   proj,
				ProjectRoot: root,
				Backend:     backend,
				Release:     false,
				OutPath:     outBin,
				CacheRoot:   t.TempDir(),
				ExtraCFlags: strictCFlags,
			})
			if err != nil {
				t.Fatalf("[%s] build failed: %v", backend, err)
			}
			cmd := exec.Command(outBin)
			cmd.Env = append(os.Environ(), "LOWLIGHT_CHECK_LEAKS=1", "ASAN_OPTIONS=detect_leaks=0")
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("[%s] run failed: %v\n%s", backend, err, out)
			}
			if got := strings.TrimSpace(string(out)); got != "drop\nok" {
				t.Fatalf("[%s] got %q, want %q", backend, got, "drop\nok")
			}
		})
	}
}
