// rc_list — Reference-counted doubly linked list using custom [`Rc`] and [`Weak`] smart pointers.
//
// Imports only `std/raw`. Demonstrates two Lowlight features together:
// 1. Implementing an owning transparent smart pointer ([`Rc`]) with `@unsafe_guarantee(Pointer)`,
//    paired with non-owning [`Weak`] back-links to break reference cycles.
// 2. Keeping `strong == 1` on every live node so both `pop_front` and `pop_back` can call
//    [`Rc.try_unwrap`] and extract non-`Copyable` `T` values with zero copying.
//
// # Trade-offs
// - **Deterministic cycle-free destruction:** forward links (`_head?`, `next?`) are [`Rc`];
//   backward links (`prev?`, `_tail?`) are [`Weak`].
// - **Iterative `Drop`:** releasing a chain head-by-head uses O(1) stack space, avoiding
//   recursive `Rc.drop` stack overflow even on 50,000+ nodes.
// - **Contrast with Managed Lowlight:** this shows the manual `Rc`/`Weak` machinery that
//   `shared struct` + automatic cycle detection replaces in `09_managed`.

import "std/raw"

// Moves the value out of an optional slot, leaving `none` in its place.
//
// # Safety
// Same pattern as `std/pool`: leaves the slot initialized as `none` before returning so the
// original owner does not double-drop the moved value.
bind _take_opt[U] = fn(slot?: &?U) ?U:
	unsafe {
		bind p = raw.addr_of(slot?)
		bind v? = p.read()
		p.write(none)
		v?
	}

define _RcBox[T] struct [
	strong: int,
	// Starts at `1` representing all strong handles collectively; freed when `weak` reaches `0`.
	weak: int,
	value: T,
]

// Single-threaded, reference-counted owning pointer satisfying `Pointer[T]`.
//
// Uses `@unsafe_guarantee(Pointer)` so `r.field`, `r.method()`, and `*r` forward straight to the
// boxed `T`. Pair with [`Weak`] to avoid reference cycles.
//
// # Example
// ```lowlight
// let a = Rc[string].new("shared")
// let b = a.share()
// assert(a.strong_count() == 2 and b.len() == 6)
// ```
@unsafe_guarantee(Pointer)
define Rc[T] struct [
	_at: raw.Ptr[_RcBox[T]]
]

// Returns the address of the boxed value.
//
// # Safety
// `_at` stays valid while at least one `Rc[T]` is alive (`strong >= 1`).
bind Rc[T].target = fn(self) raw.Ptr[T]: unsafe raw.addr_of((*self._at).value)

// Allocates `value` in a new reference-counted box with `strong == 1`.
//
// # Ownership
// Moves `value` onto the heap.
bind Rc[T].new = fn(value: own T) Rc[T]:
	unsafe {
		bind p = raw.alloc_uninit[_RcBox[T]](1)
		p.write(_RcBox[T][strong: 1, weak: 1, value: own value])
		Rc[T][_at: p]
	}

// Increments the strong count and returns another owning handle to the same box.
bind Rc[T].share = fn(self) Rc[T]:
	unsafe {
		(*self._at).strong += 1
		Rc[T][_at: self._at]
	}

// Increments the weak count and returns a non-owning [`Weak`] handle to the same box.
bind Rc[T].downgrade = fn(self) Weak[T]:
	unsafe {
		(*self._at).weak += 1
		Weak[T][_at: self._at]
	}

// Returns the number of live strong ([`Rc`]) handles.
bind Rc[T].strong_count = fn(self) int: unsafe (*self._at).strong

// Returns the number of live [`Weak`] handles (excluding the collective strong sentinel).
bind Rc[T].weak_count = fn(self) int:
	unsafe {
		bind w = (*self._at).weak
		if((*self._at).strong > 0): w - 1 else: w
	}

// Reports whether `self` and `other` point to the exact same allocation.
bind Rc[T].ptr_eq = fn(self, other: Rc[T]) bool: self._at == other._at

