package sema_test

import "testing"

// What a `scoped` result is borrowed from through a reference is held until the block ends, wherever the
// result goes (§7.4).
func TestFieldLends(t *testing.T) {
	const decls = `
import "std/sync"
import "std/thread"
define N struct [ name: string, kids: [Ref[N]], ]
define Ctx struct [ arena: Arena, xs: [string], ys: [string], n: int, ]
define Holder struct [ v: SliceRef[string], ]
bind nn = fn(s: string) N: N[name: s + "!", kids: []]
bind mk = fn() Ctx: Ctx[arena: Arena.new(), xs: ["a" + "b", "c" + "d"], ys: [], n: 0]
bind id = fn(r: Ref[N]) Ref[N]: r
bind fill = fn(a: Arena, out: &[Ref[N]]): out.push(a.alloc(nn("f")))
bind Ctx.fill = fn(self, out: &[Ref[N]]): fill(self.arena, &out)
bind give = fn(a: Arena, f: scoped cl(Ref[N])): f(a.alloc(nn("g")))
bind wipe = fn(c: Ref[Ctx]): { let d = c; d.arena.reset() }
bind wipe_n = fn(c: Ref[Ctx]) int: { wipe(c); 1 }
bind clear_xs = fn(c: Ref[Ctx]): { let d = c; d.xs.clear() }
bind show = fn(c: Ref[Ctx]): println(c.xs[0])
bind show_deep = fn(c: Ref[Ctx]): show(c)
bind set0 = fn(v: &SliceRef[string]): { v[0] = "new" }
bind both = fn(r: Ref[N], n: int): println("${r.name} $n")
`
	const pre = `let a = Arena.new(); let c = a.alloc(mk()); let d = c; let out: [Ref[N]] = []; `
	const arena = "changes `Ctx.arena` while "
	const xs = "`Ctx.xs` to itself"
	for _, c := range []struct{ name, body, want string }{
		{"let", `let r = c.arena.alloc(nn("x")); d.arena.reset(); println(r.name)`, arena + `"r" borrows`},
		{"stored", `out.push(c.arena.alloc(nn("x"))); d.arena.reset(); println(out[0].name)`, arena + "the result of `.alloc()` borrows"},
		{"assigned", `let r?: ?Ref[N] = none; r? = c.arena.alloc(nn("x")); wipe(d); println(r?.name ?? "")`, arena},
		{"in a list", `let l = [c.arena.alloc(nn("x"))]; wipe(d); println(l[0].name)`, arena},
		{"through a function", `let r = id(c.arena.alloc(nn("x"))); wipe(d); println(r.name)`, arena},
		{"in a tuple", `let r, n = unpack +[c.arena.alloc(nn("x")), 1]; wipe(d); println("${r.name} $n")`, arena},
		{"in the same call", `both(c.arena.alloc(nn("x")), wipe_n(d))`, arena},
		{"in the arena itself", `let r = c.arena.alloc(nn("x")); r.kids.push(c.arena.alloc(nn("y"))); wipe(d); println(1)`, arena},
		{"stored by a function", `fill(c.arena, &out); d.arena.reset(); println(out[0].name)`, arena + "what `fill` stored borrows"},
		{"stored by a method", `c.fill(&out); wipe(d); println(out[0].name)`, arena},
		{"stored by a closure", `give(c.arena, cl(r: Ref[N]): (&out).push(r)); wipe(d); println(out[0].name)`, arena},
		{"changed in a closure", `let r = c.arena.alloc(nn("x")); let f = cl(): wipe(d); f(); println(r.name)`, arena},
		{"next iteration", `for(i in 0..2): { out.push(c.arena.alloc(nn("x"))) }; wipe(d); println(out[0].name)`, "can"},

		{"after the block", `{ let r = c.arena.alloc(nn("x")); println(r.name) }; d.arena.reset()`, ""},
		{"each iteration", `for(i in 0..2): { d.arena.reset(); let r = c.arena.alloc(nn("x")); println(r.name) }`, ""},
		{"only allocating", `out.push(c.arena.alloc(nn("x"))); out.push(d.arena.alloc(nn("y"))); println(out.len())`, ""},
		{"another field", `out.push(c.arena.alloc(nn("x"))); d.xs.push("z"); d.n += 1; println(out[0].name)`, ""},
		{"another field, stored by a function", `fill(c.arena, &out); d.xs.push("z"); d.n += 1; println(out[0].name)`, ""},
		{"another field, stored by a method", `c.fill(&out); d.xs.push("z"); d.n += 1; println(out[0].name)`, ""},
		{"nothing stored", `let f = Arena.new(); fill(f, &out); wipe(d); println(out[0].name)`, ""},
		{"owned", `let o = mk(); out.push(o.arena.alloc(nn("x"))); wipe(d); println(out[0].name)`, ""},
		{"the values themselves", `let r = c.arena.alloc(nn("x")); let q = r; r.name = "y"; q.kids.clear(); println(q.name)`, ""},

		{"view, loop", `let l, r = unpack c.xs.split_at_mut(1); for(x in d.xs): { l[0] = "new"; println(x) }`, xs},
		{"view, read", `let l, r = unpack c.xs.split_at_mut(1); l[0] = "new"; println(d.xs[0])`, xs},
		{"view, length", `let l, r = unpack c.xs.split_at_mut(1); println(d.xs.len()); l[0] = "new"`, xs},
		{"view, read in a function", `let l, r = unpack c.xs.split_at_mut(1); show_deep(d); l[0] = "new"`, "this call reads `Ctx.xs` while the result of `.split_at_mut()` has " + xs},
		{"view, read in a closure", `let l, r = unpack c.xs.split_at_mut(1); let f = cl(): show(d); f(); l[0] = "new"`, xs},
		{"view, changed", `let l, r = unpack c.xs.split_at_mut(1); clear_xs(d); l[0] = "new"`, xs},
		{"view in a struct", `let l, r = unpack c.xs.split_at_mut(1); let h = Holder[v: own l]; for(x in d.xs): { set0(&h.v); println(x) }`, xs},
		{"view of the same", `let l, r = unpack c.xs.split_at_mut(1); let p, q = unpack d.xs.split_at_mut(1); println(l.len() + p.len())`, "Ctx.xs"},
		{"chunks", `let it = c.xs.chunks_mut(1); while(true): { let v = it.next() ?? { while <- }; v[0] = d.xs[0].copy() }`, "while \"it\" has " + xs},
		{"view in a task", `let l, r = unpack c.xs.split_at_mut(1); { let s = thread.Scope.new(); s.spawn(cl(t: sync.CancelToken): set0(&own l)); println(d.xs[0]) }`, xs},
		{"view in a task that lives longer", `let s = thread.Scope.new(); { let l, r = unpack c.xs.split_at_mut(1); s.spawn(cl(t: sync.CancelToken): set0(&own l)) }; println(d.xs[0])`, "can't be kept by \"s\""},

		{"view, another field", `let l, r = unpack c.xs.split_at_mut(1); println(d.ys.len() + d.n); l[0] = "new"`, ""},
		{"view, reading it", `let l, r = unpack c.xs.split_at_mut(1); for(x in l): println(x); println(r[0])`, ""},
		{"view, two fields", `let l, r = unpack c.xs.split_at_mut(1); let p, q = unpack d.ys.split_at_mut(0); println(l.len() + p.len())`, ""},
		{"view, after the block", `{ let l, r = unpack c.xs.split_at_mut(1); l[0] = "new" }; println(d.xs[0])`, ""},
		{"chunks, reading them", `let it = c.xs.chunks_mut(1); while(true): { let v = it.next() ?? { while <- }; v[0] = "new" }`, ""},
	} {
		runPropCase(t, c.name, decls, pre+c.body, c.want)
	}
}

