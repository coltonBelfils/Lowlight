// ref_list — Intrusive doubly linked list built purely from [`Ref`] pointers.
//
// Zero `unsafe` and zero imports. Unlike `ArenaList`, [`RefList`] does NOT own its nodes: callers
// supply node storage via a caller-owned [`Arena`] (for dynamic graphs, LRUs, and splices) or
// directly via stack `&node` references (for zero-heap-allocation lists).
//
// # Trade-offs
// - **`RefList` is a `scoped struct`:** the compiler statically prevents the list or any
//   [`ListNode`] reference from outliving the arena or stack frame that owns the nodes.
// - **O(1) arbitrary splicing:** `insert_before`, `insert_after`, `unlink`, `move_to_front`,
//   `move_to_back`, and `splice_back` mutate only neighbor links and never allocate or copy `T`.
// - **Works for non-`Copyable` `T`:** values live inside caller-owned [`ListNode`]s and are
//   borrowed in place.
// - **Why `Arena` beats stack locals for multiple nodes:** taking `&n1` and `&n2` at the same time
//   on mutable locals of a self-referential type (`ListNode[T]`) is conservatively rejected by
//   the compiler's aliasing analysis (`n1` may already refer to `n2`). A single stack `&node`
//   works with zero heap allocation; multiple linked nodes belong in a caller-owned [`Arena`].
// - **No `Collectable` comprehension support (`push_front_node` / `push_back_node` naming):**
//   [`RefList`] is intrusive and non-owning — it holds no [`Arena`] or allocator of its own, so
//   `push(&self, item: own T)` cannot allocate a [`ListNode`] that outlives the call (even with a
//   `.new()` constructor). Although [`RefList`] is zero-init-valid and could accept
//   `push(&self, node: Ref[ListNode[T]])` for pre-allocated nodes, `push` is intentionally omitted
//   and the node-linking methods are named `push_front_node` / `push_back_node` so ownership stays
//   explicit.

// A single node in a [`RefList`], carrying its value and intrusive `prev?`/`next?` links.
define ListNode[T] struct [
	value: T,
	prev?: ?Ref[ListNode[T]],
	next?: ?Ref[ListNode[T]],
]

// Constructs an unlinked [`ListNode`] (usable on the stack or moved into an [`Arena`]).
//
// # Ownership
// Takes ownership of `value`.
const ListNode[T].new = fn(value: own T) ListNode[T]:
	ListNode[T][value: own value, prev?: none, next?: none]

// Allocates an unlinked [`ListNode`] inside `arena` and returns a [`Ref`] to it.
//
// # Ownership
// Moves `value` into `arena`.
bind ListNode[T].alloc = fn(arena: Arena, value: own T) scoped(arena) Ref[ListNode[T]]:
	arena.alloc(ListNode[T].new(own value))

// An intrusive, non-owning doubly linked list of [`Ref[ListNode[T]]`] handles.
//
// # Example
// ```lowlight
// let arena = Arena.new()
// let list = RefList[string].new()
// let a = ListNode.alloc(arena, "alpha")
// let b = ListNode.alloc(arena, "beta")
// list.push_back_node(a)
// list.push_back_node(b)
// list.move_to_front(b)
// assert(list.to_string() == "RefList[beta, alpha]")
// ```
define RefList[T] scoped struct [
	_head?: ?Ref[ListNode[T]],
	_tail?: ?Ref[ListNode[T]],
	_len: int,
]

// Constructs an empty [`RefList`].
const RefList[T].new = fn() RefList[T]: RefList[T][_head?: none, _tail?: none, _len: 0]

// Returns the number of linked nodes.
const RefList[T].len = fn(self) int: self._len

// Reports whether the list has no nodes.
const RefList[T].is_empty = fn(self) bool: self._len == 0

// Returns the front node reference, or `none` if empty.
const RefList[T].head = fn(self) ?Ref[ListNode[T]]: self._head?

// Returns the back node reference, or `none` if empty.
const RefList[T].tail = fn(self) ?Ref[ListNode[T]]: self._tail?

// Links unlinked `node` at the front of the list in O(1) time.
const RefList[T].push_front_node = fn(&self, node: Ref[ListNode[T]]): {
	node.prev? = none
	node.next? = self._head?
	if(self._head? as head): head.prev? = node else: self._tail? = node
	self._head? = node
	self._len += 1
}

// Links unlinked `node` at the back of the list in O(1) time.
const RefList[T].push_back_node = fn(&self, node: Ref[ListNode[T]]): {
	node.prev? = self._tail?
	node.next? = none
	if(self._tail? as tail): tail.next? = node else: self._head? = node
	self._tail? = node
	self._len += 1
}

