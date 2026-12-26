package sema_test

import "testing"

const siblingDecls = `
define Node struct [
	value: int,
	next?: ?Ref[Node],
]

define Stack struct [
	arena: Arena,
	head?: scoped(arena) ?Ref[Node],
	n: int,
]

bind Stack.new = fn() Stack: Stack[arena: Arena.new(), head?: none, n: 0]

bind Stack.push = fn(&self, v: int): {
	self.head? = self.arena.alloc(Node[value: v, next?: self.head?])
	self.n += 1
}

bind Stack.pop = fn(&self) ?int: {
	if(self.head? as h): {
		self.head? = h.next?
		self.n -= 1
		func <- h.value
	}
	none
}

bind Stack.first = fn(self) scoped ?Ref[Node]: self.head?

bind Stack.sum = fn(self) int: {
	let at? = self.head?
	let sum = 0
	while(true): {
		let n = at? ?? while <-
		sum += n.value
		at? = n.next?
	}
	sum
}

define Many struct [
	arena: Arena,
	nodes: scoped(arena) [Ref[Node]],
	by_name: scoped(arena) #[string: Ref[Node]],
]

bind Many.new = fn() Many: Many[arena: Arena.new(), nodes: [], by_name: #[]]

bind Many.add = fn(&self, name: string, v: int) scoped Ref[Node]: {
	let n = self.arena.alloc(Node[value: v, next?: none])
	self.nodes.push(n)
	self.by_name[name.copy()] = n
	if(self.nodes.len() > 1): n.next? = self.nodes[self.nodes.len() - 2]
	n
}
`

