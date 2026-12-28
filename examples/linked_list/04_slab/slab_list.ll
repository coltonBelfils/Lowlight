// slab_list — Compact index-slab doubly linked list (`SlabList[T]`).
//
// Zero `unsafe` and zero imports. Every method is `const`, so [`SlabList`] works both at runtime
// and inside `comptime` expressions. All nodes live contiguously in a single `[ _Slot[T] ]`, using
// 1-based integer links (`0` = none, `k` = `_slots[k - 1]`).
//
// # Trade-offs
// - **Zero holes and zero `?T` overhead:** removing any node unlinks it and compacts the backing
//   list via `List.must_swap_remove`, patching the relocated last slot's two neighbors in O(1).
//   `self._slots.len()` is always exactly `self.len()`.
// - **Safe non-`Copyable` extraction:** `_Slot.into_value(own self)` moves `T` straight out of the
//   removed slot without copying or `unsafe`.
// - **Stack-safe flat `Drop`:** destroying the backing list runs in a flat loop, never overflowing
//   the stack even for millions of nodes.
// - **Supports `Collectable` and `PlaceIndexable[int, T]`:** an all-zero [`SlabList`] is empty,
//   and `list[i]` reads or mutates position `i` in place without copying. (Positional insertion is
//   named [`SlabList.insert_at`] rather than `insert`, because any method named `insert` disables
//   `PlaceIndexable` and routes `list[i] = v` to `insert` instead.)
// - **No stable external node handles:** `swap_remove` relocates the last slot, so indices are
//   internal only. Use `PoolList` if callers need long-lived O(1) cursors.

define _Slot[T] struct [
	value: T,
	// 1-based index into `_slots`, or `0` for none.
	prev: int,
	next: int,
]

// Extracts `value` by move when `prev` and `next` are plain integers.
const _Slot[T].into_value = fn(own self) T: own self.value

// A cache-friendly, compact doubly linked list stored in a flat `List` of 1-based indexed slots.
//
// # Example
// ```lowlight
// let list = SlabList[string].new()
// list.push_back("b")
// list.push_front("a")
// list.push_back("c")
// assert(list.remove(1) == "b")
// assert(list.to_string() == "SlabList[a, c]")
// ```
define SlabList[T] struct [
	_slots: [_Slot[T]],
	// 1-based head/tail slot indices, or `0` when empty.
	_head: int,
	_tail: int,
]

// Constructs an empty [`SlabList`].
const SlabList[T].new = fn() SlabList[T]: SlabList[T][_slots: [], _head: 0, _tail: 0]

// Constructs an empty [`SlabList`] with backing space for `cap` elements.
const SlabList[T].with_capacity = fn(cap: int) SlabList[T]:
	SlabList[T][_slots: List[_Slot[T]].with_capacity(cap), _head: 0, _tail: 0]

// Returns the number of elements in the list.
const SlabList[T].len = fn(self) int: self._slots.len()

// Returns the allocated slot capacity of the backing list.
const SlabList[T].cap = fn(self) int: self._slots.cap()

// Reports whether the list contains no elements.
const SlabList[T].is_empty = fn(self) bool: self._slots.is_empty()

// Ensures room for at least `min_cap` elements without changing the list's length.
const SlabList[T].reserve = fn(&self, min_cap: int): self._slots.reserve(min_cap)

// Returns the 0-based slot index of logical position `pos`, walking from the nearer end.
const SlabList[T]._slot_at = fn(self, pos: int) ?int: {
	bind n = self._slots.len()
	if(pos < 0 or pos >= n): func <- none
	if(pos <= n / 2): {
		let cur = self._head
		let steps = pos
		while(steps > 0): {
			cur = self._slots[cur - 1].next
			steps -= 1
		}
		func <- cur - 1
	}
	let cur = self._tail
	let steps = n - 1 - pos
	while(steps > 0): {
		cur = self._slots[cur - 1].prev
		steps -= 1
	}
	cur - 1
}

// Unlinks slot `idx` (0-based), compacts `_slots` with `must_swap_remove`, fixes relocated links,
// and returns the removed value by move.
const SlabList[T]._unlink_and_remove = fn(&self, idx: int) T: {
	bind prev = self._slots[idx].prev
	bind next = self._slots[idx].next
	if(prev > 0): self._slots[prev - 1].next = next else: self._head = next
	if(next > 0): self._slots[next - 1].prev = prev else: self._tail = prev

	bind removed = self._slots.must_swap_remove(idx)
	if(idx < self._slots.len()): {
		bind id = idx + 1
		bind rprev = self._slots[idx].prev
		bind rnext = self._slots[idx].next
		if(rprev > 0): self._slots[rprev - 1].next = id else: self._head = id
		if(rnext > 0): self._slots[rnext - 1].prev = id else: self._tail = id
	}
	removed.into_value()
}

