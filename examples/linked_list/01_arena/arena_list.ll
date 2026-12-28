// arena_list — Doubly linked list backed by an owned [`Arena`] with sibling-scoped fields.
//
// Zero `unsafe` and zero imports. [`ArenaList`] owns an [`Arena`] as its first field and keeps
// its `_head?`, `_tail?`, and intrusive `_free?` pointers as `scoped(_arena)` fields (§7.6).
// Because the arena owns every node, the list itself is NOT a `scoped` type: it can be moved,
// returned from functions, and stored inside ordinary collections like `[ArenaList[T]]`.
//
// # Trade-offs
// - **No `Collectable` comprehension support:** `for(x in ...) T:` currently zero-initializes
//   the accumulator (`ExprLitZero`) instead of calling `T.new()`, which leaves `Arena`'s internal
//   `Cell` pointer null (crashing on the first `alloc` and on `drop`). Wrapping `_arena` in
//   `?Arena` cannot work around this because `scoped(_arena)` sibling fields require a direct
//   `Arena` field. `push` is intentionally omitted so comprehensions fail cleanly at compile time,
//   and can be added once Lowlight supports constructor-backed comprehensions (`LOW-987`).
// - **`pop_front` / `pop_back` require `Copyable`:** safe code cannot move ownership out of a
//   `Ref[T]`, so pops copy `value?` out before clearing the slot and returning the node to the
//   intrusive freelist. Pushing, lending (`front_at`/`back_at`), and mutating in place
//   (`front_ref`/`back_ref`/`each_mut`) work for ANY `T`, including non-`Copyable` resources.
// - **`clear` replaces `self`:** sibling-scoped `_arena` cannot be reset directly, so
//   `self = ArenaList[T].new()` drops every node and reclaims every chunk in one step.

define _Node[T] struct [
	// Holds `none` while the node sits on the intrusive `_free?` list.
	value?: ?T,
	prev?: ?Ref[_Node[T]],
	next?: ?Ref[_Node[T]],
]

// A doubly linked list whose nodes live in an owned [`Arena`] with an intrusive freelist.
//
// # Example
// ```lowlight
// let list = ArenaList[string].new()
// list.push_back("world")
// list.push_front("hello")
// assert(list.pop_front() == "hello")
// assert(list.front_at() == "world")
// ```
define ArenaList[T] struct [
	// Must be declared before every `scoped(_arena)` field (§7.6).
	_arena: Arena,
	_head?: scoped(_arena) ?Ref[_Node[T]],
	_tail?: scoped(_arena) ?Ref[_Node[T]],
	// Singly linked through `next?`; reuses popped nodes in O(1) without growing the arena.
	_free?: scoped(_arena) ?Ref[_Node[T]],
	_len: int,
]

// Constructs an empty [`ArenaList`].
bind ArenaList[T].new = fn() ArenaList[T]:
	ArenaList[T][_arena: Arena.new(), _head?: none, _tail?: none, _free?: none, _len: 0]

// Constructs an empty [`ArenaList`] whose first arena chunk reserves `bytes` bytes.
bind ArenaList[T].with_capacity = fn(bytes: int) ArenaList[T]: ArenaList[T][
	_arena: Arena.with_capacity(bytes),
	_head?: none,
	_tail?: none,
	_free?: none,
	_len: 0,
]

// Returns the number of elements in the list.
bind ArenaList[T].len = fn(self) int: self._len

// Reports whether the list contains no elements.
bind ArenaList[T].is_empty = fn(self) bool: self._len == 0

// Returns the bytes handed out by the backing arena (including recycled freelist nodes).
bind ArenaList[T].bytes_used = fn(self) int: self._arena.bytes_used()

// Inserts `item` at the front of the list in O(1) time.
//
// # Ownership
// Takes ownership of `item`.
bind ArenaList[T].push_front = fn(&self, item: own T): {
	bind node = if(self._free? as free_node): {
		self._free? = free_node.next?
		free_node.value? = own item
		free_node.prev? = none
		free_node.next? = none
		free_node
	} else: self._arena.alloc(_Node[T][value?: own item, prev?: none, next?: none])
	if(self._head? as head): {
		node.next? = head
		head.prev? = node
	} else: self._tail? = node
	self._head? = node
	self._len += 1
}

// Inserts `item` at the back of the list in O(1) time.
//
// # Ownership
// Takes ownership of `item`.
bind ArenaList[T].push_back = fn(&self, item: own T): {
	bind node = if(self._free? as free_node): {
		self._free? = free_node.next?
		free_node.value? = own item
		free_node.prev? = none
		free_node.next? = none
		free_node
	} else: self._arena.alloc(_Node[T][value?: own item, prev?: none, next?: none])
	if(self._tail? as tail): {
		node.prev? = tail
		tail.next? = node
	} else: self._head? = node
	self._tail? = node
	self._len += 1
}

