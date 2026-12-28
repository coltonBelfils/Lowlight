// pool_list — Generational-handle doubly linked list built on `std/pool`.
//
// Zero `unsafe`. Imports only `std/pool`. Every push returns a stale-safe [`NodeId`] that
// callers can store in maps, sets, or structs for O(1) arbitrary lookup, mutation (`list[id]`),
// reordering (`move_to_front`), and removal (`remove_node`).
//
// # Trade-offs
// - **Stale-handle safe:** removing a node bumps its slot generation in the underlying
//   [`pool.Pool`], so old [`NodeId`]s are rejected cleanly even after their slot is reused.
// - **Safe non-`Copyable` removal:** `pool.Pool.take` + `_PoolNode.into_value(own self)` moves
//   `T` out without copying or `unsafe`.
// - **Supports `Collectable` and `PlaceIndexable[NodeId[T], T]`:** an all-zero [`PoolList`] is
//   valid and empty, and `list[id]` reads or mutates the node's value directly in place.
// - **Flat `Drop`:** destroying the backing pool's slot vector is non-recursive and stack-safe.

import "std/pool"

define _PoolNode[T] struct [
	value: T,
	prev?: ?pool.Handle[_PoolNode[T]],
	next?: ?pool.Handle[_PoolNode[T]],
]

// Extracts `value` by move (`Handle` fields are plain).
const _PoolNode[T].into_value = fn(own self) T: own self.value

// Stable, stale-safe cursor referencing a node inside a [`PoolList`].
//
// Satisfies `Equatable`, `Hashable`, and `Printable`, so it can serve directly as a map key or
// value (for example, `#[K: NodeId[V]]` in an LRU cache).
define NodeId[T] struct [
	_handle: pool.Handle[_PoolNode[T]]
]

// Reports whether `self` and `other` identify the same node and generation (satisfies [`Equatable`]).
const NodeId[T].eq = fn(self, other: NodeId[T]) bool: self._handle == other._handle

// Computes a hash digest for `self` (satisfies [`Hashable`]).
const NodeId[T].hash = fn(self) u64: self._handle.hash()

// Formats this node identifier (satisfies [`Printable`]).
const NodeId[T].to_string = fn(self) string:
	"NodeId(${self._handle.index}:${self._handle.generation})"

// A doubly linked list backed by a generational [`pool.Pool`] with stale-safe O(1) cursors.
//
// # Example
// ```lowlight
// let list = PoolList[string].new()
// let a = list.push_back("alpha")
// let b = list.push_back("beta")
// list.move_to_front(b)
// list[a].push("!")
// assert(list.to_string() == "PoolList[beta, alpha!]")
// ```
define PoolList[T] struct [
	_pool: pool.Pool[_PoolNode[T]],
	_head?: ?pool.Handle[_PoolNode[T]],
	_tail?: ?pool.Handle[_PoolNode[T]],
]

// Constructs an empty [`PoolList`].
bind PoolList[T].new = fn() PoolList[T]:
	PoolList[T][_pool: pool.Pool[_PoolNode[T]].new(), _head?: none, _tail?: none]

// Returns the number of live elements in the list.
bind PoolList[T].len = fn(self) int: self._pool.len()

// Reports whether the list contains no elements.
bind PoolList[T].is_empty = fn(self) bool: self._pool.is_empty()

// Reports whether `id` still refers to a live node in this list.
bind PoolList[T].has = fn(self, id: NodeId[T]) bool: self._pool.has(id._handle)

// Unlinks a live handle `h` from the list without freeing its pool slot.
bind PoolList[T]._unlink = fn(&self, h: pool.Handle[_PoolNode[T]]): {
	bind prev? = self._pool[h].prev?
	bind next? = self._pool[h].next?
	if(prev? as prev): self._pool[prev].next? = next? else: self._head? = next?
	if(next? as next): self._pool[next].prev? = prev? else: self._tail? = prev?
	self._pool[h].prev? = none
	self._pool[h].next? = none
}

