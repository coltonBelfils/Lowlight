package tests

import (
	"path/filepath"
	"strings"
	"testing"

	"lowlight/internal/driver"
)

// A generic instantiated with a `@test_only` type from a @test body must not break an
// ordinary build of the same package.
func TestTestOnlyTypeInGenericBuildsOutsideTests(t *testing.T) {
	t.Parallel()
	src := `
define Source interface [
	read: fn(&self) int
]

bind twice[S: Source] = fn(s: &S) int: s.read() + s.read()

@test_only
define FakeSource struct [n: int]

@test_only
bind FakeSource.read = fn(&self) int: {
	self.n = bump(self.n)
	self.n
}

@test_only
bind FakeSource.drop = fn(&self): {}

@test_only
bind bump = fn(n: int) int: n + 1

@test("twice reads two values")
bind test_twice = fn(): {
	let f = FakeSource[n: 0]
	assert(twice(&f) == 3)
	let fs = [FakeSource[n: 5]]
	let f2 = fn(x: int) int: bump(x)
	assert(f2(fs.len()) == 2)
}

bind main = fn(): println("ok")
`
	if out := runInlineStrict(t, "test_only_generic", src, false); out != "ok\n" {
		t.Fatalf("got %q", out)
	}
}

// Nothing that only an imported package's tests use ends up in a program.
func TestImportedTestCodeNotEmitted(t *testing.T) {
	t.Parallel()
	ir, _, err := driver.EmitLLVM(driver.Options{
		EntryPath:   filepath.Join(t.TempDir(), "main.ll"),
		SrcOverride: "import \"std/io\"\n\nbind main = fn(): {\n\tlet out = io.stdout()\n\tlet _ = out.flush()\n}\n",
		ProjectRoot: projectRoot(t),
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(ir), "_TestReader") {
		t.Error("std/io's test reader is in an ordinary program")
	}
}
