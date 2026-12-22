package tests

import "testing"

// What the by-field rule (§7.4) and the rules for links between arenas (§7.6) allow must not touch
// freed memory; the strict runs use AddressSanitizer.
func TestByField(t *testing.T) {
	t.Parallel()
	const src = `
define Node struct [ name: string, depth: int, kids: [Ref[Node]], items: [string], parent?: ?Ref[Node], note?: ?string, ]
bind node = fn(a: pin &Arena, name: string, parent?: ?Ref[Node]) scoped Ref[Node]: a.alloc(Node[
	name: name + "!", depth: 0, kids: [], items: [name + "1", name + "2"], parent?: parent?, note?: "note " + name,
])
bind link = fn(p: Ref[Node], c: Ref[Node]): { p.kids.push(c); c.parent? = p }
bind Node.count = fn(self) int: { let n = 1; for(k in self.kids): n += k.count(); n }
bind Node.deepen = fn(&self, d: int) void: { self.depth = d; for(k in self.kids): k.deepen(d + 1) }
bind root_of = fn(n: Ref[Node]) Ref[Node]: { let c = n; for(i in 0..99): { if(c.parent? as p): { c = p } }; c }

bind main = fn(): {
	let a = Arena.new()
	let r = node(&a, "r", none)
	let m = node(&a, "m", none)
	let l = node(&a, "l", none)
	link(r, m)
	link(m, l)
	r.deepen(0)
	println("${r.count()} ${l.depth} ${root_of(l).name}")

	// Walking by a variable, and by an optional.
	let c? = l.parent?
	for(i in 0..9): { if(c? as p): { println(p.name); c? = p.parent? } }

	// What is read stays as it was when the variable moves on.
	let v = l
	for(x in v.items): { v = m; println(x) }
	v = l
	if(v.note? as t): { v = m; println(t) }
	v = l
	if(&v.note? as t): { v = m; t += "?" }
	println(l.note?.copy() ?? "")

	// Other fields can change meanwhile.
	for(k in r.kids): { r.name += "."; r.depth += 1; k.name = "k" }
	println("${r.name} ${r.depth} ${m.name}")

	// Ways around the rule.
	for(i in 0..r.kids.len()): { let k = r.kids[i]; r.kids.push(k) }
	for(x in l.items.copy()): l.items.push(x + x)
	println("${r.kids.len()} ${l.items}")

	// Two arenas.
	{
		let b = Arena.new()
		let n = node(&b, "n", r)
		let o = node(&b, "o", n)
		n.kids.push(o)
		o.kids.push(r)
		println("${o.count()} ${root_of(o).name} ${n.kids[0].name}")
	}
	println(r.count())
}
`
	const want = "3 2 r!\nm!\nr!\nl1\nl2\nnote l\nnote l?\nr!. 1 k\n2 [l1, l2, l1l1, l2l2]\n6 r!. o!\n5\n"
	for _, release := range []bool{false, true} {
		if got := runInlineStrict(t, "by_field", src, release); got != want {
			t.Errorf("release=%v: got:\n%s\nwant:\n%s", release, got, want)
		}
	}
}
