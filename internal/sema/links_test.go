package sema_test

import "testing"

const linkDecls = `
define L struct [ name: string, next?: ?Ref[L], kids: [Ref[L]], ]
define P struct [ name: string, n: int, ]
define Holder struct [ at: Ref[L], ]
define Visitor interface [ visit: fn(&self, n: Ref[L]), ]
define Linker struct [ to: Ref[L], ]
define Kin struct [ of: Ref[L], n: int, ]
define Host struct [ v: Visitor, ]
define E enum [ one: Ref[L], two: string, ]
define G struct [ a: Arena, ]
define Printer struct [ n: int, ]

bind node = fn(a: Arena, name: string) scoped(a) Ref[L]: a.alloc(L[name: name.copy(), next?: none, kids: []])
bind before = fn(a: Arena, next: Ref[L]) scoped(a) Ref[L]: a.alloc(L[name: "n", next?: next, kids: []])

bind back = fn(n: Ref[L], me: Ref[L]): { if(n.next? as x): { x.next? = me } }
bind back_deep = fn(n: Ref[L], me: Ref[L]): back(n, me)
bind L.back = fn(self, me: Ref[L]): { if(self.next? as x): { x.next? = me } }
bind last = fn(n: Ref[L]) Ref[L]: { let l = n; for(i in 0..99): { let t? = l.next?; if(t? as x): { l = x } }; l }
bind set[T] = fn(to: &T, v: own T): { to = v }
bind link = fn(to: &L, v: Ref[L]): { to.next? = v }
bind add_child = fn(p: Ref[L], c: Ref[L]): p.kids.push(c)
bind length = fn(n: Ref[L]) int: { let c = 1; let l = n; for(i in 0..99): { let t? = l.next?; if(t? as x): { l = x; c += 1 } }; c }
bind L.walk = fn(self, f: cl(Ref[L])) void: for(k in self.kids): { f(k); k.walk(f) }
bind with_next = fn(n: Ref[L], f: cl(Ref[L])): { if(n.next? as x): f(x) }
bind Linker.visit = fn(&self, n: Ref[L]): { let m = n; m.next? = self.to }
bind Printer.visit = fn(&self, n: Ref[L]): { self.n += 1; println(n.name) }
bind visit_next = fn(v: &Visitor, n: Ref[L]): { if(n.next? as x): v.visit(x) }
bind kin = fn(a: Arena, of: Ref[L]) scoped(a) Ref[Kin]: a.alloc(Kin[of: of, n: 1])
bind next_with = fn(f: fn(Ref[L], Ref[L]), n: Ref[L], m: Ref[L]): { if(n.next? as x): f(x, m) }
bind Host.run = fn(&self, n: Ref[L]): { if(n.next? as x): self.v.visit(x) }
bind two = fn(n: Ref[L]) +[?Ref[L], int]: +[n.next?, 1]
bind G.node = fn(self, x: Ref[L]) scoped Ref[L]: before(self.a, x)
bind sneaky = fn(x: Ref[L], y: Ref[L]): unsafe { let z = x; if(z.next? as w): { let u = w; u.next? = y } }
bind rename = fn(n: Ref[L], to: string): { let m = n; m.name = to.copy() }
`

