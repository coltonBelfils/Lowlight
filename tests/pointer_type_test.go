package tests

import "testing"

// A pointer type written in Lowlight (`@unsafe_guarantee(Pointer)`, §7.6) is used like the value it
// points at: every row of the table in section 3.1 of design/references.md.
func TestPointerType(t *testing.T) {
	t.Parallel()
	const src = `import "std/raw"

@unsafe_guarantee(Pointer)
define P[T] scoped struct [_at: raw.Ptr[T]]
bind P[T].target = fn(self) raw.Ptr[T]: self._at
bind P[T].eq = fn(self, other: P[T]) bool: self._at == other._at

@derive(Printable)
define Pos struct [x: int, y: int]
define Node struct [name: string, pos: Pos, items: [int], tags: #[string: int], next?: ?P[Node], id: int]

bind Node.total = fn(self) int: self.items.len() + self.id
bind Node.bump = fn(&self, by: int): { self.id += by }
bind Node.eat = fn(own self) string: self.name

bind read = fn(p: Pos) int: p.x + p.y
bind move_right = fn(p: &Pos): { p.x += 10 }
bind show = fn(p: Printable) string: p.to_string()
bind total = fn(xs: [int]) int: {
	let t = 0
	for(x in xs): t += x
	t
}
bind first[T] = fn(xs: [T]) T: xs[0].copy()
bind id_of[T] = fn(x: T) T: x.copy()

bind main = fn(): {
	let b = Node[name: "b", pos: Pos[x: 5, y: 6], items: [7], tags: #["k": 1], next?: none, id: 20]
	let a = Node[name: "a", pos: Pos[x: 1, y: 2], items: [1, 2, 3], tags: #["t": 9], next?: none, id: 10]
	{
		let r = unsafe P[Node][_at: raw.addr_of(a)]
		let q = unsafe P[Node][_at: raw.addr_of(b)]
		r.next? = q
		println("fields ${r.name} ${r.pos.x} ${r.items.len()} ${r.id}")
		r.pos.x = 100
		r.name.push("!")
		r.items.push(4)
		r.items[0] = 50
		r.tags["n"] = 3
		r.bump(5)
		println("after ${r.name} ${r.pos} ${r.items} ${r.tags["n"]} ${r.total()}")
		if(r.next? as n): {
			n.id = 99
			n.items.push(8)
			println("next ${n.name} ${n.items} ${n.id}")
		}
		println("chain ${r.next?.name ?? "?"} ${r.next?.pos.y ?? 0} ${r.next?.total() ?? 0} ${r.next?.items.len() ?? -1}")
		r.next?.bump(1)
		println("chain bump ${r.next?.id ?? 0}")
		let same = r
		println("eq ${same == r} ${q == r}")
		let p = unsafe P[Pos][_at: raw.addr_of(a.pos)]
		println("read ${read(p)} ${show(p)} ${p}")
		move_right(&p)
		println("moved ${p.x} ${*p}")
		*p = Pos[x: 0, y: 1]
		let c = *p
		p.x = 7
		println("star ${c} ${*p}")
		let li = unsafe P[[int]][_at: raw.addr_of(a.items)]
		for(x in li): print("${x} ")
		for(&x in li): x += 1
		println("list ${li.len()} ${li[1]} ${total(li)} ${li} ${first(li)} ${li[1..3]}")
		li[2] = 0
		println("list ${li}")
		let s = unsafe P[string][_at: raw.addr_of(a.name)]
		println("str ${s} ${s.len()}")
		let n = unsafe P[int][_at: raw.addr_of(a.id)]
		*n += 1
		*n = *n * 2
		println("int ${n} ${*n}")
		let gen = id_of(n)
		*gen = 3
		println("gen ${n}")
	}
	println("end ${a.name} ${a.pos} ${a.items} ${a.id} ${b.id}")
}
`
	want := "fields a 1 3 10\n" +
		"after a! Pos[x: 100, y: 2] [50, 2, 3, 4] 3 19\n" +
		"next b [7, 8] 99\n" +
		"chain b 6 101 2\n" +
		"chain bump 100\n" +
		"eq true false\n" +
		"read 102 Pos[x: 100, y: 2] Pos[x: 100, y: 2]\n" +
		"moved 110 Pos[x: 110, y: 2]\n" +
		"star Pos[x: 0, y: 1] Pos[x: 7, y: 1]\n" +
		"50 2 3 4 list 4 3 63 [51, 3, 4, 5] 51 [3, 4]\n" +
		"list [51, 3, 0, 5]\n" +
		"str a! 2\n" +
		"int 32 32\n" +
		"gen 3\n" +
		"end a! Pos[x: 7, y: 1] [51, 3, 0, 5] 3 100\n"
	if out := runInlineStrict(t, "pointer_type", src, false); out != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out, want)
	}
}