// Consumes `self` and moves out the inner value if this is the sole strong handle.
//
// Returns `none` (decrementing `strong` as usual) if other [`Rc`] handles still exist.
//
// # Ownership
// Consumes `self`; frees the box immediately when no [`Weak`] handles remain.
bind Rc[T].try_unwrap = fn(own self) ?T: {
	let rc = own self
	unsafe {
		if(rc._at.is_null() or (*rc._at).strong != 1): func <- none
		bind value = raw.addr_of((*rc._at).value).read()
		(*rc._at).strong = 0
		(*rc._at).weak -= 1
		if((*rc._at).weak == 0): raw.free(rc._at)
		rc._at = raw.null[_RcBox[T]]()
		value
	}
}

// Decrements the strong count, destroying `T` at zero and freeing the box once no [`Weak`] remains.
bind Rc[T].drop = fn(&self):
	unsafe {
		if(self._at.is_null()): func <-
		(*self._at).strong -= 1
		if((*self._at).strong == 0): {
			let _ = raw.addr_of((*self._at).value).read()
			(*self._at).weak -= 1
			if((*self._at).weak == 0): raw.free(self._at)
		}
		self._at = raw.null[_RcBox[T]]()
	}

// Non-owning handle to an [`Rc`] allocation that does not keep the inner value alive.
define Weak[T] struct [
	_at: raw.Ptr[_RcBox[T]]
]

// Attempts to promote this weak handle into an owning [`Rc`], returning `none` if `T` was dropped.
bind Weak[T].upgrade = fn(self) ?Rc[T]:
	unsafe {
		if(self._at.is_null() or (*self._at).strong == 0): func <- none
		(*self._at).strong += 1
		Rc[T][_at: self._at]
	}

// Increments the weak count and returns another [`Weak`] handle to the same box.
bind Weak[T].share = fn(self) Weak[T]:
	unsafe {
		if(not self._at.is_null()): (*self._at).weak += 1
		Weak[T][_at: self._at]
	}

// Reports whether the referenced [`Rc`] value is still alive.
bind Weak[T].is_alive = fn(self) bool:
	unsafe {
		not self._at.is_null() and (*self._at).strong > 0
	}

// Decrements the weak count and frees the allocation when the last handle drops.
bind Weak[T].drop = fn(&self):
	unsafe {
		if(self._at.is_null()): func <-
		(*self._at).weak -= 1
		if((*self._at).weak == 0): raw.free(self._at)
		self._at = raw.null[_RcBox[T]]()
	}

define _RcNode[T] struct [
	value: T,
	prev?: ?Weak[_RcNode[T]],
	next?: ?Rc[_RcNode[T]],
]

// Extracts `value` by move after the node is unlinked from its list.
const _RcNode[T].into_value = fn(own self) T: own self.value

// A doubly linked list with [`Rc`] forward links and [`Weak`] back-links.
//
// # Example
// ```lowlight
// let list = RcLinkedList[string].new()
// list.push_back("world")
// list.push_front("hello")
// assert(list.pop_front() == "hello")
// assert(list.pop_back() == "world")
// ```
define RcLinkedList[T] struct [
	_head?: ?Rc[_RcNode[T]],
	_tail?: ?Weak[_RcNode[T]],
	_len: int,
]

// Constructs an empty [`RcLinkedList`].
bind RcLinkedList[T].new = fn() RcLinkedList[T]:
	RcLinkedList[T][_head?: none, _tail?: none, _len: 0]

// Returns the number of elements in the list.
bind RcLinkedList[T].len = fn(self) int: self._len

// Reports whether the list contains no elements.
bind RcLinkedList[T].is_empty = fn(self) bool: self._len == 0

// Inserts `item` at the front in O(1) time.
//
// # Ownership
// Takes ownership of `item`.
bind RcLinkedList[T].push_front = fn(&self, item: own T): {
	let old_head? = _take_opt(&self._head?)
	bind node = Rc[_RcNode[T]].new(_RcNode[T][
		value: own item,
		prev?: none,
		next?: none,
	])
	if(&old_head? as old_head): {
		old_head.prev? = node.downgrade()
		node.next? = old_head.share()
	} else: self._tail? = node.downgrade()
	self._head? = own node
	self._len += 1
}