// Inserts `item` at the front in O(1) time and returns its [`NodeId`].
//
// # Ownership
// Takes ownership of `item`.
bind PoolList[T].push_front = fn(&self, item: own T) NodeId[T]: {
	bind old_head? = self._head?
	bind h = self._pool.alloc(_PoolNode[T][value: own item, prev?: none, next?: old_head?])
	if(old_head? as old_head): self._pool[old_head].prev? = h else: self._tail? = h
	self._head? = h
	NodeId[T][_handle: h]
}

// Inserts `item` at the back in O(1) time and returns its [`NodeId`].
//
// # Ownership
// Takes ownership of `item`.
bind PoolList[T].push_back = fn(&self, item: own T) NodeId[T]: {
	bind old_tail? = self._tail?
	bind h = self._pool.alloc(_PoolNode[T][value: own item, prev?: old_tail?, next?: none])
	if(old_tail? as old_tail): self._pool[old_tail].next? = h else: self._head? = h
	self._tail? = h
	NodeId[T][_handle: h]
}

// Appends `item` at the back (satisfies [`Collectable`], for comprehensions).
//
// # Ownership
// Takes ownership of `item`.
bind PoolList[T].push = fn(&self, item: own T): {
	let _ = self.push_back(own item)
}

// Removes and returns the front element in O(1) time without copying, or `none` if empty.
bind PoolList[T].pop_front = fn(&self) ?T: {
	bind h = self._head? ?? func <- none
	self.remove_node(NodeId[T][_handle: h])
}

// Removes and returns the back element in O(1) time without copying, or `none` if empty.
bind PoolList[T].pop_back = fn(&self) ?T: {
	bind h = self._tail? ?? func <- none
	self.remove_node(NodeId[T][_handle: h])
}

// Returns the front [`NodeId`], or `none` if empty.
bind PoolList[T].front_id = fn(self) ?NodeId[T]:
	if(self._head? as h): NodeId[T][_handle: h] else: none

// Returns the back [`NodeId`], or `none` if empty.
bind PoolList[T].back_id = fn(self) ?NodeId[T]:
	if(self._tail? as h): NodeId[T][_handle: h] else: none

// Returns the [`NodeId`] following `id`, or `none` if `id` is stale or the tail.
bind PoolList[T].next_id = fn(self, id: NodeId[T]) ?NodeId[T]: {
	if(not self._pool.has(id._handle)): func <- none
	if(self._pool[id._handle].next? as next): NodeId[T][_handle: next] else: none
}

// Returns the [`NodeId`] preceding `id`, or `none` if `id` is stale or the head.
bind PoolList[T].prev_id = fn(self, id: NodeId[T]) ?NodeId[T]: {
	if(not self._pool.has(id._handle)): func <- none
	if(self._pool[id._handle].prev? as prev): NodeId[T][_handle: prev] else: none
}

// Inserts `item` immediately before `target` in O(1) time, returning the new [`NodeId`], or
// `none` (dropping `item`) if `target` is stale.
//
// # Ownership
// Consumes `item`.
bind PoolList[T].insert_before = fn(&self, target: NodeId[T], item: own T) ?NodeId[T]: {
	if(not self._pool.has(target._handle)): func <- none
	bind prev? = self._pool[target._handle].prev?
	bind h = self._pool.alloc(_PoolNode[T][value: own item, prev?: prev?, next?: target._handle])
	self._pool[target._handle].prev? = h
	if(prev? as prev): self._pool[prev].next? = h else: self._head? = h
	NodeId[T][_handle: h]
}

// Inserts `item` immediately after `target` in O(1) time, returning the new [`NodeId`], or
// `none` (dropping `item`) if `target` is stale.
//
// # Ownership
// Consumes `item`.
bind PoolList[T].insert_after = fn(&self, target: NodeId[T], item: own T) ?NodeId[T]: {
	if(not self._pool.has(target._handle)): func <- none
	bind next? = self._pool[target._handle].next?
	bind h = self._pool.alloc(_PoolNode[T][value: own item, prev?: target._handle, next?: next?])
	self._pool[target._handle].next? = h
	if(next? as next): self._pool[next].prev? = h else: self._tail? = h
	NodeId[T][_handle: h]
}