// Removes and returns a copy of the front element in O(1) time, or `none` if empty.
//
// Requires `T` to be [`Copyable`]; see the module note for why safe arena pops copy out.
bind ArenaList[T].pop_front = fn(&self) ?T: {
	bind node = self._head? ?? func <- none
	bind next? = node.next?

	// Copy the value before mutating `node.value?` so the §7.4 by-field borrow ends first.
	let out? = if(node.value? as v): v.copy() else: none
	node.value? = none
	node.prev? = none
	node.next? = self._free?
	self._free? = node
	self._head? = next?
	if(next? as next): next.prev? = none else: self._tail? = none
	self._len -= 1
	out?
}

// Removes and returns a copy of the back element in O(1) time, or `none` if empty.
//
// Requires `T` to be [`Copyable`]; see the module note for why safe arena pops copy out.
bind ArenaList[T].pop_back = fn(&self) ?T: {
	bind node = self._tail? ?? func <- none
	bind prev? = node.prev?

	// Copy the value before mutating `node.value?` so the §7.4 by-field borrow ends first.
	let out? = if(node.value? as v): v.copy() else: none
	node.value? = none
	node.prev? = none
	node.next? = self._free?
	self._free? = node
	self._tail? = prev?
	if(prev? as prev): prev.next? = none else: self._head? = none
	self._len -= 1
	out?
}

// Returns a copy of the front element, or `none` if empty.
bind ArenaList[T].front = fn(self) ?T: {
	bind node = self._head? ?? func <- none
	if(node.value? as v): v.copy() else: none
}

// Returns a copy of the back element, or `none` if empty.
bind ArenaList[T].back = fn(self) ?T: {
	bind node = self._tail? ?? func <- none
	if(node.value? as v): v.copy() else: none
}

// Lends the front element without copying it, or `none` if empty.
bind ArenaList[T].front_at = fn(self) scoped ?T:
	if(self._head? as node): node.value? else: none

// Lends the back element without copying it, or `none` if empty.
bind ArenaList[T].back_at = fn(self) scoped ?T:
	if(self._tail? as node): node.value? else: none

// Returns a mutable reference to the front element, or `none` if empty.
bind ArenaList[T].front_ref = fn(&self) scoped ?Ref[T]: {
	if(&self._head? as head): if(&head.value? as v): func <- &v
	none
}

// Returns a mutable reference to the back element, or `none` if empty.
bind ArenaList[T].back_ref = fn(&self) scoped ?Ref[T]: {
	if(&self._tail? as tail): if(&tail.value? as v): func <- &v
	none
}

// Visits every element front to back without copying.
bind ArenaList[T].each = fn(self, f: scoped cl(T)): {
	let cur? = self._head?
	while(true): {
		bind node = cur? ?? while <-
		bind next? = node.next?
		if(node.value? as v): f(v)
		cur? = next?
	}
}

// Visits every element front to back with a mutable borrow.
bind ArenaList[T].each_mut = fn(&self, f: scoped cl(&T)): {
	let cur? = self._head?
	while(true): {
		bind node = cur? ?? while <-
		bind next? = node.next?
		if(&node.value? as v): f(&v)
		cur? = next?
	}
}

