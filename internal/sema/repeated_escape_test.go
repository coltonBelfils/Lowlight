package sema_test

import (
	"strings"
	"testing"
)

const repeatedPrelude = `
import "std/raw"

define C struct [c: raw.Cell[[int]]]
@unsafe_guarantee(Pointer, Sendable, Shareable)
define V scoped struct [at: raw.Ptr[[int]]]
bind V.target = fn(self) raw.Ptr[[int]]: self.at
bind C.view = fn(pin self) scoped V: V[at: self.c.get()]
bind later = fn(f: own cl() + Sendable): {}
bind twice = fn(f: scoped cl()): { f(); f() }
bind main = fn(): {}
bind test = fn(kp: raw.Ptr[[int]], c: bool, c_int: int) V: {
	let k = V[at: kp]
	let o = k
	{
		let src = C[c: raw.Cell[[int]].new([1])]
		let v = src.view()
		let l = k
		`

// A loop body or closure that runs again sees what its last run stored, so a borrow can't escape then
// either.
func TestRepeatedEscape(t *testing.T) {
	const later = "is run again)"
	for _, c := range []struct{ name, body, want string }{
		{"for", `for(_ in 0..2): { o = l; l = v }`, later},
		{"while", `let i = 0; while(i < 2): { i += 1; o = l; l = v }`, later},
		{"for, list", `let ol = [k]; let ll = [k]; for(_ in 0..2): { o = ll[0]; ll.clear(); ll.push(v) }; println(ol.len())`, later},
		{"through two variables", `let m = k; for(_ in 0..3): { o = m; m = l; l = v }`, later},
		{"through a variable in the body", `for(_ in 0..2): { let t = l; o = t; l = v }`, later},
		{"nested loops", `for(_ in 0..2): { for(_ in 0..1): o = l; for(_ in 0..1): l = v }`, later},
		{"return", `for(_ in 0..2): { if(c): func <- l; l = v }; func <- k`, later},
		{"detached", `for(_ in 0..2): { let t = l; later(cl(): println(t.len())); l = v }`, later},
		{"loop value", `let r = for(i in 0..2): { if(i == 1): { next <- l }; l = v; next <- k }; o = r[0]`, "outer"},
		{"closure", `twice(cl(): { &o = l; &l = v })`, later},
		{"loop in closure", `twice(cl(): { for(_ in 0..1): &o = l; &l = v })`, later},

		{"kept inside", `for(_ in 0..2): { println(l.len()); l = v }`, ""},
		{"untethered", `for(_ in 0..2): { o = l; l = k }`, ""},
		{"runs once", `for(_ in 0..2): { o = l; l = v; for <- }`, ""},
		{"fresh each time", `for(_ in 0..2): { let t = k; o = t; t = v; println(t.len()) }`, ""},
		{"closure kept inside", `twice(cl(): { println(l.len()); &l = v })`, ""},
		{"with a local type and closures", `for(_ in 0..2): { define Local struct [n: int]; let q = [Local[n: 1]]; let f = cl(x: Local) int: x.n + c_int; println(f(q[0])); l = v }`, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			rep := checkSrcWithStd(t, repeatedPrelude+c.body+"\n\t}\n\tprintln(o.len())\n\to\n}\n")
			if c.want == "" && rep.HasErrors() || c.want != "" && (!rep.HasErrors() || !strings.Contains(rep.Format(), c.want)) {
				t.Fatalf("expected %q, got:\n%s", c.want, rep.Format())
			}
		})
	}
}
