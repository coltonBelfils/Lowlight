package sema_test

import (
	"strings"
	"testing"
)

// The by-field rule (§7.4) and the links (§7.6) follow functions and closures however they are reached. One
// that can't be traced may be any function of its type that is used as a value.

const fnValueDecls = `
define N struct [ n: int, tags: [string], kids: [Ref[N]], ]
define H struct [ n: int, f: fn(Ref[N]), ]
define G struct [ n: int, f: fn(Ref[N]) = fn(n: Ref[N]): n.tags.clear(), ]
define I interface [ go: fn(&self, f: scoped cl(Ref[N])), ]
define V struct [ r: Ref[N], ]
bind V.go = fn(&self, f: scoped cl(Ref[N])): { let r = self.r; for(x in r.tags): { f(r); println(x) } }
bind nn = fn(n: int) N: N[n: n, tags: ["t"], kids: []]
bind each = fn(xs: [string], r: Ref[N], f: scoped cl(Ref[N])): for(x in xs): { f(r); println(x) }
bind pick = fn() fn(Ref[N]): wipe
bind set = fn(f: &fn(Ref[N])): { f = wipe }
const picked = fn(n: Ref[N]): n.tags.clear()
const table = [wipe]
bind top_list = [wipe]
bind top_lits = [fn(n: Ref[N]): n.tags.clear()]
bind top_struct = H[n: 1, f: fn(n: Ref[N]): n.tags.clear()]
bind wipe = fn(n: Ref[N]): n.tags.clear()
bind calm = fn(n: Ref[N]): println(n.tags.len())
bind number = fn(n: Ref[N], i: int): { n.tags.clear(); println(i) }
`

func TestFieldRuleFollowsFunctionValues(t *testing.T) {
	const same = "may be the same"
	const lit = `fn(n: Ref[N]): n.tags.clear()`
	loop := func(call string) string { return `for(x in r.tags): { ` + call + `; println(x) }` }
	for _, c := range []struct{ name, body, want string }{
		{"variable", `let f = wipe; ` + loop(`f(r)`), same},
		{"variable set later", `let f = calm; f = ` + lit + `; ` + loop(`f(r)`), same},
		{"variable set in a function", `let f = calm; set(&f); ` + loop(`f(r)`), same},
		{"list", `let fs = [wipe]; ` + loop(`fs[0](r)`), same},
		{"list of literals", `let fs = [` + lit + `]; ` + loop(`fs[0](r)`), same},
		{"returned", loop(`pick()(r)`), same},
		{"top-level list", loop(`top_list[0](r)`), same},
		{"top-level list of literals", loop(`top_lits[0](r)`), same},
		{"top-level struct", loop(`(top_struct.f)(r)`), same},
		{"field default", `let g = G[n: 1]; ` + loop(`(g.f)(r)`), same},
		{"constant", loop(`picked(r)`), same},
		{"constant list", loop(`table[0](r)`), same},
		{"made at compile time", `let f = comptime wipe; ` + loop(`f(r)`), same},

		{"argument declared later", `each(r.tags, r, wipe)`, same},
		{"argument from a list", `let fs = [` + lit + `]; each(r.tags, r, fs[0])`, same},
		{"argument from a field", `let h = H[n: 1, f: ` + lit + `]; each(r.tags, r, h.f)`, same},
		{"argument from a call", `each(r.tags, r, pick())`, same},
		{"argument from a variable", `let f = ` + lit + `; let g = f; each(r.tags, r, g)`, same},
		{"argument from a changed variable", `let f = calm; f = ` + lit + `; each(r.tags, r, f)`, same},
		{"argument chosen by if", `each(r.tags, r, if(r.n == 1): wipe else: calm)`, same},
		{"argument of an interface method", `let v: I = V[r: r]; v.go(wipe)`, same},

		{"harmless variable", `let f = calm; ` + loop(`f(r)`), ""},
		{"harmless change", `let f = calm; f = calm; ` + loop(`println(r.n)`) + `; f(r)`, ""},
		{"harmless argument", `each(r.tags, r, calm)`, ""},
		{"other type", `let fs = [number]; let gs = [fn(i: int): println(i)]; ` + loop(`gs[0](1)`) + `; fs[0](r, 1)`, ""},
		{"afterwards", loop(`calm(r)`) + `; top_list[0](r)`, ""},
	} {
		runPropCase(t, c.name, fnValueDecls, `let a = Arena.new(); let r = a.alloc(nn(1)); `+c.body, c.want)
	}

	for _, c := range []struct{ name, decl, want string }{
		{"parameter in a closure", `bind go = fn(r: Ref[N], f: fn(Ref[N])): { let g = cl(): f(r); for(x in r.tags): { g(); println(x) } }`, same},
		{"parameter set in the function", `bind go = fn(r: Ref[N], f: own fn(Ref[N])): { f = wipe; for(x in r.tags): { f(r); println(x) } }`, same},
		{"optional parameter", `bind go = fn(r: Ref[N], f?: ?fn(Ref[N])): for(x in r.tags): { if(f? as g): g(r); println(x) }`, same},
		{"initializer", `bind total = { let a = Arena.new(); let r = a.alloc(nn(1)); let t = 0; for(x in r.tags): { r.tags.clear(); t += x.len() }; t }`, same},
		{"default", `define D struct [ v: int = { let a = Arena.new(); let r = a.alloc(nn(1)); let t = 0; for(x in r.tags): { r.tags.clear(); t += x.len() }; t }, ]`, same},
		{"harmless initializer", `bind total = { let a = Arena.new(); let r = a.alloc(nn(1)); let t = 0; for(x in r.tags): { t += x.len() }; r.tags.clear(); t }`, ""},
	} {
		runPropCase(t, "decl: "+c.name, fnValueDecls+c.decl+"\n", `println(1)`, c.want)
	}
}