// Reverses the list in place in O(n) time by swapping each node's links.
bind ArenaList[T].reverse = fn(&self): {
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

// Drops every element and releases all arena chunks by replacing `self`.
bind ArenaList[T].clear = fn(&self): {
	self = ArenaList[T].new()
}

// Reports whether any element equals `item` (satisfies [`Containable`]).
bind ArenaList[T].contains = fn(self, item: T) bool: {
	let cur? = self._head?
	while(true): {
		bind node = cur? ?? while <-
		bind next? = node.next?
		if(node.value? as v): if(v == item): func <- true
		cur? = next?
	}
	false
}

// Returns copies of all elements from front to back.
bind ArenaList[T].to_list = fn(self) [T]: {
	let out = List[T].with_capacity(self._len)
	let cur? = self._head?
	while(true): {
		bind node = cur? ?? while <-
		bind next? = node.next?
		if(node.value? as v): out.push(v.copy())
		cur? = next?
	}
	out
}

// Returns an iterator over copies of the elements from front to back (satisfies [`Iterable`]).
bind ArenaList[T].iter = fn(self) Iterator[T]: self.to_list().iter()

// Returns an independent deep copy of the list.
bind ArenaList[T].copy = fn(self) ArenaList[T]: {
	let out = ArenaList[T].new()
	let cur? = self._head?
	while(true): {
		bind node = cur? ?? while <-
		bind next? = node.next?
		if(node.value? as v): out.push_back(v.copy())
		cur? = next?
	}
	out
}

// Reports whether both lists hold equal elements in the same order (satisfies [`Equatable`]).
bind ArenaList[T].eq = fn(self, other: ArenaList[T]) bool: {
	if(self._len != other._len): func <- false
	let a? = self._head?
	let b? = other._head?
	while(true): {
		bind na = a? ?? while <-
		bind nb = b? ?? func <- false
		bind next_a? = na.next?
		bind next_b? = nb.next?
		if(na.value? as va):
			if(nb.value? as vb): {
				if(va != vb): func <- false
			} else: func <- false
		else if(nb.value? != none): func <- false
		a? = next_a?
		b? = next_b?
	}
	true
}

// Formats the list as `ArenaList[a, b, ...]`, front to back (satisfies [`Printable`]).
bind ArenaList[T].to_string = fn(self) string: {
	let out = "ArenaList["
	let first = true
	let cur? = self._head?
	while(true): {
		bind node = cur? ?? while <-
		bind next? = node.next?
		if(not first): out.push(", ")
		first = false
		if(node.value? as v): out.push(v.to_string())
		cur? = next?
	}
	out + "]"
}

@test_only
define _NonCopyItem struct [
	id: int,
	label: string,
]

@test_only
bind _NonCopyItem.drop = fn(&self): {}

@test("ArenaList pushes, pops, lends, mutates, and reuses freelist slots")
bind test_arena_list_basic = fn(): {
	let list = ArenaList[string].new()
	assert(list.is_empty() and list.len() == 0, "new list is empty")
	assert(list.pop_front() == none and list.pop_back() == none, "empty pops return none")
	assert(list.front() == none and list.back() == none, "empty peeks return none")

	list.push_back("b" + "")
	assert(list.front() == "b" and list.back() == "b" and list.len() == 1, "single item")
	list.push_front("a" + "")
	list.push_back("c" + "")
	assert(list.to_string() == "ArenaList[a, b, c]", "push order")

	assert(list.front_at() == "a" and list.back_at() == "c", "lent peeks")
	if(list.front_ref() as f): f.push("!")
	if(list.back_ref() as b): b.push("?")
	assert(list.to_string() == "ArenaList[a!, b, c?]", "mutable ref updates in place")

	assert(list.pop_front() == "a!" and list.pop_back() == "c?", "pops return updated values")
	assert(list.len() == 1 and list.front() == "b", "middle survives")

	// Repeated push/pop cycles reuse the intrusive freelist instead of growing the arena.
	bind baseline = list.bytes_used()
	for(i in 0..500): {
		list.push_back("item_$i")
		assert(list.pop_front() != none, "popped item")
	}
	assert(list.bytes_used() == baseline, "freelist kept arena memory flat")
	assert(list.pop_back() == "item_499" and list.is_empty(), "drains back to empty")
}

@test("ArenaList moves cleanly, reverses, compares, iterates, and clears")
bind test_arena_list_ops = fn(): {
	let a = ArenaList[int].new()
	for(i in 0..5): a.push_back(i)
	let b = a.copy()
	a.reverse()
	assert(a.to_string() == "ArenaList[4, 3, 2, 1, 0]", "reverse")
	assert(b.to_string() == "ArenaList[0, 1, 2, 3, 4]", "copy is independent")
	assert(a != b and a.contains(3) and not a.contains(99), "eq and contains")
	bind matched = match(2):
		when in a: true
		default: false
	assert(matched, "when in uses Containable")

	let sum = 0
	a.each(cl(x: int): {
		&sum += x
	})
	assert(sum == 10, "each sums elements")
	a.each_mut(cl(x: &int): {
		x *= 2
	})
	assert(a.to_string() == "ArenaList[8, 6, 4, 2, 0]", "each_mut doubles in place")

	let it = b.iter()
	assert(it.next() == 0 and it.next() == 1, "iter yields front to back")

	// Move ArenaList values freely inside ordinary variables and lists.
	let moved = own a
	let bucket: [ArenaList[int]] = [own moved, own b]
	assert(bucket.len() == 2 and bucket[0].front() == 8 and bucket[1].back() == 4, "stored in list")
	bucket[0].clear()
	assert(bucket[0].is_empty() and bucket[0].bytes_used() == 0, "clear reclaims arena")
}

@test("ArenaList handles non-Copyable resources and large lists")
bind test_arena_list_non_copy_and_large = fn(): {
	let items = ArenaList[_NonCopyItem].new()
	items.push_back(_NonCopyItem[id: 1, label: "one".copy()])
	items.push_front(_NonCopyItem[id: 0, label: "zero".copy()])
	if(items.front_ref() as f): f.label.push("!")
	items.each_mut(cl(x: &_NonCopyItem): {
		x.id += 10
	})
	let total = 0
	items.each(cl(x: _NonCopyItem): {
		&total += x.id
	})
	assert(total == 21 and items.len() == 2, "mutated and visited non-copyable items")
	items.clear()
	assert(items.is_empty(), "clear drops non-copyable items cleanly")

	let big = ArenaList[int].with_capacity(1024)
	for(i in 0..10000): big.push_back(i)
	assert(big.len() == 10000 and big.front() == 0 and big.back() == 9999, "10k nodes")
	big.clear()
	assert(big.is_empty(), "10k clear")
}