// Unlinks and removes the node identified by `id` in O(1) time without copying.
//
// Returns `none` if `id` is out of bounds or stale.
bind PoolList[T].remove_node = fn(&self, id: NodeId[T]) ?T: {
	if(not self._pool.has(id._handle)): func <- none
	self._unlink(id._handle)
	bind node = self._pool.take(id._handle) ?? func <- none
	node.into_value()
}

// Moves `id` to the front in O(1) time, returning `false` if `id` is stale.
bind PoolList[T].move_to_front = fn(&self, id: NodeId[T]) bool: {
	if(not self._pool.has(id._handle)): func <- false
	if(self._head? as head): if(head == id._handle): func <- true
	self._unlink(id._handle)
	bind old_head? = self._head?
	self._pool[id._handle].next? = old_head?
	if(old_head? as old_head): self._pool[old_head].prev? = id._handle
	else: self._tail? = id._handle
	self._head? = id._handle
	true
}

// Moves `id` to the back in O(1) time, returning `false` if `id` is stale.
bind PoolList[T].move_to_back = fn(&self, id: NodeId[T]) bool: {
	if(not self._pool.has(id._handle)): func <- false
	if(self._tail? as tail): if(tail == id._handle): func <- true
	self._unlink(id._handle)
	bind old_tail? = self._tail?
	self._pool[id._handle].prev? = old_tail?
	if(old_tail? as old_tail): self._pool[old_tail].next? = id._handle
	else: self._head? = id._handle
	self._tail? = id._handle
	true
}

// Returns a copy of the value at `id`, or `none` if `id` is stale.
bind PoolList[T].get = fn(self, id: NodeId[T]) ?T: {
	if(not self._pool.has(id._handle)): func <- none
	self._pool[id._handle].value.copy()
}

// Lends the value at `id` without copying, or `none` if `id` is stale.
bind PoolList[T].at = fn(self, id: NodeId[T]) scoped ?T: {
	if(self._pool.at(id._handle) as node): func <- node.value
	none
}

// Lends the value at `id` without copying (satisfies [`PlaceIndexable`]).
//
// # Panics
// If `id` is out of bounds or stale (attributed to the caller).
@track_caller
bind PoolList[T].must_at = fn(self, id: NodeId[T]) scoped T: {
	if(self._pool.at(id._handle) as node): func <- node.value
	panic("PoolList.must_at: handle $id is out of bounds or stale")
}

// Returns a mutable reference to the value at `id`, or `none` if `id` is stale.
bind PoolList[T].ref = fn(&self, id: NodeId[T]) scoped ?Ref[T]: {
	if(self._pool.ref(id._handle) as node): func <- &node.value
	none
}

// Returns a mutable reference to the value at `id` (satisfies [`PlaceIndexable`]).
//
// # Panics
// If `id` is out of bounds or stale (attributed to the caller).
@track_caller
bind PoolList[T].must_ref = fn(&self, id: NodeId[T]) scoped Ref[T]: {
	if(self._pool.ref(id._handle) as node): func <- &node.value
	panic("PoolList.must_ref: handle $id is out of bounds or stale")
}

// Returns a copy of the front element, or `none` if empty.
bind PoolList[T].front = fn(self) ?T:
	if(self._head? as h): self._pool[h].value.copy() else: none

// Returns a copy of the back element, or `none` if empty.
bind PoolList[T].back = fn(self) ?T:
	if(self._tail? as h): self._pool[h].value.copy() else: none

// Lends the front element without copying, or `none` if empty.
bind PoolList[T].front_at = fn(self) scoped ?T:
	if(self._head? as h): self._pool[h].value else: none

