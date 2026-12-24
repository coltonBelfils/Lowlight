package tests

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"lowlight/internal/driver"
)

// Destructors run as often, and in the same order, at compile time as at run time.
func TestComptimeDrops(t *testing.T) {
	t.Parallel()
	comptimeAgrees(t, "comptime_drops", `define D struct [n: int, tag: string, log: Ref[[int]]]
const D.drop = fn(&self): self.log.push(self.n)
const mk = fn(log: Ref[[int]], n: int) D: D[n: n, tag: "t", log: log]
const run = fn(f: scoped cl()): f()
const logged = fn(f: fn(log: Ref[[int]])) string: {
	let log: [int] = []
	{ f(&log) }
	"$log"
}
`, []comptimeCase{
		{`logged(fn(l: Ref[[int]]): { let ds = [mk(l, 1), mk(l, 2)] })`, "[2, 1]"},
		{`logged(fn(l: Ref[[int]]): { let ds = [mk(l, 1), mk(l, 2)]; ds[0].n = 5 })`, "[2, 5]"},
		{`logged(fn(l: Ref[[int]]): { let ds = [mk(l, 1), mk(l, 2)]; ds[0] = mk(l, 3) })`, "[1, 2, 3]"},
		{`logged(fn(l: Ref[[int]]): { let ds = [mk(l, 1), mk(l, 2)]; ds[0].tag += "y" })`, "[2, 1]"},
		{`logged(fn(l: Ref[[int]]): { let ds: [2: D] = [mk(l, 1), mk(l, 2)]; ds[0].n = 5; ds[1] = mk(l, 3) })`, "[2, 3, 5]"},
		{`logged(fn(l: Ref[[int]]): { let ds = [mk(l, 1)]; ds[0], ds[0] = unpack +[mk(l, 3), mk(l, 4)] })`, "[1, 3, 4]"},
		{`logged(fn(l: Ref[[int]]): { let ds = [[mk(l, 1)], [mk(l, 2)]]; ds[0][0].n = 7; ds[1] = [mk(l, 3)] })`, "[2, 3, 7]"},
		{`logged(fn(l: Ref[[int]]): { let ds = [+[mk(l, 1), 1]]; ds[0].1 = 7; ds[0].0 = mk(l, 3) })`, "[1, 3]"},
		{`logged(fn(l: Ref[[int]]): { let d = mk(l, 1); run(cl(): { (own d).n = 5 }) })`, "[5]"},
		{`logged(fn(l: Ref[[int]]): { let ds = [mk(l, 1)]; run(cl(): (own ds).push(mk(l, 2))) })`, "[2, 1]"},
		{`logged(fn(l: Ref[[int]]): { let ds = [mk(l, 1)]; let f = cl() int: ds.len(); f(); f() })`, "[1]"},
		{`logged(fn(l: Ref[[int]]): { let a = mk(l, 1); let b = mk(l, 2); let f = cl() int: b.n + a.n; f() })`, "[1, 2]"},
		{`logged(fn(l: Ref[[int]]): { let ds: [D] = List[D].with_capacity(4); { let _ = ds.len() } })`, "[]"},
		{`logged(fn(l: Ref[[int]]): { let ds = [mk(l, 1), mk(l, 2), mk(l, 3)]; let _ = ds.remove(0); let more = [own ds, [mk(l, 4)]]; more[1].clear() })`, "[4, 3, 2, 1]"},
		{`{ let ms = [#["c": 1]]; ms[0]["x"] = 2; "$ms" }`, "[#[c: 1, x: 2]]"},
	})
}

// The compile-time evaluator finds the function in a container that is called.
func TestComptimeCallsThroughIndexes(t *testing.T) {
	t.Parallel()
	comptimeAgrees(t, "comptime_calls_through_indexes", "", []comptimeCase{
		{`{ let fs = [fn(n: int) int: n + 1, fn(n: int) int: n * 2]; let i = 1; "${fs[i](4)} ${fs[0](4)}" }`, "8 5"},
		{`{ let n = 4; let fs = [cl() int: n]; "${fs[0]()}" }`, "4"},
		{`{ let fs: [1: fn() int] = [fn() int: 3]; "${fs[0]()}" }`, "3"},
		{`{ let fs = #["a": fn() int: 3]; "${fs["a"]()}" }`, "3"},
		{`{ let fs = +[[[fn() int: 3]], 1]; "${fs.0[0][0]()}" }`, "3"},
	})
}

