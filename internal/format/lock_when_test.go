package format_test

import (
	"testing"

	"lowlight/internal/format"
)

func TestConcurrencyLockWhenFormatting(t *testing.T) {
	src := `bind f = fn(m: Gate[[int]], d: Duration): {
	lock( & v in m )when( v.len()>0 ) : v.clear()
	let n? = lock(v in m) when(v.len() > 0)   timeout( d ): {
		g()
		v.len()
	}
	timeout(1)
}
`
	want := `bind f = fn(m: Gate[[int]], d: Duration): {
	lock(&v in m) when(v.len() > 0): v.clear()
	let n? = lock(v in m) when(v.len() > 0) timeout(d): {
		g()
		v.len()
	}
	timeout(1)
}
`
	got := mustFormat(t, src, format.DefaultOptions())
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	if again := mustFormat(t, got, format.DefaultOptions()); again != got {
		t.Fatalf("not idempotent:\n%s", again)
	}
}
