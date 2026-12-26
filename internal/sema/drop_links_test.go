package sema_test

import (
	"strings"
	"testing"
)

func runLinkCase(t *testing.T, name, decls, body, want string) {
	t.Run(name, func(t *testing.T) {
		rep := checkSrc(decls + "\nbind main = fn(): {" + body + "\n}\n")
		if want == "" && rep.HasErrors() || !strings.Contains(rep.Format(), want) {
			t.Fatalf("expected %q, got:\n%s", want, rep.Format())
		}
	})
}

const dropDecls = `
define D struct [ n: int, r?: ?Ref[D] ]
bind D.drop = fn(&self): { if(self.r? as r): println("${self.n} sees ${r.n}") }
define N struct [ n: int, r?: ?Ref[N] ]
`

// What the `drop` methods of the values in an arena follow has to outlive the arena, wherever that goes, and
// the fields of a struct are destroyed from last to first.
func TestDropFollowsMovedArena(t *testing.T) {
	for _, c := range []struct{ name, decls, body, want string }{
		{"nothing follows the references", "", `
let out = Arena.new()
{
	let c = Arena.new()
	let n = c.alloc(N[n: 5, r?: none])
	let a = Arena.new()
	{ let _ = a.alloc(N[n: 1, r?: n]) }
	out = own a
}
`, ""},
		{"nothing to follow", "", `
let out = Arena.new()
{
	let a = Arena.new()
	{ let _ = a.alloc(D[n: 1, r?: none]) }
	out = own a
}
`, ""},
		{"moved in the same block", "", `
let c = Arena.new()
let n = c.alloc(D[n: 5, r?: none])
let a = Arena.new()
{ let _ = a.alloc(D[n: 1, r?: n]) }
let b = own a
println(1)
`, ""},
		{"returned", `
bind make = fn() Arena: {
	let a = Arena.new()
	{ let n = a.alloc(N[n: 5, r?: none]); let _ = a.alloc(N[n: 1, r?: n]) }
	a
}
`, `
let out = make()
println(1)
`, ""},
		{"a list", "", `
let out: [Arena] = []
for(i in 0..3): {
	let a = Arena.new()
	{ let n = a.alloc(N[n: i, r?: none]); let _ = a.alloc(N[n: 1, r?: n]) }
	out.push(own a)
}
println(out.len())
`, ""},
		{"in a node", `
define _N struct [ value: Arena, next?: ?Ref[_N] ]
define St struct [ arena: Arena, head?: scoped(arena) ?Ref[_N] ]
bind St.push = fn(&self, v: own Arena): { self.head? = self.arena.alloc(_N[value: own v, next?: self.head?]) }
`, `
let h = St[arena: Arena.new(), head?: none]
{
	let a = Arena.new()
	{ let n = a.alloc(N[n: 5, r?: none]); let _ = a.alloc(N[n: 1, r?: n]) }
	h.push(own a)
	h.push(Arena.new())
}
if(h.head? as x): { if(x.next? as _): println(7) }
`, ""},
		{"stored by a method", `
define H struct [ a: Arena ]
bind H.take = fn(&self, a: own Arena): { self.a = own a }
`, `
let h = H[a: Arena.new()]
let c = Arena.new()
let n = c.alloc(N[n: 5, r?: none])
let a = Arena.new()
{ let _ = a.alloc(N[n: 1, r?: n]) }
h.take(own a)
`, ""},
		{"fields in the right order", `
define H struct [ arena: Arena, g: D ]
`, `
let h = H[arena: Arena.new(), g: D[n: 1, r?: none]]
h.g.r? = h.arena.alloc(D[n: 2, r?: none])
`, ""},

		{"passed through a function", `
bind id = fn(a: own Arena) Arena: a
`, `
let out = Arena.new()
{
	let c = Arena.new()
	let n = c.alloc(D[n: 5, r?: none])
	let a = Arena.new()
	{ let _ = a.alloc(D[n: 1, r?: n]) }
	out = id(own a)
}
`, `something in this Arena follows its references when it is destroyed`},
		{"moved into a struct", `
define H struct [ a: Arena, k: int ]
`, `
let out?: ?H = none
{
	let c = Arena.new()
	let n = c.alloc(D[n: 5, r?: none])
	let a = Arena.new()
	{ let _ = a.alloc(D[n: 1, r?: n]) }
	out? = H[a: own a, k: 1]
}
`, `something in this ?H follows its references when it is destroyed`},
		{"in a struct that moves", `
define H struct [ a: Arena, k: int ]
`, `
let out?: ?H = none
{
	let c = Arena.new()
	let n = c.alloc(D[n: 5, r?: none])
	let h = H[a: Arena.new(), k: 1]
	{ let _ = h.a.alloc(D[n: 1, r?: n]) }
	out? = own h
}
`, `something in this ?H follows its references when it is destroyed`},
		{"moved into a list", "", `
let out: [Arena] = []
{
	let c = Arena.new()
	let n = c.alloc(D[n: 5, r?: none])
	let a = Arena.new()
	{ let _ = a.alloc(D[n: 1, r?: n]) }
	out.push(own a)
}
`, `something in this [Arena] follows its references when it is destroyed`},
		{"filled by a function", `
bind fill = fn(a: Arena, n: Ref[D]): { let _ = a.alloc(D[n: 1, r?: n]) }
`, `
let out = Arena.new()
{
	let c = Arena.new()
	let n = c.alloc(D[n: 5, r?: none])
	let a = Arena.new()
	fill(a, n)
	out = own a
}
`, `something in this Arena follows its references when it is destroyed`},
		{"returned", `
bind make = fn(n: Ref[D]) Arena: { let a = Arena.new(); { let _ = a.alloc(D[n: 1, r?: n]) }; a }
`, `
let out = Arena.new()
{
	let c = Arena.new()
	let n = c.alloc(D[n: 5, r?: none])
	out = make(n)
}
`, `something in this Arena follows its references when it is destroyed`},
		{"returned after what it refers to", `
bind make = fn() Arena: {
	let c = Arena.new()
	let n = c.alloc(D[n: 5, r?: none])
	let a = Arena.new()
	{ let _ = a.alloc(D[n: 1, r?: n]) }
	a
}
`, `
let out = make()
`, `this can store something scoped to "c" in the result of this function, which lives longer`},
		{"fields in the wrong order", `
define H struct [ a: Arena, c: Arena ]
`, `
let h = H[a: Arena.new(), c: Arena.new()]
{ let n = h.c.alloc(D[n: 5, r?: none]); let _ = h.a.alloc(D[n: 1, r?: n]) }
`, `part of "h" follows its references when it is destroyed`},
		{"moved into fields in the wrong order", `
define H struct [ a: Arena, c: Arena ]
`, `
let c = Arena.new()
let a = Arena.new()
{ let n = c.alloc(D[n: 5, r?: none]); let _ = a.alloc(D[n: 1, r?: n]) }
let h = H[a: own a, c: own c]
println(1)
`, `cannot move "c" here: "a" may still refer to something in it`},
		{"filled by a method", `
define Box struct [ arena: Arena ]
bind Box.add = fn(&self, d: Ref[D]): { let _ = self.arena.alloc(D[n: 1, r?: d]) }
`, `
let out?: ?Box = none
{
	let c = Arena.new()
	let n = c.alloc(D[n: 5, r?: none])
	let b = Box[arena: Arena.new()]
	b.add(n)
	out? = own b
}
`, `something in this ?Box follows its references when it is destroyed`},
		{"captured", "", `
let out?: ?cl() int = none
{
	let c = Arena.new()
	let n = c.alloc(D[n: 5, r?: none])
	let a = Arena.new()
	{ let _ = a.alloc(D[n: 1, r?: n]) }
	out? = own cl() int: { let _ = a.alloc(1); 3 }
}
`, `something in this ?cl() int follows its references when it is destroyed`},
		{"moved into an arena", "", `
let out = Arena.new()
{
	let c = Arena.new()
	let n = c.alloc(D[n: 5, r?: none])
	let a = Arena.new()
	{ let _ = a.alloc(D[n: 1, r?: n]) }
	{ let _ = out.alloc(own a) }
}
`, `something in this Arena follows its references when it is destroyed`},
		{"stored by a method", `
define H struct [ a: Arena ]
bind H.take = fn(&self, a: own Arena): { self.a = a }
`, `
let h = H[a: Arena.new()]
{
	let c = Arena.new()
	let n = c.alloc(D[n: 5, r?: none])
	let a = Arena.new()
	{ let _ = a.alloc(D[n: 1, r?: n]) }
	h.take(own a)
}
`, `something in this H follows its references when it is destroyed`},
		{"stored through a reference", `
define H struct [ a: Arena ]
bind H.take = fn(&self, a: own Arena): { self.a = own a }
bind give = fn(h: Ref[H], a: own Arena): { h.take(own a) }
`, `
let h = H[a: Arena.new()]
{
	let c = Arena.new()
	let n = c.alloc(D[n: 5, r?: none])
	let a = Arena.new()
	{ let _ = a.alloc(D[n: 1, r?: n]) }
	give(&h, own a)
}
`, `something in this H follows its references when it is destroyed`},
		{"in a node", `
define _N struct [ value: Arena, next?: ?Ref[_N] ]
define St struct [ arena: Arena, head?: scoped(arena) ?Ref[_N] ]
bind St.push = fn(&self, v: own Arena): { self.head? = self.arena.alloc(_N[value: own v, next?: self.head?]) }
`, `
let h = St[arena: Arena.new(), head?: none]
{
	let c = Arena.new()
	let n = c.alloc(D[n: 5, r?: none])
	let a = Arena.new()
	{ let _ = a.alloc(D[n: 1, r?: n]) }
	h.push(own a)
}
`, `something in this St follows its references when it is destroyed`},
		{"in a node, through a reference", `
define _N struct [ value: Arena, next?: ?Ref[_N] ]
define St struct [ arena: Arena, head?: scoped(arena) ?Ref[_N] ]
bind St.push = fn(&self, v: own Arena): { self.head? = self.arena.alloc(_N[value: own v, next?: self.head?]) }
bind give = fn(h: Ref[St], a: own Arena): { h.push(own a) }
`, `
let h = St[arena: Arena.new(), head?: none]
{
	let c = Arena.new()
	let n = c.alloc(D[n: 5, r?: none])
	let a = Arena.new()
	{ let _ = a.alloc(D[n: 1, r?: n]) }
	give(&h, own a)
}
`, `something in this St follows its references when it is destroyed`},
		{"given to a closure", `
bind run = fn(f: scoped cl(a: own Arena), a: own Arena): f(own a)
`, `
let out = Arena.new()
{
	let c = Arena.new()
	let n = c.alloc(D[n: 5, r?: none])
	let a = Arena.new()
	{ let _ = a.alloc(D[n: 1, r?: n]) }
	run(cl(x: own Arena): { &out = own x }, own a)
}
`, `something in this Arena follows its references when it is destroyed`},
		{"returned by a closure", `
bind run = fn(f: cl() Arena) Arena: f()
`, `
let out = Arena.new()
{
	let c = Arena.new()
	let n = c.alloc(D[n: 5, r?: none])
	out = run(cl() Arena: { let a = Arena.new(); { let _ = a.alloc(D[n: 1, r?: n]) }; a })
}
`, `something in this Arena follows its references when it is destroyed`},
		{"moved out", "", `
let out = Arena.new()
{
	let c = Arena.new()
	let n = c.alloc(D[n: 5, r?: none])
	let a = Arena.new()
	{ let _ = a.alloc(D[n: 1, r?: n]) }
	out = own a
}
`, `something in this Arena follows its references when it is destroyed`},
		{"a field that follows a later one", `
define H struct [ g: D, arena: Arena ]
`, `
let h = H[g: D[n: 1, r?: none], arena: Arena.new()]
h.g.r? = h.arena.alloc(D[n: 2, r?: none])
`, `part of "h" follows its references when it is destroyed`},
	} {
		runLinkCase(t, c.name, dropDecls+c.decls, c.body, c.want)
	}
}

