package sema_test

import "testing"

// Destroying a value runs its `drop`, which can change a field through a reference. That counts as a change
// wherever the value is destroyed (§7.4).
func TestFieldRuleDrops(t *testing.T) {
	const decls = `
define Node struct [ kids: [string], n: int, name: string, ]
define Bomb struct [ r: Ref[Node], ]
define E enum [ b: Bomb, c: int, ]
define HasBomb struct [ b: Bomb, ]
define HasFn struct [ f: cl(), ]
define P interface [ id: fn(self) int, ]
bind Bomb.drop = fn(&self): self.r.kids.clear()
bind Bomb.id = fn(self) int: self.r.n
bind Node.first = fn(self) scoped string: self.kids[0]
bind mk = fn(a: Arena) scoped(a) Ref[Node]: a.alloc(Node[kids: ["a" + "b"], n: 1, name: "n"])
bind bomb = fn(n: Ref[Node]) Bomb: Bomb[r: n]
bind pick = fn(b: Bomb, s: string) scoped(s) string: s
bind find = fn(b: Bomb, s: string) scoped(s) ?string: s
bind list = fn(b: Bomb, xs: [string]) scoped(xs) [string]: xs
bind eat = fn(b: own Bomb): println("ate")
bind eat_deep = fn(b: own Bomb): eat(own b)
bind eat_fn = fn(f: own cl()): println("ate")
bind eat_arena = fn(a: own Arena): println("ate")
bind look = fn(b: Bomb): println(b.r.n)
bind show = fn(s: string): println(s)
`
	const pre = `let a = Arena.new(); let n = mk(a); let o = mk(a); `
	const same = "may be the same"
	const drop = "destroying this value changes `Node.kids` while "
	for _, c := range []struct{ name, decl, body, want string }{
		// New values that nobody keeps.
		{"struct", ``, `for(k in n.kids): { Bomb[r: n]; println(k) }`, drop + "this loop reads"},
		{"list", ``, `for(k in n.kids): { [Bomb[r: n]]; println(k) }`, same},
		{"tuple", ``, `for(k in n.kids): { +[Bomb[r: n], 1]; println(k) }`, same},
		{"map", ``, `for(k in n.kids): { #["a": Bomb[r: n]]; println(k) }`, same},
		{"variant", ``, `for(k in n.kids): { E.b(Bomb[r: n]); println(k) }`, same},
		{"argument", ``, `for(k in n.kids): { look(Bomb[r: n]); println(k) }`, same},
		{"closure", ``, `let b = bomb(n); for(k in n.kids): { [cl(): println(b.r.n)]; println(k); for <- }`, same},

		// Values that are given away or replaced.
		{"given to a function", ``, `let b = bomb(n); for(k in n.kids): { eat(own b); println(k); for <- }`, same},
		{"given on", ``, `let b = bomb(n); for(k in n.kids): { eat_deep(own b); println(k); for <- }`, same},
		{"given to a closure", ``, `let f = cl(b: own Bomb): println("ate"); let b = bomb(n); for(k in n.kids): { f(own b); println(k); for <- }`, same},
		{"closure given to a function", ``, `let b = bomb(n); let f = cl(): println(b.r.n); for(k in n.kids): { eat_fn(own f); println(k); for <- }`, same},
		{"interface given to a function", `bind eat_p = fn(p: own P): println("ate")`, `let p: P = bomb(n); for(k in n.kids): { eat_p(own p); println(k); for <- }`, same},
		{"arena given to a function", ``, `let z = Arena.new(); z.alloc(bomb(n)); for(k in n.kids): { eat_arena(own z); println(k); for <- }`, same},
		{"in a loop over what is given away", ``, `let bs = [bomb(n)]; for(k in n.kids): { for(b in own bs): { println(b.r.n) }; println(k); for <- }`, same},
		{"matched", ``, `let e = E.b(bomb(n)); for(k in n.kids): { match(own e): when b(x): println(x.r.n) default: println(1); println(k); for <- }`, same},
		{"optional set", ``, `let b?: ?Bomb = bomb(n); for(k in n.kids): { b? = none; println(k) }`, same},
		{"variable set", ``, `let b = bomb(n); let c = bomb(o); for(k in n.kids): { b = own c; println(k); for <- }`, same},
		{"element set", ``, `let bs = [bomb(n)]; let c = bomb(o); for(k in n.kids): { bs[0] = own c; println(k); for <- }`, same},
		{"field set", ``, `let h = HasBomb[b: bomb(n)]; let c = bomb(o); for(k in n.kids): { h.b = own c; println(k); for <- }`, same},
		{"closure set", ``, `let b = bomb(n); let h = HasFn[f: cl(): println(b.r.n)]; for(k in n.kids): { h.f = cl(): println(1); println(k) }`, same},

		// Values that are destroyed while their block's result is still used.
		{"block", ``, `let scoped s = { let b = bomb(n); n.kids[0] }; println(s)`, drop + "the result of this block borrows"},
		{"block with a call", ``, `let scoped s = { let b = bomb(n); n.first() }; println(s)`, same},
		{"left block", ``, `let scoped s = l: { let b = bomb(n); if(n.n == 1): { l <- n.kids[0] }; o.kids[0] }; println(s)`, same},
		{"left inner block", ``, `let scoped s = l: { if(n.n == 1): { let b = bomb(n); l <- n.kids[0] }; o.kids[0] }; println(s)`, same},
		{"value of an inner block", ``, `let scoped s = { let b = { let c = bomb(n); c }; n.kids[0] }; println(s)`, same},
		{"if", ``, `let scoped s = if(n.n == 1): { let b = bomb(n); n.kids[0] } else: o.kids[0]; println(s)`, same},
		{"if, temporary", ``, `let scoped s = if(n.n == 1): pick(bomb(n), n.kids[0]) else: o.kids[0]; println(s)`, same},
		{"match", ``, `let scoped s = match(n.n): when 1: { let b = bomb(n); n.kids[0] } default: o.kids[0]; println(s)`, same},
		{"temporary", ``, `let scoped s = pick(Bomb[r: n], n.kids[0]); println(s)`, drop + `"s" borrows`},
		{"temporary of a call", ``, `let scoped s = pick(bomb(n), n.kids[0]); println(s)`, same},
		{"temporary in a block", ``, `let scoped s = { println(1); pick(bomb(n), n.kids[0]) }; println(s)`, same},
		{"function", `bind f = fn(n: Ref[Node]) scoped(n) string: { let b = bomb(n); n.kids[0] }`, `println(f(n))`, same},
		{"function, temporary", `bind f = fn(n: Ref[Node]) scoped(n) string: pick(bomb(n), n.kids[0])`, `println(f(n))`, same},
		{"function, unwind", `bind f = fn(n: Ref[Node], o: Ref[Node]) scoped(n, o) string: { let b = bomb(n); if(n.n == 1): { func <- n.kids[0] }; o.name }`, `println(f(n, o))`, same},
		{"function, optional", `bind f = fn(n: Ref[Node]) scoped(n) ?string: { let b = bomb(n); n.kids[0] }`, `if(f(n) as s): println(s)`, same},
		{"function, given", `bind Node.f = fn(self, b: own Bomb) scoped string: self.kids[0]`, `println(n.f(bomb(n)))`, same},
		{"closure result", ``, `let f = cl(x: Ref[Node]) scoped(x) string: { let b = bomb(x); x.kids[0] }; println(f(n))`, same},
		{"fallback", `bind f = fn(n: Ref[Node], m?: ?string) scoped(n, m?) string: { let b = bomb(n); let scoped s = m? ?? func <- n.kids[0]; s }`, `println(f(n, none))`, same},

		// The value isn't destroyed then, or its `drop` changes something else.
		{"destroyed before", ``, `let scoped s = { { let b = bomb(n); look(b) }; n.kids[0] }; println(s)`, ""},
		{"destroyed after", ``, `let b = bomb(n); let scoped s = n.kids[0]; println(s)`, ""},
		{"destroyed after leaving a block", ``, `let b = bomb(n); let scoped s = l: { if(n.n == 1): { l <- n.kids[0] }; o.kids[0] }; println(s)`, ""},
		{"temporary of an earlier statement", ``, `let scoped s = { look(bomb(n)); n.kids[0] }; println(s)`, ""},
		{"result is copied", ``, `let s = { let b = bomb(n); n.kids[0].copy() }; println(s)`, ""},
		{"number", ``, `let s = { let b = bomb(n); n.n }; println(s)`, ""},
		{"another field", ``, `let scoped s = { let b = bomb(n); n.name }; println(s)`, ""},
		{"another field, temporary", ``, `for(i in 0..2): { Bomb[r: n]; println(n.name) }; println(pick(bomb(n), n.name))`, ""},
		{"another field in a function", `bind f = fn(n: Ref[Node], b: own Bomb) scoped(n) string: n.name`, `println(f(n, bomb(n)))`, ""},
		{"parameter used before it is destroyed", `bind Node.f = fn(self, b: own Bomb): println(self.kids[0])`, `println(1)`, ""},
		{"kept by a list", ``, `let bs: [Bomb] = []; let b = bomb(n); let c = bomb(n); bs.push(own b); for(k in n.kids): println(k); bs.push(own c)`, ""},
		{"lent, not destroyed", ``, `let h = HasBomb[b: bomb(n)]; for(k in n.kids): { look(h.b); println(k) }`, ""},
		{"closure without a drop", ``, `let s = "a" + "b"; for(k in n.kids): { [cl(): println(s)]; println(k); for <- }`, ""},
	} {
		d := decls
		if c.decl != "" {
			d += c.decl + "\n"
		}
		runPropCase(t, c.name, d, pre+c.body, c.want)
	}
}
