// Title: Linked structures
// Category: Ownership
// Order: 55

// A struct can own an arena and keep references into it.
// `scoped(arena)` says which field they refer to.
define Node struct [
	word: string,
	next?: ?Ref[Node],
]

define Queue struct [
	arena: Arena,
	first?: scoped(arena) ?Ref[Node],
	last?: scoped(arena) ?Ref[Node],
]

bind Queue.new = fn() Queue: Queue[arena: Arena.new(), first?: none, last?: none]

bind Queue.add = fn(&self, word: string): {
	let node = self.arena.alloc(Node[word: word.copy(), next?: none])
	if(self.last? as last): last.next? = node else: self.first? = node
	self.last? = node
}

bind Queue.print = fn(self): {
	let at? = self.first?
	while(true): {
		let node = at? ?? while <-
		print("${node.word} ")
		at? = node.next?
	}
	println()
}

bind main = fn(): {
	let q = Queue.new()
	q.add("one")
	q.add("two")

	// It owns all of its nodes, so it moves like any other value.
	let moved = own q
	moved.add("three")
	moved.print()
}