const fnLinkDecls = `
define N struct [ name: string, kids: [Ref[N]], ]
define H struct [ n: int, f: fn(Ref[N], Ref[N]), ]
define G struct [ n: int, f: fn(Ref[N], Ref[N]) = deep, ]
define L struct [ n: int, f: fn(Ref[N], Ref[N]) = fn(p: Ref[N], q: Ref[N]): { let c = p.kids[0]; c.kids.push(q) }, ]
define I interface [ go: fn(&self, f: scoped cl(scoped cl(Ref[N], Ref[N]))), ]
bind H.go = fn(&self, f: scoped cl(scoped cl(Ref[N], Ref[N]))): f(self.f)
bind H.call = fn(&self, p: Ref[N], q: Ref[N]): (self.f)(p, q)
bind nn = fn(s: string) N: N[name: s + "!", kids: []]
bind deep = fn(p: Ref[N], q: Ref[N]): { let c = p.kids[0]; c.kids.push(q) }
bind calm = fn(p: Ref[N], q: Ref[N]): println(p.name + q.name)
bind g: fn(Ref[N], Ref[N]) = deep
bind fs = [deep]
bind h = H[n: 1, f: deep]
const cs = [deep]
bind pick = fn() fn(Ref[N], Ref[N]): deep
bind pick_top = fn() fn(Ref[N], Ref[N]): fs[0]
bind run_it = fn(f: scoped cl(Ref[N], Ref[N]), p: Ref[N], q: Ref[N]): f(p, q)
bind run_top = fn(p: Ref[N], q: Ref[N]): fs[0](p, q)
bind run_default = fn(p: Ref[N], q: Ref[N]): { let x = G[n: 1]; (x.f)(p, q) }
bind set = fn(h: Ref[H]): { h.f = deep }
bind set_mut = fn(h: &H): { h.f = deep }
bind set_unsafe = fn(h: &H): unsafe { h.f = deep }
bind set_ref_unsafe = fn(h: Ref[H]): unsafe { h.f = deep }
bind calls = [fn(p: int): println(p)]
`

