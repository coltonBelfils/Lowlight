package sema_test

import "testing"

// tasksPrelude declares a Scope shaped like the one in std/thread: `spawn` keeps a scoped closure until
// the Scope is dropped, which is when a real one would join its tasks.
const tasksPrelude = `
define Scope struct [tasks: raw.Cell[[cl() + Sendable]]]
bind Scope.new = fn() Scope: Scope[tasks: raw.Cell[[cl() + Sendable]].new([])]
bind Scope.spawn = fn(self, task: scoped own cl() + Sendable): unsafe { (*self.tasks.get()).push(own task) }
bind Scope.drop = fn(&self): unsafe { for(t in *self.tasks.get()): t() }
bind join = fn(a: scoped cl() + Sendable, b: scoped cl() + Sendable): { a(); b() }
bind twice = fn(f: scoped cl()): { f(); f() }
bind more = fn() bool: false
bind eat = fn(a: own Arena): {}
define Node struct [v: int]
define Pair struct [xs: [int], n: int]
define Box enum [full: [int], empty]
bind show = fn(b: Box): {}
`

type taskCase struct{ name, body, want string }

func runTaskCases(t *testing.T, cases []taskCase) {
	for _, c := range cases {
		runPropCase(t, c.name, tasksPrelude, c.body, c.want)
	}
}

// Tasks borrow under the ordinary exclusivity rules until the block of what keeps them ends.
func TestConcurrencyTasks(t *testing.T) {
	runTaskCases(t, []taskCase{
		{"shared reads", `let xs = [1]; let s = Scope.new(); s.spawn(cl(): println(xs.len())); s.spawn(cl(): println(xs.len())); println(xs.len())`, ""},
		{"one writer", `let m = 0; let s = Scope.new(); s.spawn(cl(): { &m += 1 })`, ""},
		{"disjoint writers", `let a = 0; let b = 0; let s = Scope.new(); s.spawn(cl(): { &a += 1 }); s.spawn(cl(): { &b += 1 })`, ""},
		{"use after the block", `let m = 0; { let s = Scope.new(); s.spawn(cl(): { &m += 1 }) }; println(m)`, ""},
		{"two writers", `let m = 0; let s = Scope.new(); s.spawn(cl(): { &m += 1 }); s.spawn(cl(): { &m += 1 })`, "mutably borrowed by a closure passed to `.spawn()`"},
		{"read while written", `let m = 0; let s = Scope.new(); s.spawn(cl(): { &m += 1 }); println(m)`, `cannot use "m"`},
		{"write while read", `let xs = [1]; let s = Scope.new(); s.spawn(cl(): println(xs.len())); xs.push(2)`, "borrowed by a closure passed to `.spawn()`"},
		{"branch keeps the borrow", `let m = 0; let s = Scope.new(); if(more()): { s.spawn(cl(): { &m += 1 }) }; println(m)`, `cannot use "m"`},
		{"declared after the scope", `let s = Scope.new(); let xs = [1]; s.spawn(cl(): println(xs.len()))`, `borrows "xs", so it can't be kept by "s"`},
		{"join disjoint", `let a = 0; let b = 0; join(cl(): { &a += 1 }, cl(): { &b += 1 }); println(a + b)`, ""},
		{"join same variable", `let a = 0; join(cl(): { &a += 1 }, cl(): { &a += 1 })`, `"a"`},
		{"arena stays with its tasks", `let a = Arena.new(); let n = a.alloc(Node[v: 1]); let s = Scope.new(); s.spawn(cl(): println(n.v))`, "Sendable"},
	})
}