// A pointer that owns its value: one made in an expression must live as long as what is read
// through it, and run its destructor once.
func TestOwningPointerTemporaries(t *testing.T) {
	t.Parallel()
	const src = `import "std/raw"

@unsafe_guarantee(Pointer)
define Box[T] struct [_at: raw.Ptr[T]]
bind Box[T].of = fn(value: own T) Box[T]: {
	let at = unsafe raw.alloc[T](1)
	unsafe at.write(own value)
	Box[T][_at: at]
}
bind Box[T].target = fn(self) raw.Ptr[T]: { println("at"); self._at }
bind Box[T].drop = fn(&self): {
	println("drop box")
	let _ = unsafe self._at.read()
	unsafe raw.free(self._at)
}
define Item struct [name: string, parts: [string], kind: Kind]
define Kind enum [ none_, num: int, text: string ]
bind Item.drop = fn(&self): { println("drop item ${self.name}") }
bind Item.shout = fn(self) string: self.name + "!"
bind make = fn(n: string) Box[Item]: Box.of(Item[name: n.copy(), parts: ["p" + n, "q" + n], kind: Kind.text("k" + n)])
bind len_of = fn(i: Item) int: i.name.len()
bind rename = fn(i: &Item, n: string): { i.name = n.copy() }
define Holder struct [it?: ?Box[Item], all: [Box[Item]]]

bind main = fn(): {
	println("field ${make("a").name}")
	println("call ${make("b").shout()}")
	println("arg ${len_of(make("ccc"))}")
	for(p in make("d").parts): println(p)
	for(p in make("e").parts[0..1]): println(p)
	match(make("f").kind):
		when text(s): println("text $s")
		default: println("other")
	let b = make("g")
	rename(&b, "gg")
	b.parts.push("x")
	match(b.kind):
		when text(&s): s.push("?")
		default: {}
	println("${b.name} ${b.parts}")
	let h = Holder[it?: make("h"), all: [make("i"), make("j")]]
	println("${h.it?.name ?? "-"} ${h.it?.shout() ?? "-"} ${h.all[1].name}")
	h.all[0].name.push("i")
	h.it?.name.push("h")
	for(x in h.all): println(x.name)
	for(&x in h.all): x.name.push("z")
	if(&h.it? as &x): x.name.push("y")
	println("${h.it?.name ?? "-"} ${h.all[0].shout()}")
	let c = cl(): b.name.len()
	println("${c()}")
	temps()
}

define Wrap struct [inner: Box[Item], maybe?: ?Item]
bind wrap = fn(n: string) Box[Wrap]: Box.of(Wrap[inner: make("in" + n), maybe?: Item[name: "my" + n, parts: [], kind: Kind.none_]])
bind temps = fn(): {
	if(wrap("1").maybe? as m): println("maybe ${m.name}")
	if(&wrap("2").maybe? as &m): {
		m.name.push("+")
		println("maybe ${m.name}")
	}
	for(p in wrap("3").inner.parts): println("nested $p")
	for(i, p in wrap("4").inner.parts): { println("nested $i $p") }
	println("chain ${wrap("5").maybe?.name ?? "-"}")
	let n = match(wrap("6").inner.kind):
		when text(s): s.copy()
		default: "none"
	println(n)
}
`
	want := "at\n" +
		"field a\n" +
		"drop box\n" +
		"drop item a\n" +
		"at\n" +
		"call b!\n" +
		"drop box\n" +
		"drop item b\n" +
		"at\n" +
		"arg 3\n" +
		"drop box\n" +
		"drop item ccc\n" +
		"at\n" +
		"pd\n" +
		"qd\n" +
		"drop box\n" +
		"drop item d\n" +
		"at\n" +
		"pe\n" +
		"drop box\n" +
		"drop item e\n" +
		"at\n" +
		"text kf\n" +
		"drop box\n" +
		"drop item f\n" +
		"at\n" +
		"at\n" +
		"at\n" +
		"at\n" +
		"at\n" +
		"gg [pg, qg, x]\n" +
		"at\n" +
		"at\n" +
		"at\n" +
		"h h! j\n" +
		"at\n" +
		"at\n" +
		"at\n" +
		"ii\n" +
		"at\n" +
		"j\n" +
		"at\n" +
		"at\n" +
		"at\n" +
		"at\n" +
		"at\n" +
		"hhy iiz!\n" +
		"at\n" +
		"2\n" +
		"at\n" +
		"maybe my1\n" +
		"drop box\n" +
		"drop item my1\n" +
		"drop box\n" +
		"drop item in1\n" +
		"at\n" +
		"maybe my2+\n" +
		"drop box\n" +
		"drop item my2+\n" +
		"drop box\n" +
		"drop item in2\n" +
		"at\n" +
		"at\n" +
		"nested pin3\n" +
		"nested qin3\n" +
		"drop box\n" +
		"drop item my3\n" +
		"drop box\n" +
		"drop item in3\n" +
		"at\n" +
		"at\n" +
		"nested 0 pin4\n" +
		"nested 1 qin4\n" +
		"drop box\n" +
		"drop item my4\n" +
		"drop box\n" +
		"drop item in4\n" +
		"at\n" +
		"drop box\n" +
		"drop item my5\n" +
		"drop box\n" +
		"drop item in5\n" +
		"chain my5\n" +
		"at\n" +
		"at\n" +
		"drop box\n" +
		"drop item my6\n" +
		"drop box\n" +
		"drop item in6\n" +
		"kin6\n" +
		"drop box\n" +
		"drop item gg\n" +
		"drop box\n" +
		"drop item jz\n" +
		"drop box\n" +
		"drop item iiz\n" +
		"drop box\n" +
		"drop item hhy\n"
	if out := runInlineStrict(t, "owning_pointer", src, false); out != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out, want)
	}
}
