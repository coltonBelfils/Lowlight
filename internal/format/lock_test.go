package format_test

import (
	"testing"

	"lowlight/internal/format"
)

func TestConcurrencyLockFormatting(t *testing.T) {
	src := `bind f = fn(m: Mutex[int], c: bool) int: {
	lock( & v in m ) : v+=1
	lock(&v in m): {
		v += 1
		v += 2
	}
	if(c): { lock(v in m): if(v > 1): g() } else: g()
	let n? = lock(v? in m.inner): v?
	(lock(v in m): v) + lock(true)
}
`
	want := `bind f = fn(m: Mutex[int], c: bool) int: {
	lock(&v in m): v += 1
	lock(&v in m): {
		v += 1
		v += 2
	}
	if(c): {
		lock(v in m): if(v > 1): g()
	} else: g()
	let n? = lock(v? in m.inner): v?
	(lock(v in m): v) + lock(true)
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
