package sema_test

import "testing"

const takenRefDecls = `
define Pos struct [ x: int, y: int, label: string ]
define Item struct [ name: string, pos: Pos, subs: [string] ]
define Node struct [ name: string, items: [Item], one?: ?Item, up?: ?Ref[Node] ]
define Form enum [ circle: Item, empty ]
define Cell struct [ link?: ?Ref[Pos] ]
define Holder struct [ cells: [Cell], arena: Arena ]
bind pos = fn(n: int) Pos: Pos[x: n, y: n, label: "p$n"]
bind item = fn(n: int) Item: Item[name: "i$n", pos: pos(n), subs: ["s$n"]]
bind node = fn() Node: Node[name: "n", items: [item(1), item(2)], one?: item(3), up?: none]
bind holder = fn() Holder: Holder[cells: [Cell[link?: none]], arena: Arena.new()]
bind show = fn(p: Pos): println(p.label)
bind move = fn(p: &Pos): { p.x += 1 }
bind store = fn(out: &[Ref[Item]], r: Ref[Item]): out.push(r)
bind same = fn(r: Ref[Pos]) Ref[Pos]: r
bind clear = fn(n: Ref[Node]): n.items.clear()
bind exec = fn(f: scoped cl()): f()
`

// `&place` as a value is a reference that borrows the place until the block ends (§7.6). The numbers are
// the points of section 3.2 of design/references.md.
func TestTakenRefs(t *testing.T) {
	const until = " until the end of the block"
	for _, c := range []struct{ name, body, want string }{
		{"1 field", `let n = node(); let r = &n.items; r.push(item(4)); println(r.len())`, ""},
		{"1 whole variable", `let k = 1; let r = &k; *r = 2; *r += 1; println("${*r}")`, ""},
		{"1 temporary", `let r = &pos(1); r.x = 2`, "cannot take a reference to temporary rvalue"},
		{"1 bind", `bind p = pos(1); let r = &p; r.x = 2`, `cannot take a reference to deeply immutable`},
		{"1 map element", `let m = #["a": 1]; let r = &m["a"]; *r = 2`, "cannot take a reference to an element of"},
		{"1 string", `let s = "abc"; let r = &s[0]; println("$r")`, "a character of a string, which can't be changed in place"},
		{"1 loop variable", `let xs = [item(1)]; for(x in xs): { let r = &x; r.name = "z" }`, `cannot take a reference to read-only borrowed variable "x"`},
		{"1 unknown", `let r = &nothing; println(1)`, `undeclared identifier "nothing"`},

		{"2 changed", `let p = pos(1); let r = &p; p.x = 3; println(r.x)`, `cannot mutate "p" here: it is borrowed by "r"` + until},
		{"2 read", `let p = pos(1); let r = &p; println(p.x); println(r.x)`, `cannot use "p" here`},
		{"2 moved", `let p = pos(1); let r = &p; let q = own p; println(r.x + q.x)`, `borrowed by "r"`},
		{"2 part", `let n = node(); let r = &n.name; println(n.name); r.push("x")`, `"n.name" is borrowed by "r"`},
		{"2 inside", `let n = node(); let r = &n; let q = &n.name; q.push("${r.name}")`, `cannot take a reference to "n" here: it is borrowed by "r"`},
		{"2 without a name", `let p = pos(1); println(same(&p).x); println(p.x)`, ""},
		{"2 with a name", `let p = pos(1); let r = same(&p); println(p.x); println(r.x)`, `borrowed by a reference` + until},
		{"2 twice", `let p = pos(1); let xs = [&p, &p]; println(xs.len())`, `borrowed by a reference`},
		{"2 while it is read", `let n = node(); for(i in n.items): { let r = &n; r.items.clear(); println(i.name) }`, `cannot take a reference to "n" while it is borrowed`},
		{"2 other field", `let n = node(); let r = &n.name; let q = &n.items; r.push("x"); q.clear(); println(n.one?.name ?? "")`, ""},
		{"2 after the block", `let p = pos(1); { let r = &p; r.x = 4 }; println(p.x)`, ""},
		{"2 copies", `let p = pos(1); let r = &p; let q = r; q.x = 4; println(r.x)`, ""},

		{"3 leaves the block", `let r = { let p = pos(1); &p }; show(r)`, "cannot escape"},
		{"3 stored outside", `let out: [Ref[Pos]] = []; { let p = pos(1); out.push(&p) }; show(out[0])`, "cannot escape"},
		{"3 stored outside, longer source", `let p = pos(1); let out: [Ref[Pos]] = []; { out.push(&p) }; p.x = 1; show(out[0])`, "cannot escape"},
		{"3 stored through a reference", `let p = pos(1); let h = holder(); { let c = &h.cells[0]; c.link? = &p }; println(p.x)`, "only borrowed here"},
		{"3 stored in itself", `let n = node(); { let r = &n; r.up? = r }; let m = own n; println(m.up?.name ?? "")`, "only borrowed here"},
		{"3 stored in the block", `let p = pos(1); let h = holder(); let c = &h.cells[0]; c.link? = &p; println(c.link?.x ?? 0)`, ""},
		{"3 stored in the block, longer source", `let h = holder(); { let p = pos(1); let c = &h.cells[0]; c.link? = &p }; println(h.cells.len())`, "scoped to \"p\" in a value in \"h\", which lives longer"},
		{"3 in a list", `let p = pos(1); let q = pos(2); let xs = [&p, &q]; xs[0].x = 5; println(xs[1].x)`, ""},
		{"3 captured", `let p = pos(1); exec(cl(): { let r = &p; r.x = 2 }); println(p.x)`, ""},

		{"4 elements", `let xs = [item(1), item(2)]; let a = &xs[0]; let b = &xs[1]; a.name = b.name.copy()`, `"xs[..]" is borrowed by "a"`},
		{"4 list grows", `let xs = [item(1)]; let r = &xs[0]; xs.push(item(2)); println(r.name)`, `borrowed by "r"`},
		{"4 split", `let xs = [item(1), item(2)]; let l, r = unpack xs.split_at_mut(1); let a = &l[0]; let b = &r[0]; a.name = b.name.copy()`, ""},

		{"5 optional", `let n = node(); let r = &n.one?; println(1)`, "\"n.one?\" may be `none`"},
		{"5 checked", `let n = node(); if(&n.one? as &o): { let r = &o; r.name = "x" }`, ""},
		{"5 changed meanwhile", `let n = node(); if(&n.one? as &o): { let r = &o; n.one? = none; println(r.name) }`, `cannot use "n.one?" while "o" mutably borrows it`},
		{"5 enum", `let s = Form.circle(item(1)); match(s):
		when circle(&c): { let r = &c.name; r.push("x") }
		default: println(1)`, ""},

		{"as an argument", `let p = pos(1); println(same(&p).x)`, ""},
		{"as an argument for a value", `let p = pos(1); show(&p)`, "unexpected `&` on read-only parameter"},
		{"passed on as `&`", `let p = pos(1); let r = &p; move(&r); show(r)`, ""},
		{"optional parameter", `let p = pos(1); let r?: ?Ref[Pos] = &p; println(r?.x ?? 0)`, ""},
		{"in a task", `let p = pos(1); let r = &p; let s = thread.Scope.new(); s.spawn(cl(t: sync.CancelToken): { r.x = 5 })`, "Ref[Pos] is not Sendable"},
	} {
		runPropCase(t, c.name, `import "std/sync"
import "std/thread"
`+takenRefDecls, c.body, c.want)
	}
}

