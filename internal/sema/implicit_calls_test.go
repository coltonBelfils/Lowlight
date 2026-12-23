package sema_test

import (
	"fmt"
	"testing"
)

// Methods that the compiler calls by itself count like written calls, both for the by-field rule (§7.4) and
// for what may be stored behind what (§7.6).

const implicitDecls = `
define N struct [ n: int, tags: [string], kids: [Ref[N]], ]
define P struct [ r: Ref[N], ]
define E struct [ r: Ref[N], ]
define O struct [ r: Ref[N], ]
define K struct [ r: Ref[N], ]
define C struct [ r: Ref[N], ]
define In struct [ r: Ref[N], ]
define Ok struct [ r: Ref[N], ]
bind nn = fn(n: int) N: N[n: n, tags: ["t"], kids: []]
bind wipe = fn(n: Ref[N]): n.tags.clear()
bind P.to_string = fn(self) string: { wipe(self.r); "p".copy() }
bind P.eq = fn(self, o: P) bool: true
bind E.eq = fn(self, o: E) bool: { wipe(self.r); true }
bind E.to_string = fn(self) string: "e".copy()
bind O.cmp = fn(self, o: O) int: { wipe(o.r); 0 }
bind K.eq = fn(self, o: K) bool: true
bind K.hash = fn(self) u64: { wipe(self.r); 1 }
bind C.copy = fn(self) C: { wipe(self.r); C[r: self.r] }
bind In.contains = fn(self, x: int) bool: { wipe(self.r); x == 1 }
bind Ok.to_string = fn(self) string: "${self.r.n} ${self.r.tags}"
bind Ok.eq = fn(self, o: Ok) bool: self.r.n == o.r.n
bind Ok.hash = fn(self) u64: 1
bind Ok.copy = fn(self) Ok: Ok[r: self.r]
bind show = fn(p: Printable): println(p)
bind same[T: Equatable] = fn(a: T, b: T) bool: a == b
@derive(Printable, Equatable)
define D struct [ p: P, e: E, ]
define PC struct [ r: Ref[N], ]
bind PC.to_string = fn(self) string: "pc".copy()
bind PC.copy = fn(self) PC: { wipe(self.r); PC[r: self.r] }
@derive(Printable, Equatable)
define V enum [ p: P, e: E, nothing, ]
`