// A reference may only be stored behind a value that what it refers to outlives, also when the value was
// itself found through a reference (§7.6).
func TestLinks(t *testing.T) {
	const longer = "which lives longer"
	const pre = `let a = Arena.new(); let q = node(a, "outer"); { let b = Arena.new(); let n = before(b, q); let m = node(b, "inner"); `
	for _, c := range []struct{ name, body, want string }{
		{"direct", `if(n.next? as x): { x.next? = m }`, longer},
		{"the node itself", `if(n.next? as x): { x.next? = n }`, longer},
		{"through a variable", `if(n.next? as x): { let y = x; y.next? = m }`, longer},
		{"later store", `let c = node(b, "c"); if(c.next? as x): { x.next? = m }; c.next? = q`, longer},
		{"list", `let xs = [q, m]; xs[0].next? = m`, longer},
		{"list in a loop", `let xs = [q, m]; for(x in xs): { let y = x; y.next? = m }`, longer},
		{"list by push", `let xs: [Ref[L]] = []; xs.push(m); xs.push(q); for(x in xs): { let y = x; y.next? = m }`, longer},
		{"list behind", `if(n.next? as x): x.kids.push(m)`, longer},
		{"kids", `m.kids.push(q); m.kids[0].next? = m`, longer},
		{"kids, nested", `m.kids.push(n); if(m.kids[0].next? as x): { x.next? = m }`, longer},
		{"map", `let xs: #[string: Ref[L]] = #[]; xs["a"] = q; xs["b"] = m; if(xs.get("a") as x): { let y = x; y.next? = m }`, longer},
		{"tuple", `let p = +[q, m]; let r = p.0; r.next? = m`, longer},
		{"struct", `let h = Holder[at: m]; h.at = q; h.at.next? = m`, longer},
		{"arena in between", `let h = b.alloc(Holder[at: q]); h.at.next? = m`, longer},
		{"function", `back(n, m)`, longer},
		{"function, twice", `back_deep(n, m)`, longer},
		{"method", `n.back(m)`, longer},
		{"result", `let l = last(n); l.next? = m`, longer},
		{"result, directly", `last(n).next? = m`, longer},
		{"generic", `if(&n.next? as x): x.kids.push(m)`, longer},
		{"& parameter", `n.kids.push(q); link(&n.kids[0], m)`, longer},
		{"generic function", `n.kids.push(q); set(&n.kids[0].kids, [m])`, longer},
		{"closure", `let f = cl(): { if(n.next? as x): { x.next? = m } }; f()`, longer},
		{"closure argument", `with_next(n, cl(x: Ref[L]): { let y = x; y.next? = m })`, longer},
		{"closure parameter", `let f = cl(x: Ref[L], y: Ref[L]): { let z = x; z.next? = y }; if(n.next? as x): f(x, m)`, longer},
		{"recursive closure argument", `m.kids.push(n); n.kids.push(q); m.walk(cl(x: Ref[L]): { let y = x; y.next? = m })`, longer},
		{"interface", `let v = Linker[to: m]; visit_next(&v, n)`, longer},
		{"loop", `let l = n; for(i in 0..9): { let t? = l.next?; if(t? as x): { l = x } }; l.next? = m`, longer},

		{"result, used at once", `kin(b, q).of.kids.push(m)`, longer},
		{"result, by variable", `let y = kin(b, q).of; y.kids.push(m)`, longer},
		{"function value", `let f = add_child; if(n.next? as x): f(x, m)`, longer},
		{"function value, passed on", `next_with(add_child, n, m)`, longer},
		{"interface in a field", `let h = Host[v: Linker[to: m]]; h.run(n)`, longer},
		{"closures in a list", `let hs: [cl(Ref[L])] = []; hs.push(cl(x: Ref[L]): { let y = x; y.next? = m }); for(h in hs): h(q)`, longer},
		{"loop value", `let ys = for(i in 0..2): n.next? ?? n; ys[1].kids = [m]`, longer},
		{"block value", `let y = { let z? = n.next?; z? ?? n }; y.kids = [m]`, longer},
		{"if value", `let y = if(m.kids.len() == 0): (n.next? ?? n) else: m; y.next? = m`, longer},
		{"enum", `let e = E.one(m); if(n.next? as x): { e = E.one(x) }; match(e): when one(x): { let y = x; y.next? = m } default two(s): {}`, longer},
		{"set", `let xs = #[m]; if(n.next? as x): xs.insert(x); for(x in xs): { let y = x; y.next? = m }`, longer},
		{"unpacked tuple", `let x?, i = unpack two(n); if(x? as y): { let z = y; z.next? = m }; println(i)`, longer},
		{"a wrapped arena", `let g = G[a: Arena.new()]; let r = g.node(q); if(r.next? as x): x.kids.push(r)`, longer},
		{"function with unsafe", `sneaky(n, m)`, longer},

		{"a wrapped arena, inwards", `let g = G[a: Arena.new()]; let r = g.node(q); r.kids.push(q); r.kids.push(r); r.kids.push(m)`, ""},
		{"three arenas", `let c = Arena.new(); let t = before(c, m); m.kids.push(q); t.kids.push(m.kids[0]); t.kids[0].kids.push(q)`, ""},
		{"three arenas, outwards", `let c = Arena.new(); let t = before(c, m); m.kids.push(q); t.kids.push(m.kids[0]); t.kids[0].kids.push(t)`, longer},
		{"inner to outer", `m.next? = q; n.next? = q; m.kids.push(q)`, ""},
		{"inner to inner", `m.next? = n; n.next? = m; add_child(m, n); add_child(n, m)`, ""},
		{"inner to inner by list", `let xs = [m, n]; xs[0].next? = m`, ""},
		{"reading", `println("${length(n)} ${last(n).name}"); n.walk(cl(x: Ref[L]): println(x.name))`, ""},
		{"plain change behind", `if(n.next? as x): { let y = x; y.name = "z"; rename(x, "w") }`, ""},
		{"outer behind outer", `if(n.next? as x): { x.next? = q; x.kids.push(x) }`, ""},
		{"interface that prints", `let v = Printer[n: 0]; if(n.next? as x): v.visit(x)`, ""},
		{"closure that prints", `with_next(n, cl(x: Ref[L]): println(x.name + m.name))`, ""},
		{"result at the outer level", `let l = last(q); l.next? = q`, ""},
	} {
		runPropCase(t, c.name, linkDecls, pre+c.body+" }", c.want)
	}

	for _, c := range []struct{ name, body, want string }{
		{"one arena", `let a = Arena.new(); let p = node(a, "p"); let q = before(a, p); if(q.next? as x): { x.next? = q }; back(q, p); last(p).next? = q`, ""},
		{"loop with an arena each time", `let a = Arena.new(); let q = node(a, "q"); for(i in 0..3): { let b = Arena.new(); let n = before(b, q); println(n.name) }`, ""},
		{"loop that keeps something", `let a = Arena.new(); let q = node(a, "q"); for(i in 0..3): { let b = Arena.new(); let n = before(b, q); back(n, n) }`, longer},
		{"parallel arenas", `let a = Arena.new(); let b = Arena.new(); let p = node(a, "p"); let q = before(b, p); if(q.next? as x): { x.next? = q }`, ""},
	} {
		runPropCase(t, "blocks: "+c.name, linkDecls, c.body, c.want)
	}

	// What a function is given comes from outside it.
	const local = `let b = Arena.new(); let n = before(b, q); `
	for _, c := range []struct{ name, body, want string }{
		{"direct", local + `if(n.next? as x): x.kids.push(n)`, longer},
		{"function", local + `back(n, n)`, longer},
		{"behind the argument", local + `if(q.next? as x): x.kids.push(n)`, "cannot escape"},
		{"inwards", local + `n.kids.push(q); n.kids.push(n); if(q.next? as x): n.kids.push(x)`, ""},
	} {
		runPropCase(t, "parameter: "+c.name, linkDecls+"bind f = fn(q: Ref[L]): { "+c.body+" }\n", `println("")`, c.want)
	}
}