const sharedDecls = `
define D struct [ n: int, s: string, r?: ?Ref[D] ]
bind D.drop = fn(&self): { if(self.r? as r): println("${self.n} sees ${r.n} ${r.s}") }
define N struct [ n: int, r?: ?Ref[N] ]
bind big = fn(n: int) string: "x${n}aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
`

// Another thread, or another handle to the same place, may destroy a value after what it follows is gone.
func TestDropFollowsSharedArena(t *testing.T) {
	const decls = `
import "std/thread"
import "std/time"
import "std/channel"
` + sharedDecls + `
bind unused = fn(): { let _ = channel.unbounded[int](); thread.spawn(cl(): time.sleep_ms(0)).detach() }
`
	for _, c := range []struct{ name, decls, body, want string }{
		{"thread", "", `
{
	let a = Arena.new()
	{ let n = a.alloc(N[n: 5, r?: none]); let _ = a.alloc(N[n: 1, r?: n]) }
	thread.spawn(own cl() int: { time.sleep_ms(30); let _ = a.alloc(1); 1 }).detach()
}
time.sleep_ms(80)
`, ""},
		{"thread in a function", `
bind go = fn(a: own Arena): {
	thread.spawn(own cl() int: { time.sleep_ms(30); let _ = a.alloc(1); 1 }).detach()
}
`, `
{
	let a = Arena.new()
	{ let n = a.alloc(N[n: 5, r?: none]); let _ = a.alloc(N[n: 1, r?: n]) }
	go(own a)
}
time.sleep_ms(80)
`, ""},
		{"channel", "", `
let tx, rx = unpack channel.unbounded[Arena]()
{
	let a = Arena.new()
	{ let n = a.alloc(N[n: 5, r?: none]); let _ = a.alloc(N[n: 1, r?: n]) }
	let tx2 = own tx
	let _ = tx2.send(own a)
}
let _ = rx.recv()
`, ""},
		{"thread, dropped values", "", `
{
	let c = Arena.new()
	let n = c.alloc(D[n: 5, s: big(1), r?: none])
	let a = Arena.new()
	{ let _ = a.alloc(D[n: 1, s: "", r?: n]) }
	thread.spawn(own cl() int: { time.sleep_ms(30); let _ = a.alloc(1); 1 }).detach()
}
time.sleep_ms(80)
`, `hands a value to another thread or handle`},
		{"thread in a function, dropped values", `
bind go = fn(a: own Arena): {
	thread.spawn(own cl() int: { time.sleep_ms(30); let _ = a.alloc(1); 1 }).detach()
}
`, `
{
	let c = Arena.new()
	let n = c.alloc(D[n: 5, s: big(1), r?: none])
	let a = Arena.new()
	{ let _ = a.alloc(D[n: 1, s: "", r?: n]) }
	go(own a)
}
time.sleep_ms(80)
`, `hands a value to another thread or handle`},
		{"channel, dropped values", "", `
let tx, rx = unpack channel.unbounded[Arena]()
{
	let c = Arena.new()
	let n = c.alloc(D[n: 5, s: big(1), r?: none])
	let a = Arena.new()
	{ let _ = a.alloc(D[n: 1, s: "", r?: n]) }
	let tx2 = own tx
	let _ = tx2.send(own a)
}
let _ = rx.recv()
`, `hands a value to another thread or handle`},
		{"channel in a function, dropped values", `
bind put = fn(tx: channel.Sender[Arena], a: own Arena): { let _ = tx.send(own a) }
`, `
let tx, rx = unpack channel.unbounded[Arena]()
{
	let c = Arena.new()
	let n = c.alloc(D[n: 5, s: big(1), r?: none])
	let a = Arena.new()
	{ let _ = a.alloc(D[n: 1, s: "", r?: n]) }
	let tx2 = own tx
	put(tx2, own a)
}
let _ = rx.recv()
`, `hands a value to another thread or handle`},
	} {
		runLinkCase(t, c.name, decls+c.decls, c.body, c.want)
	}
}

