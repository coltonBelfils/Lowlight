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

// A `+` suffix belongs to the type just before it, so the formatter has to keep parentheses that say
// otherwise, even around types that the checker goes on to refuse.
func TestTypePropertyParenthesesStay(t *testing.T) {
	for _, src := range []string{
		"bind f = fn(a: (scoped cl()) + Sendable): {}\n",
		"bind f = fn(a: (scoped(b) cl()) + Sendable, b: int): {}\n",
		"bind f = fn(a: (own cl()) + Sendable): {}\n",
		"bind f = fn(a: (&Shape) + Sendable): {}\n",
		"bind f = fn(a: (Shape + Sendable) + Shareable): {}\n",
		"bind f = fn(a: scoped own cl() + Sendable): {}\n",
		"bind f = fn(a: &Shape + Sendable): {}\n",
		"bind f = fn(a: ?&(Shape + Sendable)): {}\n",
		"bind f = fn(a: ?own (Shape + Sendable)): {}\n",
		"bind f = fn(a: ?scoped (Shape + Sendable)): {}\n",
	} {
		if got := mustFormat(t, src, format.DefaultOptions()); got != src {
			t.Errorf("got:  %swant: %s", got, src)
		}
	}
}