// Inserts `item` at the back in O(1) time.
//
// # Ownership
// Takes ownership of `item`.
bind RcLinkedList[T].push_back = fn(&self, item: own T): {
	let old_tail? = _take_opt(&self._tail?)
	bind node = Rc[_RcNode[T]].new(_RcNode[T][
		value: own item,
		prev?: none,
		next?: none,
	])
	let tail_weak = node.downgrade()
	if(old_tail? as old_tail):
		if(old_tail.upgrade() as prev_rc): {
			node.prev? = prev_rc.downgrade()
			prev_rc.next? = own node
		} else: self._head? = own node
	else: self._head? = own node
	self._tail? = own tail_weak
	self._len += 1
}

// Appends `item` at the back (satisfies [`Collectable`], for comprehensions).
//
// # Ownership
// Takes ownership of `item`.
bind RcLinkedList[T].push = fn(&self, item: own T): self.push_back(own item)

// Removes and returns the front element in O(1) time without copying, or `none` if empty.
//
// # Panics
// If an internal list invariant was broken leaving the popped head node with `strong_count > 1`.
bind RcLinkedList[T].pop_front = fn(&self) ?T: {
	let head = _take_opt(&self._head?) ?? func <- none
	let next? = unsafe _take_opt(&(*head._at).value.next?)
	if(&next? as next): {
		next.prev? = none
		self._head? = next.share()
	} else: self._tail? = none
	self._len -= 1

	// Drop `next?` before unwrapping? No — `next?` holds the successor, so `head` already has strong == 1.
	bind node = head.try_unwrap() ?? panic("RcLinkedList.pop_front: node unexpectedly shared")
	node.into_value()
}

// Removes and returns the back element in O(1) time without copying, or `none` if empty.
//
// # Panics
// If an internal list invariant was broken leaving the popped tail node with `strong_count > 1`.
bind RcLinkedList[T].pop_back = fn(&self) ?T: {
	let tail_weak = _take_opt(&self._tail?) ?? func <- none
	let tail_rc = tail_weak.upgrade() ?? func <- none
	let prev_weak? = unsafe _take_opt(&(*tail_rc._at).value.prev?)
	if(prev_weak? as prev_weak): {
		if(prev_weak.upgrade() as prev_rc): {
			// Clear the predecessor's strong `next?` link so `tail_rc` drops to strong == 1.
			prev_rc.next? = none
			self._tail? = prev_rc.downgrade()
		} else: self._head? = none
	} else: self._head? = none
	self._len -= 1
	bind node = tail_rc.try_unwrap() ?? panic("RcLinkedList.pop_back: node unexpectedly shared")
	node.into_value()
}

// Returns a copy of the front element, or `none` if empty.
bind RcLinkedList[T].front = fn(self) ?T:
	if(self._head? as head): head.value.copy() else: none

// Returns a copy of the back element, or `none` if empty.
bind RcLinkedList[T].back = fn(self) ?T: {
	if(self._tail? as tail_weak): if(tail_weak.upgrade() as tail): func <- tail.value.copy()
	none
}

// Lends the front element without copying, or `none` if empty.
bind RcLinkedList[T].front_at = fn(self) scoped ?T:
	if(self._head? as head): head.value else: none

// Returns a mutable reference to the front element, or `none` if empty.
bind RcLinkedList[T].front_ref = fn(&self) scoped ?Ref[T]:
	if(&self._head? as head): &head.value else: none

// Reverses the list in place by relinking each node's `Rc` forward and `Weak` backward links.
bind RcLinkedList[T].reverse = fn(&self): {
	if(self._len <= 1): func <-
	let cur? = _take_opt(&self._head?)
	self._tail? = none
	let new_head?: ?Rc[_RcNode[T]] = none
	let new_tail?: ?Weak[_RcNode[T]] = none
	while(true): {
		let node = _take_opt(&cur?) ?? while <-
		let next? = unsafe _take_opt(&(*node._at).value.next?)
		let old_new_head? = _take_opt(&new_head?)
		if(&old_new_head? as nh): {
			nh.prev? = node.downgrade()
			node.next? = nh.share()
		} else: {
			node.next? = none
			new_tail? = node.downgrade()
		}
		node.prev? = none
		new_head? = own node
		cur? = own next?
	}
	self._head? = own new_head?
	self._tail? = own new_tail?
}