func TestFieldRuleFollowsImplicitCalls(t *testing.T) {
	const same = "may be the same"
	const pre = `let a = Arena.new(); let r = a.alloc(nn(1)); let p = P[r: r]; let e = E[r: r]; let e2 = E[r: r]; let o = O[r: r]; let ok = Ok[r: r]; `
	for _, c := range []struct{ name, call, want string }{
		{"interpolation", `let s = "${p}"; println(s)`, same},
		{"interpolation of an optional", `let q?: ?P = P[r: r]; println("${q?}")`, same},
		{"interpolation of a list", `let ps = [P[r: r]]; println("${ps}")`, same},
		{"interpolation of an array", `let ps: [2: P] = [P[r: r], P[r: r]]; println("${ps}")`, same},
		{"println", `println(p)`, same},
		{"print", `print(p)`, same},
		{"println of a list", `println([P[r: r]])`, same},
		{"Printable parameter", `show(p)`, same},
		{"to_string", `println(p.to_string())`, same},
		{"==", `println(e == e2)`, same},
		{"!=", `println(e != e2)`, same},
		{"== by cmp", `let o2 = O[r: r]; println(o < o2)`, same},
		{"== of optionals", `let q?: ?E = E[r: r]; let q2?: ?E = E[r: r]; println(q? == q2?)`, same},
		{"== in a generic function", `println(same(e, e2))`, same},
		{"contains", `println([E[r: r]].contains(e))`, same},
		{"contains of an array", `let es: [2: E] = [E[r: r], E[r: r]]; println(es.contains(e))`, same},
		{"match on a value", "match(e):\n\twhen e2: println(1)\n\tdefault: println(2)\n", same},
		{"match in a container", "match(1):\n\twhen in In[r: r]: println(1)\n\tdefault: println(2)\n", same},
		{"match in a list", "match(e):\n\twhen in [E[r: r]]: println(1)\n\tdefault: println(2)\n", same},
		{"map literal", `let m = #[K[r: r]: 1]; println(m.len())`, same},
		{"set literal", `let m = #[K[r: r]]; println(m.len())`, same},
		{"set from a loop", `let m: #[K] = for(i in 0..2): K[r: r]; println(m.len())`, same},
		{"list copy", `let cs = [C[r: r]]; let ds = cs.copy(); println(ds.len())`, same},
		{"array fill", `let cs: [2: C] = [2: C[r: r]]; println(cs.len())`, same},
		{"derived to_string", `let d = D[p: P[r: r], e: E[r: r]]; println(d)`, same},
		{"derived eq", `let d = D[p: P[r: r], e: E[r: r]]; let d2 = D[p: P[r: r], e: E[r: r]]; println(d == d2)`, same},
		{"derived on an enum", `let v = V.p(P[r: r]); println(v)`, same},
		{"failed assert", `assert(e == e2, "no")`, same},

		{"second in a string", `bind q: Printable = Ok[r: r]; bind w: Printable = P[r: r]; println("${q} ${w}")`, same},
		{"copy behind an interface", `bind q: Printable = PC[r: r]; let w = q.copy(); println(1)`, same},
		{"copy of a list behind an interface", `bind q: Printable = [PC[r: r]]; let w = q.copy(); println(1)`, same},

		{"harmless", `println(ok); let s = "${ok} ${[Ok[r: r]]}"; println(s); println(ok == Ok[r: r]); let m = #[Ok[r: r]: 1]; println(m.len()); let l = [Ok[r: r]].copy(); println(l.len())`, ""},
		{"slice", `let cs = [C[r: r]]; let ds = cs[0..1]; println(ds.len())`, ""}, // doesn't copy
	} {
		body := pre + "for(x in r.tags): {\n" + c.call + "\nprintln(x) }"
		runPropCase(t, c.name, implicitDecls, body, c.want)
	}

	// The same calls after the loop are fine.
	runPropCase(t, "afterwards", implicitDecls, pre+`for(x in r.tags): println(x); println(p); println(e == e2); println("${p}")`, "")

	for _, c := range []struct{ name, call string }{
		{"map lookup", `println(m.has(k))`},
		{"map index", `println(m[k])`},
		{"map assignment", `m[K[r: r]] = 2`},
	} {
		runPropCase(t, c.name, implicitDecls, `let a = Arena.new(); let r = a.alloc(nn(1)); let m = #[K[r: r]: 1]; let k = K[r: r]; for(x in r.tags): { `+c.call+`; println(x) }; println(m.len()); println(k.r.n)`, same)
	}

	const gate = implicitDecls + `
@unsafe_guarantee(Lockable, Shareable)
define Gate struct [ p: raw.Ptr[int], r: Ref[N], ]
bind Gate.acquire = fn(self) raw.Ptr[int]: { %sself.p }
bind Gate.release = fn(self): { %s }
define Clock struct [ n: int, ]
`
	for _, c := range []struct{ name, acquire, release, want string }{
		{"acquire", "wipe(self.r); ", "", same},
		{"release", "", "wipe(self.r)", same},
		{"harmless lock", "", "", ""},
	} {
		runPropCase(t, c.name, fmt.Sprintf(gate, c.acquire, c.release), `let a = Arena.new(); let r = a.alloc(nn(1)); let g = Gate[p: unsafe raw.alloc[int](1), r: r]; for(x in r.tags): { lock(n in g): println(n); println(x) }`, c.want)
	}

	// Copies made by `?.` and by closures.
	for _, c := range []struct{ name, call, want string }{
		{"copy by ?.", `let h?: ?G = G[d: Deep[r: r, s: "s".copy()]]; if(h?.d as d): println(d.r.n)`, same},
		{"plain value by ?.", `let h?: ?H = H[c: C[r: r]]; if(h?.c as d): println(d.r.n)`, ""},
		{"closure capture", `let c = C[r: r]; let f = cl() int: c.r.n; println(f() + c.r.n)`, ""},
		{"copying a closure", `let c = C[r: r]; let f = cl() int: c.r.n; let g = f.copy(); println(f() + g())`, same},
	} {
		runPropCase(t, c.name, implicitDecls+`
define Deep struct [ r: Ref[N], s: string, ]
bind Deep.copy = fn(self) Deep: { wipe(self.r); Deep[r: self.r, s: self.s.copy()] }
define H struct [ c: C, ]
define G struct [ d: Deep, ]
`, `let a = Arena.new(); let r = a.alloc(nn(1)); for(x in r.tags): { `+c.call+`; println(x) }`, c.want)
	}

	// A parameter may be what the method's reference leads to.
	runPropCase(t, "receiver", implicitDecls+`
define Knot struct [ me?: ?Ref[Knot], tags: [string], ]
bind Knot.to_string = fn(self) string: { for(x in self.tags): { if(self.me? as m): m.tags.clear(); println(x) }; "s".copy() }
`, `let a = Arena.new(); let r = a.alloc(Knot[me?: none, tags: ["t"]]); r.me? = r; println("${*r}")`, same)
}

