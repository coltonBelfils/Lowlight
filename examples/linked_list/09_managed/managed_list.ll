// managed_list — Blueprint linked lists for Managed Lowlight (`memory = "managed"`).
//
// NOTE: NOT compiled on `main` yet. Managed Lowlight (`shared struct`, reference-counted values,
// and automatic cycle collection) is specified in `design/managed.md` (epic `LOW-861`); `shared
// struct` lands in Managed step 5 (`LOW-888`). This file follows `design/managed.md` strictly:
// - Zero `own` keywords (`own` is a compile error in managed code, §3.4 & §16.11).
// - Zero `Ref`, `SliceRef`, `Arena`, `scoped`, `unsafe`, `extern`, `std/raw`, or `Weak`.
// - Automatic Bacon-Rajan cycle reclamation frees dead `prev?`/`next?` cycles transparently.
//
// # The Crucial Managed Design Choice (Value vs Shared, §4 & §9)
// This module shows BOTH idiomatic Managed Lowlight patterns side by side:
// 1. [`LinkedList`]: a **Value** type with Copy-on-Write semantics (like `[T]`, `Map`, `Deque`).
//    It MUST implement a hand-written `copy` method! Without `copy`, `let b = a` would share the
//    same `_Node` chain directly (§4 row 5), so mutating `b` would unexpectedly mutate `a`.
//    With `copy`, `let b = a` shares cheaply in O(1), and the first write to `b` triggers `copy()`
//    so the two lists remain independent values. Because an all-zero `LinkedList` is valid and
//    empty, it implements `Collectable` via `push`.
// 2. [`SharedLinkedList`] + [`ListNode`]: a **`shared` reference-identity** type where `let b = a`
//    intentionally aliases the same list and callers keep `ListNode[T]` handles for O(1) cursor
//    splicing (`insert_before`, `insert_after`, `unlink`, `move_to_front`, `splice_back`). It
//    omits `Collectable` `push` because a `shared struct` requires heap allocation rather than
//    all-zero `ExprLitZero` initialization (and `push_back` returns a `ListNode[T]` handle).

// =============================================================================
// 1. Value-Semantic (Copy-on-Write) Doubly Linked List
// =============================================================================

define _Node[T] shared struct [
	value: T,
	prev?: ?_Node[T],
	next?: ?_Node[T],
]

// A value-semantic doubly linked list whose nodes are automatically reference-counted and cycle-safe.
//
// Assigning `let b = a` shares storage cheaply until one copy is mutated, at which point Managed
// Lowlight calls [`LinkedList.copy`] so `a` and `b` stay completely independent.
//
// # Example
// ```lowlight
// let a = LinkedList[string].new()
// a.push_back("alpha")
// let b = a
// b.push_back("beta")
// assert(a.len() == 1 and b.len() == 2)
// ```
define LinkedList[T] struct [
	_head?: ?_Node[T],
	_tail?: ?_Node[T],
	_len: int,
]

// Constructs an empty [`LinkedList`].
bind LinkedList[T].new = fn() LinkedList[T]:
	LinkedList[T][_head?: none, _tail?: none, _len: 0]

// Returns the number of elements in the list.
bind LinkedList[T].len = fn(self) int: self._len

// Reports whether the list contains no elements.
bind LinkedList[T].is_empty = fn(self) bool: self._len == 0

// Inserts `item` at the front in O(1) time.
bind LinkedList[T].push_front = fn(&self, item: T): {
	bind node = _Node[T][value: item, prev?: none, next?: self._head?]
	if(self._head? as head): head.prev? = node else: self._tail? = node
	self._head? = node
	self._len += 1
}

// Inserts `item` at the back in O(1) time.
bind LinkedList[T].push_back = fn(&self, item: T): {
	bind node = _Node[T][value: item, prev?: self._tail?, next?: none]
	if(self._tail? as tail): tail.next? = node else: self._head? = node
	self._tail? = node
	self._len += 1
}

// Appends `item` at the back (satisfies [`Collectable`], for comprehensions).
bind LinkedList[T].push = fn(&self, item: T): self.push_back(item)

// Removes and returns the front element in O(1) time, or `none` if empty.
bind LinkedList[T].pop_front = fn(&self) ?T: {
	bind head = self._head? ?? func <- none
	bind next? = head.next?
	head.prev? = none
	head.next? = none
	self._head? = next?
	if(next? as next): next.prev? = none else: self._tail? = none
	self._len -= 1
	head.value
}

// Removes and returns the back element in O(1) time, or `none` if empty.
bind LinkedList[T].pop_back = fn(&self) ?T: {
	bind tail = self._tail? ?? func <- none
	bind prev? = tail.prev?
	tail.prev? = none
	tail.next? = none
	self._tail? = prev?
	if(prev? as prev): prev.next? = none else: self._head? = none
	self._len -= 1
	tail.value
}

// Returns the front element, or `none` if empty.
bind LinkedList[T].front = fn(self) ?T:
	if(self._head? as head): head.value else: none