// What a statement makes and only reads lives until the end of the statement, and is dropped once.
func TestComptimeTemporaries(t *testing.T) {
	t.Parallel()
	comptimeLogsAgree(t, "comptime_temporaries", `define D struct [n: int, xs: [int]]
CONST D.drop = fn(&self): say("~${self.n}")
CONST D.num = fn(self) int: self.n
CONST D.set = fn(&self, n: int): { self.n = n }
CONST D.add = fn(self, o: D) D: D[n: self.n + o.n, xs: []]
CONST mk = fn(n: int) D: D[n: n, xs: [n]]
CONST may = fn(d: own D) ?D: d
CONST num = fn(d: D) int: d.n
CONST same = fn(d: D) scoped(d) D: d
CONST early = fn() int: { let d = mk(1); func <- d.n + num(mk(2)) }
`, []comptimeLog{
		{"1 ~1 end", `say("${same(mk(1)).xs[0]}")`},
		{"1 ~1 end", `say("${num(same(same(mk(1))))}")`},
		{"1 ~1 end", `say("${mk(1).n}")`},
		{"1 ~1 end", `say("${mk(1).num()}")`},
		{"1 ~1 end", `say("${[mk(1)][0].n}")`},
		{"2 ~2 ~1 end", `say("${[mk(1), mk(2)][1].n}")`},
		{"3 ~2 ~1 end", `say("${num(mk(1)) + num(mk(2))}")`},
		{"3 ~2 ~1 end", `say("${mk(1).n + mk(2).n}")`},
		{"~1 1 end", `let x = num(mk(1)); say("$x")`},
		{"~1 1 end", `let x = { num(mk(1)) }; say("$x")`},
		{"~1 5 end", `let x = if(num(mk(1)) == 1): 5 else: 6; say("$x")`},
		{"~2 mid ~1 3 end", `let x = num(mk(1)) + { let y = num(mk(2)); say("mid"); y }; say("$x")`},
		{"~2 ~1 true end", `let ok = num(mk(1)) == 1 and num(mk(2)) == 2; say("$ok")`},
		{"~1 false end", `let ok = num(mk(1)) == 2 and num(mk(2)) == 2; say("$ok")`},
		{"~2 ~1 12 end", `let s = "${mk(1).n}${num(mk(2))}"; say("$s")`},
		{"~1 yes end", `if(num(mk(1)) == 1): say("yes")`},
		{"~1 yes end", `if(mk(1).n == 1): say("yes")`},
		{"1 ~1 end", `if(may(mk(1)) as d): say("${d.n}")`},
		{"1 ~1 end", `for(x in mk(1).xs): say("$x")`},
		{"1 ~1 end", `for(x in same(mk(1)).xs): say("$x")`},
		{"1 2 ~2 ~1 end", `for(d in [mk(1), mk(2)]): say("${d.n}")`},
		{"~0 it ~1 it ~2 end", `let i = 0; for(num(mk(i)) < 2): { i += 1; say("it") }`},
		{"yes ~1 end", "match(mk(1).xs):\n\t\tdefault: say(\"yes\")\n"},
		{"yes ~1 end", "match(may(mk(1))):\n\t\tdefault: say(\"yes\")\n"},
		{"~1 yes end", "match(num(mk(1))):\n\t\tdefault: say(\"yes\")\n"},
		{"~1 1 end", `let x = 0; x += num(mk(1)); say("$x")`},
		{"~1 ~2 3 end ~3", `let d = mk(1); d += mk(2); say("${d.n}")`},
		{"~2 ~1 3 end ~3", `let d = mk(1) + mk(2); say("${d.n}")`},
		{"~2 ~1 2 end", `let xs = [0, 0]; xs[num(mk(1))] = num(mk(2)); say("${xs[1]}")`},
		{"~2 2 end ~2", `let d = mk(1); d.set(num(mk(2))); say("${d.n}")`},
		{"~2 ~1 3 end", `let x = early(); say("$x")`},
		{"~1 ~2 end", `mk(1); mk(2)`},
		{"~2 ~1 end", `may(D[n: num(mk(1)) + 1, xs: []])`},
		{"~1 end", `{ mk(1) }`},
		{"~3 ~1 end", `if(num(mk(3)) == 1): mk(2) else: { mk(1) }`},
		{"~1 ~2 end", `for(i in 1..3): mk(i)`},
		{"~1 end", `for(i in 0..0): mk(i) else: mk(1)`},
		{"~1 end", `let f = fn(): mk(1); f()`},
		{"~1 end", "match(1):\n\t\tdefault: mk(1)\n"},
	})
}

