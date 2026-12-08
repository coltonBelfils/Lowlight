package tests

import "testing"

// `own x` passed where the callee only reads must not free x twice: once as an argument
// temporary and again when x's scope ends.
func TestOwnArgumentToBorrowedParameter(t *testing.T) {
	src := `define Named interface [name: fn(self) string]
define User struct [label: string]
bind User.name = fn(self) string: self.label.copy()
bind show = fn(s: string) int: s.len()
bind total = fn(xs: [string]) int: xs.len()
bind greet = fn(n: Named) string: n.name()
bind maybe = fn(s?: ?string) int: s?.len() ?? 0
bind main = fn(): {
	let n = 1
	let what = "abc $n"
	println(show(own what))
	let xs = ["x $n", "y $n"]
	println(total(own xs))
	let u = User[label: "user $n"]
	println(greet(own u))
	let o = "opt $n"
	println(maybe(own o))
	let p = "print $n"
	println(own p)
	println(show(own "fresh $n"))
}
`
	want := "5\n2\nuser 1\n5\nprint 1\n7\n"
	if got := runInlineStrict(t, "own_borrowed_arg", src, false); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