// The same in functions, where the source or the change can be a parameter's.
func TestFieldLendsInFunctions(t *testing.T) {
	const decls = `
define N struct [ name: string, kids: [Ref[N]], ]
define Ctx struct [ arena: Arena, xs: [string], n: int, ]
bind nn = fn(s: string) N: N[name: s + "!", kids: []]
bind mk = fn() Ctx: Ctx[arena: Arena.new(), xs: ["a" + "b", "c" + "d"], n: 0]
bind fill = fn(a: Arena, out: &[Ref[N]]): out.push(a.alloc(nn("f")))
`
	const pre = `let a = Arena.new(); let c = a.alloc(mk()); let d = c; `
	for _, c := range []struct{ name, decl, body, want string }{
		{"value leaves its block", `bind Ctx.f = fn(self, o: Ref[Ctx]) scoped Ref[N]: { let r = { self.arena.alloc(nn("x")) }; let q = o; q.arena.reset(); r }`,
			`println(c.f(d).name)`, "Ctx.arena"},
		{"value leaves the loop", `bind Ctx.f = fn(self, o: Ref[Ctx]) scoped ?Ref[N]: { let r?: ?Ref[N] = none; for(i in 0..2): { let q = o; q.arena.reset(); r? = self.arena.alloc(nn("x")) }; r? }`,
			`println(c.f(d)?.name ?? "")`, "Ctx.arena"},
		{"parameter, stored outside", `bind f = fn(x: Ctx, o: Ref[Ctx]): { let out: [Ref[N]] = []; { out.push(x.arena.alloc(nn("x"))) }; let q = o; q.arena.reset(); println(out[0].name) }`,
			`f(c, d)`, "Ctx.arena"},
		{"parameter, stored by a function", `bind f = fn(x: Ctx, o: Ref[Ctx]): { let out: [Ref[N]] = []; { fill(x.arena, &out) }; let q = o; q.arena.reset(); println(out[0].name) }`,
			`f(c, d)`, "Ctx.arena"},
		{"parameter, in a closure", `bind once = fn(f: scoped cl()): f()
bind f = fn(x: Ctx, o: Ref[Ctx]): { let out: [Ref[N]] = []; once(cl(): (&out).push(x.arena.alloc(nn("x")))); let q = o; q.arena.reset(); println(out[0].name) }`,
			`f(c, d)`, "Ctx.arena"},
		{"view of a parameter", `bind Ctx.f = fn(&self, o: Ref[Ctx]): { let l, r = unpack self.xs.split_at_mut(1); for(x in o.xs): { l[0] = "new"; println(x) } }`,
			`c.f(d)`, "Ctx.xs"},
		{"view passed on", `bind f = fn(v: &SliceRef[string], o: Ref[Ctx]): for(x in o.xs): { v[0] = "new"; println(x) }`,
			`let l, r = unpack c.xs.split_at_mut(1); f(&l, d)`, "Ctx.xs"},

		{"same parameter", `bind Ctx.f = fn(&self): { { let r = self.arena.alloc(nn("x")); println(r.name) }; self.arena.reset() }`, `c.f()`, ""},
		{"phases", `bind f = fn(o: Ref[Ctx]): for(i in 0..2): { { let r = o.arena.alloc(nn("x")); println(r.name) }; let q = o; q.arena.reset() }`, `f(c)`, ""},
		{"another field", `bind Ctx.f = fn(self, o: Ref[Ctx]) scoped Ref[N]: { let r = { self.arena.alloc(nn("x")) }; let q = o; q.n += 1; r }`, `println(c.f(d).name)`, ""},
		{"view of another list", `bind Ctx.f = fn(&self, o: Ref[N]): { let l, r = unpack self.xs.split_at_mut(1); for(k in o.kids): { l[0] = k.name.copy() } }`,
			`let n = a.alloc(nn("n")); c.f(n)`, ""},
	} {
		runPropCase(t, c.name, decls+c.decl+"\n", pre+c.body, c.want)
	}
}