// Nobody but its owner drops a value that a method lends.
func TestComptimeLentValues(t *testing.T) {
	t.Parallel()
	comptimeLogsAgree(t, "comptime_lent", `define D struct [n: int]
CONST D.drop = fn(&self): say("~${self.n}")
define Dir struct [ds: [D]]
CONST Dir.at = fn(self, i: int) scoped D: self.ds[i]
CONST Dir.may = fn(self, i: int) scoped ?D: if(i < self.ds.len()): self.ds[i] else: none
CONST num = fn(d: D) int: d.n
CONST same = fn(d: D) scoped(d) D: d
CONST dir = fn() Dir: Dir[ds: [D[n: 1], D[n: 2]]]
`, []comptimeLog{
		{"1 end ~2 ~1", `let d = dir(); say("${num(d.at(0))}")`},
		{"1 end ~2 ~1", `let d = dir(); say("${num(same(d.at(0)))}")`},
		{"end ~2 ~1", `let d = dir(); num(d.at(0))`},
		{"end ~2 ~1", `let d = dir(); d.at(0)`},
		{"end ~2 ~1", `let d = dir(); same(d.at(0))`},
		{"end ~2 ~1", `let d = dir(); { d.at(0) }`},
		{"end ~2 ~1", `let d = dir(); if(d.ds.len() == 2): d.at(0) else: { d.at(1) }`},
		{"end ~2 ~1", `let d = dir(); for(i in 0..2): d.at(i)`},
		{"end ~2 ~1", "let d = dir()\n\tmatch(1):\n\t\tdefault: d.at(0)\n"},
		{"2 end ~2 ~1", `let d = dir(); if(d.may(1) as o): say("${o.n}")`},
		{"1 2 end ~2 ~1", `let d = dir(); for(x in d.ds): say("${num(x)}")`},
		{"1 ~2 ~1 end", `say("${num(dir().at(0))}")`},
		{"1 ~2 ~1 end", `if(dir().may(0) as o): say("${o.n}")`},
	})
}

// A part that is moved out of a value belongs to its new owner; the other parts are dropped at the move.
func TestComptimeMovedParts(t *testing.T) {
	t.Parallel()
	comptimeLogsAgree(t, "comptime_moved_parts", `define D struct [n: int]
CONST D.drop = fn(&self): say("~${self.n}")
CONST mk = fn(n: int) D: D[n: n]
define H struct [a: D, b: D, xs: [D]]
CONST mkh = fn() H: H[a: mk(1), b: mk(2), xs: [mk(3)]]
CONST H.first = fn(own self) D: self.a
CONST H.list = fn(own self) [D]: self.xs
CONST part[T] = fn(t: own T) D: {
	comptime for(f in comp.fields_of[T]()): comptime if(f.name == "b"): func <- own t.field(f)
	mk(9)
}
define W [D]
CONST W.un = fn(own self) [D]: self.underlying()
`, []comptimeLog{
		{"~3 ~2 1 end ~1", `let d = mkh().first(); say("${d.n}")`},
		{"~2 ~1 1 end ~3", `let l = mkh().list(); say("${l.len()}")`},
		{"~3 ~2 1 end ~1", `let h = mkh(); let d = own h.a; say("${d.n}")`},
		{"~3 ~1 2 end ~2", `let d = part(mkh()); say("${d.n}")`},
		{"~2 ~1 1 end ~3", `let h = mkh(); let l = own h.xs; say("${l.len()}")`},
		{"~3 ~2 1 end ~1", `let d = mkh().a; say("${d.n}")`},
		{"1 end ~1", `let l = W([mk(1)]).un(); say("${l.len()}")`},
		{"1 end ~1", `let l = own W([mk(1)]).underlying(); say("${l.len()}")`},
		{"1 end ~1", `let w = W([mk(1)]); let l = own w.underlying(); say("${l.len()}")`},
	})
}

