package sema_test

import "testing"

// While a field is read through a reference, nothing may change that field on any value of the type
// through a reference, because two references may point at the same value (§7.4).
func TestFieldRule(t *testing.T) {
	const decls = `
define Item struct [ name: string, n: int, ]
define Pos struct [ x: int, label: string, ]
define E enum [ s: string, i: int, ]
define Node struct [
	name: string, depth: int, pos: Pos, e: E,
	kids: [ref[Node]], items: [string], things: [Item],
	note?: ?string, parent?: ?ref[Node],
]
define Box[T] struct [ items: [T], ]
define Hooks struct [ on: [cl()], ]
define Cleaner struct [ n: ref[Node], ]
define Visitor interface [ visit: fn(&self), ]
define Wiper struct [ n: ref[Node], ]
define Counter struct [ n: int, ]

bind node = fn(a: pin &Arena) scoped ref[Node]: a.alloc(Node[
	name: "n", depth: 0, pos: Pos[x: 1, label: "l"], e: E.s("x"),
	kids: [], items: ["a", "b"], things: [], note?: "n", parent?: none,
])
bind Cleaner.drop = fn(&self): self.n.items.clear()
bind Wiper.visit = fn(&self): self.n.items.clear()
bind Counter.visit = fn(&self): { self.n += 1 }

bind wipe = fn(n: ref[Node]): { let q = n; q.items.clear() }
bind wipe_deep = fn(n: ref[Node]): wipe(n)
bind Node.clear_items = fn(&self) int: { self.items.clear(); 1 }
bind Node.set_depths = fn(self) void: for(k in self.kids): { let c = k; c.depth = self.depth + 1; c.set_depths() }
bind Node.deepen = fn(&self, d: int) void: { self.depth = d; for(k in self.kids): { let c = k; c.deepen(d + 1) } }
bind Node.visit = fn(self, f: cl(ref[Node])) void: for(k in self.kids): { f(k); k.visit(f) }
bind Node.each_item = fn(self, f: cl(string)): for(x in self.items): f(x)
bind Node.rename_parent = fn(&self, to: string): { if(self.parent? as p): { let q = p; q.name = to.copy() }; println(to) }
bind Node.merge = fn(&self, from: Node): for(k in from.kids): self.kids.push(k)
bind Node.touch = fn(&self, s: string): { self.depth = s.len() }
bind first = fn(xs: [string], n: int): println(xs[0] + n.to_string())
bind show_and_wipe = fn(xs: [string], n: ref[Node]): { let q = n; q.items.clear(); println(xs[0]) }
bind two = fn(a: &string, b: &string): { a += b; b += a }
bind join = fn(n: ref[Node], out: &string): for(s in n.items): out += s
bind set_name = fn(n: ref[Node], to: string): { let q = n; q.name = to.copy(); println(to) }
bind visit_items = fn(v: &Visitor, n: ref[Node]): for(x in n.items): { v.visit(); println(x) }
bind twice = fn(f: cl()): { f(); f() }
`
	const pre = `let a = Arena.new(); let l = node(&a); let m = l; `
	const same = "may be the same value"
	for _, c := range []struct{ name, body, want string }{
		// The programs of LOW-715.
		{"loop", `for(x in l.items): { m.items.clear(); println(x) }`, same},
		{"match", `match(l.e): when s(t): { m.e = E.i(5); println(t) } default i(n): println(n)`, same},
		{"if as", `if(l.note? as n): { m.note? = none; println(n) }`, same},
		{"slice argument", `show_and_wipe(l.items[0..2], m)`, same},
		{"argument", `l.rename_parent(m.name)`, same},
		{"two mutable arguments", `two(&l.name, &m.name)`, same},

		// Another field, and reading, are fine.
		{"other field", `for(x in l.items): { m.depth = 1; m.kids.push(l); println(x) }`, ""},
		{"only reading", `for(x in l.items): println(m.items.len() + x.len())`, ""},
		{"push", `for(x in l.items): m.items.push(x.copy())`, same},
		{"element", `for(x in l.items): { m.items[0] = "z"; println(x) }`, same},
		{"in a function", `for(x in l.items): { wipe(m); println(x) }`, same},
		{"in a deeper function", `for(x in l.items): { wipe_deep(m); println(x) }`, same},
		{"other field in a function", `for(k in l.kids): { m.deepen(3); println(k.name) }`, ""},

		// Whole values.
		{"value in a field", `for(p in l.things): { m.things[0].name = "z"; println(p.name) }`, same},
		{"nested field", `if(l.note? as n): { m.pos.label = "z"; println(n) }`, ""},
		{"what a field refers to", `for(k in l.kids): { let c = k; c.name = "z"; m.name = "y" }`, ""},

		// Arguments.
		{"field it doesn't change", `l.touch(m.name)`, ""},
		{"evaluated in order", `first(l.items, m.clear_items())`, same},
		{"evaluated before", `println(m.clear_items()); first(l.items, 1)`, ""},
		{"number", `println(l.depth + m.clear_items())`, ""},
		{"operands", `println(l.name + (if(true): { m.name = "z"; "q" } else: ""))`, same},
		{"string", `println("${l.name} ${{ m.name = "z"; "q" }}")`, same},
		{"value it copies", `l.kids.push(m); set_name(l, "x" + "y"); let s = "loc"; set_name(l, s)`, ""},
		{"its own field", `set_name(l, m.name)`, same},
		{"through a buffer", `let out = ""; join(l, &out); println(out)`, ""},
		{"through its own buffer", `join(l, &m.items[0])`, same},

		// Calls the compiler can't see through.
		{"known closure", `let f = cl(): { let q = m; q.items.clear() }; for(x in l.items): { f(); println(x) }`, same},
		{"harmless closure", `let f = cl(): { let q = m; q.depth = 1 }; for(x in l.items): { f(); println(x) }`, ""},
		{"closure during a method", `l.each_item(cl(x: string): { let q = m; q.items.clear(); println(x) })`, same},
		{"harmless closure during a method", `l.visit(cl(k: ref[Node]): { let q = k; q.depth = 3; q.name = "z" })`, ""},
		{"passed on", `for(x in l.items): { twice(cl(): { let q = m; q.items.clear() }); println(x) }`, same},
		{"stored closures", `let h = a.alloc(Hooks[on: []]); let g = h; h.on.push(cl(): { let q = g; q.on.clear() }); for(f in h.on): f()`, same},
		{"interface", `let v = Wiper[n: m]; visit_items(&v, l)`, same},
		{"destructor", `for(x in l.items): { { let g = Cleaner[n: m] }; println(x) }`, same},

		// Ways around it, and everyday code.
		{"by index", `for(i in 0..l.kids.len()): { let k = l.kids[i]; m.kids.push(k) }`, ""},
		{"copy first", `for(x in l.items.copy()): m.items.push(x.copy())`, ""},
		{"tree walk", `l.set_depths(); l.deepen(0)`, ""},
		{"own list", `let mine: [string] = []; for(x in l.items): mine.push(x.copy()); for(x in mine): l.items.push(x.copy())`, ""},
		{"index", `println(l.items[m.clear_items()])`, ""},
		{"generic instances", `let p = a.alloc(Box[int][items: [1]]); let q = a.alloc(Box[string][items: ["a"]]); for(x in q.items): { p.items.push(1); println(x) }`, ""},
		{"same generic instance", `let p = a.alloc(Box[string][items: ["b"]]); let q = a.alloc(Box[string][items: ["a"]]); for(x in q.items): { p.items.push("c"); println(x) }`, same},
	} {
		runPropCase(t, c.name, decls, pre+c.body, c.want)
	}

	// A parameter may be what a reference points at.
	for _, c := range []struct{ name, fn, want string }{
		{"self", `bind Node.add_all = fn(&self, other: ref[Node]): for(k in other.kids): self.kids.push(k)`, same},
		{"self is read", `bind Node.f = fn(self, o: ref[Node]): for(x in self.items): { wipe(o); println(x) }`, same},
		{"used after the change", `bind Node.f = fn(self, o: ref[Node]): { let q = o; q.name = "z"; println(self.name) }`, "is used afterwards"},
		{"used in a loop", `bind Node.f = fn(self, o: ref[Node]): for(i in 0..2): { println(self.name); set_name(o, "z") }`, "is used afterwards"},
		{"used before the change", `bind Node.f = fn(self, o: ref[Node]): { println(self.name); set_name(o, "z") }`, ""},
		{"two parameters", `bind f = fn(a: &[string], b: [string]): for(x in b): a.push(x.copy())`, ""},
		{"recursive", `bind f = fn(n: ref[Node]) void: { for(k in n.kids): f(k); let q = n; q.items.clear() }`, ""},
		{"recursive change", `bind f = fn(n: ref[Node]) void: { for(k in n.kids): f(k); let q = n; q.kids.clear() }`, same},
	} {
		runPropCase(t, "param: "+c.name, decls+c.fn+"\n", pre+`println(l.name)`, c.want)
	}
}
