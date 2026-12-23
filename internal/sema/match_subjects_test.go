package sema_test

import "testing"

// What a `match` compares stays borrowed until its patterns have found an arm.
func TestMatchSubjectsAreBorrowed(t *testing.T) {
	const decls = `
define E enum [ s: string, i: int, ]
define F enum [ a: int, b: int, ]
bind grow = fn(xs: &[int]) int: { xs.push(1); 1 }
bind grow_f = fn(xs: &[F]) int: { xs.push(F.a(1)); 1 }
bind clear = fn(xs: &[string]) string: { xs.clear(); "a" }
bind eat = fn(xs: own [string]) string: "a"
`
	const pre = `let xs = ["a" + "b"]; let ns = [1, 2]; let fs = [F.a(1)]; `
	const borrowed = `while it is borrowed`
	for _, c := range []struct{ name, body, want string }{
		{"pattern", `match(xs[0]): when { xs.clear(); "q" }: println(1) default: println(2)`, borrowed},
		{"pattern, call", `match(xs[0]): when { clear(&xs) }: println(1) default: println(2)`, borrowed},
		{"later pattern", `match(xs[0]): when "a": println(0) when "b", { clear(&xs) }: println(1) default: println(2)`, borrowed},
		{"moved in a pattern", `match(xs[0]): when { eat(own xs) }: println(1) default: println(2)`, "xs"},
		{"in", `match(xs[0]): when in { xs.clear(); ["q"] }: println(1) default: println(2)`, borrowed},
		{"method", `match(xs[0]): when starts_with(clear(&xs)): println(1) default: println(2)`, borrowed},
		{"later subject", `match(xs[0], { xs.clear(); 1 }): when "q", 1: println(1) default: println(2)`, borrowed},
		{"number changed through a binding", `match(fs[0], grow_f(&fs)): when a(&x), 1: { x = 2 } default: println(2)`, borrowed},
		{"number changed through a binding, pattern", `match(fs[0], 1): when a(&x), { fs.clear(); 1 }: { x = 2 } default: println(2)`, borrowed},

		{"number", `match(ns[0], grow(&ns)): when 1, 1: println(1) default: println(2)`, ""},
		{"number, pattern", `match(ns[0]): when { grow(&ns) }: println(1) default: println(2)`, ""},
		{"number in a payload", `match(fs[0], grow_f(&fs)): when a(x), 1: println(x) default: println(2)`, ""},
		{"body", `match(xs[0]): when "a": xs.clear() default: xs.push("z")`, ""},
		{"change of the subject", `match(fs[0]): when a(&x): { x = 2 } default: println(2)`, ""},
		{"given away", `let e = E.s("a" + "b"); match(own e): when s(x): println(x) default: println(2)`, ""},
		{"moved out", `let e = E.s("a" + "b"); match(e): when s(own x): println(x) default: println(2)`, ""},
		{"reading it", `match(xs[0]): when { xs[0].copy() }: println(1) when in xs: println(2) default: println(3)`, ""},
	} {
		runPropCase(t, c.name, decls, pre+c.body, c.want)
	}
}
