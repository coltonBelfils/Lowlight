package sema_test

import "testing"

// No safe code may run a scoped `+ Sendable` closure on two threads at once (§7.7).
func TestScopedSendableOnce(t *testing.T) {
	const decls = `
define R struct [f: cl() + Sendable]
define RS struct [f: cl() + Sendable + Shareable]
define S struct [f: cl()]
define E enum [a: cl() + Sendable, b]
define D (cl() + Sendable)
define Crew struct [tasks: raw.Cell[[cl() + Sendable]]]
bind Crew.spawn = fn(self, task: scoped own cl() + Sendable): unsafe { (*self.tasks.get()).push(own task) }
bind join = fn(a: scoped cl() + Sendable, b: scoped cl() + Sendable): { a(); b() }
bind join_all = fn(a: scoped cl() + Sendable + Shareable, b: scoped cl() + Sendable + Shareable): join(a, b)
bind mix = fn(a: scoped cl() + Sendable, b: scoped cl()): { a(); b() }
bind both = fn(a: scoped cl(), b: scoped cl()): { a(); b() }
bind swap_in = fn(a: &cl() + Sendable): {}
bind lend = fn(a: cl() + Sendable): a()
bind lend_opt = fn(a?: ?(cl() + Sendable)): {}
bind lend_plain = fn(a: cl()): a()
bind take = fn(a: own cl() + Sendable): a()
bind take_scoped = fn(a: scoped own cl() + Sendable): a()
bind id[T] = fn(a: own T) T: own a
bind feed = fn(g: scoped cl(scoped cl() + Sendable), f: scoped cl() + Sendable): g(f)
`
	const twice = `gets scoped closure "f" twice`
	const stored = `can't be stored in another value`
	const passed = `can't be passed to parameter`
	for _, c := range []struct{ name, body, want string }{
		{"two closures", `join(f, h)`, ""},
		{"closure and literal", `let n = 0; join(f, cl(): { &n += 1 })`, ""},
		{"one after the other", `join(f, h); join(h, f); f(); f()`, ""},
		{"both on this thread", `both(f, f); both(cl(): f(), cl(): f())`, ""},
		{"local", `let g = own f; join(g, h)`, ""},
		{"local wrapper", `let g: cl() + Sendable = cl(): f(); join(g, h)`, ""},
		{"move on", `take_scoped(own f)`, ""},
		{"spawn", `let c = Crew[tasks: raw.Cell[[cl() + Sendable]].new([])]; c.spawn(own f); c.spawn(own h)`, ""},
		{"take in literal", `join(cl(): (own f)(), h)`, ""},
		{"store as plain", `let p = S[f: own f]; let q: cl() = own h; both(p.f, p.f); q()`, ""},
		{"lend as plain", `lend_plain(f)`, ""},
		{"store a copy", `let r = R[f: f.copy()]; r.f()`, ""},
		{"ordinary closure twice", `let g: cl() + Sendable = cl(): println("a"); join(g, g); let r = R[f: own g]; join(r.f, r.f)`, ""},
		{"ordinary closures in list", `let fs: [cl() + Sendable] = []; fs.push(cl(): println("a")); for(g in fs): join(g, fs[0])`, ""},
		{"shareable", `join(s, s); join_all(s, s)`, ""},
		{"store shareable", `let r = RS[f: own s]; join(r.f, r.f)`, ""},

		{"twice", `join(f, f)`, twice},
		{"parentheses", `join((f), f)`, twice},
		{"sent and kept", `mix(f, f)`, twice},
		{"sent and called by literal", `mix(f, cl(): f())`, twice},
		{"sent and called by nested literal", `mix(f, cl(): both(cl(): f(), cl(): {}))`, twice},
		{"through a closure parameter", `feed(cl(x: scoped cl() + Sendable): join(x, f), f)`, twice},
		{"local twice", `let g = own f; join(g, g)`, `gets scoped closure "g" twice`},
		{"block result twice", `let g = { own f }; join(g, g)`, `gets scoped closure "g" twice`},
		{"wrapper twice", `let g: cl() + Sendable = cl(): f(); join(g, g)`, `gets scoped closure "g" twice`},
		{"struct field", `let r = R[f: own f]`, stored},
		{"struct field, wrapper", `let r = R[f: cl(): f()]`, stored},
		{"struct field, if", `let c = true; let r = R[f: if(c): own f else: own h]`, stored},
		{"list", `let r = [own f]`, stored},
		{"tuple", `let r = +[own f, 1]`, stored},
		{"map", `let r = #["a": own f]`, stored},
		{"map entry", `let r: #[string: cl() + Sendable] = #[]; r["a"] = own f`, stored},
		{"collected", `let r = for(i in 0..1): { let g = own f; g }`, stored},
		{"enum", `let r = E.a(own f)`, stored},
		{"distinct", `let r = D(own f)`, stored},
		{"optional", `let r?: ?(cl() + Sendable) = own f`, stored},
		{"assignment", `let g: cl() + Sendable = cl(): println("a"); g = own f`, stored},
		{"push", `let r: [cl() + Sendable] = []; r.push(own f)`, passed},
		{"arena", `let a = Arena.new(); let r = a.alloc(R[f: own f])`, stored},
		{"lend", `lend(f)`, passed},
		{"lend as optional", `lend_opt(f)`, passed},
		{"take", `take(own f)`, passed},
		{"generic", `let g = id(own f)`, passed},
		{"mutable borrow", `let g = own f; swap_in(&g)`, passed},
	} {
		runPropCase(t, c.name, decls+"bind go = fn(f: scoped own cl() + Sendable, h: scoped own cl() + Sendable, s: scoped own cl() + Sendable + Shareable): { "+c.body+" }\n", `println("x")`, c.want)
	}
}

// Copying a closure that changes the caller's variables fails at compile time as it does at run time.
func TestComptimeCopyScopedSendable(t *testing.T) {
	const decls = `
const twice = fn(f: scoped cl() + Sendable): { let g = f.copy(); g(); f() }
const twice_wrapped = fn(f: scoped own cl() + Sendable): { let g: cl() = cl(): f(); let h = g.copy(); h(); g() }
const twice_plain = fn(f: scoped cl()): { let g = f.copy(); g(); f() }
`
	const want = "cannot copy a `+ Sendable` closure that changes the caller's variables"
	for _, c := range []struct{ name, fn, want string }{
		{"sendable", "twice", want},
		{"wrapped", "twice_wrapped", want},
		{"plain", "twice_plain", ""},
	} {
		runPropCase(t, c.name, decls+"const count = fn() int: { let n = 0; "+c.fn+"(cl(): { &n += 1 }); n }\nconst N = comptime count()\n", `println(N)`, c.want)
	}
}
