package sema_test

import (
	"strings"
	"testing"
)

const holdDecls = `
import "std/sync"
define N struct [ name: string, kids: [Ref[N]], ]
bind nn = fn(s: string) N: N[name: s + "!", kids: []]
define H struct [ a: Arena, n: int, out: [Ref[N]], ]
define E enum [ some_of: Ref[N], none_yet, ]
bind once = fn(f: scoped cl()): f()
bind each = fn(xs: [Ref[N]], f: scoped cl(Ref[N])): for(x in xs): f(x)
bind fill = fn(a: Arena, out: &[Ref[N]]): out.push(a.alloc(nn("f")))
bind link = fn(p: Ref[N], q: Ref[N]): p.kids.push(q)
bind wipe = fn(a: &Arena): a.reset()
bind wipe2 = fn(a: &Arena, out: &[Ref[N]]): a.reset()
bind pick = fn(p: Ref[N], q: Ref[N]) Ref[N]: if(p.name.len() > 2): p else: q
bind yes = fn() bool: true
define Q struct [ v: int ]
bind Q.must_set = fn(&self, i: int, v: own int): { self.v = i + v }
bind wiped = fn(a: &Arena) int: { a.reset(); 0 }
`

// What a reference was made from can't be changed while something outside the block may still hold the
// reference (§7.6).
func TestHolds(t *testing.T) {
	const reset = "cannot call `&self` method `reset` on "
	const still = ` may still refer to something in it`
	const x = `{ out.push(a.alloc(nn("x"))) }; `
	for _, c := range []struct{ name, body, want string }{
		{"function that stores", `fill(a, &out); a.reset()`, reset + `"a" here: "out"` + still},
		{"function that resets", `fill(a, &out); wipe(&a)`, `cannot mutably borrow "a" here: "out"` + still},
		{"function that gets both", `fill(a, &out); wipe2(&a, &out)`, `cannot mutably borrow "a" here: "out"` + still},
		{"closure", `fill(a, &out); once(cl(): (&a).reset())`, `"a" here: "out"` + still},
		{"move", x + `let c = own a`, `cannot move "a" here: "out"` + still},
		{"reassign", x + `a = Arena.new()`, `cannot reassign "a" here: "out"` + still},
		{"assign a field", `let h = H[a: Arena.new(), n: 0, out: []]; { out.push(h.a.alloc(nn("x"))) }; h.a = Arena.new()`, `"h.a" here: "out"` + still},
		{"reset a field", `let h = H[a: Arena.new(), n: 0, out: []]; { out.push(h.a.alloc(nn("x"))) }; h.a.reset()`, reset + `"h.a" here: "out"` + still},
		{"element", `let l = [Arena.new()]; { out.push(l[0].alloc(nn("x"))) }; l[0].reset()`, `here: "out"` + still},
		{"list of arenas", `let l = [Arena.new()]; { out.push(l[0].alloc(nn("x"))) }; l.clear()`, `"l" here: "out"` + still},
		{"one of two", `let b = Arena.new(); { out.push(pick(a.alloc(nn("x")), b.alloc(nn("y")))) }; b.reset()`, reset + `"b" here: "out"` + still},
		{"through a node", `let b = Arena.new(); let p = b.alloc(nn("p")); { link(p, a.alloc(nn("x"))) }; a.reset()`, reset + `"a" here: "b"` + still},
		{"in a loop over it", `let b = Arena.new(); let p = b.alloc(nn("p")); { link(p, a.alloc(nn("x"))) }; for(k in p.kids): { a.reset(); println(k.name) }`, reset + `"a" here: "b"` + still},
		{"earlier iteration", `let i = 0; while(yes()): { if(i > 0): { a.reset(); while <- }; out.push(a.alloc(nn("x"))); i += 1 }`, reset + `"a" here: this runs more than once, and "out" may refer to something in it from an earlier run`},
		{"left side of an assignment", `let xs = [0]; xs[wiped(&a)] = { fill(a, &out); 1 }`, `cannot mutably borrow "a" here: "out"` + still},
		{"left side of a compound assignment", `let xs = [0]; xs[wiped(&a)] += { fill(a, &out); 1 }`, `cannot mutably borrow "a" here: "out"` + still},
		{"key before the value", `let m = #["x": 0]; m["${wiped(&a)}"] = { fill(a, &out); 1 }`, ``},
		{"value after the key", `let m = #["x": 0]; m[{ fill(a, &out); "x" }] = wiped(&a)`, `cannot mutably borrow "a" here: "out"` + still},
		{"map after the value", `let ms = [#["x": 0]]; ms[wiped(&a)]["x"] = { fill(a, &out); 1 }`, `cannot mutably borrow "a" here: "out"` + still},
		{"index before the value", `let q = Q[v: 0]; q[wiped(&a)] = { fill(a, &out); 1 }`, ``},
		{"value after the index", `let q = Q[v: 0]; q[{ fill(a, &out); 0 }] = wiped(&a)`, `cannot mutably borrow "a" here: "out"` + still},
		{"left side of several", `let xs = [0, 1]; xs[0], xs[wiped(&a)] = unpack +[1, { fill(a, &out); 1 }]`, `cannot mutably borrow "a" here: "out"` + still},
		{"right side of an assignment", `let xs = [0]; xs[{ fill(a, &out); 0 }] = wiped(&a)`, ``},
		{"after the left side", `let xs = [0]; xs[{ fill(a, &out); 0 }] = 1; a.reset()`, reset + `"a" here: "out"` + still},
		{"captured", `let f = cl(): println("x"); { let r = a.alloc(nn("x")); f = cl(): println(r.name) }; a.reset(); f()`, reset + `"a" here: "f"` + still},
		{"moved list", `{ let r = a.alloc(nn("x")); if(yes()): { let q = [r]; out = own q } }; a.reset()`, reset + `"a" here: "out"` + still},
		{"loop over a list", `{ let l = [a.alloc(nn("x"))]; for(r in l): out.push(r) }; a.reset()`, reset + `"a" here: "out"` + still},
		{"unpack", `{ let r, n = unpack +[a.alloc(nn("x")), 1]; out.push(r); println(n) }; a.reset()`, reset + `"a" here: "out"` + still},
		{"enum", `let e = E.none_yet; { e = E.some_of(a.alloc(nn("x"))) }; a.reset(); println(match(e): when some_of(r): r.name.len() default: 0)`, reset + `"a" here: "e"` + still},
		{"behind another reference", `let b = Arena.new(); { let r = b.alloc(a.alloc(nn("deep"))); out.push(*r) }; a.reset()`, reset + `"a" here`},
		{"cell", `let c = raw.Cell[[Ref[N]]].new([]); { let r = a.alloc(nn("x")); unsafe { (*c.get()).push(r) } }; a.reset(); println(unsafe (*c.get()).len())`, reset + `"a" here: "c"` + still},
		{"closure given each", `{ each([a.alloc(nn("x"))], cl(r: Ref[N]): (&out).push(r)) }; a.reset()`, reset + `"a" here: "out"` + still},

		{"nothing kept", `{ let r = a.alloc(nn("x")); r.kids.push(r); println(r.kids[0].name) }; a.reset(); fill(a, &out)`, ""},
		{"each iteration resets", `for(i in 0..3): { a.reset(); let r = a.alloc(nn("y")); println(r.name) }`, ""},
		{"refers to the other arena", `let b = Arena.new(); let p = b.alloc(nn("p")); { let r = a.alloc(nn("x")); r.kids.push(p) }; a.reset(); println(p.name)`, ""},
		{"copied out", `let names: [string] = []; { let r = a.alloc(nn("x")); names.push(r.name.copy()) }; a.reset(); println(names[0])`, ""},
		{"other field", `let h = H[a: Arena.new(), n: 0, out: []]; { out.push(h.a.alloc(nn("x"))) }; h.n += 1`, ""},
		{"arena in a mutex", `let m = sync.Mutex[Arena].new(Arena.new()); lock(&b in m): { let r = b.alloc(nn("x")); println(r.name) }; lock(&b in m): b.reset()`, ""},
	} {
		runPropCase(t, c.name, holdDecls, `let a = Arena.new(); let out: [Ref[N]] = []; `+c.body+`; println(out.len())`, c.want)
	}
}