// Inserts `item` at the front in O(1) time (amortized).
//
// # Ownership
// Takes ownership of `item`.
const SlabList[T].push_front = fn(&self, item: own T): {
	bind id = self._slots.len() + 1
	bind old_head = self._head
	self._slots.push(_Slot[T][value: own item, prev: 0, next: old_head])
	if(old_head > 0): self._slots[old_head - 1].prev = id else: self._tail = id
	self._head = id
}

// Inserts `item` at the back in O(1) time (amortized).
//
// # Ownership
// Takes ownership of `item`.
const SlabList[T].push_back = fn(&self, item: own T): {
	bind id = self._slots.len() + 1
	bind old_tail = self._tail
	self._slots.push(_Slot[T][value: own item, prev: old_tail, next: 0])
	if(old_tail > 0): self._slots[old_tail - 1].next = id else: self._head = id
	self._tail = id
}

// Appends `item` at the back (satisfies [`Collectable`], for comprehensions).
//
// # Ownership
// Takes ownership of `item`.
const SlabList[T].push = fn(&self, item: own T): self.push_back(own item)

// Removes and returns the front element in O(1) time without copying, or `none` if empty.
const SlabList[T].pop_front = fn(&self) ?T:
	if(self._head == 0): none else: self._unlink_and_remove(self._head - 1)

// Removes and returns the back element in O(1) time without copying, or `none` if empty.
const SlabList[T].pop_back = fn(&self) ?T:
	if(self._tail == 0): none else: self._unlink_and_remove(self._tail - 1)

// Inserts `item` at logical position `pos` (`0..=len`).
//
// # Errors
// Fails, dropping `item`, if `pos < 0` or `pos > len`.
const SlabList[T].insert_at = fn(&self, pos: int, item: own T) Status: {
	bind n = self._slots.len()
	if(pos < 0 or pos > n):
		func <- !.err(Error.new("SlabList.insert_at: index $pos out of bounds for length $n"))
	if(pos == 0): {
		self.push_front(own item)
		func <- !.value
	}
	if(pos == n): {
		self.push_back(own item)
		func <- !.value
	}
	bind target_idx = self._slot_at(pos) ?? func <- !.value
	bind target_id = target_idx + 1
	bind prev_id = self._slots[target_idx].prev
	bind new_id = n + 1
	self._slots.push(_Slot[T][value: own item, prev: prev_id, next: target_id])
	self._slots[target_idx].prev = new_id
	if(prev_id > 0): self._slots[prev_id - 1].next = new_id else: self._head = new_id
	!.value
}

// Inserts `item` at logical position `pos` (`0..=len`).
//
// # Panics
// If `pos < 0` or `pos > len` (attributed to the caller).
@track_caller
const SlabList[T].must_insert_at = fn(&self, pos: int, item: own T):
	self.insert_at(pos, own item):
		default err(own e): panic(e.message())

// Removes and returns the element at logical position `pos` without copying, or `none` if out of
// bounds.
const SlabList[T].remove = fn(&self, pos: int) ?T: {
	bind idx = self._slot_at(pos) ?? func <- none
	self._unlink_and_remove(idx)
}

// Removes and returns the element at logical position `pos` without copying.
//
// # Panics
// If `pos < 0` or `pos >= len` (attributed to the caller).
@track_caller
const SlabList[T].must_remove = fn(&self, pos: int) T: {
	bind idx = self._slot_at(pos) ?? panic(
		"SlabList.must_remove: index $pos out of bounds for length ${self._slots.len()}"
	)
	self._unlink_and_remove(idx)
}

// Returns a copy of the element at `pos`, or `none` if out of bounds.
const SlabList[T].get = fn(self, pos: int) ?T: {
	bind idx = self._slot_at(pos) ?? func <- none
	self._slots[idx].value.copy()
}

// Returns a copy of the element at `pos`.
//
// # Panics
// If `pos < 0` or `pos >= len` (attributed to the caller).
@track_caller
const SlabList[T].must_get = fn(self, pos: int) T: {
	bind idx = self._slot_at(pos) ?? panic(
		"SlabList.must_get: index $pos out of bounds for length ${self._slots.len()}"
	)
	self._slots[idx].value.copy()
}

// Lends the element at `pos` without copying, or `none` if out of bounds.
const SlabList[T].at = fn(self, pos: int) scoped ?T: {
	bind idx = self._slot_at(pos) ?? func <- none
	self._slots[idx].value
}

