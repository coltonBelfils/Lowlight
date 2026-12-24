package sema_test

import "testing"

const lendEndsDecls = `
define P struct [ n: int, name: string, kids: [int], ok: bool, ]
define Keep struct [ r?: ?Ref[P], ]
define B struct [ xs: [P], nums: [int], ]
bind B.find = fn(&self) scoped ?Ref[P]: &self.xs[0]
bind B.first = fn(&self) scoped Ref[P]: &self.xs[0]
bind B.part = fn(&self) scoped SliceRef[int]: &self.nums[0..]
bind B.zap = fn(&self) int: { self.xs = []; 1 }
bind Keep.set = fn(&self, r: Ref[P]): { self.r? = r }
bind fill = fn(r: Ref[P], k: &Keep) int: { k.r? = r; 1 }
bind same = fn(r: Ref[P]) Ref[P]: r
bind count = fn(p: P) int: p.kids.len()
bind exec = fn(f: scoped cl()): f()
bind mk = fn() B: B[xs: [P[n: 1, name: "a", kids: [1], ok: true]], nums: [1, 2]]
`

// How long the source of a `scoped` result stays borrowed when the result isn't kept in a variable.
func TestUnnamedResultEndsEarly(t *testing.T) {
	const lent = "it is exclusively borrowed by the `scoped` result"
	for _, c := range []struct{ name, body, want string }{
		{"change", `b.first().n = 5; b.zap()`, ""},
		{"change from the owner", `b.first().n = b.xs[0].n + 1; b.first().n += b.xs[0].n; b.zap()`, ""},
		{"method", `b.first().kids.push(3); b.zap()`, ""},
		{"plain read", `let n = b.first().n; b.zap(); println(n)`, ""},
		{"copy", `let n = b.first().name.copy(); b.zap(); println(n)`, ""},
		{"argument", `println(count(b.first())); println(b.first().n); b.zap()`, ""},
		{"in a string", `println("${b.first().n} ${b.first().name}"); b.zap()`, ""},
		{"condition", `if(b.first().n > 3 and b.first().ok): b.zap()`, ""},
		{"condition without an operator", `if(b.first().ok): b.zap()`, ""},
		{"while", `while(b.first().n > 3): b.zap()`, ""},
		{"match", "match(b.first().n):\n when 1: b.zap()\n default: {}\n", ""},
		{"through another call", `same(same(b.first())).n = 3; b.zap()`, ""},
		{"behind an optional", `let n = b.find()?.n ?? 0; b.zap(); println(n)`, ""},
		{"loop", `for(x in b.first().kids): println(x); for(&x in b.first().kids): x += 1; b.zap()`, ""},
		{"part of a list", `let n = b.part()[0]; b.zap(); println(n + b.part().len()); b.zap()`, ""},
		{"every time in a loop", `for(i in 0..3): { b.first().n = i; println(b.xs.len()) }`, ""},

		{"if", `if(b.find() as r): r.n = 2; b.zap()`, ""},
		{"if, in its body", `if(b.find() as r): { b.zap(); println(r.n) }`, lent},
		{"if, else", `if(b.find() as r): r.n = 2 else: { let _ = b.zap() }`, ""},
		{"if, other names", `if(b.find() as r): { let q = r; q.n = 2; println(q.name) }; b.zap()`, ""},
		{"if, value", `let n = if(b.find() as r): r.n else: 0; b.zap(); println(n)`, ""},
		{"if, reference as its value", `let q = if(b.find() as r): r else: func <-; b.zap(); println(q.n)`, lent},
		{"if, closure as its value", `let f = if(b.find() as r): cl() int: r.n else: cl() int: 0; b.zap(); println(f())`, lent},
		{"if, stored", `let k = Keep[r?: none]; if(b.find() as r): k.r? = r; b.zap(); println(k.r?.n ?? 0)`, lent},
		{"if, stored by a method", `let k = Keep[r?: none]; if(b.find() as r): k.set(r); b.zap(); println(k.r?.n ?? 0)`, lent},
		{"if, stored by a function", `let k = Keep[r?: none]; if(b.find() as r): { let _ = fill(r, &k) }; b.zap(); println(k.r?.n ?? 0)`, lent},
		{"if, stored in a list", `let k: [Ref[P]] = []; if(b.find() as r): k.push(same(r)); b.zap(); println(k[0].n)`, lent},
		{"if, stored in steps", `let k: [Ref[P]] = []; if(b.find() as r): { let q = r; { let l = [q]; k.push(l[0]) } }; b.zap(); println(k[0].n)`, lent},
		{"if, stored in a closure", `let k: [Ref[P]] = []; if(b.find() as r): exec(cl(): { (&k).push(r) }); b.zap(); println(k[0].n)`, lent},

		{"stored by a method", `let k = Keep[r?: none]; k.set(b.first()); b.zap(); println(k.r?.n ?? 0)`, lent},
		{"stored by a function", `let k = Keep[r?: none]; if(fill(b.first(), &k) == 1): b.zap(); println(k.r?.n ?? 0)`, lent},
		{"returned by a function", `let k = same(b.first()); b.zap(); println(k.n)`, lent},
		{"stored by a loop", `let k?: ?Ref[P] = none; for(r in [b.first()]): k? = r; b.zap(); println(k?.n ?? 0)`, lent},
		{"during the statement", `println("${b.first().name} ${b.zap()}")`, lent},
	} {
		runPropCase(t, c.name, lendEndsDecls, `let b = mk(); `+c.body+"\n\tprintln(0)", c.want)
	}
}

