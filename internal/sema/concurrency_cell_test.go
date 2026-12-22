package sema_test

import "testing"

func TestConcurrencyRawCell(t *testing.T) {
	const decls = `
@unsafe_guarantee(Shareable when T: Sendable)
define Own[T] struct [c: raw.Cell[T]]
define Holder struct [c: raw.Cell[int]]
bind take = fn(c: own raw.Cell[int]): {}
`
	for _, c := range []struct{ name, body, want string }{
		{"sendable", `send(raw.Cell[int].new(1)); send(raw.Cell[[int]].new([1]))`, ""},
		{"sendable only with T", `send(raw.Cell[Raw].new(Raw[p: nil()]))`, "Sendable"},
		{"not shareable", `share(raw.Cell[int].new(1))`, "is not Shareable"},
		{"not shareable inside", `share(Holder[c: raw.Cell[int].new(1)])`, "is not Shareable"},
		{"shareable by claim", `share(Own[int][c: raw.Cell[int].new(1)])`, ""},
		{"moves", `let c = raw.Cell[int].new(1); take(own c); take(own c)`, "use of moved variable"},
		{"no copy", `let c = raw.Cell[int].new(1); take(c.copy())`, "copy"},
		{"safe code can't write", `let c = raw.Cell[int].new(1); *c.get() = 2`, "unsafe"},
		{"unsafe code can", `bind c = raw.Cell[int].new(1); unsafe { *c.get() = 2 }`, ""},
	} {
		runPropCase(t, c.name, decls, c.body, c.want)
	}
}