// Lends the element at `pos` without copying (satisfies [`PlaceIndexable`]).
//
// # Panics
// If `pos < 0` or `pos >= len` (attributed to the caller).
@track_caller
const SlabList[T].must_at = fn(self, pos: int) scoped T: {
	bind idx = self._slot_at(pos) ?? panic(
		"SlabList.must_at: index $pos out of bounds for length ${self._slots.len()}"
	)
	self._slots[idx].value
}

// Returns a mutable reference to the element at `pos`, or `none` if out of bounds.
const SlabList[T].ref = fn(&self, pos: int) scoped ?Ref[T]: {
	bind idx = self._slot_at(pos) ?? func <- none
	&self._slots[idx].value
}

// Returns a mutable reference to the element at `pos` (satisfies [`PlaceIndexable`]).
//
// # Panics
// If `pos < 0` or `pos >= len` (attributed to the caller).
@track_caller
const SlabList[T].must_ref = fn(&self, pos: int) scoped Ref[T]: {
	bind idx = self._slot_at(pos) ?? panic(
		"SlabList.must_ref: index $pos out of bounds for length ${self._slots.len()}"
	)
	&self._slots[idx].value
}

// Returns a copy of the front element, or `none` if empty.
const SlabList[T].front = fn(self) ?T:
	if(self._head == 0): none else: self._slots[self._head - 1].value.copy()

// Returns a copy of the back element, or `none` if empty.
const SlabList[T].back = fn(self) ?T:
	if(self._tail == 0): none else: self._slots[self._tail - 1].value.copy()

// Lends the front element without copying, or `none` if empty.
const SlabList[T].front_at = fn(self) scoped ?T:
	if(self._head == 0): none else: self._slots[self._head - 1].value

// Lends the back element without copying, or `none` if empty.
const SlabList[T].back_at = fn(self) scoped ?T:
	if(self._tail == 0): none else: self._slots[self._tail - 1].value

// Returns a mutable reference to the front element, or `none` if empty.
const SlabList[T].front_ref = fn(&self) scoped ?Ref[T]:
	if(self._head == 0): none else: &self._slots[self._head - 1].value

// Returns a mutable reference to the back element, or `none` if empty.
const SlabList[T].back_ref = fn(&self) scoped ?Ref[T]:
	if(self._tail == 0): none else: &self._slots[self._tail - 1].value

// Reverses the list in place by flipping every slot's `prev` and `next` links.
const SlabList[T].reverse = fn(&self): {
	for(i in 0..self._slots.len()): {
		bind prev = self._slots[i].prev
		bind next = self._slots[i].next
		self._slots[i].prev = next
		self._slots[i].next = prev
	}
	bind old_head = self._head
	self._head = self._tail
	self._tail = old_head
}

// Drops every element while keeping the backing allocation.
const SlabList[T].clear = fn(&self): {
	self._slots.clear()
	self._head = 0
	self._tail = 0
}

// Visits every element front to back without copying.
const SlabList[T].each = fn(self, f: scoped cl(T)): {
	let cur = self._head
	while(cur > 0): {
		bind next = self._slots[cur - 1].next
		f(self._slots[cur - 1].value)
		cur = next
	}
}

// Visits every element front to back with a mutable borrow.
const SlabList[T].each_mut = fn(&self, f: scoped cl(&T)): {
	let cur = self._head
	while(cur > 0): {
		bind next = self._slots[cur - 1].next
		f(&self._slots[cur - 1].value)
		cur = next
	}
}

// Reports whether any element equals `item` (satisfies [`Containable`]).
const SlabList[T].contains = fn(self, item: T) bool: {
	let cur = self._head
	while(cur > 0): {
		if(self._slots[cur - 1].value == item): func <- true
		cur = self._slots[cur - 1].next
	}
	false
}

// Returns copies of all elements from front to back.
const SlabList[T].to_list = fn(self) [T]: {
	let out = List[T].with_capacity(self._slots.len())
	let cur = self._head
	while(cur > 0): {
		out.push(self._slots[cur - 1].value.copy())
		cur = self._slots[cur - 1].next
	}
	out
}

// Returns an iterator over copies of the elements from front to back (satisfies [`Iterable`]).
const SlabList[T].iter = fn(self) Iterator[T]: self.to_list().iter()

// Returns an independent deep copy of the list.
const SlabList[T].copy = fn(self) SlabList[T]: {
	let out = SlabList[T].with_capacity(self._slots.len())
	let cur = self._head
	while(cur > 0): {
		out.push_back(self._slots[cur - 1].value.copy())
		cur = self._slots[cur - 1].next
	}
	out
}

