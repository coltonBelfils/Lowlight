package sema_test

import "testing"

// Several handles, such as reference-counted ones, can lead to one value. What is stored there through one of
// them may be used through another one, which can outlive anything borrowed. The type of the handles doesn't
// show what is there.
func TestStoreBehindSharedPointer(t *testing.T) {
	const decls = `
import "std/raw"
@unsafe_guarantee(Pointer)
define Rc[T] struct [ _at: raw.Ptr[T], _n: raw.Ptr[int], ]
bind Rc[T].new = fn(v: own T) Rc[T]: unsafe {
	let p = raw.alloc[T](1)
	p.write(own v)
	let n = raw.alloc[int](1)
	n.write(1)
	Rc[T][_at: p, _n: n]
}
bind Rc[T].target = fn(self) raw.Ptr[T]: self._at
bind Rc[T].share = fn(self) Rc[T]: unsafe { *self._n += 1; Rc[T][_at: self._at, _n: self._n] }
bind Rc[T].drop = fn(&self): unsafe {
	*self._n -= 1
	if(*self._n == 0): { { let _ = self._at.read() }; raw.free(self._at); raw.free(self._n) }
}
define N struct [ n: int, s: string, r?: ?Ref[N], l: [Ref[N]], a: Arena, f: cl() int, ]
bind n = fn(k: int) N: N[n: k, s: "s".copy(), r?: none, l: [], a: Arena.new(), f: cl() int: 1]
bind N.set = fn(&self, q: Ref[N]): { self.r? = q }
define W struct [ rc: Rc[N], ]
define Graph struct [ a: Arena, all: scoped(a) [Ref[N]], ]
bind Graph.add = fn(&self, k: int): self.all.push(self.a.alloc(n(k)))
bind on = fn(rc: Rc[N], f: own cl() int): { rc.f = own f }
`
	const setup = `
let outer = Rc[N].new(n(1))
{
	let mine = outer.share()
	let c = Arena.new()
	let q = c.alloc(n(5))
	`
	const shared = ` can store a reference to something in "c" behind a pointer that others can share`
	for _, c := range []struct{ name, body, want string }{
		{"field", `mine.r? = q`, "this" + shared},
		{"whole value", `*mine = N[n: 1, s: "".copy(), r?: q, l: [], a: Arena.new(), f: cl() int: 1]`, "this" + shared},
		{"one of several", `mine.r?, mine.n = unpack +[q, 1]`, "this" + shared},
		{"list in it", `mine.l.push(q)`, `"[Ref[N]].push"` + shared},
		{"element in a loop", `for(&e in mine.l): { e = q }`, "this" + shared},
		{"method", `mine.set(q)`, `"N.set"` + shared},
		{"handle in a struct", `let w = W[rc: own mine]; w.rc.r? = q`, "this" + shared},
		{"through a reference", `let r: Ref[N] = &*mine; r.r? = q`, "this" + shared},
		{"in a closure", `let f = cl(z: Ref[N]): { (&mine).r? = z }; f(q)`, shared},
		{"closure that refers to it", `mine.f = cl() int: q.n`, "this" + shared},
		{"closure that a function stores", `on(mine, cl() int: q.n)`, "cannot be passed along"},
		{"arena beside it", `mine.r? = mine.a.alloc(n(7))`, `something in "mine" behind a pointer that others can share`},

		{"owned data", `mine.n = q.n; mine.s = q.s.copy(); mine.r? = none; mine.f = cl() int: 3`, ""},
		{"closure without references", `on(mine, cl() int: 3)`, ""},
		{"only used", `let x = mine.a.alloc(n(7)); println(x.n + mine.l.len() + q.n)`, ""},
		{"scoped to the arena beside it", `let g = Rc[Graph].new(Graph[a: Arena.new(), all: []]); g.add(1); println(g.all.len())`, ""},
		{"new value that holds one", `let k = Rc[N].new(N[n: 1, s: "".copy(), r?: q, l: [], a: Arena.new(), f: cl() int: 1]); println(k.n)`, ""},
	} {
		runLinkCase(t, c.name, decls, setup+c.body+"\n}\nprintln(outer.n)", c.want)
	}
}