// Inserts unlinked `node` immediately before `target` (which must belong to `self`) in O(1) time.
const RefList[T].insert_before = fn(&self, target: Ref[ListNode[T]], node: Ref[ListNode[T]]): {
	bind prev? = target.prev?
	node.prev? = prev?
	node.next? = target
	target.prev? = node
	if(prev? as prev): prev.next? = node else: self._head? = node
	self._len += 1
}

// Inserts unlinked `node` immediately after `target` (which must belong to `self`) in O(1) time.
const RefList[T].insert_after = fn(&self, target: Ref[ListNode[T]], node: Ref[ListNode[T]]): {
	bind next? = target.next?
	node.prev? = target
	node.next? = next?
	target.next? = node
	if(next? as next): next.prev? = node else: self._tail? = node
	self._len += 1
}

// Removes `node` (which must belong to `self`) from the list in O(1) time and clears its links.
const RefList[T].unlink = fn(&self, node: Ref[ListNode[T]]): {
	bind prev? = node.prev?
	bind next? = node.next?
	if(prev? as prev): prev.next? = next? else: self._head? = next?
	if(next? as next): next.prev? = prev? else: self._tail? = prev?
	node.prev? = none
	node.next? = none
	self._len -= 1
}

// Unlinks and returns the front node, or `none` if empty.
const RefList[T].pop_front_node = fn(&self) ?Ref[ListNode[T]]: {
	bind node = self._head? ?? func <- none
	self.unlink(node)
	node
}

// Unlinks and returns the back node, or `none` if empty.
const RefList[T].pop_back_node = fn(&self) ?Ref[ListNode[T]]: {
	bind node = self._tail? ?? func <- none
	self.unlink(node)
	node
}

// Moves `node` (which must belong to `self`) to the front in O(1) time.
const RefList[T].move_to_front = fn(&self, node: Ref[ListNode[T]]): {
	if(self._head? as head): if(head == node): func <-
	self.unlink(node)
	self.push_front_node(node)
}

// Moves `node` (which must belong to `self`) to the back in O(1) time.
const RefList[T].move_to_back = fn(&self, node: Ref[ListNode[T]]): {
	if(self._tail? as tail): if(tail == node): func <-
	self.unlink(node)
	self.push_back_node(node)
}

// Moves every node from `other` onto the back of `self` in O(1) time without copying or allocating.
const RefList[T].splice_back = fn(&self, other: &RefList[T]): {
	bind other_head = other._head? ?? func <-
	bind other_tail = other._tail? ?? func <-
	bind other_len = other._len
	other._head? = none
	other._tail? = none
	other._len = 0
	if(self._tail? as tail): {
		tail.next? = other_head
		other_head.prev? = tail
	} else: self._head? = other_head
	self._tail? = other_tail
	self._len += other_len
}

// Reverses the list in place in O(n) time by swapping each node's links.
const RefList[T].reverse = fn(&self): {
	let cur? = self._head?
	while(true): {
		bind node = cur? ?? while <-
		bind prev? = node.prev?
		bind next? = node.next?
		node.prev? = next?
		node.next? = prev?
		cur? = next?
	}
	bind old_head? = self._head?
	self._head? = self._tail?
	self._tail? = old_head?
}

// Unlinks every node so they can be re-inserted cleanly, leaving the list empty.
const RefList[T].clear = fn(&self): {
	let cur? = self._head?
	while(true): {
		bind node = cur? ?? while <-
		bind next? = node.next?
		node.prev? = none
		node.next? = none
		cur? = next?
	}
	self._head? = none
	self._tail? = none
	self._len = 0
}

// Visits every value front to back without copying.
const RefList[T].each = fn(self, f: scoped cl(T)): {
	let cur? = self._head?
	while(true): {
		bind node = cur? ?? while <-
		bind next? = node.next?
		f(node.value)
		cur? = next?
	}
}

// Visits every value front to back with a mutable borrow.
const RefList[T].each_mut = fn(&self, f: scoped cl(&T)): {
	let cur? = self._head?
	while(true): {
		bind node = cur? ?? while <-
		bind next? = node.next?
		f(&node.value)
		cur? = next?
	}
}

// Reports whether any node holds a value equal to `item` (satisfies [`Containable`]).
const RefList[T].contains = fn(self, item: T) bool: {
	let cur? = self._head?
	while(true): {
		bind node = cur? ?? while <-
		bind next? = node.next?
		if(node.value == item): func <- true
		cur? = next?
	}
	false
}

// Returns copies of all values from front to back.
const RefList[T].to_list = fn(self) [T]: {
	let out = List[T].with_capacity(self._len)
	let cur? = self._head?
	while(true): {
		bind node = cur? ?? while <-
		bind next? = node.next?
		out.push(node.value.copy())
		cur? = next?
	}
	out
}

// Returns an iterator over copies of the values from front to back (satisfies [`Iterable`]).
const RefList[T].iter = fn(self) Iterator[T]: self.to_list().iter()

