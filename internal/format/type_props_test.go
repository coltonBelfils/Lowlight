package format_test

import (
	"testing"

	"lowlight/internal/format"
)

func TestConcurrencyTypePropertyFormatting(t *testing.T) {
	src := `@unsafe_guarantee(
	Sendable when T: Sendable + Shareable,
	Shareable
)
define Cell[T] struct [
	p: raw.Ptr[T],
	f: cl() (Shape + Sendable) + Shareable,
	g?: ?((Shape) + Sendable),
]

bind f = fn(a: scoped own cl((int)) int+Sendable, b: [Shape + Shareable]) (Shape + Sendable): a
`
	want := `@unsafe_guarantee(Sendable when T: Sendable + Shareable, Shareable)
define Cell[T] struct [
	p: raw.Ptr[T],
	f: cl() (Shape + Sendable) + Shareable,
	g?: ?(Shape + Sendable),
]

bind f = fn(a: scoped own cl(int) int + Sendable, b: [Shape + Shareable]) (Shape + Sendable): a
`
	got := mustFormat(t, src, format.DefaultOptions())
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	if again := mustFormat(t, got, format.DefaultOptions()); again != got {
		t.Fatalf("not idempotent:\n%s", again)
	}
}
