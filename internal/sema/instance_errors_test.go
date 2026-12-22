package sema_test

import (
	"strings"
	"testing"
)

// An error in a generic function's body says which use of the function it comes from, and a type
// argument that breaks a bound is not reported a second time from the body.
func TestGenericInstanceErrors(t *testing.T) {
	const decls = `
define A struct [n: int]
bind size[T] = fn(x: T) int: x.len()
bind outer[T] = fn(x: T) int: size(x)
bind printed[T: Printable] = fn(x: T) string: x.to_string()
bind Box[T].size = fn(self) int: self.v.len()
define Box[T] struct [v: T]
`
	for _, c := range []struct {
		name, body, after string
		want              []string
		errors            int
	}{
		{"direct", `println(size(A[n: 1]))`, "", []string{"test.ll:8:29: `size[A]` is used here"}, 1},
		{"nested", `println(outer(A[n: 1]))`, "", []string{"test.ll:4:31: `size[A]` is used here", "test.ll:8:29: `outer[A]` is used here"}, 1},
		{"method", `println(Box[A][v: A[n: 1]].size())`, "", []string{"test.ll:8:29: `Box[A].size` is used here"}, 1},
		{"plain function", `println(calls_bad(1))`, "bind calls_bad[T] = fn(x: T) int: bad()\nbind bad = fn(): A[n: 1].nope()\n", nil, 1},
		{"bound", `println(printed(cl(): {}))`, "", nil, 1},
		{"both uses", `println(size("a")); println(size(A[n: 1]))`, "", []string{"`size[A]` is used here"}, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			rep := checkSrcWithStd(t, decls+"bind main = fn(): { "+c.body+" }\n"+c.after)
			out := rep.Format()
			if n := strings.Count(out, "error:"); n != c.errors {
				t.Errorf("want %d errors, got %d:\n%s", c.errors, n, out)
			}
			if n := strings.Count(out, "is used here"); n != len(c.want) {
				t.Errorf("want %d notes, got %d:\n%s", len(c.want), n, out)
			}
			for _, w := range c.want {
				if !strings.Contains(out, w) {
					t.Errorf("want %q in:\n%s", w, out)
				}
			}
		})
	}
}