// Returns a shared handle to `node`'s successor, or `none` if `node` is the tail.
bind _next_of[T] = fn(node: Rc[_RcNode[T]]) ?Rc[_RcNode[T]]:
	unsafe {
		if((*node._at).value.next? as next): next.share() else: none
	}

// Visits every element front to back without copying.
bind RcLinkedList[T].each = fn(self, f: scoped cl(T)): {
	let cur?: ?Rc[_RcNode[T]] = if(self._head? as head): head.share() else: none
	while(true): {
		let node = _take_opt(&cur?) ?? while <-
		f(node.value)
		cur? = _next_of(node)
	}
}

// Visits every element front to back with a mutable borrow.
bind RcLinkedList[T].each_mut = fn(&self, f: scoped cl(&T)): {
	let cur?: ?Rc[_RcNode[T]] = if(self._head? as head): head.share() else: none
	while(true): {
		let node = _take_opt(&cur?) ?? while <-
		f(&node.value)
		cur? = _next_of(node)
	}
}

// Reports whether any element equals `item` (satisfies [`Containable`]).
bind RcLinkedList[T].contains = fn(self, item: T) bool: {
	let cur?: ?Rc[_RcNode[T]] = if(self._head? as head): head.share() else: none
	while(true): {
		let node = _take_opt(&cur?) ?? while <-
		if(node.value == item): func <- true
		cur? = _next_of(node)
	}
	false
}

// Returns copies of all elements from front to back.
bind RcLinkedList[T].to_list = fn(self) [T]: {
	let out = List[T].with_capacity(self._len)
	let cur?: ?Rc[_RcNode[T]] = if(self._head? as head): head.share() else: none
	while(true): {
		let node = _take_opt(&cur?) ?? while <-
		out.push(node.value.copy())
		cur? = _next_of(node)
	}
	out
}

// Returns an iterator over copies of the elements from front to back (satisfies [`Iterable`]).
bind RcLinkedList[T].iter = fn(self) Iterator[T]: self.to_list().iter()

// Returns an independent deep copy of the list.
bind RcLinkedList[T].copy = fn(self) RcLinkedList[T]: {
	let out = RcLinkedList[T].new()
	let cur?: ?Rc[_RcNode[T]] = if(self._head? as head): head.share() else: none
	while(true): {
		let node = _take_opt(&cur?) ?? while <-
		out.push_back(node.value.copy())
		cur? = _next_of(node)
	}
	out
}

// Reports whether both lists hold equal elements in the same order (satisfies [`Equatable`]).
bind RcLinkedList[T].eq = fn(self, other: RcLinkedList[T]) bool: {
	if(self._len != other._len): func <- false
	let a?: ?Rc[_RcNode[T]] = if(self._head? as ha): ha.share() else: none
	let b?: ?Rc[_RcNode[T]] = if(other._head? as hb): hb.share() else: none
	while(true): {
		let na = _take_opt(&a?) ?? while <-
		let nb = _take_opt(&b?) ?? func <- false
		if(na.value != nb.value): func <- false
		a? = _next_of(na)
		b? = _next_of(nb)
	}
	true
}

// Formats the list as `RcLinkedList[a, b, ...]`, front to back (satisfies [`Printable`]).
bind RcLinkedList[T].to_string = fn(self) string: {
	let out = "RcLinkedList["
	let first = true
	let cur?: ?Rc[_RcNode[T]] = if(self._head? as head): head.share() else: none
	while(true): {
		let node = _take_opt(&cur?) ?? while <-
		if(not first): out.push(", ")
		first = false
		out.push(node.value.to_string())
		cur? = _next_of(node)
	}
	out + "]"
}

// Unlinks and drops every node iteratively in O(1) stack space.
bind RcLinkedList[T].clear = fn(&self): {
	self._tail? = none
	while(true): {
		let head = _take_opt(&self._head?) ?? while <-
		let next? = unsafe _take_opt(&(*head._at).value.next?)
		self._head? = own next?
	}
	self._len = 0
}

// Drops every node iteratively so long lists never overflow the call stack.
bind RcLinkedList[T].drop = fn(&self): self.clear()

