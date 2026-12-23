package sema_test

import "testing"

// A closure can change a `&` parameter of the function around it. What it is called with may be the same value,
// which only what calls it knows (§7.4).
func TestFieldRuleClosureParams(t *testing.T) {
	const decls = `
define Node struct [ items: [string], n: int, things: [Item], ]
define Item struct [ name: string, ]
bind mk = fn(a: Arena) scoped(a) Ref[Node]: a.alloc(Node[items: ["a" + "b"], n: 1, things: [Item[name: "a" + "b"]]])
bind call_it = fn(f: scoped cl(Node), r: Ref[Node]): f(r)
bind run_on = fn(f: scoped cl(Node), r: Ref[Node]): call_it(f, r)
bind run_items = fn(f: scoped cl(string), r: Ref[Node]): for(i in 0..r.items.len()): f(r.items[i])
bind run_mut = fn(f: scoped cl(&Node), r: Ref[Node]): f(&*r)
bind run_own = fn(f: scoped cl(Node)): { let n = Node[items: ["x" + "y"], n: 1, things: []]; f(n) }
bind Node.each = fn(self, f: scoped cl(string)): for(x in self.items): f(x)
`
	const pre = `let a = Arena.new(); let l = mk(a); let m = l; `
	const same = "may be the same"
	for _, c := range []struct{ name, decl, body, want string }{
		{"used after", `bind f = fn(x: &Node, r: Ref[Node]): call_it(cl(y: Node): { (&x.items).clear(); println(y.items[0]) }, r)`, `f(&l, m)`, same},
		{"used during", `bind f = fn(x: &Node, r: Ref[Node]): call_it(cl(y: Node): for(s in y.items): { (&x.items).clear(); println(s) }, r)`, `f(&l, m)`, same},
		{"passed on", `bind f = fn(x: &Node, r: Ref[Node]): run_on(cl(y: Node): { (&x.items).clear(); println(y.items[0]) }, r)`, `f(&l, m)`, same},
		{"in a method", `bind Node.f = fn(&self, r: Ref[Node]): call_it(cl(y: Node): { (&self.items).clear(); println(y.items[0]) }, r)`, `l.f(m)`, same},
		{"a part of it", `bind f = fn(x: &Node, r: Ref[Node]): run_items(cl(y: string): { (&x.items).clear(); println(y) }, r)`, `f(&l, m)`, same},
		{"a list of the caller", `bind f = fn(x: &[string], r: Ref[Node]): run_items(cl(y: string): { (&x).clear(); println(y) }, r)`, `f(&l.items, m)`, same},
		{"the other way around", `bind f = fn(x: Node, r: Ref[Node]): run_mut(cl(y: &Node): { y.items.clear(); println(x.items[0]) }, r)`, `f(l, m)`, same},
		{"nested", `bind f = fn(x: &Node, r: Ref[Node]): call_it(cl(y: Node): run_own(cl(z: Node): { (&x.items).clear(); println(y.items[0]) }), r)`, `f(&l, m)`, same},

		{"another field", `bind f = fn(x: &Node, r: Ref[Node]): call_it(cl(y: Node): { (&x).n = 2; (&x.things).clear(); println(y.items[0]) }, r)`, `f(&l, m)`, ""},
		{"used before", `bind f = fn(x: &Node, r: Ref[Node]): call_it(cl(y: Node): { println(y.items[0]); (&x.items).clear() }, r)`, `println(1)`, ""},
		{"another value", `bind f = fn(x: &Node): run_own(cl(y: Node): { (&x.items).clear(); println(y.items[0]) })`, `f(&l)`, ""},
		{"filling a list", `bind f = fn(out: &[string], r: Ref[Node]): r.each(cl(s: string): { (&out).push(s.copy()); println(s) })`, `let out: [string] = []; f(&out, l); println(out.len())`, ""},
		{"filling its own list", `bind f = fn(out: &[string], r: Ref[Node]): r.each(cl(s: string): { (&out).push(s.copy()); println(s) })`, `f(&l.items, m)`, same},
		{"two parameters", `bind f = fn(out: &[string], x: Node): x.each(cl(s: string): { (&out).push(s.copy()); println(s) })`, `let out: [string] = []; f(&out, l); println(out.len())`, ""},
	} {
		runPropCase(t, c.name, decls+c.decl+"\n", pre+c.body, c.want)
	}
}
