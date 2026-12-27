package tests

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// The value notes when it is made ("+a") and when it is destroyed ("-a").
const dropTableDecls = `
define T struct [log: Ref[string], c: string]
const T.drop = fn(&self): self.log.push("-" + self.c + " ")
const T.copy = fn(self) T: mk(self.log, self.c + "c")
const T.name = fn(self) string: self.c.copy()
const T.give = fn(own self) T: self
const mk = fn(l: Ref[string], c: string) T: { let t = T[log: l, c: c.copy()]; l.push("+" + t.c + " "); t }
define H struct [a: T, b: T]
define Outer struct [n: int, h: H]
define D T
const D.drop = fn(&self): self.underlying().log.push("d ")
define E enum [one: T, both: +[T, T], empty]
define R result [value: T, fail: T]
const some = fn(l: Ref[string]) ?T: mk(l, "a")
const nothing = fn(l: Ref[string]) ?T: { l.push("n "); none }
const gives = fn(l: Ref[string]) R: R.value(mk(l, "a"))
const fails = fn(l: Ref[string]) R: R.fail(mk(l, "f"))
const pass = fn(t: own T) T: t
const early = fn(l: Ref[string], t: own T) T: { let _k = mk(l, "k"); if (l.len() > 0): func <- t; mk(l, "m") }
const take = fn(t: own T): t.log.push("in ")
const take2 = fn(l: Ref[string], t: own T, _u: own T): l.push("in " + t.c + " ")
const look = fn(t: T): t.log.push("see " + t.c + " ")
const maybe = fn(t?: own ?T) ?T: t?
`

// Ways to get a T: statements to run first, and the expression.
var dropTableSources = []struct{ name, before, expr string }{
	{"call", "", `mk(p, "a")`},
	{"literal", "", `T[log: p, c: "a"]`},
	{"block", "", `{ let t = mk(p, "a"); t }`},
	{"block_with_local", "", `{ let _k = mk(p, "k"); mk(p, "a") }`},
	{"if", "", `(if (p.len() >= 0): mk(p, "a") else: mk(p, "b"))`},
	{"match", "", `(match (p.len()): when 1000: mk(p, "b") default: mk(p, "a"))`},
	{"some", "", `(some(p) ?? mk(p, "b"))`},
	{"none", "", `(nothing(p) ?? mk(p, "b"))`},
	{"success", "", `(gives(p) ?? mk(p, "b"))`},
	{"failure", "", `(fails(p) ?? mk(p, "b"))`},
	{"variable", `let v = mk(p, "a")`, `{ own v }`},
	{"field", `let h = H[a: mk(p, "a"), b: mk(p, "b")]`, `{ own h.a }`},
	{"element", "", `+[mk(p, "a"), mk(p, "b")].1.copy()`},
	{"popped", `let xs = [mk(p, "a"), mk(p, "b")]`, `(xs.pop() ?? mk(p, "x"))`},
	{"copied", `let v = mk(p, "a")`, `v.copy()`},
	{"copied_from_list", `let xs = [mk(p, "a"), mk(p, "b")]`, `xs[1].copy()`},
	{"copied_from_temporary", "", `H[a: mk(p, "a"), b: mk(p, "b")].b.copy()`},
	{"passed", "", `pass(mk(p, "a"))`},
	{"given", "", `mk(p, "a").give()`},
	{"returned_early", "", `early(p, mk(p, "a"))`},
}

