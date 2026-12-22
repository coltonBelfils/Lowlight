package tests

import "testing"

// A `view[T]` reads through to its value on both backends and never destroys it.
func TestViewType(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "view_type", `
import "std/raw"

define R struct [n: int]
bind R.drop = fn(&self): print("-${self.n} ")
@derive(Copyable)
define P struct [x: int, l: [string], o?: ?int, t: +[int, string]]
bind P.sum = fn(self) int: self.x + self.l.len()
define Shape interface [area: fn(self) int]
define Sq struct [s: int]
bind Sq.area = fn(self) int: self.s * self.s
define E enum [a, b: string]
define H[T] struct [v: raw.Cell[T]]
bind H[T].new = fn(v: own T) H[T]: H[T][v: raw.Cell[T].new(own v)]
bind H[T].get = fn(pin self) scoped view[T]: unsafe raw.view_at(self.v.get())
bind first = fn(v: view[[string]]) int: v[0].len()
define W struct [v: view[P], n: int]
define D (view[P])
bind main = fn(): {
	let h = H[P].new(P[x: 1, l: ["ab", "c"], o?: 3, t: +[4, "t"]])
	let v = h.get()
	let c = v.copy()
	println("${v.x} ${v.l[0]} ${v.sum()} ${v.o? ?? 0} ${v.t.1} ${c.l[1]}")
	for(s in v.l): print("${s} ")
	let w = W[v: v, n: 2]
	let opt?: ?view[P] = v
	if(opt? as q): println("${q.l.len()} ${w.v.x}")
	let all = [v, w.v]
	println("${all[1].l[0]} ${all.len()} ${v == all[0]}")
	let words = H[[string]].new(["xyz", "q"])
	println(first(words.get()))
	for(s, i in words.get()): print("${s}${i} ")
	println(words.get().len())
	let num = H[int].new(41)
	println(num.get().copy() + 1)
	let m = H[#[string: int]].new(#["k": 7])
	println(m.get().get("k") ?? 0)
	let views = #["w": words.get()]
	if(views.get("w") as ws): println(ws[0])
	println("${views["w"].len()} ${all.copy()[1].x}")
	let e = H[E].new(E.b("payload"))
	match(e.get()):
		when b(s): println(s)
		default: println("a")
	let sh = H[Shape].new(Shape(Sq[s: 3]))
	println(sh.get().area())
	let o = H[R].new(R[n: 5])
	{ let r = o.get(); let r2 = r; println(r2.n) }
	println("end")
}
`, "1 ab 3 3 t c\nab c 2 1\nab 2 true\n3\n0xyz 1q 2\n42\n7\nxyz\n2 1\npayload\n9\n5\nend\n-5")
}
