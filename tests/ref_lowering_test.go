package tests

import (
	"strings"
	"testing"
)

// A reference in a packed struct isn't aligned, but what it refers to is.
func TestRefInPackedStruct(t *testing.T) {
	t.Parallel()
	got := strings.TrimSpace(runBothBackends(t, "ref_in_packed", `
define E enum [One: int, Two]
define S struct [ n: int, xs: [int], ]
@packed
define Inner struct [a: u8, b: int, e: E, xs: [int]]
@packed
define P struct [tag: u8, r: Ref[int], e: Ref[E], s: Ref[S], i: Ref[Inner], o?: ?Ref[int], l: [Ref[int]], n: int, xs: [int]]
bind add = fn(n: &int): { n += 1 }
bind all = fn() string: {
	let a = Arena.new()
	let x = a.alloc(10); let y = a.alloc(20)
	let e = a.alloc(E.One(10))
	let s = a.alloc(S[n: 1, xs: [1]])
	let i = a.alloc(Inner[a: u8(1), b: 10, e: E.One(3), xs: [1]])
	let p = P[tag: u8(1), r: x, e: e, s: s, i: i, o?: x, l: [x], n: 5, xs: [1, 2]]
	p.r += 1
	*p.r = p.r * 2
	p.s.n += 4
	p.s.xs.push(7)
	p.s.xs[0] = 3
	p.i.b = 99
	p.i.b += 1
	p.i.xs = [9]
	p.n += 1
	match(p.e):
		when E.One(&n): n = 99
		default E.Two: {}
	if(p.o? as o): println(o)
	let q = p.r
	p.r = y
	p.r += 1
	let en = match(e): when E.One(n): n default E.Two: 0
	let ei = match(i.e): when E.One(n): n default E.Two: 0
	"$x $y ${s.n} ${s.xs} ${i.b} ${i.xs} $en $ei ${p.n} ${p.xs} $q ${p.r} ${p.s.n + p.i.b}"
}
bind main = fn(): { println(all()) }
`))
	if want := "22\n22 21 5 [3, 7] 100 [9] 99 3 6 [1, 2] 22 21 105"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// Leaving an `if` or `match` early with a lent value makes it an optional, like the last expression does.
func TestLeaveWithLentValue(t *testing.T) {
	t.Parallel()
	got := strings.TrimSpace(runBothBackends(t, "leave_with_lent", `
define Dir struct [name: string]
define Node struct [val: int, next?: ?Node]
define Shape interface [ area: fn(self) int, ]
define Sq struct [ n: int, name: string, ]
bind Sq.area = fn(self) int: self.n
bind early = fn(d: Dir, c: bool, k: int) string: {
	let scoped x? = if(c): {
		let _ = match(k): when 1: if <- d.name default: 0
		d.name
	}
	if(x?): "got $x" else: "none"
}
bind other = fn(d: Dir, c: bool, o?: ?string) string: {
	let scoped x? = if(c): {
		let _ = 1
		if <- d.name
	} else: o?
	if(x?): "got $x" else: "none"
}
bind boxed = fn(n: Node, c: bool, o?: ?Node) int: {
	let scoped x? = if(c): {
		let _ = 1
		if <- n
	} else: o?
	if(x?): x.val else: -1
}
bind matched = fn(d: Dir, k: int) string: {
	let scoped x? = match(k):
		when 1: { let _ = 1; match <- d.name }
		when 2: d.name
		default: none
	if(x?): "got $x" else: "none"
}
bind found = fn(ds: [Dir], k: string) scoped(ds) ?string: {
	for(d in ds): { if(d.name == k): func <- d.name }
	none
}
bind main = fn(): {
	let d = Dir[name: "hi".copy()]
	println("${early(d, true, 1)} ${early(d, true, 2)} ${early(d, true, 3)} ${early(d, false, 1)}")
	println("${other(d, true, none)} ${other(d, false, "o")} ${other(d, false, none)}")
	let n = Node[val: 42, next?: Node[val: 1, next?: none]]
	println("${boxed(n, true, none)} ${boxed(n, false, n.next?)} ${boxed(n, false, none)}")
	println("${matched(d, 1)} ${matched(d, 2)} ${matched(d, 3)}")
	let ds = [Dir[name: "a".copy()], Dir[name: "b".copy()]]
	println("${found(ds, "a")} ${found(ds, "c")}")
}
`))
	want := "got hi got hi got hi none\ngot hi got o none\n42 1 -1\ngot hi got hi none\na none"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
