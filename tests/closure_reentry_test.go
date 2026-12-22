package tests

import "testing"

// Closures that are called again while they run may still change what they capture (§7.7).
func TestClosureReentry(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "closure_reentry", `
define Node struct [name: string, kids: [Node]]
define Note struct [text: string]
bind visit = fn(n: Node, f: scoped cl(Node, scoped cl(Node) string) string) string: f(n, cl(k: Node) string: visit(k, f))
bind wipe = fn(xs: &[string]) string: { xs = []; "gone".copy() }
bind wipe_map = fn(m: &#[string: string]) string: { m.clear(); "gone".copy() }
bind run = fn(f: scoped cl()): f()
bind each[T] = fn(xs: [T], f: scoped cl(T)): { for(x in xs): f(x) }
define Bag struct [items: [string]]
bind Bag.each_with[T] = fn(self, v: T, f: scoped cl(string, T)): { for(x in self.items): f(x, v) }

bind main = fn(): {
	let tree = Node[name: "a", kids: [Node[name: "b", kids: []], Node[name: "c", kids: [Node[name: "d", kids: []]]]]]
	let seen: [string] = []
	let parts: [string] = []
	let calls = 0
	let notes = Arena.new()
	let root = visit(tree, cl(n: Node, next_node: scoped cl(Node) string) string: {
		let note = (&notes).alloc(Note[text: n.name.copy()])
		&calls += 1
		(&seen).push(n.name.copy())
		for(k in n.kids): (&parts).push(next_node(k))
		&seen[0] = "first".copy()
		"<${note.text}>"
	})
	println("$root $calls $seen $parts")

	let s?: ?string = "x".copy()
	run(cl(): { if(&s?): s.push("y") })
	run(cl(): { if(s?): println(s) })
	println(s? ?? "none")

	let sum = 0
	each([1, 2, 3], cl(n: int): { &sum += n })
	let bag = Bag[items: ["p".copy(), "q".copy()]]
	bag.each_with(2, cl(x: string, n: int): { &sum += n; (&seen).push(x.copy()) })
	println("$sum $seen")
	println("${seen[0]} ${wipe(&seen)} ${seen.len()}")
	let m = #["k": "v".copy()]
	println(m["k"] + wipe_map(&m))
}
`, `<a> 4 [first, b, c, d] [<b>, <d>, <c>]
xy
xy
10 [first, b, c, d, p, q]
first gone 0
vgone`)
}