// A pointer type that isn't `scoped` owns what it points at, alone or with others like it.
func TestOwningPointer(t *testing.T) {
	const decls = `
import "std/raw"
` + sharedDecls + `
define _Box[T] struct [ n: int, value: T ]
@unsafe_guarantee(Pointer)
define Rc[T] struct [ _at: raw.Ptr[_Box[T]] ]
bind Rc[T].target = fn(self) raw.Ptr[T]: unsafe { raw.addr_of((*self._at).value) }
bind Rc[T].new = fn(v: own T) Rc[T]: unsafe {
	let p = raw.alloc[_Box[T]](1)
	p.write(_Box[T][n: 1, value: own v])
	Rc[T][_at: p]
}
bind Rc[T].share = fn(self) Rc[T]: unsafe { (*self._at).n += 1; Rc[T][_at: self._at] }
bind Rc[T].drop = fn(&self): unsafe {
	(*self._at).n -= 1
	if((*self._at).n == 0): { let _ = self._at.read(); raw.free(self._at) }
}
`
	for _, c := range []struct{ name, decls, body, want string }{
		{"shares an arena", "", `
let shared = Rc[Arena].new(Arena.new())
{
	let mine = shared.share()
	{ let n = mine.alloc(N[n: 5, r?: none]); let _ = mine.alloc(N[n: 1, r?: n]) }
}
`, ""},
		{"shares a struct", `
define G struct [ arena: Arena, k: int ]
`, `
let c = Arena.new()
let n = c.alloc(N[n: 5, r?: none])
let mine = Rc[G].new(G[arena: Arena.new(), k: 1])
let x = mine.arena.alloc(N[n: 1, r?: n])
mine.k = 3
let o = mine.share()
o.k += 1
println(x.n + mine.k)
if(x.r? as q): println(q.n)
`, ""},
		{"nothing to follow", "", `
let shared = Rc[Arena].new(Arena.new())
{
	let mine = shared.share()
	{ let _ = mine.alloc(D[n: 5, s: "", r?: none]) }
}
`, ""},
		{"refers to an older arena", "", `
let c = Arena.new()
let n = c.alloc(N[n: 5, r?: none])
let mine = Rc[Arena].new(Arena.new())
let x = mine.alloc(N[n: 1, r?: n])
println(x.n)
`, ""},
		{"reset later", "", `
let mine = Rc[Arena].new(Arena.new())
{ let x = mine.alloc(D[n: 1, s: big(1), r?: none]); println(x.s) }
let other = mine.share()
other.reset()
`, ""},
		{"used at once", `
define P struct [ n: int, s: string ]
bind P.name = fn(self) string: self.s.copy()
`, `
println(Rc[P].new(P[n: 1, s: big(1)]).name())
println(Rc[P].new(P[n: 1, s: big(1)]).s)
let q = Rc[P].new(P[n: 1, s: big(1)]).s.copy()
println(q)
`, ""},
		{"a reference into a field", `
define P struct [ n: int, s: string ]
define H struct [ p: Rc[P] ]
`, `
let h = H[p: Rc[P].new(P[n: 1, s: big(1)])]
let r = &h.p.s
println(r)
`, ""},
		{"shares a list", "", `
let mine = Rc[[int]].new([1, 2, 3])
let o = mine.share()
o.push(4)
println(mine.len())
for(x in mine): println(x)
`, ""},
		{"a dropped value outlives what it follows", "", `
let shared = Rc[Arena].new(Arena.new())
{
	let c = Arena.new()
	let n = c.alloc(D[n: 5, s: big(1), r?: none])
	let mine = shared.share()
	{ let _ = mine.alloc(D[n: 1, s: "", r?: n]) }
}
`, `hands a value to another thread or handle`},
		{"reset by another handle", "", `
let mine = Rc[Arena].new(Arena.new())
let x = mine.alloc(D[n: 1, s: big(1), r?: none])
let other = mine.share()
other.reset()
println(x.s)
`, `which may be the same value`},
		{"a reference outlives it", "", `
let out = Arena.new()
let o = out.alloc(N[n: 1, r?: none])
{
	let mine = Rc[Arena].new(Arena.new())
	let x = mine.alloc(N[n: 1, r?: none])
	o.r? = x
}
if(o.r? as q): println(q.n)
`, `cannot escape`},
		{"a reference to something shorter", "", `
let mine = Rc[Arena].new(Arena.new())
let x = mine.alloc(N[n: 1, r?: none])
{
	let c = Arena.new()
	{ let n = c.alloc(N[n: 5, r?: none]); x.r? = n }
}
if(x.r? as q): println(q.n)
`, `cannot escape`},
		{"made in a temporary", "", `
let x = Rc[Arena].new(Arena.new()).alloc(N[n: 1, r?: none])
println(x.n)
`, `on a temporary value`},
		{"moved while borrowed", "", `
let mine = Rc[Arena].new(Arena.new())
let x = mine.alloc(D[n: 1, s: big(1), r?: none])
let other = own mine
println(x.s)
println(other.share().n_dummy)
`, `it is borrowed by the`},
		{"fields in the wrong order", `
define H struct [ g: D, arena: Rc[Arena] ]
`, `
let h = H[g: D[n: 1, s: "", r?: none], arena: Rc[Arena].new(Arena.new())]
{ let q = h.arena.alloc(D[n: 2, s: big(2), r?: none]); h.g.r? = q }
`, `follows its references when it is destroyed`},
		{"moved while referred to", `
bind eat = fn(r: own Rc[[int]]): {}
`, `
let mine = Rc[[int]].new([1, 2, 3])
let r = &mine[1]
eat(own mine)
println(r)
`, `borrowed by "r"`},
		{"replaced while referred to", `
define P struct [ n: int, s: string ]
`, `
let mine = Rc[P].new(P[n: 1, s: big(1)])
let r = &mine.s
mine = Rc[P].new(P[n: 2, s: big(2)])
println(r)
`, `borrowed by "r"`},
		{"a reference into a temporary", `
define P struct [ n: int, s: string ]
`, `
let r = &Rc[P].new(P[n: 1, s: big(1)]).s
println(r)
`, `something in a temporary value`},
		{"a reference into a temporary field", `
define P struct [ n: int, s: string ]
define H struct [ p: Rc[P] ]
bind mk = fn() H: H[p: Rc[P].new(P[n: 1, s: big(1)])]
`, `
let r = &mk().p.s
println(r)
`, `something in a temporary value`},
		{"a reference to a local one", `
define P struct [ n: int, s: string ]
bind f = fn() Ref[string]: {
	let mine = Rc[P].new(P[n: 1, s: big(1)])
	&mine.s
}
`, `
println(f())
`, `cannot escape`},
	} {
		runLinkCase(t, c.name, decls+c.decls, c.body, c.want)
	}
}

