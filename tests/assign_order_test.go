package tests

import (
	"strings"
	"testing"
)

// The right side of an assignment runs first, then the target, for every type and also at compile time.
func TestAssignmentOrder(t *testing.T) {
	t.Parallel()
	const want = `[a, n, c] [1, 7, 13]
[a, b, cm] abc
[50, 2, 60]
1 9 13
#[a: 5]
#[c: 105, x: 1]
`
	out := runInlineStrict(t, "assignment_order", assignmentOrderSrc, false)
	atRunTime, atCompileTime, _ := strings.Cut(out, "--\n")
	if atRunTime != want {
		t.Errorf("at run time:\n%s\nwant:\n%s", atRunTime, want)
	}
	if atCompileTime != want {
		t.Errorf("at compile time:\n%s\nwant:\n%s", atCompileTime, want)
	}
}

const assignmentOrderSrc = `define N struct [ms: [#[string: int]]]
const N.grow = fn(&self) int: { for(i in 0..100): self.ms.push(#["g": i]); self.ms.len() + 4 }

const lists = fn() string: {
	let xs = ["a", "b", "c"]
	let i = 0
	xs[i] = { i = 1; "n" }
	let ys = [1, 2, 3]
	i = 0
	ys[i] = { i = 1; 7 }
	ys[i] += { i = 2; 10 }
	"$xs $ys"
}
const strings = fn() string: {
	let xs = ["a", "b", "c"]
	let i = 0
	xs[i] += { i = 2; "m" }
	let s = "a"
	s += { let t = "b"; t + "c" }
	"$xs $s"
}
const unpacks = fn() string: {
	let i = 1
	let ys = [1, 2, 3]
	ys[i], ys[i + 2] = unpack { i = 0; +[50, 60] }
	"$ys"
}
const arrays = fn() string: {
	let xs: [3: int] = [1, 2, 3]
	let i = 0
	xs[i] = { i = 1; 9 }
	xs[i] += { i = 2; 10 }
	"${xs[0]} ${xs[1]} ${xs[2]}"
}
const maps = fn() string: {
	let m = #["a": 1]
	let k = "a"
	m[k] = { k = "b"; 5 }
	"$m"
}
const moved_maps = fn() string: {
	let n = N[ms: [#["c": 1]]]
	n.ms[0]["c"] = n.grow()
	n.ms[0][{ n.grow(); "x" }] = 1
	"${n.ms[0]}"
}
const all = fn() string: "${lists()}\n${strings()}\n${unpacks()}\n${arrays()}\n${maps()}\n${moved_maps()}\n"
const ALL = all()
bind main = fn(): {
	print(all())
	println("--")
	print(ALL)
}
`