@test_only
define _Tracked struct [
	id: int,
	drops: raw.Ptr[int],
]

@test_only
bind _Tracked.drop = fn(&self):
	unsafe {
		*self.drops += 1
	}

@test("Rc and Weak track strong/weak counts, upgrade, and try_unwrap")
bind test_rc_weak_lifecycle = fn(): {
	let w?: ?Weak[string] = none
	{
		let a = Rc[string].new("hello")
		assert(a.strong_count() == 1 and a.weak_count() == 0, "initial counts")
		let b = a.share()
		assert(a.strong_count() == 2 and a.ptr_eq(b), "shared handle")
		w? = a.downgrade()
		assert(a.weak_count() == 1, "weak count incremented")
		if(w? as w): {
			assert(w.is_alive(), "weak sees live value")
			if(w.upgrade() as c):
				assert(a.strong_count() == 3 and c.len() == 5, "upgrade bumped strong")
		}
		assert(a.strong_count() == 2, "upgraded handle dropped")
		assert(b.try_unwrap() == none, "try_unwrap fails while shared")
		assert(a.strong_count() == 1, "failed try_unwrap dropped its handle")
	}
	if(w? as w): assert(not w.is_alive() and w.upgrade() == none, "weak expired cleanly")

	let unique = Rc[string].new("solo")
	assert(unique.try_unwrap() == "solo", "try_unwrap succeeds when unique")
}

@test("RcLinkedList pushes, pops, reverses, iterates, and supports comprehensions")
bind test_rc_list_ops = fn(): {
	let list = RcLinkedList[string].new()
	assert(list.is_empty() and list.pop_front() == none and list.pop_back() == none, "empty")
	list.push_back("b" + "")
	list.push_front("a" + "")
	list.push_back("c" + "")
	assert(list.to_string() == "RcLinkedList[a, b, c]", "push order")
	assert(list.front_at() == "a" and list.back() == "c", "front/back")
	if(list.front_ref() as f): f.push("!")
	assert(list.front() == "a!", "front_ref mutates in place")

	let copy = list.copy()
	assert(list == copy and list.contains("b") and not list.contains("z"), "eq/copy/contains")
	list.reverse()
	assert(list != copy and list.to_string() == "RcLinkedList[c, b, a!]", "reverse")
	assert(list.pop_front() == "c" and list.pop_back() == "a!", "pop both ends")
	assert(list.len() == 1 and list.pop_back() == "b" and list.is_empty(), "drain")

	let built = for(i in 0..4) RcLinkedList[int]: i + 1
	assert(built.to_string() == "RcLinkedList[1, 2, 3, 4]", "Collectable comprehension")
	let it = built.iter()
	assert(it.next() == 1, "iter")
}

@test("RcLinkedList handles non-Copyable drops and 50k iterative drop")
bind test_rc_list_drops_and_scale = fn(): {
	let drops = 0
	unsafe {
		let p = raw.addr_of(drops)
		{
			let list = RcLinkedList[_Tracked].new()
			list.push_back(_Tracked[id: 1, drops: p])
			list.push_back(_Tracked[id: 2, drops: p])
			list.push_back(_Tracked[id: 3, drops: p])
			list.each_mut(cl(x: &_Tracked): {
				x.id += 10
			})
			let sum = 0
			list.each(cl(x: _Tracked): {
				&sum += x.id
			})
			assert(sum == 36, "each and each_mut")
			let f? = list.pop_front()
			assert(f?.id == 11 and drops == 0, "pop_front unwrapped without drop")
			f? = none
			assert(drops == 1, "popped front dropped once")
			let b? = list.pop_back()
			assert(b?.id == 13 and drops == 1, "pop_back unwrapped without drop")
			b? = none
			assert(drops == 2, "popped back dropped once")
		}
		assert(drops == 3, "remaining node dropped exactly once")
	}

	let big = RcLinkedList[int].new()
	for(i in 0..50000): big.push_back(i)
	assert(big.len() == 50000 and big.front() == 0 and big.back() == 49999, "50k nodes")

	// Scope exit drops all 50,000 nodes iteratively with O(1) stack.
}
