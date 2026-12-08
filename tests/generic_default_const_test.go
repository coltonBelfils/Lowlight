package tests

import "testing"

// LOW-361: a generic struct first instantiated inside a function body still gets its field
// defaults checked, so they can name constants and call functions.
func TestGenericStructDefaultNamesConst(t *testing.T) {
	t.Parallel()
	src := `
define Buf[T] struct [
	item: T,
	cap: int = SIZE,
	label: string = make_label(),
	inner: Inner[T] = Inner[T][],
]
define Inner[T] struct [n: int = SIZE + 1]
const SIZE = 8
bind make_label = fn() string: "buf"
bind main = fn(): {
	let b = Buf[int][item: 1]
	println("${b.cap} ${b.label} ${b.inner.n}")
}
`
	if out := runInlineStrict(t, "generic_default_const", src, false); out != "8 buf 9\n" {
		t.Fatalf("got %q", out)
	}
}
