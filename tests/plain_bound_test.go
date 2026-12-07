package tests

import (
	"strings"
	"testing"

	"lowlight/internal/driver"
)

func TestPlainBoundDualBackend(t *testing.T) {
	t.Parallel()
	src := `
@derive(Equatable)
define Pt struct [x: int, y: int]

define Pair[T: Plain] struct [a: T, b: T]

bind dup[T: Plain] = fn(v: T) Pair[T]: Pair[T][a: v, b: v]

bind main = fn(): {
	let p1 = dup(7)
	println("${p1.a == 7 and p1.b == 7}")

	let pt = Pt[x: 3, y: 4]
	let p2 = dup(pt)
	println("${p2.a == pt and p2.b == pt}")

	let arr: [2: int] = [5, 6]
	let p3 = dup(arr)
	println("${p3.a[0] == 5 and p3.b[1] == 6}")
}
`
	want := "true\ntrue\ntrue"
	for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
		for _, release := range releaseModes() {
			out := runInlineStrictBackend(t, "plain_bound", src, release, backend)
			if got := strings.TrimSpace(out); got != want {
				t.Fatalf("backend=%s release=%v:\ngot:\n%s\nwant:\n%s", backend, release, got, want)
			}
		}
	}
}
