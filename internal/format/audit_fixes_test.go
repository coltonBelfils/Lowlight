package format_test

import (
	"strings"
	"testing"

	"lowlight/internal/format"
)

// LOW-414: unwrapping `{ x = if(b): 1 }` before an outer `else` must keep the braces, or the
// else would bind to the inner if.
func TestStmtBodyDanglingElseKeepsBraces(t *testing.T) {
	src := `bind f = fn(a: bool, b: bool) int: {
	let x = 0
	if(a): { x = if(b): 1 } else: { x = 2 }
	if(a): { func <- if(b): 1 } else: { x = 3 }
	x
}
`
	got := mustFormat(t, src, format.DefaultOptions())
	for _, want := range []string{"if(a): {", "x = if(b): 1", "func <- if(b): 1"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
	for _, bad := range []string{"if(a): x = if(b): 1 else", "if(a): func <- if(b): 1 else"} {
		if strings.Contains(got, bad) {
			t.Fatalf("braces stripped (%q) in:\n%s", bad, got)
		}
	}
}

// LOW-415: a function literal on either side of a binary operator keeps its parentheses.
func TestFuncLitBinaryOperandKeepsParens(t *testing.T) {
	src := `bind g = fn(f: fn(int) int) bool: {
	let a = (fn(x: int) int: x) == f
	let b = f == (fn(x: int) int: x)
	a or b
}
`
	got := mustFormat(t, src, format.DefaultOptions())
	for _, want := range []string{"let a = (fn(x: int) int: x) == f", "let b = f == (fn(x: int) int: x)"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
}

// LOW-418: a labeled unsafe block keeps its braces and its `unsafe foo:` order; `foo: unsafe x`
// does not parse.
func TestLabeledUnsafeBlockKeepsBraces(t *testing.T) {
	src := "bind f = fn(p: raw.Ptr[int]) int: {\n\tlet v = unsafe foo: { *p }\n\tv\n}\n"
	got := mustFormat(t, src, format.DefaultOptions())
	if !strings.Contains(got, "let v = unsafe foo: { *p }") && !strings.Contains(got, "let v = unsafe foo: {\n") {
		t.Fatalf("labeled unsafe block not preserved:\n%s", got)
	}
}

// LOW-419: comments inside method chains, empty containers, single-arm result chains, and
// between import groups stay where they were written.
func TestCommentPlacementInChainsContainersAndImports(t *testing.T) {
	src := `import "std/io"

// networking comes next

import "std/net"

define Box struct [
	v: int,
]

bind f = fn(xs: [int]) int: {
	let a = xs // the list
		.map(fn(x: int) int: x + 1) // add one
		// then count
		.len()
	let e = [
		// nothing yet
	]
	let m = #[
		// no entries
	]
	let r = parse(): // must work here
		default panic
	a
}
`
	got := mustFormat(t, src, format.DefaultOptions())
	for _, want := range []string{
		"import \"std/io\"\n\n// networking comes next\n\nimport \"std/net\"\n",
		"let a = xs // the list\n\t\t.map(fn(x: int) int: x + 1) // add one\n\t\t// then count\n\t\t.len()\n",
		"let e = [\n\t\t// nothing yet\n\t]\n",
		"let m = #[\n\t\t// no entries\n\t]\n",
		"let r = parse(): // must work here\n\t\tdefault panic\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
}