func TestLinksFollowImplicitCalls(t *testing.T) {
	const decls = `
define N struct [ name: string, kids: [Ref[N]], keys: #[Ref[N]: int], vals: #[int: Ref[N]], ]
bind key = fn(p: Ref[N], q: Ref[N]): { let c = p.kids[0]; c.keys[q] = 1 }
bind val = fn(p: Ref[N], q: Ref[N]): { let c = p.kids[0]; c.vals[1] = q }
define W struct [ r: Ref[N], q: Ref[N], ]
define Ok struct [ r: Ref[N], q: Ref[N], ]
bind nn = fn(s: string) N: N[name: s + "!", kids: [], keys: #[], vals: #[]]
bind deep = fn(p: Ref[N], q: Ref[N]): { let c = p.kids[0]; c.kids.push(q) }
bind W.to_string = fn(self) string: { deep(self.r, self.q); "w".copy() }
bind W.eq = fn(self, o: W) bool: { deep(self.r, o.q); true }
bind W.hash = fn(self) u64: { deep(self.r, self.q); 1 }
bind Ok.to_string = fn(self) string: self.r.name + self.q.name
bind Ok.eq = fn(self, o: Ok) bool: self.r.name == o.r.name
bind Ok.hash = fn(self) u64: 1
bind show = fn(p: Printable): println(p)
`
	const longer = "which lives longer"
	for _, c := range []struct{ name, body, want string }{
		{"interpolation", `println("${v}")`, longer},
		{"println", `println(v)`, longer},
		{"println of a list", `println([v])`, longer},
		{"Printable parameter", `show(v)`, longer},
		{"==", `println(u == v)`, longer},
		{"contains", `println([v].contains(u))`, longer},
		{"match", "match(u):\n\twhen v: println(1)\n\tdefault: println(2)\n", longer},
		{"match in a list", "match(u):\n\twhen in [v]: println(1)\n\tdefault: println(2)\n", longer},
		{"map literal", `println(#[v: 1].len())`, longer},
		{"map key", `key(m, q)`, longer},
		{"map value", `val(m, q)`, longer},
		{"harmless", `let x = Ok[r: m, q: q]; println(x); println("${[x]}"); println(x == Ok[r: m, q: q]); println(#[x: 1].len())`, ""},
	} {
		runPropCase(t, c.name, decls, `let o = Arena.new(); let n = o.alloc(nn("n")); { let i = Arena.new(); let m = i.alloc(nn("m")); m.kids.push(n); let q = i.alloc(nn("q")); let u = W[r: m, q: q]; let v = W[r: m, q: q]
`+c.body+`
println(u.r.name + v.r.name) }; for(k in n.kids): println(k.name)`, c.want)
	}
}
