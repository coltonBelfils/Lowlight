// benchmarks/lowlight/arena.ll
// Builds a binary tree of 2^20 - 1 nodes in an `Arena`, one `alloc` per node, and walks it ten times.

define Node struct [
	value: int,
	left?: ?ref[Node],
	right?: ?ref[Node],
]

bind build = fn(arena: pin &Arena, depth: int, value: int) scoped ref[Node]: {
	if(depth == 0): func <- arena.alloc(Node[value: value, left?: none, right?: none])
	let left = build(&arena, depth - 1, value * 2)
	let right = build(&arena, depth - 1, value * 2 + 1)
	arena.alloc(Node[value: value, left?: left, right?: right])
}

bind sum = fn(n: ref[Node]) int: {
	let total = n.value
	if(n.left? as l): total += sum(l)
	if(n.right? as r): total += sum(r)
	total
}

bind main = fn(): {
	let arena = Arena.new()
	let root = build(&arena, 19, 1)
	let total = 0
	for(_ in 0..10): total += sum(root)
	println("arena(19) = $total")
}