// The same for sources that are reached through a reference, where the by-field rule decides.
func TestUnnamedResultEndsEarlyByField(t *testing.T) {
	const decls = lendEndsDecls + `
define W struct [ b: B, n: int, ]
bind touch = fn(w: Ref[W]): { w.b.zap() }
`
	const held = "while the result of `.f" // `.find()` or `.first()`
	for _, c := range []struct{ name, body, want string }{
		{"change", `w.b.first().n = 5; touch(v)`, ""},
		{"argument", `println(count(w.b.first())); touch(v)`, ""},
		{"plain read", `let n = w.b.first().n; touch(v); println(n)`, ""},
		{"if", `if(w.b.find() as r): r.n = 2; touch(v)`, ""},
		{"if, else", `if(w.b.find() as r): r.n = 2 else: touch(v)`, ""},
		{"if, in its body", `if(w.b.find() as r): { touch(v); println(r.n) }`, "this call changes `W.b.xs` " + held},
		{"named", `let r = w.b.first(); touch(v); println(r.n)`, "this call changes `W.b.xs` while"},
		{"loop", `for(x in w.b.first().kids): println(x); touch(v)`, ""},
	} {
		runPropCase(t, c.name, decls, `let a = Arena.new(); let w = a.alloc(W[b: mk(), n: 0]); let v = w; `+c.body+"\n\tprintln(0)", c.want)
	}
}

// A function can return a reference to what a loop variable or another binding stands for.
func TestReferenceToBindingLeavesFunction(t *testing.T) {
	for _, c := range []struct{ name, decl, want string }{
		{"loop", `bind B.a = fn(&self) scoped ?Ref[P]: { for(&x in self.xs): { if(x.n == 2): func <- &x }; none }`, ""},
		{"nested loop", `bind B.a = fn(&self) scoped ?Ref[int]: { for(&x in self.xs): { for(&k in x.kids): { if(k == 2): func <- &k } }; none }`, ""},
		{"if", `define O struct [ v?: ?P, ]
bind O.a = fn(&self) scoped ?Ref[P]: { if(&self.v? as x): func <- &x; none }`, ""},
		{"match", `define E enum [ one: P, two, ]
define O struct [ e: E, ]
bind O.a = fn(&self) scoped ?Ref[P]: {
	match(self.e):
		when one(&p): func <- &p
		default: {}
	none
}`, ""},
		{"closure", `bind B.a = fn(&self): exec(cl(): { let f = fn(b: &B) scoped(b) ?Ref[P]: { for(&x in b.xs): func <- &x; none }; println(f(&self)?.n ?? 0) })`, ""},
		{"local list", `bind B.a = fn(&self) scoped ?Ref[P]: { let c = mk(); for(&x in c.xs): func <- &x; none }`, "cannot escape the function"},
		{"other parameter", `bind z = fn(b: &B, c: &B) scoped(b) ?Ref[P]: { for(&x in c.xs): func <- &x; none }`, "cannot escape the function"},
		{"stored outside the loop", `bind B.a = fn(&self) scoped ?Ref[P]: { let r?: ?Ref[P] = none; for(&x in self.xs): r? = &x; self.xs = []; r? }`, "only borrowed here"},
		{"value that may be new", `bind z = fn(b: [string]) scoped(b) string: { if(b.get(0) as x): func <- x; b[0] }`, `this value belongs to "x"`},
	} {
		runPropCase(t, c.name, lendEndsDecls+c.decl, `println(1)`, c.want)
	}
}