// A borrow that outlives a loop body is still held when the next iteration starts.
func TestLoopCarriedBorrows(t *testing.T) {
	const task = "an earlier iteration"
	runTaskCases(t, []taskCase{
		{"writer per iteration", `let m = 0; let s = Scope.new(); for(i in 0..3): s.spawn(cl(): { &m += i })`, task},
		{"while writer", `let m = 0; let s = Scope.new(); while(more()): { s.spawn(cl(): { &m += 1 }) }`, task},
		{"push then read task", `let xs = [1]; let s = Scope.new(); for(i in 0..3): { xs.push(i); s.spawn(cl(): println(xs.len())) }`, task},
		{"reassign then read task", `let xs = [1]; let s = Scope.new(); for(i in 0..3): { xs = [i]; s.spawn(cl(): println(xs.len())) }`, task},
		{"read then writer", `let m = 0; let s = Scope.new(); for(i in 0..3): { println(m); s.spawn(cl(): { &m += i }) }`, task},
		{"condition reads", `let m = 0; let s = Scope.new(); while(m < 3): { s.spawn(cl(): { &m += 1 }) }`, task},
		{"continue path", `let m = 0; let s = Scope.new(); for(i in 0..3): { println(m); if(i == 0): { s.spawn(cl(): { &m += i }); next <- }; for <- }`, task},
		{"inner loop, outer scope", `let m = 0; let s = Scope.new(); for(i in 0..3): { println(m); for(j in 0..1): { s.spawn(cl(): println(i)) }; s.spawn(cl(): { &m += 1 }) }`, task},
		{"comprehension", `let m = 0; let s = Scope.new(); bind ys = for(i in 0..3): { s.spawn(cl(): { &m += i }); <- i }; println(ys.len())`, task},
		{"arena reset", `let a = Arena.new(); let last?: ?Ref[Node] = none; for(i in 0..3): { a.reset(); if(last? as l): println(l.v); last? = a.alloc(Node[v: i]) }`, "\"last?\" may refer to something in it from an earlier run"},
		{"arena reassign", `let a = Arena.new(); let last?: ?Ref[Node] = none; for(i in 0..3): { a = Arena.new(); last? = a.alloc(Node[v: i]) }`, "\"last?\" may refer to something in it from an earlier run"},
		{"arena move then break", `let a = Arena.new(); let last?: ?Ref[Node] = none; for(i in 0..3): { if(i == 2): { eat(own a); for <- }; last? = a.alloc(Node[v: i]) }`, "\"last?\" may refer to something in it from an earlier run"},
		{"closure run twice", `let m = 0; let s = Scope.new(); twice(cl(): { (&s).spawn(cl(): { &m += 1 }) })`, "cannot capture with `&` \"m\""},
		{"closure resets arena", `let a = Arena.new(); let last?: ?Ref[Node] = none; twice(cl(): { (&a).reset(); &last? = (&a).alloc(Node[v: 1]) })`, "cannot capture with `&` \"a\" here: \"last?\" may still refer to something in it"},

		{"readers per iteration", `let xs = [1]; let s = Scope.new(); for(i in 0..3): s.spawn(cl(): println(xs.len() + i))`, ""},
		{"scope per iteration", `let m = 0; for(i in 0..3): { let s = Scope.new(); s.spawn(cl(): { &m += i }) }; println(m)`, ""},
		{"reads alongside readers", `let xs = [1]; let s = Scope.new(); for(i in 0..3): { println(xs.len()); s.spawn(cl(): println(xs.len())) }`, ""},
		{"arena reset per phase", `let a = Arena.new(); for(i in 0..3): { a.reset(); let n = a.alloc(Node[v: i]); println(n.v) }`, ""},
		{"arena grows", `let a = Arena.new(); let last?: ?Ref[Node] = none; for(i in 0..3): { last? = a.alloc(Node[v: i]) }`, ""},
		{"never repeats", `let m = 0; let s = Scope.new(); while(true): { println(m); s.spawn(cl(): { &m += 1 }); while <- }`, ""},
	})
}

// While a `&` binding borrows a place, nothing else may use it (§7.4), in this thread or another.
func TestBindingExclusive(t *testing.T) {
	use := func(place, name string) string {
		return "cannot use \"" + place + "\" while \"" + name + "\" mutably borrows it"
	}
	runTaskCases(t, []taskCase{
		{"for", `let xs = [1]; for(&v in xs): { println(xs.len()); v += 1 }`, use("xs", "v")},
		{"while", `let xs = [1]; while(&v in xs): { println(xs.len()); v += 1 }`, use("xs", "v")},
		{"comprehension", `let xs = [1]; bind ys = for(&v in xs): { v += 1; <- xs.len() }; println(ys.len())`, use("xs", "v")},
		{"map value", `let m = #["a": 1]; for(k, &v in m): { println(m.len()); v += 1 }`, use("m", "v")},
		{"nested", `let xs = [[1]]; for(&v in xs): { for(w in xs): { v = [2]; println(w.len()) } }`, use("xs", "v")},
		{"if", `let x?: ?[int] = [1]; if(&x? as y): { if(x? as z): { y.push(1); println(z.len()) } }`, use("x?", "y")},
		{"match", `let e = Box.full([1]); match(e): when full(&v): { v.push(1); show(e) } default empty: {}`, use("e", "v")},
		{"task reads", `let xs = [1]; for(&v in xs): { let s = Scope.new(); s.spawn(cl(): println(xs.len())); v += 1 }`, use("xs", "v")},
		{"join", `let xs = [1]; for(&v in xs): join(cl(): { &v += 1 }, cl(): println(xs.len()))`, use("xs", "v")},

		{"sibling field", `let p = Pair[xs: [1], n: 2]; for(&v in p.xs): { v += p.n }`, ""},
		{"read binding", `let xs = [1]; for(v in xs): println(xs.len() + v)`, ""},
		{"after", `let xs = [1]; for(&v in xs): { v += 1 }; println(xs.len())`, ""},
		{"else branch", `let x?: ?[int] = none; if(&x? as y): { y.push(1) } else: { x? = [1] }`, ""},
		{"reassign binding", `let xs = [[1]]; for(&v in xs): { v = [v.len()] }`, ""},
	})
}
