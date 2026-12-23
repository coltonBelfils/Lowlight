package sema_test

import (
	"strings"
	"testing"
)

const refDecls = `
define L struct [v: int, next?: ?Ref[L], kids: [Ref[L]]]
bind mk = fn() L: L[v: 1, next?: none, kids: []]
bind L.set = fn(&self, m: Ref[L]): { self.next? = m }
bind L.set_next = fn(self, m: Ref[L]): { if(self.next? as n): { n.next? = m } }
bind set = fn(l: &L, m: Ref[L]): { l.next? = m }
bind link = fn(n: Ref[L], m: Ref[L]): { n.next? = m }
bind link_twice = fn(n: Ref[L], m: Ref[L]): link(n, m)
bind replace = fn(n: Ref[L], m: Ref[L]): { *n = L[v: 1, next?: m, kids: []] }
bind add = fn(n: Ref[L], m: Ref[L]): n.kids.push(m)
bind add_first = fn(xs: [Ref[L]], m: Ref[L]): xs[0].kids.push(m)
define H struct [n: Ref[L]]
bind H.link = fn(&self, m: Ref[L]): { self.n.next? = m }
bind H.link_read_only = fn(self, m: Ref[L]): { self.n.next? = m }
define Linker interface [link_read_only: fn(self, m: Ref[L])]
bind apply = fn(n: Ref[L], m: Ref[L], f: scoped cl(Ref[L], Ref[L])): f(n, m)
`

// A reference may be stored behind another one only if what it points at lives as long, however the
// store is made. Each store is tried with a reference from an inner arena, which must be rejected, and
// with one from the same arena.
func TestRefStoredBehindRef(t *testing.T) {
	for _, c := range []struct{ name, store string }{
		{"field", `n.next? = m`},
		{"list in a field", `n.kids.push(m)`},
		{"whole value", `*n = L[v: 1, next?: m, kids: []]`},
		{"method", `n.set(m)`},
		{"read-only method", `n.set_next(m)`},
		{"mutable parameter", `set(&n, m)`},
		{"parameter", `link(n, m)`},
		{"parameter passed on", `link_twice(n, m)`},
		{"whole value in a function", `replace(n, m)`},
		{"list in a function", `add(n, m)`},
		{"copy", `let q = n; q.next? = m`},
		{"copy in a function", `let q = n; link(q, m)`},
		{"next", `if(n.next? as q): { q.next? = m }`},
		{"next in a chain", `n.next?.set(m)`},
		{"loop", `for(k in n.kids): { k.next? = m }`},
		{"element", `n.kids[0].next? = m`},
		{"struct", `let h = H[n: n]; h.link(m)`},
		{"struct, read-only method", `let h = H[n: n]; h.link_read_only(m)`},
		{"struct field", `let h = H[n: n]; h.n.next? = m`},
		{"interface", `let h: Linker = H[n: n]; h.link_read_only(m)`},
		{"list", `let xs = [n]; xs[0].next? = m`},
		{"list in a parameter", `add_first([n], m)`},
		{"map", `let t = #[1: n]; if(t.get(1) as q): { q.next? = m }`},
		{"tuple", `let t = +[n, 1]; t.0.next? = m`},
		{"in place", `if(&n.next? as q): { q = m }`},
		{"mutex", `let c = sync.Mutex[Ref[L]].new(n); lock(&g in c): { g.next? = m }`},
		{"closure", `let f = cl(): { n.next? = m }; f()`},
		{"closure parameter", `let f = cl(q: Ref[L]): { n.next? = q }; f(m)`},
		{"closure argument", `apply(n, m, cl(x: Ref[L], y: Ref[L]): { x.next? = y })`},
		{"function value", `let f = link; f(n, m)`},
		{"if", `let q = if(n.v > 0): n else: n; q.next? = m`},
		{"block", `let q = { let z = n; z }; q.next? = m`},
	} {
		run := func(what, src string, ok bool) {
			t.Run(c.name+"/"+what, func(t *testing.T) {
				rep := checkSrc("import \"std/sync\"\n" + refDecls + src)
				if ok && rep.HasErrors() {
					t.Fatalf("unexpected errors:\n%s", rep.Format())
				}
				if out := rep.Format(); !ok && !strings.Contains(out, "cannot escape") && !strings.Contains(out, "cannot be passed along with") &&
					!strings.Contains(out, "holds a borrow") && !strings.Contains(out, "keeps a value") && !strings.Contains(out, "this can store something scoped to \"b\"") {
					t.Fatalf("expected an escape error, got:\n%s", out)
				}
			})
		}
		const outer = "bind main = fn(): { let a = Arena.new(); let n = a.alloc(mk()); { "
		run("local", outer+"let b = Arena.new(); let m = b.alloc(mk()); "+c.store+" }; println(n.v) }\n", false)
		run("local, same arena", outer+"let m = a.alloc(mk()); "+c.store+" }; println(n.v) }\n", true)
		run("parameter", "bind f = fn(n: Ref[L]): { let b = Arena.new(); let m = b.alloc(mk()); "+c.store+" }\nbind main = fn(): {}\n", false)
		run("both parameters", "bind f = fn(n: Ref[L], m: Ref[L]): { "+c.store+" }\nbind main = fn(): {}\n", true)
	}
}