// Inside a function, its own parameters count too.
func TestHoldsInFunctions(t *testing.T) {
	const lent = "it is borrowed"
	for _, c := range []struct{ name, decl, want string }{
		{"parameter", `bind g = fn(a: &Arena, out: &[Ref[N]]): { fill(a, &out); a.reset() }`, `"a" here: "out" may still refer to something in it`},
		{"node parameter", `bind g = fn(a: &Arena, p: Ref[N]): { link(p, a.alloc(nn("x"))); a.reset() }`, "`reset`"},
		{"field", `bind H.g = fn(&self, p: Ref[N]): { let r = self.a.alloc(nn("x")); p.kids.push(r); self.a.reset() }`, lent},
		{"read-only self", `bind H.g = fn(self): self.a.reset()`, "read-only borrowed variable \"self\""},
		{"self while lent", `bind H.add = fn(self) scoped Ref[N]: self.a.alloc(nn("x"))
bind H.g = fn(&self): { let r = self.add(); self.a.reset(); println(r.name) }`, lent},
		{"replace a field while lent", `bind H.add = fn(self) scoped Ref[N]: self.a.alloc(nn("x"))
bind H.g = fn(&self): { let r = self.add(); self.a = Arena.new(); println(r.name) }`, lent},
	} {
		t.Run(c.name, func(t *testing.T) {
			rep := checkSrc(propsPrelude + holdDecls + c.decl + "\nbind main = fn(): {}\n")
			if !strings.Contains(rep.Format(), c.want) {
				t.Fatalf("want %q, got:\n%s", c.want, rep.Format())
			}
		})
	}
}