// A copy shares nothing with what it was copied from.
func TestComptimeCopies(t *testing.T) {
	t.Parallel()
	comptimeAgrees(t, "comptime_copies", `@derive(Copyable)
define S struct [xs: [int], name: string]
define E enum [one: [int], none_]
const e = fn() E: E.one([1, 2])
`, []comptimeCase{
		{`{ let t: [2: [int]] = [[1], [2]]; { let u = t.copy(); u[0].push(3) }; "${t[0]}" }`, "[1]"},
		{`{ let t: [2: [int]] = [[1], [2]]; let n = t.copy()[1].len(); "$n ${t[1]}" }`, "1 [2]"},
		{`{ let t: [1: string] = ["ab"]; t[0].push("c"); { let u = t.copy(); u[0].push("d") }; "${t[0]}" }`, "abc"},
		{`{ let t: [1: S] = [S[xs: [1], name: "a"]]; { let u = t.copy(); u[0].xs.push(4) }; "${t[0].xs}" }`, "[1]"},
		{`{ let t: [2: [int]] = [[1], [2]]; { let u = t.get(0) ?? [9]; u.push(3) }; "${t[0]}" }`, "[1]"},
		{`{ let t: [2: [int]] = [[1], [2]]; let u = t[0..1]; u[0].push(3); "$u ${t[0]}" }`, "[[1, 3]] [1]"},
		{`{ let t = [[1], [2]]; let u = t[0..1]; u[0].push(3); "$u ${t[0]}" }`, "[[1, 3]] [1]"},
		{`{ let t = ["a${1}", "b${2}"]; { let u = t[0..1]; u[0].push("x") }; "$t" }`, "[a1, b2]"},
		{`{ let o?: ?[1: [int]] = [[1]]; { let p? = o?.copy(); if(&p?): p[0].push(2) }; if(o?): "${o[0]}" else: "" }`, "[1]"},
		{`{ let o?: ?S = S[xs: [1], name: "a"]; { let l? = o?.xs; if(&l?): l.push(2) }; if(o?): "${o.xs}" else: "" }`, "[1]"},
		{`{ let o?: ?S = S[xs: [1], name: "a"]; let n = o?.xs.len() ?? 0; "$n ${o?.name ?? "none"} ${o?.name ?? "none"}" }`, "1 a a"},
		{`{ let x = [1]; let f = cl() int: x.len(); let n = { let g = f.copy(); g() }; "$n ${f()}" }`, "1 1"},
		{`{ let x = [1]; let f = cl() [int]: x.copy(); { let g = f.copy(); let y = g(); y.push(2) }; "${f()}" }`, "[1]"},
	})
}

// if(&x?) changes the value in x.
func TestComptimeIfChangesOptional(t *testing.T) {
	t.Parallel()
	comptimeAgrees(t, "comptime_if_mut", `const bump = fn(x?: &?int): { if(&x?): { x += 5 } }
define Holder struct [n?: ?int]
`, []comptimeCase{
		{`{ let o?: ?int = 1; bump(&o?); "${o? ?? 0}" }`, "6"},
		{`{ let o?: ?int = none; bump(&o?); "${o? ?? 0}" }`, "0"},
		{`{ let h = Holder[n?: 1]; if(&h.n? as n): n += 5; "${h.n? ?? 0}" }`, "6"},
		{`{ let h = Holder[n?: 1]; bump(&h.n?); "${h.n? ?? 0}" }`, "6"},
		{`{ let o?: ?[int] = [1]; if(&o?): o.push(2); if(o?): "$o" else: "" }`, "[1, 2]"},
		{`{ let o?: ?int = 1; if(&o?): o += 2; if(o?): "$o" else: "" }`, "3"},
		{`{ let o?: ?int = none; if(&o?): o += 2 else: o? = 7; if(o?): "$o" else: "" }`, "7"},
	})
}