// A place reached through a reference: other references can lead to it, so the by-field rule decides.
func TestTakenRefsThroughReferences(t *testing.T) {
	const pre = `let a = Arena.new(); let n = a.alloc(node()); let m = n; `
	for _, c := range []struct{ name, decl, body, want string }{
		{"field", ``, `let r = &n.name; m.name = "x"; m.items.clear(); r.push("y"); println(n.name)`, ""},
		{"field leaves the block", ``, `let r = { let k = n; &k.name }; m.items.clear(); r.push("y")`, ""},
		{"field returned", `bind f = fn(n: Ref[Node]) Ref[string]: &n.name`, `let r = f(n); r.push("x"); println(m.name)`, ""},
		{"field after a reset", ``, `let r = &n.name; a.reset(); println(r.len())`, "cannot call `&self` method `reset` on \"a\""},
		{"returned field after a reset", `bind f = fn(n: Ref[Node]) Ref[string]: &n.name`, `let r = { f(n) }; a.reset(); println(r.len())`, "reset"},
		{"element", ``, `let r = &n.items[0]; r.name = "x"; m.items[0].name = "y"; m.items[0] = item(7); m.name = "z"; println(r.name)`, ""},
		{"element, list grows", ``, `let r = &n.items[0]; m.items.push(item(4)); println(r.name)`, "changes `Node.items` while the reference borrows `Node.items`"},
		{"element, list replaced", ``, `let r = &n.items[0]; m.items = []; println(r.name)`, "changes `Node.items`"},
		{"element, value replaced", ``, `let r = &n.items[0]; *m = node(); println(r.name)`, "changes `Node` while"},
		{"element, changed by a function", ``, `let r = &n.items[0]; clear(m); println(r.name)`, "this call changes `Node.items`"},
		{"element of an element", ``, `let r = &n.items[0].subs[0]; m.items[0].subs.push("x"); println("$r")`, "changes `Node.items.subs` while the reference borrows `Node.items.subs`"},
		{"element leaves the block", ``, `let r = { &n.items[0] }; m.items.clear(); println(r.name)`, "cannot escape"},
		{"element returned", `bind f = fn(n: Ref[Node]) Ref[Item]: &n.items[0]`, `println(f(n).name)`, "cannot escape"},
		{"element stored by a function", ``, `let out: [Ref[Item]] = []; { store(&out, &n.items[0]) }; m.items.clear(); println(out[0].name)`, "cannot escape"},
		{"element after the block", ``, `{ let r = &n.items[0]; r.name = "x" }; m.items.clear()`, ""},
		{"optional", ``, `if(&n.one? as &o): { let r = &o; r.name = "x"; m.name = "y"; r.pos.x = 1 }`, ""},
		{"optional emptied", ``, `if(&n.one? as &o): { let r = &o; m.one? = none; println(r.name) }`, "changes `Node.one?` while this `if` borrows"},
		{"loop", ``, `for(&i in n.items): { let r = &i; r.name = "x"; i.pos.x }`, `cannot use "i" here: it is borrowed by "r"`},
		{"loop, other reference", ``, `for(&i in n.items): { let r = &i.name; r.push("x"); m.name = "y" }`, ""},
		{"loop, list grows", ``, `for(&i in n.items): { let r = &i; m.items.push(item(5)); r.name = "x" }`, "changes `Node.items` while this loop borrows"},

		{"method", `bind Node.first = fn(&self) scoped Ref[Item]: &self.items[0]`, `let k = node(); let r = k.first(); r.name = "x"`, ""},
		{"method, source used", `bind Node.first = fn(&self) scoped Ref[Item]: &self.items[0]`, `let k = node(); let r = k.first(); k.items.clear(); println(r.name)`, "exclusively borrowed"},
		{"method, stored for longer", `bind Node.whole = fn(&self) scoped Ref[Node]: &self`, `let k = node(); let j = node(); { let r = &j; r.up? = k.whole() }; println(k.name)`, "only borrowed here"},
		{"method without scoped", `bind Node.first = fn(&self) Ref[Item]: &self.items[0]`, `println(1)`, "cannot escape"},
		{"function", `bind pick = fn(p: &Pos, q: &Pos, b: bool) scoped(p, q) Ref[Pos]: if(b): &p else: &q`, `let p = pos(1); let q = pos(2); let r = pick(&p, &q, true); r.x = 3`, ""},
		{"of what a method finds behind a reference", `define Up struct [ node: Ref[Node] ]
bind Up.first = fn(self) scoped Ref[Item]: &self.node.items[0]`, `println(1)`, "cannot escape"},

		{"stored in a part", `bind first = fn(h: Ref[Holder]) Ref[[Cell]]: &h.cells`,
			`let far = Arena.new(); { let near = Arena.new(); let h = far.alloc(holder()); first(h).push(Cell[link?: near.alloc(pos(1))]) }`, "cannot escape into something that lives longer"},
		{"stored in a part, taken from the whole", `bind first = fn(h: Ref[Holder]) Ref[[Cell]]: &h.cells`,
			`let out: [Ref[Pos]] = []; { let near = Arena.new(); let h = a.alloc(holder()); first(h).push(Cell[link?: near.alloc(pos(1))]); if(h.cells[1].link? as l): out.push(l) }`, "near"},
		{"what was made from it before", ``, `let h = holder(); let p = { h.arena.alloc(pos(1)) }; { let r = &h; r.arena.reset() }; show(p)`, `cannot take a reference to "h" here: "p" may still refer to something in it`},
	} {
		runPropCase(t, c.name, takenRefDecls+c.decl+"\n", pre+c.body, c.want)
	}
}

// A string's characters can't be changed in place (LOW-778).
func TestStringCharactersAreNotPlaces(t *testing.T) {
	const want = "a character of a string, which can't be changed in place"
	for _, c := range []struct{ name, body, want string }{
		{"assign", `let s = "abc"; s[0] = 65`, want},
		{"compound", `let s = "abc"; s[0] += 1`, want},
		{"argument", `let s = "abc"; up(&s[0])`, want},
		{"in a list", `let xs = ["abc"]; xs[0][1] = 65`, want},
		{"list of strings", `let xs = ["abc"]; xs[0] = "d"; println(xs[0])`, ""},
	} {
		runPropCase(t, c.name, "bind up = fn(b: &u8): { b -= 32 }\n", c.body, c.want)
	}
}
