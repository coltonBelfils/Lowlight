package tests

import "testing"

// Ref[T] in collections, cells and functions, on both backends (LOW-749).
func TestRefs(t *testing.T) {
	t.Parallel()
	const src = `import "std/raw"
import "std/sync"

define Node struct [name: string, parent?: ?Ref[Node], kids: [Ref[Node]]]
define Group struct [name: string, nodes: [Ref[Node]]]
define Slot enum [full: Ref[Node], empty]

bind node = fn(name: string) Node: Node[name: name.copy(), parent?: none, kids: []]
bind leaf = fn(name: string, up: Ref[Node]) Node: Node[name: name.copy(), parent?: up, kids: []]
bind Node.up = fn(self) ?Ref[Node]: self.parent?
bind first[T] = fn(xs: [T]) T: xs[0]
bind rename = fn(n: Ref[Node], name: string): { n.name = name + "!" }

bind main = fn(): {
	let a = Arena.new()
	let r = a.alloc(node("root"))
	let l = a.alloc(leaf("leaf", r))
	r.kids.push(l)
	if(l.up() as p): {
		p.name = "top" + "!"
		l.kids.clear()
		println(p.name)
	}
	rename(first([l, r]), "first")
	println(l.name)

	let groups = [Group[name: "x" + "!", nodes: []]]
	groups[0].name = "y" + "!"
	groups[0].nodes.push(l)
	println("${groups[0].name} ${groups[0].nodes[0].name}")

	let cell = raw.Cell[[Ref[Node]]].new([l])
	unsafe {
		(*cell.get()).push(r)
		println((*cell.get())[1].name)
	}
	let guarded = sync.Mutex[[Ref[Node]]].new([l])
	lock(&g in guarded): g.push(r)
	lock(&g in guarded): {
		g[1].name = "locked" + "!"
		println("${g.len()} ${r.name}")
	}

	let seen: #[Ref[Node]] = #[]
	seen.insert(l)
	seen.insert(r)
	seen.insert(l)
	let depth: #[Ref[Node]: int] = #[]
	depth[l] = 1
	depth[r] = 2
	depth[l] = 3
	println("${seen.len()} ${seen.contains(r)} ${depth[l]} ${l == r} ${l == first([l])}")

	let two: [2: Ref[Node]] = [l, l]
	two[1] = r
	println(two[1].name)
	let t = +[l, 1]
	t.0.name = "tuple" + "!"
	println(l.name)
	for(s in [Slot.full(l), Slot.empty]): match(s):
		when full(x): { x.name = "enum" + "!" }
		default empty: println(l.name)
	for(x in [l, r]): { x.name = x.name + "?" }
	println("${l.name} ${r.name}")
}
`
	const want = "top!\nfirst!\ny! first!\ntop!\n2 locked!\n2 true 3 false true\nlocked!\ntuple!\nenum!\nenum!? locked!?\n"
	if got := runBothBackends(t, "refs", src); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}