// Lends the back element without copying, or `none` if empty.
bind PoolList[T].back_at = fn(self) scoped ?T:
	if(self._tail? as h): self._pool[h].value else: none

// Returns a mutable reference to the front element, or `none` if empty.
bind PoolList[T].front_ref = fn(&self) scoped ?Ref[T]:
	if(self._head? as h): &self._pool[h].value else: none

// Returns a mutable reference to the back element, or `none` if empty.
bind PoolList[T].back_ref = fn(&self) scoped ?Ref[T]:
	if(self._tail? as h): &self._pool[h].value else: none

// Reverses the list in place by flipping every node's `prev?` and `next?` handles.
bind PoolList[T].reverse = fn(&self): {
	let cur? = self._head?
	while(true): {
		bind h = cur? ?? while <-
		bind prev? = self._pool[h].prev?
		bind next? = self._pool[h].next?
		self._pool[h].prev? = next?
		self._pool[h].next? = prev?
		cur? = next?
	}
	bind old_head? = self._head?
	self._head? = self._tail?
	self._tail? = old_head?
}

// Drops every live node, invalidating all outstanding [`NodeId`]s while retaining pool capacity.
bind PoolList[T].clear = fn(&self): {
	self._pool.clear()
	self._head? = none
	self._tail? = none
}

// Visits every element front to back without copying.
bind PoolList[T].each = fn(self, f: scoped cl(T)): {
	let cur? = self._head?
	while(true): {
		bind h = cur? ?? while <-
		bind next? = self._pool[h].next?
		f(self._pool[h].value)
		cur? = next?
	}
}

// Visits every element front to back with a mutable borrow.
bind PoolList[T].each_mut = fn(&self, f: scoped cl(&T)): {
	let cur? = self._head?
	while(true): {
		bind h = cur? ?? while <-
		bind next? = self._pool[h].next?
		f(&self._pool[h].value)
		cur? = next?
	}
}

// Reports whether any element equals `item` (satisfies [`Containable`]).
bind PoolList[T].contains = fn(self, item: T) bool: {
	let cur? = self._head?
	while(true): {
		bind h = cur? ?? while <-
		if(self._pool[h].value == item): func <- true
		cur? = self._pool[h].next?
	}
	false
}

// Returns copies of all elements from front to back.
bind PoolList[T].to_list = fn(self) [T]: {
	let out = List[T].with_capacity(self.len())
	let cur? = self._head?
	while(true): {
		bind h = cur? ?? while <-
		out.push(self._pool[h].value.copy())
		cur? = self._pool[h].next?
	}
	out
}

// Returns an iterator over copies of the elements from front to back (satisfies [`Iterable`]).
bind PoolList[T].iter = fn(self) Iterator[T]: self.to_list().iter()

// Returns an independent deep copy of the list.
bind PoolList[T].copy = fn(self) PoolList[T]: {
	let out = PoolList[T].new()
	let cur? = self._head?
	while(true): {
		bind h = cur? ?? while <-
		let _ = out.push_back(self._pool[h].value.copy())
		cur? = self._pool[h].next?
	}
	out
}

// Reports whether both lists hold equal elements in the same order (satisfies [`Equatable`]).
bind PoolList[T].eq = fn(self, other: PoolList[T]) bool: {
	if(self.len() != other.len()): func <- false
	let a? = self._head?
	let b? = other._head?
	while(true): {
		bind ha = a? ?? while <-
		bind hb = b? ?? func <- false
		if(self._pool[ha].value != other._pool[hb].value): func <- false
		a? = self._pool[ha].next?
		b? = other._pool[hb].next?
	}
	true
}

// Formats the list as `PoolList[a, b, ...]`, front to back (satisfies [`Printable`]).
bind PoolList[T].to_string = fn(self) string: {
	let out = "PoolList["
	let first = true
	let cur? = self._head?
	while(true): {
		bind h = cur? ?? while <-
		if(not first): out.push(", ")
		first = false
		out.push(self._pool[h].value.to_string())
		cur? = self._pool[h].next?
	}
	out + "]"
}