// Returns the back element, or `none` if empty.
bind LinkedList[T].back = fn(self) ?T:
	if(self._tail? as tail): tail.value else: none

// Reverses the list in place in O(n) time by swapping each node's links.
bind LinkedList[T].reverse = fn(&self): {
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

// Unlinks every node so refcounts drop to zero immediately without waiting for cycle collection.
bind LinkedList[T].clear = fn(&self): {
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

// Visits every element front to back.
bind LinkedList[T].each = fn(self, f: scoped cl(T)): {
	let cur? = self._head?
	while(true): {
		bind node = cur? ?? while <-
		bind next? = node.next?
		f(node.value)
		cur? = next?
	}
}

// Visits every element front to back with a mutable borrow.
bind LinkedList[T].each_mut = fn(&self, f: scoped cl(&T)): {
	let cur? = self._head?
	while(true): {
		bind node = cur? ?? while <-
		bind next? = node.next?
		f(&node.value)
		cur? = next?
	}
}

// Reports whether any element equals `item` (satisfies [`Containable`]).
bind LinkedList[T].contains = fn(self, item: T) bool: {
	let cur? = self._head?
	while(true): {
		bind node = cur? ?? while <-
		if(node.value == item): func <- true
		cur? = node.next?
	}
	false
}

// Returns all elements from front to back as a list.
bind LinkedList[T].to_list = fn(self) [T]: {
	let out: [T] = []
	let cur? = self._head?
	while(true): {
		bind node = cur? ?? while <-
		out.push(node.value)
		cur? = node.next?
	}
	out
}

// Returns an iterator over the elements from front to back (satisfies [`Iterable`]).
bind LinkedList[T].iter = fn(self) Iterator[T]: self.to_list().iter()

// Returns an independent deep copy of the node chain.
//
// Required for Value/Copy-on-Write semantics in Managed Lowlight (§4, §9): without a hand-written
// `copy`, `let b = a` would silently alias the same `_Node` chain on mutation.
bind LinkedList[T].copy = fn(self) LinkedList[T]: {
	let out = LinkedList[T].new()
	let cur? = self._head?
	while(true): {
		bind node = cur? ?? while <-
		out.push_back(node.value)
		cur? = node.next?
	}
	out
}

// Reports whether both lists hold equal elements in the same order (satisfies [`Equatable`]).
bind LinkedList[T].eq = fn(self, other: LinkedList[T]) bool: {
	if(self._len != other._len): func <- false
	let a? = self._head?
	let b? = other._head?
	while(true): {
		bind na = a? ?? while <-
		bind nb = b? ?? func <- false
		if(na.value != nb.value): func <- false
		a? = na.next?
		b? = nb.next?
	}
	true
}

// Formats the list as `LinkedList[a, b, ...]`, front to back (satisfies [`Printable`]).
bind LinkedList[T].to_string = fn(self) string: {
	let out = "LinkedList["
	let first = true
	let cur? = self._head?
	while(true): {
		bind node = cur? ?? while <-
		if(not first): out.push(", ")
		first = false
		out.push(node.value.to_string())
		cur? = node.next?
	}
	out + "]"
}

// =============================================================================
// 2. Reference-Identity Shared Doubly Linked List (O(1) Node Cursors)
// =============================================================================

// A reference-identity node owned cooperatively by its holders and reclaimed automatically even
// when linked into cycles.
define ListNode[T] shared struct [
	value: T,
	prev?: ?ListNode[T],
	next?: ?ListNode[T],
]

// A shared, reference-identity doubly linked list supporting O(1) cursor splicing without `Weak`.
//
// Unlike [`LinkedList`], `let b = a` intentionally refers to the exact same list, and callers can
// store [`ListNode`] handles directly in maps (such as an LRU cache) with zero lifetime plumbing.
// Omits `Collectable` `push`: a `shared struct` cannot be zero-initialized (`ExprLitZero`), and
// `push_front` / `push_back` return a [`ListNode`] handle.
//
// # Example
// ```lowlight
// let list = SharedLinkedList[string].new()
// let a = list.push_back("alpha")
// let b = list.push_back("beta")
// list.move_to_front(b)
// assert(a.value == "alpha" and list.front() == "beta")
// ```
define SharedLinkedList[T] shared struct [
	_head?: ?ListNode[T],
	_tail?: ?ListNode[T],
	_len: int,
]

// Constructs an empty [`SharedLinkedList`].
bind SharedLinkedList[T].new = fn() SharedLinkedList[T]:
	SharedLinkedList[T][_head?: none, _tail?: none, _len: 0]

// Returns the number of elements in the list.
bind SharedLinkedList[T].len = fn(self) int: self._len

// Reports whether the list contains no elements.
bind SharedLinkedList[T].is_empty = fn(self) bool: self._len == 0

// Inserts `item` at the front in O(1) time and returns its [`ListNode`] handle.
bind SharedLinkedList[T].push_front = fn(&self, item: T) ListNode[T]: {
	bind node = ListNode[T][value: item, prev?: none, next?: self._head?]
	if(self._head? as head): head.prev? = node else: self._tail? = node
	self._head? = node
	self._len += 1
	node
}

// Inserts `item` at the back in O(1) time and returns its [`ListNode`] handle.
bind SharedLinkedList[T].push_back = fn(&self, item: T) ListNode[T]: {
	bind node = ListNode[T][value: item, prev?: self._tail?, next?: none]
	if(self._tail? as tail): tail.next? = node else: self._head? = node
	self._tail? = node
	self._len += 1
	node
}

// Inserts `item` immediately before `target` in O(1) time and returns the new node.
bind SharedLinkedList[T].insert_before = fn(&self, target: ListNode[T], item: T) ListNode[T]: {
	bind prev? = target.prev?
	bind node = ListNode[T][value: item, prev?: prev?, next?: target]
	target.prev? = node
	if(prev? as prev): prev.next? = node else: self._head? = node
	self._len += 1
	node
}

// Inserts `item` immediately after `target` in O(1) time and returns the new node.
bind SharedLinkedList[T].insert_after = fn(&self, target: ListNode[T], item: T) ListNode[T]: {
	bind next? = target.next?
	bind node = ListNode[T][value: item, prev?: target, next?: next?]
	target.next? = node
	if(next? as next): next.prev? = node else: self._tail? = node
	self._len += 1
	node
}

// Removes `node` from the list in O(1) time and clears its neighbor links.
bind SharedLinkedList[T].unlink = fn(&self, node: ListNode[T]): {
	bind prev? = node.prev?
	bind next? = node.next?
	if(prev? as prev): prev.next? = next? else: self._head? = next?
	if(next? as next): next.prev? = prev? else: self._tail? = prev?
	node.prev? = none
	node.next? = none
	self._len -= 1
}

// Moves `node` to the front of the list in O(1) time.
bind SharedLinkedList[T].move_to_front = fn(&self, node: ListNode[T]): {
	if(self._head? as head): if(head == node): func <-
	self.unlink(node)
	node.next? = self._head?
	if(self._head? as head): head.prev? = node else: self._tail? = node
	self._head? = node
	self._len += 1
}

// Moves every node from `other` onto the back of `self` in O(1) time.
bind SharedLinkedList[T].splice_back = fn(&self, other: SharedLinkedList[T]): {
	bind other_head = other._head? ?? func <-
	bind other_tail = other._tail? ?? func <-
	bind other_len = other._len
	other._head? = none
	other._tail? = none
	other._len = 0
	if(self._tail? as tail): {
		tail.next? = other_head
		other_head.prev? = tail
	} else: {
		self._head? = other_head
	}
	self._tail? = other_tail
	self._len += other_len
}

// Returns the front value, or `none` if empty.
bind SharedLinkedList[T].front = fn(self) ?T:
	if(self._head? as head): head.value else: none

// Returns the back value, or `none` if empty.
bind SharedLinkedList[T].back = fn(self) ?T:
	if(self._tail? as tail): tail.value else: none

// Unlinks every node so refcounts drop to zero immediately.
bind SharedLinkedList[T].clear = fn(&self): {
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

// Formats the list as `SharedLinkedList[a, b, ...]`, front to back (satisfies [`Printable`]).
bind SharedLinkedList[T].to_string = fn(self) string: {
	let out = "SharedLinkedList["
	let first = true
	let cur? = self._head?
	while(true): {
		bind node = cur? ?? while <-
		if(not first): out.push(", ")
		first = false
		out.push(node.value.to_string())
		cur? = node.next?
	}
	out + "]"
}

@test("LinkedList preserves value-semantic Copy-on-Write isolation")
bind test_managed_value_list = fn(): {
	let a = LinkedList[string].new()
	a.push_back("alpha")
	a.push_back("beta")
	let b = a
	b.push_back("gamma")
	assert(a.to_string() == "LinkedList[alpha, beta]", "original stays unchanged")
	assert(b.to_string() == "LinkedList[alpha, beta, gamma]", "mutated copy diverges")
	assert(b.pop_front() == "alpha" and b.pop_back() == "gamma", "pops")
	b.clear()
	assert(b.is_empty() and a.len() == 2, "clear affects only b")
}

@test("SharedLinkedList aliases intentionally and supports O(1) cursor splicing")
bind test_managed_shared_list = fn(): {
	let a = SharedLinkedList[string].new()
	let alias = a
	let n1 = a.push_back("one")
	let n3 = a.push_back("three")
	let n2 = a.insert_before(n3, "two")
	assert(alias.len() == 3, "alias observes shared mutations")
	alias.move_to_front(n2)
	assert(a.to_string() == "SharedLinkedList[two, one, three]", "move_to_front")

	let b = SharedLinkedList[string].new()
	let _ = b.push_back("four")
	a.splice_back(b)
	assert(b.is_empty() and a.len() == 4, "splice_back moves nodes in O(1)")
	assert(n1.value == "one" and a.to_string() == "SharedLinkedList[two, one, three, four]", "order")
}
