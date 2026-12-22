package sema_test

import "testing"

// A closure that may be called again while it runs can't hold a borrow of a variable it changes
// across code that could do so (§7.7).
func TestClosureReentry(t *testing.T) {
	const decls = `
define Node struct [v: int, name: string, kids: [Node]]
define Hook struct [f: cl()]
define Runner interface [go: fn(self)]
define Either enum [a: string, b]
define Err struct [msg: string]
bind with = fn(f: scoped cl(scoped cl())): f(cl(): f(cl(): {}))
bind with_int = fn(f: scoped cl(scoped cl() int)): f(cl() int: 1)
bind with_str = fn(f: scoped cl(scoped cl() string)): f(cl() string: "a")
bind with_safe = fn(f: scoped cl(cl() + Shareable)): {}
bind with_hook = fn(f: scoped cl(own Hook)): {}
bind with_runner = fn(f: scoped cl(Runner)): {}
bind with_err = fn(f: scoped cl(Err)): f(Err[msg: "x"])
bind with_arena = fn(f: scoped cl(pin &Arena)): {}
bind with_list = fn(f: scoped cl([cl()])): {}
bind with_gen[T] = fn(v: T, f: scoped cl(T)): f(v)
bind once = fn(f: scoped cl()): f()
bind once2 = fn(f: scoped cl(scoped cl()), g: scoped cl()): f(g)
bind apply = fn(xs: [string], g: scoped cl()): g()
bind change = fn(xs: &[string], g: scoped cl()): g()
bind put = fn(xs: &[string], s: string): xs.push(s.copy())
bind visit = fn(n: Node, f: scoped cl(Node, scoped cl(Node))) void: f(n, cl(k: Node): visit(k, f))
`
	const xs = `let xs = ["a"]; `
	const want = `"xs" is borrowed here, but`
	for _, c := range []struct{ name, body, want string }{
		{"walk with sum", `let sum = 0; visit(Node[v: 1, name: "a", kids: []], cl(n: Node, next_node: scoped cl(Node)): { &sum += n.v; for(k in n.kids): next_node(k) })`, ""},
		{"walk with list", xs + `visit(Node[v: 1, name: "a", kids: []], cl(n: Node, next_node: scoped cl(Node)): { (&xs).push(n.name.copy()); for(k in n.kids): next_node(k); (&xs).push("end") })`, ""},
		{"walk with stack", xs + `visit(Node[v: 1, name: "a", kids: []], cl(n: Node, next_node: scoped cl(Node)): { &xs[0] = n.name.copy(); for(k in n.kids): next_node(k); let last? = (&xs).pop() })`, ""},
		{"match", xs + `with(cl(g: scoped cl()): { match(xs[0]): when "a": g() default: println("b"); &xs = [] })`, ""},
		{"loop, then call", xs + `with(cl(g: scoped cl()): { for(&x in xs): x.push("b"); g(); for(x in xs): println(x) })`, ""},
		{"push result", xs + `with_str(cl(g: scoped cl() string): (&xs).push(g()))`, ""},
		{"pass with result", xs + `with_str(cl(g: scoped cl() string): put(&xs, g()))`, ""},
		{"own, push result", xs + `with_str(cl(g: scoped cl() string): (own xs).push(g()))`, ""},
		{"assign result", xs + `with_str(cl(g: scoped cl() string): { &xs[0] = g(); &xs = [g()] })`, ""},
		{"call with length", xs + `with_gen(cl(n: int): {}, cl(g: cl(int)): { (&xs).push("b"); g(xs.len()) })`, ""},
		{"index by result", xs + `with_int(cl(g: scoped cl() int): { (&xs).push("b"); println(xs[g()]) })`, ""},
		{"loop over callbacks", xs + `with_list(cl(fs: [cl()]): { for(f in fs): { (&xs).push("b"); f() } })`, ""},
		{"only read", xs + `with(cl(g: scoped cl()): { for(x in xs): { g(); println(x) } })`, ""},
		{"numbers only", `let ns: [2: int] = [2: 1, 2]; with(cl(g: scoped cl()): { for(&n in ns): { g(); n += 1 } })`, ""},
		{"captured closure", xs + `let g = cl(): println("a"); once(cl(): { for(&x in xs): { g(); x.push("b") } })`, ""},
		{"captured closure with parameter", xs + `let g = cl(): println("a"); with(cl(h: scoped cl()): { for(&x in xs): { g(); x.push("b") }; h() })`, ""},
		{"shareable parameter", xs + `with_safe(cl(g: cl() + Shareable): { for(&x in xs): { g(); x.push("b") } })`, ""},
		{"data parameter", xs + `with_err(cl(e: Err): { for(&x in xs): x.push(e.msg) })`, ""},
		{"pin arena", xs + `with_arena(cl(a: pin &Arena): { for(&x in xs): { let n = a.alloc(Err[msg: x.copy()]); x.push(n.msg) } })`, ""},
		{"arena nodes", `let a = Arena.new(); with(cl(g: scoped cl()): { let n = (&a).alloc(Err[msg: "a"]); g(); println(n.msg) })`, ""},
		{"generic data", xs + `with_gen(3, cl(n: int): { for(&x in xs): x.push("$n") })`, ""},

		{"loop", xs + `with(cl(g: scoped cl()): { for(&x in xs): { g(); println(x) } })`, want},
		{"read loop, changed elsewhere", xs + `with(cl(g: scoped cl()): { for(x in xs): { g(); println(x) }; &xs = [] })`, want},
		{"own loop", xs + `with(cl(g: scoped cl()): { for(&x in own xs): { g(); println(x) } })`, want},
		{"view", xs + `with(cl(g: scoped cl()): { let l, r = unpack (&xs).split_at_mut(1); g(); println(l.len() + r.len()) })`, want},
		{"arena reset", `let a = Arena.new(); with(cl(g: scoped cl()): { { let n = (&a).alloc(Err[msg: "a"]); g(); println(n.msg) }; (&a).reset() })`, `"a" is borrowed here, but`},
		{"optional", `let s?: ?string = "a"; with(cl(g: scoped cl()): { if(&s?): { g(); println(s) } })`, `"s?" is borrowed here, but`},
		{"match binding", `let e = Either.a("x"); with(cl(g: scoped cl()): { match(e): when a(s): { g(); println(s) } default: println("b"); &e = Either.b })`, `"e" is borrowed here, but`},
		{"argument", xs + `with_str(cl(g: scoped cl() string): { println(xs[0] + g()); &xs = [] })`, want},
		{"passed along", xs + `with(cl(g: scoped cl()): { apply(xs, g); &xs = [] })`, want},
		{"passed along after", xs + `with(cl(g: scoped cl()): change(&xs, g))`, want},
		{"passed in a closure", xs + `with(cl(g: scoped cl()): change(&xs, cl(): g()))`, want},
		{"element receiver", `let xs = [["a"]]; with_str(cl(g: scoped cl() string): (&xs[0]).push(g()))`, want},
		{"method with closure", xs + `with_gen(cl(a: string, b: string) int: 1, cl(g: cl(string, string) int): (&xs).sort_with(cl(a: string, b: string) int: g(a, b)))`, "xs"},
		{"given to it", xs + `with_gen(cl(a: [string]): {}, cl(g: cl([string])): { g(xs); &xs = [] })`, want},
		{"through a local", xs + `with(cl(g: scoped cl()): { for(&x in xs): { once(cl(): g()); println(x) } })`, want},
		{"inside a nested closure", xs + `with(cl(g: scoped cl()): { once(cl(): { for(&x in xs): { g(); println(x) } }) })`, want},
		{"nested parameter", xs + `with(cl(g: scoped cl()): { once2(cl(k: scoped cl()): { for(x in xs): { k(); println(x) } }, cl(): g()); &xs = [] })`, want},
		{"struct", xs + `with_hook(cl(h: own Hook): { for(&x in xs): { (h.f)(); println(x) } })`, want},
		{"moved struct", xs + `with_hook(cl(h: own Hook): { for(&x in xs): { let d = own h; println(x); for <- } })`, want},
		{"interface", xs + `with_runner(cl(r: Runner): { for(&x in xs): { r.go(); println(x) } })`, want},
		{"optional in ordinary closure", `let s?: ?string = "a"; let f = cl(): { if(&s?): s.push("b") }; f()`, "cannot mutably unwrap captured variable"},
		{"list", xs + `with_list(cl(fs: [cl()]): { for(&x in xs): { fs[0](); println(x) } })`, want},
		{"generic closure", xs + `with_gen(cl(): println("a"), cl(g: cl()): { for(&x in xs): { g(); println(x) } })`, want},
	} {
		runPropCase(t, c.name, decls, c.body, c.want)
	}
}