// Places for one, with % for the expression, and ^ for the statements if they don't go first.
var dropTableSinks = []struct{ name, use string }{
	{"let", `let x = %; look(x)`},
	{"unused", `let _x = %; p.push("then ")`},
	{"thrown_away", `let _ = %; p.push("then ")`},
	{"replaces_variable", `let x = mk(p, "z"); x = %; look(x)`},
	{"replaces_field", `let y = H[a: mk(p, "y"), b: mk(p, "z")]; y.b = %; look(y.a)`},
	{"replaces_nested_field", `let y = Outer[n: 1, h: H[a: mk(p, "y"), b: mk(p, "z")]]; y.h.a = %; look(y.h.b)`},
	{"replaces_element", `let ys = [mk(p, "y"), mk(p, "z")]; ys[1] = %; look(ys[0])`},
	{"replaces_optional", `let o?: ?T = mk(p, "z"); o? = %; p.push("then ")`},
	{"fills_moved_variable", `let x = mk(p, "z"); take(own x); x = %; look(x)`},
	{"through_reference", `let x = mk(p, "z"); { let r = &x; *r = % } look(x)`},
	{"struct", `let y = H[a: mk(p, "y"), b: %]; look(y.b)`},
	{"struct_first", `let y = H[a: %, b: mk(p, "y")]; look(y.b)`},
	{"tuple", `let y = +[%, mk(p, "y")]; look(y.0)`},
	{"list", `let ys = [mk(p, "y"), %]; look(ys[1])`},
	{"pushed", `let ys = [mk(p, "y")]; ys.push(%); look(ys[1])`},
	{"optional", `let o?: ?T = %; if (o? as t): look(t)`},
	{"optional_argument", `let o? = maybe(%); p.push("then ")`},
	{"distinct", `let _d = D(%); p.push("then ")`},
	{"enum", `let e = E.one(%); match (e): when E.one(t): look(t) default: {}`},
	{"enum_pair", `let e = E.both(+[%, mk(p, "y")]); match (e): when E.both(t): look(t.1) default: {}`},
	{"result", `let r! = R.value(%); p.push("then ")`},
	{"map", `let m = #["k": mk(p, "y")]; m["k"] = %; p.push("then ")`},
	{"moved_in", `take(%); p.push("then ")`},
	{"moved_in_first", `take2(p, %, mk(p, "y")); p.push("then ")`},
	{"moved_in_second", `take2(p, mk(p, "y"), %); p.push("then ")`},
	{"looked_at", `look(%); p.push("then ")`},
	{"receiver", `p.push((%).name() + " ")`},
	{"field_of_temporary", `p.push((%).c + " ")`},
	{"interpolated", `p.push("${(%).name()} ")`},
	{"compared", `if ((%).c == mk(p, "y").c): p.push("same ") else: p.push("other ")`},
	{"loop", `for (t in [%, mk(p, "y")]): look(t)`},
	{"loop_left", `for (t in [%, mk(p, "y")]): { look(t); for <- }`},
	{"in_loop", `for (i in 0..2): { if (i == 1): { ^
let x = %; look(x) } }`},
	{"captured", `let q = %; let f = cl(): look(q); f(); p.push("then ")`},
	{"block_result", `let x = { let _j = mk(p, "j"); % }; look(x)`},
	{"swapped", `let x = %; let y = mk(p, "y"); let z = own x; x = own y; look(x); look(z)`},
}

// Every value is destroyed once, at the same point, with both backends and at compile time.
func TestDropsAgreeThreeWays(t *testing.T) {
	t.Parallel()
	for _, src := range dropTableSources {
		t.Run(src.name, func(t *testing.T) {
			t.Parallel()
			var names []string
			decls := dropTableDecls
			for _, sink := range dropTableSinks {
				body := strings.Replace(sink.use, "%", src.expr, 1)
				if strings.Contains(body, "^") {
					body = strings.Replace(body, "^", src.before, 1)
				} else {
					body = src.before + "\n" + body
				}
				decls += fmt.Sprintf("const to_%s = fn() string: { let l = \"\"; { let p = &l\n%s\n} l }\n", sink.name, body)
				names = append(names, "to_"+sink.name)
			}
			for f, log := range runThreeWays(t, src.name, decls, names) {
				checkDroppedOnce(t, f, log, src.name == "literal")
			}
		})
	}
}

// checkDroppedOnce checks that log, which function f returned, has a "-x" for each "+x". One "-a" is of a
// value that nothing noted the making of if unnoted.
func checkDroppedOnce(t *testing.T, f, log string, unnoted bool) {
	t.Helper()
	var made, gone []string
	for _, w := range strings.Fields(log) {
		if c, ok := strings.CutPrefix(w, "+"); ok {
			made = append(made, c)
		} else if c, ok := strings.CutPrefix(w, "-"); ok {
			gone = append(gone, c)
		}
	}
	if unnoted {
		made = append(made, "a")
	}
	slices.Sort(made)
	slices.Sort(gone)
	if !slices.Equal(made, gone) {
		t.Errorf("%s: made %v, destroyed %v: %s", f, made, gone, log)
	}
}