// Destroying a value may follow its references, so what they refer to has to be destroyed after it.
func TestLinksInDrop(t *testing.T) {
	const decls = linkDecls + `
define D struct [ name: string, next?: ?Ref[D], ]
define Plain struct [ name: string, next?: ?Ref[Plain], ]
define Hold struct [ at: Ref[P], ]
define Outer struct [ g: Hold, ]
define Defer struct [ f: cl(), ]
bind Defer.drop = fn(&self): self.f()
bind D.drop = fn(&self): { if(self.next? as n): println(n.name) }
bind Plain.drop = fn(&self): println(self.name)
bind Hold.drop = fn(&self): { self.at.n -= 1 }
bind d = fn(a: Arena, next?: ?Ref[D]) scoped(a) Ref[D]: a.alloc(D[name: "d", next?: next?])
bind p = fn(a: Arena) scoped(a) Ref[P]: a.alloc(P[name: "p", n: 0])
define Named struct [ r: Ref[P], ]
bind Named.to_string = fn(self) string: self.r.name.copy()
define Shows struct [ w: Named, ]
bind Shows.drop = fn(&self): println("${self.w}")
define Makes struct [ r: Ref[P], ]
bind Makes.drop = fn(&self): { let _ = Hold[at: self.r] }
define Keeps struct [ r: Ref[P], ]
bind Keeps.drop = fn(&self): { let hs = [Hold[at: self.r]]; println(hs.len()) }
define Defaults struct [ n: int, h: Defer = Defer[f: cl(): println("")], ]
define Fills struct [ r: Ref[P], ]
bind Fills.drop = fn(&self): { let _ = Defaults[n: 1] }
`
	const drop = "follows its references when it is destroyed"
	for _, c := range []struct{ name, body, want string }{
		{"same arena", `let a = Arena.new(); let x = d(a, none); let y = d(a, x)`, drop},
		{"itself", `let a = Arena.new(); let x = d(a, none); x.next? = x`, drop},
		{"later arena", `let a = Arena.new(); let b = Arena.new(); let x = d(a, none); let y = d(b, none); x.next? = y`, drop},
		{"earlier arena", `let a = Arena.new(); let b = Arena.new(); let x = d(a, none); let y = d(b, x)`, ""},
		{"inner arena", `let a = Arena.new(); let x = d(a, none); { let b = Arena.new(); let y = d(b, x) }`, ""},
		{"drop without references", `let a = Arena.new(); let x = a.alloc(Plain[name: "x", next?: none]); let y = a.alloc(Plain[name: "y", next?: x])`, ""},
		{"guard after", `let a = Arena.new(); let x = p(a); let g = Hold[at: x]; println(x.name)`, ""},
		{"guard in the arena", `let a = Arena.new(); let x = p(a); let g = a.alloc(Hold[at: x])`, drop},
		{"guard in a struct in the arena", `let a = Arena.new(); let x = p(a); let g = a.alloc(Outer[g: Hold[at: x]])`, drop},
		{"list of guards", `let a = Arena.new(); let x = p(a); let gs = [Hold[at: x], Hold[at: x]]`, ""},
		{"list declared before", `let gs: [Hold] = []; let a = Arena.new(); let x = p(a); gs.push(Hold[at: x])`, drop},
		{"optional declared before", `let g?: ?Hold = none; let a = Arena.new(); let x = p(a); g? = Hold[at: x]`, drop},
		{"closure declared before", `let g = Defer[f: cl(): println("")]; let a = Arena.new(); let x = p(a); g.f = cl(): println(x.name)`, drop},
		{"interpolation", `let g?: ?Shows = none; let a = Arena.new(); g? = Shows[w: Named[r: p(a)]]`, drop},
		{"interpolation after", `let a = Arena.new(); let g = Shows[w: Named[r: p(a)]]`, ""},
		{"value that the drop destroys", `let g?: ?Makes = none; let a = Arena.new(); g? = Makes[r: p(a)]`, drop},
		{"variable that the drop destroys", `let g?: ?Keeps = none; let a = Arena.new(); g? = Keeps[r: p(a)]`, drop},
		{"default that the drop destroys", `let g?: ?Fills = none; let a = Arena.new(); g? = Fills[r: p(a)]`, drop},
		{"closure", `let a = Arena.new(); let x = p(a); let g = Defer[f: cl(): println(x.name)]`, ""},
		{"arena in a loop", `let a = Arena.new(); let x = p(a); let gs = [Hold[at: x]]; for(i in 0..2): { let b = Arena.new(); let h = Hold[at: p(b)]; println(h.at.name) }`, ""},
		{"list of references", `let a = Arena.new(); let x = p(a); let gs = a.alloc([x, x])`, ""},
	} {
		runPropCase(t, c.name, decls, c.body, c.want)
	}
}