// The first part of an expression stays borrowed while the rest is evaluated.
func TestOperandBorrows(t *testing.T) {
	const decls = `
define P struct [n: int, s: string]
bind wipe = fn(xs: &[string]) string: { xs = []; "b" }
bind wipe_n = fn(xs: &[string]) int: { xs = ["b"]; 0 }
bind wipe_2 = fn(xs: &[[string]]) int: { xs = [["b"]]; 0 }
bind wipe_m = fn(m: &#[string: string]) string: { m.clear(); "b" }
bind wipe_s = fn(s: &string) int: { s = ""; 1 }
bind wipe_p = fn(p: &P) int: { p.s = ""; 1 }
`
	const want = "while it is borrowed"
	const xs = `let xs = ["a"]; `
	for _, c := range []struct{ name, body, want string }{
		{"add", xs + `println(xs[0] + wipe(&xs))`, want},
		{"equal", xs + `println(xs[0] == wipe(&xs))`, want},
		{"less", xs + `println(xs[0] < wipe(&xs))`, want},
		{"slice end", `let s = "abc"; println(s[0..wipe_s(&s)])`, want},
		{"slice start", `let s = "abc"; println(s[wipe_s(&s)..2])`, want},
		{"inner index", `let xs = [["a"]]; println(xs[0][wipe_2(&xs)])`, want},
		{"assert", xs + `assert(xs[0] == "a", wipe(&xs))`, want},
		{"index", xs + `println(xs[wipe_n(&xs)])`, ""},
		{"number", `let p = P[n: 1, s: "a"]; println(p.n + wipe_p(&p))`, ""},
		{"result", xs + `println(xs.len() + wipe_n(&xs))`, ""},
		{"copy", xs + `println(xs[0].copy() + wipe(&xs))`, ""},
		{"map value", `let m = #["k": "a"]; println(m["k"] + wipe_m(&m))`, ""},
		{"same variable", `let s = "a"; println(s + s); println(s == s.copy())`, ""},
	} {
		runPropCase(t, c.name, decls, c.body, c.want)
	}
}
