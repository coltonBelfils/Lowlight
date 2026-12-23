package tests

import (
	"strings"
	"testing"
)

const takenRefDecls = `
define Pos struct [ x: int, y: int, label: string ]
define Item struct [ name: string, pos: Pos, subs: [string] ]
define Node struct [ name: string, items: [Item], one?: ?Item, up?: ?Ref[Node] ]
define Shape enum [ circle: Item, empty ]
bind pos = fn(n: int) Pos: Pos[x: n, y: n, label: "p$n"]
bind item = fn(n: int) Item: Item[name: "i$n", pos: pos(n), subs: ["s$n"]]
bind node = fn() Node: Node[name: "n", items: [item(1), item(2)], one?: item(3), up?: none]
define Cell struct [ link?: ?Ref[Pos] ]
define Holder struct [ cells: [Cell], arena: Arena ]
bind holder = fn() Holder: Holder[cells: [Cell[link?: none]], arena: Arena.new()]
bind Holder.first = fn(&self) scoped Ref[Cell]: &self.cells[0]
bind first_of = fn(h: Ref[Holder]) Ref[[Cell]]: &h.cells
`

// `&place` as a value is a `Ref[T]` to the place (§7.6; section 3.2 of design/references.md).
func TestTakenRefs(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, src, want string }{
		{"variables, captures and places evaluated once", takenRefDecls + `
bind run = fn(f: scoped cl()): f()
bind apply = fn(f: scoped cl(r: Ref[Pos])): { let p = pos(3); { f(&p) }; println("${p.x}") }
bind idx = fn(n: &int) int: { n += 1; n }
bind main = fn(): {
	apply(cl(r: Ref[Pos]): { r.x += 1 })
	let xs = [item(0), item(1), item(2)]
	let k = 0
	{ let r = &xs[idx(&k)]; r.name = "once" }
	println("$k ${xs[1].name}")
	let p = pos(5)
	{
		run(cl(): { let r = &p; r.x = 6 })
	}
	println("${p.x}")
	let total = 0
	{ let t = &total; for(i in 0..4): *t += i }
	println("$total")
	const c = comptime { let q = +[1, 2]; { let r = &q.0; *r = 5 }; q.0 + q.1 }
	println("$c")
	{ let z = &p; let g = cl(): { z.x = 8 }; g(); println("${z.x}") }
	unsafe { let raw = &p; raw.x = 1 }
}
`, `4
1 once
6
6
7
8`},
		{"swap, optionals and enums", takenRefDecls + `
bind swap = fn(a: Ref[int], b: Ref[int]): { let t = *a; *a = *b; *b = t }
bind main = fn(): {
	let x = 1
	let y = 2
	{ swap(&x, &y) }
	println("$x $y")
	let r?: ?Ref[int] = none
	{
		let z = 5
		let q?: ?Ref[int] = &z
		if(q? as v): *v += 1
	}
	let s = Shape.circle(item(4))
	match(s):
		when circle(&c): { { let k = &c.name; k.push("!") }; println(c.name) }
		default empty: println("no")
}
`, `2 1
i4!`},
		{"chosen of two, methods, recursion", takenRefDecls + `
bind Item.rename = fn(&self, s: string): { self.name = s.copy() }
bind longest = fn(a: Ref[string], b: Ref[string]) Ref[string]: if(a.len() >= b.len()): a else: b
define Tree struct [ v: int, l?: ?Tree, r?: ?Tree ]
bind insert = fn(root: &Tree, v: int) void: {
	if(v < root.v): { if(&root.l? as &l): insert(&l, v) else: { root.l? = Tree[v: v] } }
	else: { if(&root.r? as &r): insert(&r, v) else: { root.r? = Tree[v: v] } }
}
bind main = fn(): {
	let a = "abc"
	let b = "de"
	{ let l = longest(&a, &b); l.push("!") }
	println("$a $b")
	let it = item(1)
	{ let r = &it; r.rename("q"); println(r.name) }
	let t = Tree[v: 5]
	insert(&t, 3)
	insert(&t, 8)
	println("${t.l?.v ?? 0} ${t.r?.v ?? 0}")
}
`, `abc! de
q
3 8`},
		{"behind references", takenRefDecls + `
bind main = fn(): {
	// Kept in something behind another reference, of a list and of an optional.
	let p = pos(1)
	let h = holder()
	let c = &h.cells[0]
	c.link? = &p
	if(c.link? as l): l.x = 9
	println("${c.link?.x ?? 0}")
	// Field paths through a reference last as long as it does.
	let a = Arena.new()
	let n = a.alloc(node())
	let name = { let m = n; &m.name }
	n.items.clear()
	name.push("!")
	println("${n.name} ${n.items.len()}")
	let t, u = unpack pair(&n.items, &n.name)
	t.push(item(8))
	u.push("?")
	println("${n.items[0].name} ${n.name}")
	{ let first = &n.items[0].subs[0]; first.push("+"); n.name.push(".") }
	for(&i in n.items): { let r = &i.pos; r.x = 70 }
	println("${n.items[0].subs} ${n.items[0].pos.x} ${n.name}")
}
bind pair = fn(a: Ref[[Item]], b: Ref[string]) +[Ref[[Item]], Ref[string]]: +[a, b]
`, `9
n! 0
i8 n!?
[s8+] 70 n!?.`},
		{"at compile time", `
define P struct [ x: int, tags: [string], opt?: ?Q ]
define Q struct [ n: int ]
const P.up = fn(&self): { self.x += 1 }
const P.first = fn(&self) scoped Ref[string]: &self.tags[0]
const P.get = fn(self) int: self.x
const add = fn(r: Ref[P], n: &int, q: P) int: { r.x += 100; n += 1; q.x }
const f = fn() int: {
	let xs = [1, 2, 3]
	{ let r = &xs[1]; *r = 20; let s = r; *s += 1 }
	let p = +[1, "a"]
	{ let q = &p; q.0 = 7; let w = &q.1; w.push("b") }
	xs[1] + p.0 + p.1.len()
}
const g = fn() string: {
	let p = P[x: 1, tags: ["a", "b"], opt?: Q[n: 4]]
	{ let t = p.first(); t.push("!") }
	{
		let r = &p
		r.up()
		r.up()
		r.tags.push("c")
		for(&t in r.tags): t.push("?")
		if(&r.opt? as &q): { let z = &q; z.n = 40 }
		let o?: ?Ref[P] = r
		let kk = 0
		add(r, &kk, r)
		*r = P[x: r.get(), tags: r.tags.copy(), opt?: Q[n: o?.opt?.n ?? 0]]
		let again = r
		let same = r == again
		if(same): r.tags.push("same")
	}
	"${p.x} ${p.tags} ${p.opt?.n ?? -1}"
}
const h = fn(depth: int) int: { let n = depth; { let r = &n; if(depth > 0): { *r += h(depth - 1) } }; n }
const c = f()
const d = g()
const e = h(4)
bind main = fn(): { println("$c ${f()}"); println(d); println(g()); println("$e ${h(4)}") }
`, `30 30
103 [a!?, b?, c?, same] 40
103 [a!?, b?, c?, same] 40
10 10`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := strings.TrimSpace(runBothBackends(t, "taken_refs", tc.src)); got != tc.want {
				t.Fatalf("got:\n%s\nwant:\n%s", got, tc.want)
			}
		})
	}
}