const nodeDecls = `
define Node struct [name: string, parent?: ?Ref[Node], kids: [Ref[Node]]]
bind root = fn() Node: Node[name: "root", parent?: none, kids: []]
bind leaf = fn(name: string, up: Ref[Node]) Node: Node[name: name.copy(), parent?: up, kids: []]
bind Node.up = fn(self) ?Ref[Node]: self.parent?
bind same = fn(n: Ref[Node]) Ref[Node]: n
bind pair = fn(n: Ref[Node]) [Ref[Node]]: [n, n]
define Tree struct [arena: Arena]
bind Tree.add = fn(self, n: own Node) scoped Ref[Node]: self.arena.alloc(own n)
`

// A function passes on the references it is given without a word in its signature. The result is
// scoped to what the arguments were, and only a new borrow needs `scoped`.
func TestRefResults(t *testing.T) {
	const main = "bind main = fn(): { let a = Arena.new(); let r = a.alloc(root()); let l = a.alloc(leaf(\"l\", r)); "
	const escape = "cannot escape"
	for _, c := range []struct{ name, src, want string }{
		{"parameter", main + `same(l).name = "x" }`, ""},
		{"stored in the result", main + `println(leaf("k", l).up()?.name ?? "") }`, ""},
		{"does not lock its source", main + `if(l.up() as p): { l.name = "y"; l.kids.clear(); println(p.name) } }`, ""},
		{"list", main + `println(pair(l).len()) }`, ""},
		{"early return", "bind f = fn(n: Ref[Node]) Ref[Node]: { if(n.kids.len() > 0): func <- n.kids[0]; n }\n" + main + "println(f(l).name) }", ""},
		{"inferred result", "bind f = fn(n: Ref[Node]): n\n" + main + "println(f(l).name) }", ""},
		{"closures", main + `let f = fn(n: Ref[Node]) Ref[Node]: n; let g = cl() Ref[Node]: l; println(f(g()).name) }`, ""},
		{"new borrow", "bind f = fn(a: Arena, up: Ref[Node]) scoped(a) Ref[Node]: a.alloc(leaf(\"m\", up))\n" + main + "println(f(a, l).name) }", ""},
		{"method", "bind main = fn(): { let t = Tree[arena: Arena.new()]; let n = t.add(root()); println(t.add(leaf(\"k\", n)).name) }", ""},

		{"new borrow without scoped", "bind f = fn(a: Arena) Ref[Node]: a.alloc(root())\nbind main = fn(): {}", escape},
		{"method without scoped", "bind Tree.bad = fn(self) Ref[Node]: self.arena.alloc(root())\nbind main = fn(): {}", escape},
		{"local", "bind f = fn() Ref[Node]: { let a = Arena.new(); a.alloc(root()) }\nbind main = fn(): {}", escape},
		{"local passed on", "bind f = fn() Ref[Node]: { let a = Arena.new(); same(a.alloc(root())) }\nbind main = fn(): {}", escape},
		{"local in a list", "bind f = fn() [Ref[Node]]: { let a = Arena.new(); pair(a.alloc(root())) }\nbind main = fn(): {}", escape},
		{"local in a struct", "bind f = fn() Node: { let a = Arena.new(); leaf(\"x\", a.alloc(root())) }\nbind main = fn(): {}", escape},
		{"local returned early", "bind f = fn(n: Ref[Node]) Ref[Node]: { let a = Arena.new(); let m = a.alloc(root()); if(n.kids.len() > 0): func <- m; n }\nbind main = fn(): {}", escape},
		{"local, inferred result", "bind f = fn(): { let a = Arena.new(); a.alloc(root()) }\nbind main = fn(): println(f().name)", escape},
		{"local in a closure", "bind main = fn(): { let f = cl() Ref[Node]: { let a = Arena.new(); a.alloc(root()) }; println(f().name) }", escape},
		{"out of a block", "bind main = fn(): { let o?: ?Ref[Node] = none; { let a = Arena.new(); o? = same(a.alloc(root())) }; println(o?.name ?? \"\") }", escape},
		{"reset", "bind main = fn(): { let a = Arena.new(); let r = same(a.alloc(root())); a.reset(); println(r.name) }", "cannot call `&self` method `reset` on \"a\""},
		{"reset after a field", main + "let p? = l.up(); a.reset(); println(p?.name ?? \"\") }", "cannot call `&self` method `reset` on \"a\""},

		// LOW-743: a method that empties the arena while its values are in use.
		{"emptied by a method", "bind Tree.wipe = fn(&self): self.arena.reset()\nbind main = fn(): { let t = Tree[arena: Arena.new()]; let n = t.add(root()); t.wipe(); println(n.name) }", "cannot call `&self` method `wipe` on \"t\""},
		{"replaced by a method", "bind Tree.wipe = fn(&self): { self.arena = Arena.new() }\nbind main = fn(): { let t = Tree[arena: Arena.new()]; let n = t.add(root()); t.wipe(); println(n.name) }", "cannot call `&self` method `wipe` on \"t\""},
		{"emptied by a read-only method", "bind Tree.wipe = fn(self): self.arena.reset()\nbind main = fn(): {}", "cannot call `&self` method `reset`"},
		{"emptied in a nested field", "define Wood struct [ tree: Tree, ]\nbind Wood.wipe = fn(&self): self.tree.arena.reset()\nbind main = fn(): { let w = Wood[tree: Tree[arena: Arena.new()]]; let n = w.tree.add(root()); w.wipe(); println(n.name) }", "cannot call `&self` method `wipe` on \"w\""},
		{"emptied afterwards", "bind Tree.wipe = fn(&self): self.arena.reset()\nbind main = fn(): { let t = Tree[arena: Arena.new()]; { let n = t.add(root()); println(n.name) }; t.wipe(); println(t.add(root()).name) }", ""},

		// LOW-749: collections and cells of values that hold references.
		{"out through a list", "define N struct [kids: [Ref[Node]]]\nbind main = fn(): { let o = [N[kids: []]]; { let a = Arena.new(); o[0].kids.push(a.alloc(root())) }; println(o[0].kids[0].name) }", escape},
		{"out through a map", "define N struct [kids: [Ref[Node]]]\nbind main = fn(): { let o = #[\"a\": N[kids: []]]; { let a = Arena.new(); let m = a.alloc(root()); o.update(\"a\", cl(n: &N): n.kids.push(m)) }; println(o.len()) }", escape},
		{"out through a set", "bind main = fn(): { let s: #[Ref[Node]] = #[]; { let a = Arena.new(); s.insert(a.alloc(root())) }; println(s.len()) }", escape},
		{"out through a stack array", "bind main = fn(): { let a = Arena.new(); let xs: [1: Ref[Node]] = [a.alloc(root())]; { let b = Arena.new(); xs[0] = b.alloc(root()) }; println(xs[0].name) }", escape},
	} {
		t.Run(c.name, func(t *testing.T) {
			rep := checkSrc(nodeDecls + c.src + "\n")
			if c.want == "" && rep.HasErrors() || !strings.Contains(rep.Format(), c.want) {
				t.Fatalf("expected %q, got:\n%s", c.want, rep.Format())
			}
		})
	}
	t.Run("out through a mutex", func(t *testing.T) {
		rep := checkSrc("import \"std/sync\"\n" + nodeDecls + "bind main = fn(): { let c = sync.Mutex[[Ref[Node]]].new([]); { let a = Arena.new(); lock(&g in c): g.push(a.alloc(root())) }; lock(&g in c): println(g[0].name) }\n")
		if !strings.Contains(rep.Format(), escape) {
			t.Fatalf("expected an escape error, got:\n%s", rep.Format())
		}
	})
}