@test_only
define _DropLog struct [
	count: int
]

@test_only
define _Tracked struct [
	id: int,
	drops: Ref[_DropLog],
]

@test_only
bind _Tracked.drop = fn(&self): {
	self.drops.count += 1
}

@test("PoolList cursors, stale-handle rejection, PlaceIndexable, and mini-LRU")
bind test_pool_list_cursors = fn(): {
	let list = PoolList[string].new()
	assert(list.is_empty() and list.pop_front() == none and list.pop_back() == none, "empty")

	let b = list.push_back("b" + "")
	let a = list.push_front("a" + "")
	let d = list.push_back("d" + "")
	let c = list.insert_before(d, "c" + "") ?? panic("insert_before failed")
	let e = list.insert_after(d, "e" + "") ?? panic("insert_after failed")
	assert(list.to_string() == "PoolList[a, b, c, d, e]", "cursor build")
	assert(list.front_id() == a and list.back_id() == e, "front_id/back_id")
	assert(list.next_id(a) == b and list.prev_id(e) == d, "next_id/prev_id")

	// PlaceIndexable reads and mutates in place through NodeId.
	list[c].push("!")
	assert(list[c] == "c!" and list.at(c) == "c!", "PlaceIndexable mutate and lend")

	// Remove middle node, recycle its slot, and verify the old NodeId stays stale.
	assert(list.remove_node(c) == "c!", "remove_node")
	assert(not list.has(c) and list.get(c) == none and list.remove_node(c) == none, "stale id")
	assert(list.insert_before(c, "nope" + "") == none and not list.move_to_front(c), "stale reject")
	let reused = list.push_back("f" + "")
	assert(not list.has(c) and list.has(reused), "generation bumped on slot reuse")

	// Mini-LRU index mapping keys to NodeIds.
	let lru: #[string: NodeId[string]] = #["a": a, "d": d, "f": reused]
	if(lru.get("d") as id): assert(list.move_to_front(id), "move_to_front")
	assert(list.move_to_back(a), "move_to_back")
	assert(list.to_string() == "PoolList[d, b, e, f, a]", "reordered")
	assert(list.pop_front() == "d" and list.pop_back() == "a", "pop ends")
}

@test("PoolList supports comprehensions, non-Copyable drops, and 10k scale")
bind test_pool_list_misc = fn(): {
	let built = for(i in 0..4) PoolList[int]: i * 3
	assert(built.to_string() == "PoolList[0, 3, 6, 9]", "Collectable comprehension")
	let copy = built.copy()
	assert(built == copy and built.contains(6) and not built.contains(7), "copy/eq/contains")
	built.reverse()
	assert(built != copy and built.to_string() == "PoolList[9, 6, 3, 0]", "reverse")
	let it = copy.iter()
	assert(it.next() == 0, "iter")

	let drops = _DropLog[count: 0]
	{
		let d = &drops
		let list = PoolList[_Tracked].new()
		let h1 = list.push_back(_Tracked[id: 1, drops: d])
		let h2 = list.push_back(_Tracked[id: 2, drops: d])
		list.each_mut(cl(x: &_Tracked): {
			x.id += 10
		})
		assert(list[h1].id == 11 and list[h2].id == 12, "mutated non-copyable")
		let popped? = list.remove_node(h1)
		assert(popped?.id == 11 and d.count == 0, "remove_node moved without drop")
		popped? = none
		assert(d.count == 1, "removed value dropped once")
	}
	assert(drops.count == 2, "remaining value dropped on scope exit")

	let big = PoolList[int].new()
	for(i in 0..10000): big.push(i)
	assert(big.len() == 10000 and big.front() == 0 and big.back() == 9999, "10k nodes")
	big.clear()
	assert(big.is_empty(), "10k clear")
}
