package tests

import (
	"path/filepath"
	"strings"
	"testing"

	"lowlight/internal/driver"
)

// LOW-72: top-level `comptime assert` is checked at compile time and leaves nothing at run time.
func TestComptimeAssertTopLevel(t *testing.T) {
	t.Parallel()
	src := `
define packed Header struct [a: u32, b: u32]
const N = 4
const twice = fn(x: int) int: x * 2
comptime assert(twice(N) == 8, "twice")
comptime assert(type.size_of[Header]() == 8, "Header layout changed")
comptime if(N == 4): {
	comptime assert(N > 3)
} else: {
	comptime assert(false, "never checked")
}
bind main = fn(): println("ok")
`
	if out := runInlineStrict(t, "comptime_assert", src, false); out != "ok\n" {
		t.Fatalf("got %q", out)
	}
}

// LOW-79: a collecting `comptime for` may skip fields that have a default or are optional.
func TestCollectingComptimeForSubset(t *testing.T) {
	t.Parallel()
	const decls = `
define Conf struct [
	name: string,
	port: int = 80,
	tags: [string] = ["x" + "y"],
	note?: ?string,
]
@comptime_only
const required = fn(fs: [comp.FieldInfo]) [comp.FieldInfo]: {
	let out: [comp.FieldInfo] = []
	for(f in fs):
		if(not f.has_default and f.name != SKIP): out.push(f.copy())
	out
}
const reset[T] = fn(src: T) T: comptime for(f in required(comp.fields_of[T]())) T: src.field(f).copy()
`
	src := decls + `
const SKIP = "note?"
const PORT = reset(Conf[name: "c", port: 9]).port
bind main = fn(): {
	let c = reset(Conf[name: "a" + "b", port: 9, tags: ["q"], note?: "n" + ""])
	println("${c.name} ${c.port} ${c.tags} ${c.note? == none} $PORT")
}
`
	if out := runInlineStrict(t, "collect_subset", src, false); out != "ab 80 [xy] true 80\n" {
		t.Fatalf("got %q", out)
	}

	_, _, err := driver.EmitLLVM(driver.Options{
		EntryPath:   filepath.Join(t.TempDir(), "main.ll"),
		SrcOverride: decls + "const SKIP = \"name\"\nbind main = fn(): println(reset(Conf[name: \"a\"]).name)\n",
		ProjectRoot: projectRoot(t),
	})
	if err == nil || !strings.Contains(err.Error(), `leaves out required field "name"`) {
		t.Fatalf("expected a missing-field error, got %v", err)
	}
}