// A pattern takes a payload from where the subject is, and only when its arm runs.
func TestComptimeMatchPayloads(t *testing.T) {
	t.Parallel()
	comptimeLogsAgree(t, "comptime_match", `define D struct [n: int]
CONST D.drop = fn(&self): say("~${self.n}")
CONST D.same = fn(self, o: D) bool: self.n == o.n
CONST mk = fn(n: int) D: D[n: n]
CONST num = fn(d: D) int: d.n
CONST eat = fn(d: own D): say("ate ${d.n}")
define E enum [one: D, two: +[D, D], three]
CONST may = fn(n: int) E: if(n == 1): E.one(mk(1)) else if(n == 2): E.two(+[mk(2), mk(3)]) else: E.three
define H struct [e: E, d: D]
CONST mkh = fn() H: H[e: may(1), d: mk(9)]
`, []comptimeLog{
		{"1 ~1 end", "match(may(1)):\n\t\twhen one(own d): say(\"${d.n}\")\n\t\tdefault: {}"},
		{"2 ~3 ~2 end", "match(may(2)):\n\t\twhen two(own t): say(\"${t.0.n}\")\n\t\tdefault: {}"},
		{"1 ~1 end", "let e = may(1)\n\tmatch(e):\n\t\twhen one(own d): say(\"${d.n}\")\n\t\tdefault: {}"},
		{"ate 1 ~1 end", "let e = may(1)\n\tmatch(e):\n\t\twhen one(own d): eat(own d)\n\t\tdefault: {}"},
		{"no end ~3 ~2", "let e = may(2)\n\tmatch(e):\n\t\twhen one(own d): say(\"${d.n}\")\n\t\tdefault: say(\"no\")"},
		{"1 end ~1", "let e = may(1)\n\tmatch(own e):\n\t\twhen one(d): say(\"${d.n}\")\n\t\tdefault: {}"},
		{"1 ~1 end", "let e = may(1)\n\tmatch(own e):\n\t\twhen one(own d): say(\"${d.n}\")\n\t\tdefault: {}"},
		{"no end ~3 ~2", "let e = may(2)\n\tmatch(own e):\n\t\twhen one(own d): say(\"${d.n}\")\n\t\tdefault: say(\"no\")"},
		{"1 ~1 end ~9", "let h = mkh()\n\tmatch(own h.e):\n\t\twhen one(own d): say(\"${d.n}\")\n\t\tdefault: {}"},
		{"no end ~9 ~1", "let h = mkh()\n\tmatch(own h.e):\n\t\twhen two(own d): {}\n\t\tdefault: say(\"no\")"},
		{"1 ~1 ~9 end", "match(mkh().e):\n\t\twhen one(own d): say(\"${d.n}\")\n\t\tdefault: {}"},
		{"no ~9 ~1 end", "match(mkh().e):\n\t\twhen two(own d): {}\n\t\tdefault: say(\"no\")"},
		{"1 ~1 ~9 end", "match(own mkh().e):\n\t\twhen one(own d): say(\"${d.n}\")\n\t\tdefault: {}"},
		{"1 ~9 ~1 end", "match(own mkh().e):\n\t\twhen one(d): say(\"${d.n}\")\n\t\tdefault: {}"},
		{"no end ~1", "let e = may(1)\n\tmatch(e, 3):\n\t\twhen one(own d), 4: say(\"${d.n}\")\n\t\tdefault: say(\"no\")"},
		{"1 ~1 end", "let e = may(1)\n\tmatch(e, 3):\n\t\twhen one(own d), 3: say(\"${d.n}\")\n\t\tdefault: say(\"no\")"},
		{"11 ~1 ~1 end", "match(may(1), may(1)):\n\t\twhen one(own d), one(e): say(\"${d.n}${e.n}\")\n\t\tdefault: say(\"no\")"},
		{"~1 5 end ~5", "let e = may(1)\n\tmatch(&e):\n\t\twhen one(&d): { d = mk(5); say(\"${d.n}\") }\n\t\tdefault: {}"},
		{"4 end ~4", "let e = may(1)\n\tmatch(&e):\n\t\twhen one(&d): { d.n = 4; say(\"${d.n}\") }\n\t\tdefault: {}"},
		{"~1 5 end ~3 ~2 ~5", "let es = [may(1), may(2)]\n\tmatch(&es[0]):\n\t\twhen one(&d): { d = mk(5); say(\"${d.n}\") }\n\t\tdefault: {}"},
		{"~1 5 end ~9 ~5", "let h = mkh()\n\tmatch(&h.e):\n\t\twhen one(&d): { d = mk(5); say(\"${d.n}\") }\n\t\tdefault: {}"},
		{"~3 same ~3 end", "match(mk(3)):\n\t\twhen same(mk(3)): say(\"same\")\n\t\tdefault: say(\"no\")"},
		{"~2 ~3 same ~3 end", "match(mk(3)):\n\t\twhen same(mk(2)), same(mk(3)): say(\"same\")\n\t\tdefault: say(\"no\")"},
		{"~1 ~2 b end", "match:\n\t\twhen num(mk(1)) == 2: say(\"a\")\n\t\twhen num(mk(2)) == 2: say(\"b\")\n\t\tdefault: say(\"no\")"},
	})
}

