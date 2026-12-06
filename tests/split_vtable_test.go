package tests

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"lowlight/internal/driver"
)

// A package unit that boxes a concrete type into an interface must declare the vtable
// instance it stores; the link unit defines it (LOW-42).
func TestSplitUnitInterfaceVTable(t *testing.T) {
	t.Parallel()
	root := projectRoot(t)

	for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
		for _, release := range releaseModes() {
			backend, release := backend, release
			name := string(backend)
			if release {
				name += "-release"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				proj := t.TempDir()
				outBin := filepath.Join(t.TempDir(), "app")

				writeTestFile(t, proj, "lowlight.toml", "[package]\nname = \"vtapp\"\nversion = \"0.1.0\"\n")
				writeTestFile(t, proj, "shapes/shapes.ll", `
define Greeter interface [
	greet: fn(self) string,
]

define Person struct [
	name: string,
]

bind Person.greet = fn(self) string: "hello " + self.name

bind make_greeter = fn(name: string) Greeter: {
	let g: Greeter = Person[name: name.copy()]
	g
}

bind greet_twice = fn(g: Greeter) string: g.greet() + "/" + g.greet()
`)
				writeTestFile(t, proj, "main.ll", `
import "vtapp/shapes"

define Robot struct [
	id: int,
]

bind Robot.greet = fn(self) string: "beep ${self.id}"

bind main = fn(): {
	let g = shapes.make_greeter("split")
	println(g.greet())
	let r: shapes.Greeter = Robot[id: 7]
	println(shapes.greet_twice(r))
}
`)
				_, st, err := driver.BuildWithStats(driver.Options{
					EntryPath:   proj,
					ProjectRoot: root,
					Backend:     backend,
					Release:     release,
					OutPath:     outBin,
					CacheRoot:   t.TempDir(),
					ExtraCFlags: strictCFlags,
				})
				if err != nil {
					t.Fatalf("build failed: %v", err)
				}
				if !st.TwoPhase || st.PackageUnits < 1 {
					t.Fatalf("expected a two-phase build with a package unit, got %+v", st)
				}
				cmd := exec.Command(outBin)
				cmd.Env = append(os.Environ(), "LOWLIGHT_CHECK_LEAKS=1", "ASAN_OPTIONS=detect_leaks=0")
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("run failed: %v\n%s", err, out)
				}
				if got, want := strings.TrimSpace(string(out)), "hello split\nbeep 7/beep 7"; got != want {
					t.Fatalf("got %q, want %q", got, want)
				}
			})
		}
	}
}
