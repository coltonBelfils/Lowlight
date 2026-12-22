package tests

import "testing"

// Ref[T] in collections, cells and functions, on both backends (LOW-749).
func TestRefs(t *testing.T) {
	t.Parallel()
	const src = `import "std/raw"
import "std/sync"

define Node struct [name: string, parent?: ?Ref[Node], kids: [Ref[Node]]]
define Group struct [name: string, nodes: [Ref[Node]]]
define Slot enum [full: Ref[Node], empty]

bind node = fn(name: string) Node: Node[name: name.copy(), parent?: none, kids: []]
bind leaf = fn(name: string, up: Ref[Node]) Node: Node[name: name.copy(), parent?: up, kids: []]
bind Node.up = fn(self) ?Ref[Node]: self.parent?
bind first[T] = fn(xs: [T]) T: xs[0]
bind rename = fn(n: Ref[Node], name: string): { n.name = name + "!" }

bind main = fn(): {
	let a = Arena.new()
	let r = a.alloc(node("root"))
	let l = a.alloc(leaf("leaf", r))
	r.kids.push(l)
	if(l.up() as p): {
		p.name = "top" + "!"
		l.kids.clear()
		println(p.name)
	}
	rename(first([l, r]), "first")
	println(l.name)

	let groups = [Group[name: "x" + "!", nodes: []]]
	groups[0].name = "y" + "!"
	groups[0].nodes.push(l)
	println("${groups[0].name} ${groups[0].nodes[0].name}")

	let cell = raw.Cell[[Ref[Node]]].new([l])
	unsafe {
		(*cell.get()).push(r)
		println((*cell.get())[1].name)
	}
	let guarded = sync.Mutex[[Ref[Node]]].new([l])
	lock(&g in guarded): g.push(r)
	lock(&g in guarded): {
		g[1].name = "locked" + "!"
		println("${g.len()} ${r.name}")
	}

	let seen: #[Ref[Node]] = #[]
	seen.insert(l)
	seen.insert(r)
	seen.insert(l)
	let depth: #[Ref[Node]: int] = #[]
	depth[l] = 1
	depth[r] = 2
	depth[l] = 3
	println("${seen.len()} ${seen.contains(r)} ${depth[l]} ${l == r} ${l == first([l])}")

	let two: [2: Ref[Node]] = [l, l]
	two[1] = r
	println(two[1].name)
	let t = +[l, 1]
	t.0.name = "tuple" + "!"
	println(l.name)
	for(s in [Slot.full(l), Slot.empty]): match(s):
		when full(x): { x.name = "enum" + "!" }
		default empty: println(l.name)
	for(x in [l, r]): { x.name = x.name + "?" }
	println("${l.name} ${r.name}")
}
`
	const want = "top!\nfirst!\ny! first!\ntop!\n2 locked!\n2 true 3 false true\nlocked!\ntuple!\nenum!\nenum!? locked!?\n"
	if got := runBothBackends(t, "refs", src); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

// Ref[T] to a value of every kind of type.
func TestRefToEachKind(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "ref_kinds", `
import "std/raw"

define R struct [n: int]
bind R.drop = fn(&self): print("-${self.n} ")
@derive(Copyable)
define P struct [x: int, l: [string], o?: ?int, t: +[int, string]]
bind P.sum = fn(self) int: self.x + self.l.len()
define Shape interface [area: fn(self) int]
define Sq struct [s: int]
bind Sq.area = fn(self) int: self.s * self.s
@derive(Printable)
define E enum [a, b: string]
define H[T] struct [v: raw.Cell[T]]
bind H[T].new = fn(v: own T) H[T]: H[T][v: raw.Cell[T].new(own v)]
bind H[T].get = fn(pin self) scoped Ref[T]: unsafe raw.ref_at(self.v.get())
bind first = fn(v: Ref[[string]]) int: v[0].len()
define W struct [v: Ref[P], n: int]
define D (Ref[P])
bind main = fn(): {
	let h = H[P].new(P[x: 1, l: ["ab", "c"], o?: 3, t: +[4, "t"]])
	let v = h.get()
	let c = v.copy()
	println("${v.x} ${v.l[0]} ${v.sum()} ${v.o? ?? 0} ${v.t.1} ${c.l[1]}")
	for(s in v.l): print("${s} ")
	let w = W[v: v, n: 2]
	let opt?: ?Ref[P] = v
	if(opt? as q): println("${q.l.len()} ${w.v.x}")
	let all = [v, w.v]
	println("${all[1].l[0]} ${all.len()} ${v == all[0]}")
	let words = H[[string]].new(["xyz", "q"])
	println(first(words.get()))
	for(s, i in words.get()): print("${s}${i} ")
	println(words.get().len())
	let num = H[int].new(41)
	println(*num.get() + 1)
	let m = H[#[string: int]].new(#["k": 7])
	println(m.get().get("k") ?? 0)
	let views = #["w": words.get()]
	if(views.get("w") as ws): println(ws[0])
	println("${views["w"].len()} ${all.copy()[1].x}")
	let e = H[E].new(E.b("payload"))
	match(e.get()):
		when b(s): println(s)
		default: println("a")
	match(e.get()):
		when b(&s): s.push("!")
		default: {}
	println(e.get())
	m.get()["n"] = 1
	words.get()[0].push("?")
	if(opt? as q): q.l.push("d")
	println("${m.get().len()} ${words.get()[0]} ${v.l.len()}")
	let sh = H[Shape].new(Shape(Sq[s: 3]))
	println(sh.get().area())
	let o = H[R].new(R[n: 5])
	{ let r = o.get(); let r2 = r; println(r2.n) }
	println("end")
}
`, "1 ab 3 3 t c\nab c 2 1\nab 2 true\n3\n0xyz 1q 2\n42\n7\nxyz\n2 1\npayload\nE.b(payload!)\n2 xyz? 3\n9\n5\nend\n-5")
}