// Fields scoped to a sibling (section 8.3 of design/references.md).
func TestSiblingFields(t *testing.T) {
	for _, c := range []struct{ name, decls, body, want string }{
		{"push pop", "", `
let s = Stack.new()
s.push(1)
s.push(2)
println("${s.sum()} ${s.pop() ?? 0} ${s.sum()}")
`, ""},
		{"move", `
bind make = fn(n: int) Stack: {
	let s = Stack.new()
	for(i in 0..n): s.push(i)
	s
}
`, `
let s = make(5)
let t = own s
t.push(100)
let all = [own t, make(3)]
all.push(make(2))
all[1].push(7)
println("${all[0].sum()} ${all[1].sum()} ${all[2].sum()}")
all.remove(0)
println(all[0].sum())
`, ""},
		{"in struct", `
define Outer struct [ name: string, stack: Stack ]
bind Outer.fill = fn(&self): {
	self.stack.push(1)
	self.stack.head? = self.stack.arena.alloc(Node[value: 5, next?: self.stack.head?])
}
`, `
let o = Outer[name: "x", stack: Stack.new()]
o.fill()
println(o.stack.sum())
let p = own o
p.fill()
println(p.stack.sum())
`, ""},
		{"direct", "", `
let s = Stack.new()
s.head? = s.arena.alloc(Node[value: 1, next?: none])
if(s.head? as h): h.next? = s.arena.alloc(Node[value: 2, next?: none])
let t = own s
println(t.sum())
`, ""},
		{"read outside", "", `
let s = Stack.new()
s.push(4)
if(s.head? as h): println(h.value)
if(s.first() as h): {
	h.value = 9
	println(s.sum())
}
s.push(1)
println(s.sum())
`, ""},
		{"replace whole", `
bind Stack.clear = fn(&self): { self = Stack.new() }
`, `
let s = Stack.new()
s.push(4)
s.clear()
s.push(5)
println(s.sum())
`, ""},
		{"many", "", `
let m = Many.new()
m.add("a", 1)
m.add("b", 2)
m.add("c", 3)
let t = own m
for(n in t.nodes): print("${n.value} ")
if(t.by_name.get("b") as b): println(b.value)
t.nodes.pop()
println(t.nodes.len())
if(t.nodes[1].next? as x): println(x.value)
`, ""},
		{"list methods", `
bind Many.tidy = fn(&self): {
	let last? = self.nodes.pop()
	if(last? as l): self.nodes.insert(0, l)
	self.nodes[1] = self.nodes[0]
	for(n in self.nodes): n.value *= 2
}
`, `
let m = Many.new()
m.add("a", 1)
m.add("b", 2)
m.tidy()
let t = own m
println("${t.nodes[0].value} ${t.nodes[1].value}")
`, ""},
		{"helper function", `
bind link = fn(a: Ref[Node], b: Ref[Node]): { a.next? = b }
bind Stack.join = fn(&self): {
	let a = self.arena.alloc(Node[value: 1, next?: none])
	let b = self.arena.alloc(Node[value: 2, next?: none])
	link(a, b)
	self.head? = a
}
`, `
let s = Stack.new()
s.join()
let t = own s
println(t.sum())
`, ""},
		{"store result of method", `
bind Stack.last = fn(self) scoped ?Ref[Node]: {
	let at? = self.head?
	while(true): {
		let n = at? ?? while <-
		if(n.next? == none): func <- n
		at? = n.next?
	}
	none
}
bind Stack.to_last = fn(&self): { self.head? = self.last() }
`, `
let s = Stack.new()
s.push(1)
s.push(2)
s.push(3)
s.to_last()
let t = own s
println(t.sum())
`, ""},
		{"optional holder", "", `
let s?: ?Stack = Stack.new()
if(&s? as s): {
	s.push(2)
	println(s.sum())
}
`, ""},
		{"loop over stacks", "", `
let all = [Stack.new(), Stack.new()]
for(&s in all): {
	s.push(2)
	s.push(3)
}
for(s in all): println(s.sum())
`, ""},
		{"through ref", `
bind bump = fn(r: Ref[Stack]): {
	r.push(1)
	if(r.head? as h): h.value += 10
	println(r.sum())
}
`, `
let s = Stack.new()
bump(&s)
bump(&s)
`, ""},
		{"closures", `
bind Stack.each = fn(self, f: scoped cl(Ref[Node])): {
	let at? = self.head?
	while(true): {
		let n = at? ?? while <-
		f(n)
		at? = n.next?
	}
}
`, `
let s = Stack.new()
s.push(1)
s.push(2)
let sum = 0
s.each(cl(n: Ref[Node]): { &sum += n.value })
println(sum)
`, ""},
		{"generic", `
define G[T] struct [ arena: Arena, top?: scoped(arena) ?Ref[T], all: scoped(arena) [Ref[T]] ]
bind G[T].add = fn(&self, v: own T): {
	let r = self.arena.alloc(own v)
	self.top? = r
	self.all.push(r)
}
`, `
let g = G[string][arena: Arena.new(), top?: none, all: []]
g.add("a".copy())
g.add("b".copy())
let h = own g
for(s in h.all): print(s)
if(h.top? as t): println(t)
`, ""},
		{"pop then push", `
bind Stack.rotate = fn(&self): {
	if(self.head? as h): self.head? = h.next?
	self.push(9)
}
`, `
let s = Stack.new()
s.push(1)
s.push(2)
s.rotate()
println(s.sum())
`, ""},
		{"double", `
define Tree struct [ value: int, parent?: ?Ref[Tree], kids: [Ref[Tree]] ]
define Doc struct [ arena: Arena, root: scoped(arena) [Ref[Tree]] ]
bind Doc.add = fn(&self, v: int): {
	let t = self.arena.alloc(Tree[value: v, parent?: none, kids: []])
	if(self.root.len() > 0): {
		let r = self.root[0]
		r.kids.push(t)
		t.parent? = r
	}
	self.root.push(t)
}
`, `
let d = Doc[arena: Arena.new(), root: []]
for(i in 0..5): d.add(i)
let e = own d
println(e.root[0].kids.len())
if(e.root[3].parent? as p): println(p.value)
`, ""},
		{"return copy of list", `
bind Many.copy_nodes = fn(self) scoped [Ref[Node]]: self.nodes.copy()
`, `
let m = Many.new()
m.add("a", 1)
let ns = m.copy_nodes()
println(ns[0].value)
`, ""},
		{"move field out", `
bind take = fn(m: own Many) int: {
	let ns = own m.nodes
	ns.len()
}
`, `
let m = Many.new()
m.add("a", 1)
println(take(own m))
`, ""},
		{"field builtin", "", `
let s = Stack.new()
s.field("head?") = s.arena.alloc(Node[value: 1, next?: none])
if(s.field("head?") as h): h.value += 2
let t = own s
println(t.sum())
`, ""},
		{"owned arena as value", `
define Box struct [ value: Arena, next?: ?Ref[Box] ]
define Boxes struct [ arena: Arena, top?: scoped(arena) ?Ref[Box] ]
bind Boxes.push = fn(&self, v: own Arena): { self.top? = self.arena.alloc(Box[value: own v, next?: self.top?]) }
`, `
let b = Boxes[arena: Arena.new(), top?: none]
{
	let a = Arena.new()
	{ let n = a.alloc(Node[value: 5, next?: none]); let _ = a.alloc(Node[value: 1, next?: n]) }
	b.push(own a)
	b.push(Arena.new())
}
if(b.top? as t): { if(t.next? as n): { let _ = n.value.alloc(1); println("kept") } }
`, ""},
		{"in an enum", `
define E enum [ full: Stack, empty ]
`, `
let e = E.full(Stack.new())
match(e):
	when full(&s): { s.push(1); println(s.sum()) }
	default: {}
`, ""},
		{"as an interface", `
define Summer interface [ sum: fn(self) int, push: fn(&self, v: int) ]
`, `
let s: Summer = Stack.new()
s.push(4)
println(s.sum())
`, ""},
		{"captured", `
bind run = fn(f: own cl() int) int: f()
`, `
let s = Stack.new()
s.push(4)
println(run(own cl() int: s.sum()))
`, ""},
		{"in a map and an arena", "", `
let xs = #["a": Stack.new()]
if(xs.ref("a") as s): s.push(3)
for(k, &s in xs): s.push(4)
let ar = Arena.new()
let r = ar.alloc(Stack.new())
r.push(1)
let q = r
if(r.head? as h): println(h.value)
*q = Stack.new()
println(r.sum())
`, ""},

		{"outside in slot", "", `
let a = Arena.new()
let s = Stack.new()
s.head? = a.alloc(Node[value: 1, next?: none])
`, `in a field that is scoped to it`},
		{"other stack", "", `
let a = Stack.new()
let b = Stack.new()
a.push(1)
b.head? = a.head?
`, `in a field that is scoped to it`},
		{"outside behind", "", `
let a = Arena.new()
let r = a.alloc(Node[value: 1, next?: none])
let s = Stack.new()
s.push(1)
if(s.head? as h): h.next? = r
`, `another field is scoped to it`},
		{"outside in new node", "", `
let a = Arena.new()
let r = a.alloc(Node[value: 1, next?: none])
let s = Stack.new()
let n = s.arena.alloc(Node[value: 1, next?: r])
`, `another field is scoped to it`},
		{"param in slot", `
bind Stack.set = fn(&self, n: Ref[Node]): { self.head? = n }
`, `
println(1)
`, `in a field that is scoped to it`},
		{"param behind", `
bind Stack.set = fn(&self, n: Ref[Node]): {
	if(self.head? as h): h.next? = n
}
`, `
println(1)
`, `another field is scoped to it`},
		{"helper links", `
bind link = fn(a: Ref[Node], b: Ref[Node]): { a.next? = b }
`, `
let a = Arena.new()
let r = a.alloc(Node[value: 1, next?: none])
let s = Stack.new()
s.push(1)
if(s.head? as h): link(h, r)
`, `another field is scoped to it`},
		{"helper links arena", `
bind add = fn(a: Arena, r: Ref[Node]): { let _ = a.alloc(Node[value: 1, next?: r]) }
`, `
let a = Arena.new()
let r = a.alloc(Node[value: 1, next?: none])
let s = Stack.new()
add(s.arena, r)
`, `another field is scoped to it`},
		{"lent arena", "", `
let a = Arena.new()
let r = a.alloc(Node[value: 1, next?: none])
let s = Stack.new()
let scoped sa = s.arena
let n = sa.alloc(Node[value: 1, next?: r])
`, `another field is scoped to it`},
		{"literal", "", `
let a = Arena.new()
let r = a.alloc(Node[value: 1, next?: none])
let s = Stack[arena: own a, head?: r, n: 0]
`, `it is borrowed by the`},
		{"literal2", "", `
let a = Arena.new()
let r = a.alloc(Node[value: 1, next?: none])
let s = Stack[arena: Arena.new(), head?: r, n: 0]
`, `can't start with a reference to something else`},
		{"reset", "", `
let s = Stack.new()
s.push(1)
s.arena.reset()
`, `refers to what is in it`},
		{"reset self", `
bind Stack.clear = fn(&self): self.arena.reset()
`, `
println(1)
`, `refers to what is in it`},
		{"assign arena", "", `
let s = Stack.new()
s.arena = Arena.new()
`, `refers to what is in it`},
		{"move arena", `
bind take = fn(s: own Stack) Arena: own s.arena
`, `
println(1)
`, `refers to what is in it`},
		{"move arena2", "", `
let s = Stack.new()
let a = own s.arena
`, `refers to what is in it`},
		{"swap arena", `
bind swap[T] = fn(a: &T, b: &T): { let _ = 1 }
`, `
let s = Stack.new()
let a = Arena.new()
swap(&s.arena, &a)
`, `refers to what is in it`},
		{"ref arena", "", `
let s = Stack.new()
let r: Ref[Arena] = &s.arena
r.reset()
`, `refers to what is in it`},
		{"use after move", "", `
let s = Stack.new()
s.push(1)
let h? = s.head?
let t = own s
if(h? as h): println(h.value)
`, `it is borrowed ("s.arena")`},
		{"use after clear", `
bind Stack.clear = fn(&self): { self = Stack.new() }
`, `
let s = Stack.new()
s.push(1)
if(s.head? as h): {
	s.clear()
	println(h.value)
}
`, `it is borrowed ("s.arena")`},
		{"use after replace", "", `
let s = Stack.new()
s.push(1)
let h? = s.head?
s = Stack.new()
if(h? as h): println(h.value)
`, `it is borrowed ("s.arena")`},
		{"escapes block", "", `
let out? : ?Ref[Node] = none
{
	let s = Stack.new()
	s.push(1)
	out? = s.head?
}
if(out? as o): println(o.value)
`, `cannot escape`},
		{"unscoped result", `
bind Stack.top = fn(self) ?Ref[Node]: self.head?
`, `
println(1)
`, `cannot escape`},
		{"result of local", `
bind top = fn() ?Ref[Node]: {
	let s = Stack.new()
	s.push(1)
	s.head?
}
`, `
println(1)
`, `cannot escape`},
		{"temporary", "", `
let h? = Stack.new().head?
if(h? as h): println(h.value)
`, `something in a temporary value`},
		{"ref to slot", `
define One struct [ arena: Arena, cur: scoped(arena) [Ref[Node]] ]
bind One.at = fn(&self) scoped Ref[Ref[Node]]: &self.cur[0]
`, `
println(1)
`, `inside of a field scoped to`},
		{"ref to slot local", "", `
let a = Arena.new()
let r = a.alloc(Node[value: 1, next?: none])
let m = Many.new()
m.add("a", 1)
let p = &m.nodes[0]
*p = r
`, `in a field that is scoped to it`},
		{"mark slot", `
bind set = fn(h?: &?Ref[Node], r: Ref[Node]): { h? = r }
`, `
let a = Arena.new()
let r = a.alloc(Node[value: 1, next?: none])
let s = Stack.new()
set(&s.head?, r)
`, `in a field that is scoped to it`},
		{"push outside", "", `
let a = Arena.new()
let r = a.alloc(Node[value: 1, next?: none])
let m = Many.new()
m.nodes.push(r)
`, `in a field that is scoped to it`},
		{"map outside", "", `
let a = Arena.new()
let r = a.alloc(Node[value: 1, next?: none])
let m = Many.new()
m.by_name["x".copy()] = r
`, `in a field that is scoped to it`},
		{"closure param", `
bind apply = fn(a: Ref[Node], b: Ref[Node], f: scoped cl(Ref[Node], Ref[Node])): f(a, b)
`, `
let a = Arena.new()
let r = a.alloc(Node[value: 1, next?: none])
let s = Stack.new()
s.push(1)
if(s.head? as h): apply(h, r, cl(x: Ref[Node], y: Ref[Node]): { x.next? = y })
`, `another field is scoped to it`},
		{"elements", "", `
let all = [Stack.new(), Stack.new()]
all[0].push(1)
all[1].head? = all[0].head?
`, `than the sibling that the field is scoped to`},
		{"elements loop", "", `
let all = [Stack.new(), Stack.new()]
let last?: ?Ref[Node] = none
for(&s in all): {
	s.head? = last?
	last? = s.arena.alloc(Node[value: 1, next?: none])
}
`, `cannot escape`},
		{"refs", `
bind mix = fn(a: Ref[Stack], b: Ref[Stack]): { a.head? = b.head? }
`, `
println(1)
`, `than the sibling that the field is scoped to`},
		{"refs arena", `
bind mix = fn(a: Ref[Stack], b: Ref[Node]): { let _ = a.arena.alloc(Node[value: 1, next?: b]) }
`, `
println(1)
`, `a field that another one is scoped to`},
		{"ref alias", `
bind f = fn(a: Ref[Stack], b: Ref[Stack]): {
	if(a.head? as h): {
		b.clear()
		println(h.value)
	}
}
bind Stack.clear = fn(&self): { self = Stack.new() }
`, `
let s = Stack.new()
s.push(1)
f(&s, &s)
`, `it is borrowed`},
		{"self alias", `
bind Stack.f = fn(self, b: Ref[Stack]): {
	if(self.head? as h): {
		b.clear()
		println(h.value)
	}
}
bind Stack.clear = fn(&self): { self = Stack.new() }
`, `
let s = Stack.new()
s.push(1)
s.f(&s)
`, `it is borrowed`},
		{"not stable", `
define X struct [ xs: [Node], cur?: scoped(xs) ?Ref[Node] ]
`, `
println(1)
`, `doesn't promise that what it lends stays`},
		{"wrong order", `
define X struct [ cur?: scoped(arena) ?Ref[Node], arena: Arena ]
`, `
println(1)
`, `has to come before`},
		{"no name", `
define X struct [ arena: Arena, cur?: scoped ?Ref[Node] ]
`, `
println(1)
`, `doesn't say which field`},
		{"unknown name", `
define X struct [ arena: Arena, cur?: scoped(area) ?Ref[Node] ]
`, `
println(1)
`, `has no field "area"`},
		{"two names", `
define X struct [ a: Arena, b: Arena, cur?: scoped(a, b) ?Ref[Node] ]
`, `
println(1)
`, `to several`},
		{"closure field", `
define X struct [ a: Arena, cur: scoped(a) [cl() int] ]
`, `
println(1)
`, `hide what it borrows`},
		{"generic with refs", `
define G[T] struct [ arena: Arena, top?: scoped(arena) ?Ref[T] ]
bind G[T].add = fn(&self, v: own T): { self.top? = self.arena.alloc(own v) }
`, `
let x = 5
let g = G[Ref[int]][arena: Arena.new(), top?: none]
g.add(&x)
`, `another field is scoped to it`},
		{"stable public", `
@unsafe_guarantee(Stable)
define P struct [ xs: [int] ]
`, `
println(1)
`, `moves with it`},
		{"stable plain", `
@unsafe_guarantee(Stable)
define P struct [ _x: int ]
`, `
println(1)
`, `so a copy of it could free`},
		{"drop in arena", `
define D struct [ n: int, r?: ?Ref[D] ]
bind D.drop = fn(&self): { if(self.r? as r): println(r.n) }
define H struct [ arena: Arena, d?: scoped(arena) ?Ref[D] ]
bind H.add = fn(&self): { self.d? = self.arena.alloc(D[n: 1, r?: self.d?]) }
`, `
let h = H[arena: Arena.new(), d?: none]
h.add()
h.add()
`, `D follows its references when it is destroyed`},
		{"many result", "", `
let m = Many.new()
let a = m.add("a", 1)
let b = m.add("b", 1)
println(a.value)
`, `exclusively borrowed`},
		{"return then move", "", `
let m = Many.new()
let a = m.add("a", 1)
let t = own m
println(a.value)
`, `exclusively borrowed`},
		{"slice to slot", "", `
let a = Arena.new()
let r = a.alloc(Node[value: 1, next?: none])
let m = Many.new()
m.add("a", 1)
let p = &m.nodes[0..1]
p[0] = r
`, `it is a borrowing type`},
		{"scoped closure", `
define Cb struct [ f: cl() int ]
bind Stack.keep = fn(&self, f: own cl() int): { let _ = self.arena.alloc(Cb[f: own f]) }
`, `
let s = Stack.new()
let y = 5
s.keep(cl() int: y)
`, `another field is scoped to it`},
		{"closure with ref", `
define Cb struct [ f: cl() int ]
define H struct [ arena: Arena, cb?: scoped(arena) ?Ref[Cb] ]
`, `
let h = H[arena: Arena.new(), cb?: none]
let a = Arena.new()
let r = a.alloc(Node[value: 1, next?: none])
h.cb? = h.arena.alloc(Cb[f: cl() int: r.value])
`, `another field is scoped to it`},
		{"arena in iface", `
define Any interface [ get: fn(self) int ]
bind Node.get = fn(self) int: self.value
define W struct [ r: Ref[Node] ]
bind W.get = fn(self) int: self.r.value
define Slot struct [ v: Any ]
define H struct [ arena: Arena, cb?: scoped(arena) ?Ref[Slot] ]
`, `
let h = H[arena: Arena.new(), cb?: none]
let a = Arena.new()
let r = a.alloc(Node[value: 1, next?: none])
h.cb? = h.arena.alloc(Slot[v: W[r: r]])
`, `another field is scoped to it`},
		{"field builtin", "", `
let s = Stack.new()
let a = Arena.new()
s.field("head?") = a.alloc(Node[value: 1, next?: none])
`, `in a field that is scoped to it`},
		{"field builtin reset", "", `
let s = Stack.new()
s.field("arena") = Arena.new()
`, `refers to what is in it`},
		{"field builtin borrows", "", `
let s = Stack.new()
s.push(3)
let h? = s.field("head?")
s = Stack.new()
if(h? as h): println(h.value)
`, `it is borrowed ("s.arena")`},
		{"derived copy", `
@unsafe_guarantee(Stable)
define Slab struct [ _xs: [Arena] ]
bind Slab.copy = fn(self) Slab: Slab[_xs: []]
@derive(Copyable)
define U struct [ slab: Slab, all: scoped(slab) [Ref[Node]] ]
`, `
println(1)
`, `cannot derive Copyable for U: "all" of the copy would still refer to something in the original`},
		{"copied fields", `
@unsafe_guarantee(Stable)
define Slab struct [ _xs: [Arena] ]
bind Slab.copy = fn(self) Slab: Slab[_xs: []]
define U struct [ slab: Slab, all: scoped(slab) [Ref[Node]] ]
bind U.copy = fn(self) U: U[slab: self.slab.copy(), all: self.all.copy()]
`, `
let u = U[slab: Slab[_xs: []], all: []]
println(u.copy().slab._xs.len())
`, `can't start with a reference to something else`},
		{"taken list", `
bind take = fn(m: own Many) [Ref[Node]]: own m.nodes
`, `
println(1)
`, `cannot escape`},
		{"replaced through another reference", "", `
let ar = Arena.new()
let r = ar.alloc(Stack.new())
r.push(1)
let q = r
if(r.head? as h): {
	*q = Stack.new()
	println(h.value)
}
`, "this changes `Stack` while the value of `head?` borrows `Stack.arena`, which may be the same value"},
		{"two in one struct", `
define Two struct [ a: Stack, b: Stack ]
`, `
let t = Two[a: Stack.new(), b: Stack.new()]
t.a.push(1)
t.b.head? = t.a.head?
`, `in a field that is scoped to it`},
	} {
		runLinkCase(t, c.name, siblingDecls+c.decls, c.body, c.want)
	}
}

