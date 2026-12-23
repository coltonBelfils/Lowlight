package sema_test

import "testing"

const loanPointerDecls = `
define Node struct [ s: string, next?: ?Ref[Node], ]
define S struct [ x: string, a: Arena, n: int, ]
define Opts struct [ f: cl() int, n: int, ]
@unsafe_guarantee(Pointer)
define Handle scoped struct [ _at: raw.Ptr[Node], ]
bind Handle.target = fn(self) raw.Ptr[Node]: self._at
bind mk = fn(a: Arena, s: string) scoped(a) Ref[Node]: a.alloc(Node[s: s.copy(), next?: none])
bind id = fn(n: Ref[Node]) Ref[Node]: n
bind either = fn(a: Ref[Node], b: Ref[Node]) Ref[Node]: a
bind pick[T] = fn(a: [T], b: [T]) scoped(a, b) T: a[0]
bind s = fn() S: S[x: "x".copy(), a: Arena.new(), n: 1]
`

// A value lent through a pointer belongs to what the pointer is scoped to, however the pointer is made.
func TestLoansThroughPointers(t *testing.T) {
	const gone = "is destroyed when the function returns, so it can't be lent"
	for _, c := range []struct{ name, body, want string }{
		{"*r of a local", `let l = "a" + "b"; let r = &l; *r`, gone},
		{"field of *r in a local arena", `let a = Arena.new(); let n = mk(a, "q"); (*n).s`, gone},
		{"*r of another pointer type", `let l = Node[s: "a", next?: none]; let h = unsafe Handle[_at: raw.addr_of(l)]; (*h).s`, gone},
		{"field of a new reference", `let a = Arena.new(); mk(a, "q").s`, gone},
		{"* of a new reference", `let a = Arena.new(); (*mk(a, "q")).s`, gone},
		{"passed through a function", `let a = Arena.new(); let n = mk(a, "q"); id(n).s`, gone},
		{"passed through a closure", `let a = Arena.new(); let f = cl(n: Ref[Node]) Ref[Node]: n; f(mk(a, "q")).s`, gone},
		{"from a closure that has it", `let a = Arena.new(); let n = mk(a, "q"); let f = cl() Ref[Node]: n; f().s`, gone},
		{"one of two", `let a = Arena.new(); either(mk(self.a, "p"), mk(a, "q")).s`, gone},
		{"if", `let a = Arena.new(); (if(self.n > 0): mk(self.a, "p") else: mk(a, "q")).s`, gone},
		{"match", `let a = Arena.new(); (match(self.n): when 1: mk(self.a, "p") default: mk(a, "q")).s`, gone},
		{"block", `let a = Arena.new(); ({ let n = mk(a, "q"); n }).s`, gone},
		{"??", `let a = Arena.new(); (mk(self.a, "p").next? ?? mk(a, "q")).s`, gone},
		{"lent from the second of two lists", `let a = Arena.new(); let ys = [mk(a, "q")]; let xs = [mk(self.a, "p")]; pick(xs, ys).s`, gone},
		{"loop over it", `let a = Arena.new(); for(x in [1]): { let c = mk(a, "q"); if(c.next? as n): func <- n.s }; self.x`, gone},

		{"from the source", `mk(self.a, "q").s`, ""},
		{"* from the source", `(*mk(self.a, "q")).s`, ""},
		{"through a function from the source", `id(mk(self.a, "q")).s`, ""},
		{"one of two, both from the source", `either(mk(self.a, "p"), mk(self.a, "q")).s`, ""},
		{"if, both from the source", `(if(self.n > 0): mk(self.a, "p") else: mk(self.a, "q")).s`, ""},
	} {
		runPropCase(t, c.name, loanPointerDecls+"bind S.get = fn(self) scoped string: { "+c.body+" }\n",
			`let v = s(); println(v.get())`, c.want)
	}

	// A parameter that the result isn't borrowed from.
	for _, c := range []struct{ name, fn, call, want string }{
		{"* of a parameter", `bind S.get = fn(self, n: Ref[Node]) scoped string: (*n).s`, `v.get(m)`, `the result is borrowed from ` + "`self`" + `, but this value belongs to "n"`},
		{"passed on", `bind S.get = fn(self, n: Ref[Node]) scoped string: id(n).s`, `v.get(m)`, `the result is borrowed from ` + "`self`" + `, but this value belongs to "n"`},
		{"named", `bind S.get = fn(self, n: Ref[Node]) scoped(self, n) string: id(n).s`, `v.get(m)`, ""},
		{"* named", `bind S.get = fn(self, n: Ref[Node]) scoped(n) string: (*n).s`, `v.get(m)`, ""},
	} {
		runPropCase(t, "parameter: "+c.name, loanPointerDecls+c.fn+"\n",
			`let v = s(); let a = Arena.new(); let m = mk(a, "m"); println(`+c.call+`)`, c.want)
	}

	const dies = "is gone at the end of its block, so"
	for _, c := range []struct{ name, body, want string }{
		{"*r of a local", `let scoped x = { let l = "a" + "b"; let r = &l; *r }; println(x)`, dies},
		{"field of a new reference", `let scoped x = { let a = Arena.new(); mk(a, "q").s }; println(x)`, dies},
		{"passed through a function", `let scoped x = { let a = Arena.new(); let n = mk(a, "q"); id(n).s }; println(x)`, dies},
		{"one arena is gone", `let b = Arena.new(); let scoped x = { let a = Arena.new(); either(mk(b, "p"), mk(a, "q")).s }; println(x)`, dies},

		{"new reference", `let a = Arena.new(); let scoped x = mk(a, "q").s; println(x)`, ""},
		{"* of a new reference", `let a = Arena.new(); let scoped x = *mk(a, "q"); println(x.s)`, ""},
		{"arena from outside the block", `let a = Arena.new(); let scoped x = { mk(a, "q").s }; println(x)`, ""},
		{"arena is reset", `let a = Arena.new(); let scoped x = mk(a, "q").s; a.reset(); println(x)`, `"a"`},
		{"*r and the arena is reset", `let a = Arena.new(); let r = mk(a, "q"); let scoped x = *r; a.reset(); println(x.s)`, `"a"`},
	} {
		runPropCase(t, "let scoped: "+c.name, loanPointerDecls, c.body, c.want)
	}
}
