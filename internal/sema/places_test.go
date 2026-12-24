package sema_test

import "testing"

const placesDecls = `
@derive(Copyable)
define Item struct [ n: int, name: string, kids: [int], ]
bind Item.add = fn(&self, by: int): { self.n += by }
bind item = fn(n: string) Item: Item[n: 1, name: n.copy(), kids: [1]]
define Shelf struct [ items: [Item], n: int, ]
bind Shelf.must_at = fn(self, k: string) scoped Item: { for(i, it in self.items): { if(it.name == k): func <- self.items[i] }; panic(k) }
bind Shelf.must_ref = fn(&self, k: string) scoped Ref[Item]: { for(&it in self.items): { if(it.name == k): func <- &it }; panic(k) }
bind Shelf.grow = fn(&self) int: { self.items = []; 1 }
bind mk = fn() Shelf: Shelf[items: [item("a"), item("b")], n: 0]
bind two = fn(a: &Item, b: &Item): { a.n = b.n }
bind both = fn(a: &Item, b: Item): { a.n = b.n }
bind bump = fn(n: &int): { n += 1 }
bind exec = fn(f: scoped cl()): f()
`

// `x[k]` on a type with must_at and must_ref (section 9 of design/references.md): the same rules as for
// an element of a list.
func TestPlaces(t *testing.T) {
	for _, c := range []struct{ name, body, want string }{
		{"read", `println(s["a"].n); println("${s["a"].name} ${s["a"].kids}")`, ""},
		{"change", `s["a"].n = 2; s["a"].n += s["b"].n; s["a"].kids.push(3); s["a"].add(4)`, ""},
		{"replace", `s["a"] = item("c")`, ""},
		{"as a changed argument", `bump(&s["a"].n)`, ""},
		{"loop", `for(k in s["a"].kids): println(k); for(&k in s["a"].kids): k += 1`, ""},
		{"reference", `let r = &s["a"]; r.n = 2; println(r.name)`, ""},
		{"copy", `let c = s["a"].copy(); let n = s["a"].name.copy(); s["a"].n = c.n; println(n)`, ""},
		{"borrowed", `let scoped x = s["a"]; println(x.name)`, ""},
		{"right side first", `s["a"].n = s.grow()`, ""},
		{"of a temporary", `println(mk()["a"].name)`, ""},
		{"through a reference", `let a = Arena.new(); let r = a.alloc(mk()); r["a"].n = 2; let q = r; q["a"].kids.push(1); println(r["a"].n)`, ""},
		{"in a closure", `exec(cl(): { &s["a"].n = 3; (&s["a"].kids).push(2) })`, ""},
		{"nested", `let xs = [mk()]; xs[0]["a"].n = 2; println(xs[0]["a"].n)`, ""},
		{"unpack", `s["a"].n, s["b"].n = unpack +[1, 2]`, ""},

		{"moved", `let x = s["a"]; println(x.n)`, "cannot move"},
		{"part moved", `let x = s["a"].name; println(x)`, "cannot move"},
		{"read-only", `bind q = mk(); q["a"].n = 1`, `cannot mutate deeply immutable`},
		{"read-only parameter", `let g = fn(q: Shelf): { q["a"].n = 1 }; g(s)`, `cannot mutate read-only borrowed variable "q"`},
		{"change of a temporary", `mk()["a"].n = 3`, "cannot mutate temporary"},
		{"change in a loop over it", `for(k in s["a"].kids): s["b"].n = k`, `cannot mutate "s"`},
		{"two changed arguments", `two(&s["a"], &s["b"])`, `cannot borrow "s" mutably more than once`},
		{"changed and read argument", `both(&s["a"], s["b"])`, `cannot read or borrow "s"`},
		{"changed by an argument", `s["a"].add(s.grow())`, `cannot call`},
		{"while borrowed", `let scoped x = s["a"].name; s["b"].n = 3; println(x)`, `borrowed by "x"`},
		{"while referred to", `let r = &s["a"]; s["b"].n = 2; r.n = 3`, `borrowed by "r"`},
		{"in an unmarked closure", `exec(cl(): { s["a"].n = 3 })`, `"s"`},
		{"wrong key", `s[1].n = 3`, `string`},
		{"wrong value", `s["a"] = 3`, `Item`},
	} {
		runPropCase(t, c.name, placesDecls, `let s = mk(); `+c.body+"\n\tprintln(0)", c.want)
	}
}

func TestPlacesByField(t *testing.T) {
	const decls = placesDecls + `
define W struct [ shelf: Shelf, other: [int], ]
bind wipe = fn(w: Ref[W]): { w.shelf = mk() }
`
	for _, c := range []struct{ name, body, want string }{
		{"other field", `for(k in w.shelf["a"].kids): v.other.push(k)`, ""},
		{"changed value", `v.shelf["a"].n = { wipe(w); 3 }`, ""},
		{"loop", `for(k in w.shelf["a"].kids): wipe(v)`, "while this loop reads `W.shelf"},
		{"loop, one element", `for(k in w.shelf["a"].kids): v.shelf["a"].kids.push(k)`, "while this loop reads"},
		{"borrowed", `let scoped x = w.shelf["a"].name; wipe(v); println(x)`, `while "x" reads`},
		{"referred to", `let r = &w.shelf["a"]; wipe(v); println(r.name)`, "while the reference borrows"},
	} {
		runPropCase(t, c.name, decls, `let a = Arena.new(); let w = a.alloc(W[shelf: mk(), other: []]); let v = w; `+c.body+"\n\tprintln(0)", c.want)
	}
}