// Reports whether both lists hold equal values in the same order (satisfies [`Equatable`]).
const RefList[T].eq = fn(self, other: RefList[T]) bool: {
	if(self._len != other._len): func <- false
	let a? = self._head?
	let b? = other._head?
	while(true): {
		bind na = a? ?? while <-
		bind nb = b? ?? func <- false
		bind next_a? = na.next?
		bind next_b? = nb.next?
		if(na.value != nb.value): func <- false
		a? = next_a?
		b? = next_b?
	}
	true
}

// Formats the list as `RefList[a, b, ...]`, front to back (satisfies [`Printable`]).
const RefList[T].to_string = fn(self) string: {
	let out = "RefList["
	let first = true
	let cur? = self._head?
	while(true): {
		bind node = cur? ?? while <-
		bind next? = node.next?
		if(not first): out.push(", ")
		first = false
		out.push(node.value.to_string())
		cur? = next?
	}
	out + "]"
}

@test_only
define _NonCopyNodeData struct [
	id: int,
	name: string,
]

@test_only
bind _NonCopyNodeData.drop = fn(&self): {}

@test("RefList supports O(1) cursor edits, splicing, and LRU lookup in a caller Arena")
bind test_ref_list_arena = fn(): {
	let arena = Arena.new()
	let a = RefList[string].new()
	let n1 = ListNode[string].alloc(arena, "one")
	let n2 = ListNode[string].alloc(arena, "two")
	let n3 = ListNode[string].alloc(arena, "three")
	let n4 = ListNode[string].alloc(arena, "four")

	a.push_back_node(n2)
	a.insert_before(n2, n1)
	a.insert_after(n2, n4)
	a.insert_before(n4, n3)
	assert(a.to_string() == "RefList[one, two, three, four]", "cursor inserts")

	a.move_to_front(n3)
	a.move_to_back(n1)
	assert(a.to_string() == "RefList[three, two, four, one]", "move_to_front/back")

	a.unlink(n2)
	assert(a.len() == 3 and a.to_string() == "RefList[three, four, one]", "unlink middle")

	let b = RefList[string].new()
	b.push_back_node(n2)
	b.push_back_node(ListNode[string].alloc(arena, "five"))
	a.splice_back(&b)
	assert(b.is_empty() and a.len() == 5, "splice empties source")
	assert(a.to_string() == "RefList[three, four, one, two, five]", "splice order")

	a.reverse()
	assert(a.to_string() == "RefList[five, two, one, four, three]", "reverse")

	// Mini-LRU index: map keys directly to `Ref[ListNode[string]]` for O(1) touch.
	let index: #[string: Ref[ListNode[string]]] = #["one": n1, "four": n4]
	if(index.get("one") as hit): a.move_to_front(hit)
	assert(a.head()?.value == "one", "LRU touch via map of refs")

	if(a.pop_front_node() as p): assert(p == n1 and a.len() == 4, "pop_front_node")
	if(a.pop_back_node() as p): assert(p == n3 and a.len() == 3, "pop_back_node")

	a.clear()
	assert(a.is_empty(), "clear")
	a.push_front_node(n1)
	assert(a.len() == 1 and a.contains("one"), "re-insert after clear")
	let it = a.iter()
	assert(it.next() == "one", "iter")
}

@test("RefList links a stack-allocated node with zero heap allocation")
bind test_ref_list_stack_nodes = fn(): {
	let n1 = ListNode[int].new(10)
	let list = RefList[int].new()
	list.push_back_node(&n1)
	list.each_mut(cl(x: &int): {
		x += 5
	})
	assert(list.len() == 1 and list.to_string() == "RefList[15]", "single stack-linked node")
	assert(list.contains(15) and not list.contains(99), "contains on stack node")
}

@test("RefList works with non-Copyable resources and equality")
bind test_ref_list_non_copy_and_eq = fn(): {
	let arena = Arena.new()
	let items = RefList[_NonCopyNodeData].new()
	let x = ListNode[_NonCopyNodeData].alloc(arena, _NonCopyNodeData[id: 1, name: "a".copy()])
	let y = ListNode[_NonCopyNodeData].alloc(arena, _NonCopyNodeData[id: 2, name: "b".copy()])
	items.push_back_node(x)
	items.push_back_node(y)
	items.each_mut(cl(v: &_NonCopyNodeData): v.name.push("!"))
	assert(x.value.name == "a!" and y.value.name == "b!", "in-place mutation")

	let l1 = RefList[int].new()
	let l2 = RefList[int].new()
	for(i in 0..4): {
		l1.push_back_node(ListNode[int].alloc(arena, i))
		l2.push_back_node(ListNode[int].alloc(arena, i))
	}
	assert(l1 == l2, "structural equality")
	let _ = l2.pop_back_node()
	assert(l1 != l2, "different lengths are unequal")
}