// A function can pass on a reference to the inside of a field scoped to a sibling. What gets it can't put a
// reference to something else there.
func TestSiblingSlotPassedOn(t *testing.T) {
	const decls = `
define Node struct [ value: int, ]
define Pair struct [ a: Ref[Node], b: Ref[Node], ]
define One struct [ arena: Arena, cur: scoped(arena) [Ref[Node]], ps: scoped(arena) [Pair], other?: ?int, ]
bind One.add = fn(&self): {
	let n = self.arena.alloc(Node[value: 1])
	self.cur.push(n)
	self.ps.push(Pair[a: n, b: n])
}
bind One.with_ref = fn(&self, bad: Ref[Node], f: scoped cl(Ref[Ref[Node]], Ref[Node])): f(&self.cur[0], bad)
bind One.with_place = fn(&self, bad: Ref[Node], f: scoped cl(&Ref[Node], Ref[Node])): f(&self.cur[0], bad)
bind One.with_part = fn(&self, bad: Ref[Node], f: scoped cl(Ref[Ref[Node]], Ref[Node])): { let p = &self.ps[0]; f(&p.a, bad) }
bind One.with_own = fn(&self, f: scoped cl(Ref[Ref[Node]], Ref[Node])): f(&self.cur[0], self.arena.alloc(Node[value: 2]))
bind One.further = fn(&self, bad: Ref[Node], f: scoped cl(Ref[Ref[Node]], Ref[Node])): self.with_ref(bad, f)
`
	const setup = `
let temp = Arena.new()
let bad = temp.alloc(Node[value: 3])
let one = One[arena: Arena.new(), cur: [], ps: []]
one.add()
`
	const want = "in a field that is scoped to it"
	for _, c := range []struct{ name, decls, body, want string }{
		{"reference", "", `one.with_ref(bad, cl(p: Ref[Ref[Node]], q: Ref[Node]): { *p = q })`, want},
		{"borrow", "", `one.with_place(bad, cl(p: &Ref[Node], q: Ref[Node]): { p = q })`, want},
		{"part of an element", "", `one.with_part(bad, cl(p: Ref[Ref[Node]], q: Ref[Node]): { *p = q })`, want},
		{"two functions", "", `one.further(bad, cl(p: Ref[Ref[Node]], q: Ref[Node]): { *p = q })`, want},
		{"captured", "", `one.with_ref(bad, cl(p: Ref[Ref[Node]], q: Ref[Node]): { *p = bad })`, `cannot escape into "p"`},
		{"part returned", `bind One.part = fn(&self) scoped Ref[Ref[Node]]: { let p = &self.ps[0]; &p.a }`, ``, "this refers to the inside of a field scoped to"},
		{"only read", "", `one.with_ref(bad, cl(p: Ref[Ref[Node]], q: Ref[Node]): println(p.value + q.value))`, ""},
		{"changed elsewhere", "", `let last = bad; one.with_ref(bad, cl(p: Ref[Ref[Node]], q: Ref[Node]): { &last = q })`, ""},
	} {
		runLinkCase(t, c.name, decls+c.decls, setup+c.body, c.want)
	}
}