type comptimeLog struct{ want, body string }

// comptimeLogsAgree checks what each body says, with say("..."), at compile time and at run time.
// decls uses CONST for the functions, which run at both.
func comptimeLogsAgree(t *testing.T, name, decls string, cases []comptimeLog) {
	t.Helper()
	src, atCompile, atRun := decls+"CONST done = fn(): say(\"--\")\n", "", ""
	for i, c := range cases {
		src += fmt.Sprintf("CONST case%d = fn(): {\n\t%s\n\tsay(\"end\")\n}\n", i, c.body)
		atCompile += fmt.Sprintf("\tcomptime { case%d() }\n\tcomptime { done() }\n", i)
		atRun += fmt.Sprintf("\tcase%d()\n\tdone()\n", i)
	}
	_, notes, err := driver.Check(driver.Options{
		EntryPath:   filepath.Join(t.TempDir(), name+".ll"),
		SrcOverride: strings.NewReplacer("CONST", "@comptime_only const", "say(", "comp.log(").Replace(src) + "bind main = fn(): {\n" + atCompile + "}\n",
		ProjectRoot: projectRoot(t),
	})
	if err != nil {
		t.Fatalf("at compile time: %v", err)
	}
	var said []string
	for _, line := range strings.Split(notes, "\n") {
		if _, msg, ok := strings.Cut(line, " note: "); ok {
			said = append(said, msg)
		}
	}
	compiled := strings.Split(strings.Join(said, " "), "--")
	ran := strings.Split(strings.Join(strings.Fields(runInlineStrict(t, name,
		strings.NewReplacer("CONST", "bind", "say(", "println(").Replace(src)+"bind main = fn(): {\n"+atRun+"}\n", false)), " "), "--")
	if len(compiled) <= len(cases) || len(ran) <= len(cases) {
		t.Fatalf("missing output: %q %q", compiled, ran)
	}
	for i, c := range cases {
		if atCompile, atRun := strings.TrimSpace(compiled[i]), strings.TrimSpace(ran[i]); atCompile != c.want || atRun != c.want {
			t.Errorf("%s\nat compile time: %s\nat run time:     %s\nwant:            %s", c.body, atCompile, atRun, c.want)
		}
	}
}

type comptimeCase struct{ expr, want string }

// comptimeAgrees checks the string that each expression gives, at compile time and at run time.
func comptimeAgrees(t *testing.T, name, decls string, cases []comptimeCase) {
	t.Helper()
	src, main := decls, ""
	for i, c := range cases {
		f := name + "_" + string(rune('a'+i/26)) + string(rune('a'+i%26))
		src += "const " + f + " = fn() string: " + c.expr + "\nconst " + strings.ToUpper(f) + " = " + f + "()\n"
		main += "\tprintln(" + strings.ToUpper(f) + ")\n\tprintln(" + f + "())\n"
	}
	got := strings.Split(runInlineStrict(t, name, src+"bind main = fn(): {\n"+main+"}\n", false), "\n")
	for i, c := range cases {
		if 2*i+1 >= len(got) {
			t.Fatalf("missing output for %s", c.expr)
		}
		if got[2*i] != c.want || got[2*i+1] != c.want {
			t.Errorf("%s\nat compile time: %s\nat run time:     %s\nwant:            %s", c.expr, got[2*i], got[2*i+1], c.want)
		}
	}
}

// The memory of a list that ended can be used again, also that of the strings and lists in it.
func TestComptimeListsFreeTheirMemory(t *testing.T) {
	t.Parallel()
	comptimeAgrees(t, "comptime_lists_free", `@comptime_limit(memory: 200000)
const churn = fn() int: {
	let sum = 0
	for(i in 0..100): {
		let xs = [[i, i + 1], List[int].with_capacity(500)]
		let long = ""
		for(_ in 0..50): long += "0123456789"
		let words = [own long, "b"]
		let bytes = List[u8].filled(1000, 1)
		sum += xs.len() + words.len() + bytes.len()
	}
	sum
}
`, []comptimeCase{{`"${churn()}"`, "100400"}})
}