// Destroying a closure destroys what it has taken, which may follow references.
func TestDropFollowsCaptures(t *testing.T) {
	const helpers = `
bind wrap = fn(d: own D) cl() int: own cl() int: d.n
bind wrap_n = fn(d: own N) cl() int: own cl() int: d.n
bind again = fn(f: own cl() int) cl() int: own cl() int: f()
bind twice = fn(d: own D) cl() int: again(wrap(own d))
bind put = fn(to?: &?cl() int, d: own D): { to? = own cl() int: d.n }
define Holder struct [ f: cl() int ]
bind in_struct = fn(d: own D) Holder: Holder[f: own cl() int: d.n]
`
	const before = "let out?: ?cl() int = none; "
	const c = "let c = Arena.new(); let n = c.alloc(D[n: 5, r?: none]); "
	const cn = "let c = Arena.new(); let n = c.alloc(N[n: 5, r?: none]); "
	const bad = "follows its references when it is destroyed"
	for _, k := range []struct{ name, body, want string }{
		{"written here", before + c + "let d = D[n: 1, r?: n]; out? = own cl() int: d.n", bad},
		{"from a helper", before + c + "out? = wrap(D[n: 1, r?: n])", bad},
		{"from a helper of a helper", before + c + "out? = twice(D[n: 1, r?: n])", bad},
		{"closure in a closure", before + c + "let d = D[n: 1, r?: n]; let f = own cl() int: d.n; out? = own cl() int: f()", bad},
		{"closure that a helper wraps", before + c + "let d = D[n: 1, r?: n]; out? = again(own cl() int: d.n)", bad},
		{"closure of a helper in a closure", before + c + "let f = wrap(D[n: 1, r?: n]); out? = own cl() int: f()", bad},
		{"stored by a helper", before + c + "put(&out?, D[n: 1, r?: n])", "cannot be passed along"},
		{"in a struct", "let out?: ?Holder = none; " + c + "out? = in_struct(D[n: 1, r?: n])", bad},
		{"in an arena", "let a = Arena.new(); " + c + "let _ = a.alloc(in_struct(D[n: 1, r?: n]))", bad},
		{"holder declared later", c + "let out = wrap(D[n: 1, r?: n]); println(out())", ""},
		{"nested, declared later", c + "let out = again(wrap(D[n: 1, r?: n])); println(out())", ""},
		{"nothing follows", before + cn + "out? = wrap_n(N[n: 1, r?: n])", ""},
		{"nothing follows in a closure", before + cn + "let d = N[n: 1, r?: n]; let f = own cl() int: d.n; out? = again(own cl() int: f())", ""},
		{"another closure follows", before + c + "let g = wrap(D[n: 1, r?: n]); out? = again(own cl() int: 1); println(g())", ""},
	} {
		runLinkCase(t, k.name, dropDecls+helpers, k.body, k.want)
	}
}