// Each program calls a function that stores its second argument, which is in the inner arena, in a node of the
// outer one, which the first argument leads to.
func TestLinksFollowFunctionValues(t *testing.T) {
	const longer = "which lives longer"
	for _, c := range []struct{ name, body, want string }{
		{"direct", `deep(m, q)`, longer},
		{"top-level function value", `g(m, q)`, longer},
		{"top-level list", `fs[0](m, q)`, longer},
		{"top-level struct", `(h.f)(m, q)`, longer},
		{"constant list", `cs[0](m, q)`, longer},
		{"made at compile time", `let f = comptime deep; f(m, q)`, longer},
		{"field default", `let x = G[n: 1]; (x.f)(m, q)`, longer},
		{"field default with a literal", `let x = L[n: 1]; (x.f)(m, q)`, longer},
		{"returned", `pick()(m, q)`, longer},
		{"returned from a list", `pick_top()(m, q)`, longer},
		{"passed on", `run_it(fs[0], m, q)`, longer},
		{"called in a function", `run_top(m, q)`, longer},
		{"from a default in a function", `run_default(m, q)`, longer},
		{"through an interface", `let x: I = H[n: 1, f: deep]; x.go(cl(f: scoped cl(Ref[N], Ref[N])): f(m, q))`, longer},
		{"in a method", `let x = H[n: 1, f: deep]; x.call(m, q)`, longer},
		{"set through a reference", `let x = i.alloc(H[n: 1, f: calm]); set(x); (x.f)(m, q)`, longer},
		{"set in a parameter", `let x = H[n: 1, f: calm]; set_mut(&x); (x.f)(m, q)`, longer},
		{"set by unsafe code", `let x = H[n: 1, f: calm]; set_unsafe(&x); (x.f)(m, q)`, longer},
		{"set by unsafe code through a reference", `let x = i.alloc(H[n: 1, f: calm]); set_ref_unsafe(x); (x.f)(m, q)`, longer},

		{"harmless", `let x = i.alloc(H[n: 1, f: calm]); (x.f)(m, q); run_it(calm, m, q)`, ""},
		{"other type", `calls[0](1); println(m.name)`, ""},
	} {
		runPropCase(t, c.name, fnLinkDecls, `let o = Arena.new(); let n = o.alloc(nn("n")); { let i = Arena.new(); let m = i.alloc(nn("m")); m.kids.push(n); let q = i.alloc(nn("q")); `+c.body+` }; for(k in n.kids): println(k.name)`, c.want)
	}

	runPropCase(t, "initializer", fnLinkDecls+`bind total = { let o = Arena.new(); let n = o.alloc(nn("n")); { let i = Arena.new(); let m = i.alloc(nn("m")); m.kids.push(n); deep(m, i.alloc(nn("q"))) }; n.kids.len() }
`, `println(total)`, longer)
}

// A `drop` that calls a function with a reference follows it.
func TestDropFollowsThroughFunctionValues(t *testing.T) {
	const decls = `
define N struct [ name: string, ]
define G struct [ r?: ?Ref[N], n: int, f: fn(Ref[N]), g: fn(int), ]
`
	const body = `let x = G[r?: none, n: 1, f: fn(n: Ref[N]): println(n.name), g: fn(n: int): println(n)]; let a = Arena.new(); x.r? = a.alloc(N[name: "n"])`
	for _, c := range []struct{ name, drop, want string }{
		{"with a reference", `let f = self.f; if(self.r? as r): f(r)`, "follows its references when it is destroyed"},
		{"with a number", `let g = self.g; g(self.n)`, ""},
	} {
		runPropCase(t, c.name, decls+"bind G.drop = fn(&self): { "+c.drop+" }\n", body, c.want)
	}
}

// An error names the function that makes the change, also when only its type is known.
func TestFunctionValueNotes(t *testing.T) {
	rep := checkSrc(propsPrelude + fnValueDecls + `bind main = fn(): { let a = Arena.new(); let r = a.alloc(nn(1)); for(x in r.tags): { top_struct.f(r); println(x) } }` + "\n")
	if s := rep.Format(); !strings.Contains(s, "changed here") {
		t.Errorf("the note about the change is missing:\n%s", s)
	}
}