// Reports whether both lists hold equal elements in the same order (satisfies [`Equatable`]).
const SlabList[T].eq = fn(self, other: SlabList[T]) bool: {
	if(self._slots.len() != other._slots.len()): func <- false
	let a = self._head
	let b = other._head
	while(a > 0): {
		if(self._slots[a - 1].value != other._slots[b - 1].value): func <- false
		a = self._slots[a - 1].next
		b = other._slots[b - 1].next
	}
	true
}

// Formats the list as `SlabList[a, b, ...]`, front to back (satisfies [`Printable`]).
const SlabList[T].to_string = fn(self) string: {
	let out = "SlabList["
	let first = true
	let cur = self._head
	while(cur > 0): {
		if(not first): out.push(", ")
		first = false
		out.push(self._slots[cur - 1].value.to_string())
		cur = self._slots[cur - 1].next
	}
	out + "]"
}

@test_only
define _Tracked struct [
	id: int,
	drops: Ref[int],
]

@test_only
bind _Tracked.drop = fn(&self): {
	*self.drops += 1
}

const COMPTIME_SLAB_TEXT: string = comptime {
	let list = SlabList[int].new()
	for(i in 0..4): list.push_back(i * 2)
	list.push_front(-2)
	let _ = list.must_remove(1)
	list.reverse()
	list.to_string()
}

@test("SlabList handles push, pop, insert, remove, and swap_remove relocation")
bind test_slab_list_compaction = fn(): {
	assert(COMPTIME_SLAB_TEXT == "SlabList[6, 4, 2, -2]", "pure const SlabList runs at comptime")

	let list = SlabList[string].new()
	assert(list.is_empty() and list.pop_front() == none and list.pop_back() == none, "empty")
	list.push_back("b" + "")
	list.push_front("a" + "")
	list.push_back("d" + "")
	list.must_insert_at(2, "c" + "")
	assert(list.insert_at(9, "z" + "").is_err(), "out of bounds insert_at fails cleanly")
	assert(list.to_string() == "SlabList[a, b, c, d]", "insert order")
	assert(list[2] == "c", "PlaceIndexable read")
	list[2].push("!")
	assert(list.must_get(2) == "c!" and list.must_at(2) == "c!", "in-place mutate and lend")

	// Removing middle, head, and tail exercises relocating the last slot onto neighbors.
	assert(list.remove(1) == "b", "remove middle")
	assert(list.to_string() == "SlabList[a, c!, d]", "order after middle compaction")
	assert(list.pop_front() == "a", "pop_front with relocation")
	assert(list.to_string() == "SlabList[c!, d]", "order after front compaction")
	assert(
		list.pop_back() == "d" and list.front_at() == "c!" and list.back_at() == "c!",
		"one left",
	)
	assert(list.pop_back() == "c!" and list.is_empty(), "empty again")
}

@test("SlabList tracks non-Copyable drops, equality, iteration, and 20k scale")
bind test_slab_list_drops_and_scale = fn(): {
	let drops = 0
	{
		let d = &drops
		let list = SlabList[_Tracked].new()
		for(i in 0..6): list.push_back(_Tracked[id: i, drops: d])
		list.must_insert_at(3, _Tracked[id: 99, drops: d])
		let r? = list.remove(2)
		assert(r?.id == 2 and *d == 0, "remove moved without dropping before local scope ends")
		r? = none
		assert(*d == 1, "removed value dropped once")
		list.each_mut(cl(x: &_Tracked): {
			x.id += 1
		})
		assert(list.front_at()?.id == 1 and list.back_at()?.id == 6, "mutated in place")
	}
	assert(drops == 7, "all tracked items dropped exactly once")

	let a = SlabList[int].with_capacity(8)
	for(i in 0..5): a.push_back(i)
	let built = for(i in 0..4) SlabList[int]: i * 3
	assert(built.to_string() == "SlabList[0, 3, 6, 9]", "Collectable comprehension")
	let b = a.copy()
	assert(a == b and a.contains(4) and not a.contains(9), "copy, eq, contains")
	a.reverse()
	assert(a != b and a.to_string() == "SlabList[4, 3, 2, 1, 0]", "reverse")
	let it = b.iter()
	assert(it.next() == 0, "iter")
	a.reserve(64)
	assert(a.cap() >= 64, "reserve")
	a.clear()
	assert(a.is_empty(), "clear")

	let big = SlabList[int].with_capacity(1024)
	for(i in 0..20000): big.push_back(i)
	assert(big.len() == 20000 and big.front() == 0 and big.back() == 19999, "20k elements")
	for(i in 0..10000): assert(big.pop_front() == i, "pop 10k front")
	assert(big.len() == 10000 and big.front() == 10000, "remaining 10k")
}