// What makes `x[k]` a place.
func TestPlacesMethods(t *testing.T) {
	const box = "define Box struct [ v: [int], ]\n"
	const at = "bind Box.must_at = fn(self, k: int) scoped int: self.v[k]\n"
	const ref = "bind Box.must_ref = fn(&self, k: int) scoped Ref[int]: &self.v[k]\n"
	for _, c := range []struct{ name, decls, body, want string }{
		{"both", box + at + ref, `b[0] = 2; b[0] += 1; let n = b[0]; println(n)`, ""},
		{"only must_at", box + at, `println(b[0])`, "Box"},
		{"insert keeps copying", box + at + ref + `
bind Box.len = fn(self) int: self.v.len()
bind Box.has = fn(self, key: int) bool: key < self.len()
bind Box.get = fn(self, key: int) ?int: self.v.get(key)
bind Box.must_get = fn(self, key: int) int: self.v[key] + 100
bind Box.insert = fn(&self, key: own int, v: own int): self.v.push(v)
`, `b[7] = 2; println(b[0])`, ""},
		{"must_at gives", box + "bind Box.must_at = fn(self, k: int) int: self.v[k]\n" + ref, `println(b[0])`, "must_at"},
		{"must_ref gives a copy", box + at + "bind Box.must_ref = fn(&self, k: int) int: self.v[k]\n", `b[0] = 2`, "must_ref"},
		{"must_ref only reads", box + at + "bind Box.must_ref = fn(self, k: int) scoped Ref[int]: unsafe raw.ref_at(raw.addr_of(self.v[k]))\n", `b[0] = 2`, "must_ref"},
		{"must_get lends", box + "bind Box.must_get = fn(self, k: int) scoped int: self.v[k]\n", `println(b[0])`, "`must_get` of Box lends"},
		{"must_get lends a resource", box + "define All struct [xs: [[int]]]\nbind All.must_get = fn(self, k: int) scoped [int]: self.xs[k]\n",
			`let all = All[xs: [[1]]]; println(all[0].len())`, "`must_get` of All lends"},
		{"must_get lends in an interface", box + "define Gets interface [must_get: fn(self, k: int) scoped [int]]\n" +
			"bind f = fn(g: Gets) int: g[0].len()\nbind h[T: Gets] = fn(g: T) int: g[0].len()\n", ``, "`must_get` of Gets lends"},
		{"called by name", box + "bind Box.must_get = fn(self, k: int) scoped int: self.v[k]\n", `println(b.must_get(0))`, ""},
		{"interface", box + at + ref + `
bind first = fn(p: PlaceIndexable[int, int]) int: p[0]
bind set = fn(p: &PlaceIndexable[int, int]): { p[0] = 7; p[0] += 1 }
`, `set(&b); println(first(b))`, ""},
	} {
		runPropCase(t, c.name, c.decls, `let b = Box[v: [1]]; `+c.body, c.want)
	}
}

// A value lent from behind a reference that its owner holds (LOW-783).
func TestLentFromBehindReference(t *testing.T) {
	const decls = `
define Item struct [ name: string, ]
define Own struct [ r: Ref[Item], n: int, ]
bind Own.name = fn(self) scoped string: self.r.name
bind either = fn(a: Own, b: Own, x: bool) scoped(a, b) string: if(x): a.r.name else: b.r.name
define Named interface [ name: fn(self) scoped string, ]
bind clear = fn(r: Ref[Item]): { r.name = "x" }
bind print = fn(s: string, f: cl()): { f(); println(s) }
`
	const before = `let a = Arena.new(); let i = a.alloc(Item[name: "a"]); let o = Own[r: i, n: 0]; let p = Own[r: a.alloc(Item[name: "b"]), n: 0]; `
	const want = "while \"s\" reads `Item`"
	for _, c := range []struct{ name, body, want string }{
		{"variable", `let scoped s = o.name(); clear(i); println(s)`, want},
		{"assigned", `let scoped s = o.name(); i.name = "y"; println(s)`, want},
		{"two owners", `let scoped s = either(p, o, true); clear(i); println(s)`, want},
		{"interface", `let n = Named(own o); let scoped s = n.name(); clear(i); println(s)`, want},
		{"loop", `for(c in o.name()): { clear(i); println("$c") }`, "while this loop reads `Item`"},
		{"argument", `print(o.name(), cl(): clear(i))`, "Item.name"},
		{"other field", `let scoped s = o.name(); o.n = 3; println(s)`, "it is borrowed by"},
		{"read again", `let scoped s = o.name(); println(i.name); println(s)`, ""},
		{"after", `{ let scoped s = o.name(); println(s) }; clear(i)`, ""},
	} {
		runPropCase(t, c.name, decls, before+c.body, c.want)
	}
}
