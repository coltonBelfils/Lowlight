package sema_test

import "testing"

// The right side of an assignment runs before the target, which is written before it.
func TestAssignmentOrder(t *testing.T) {
	const decls = `
define N struct [xs: [string], ns: [int], o: string]
bind take = fn(v: own [int]) int: v.len()
bind take_str = fn(v: own [int]) string: "${v.len()}"
bind maybe = fn(v: own [int]) ?int: v.get(0)
bind two = fn(v: own [int]) +[int, int]: +[v.len(), 1]
bind grow = fn(s: &string) int: { s.push("x"); 0 }
bind show = fn(s: string) string: "<$s>"
bind grow_n = fn(n: Ref[N]) int: { n.o.push("x"); 0 }
bind lend = fn(s: string, n: int) scoped(s) string: { println(n); s }
`
	const vars = "let xs = [1, 2, 3]; let ss = [\"a\", \"b\"]; let v = [1, 0]; let o = \"o\"; "
	const moved = "cannot use \"v\" here: the right side of an assignment runs first, and moves it"
	const changed = "\"o\" here: the right side of an assignment runs first, and borrows it"
	for _, c := range []struct{ name, body, want string }{
		{"moved", `xs[v[1]] = take(own v)`, moved},
		{"moved, resource", `ss[v[1]] = take_str(own v)`, moved},
		{"moved, compound", `xs[v[1]] += take(own v)`, moved},
		{"moved, compound resource", `ss[v[1]] += take_str(own v)`, moved},
		{"moved, unwrapped", `xs[v[1]] = maybe(own v) ?? func <-`, moved},
		{"moved, unpacked", `xs[v[1]], o = unpack +[take(own v), "x"]`, moved},
		{"moved, in a call", `xs[v.len()] = take(own v)`, moved},
		{"moved in a block", `xs[v[1]] = { let w = own v; w[0] }`, moved},
		{"moved on one path", `xs[v[1]] = if(o == "o"): take(own v) else: 1`, "runs first, and may move it"},
		{"moved and set again", `xs[v[1]] = { let n = take(own v); v = [1, 1]; n }; println(v)`, ""},
		{"itself", `v = { let w = own v; w.push(1); w }; println(v)`, ""},
		{"another", `let w = [1]; xs[v[1]] = take(own w); println(v)`, ""},
		{"moved by the target", `let k = 0; k, xs[take(own v)] = unpack +[1, 2]`, ""},
		{"moved by the unwind", `xs[v[1]] = maybe([1]) ?? { take(own v); func <- }; println(v)`, ""},
		{"moved, root", `xs[0] = take(own xs)`, "\"xs\" here"},
		{"moved, root unpacked", `xs[0], o = unpack +[take(own xs), "x"]`, "\"xs\" here"},
		{"moved, new before its use", `v, xs[v[1]] = unpack +[{ let w = own v; w }, 1]`, ""},
		{"moved, new after its use", `xs[v[1]], v = unpack +[1, { let w = own v; w }]`, moved},

		{"changed", `ss[grow(&o)] += o`, changed},
		{"changed by a method", `ss[{ o.push("x"); 0 }] += o`, changed},
		{"changed by an assignment", `ss[{ o = "b"; 0 }] += o`, changed},
		{"changed, lent", `ss[grow(&o)] += lend(o, 1)`, changed},
		{"changed, but the right side is new", `ss[grow(&o)] += show(o)`, ""},
		{"changed, but the right side is a copy", `ss[grow(&o)] += o.copy()`, ""},
		{"changed, plain", `let i = 0; xs[{ i += 1; i }] += i`, ""},
		{"target changed", `o += { o = "x"; "y" }`, "while it is borrowed"},
		{"target changed, lent", `o += lend(o, 1)`, "it is also mutably borrowed on the left"},
		{"target changed, method", `o += { o.push("x"); "y" }`, "while it is borrowed"},
		{"changed, assigned", `ss[grow(&o)] = o.copy()`, ""},
		{"through a reference", `let n = N[xs: ["a"], ns: [1], o: "b"]; let r = &n; let q = r; ss[grow_n(q)] += r.o`, "the right side of this assignment"},
		{"through a reference, new", `let n = N[xs: ["a"], ns: [1], o: "b"]; let r = &n; let q = r; ss[grow_n(q)] += show(r.o)`, ""},
	} {
		runPropCase(t, c.name, decls, vars+c.body, c.want)
	}
}
