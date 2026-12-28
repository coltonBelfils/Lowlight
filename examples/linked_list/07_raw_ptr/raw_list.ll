// raw_list — Close-to-the-metal doubly linked list built directly on `std/raw` pointers.
//
// Imports only `std/raw`. Provides a completely safe public API over minimal, isolated `unsafe`
// pointer manipulation with zero `?T` wrapper overhead, uninitialized node allocation
// (`raw.alloc_uninit`), zero-copy non-`Copyable` extraction, O(1) pointer-stitching `append`,
// and comptime-specialized iterative `Drop` (O(1) stack space).
//
// # Trade-offs
// - **Minimum per-node footprint:** exactly `{prev, next, value}` with no tag byte or refcount.
// - **Zero-allocation empty list:** all-zero is valid, enabling `Collectable` comprehensions.
// - **O(1) `append` and `reverse`:** pure pointer rewrites without touching element values.
// - **Requires `unsafe` internally:** every `unsafe` block upholds the invariants that `_head` and
//   `_tail` are either both null (`_len == 0`) or bound a properly doubly linked chain of heap
//   nodes owned exclusively by `self`.

import "std/raw"

define _RawNode[T] struct [
	prev: raw.Ptr[_RawNode[T]],
	next: raw.Ptr[_RawNode[T]],
	value: T,
]

// Allocates a single uninitialized node and initializes all three fields in place.
//
// # Safety
// Caller owns the returned pointer and must eventually release it via `_free_node_take` or
// `clear`/`drop`.
bind _alloc_node[T] = fn(item: own T, prev: raw.Ptr[_RawNode[T]], next: raw.Ptr[_RawNode[T]]) raw.Ptr[_RawNode[T]]:
	unsafe {
		bind p = raw.alloc_uninit[_RawNode[T]](1)
		p.write(_RawNode[T][prev: prev, next: next, value: own item])
		p
	}

// Moves `value` out of a heap node and frees the node's memory.
//
// # Safety
// `p` must be a live, uniquely owned pointer returned by `_alloc_node`.
bind _free_node_take[T] = fn(p: raw.Ptr[_RawNode[T]]) T:
	unsafe {
		bind value = raw.addr_of((*p).value).read()
		raw.free(p)
		value
	}

// A classic systems doubly linked list over raw heap nodes with a safe public API.
//
// # Example
// ```lowlight
// let list = RawLinkedList[string].new()
// list.push_back("world")
// list.push_front("hello")
// assert(list.pop_front() == "hello")
// assert(list.front_at() == "world")
// ```
@unsafe_guarantee(Sendable, Shareable)
define RawLinkedList[T] struct [
	_head: raw.Ptr[_RawNode[T]],
	_tail: raw.Ptr[_RawNode[T]],
	_len: int,
]

// Constructs an empty [`RawLinkedList`] without allocating.
bind RawLinkedList[T].new = fn() RawLinkedList[T]: RawLinkedList[T][
	_head: unsafe raw.null[_RawNode[T]](),
	_tail: unsafe raw.null[_RawNode[T]](),
	_len: 0,
]

// Returns the number of elements in the list.
bind RawLinkedList[T].len = fn(self) int: self._len

// Reports whether the list contains no elements.
bind RawLinkedList[T].is_empty = fn(self) bool: self._len == 0

// Returns a pointer to the node at logical position `idx`, walking from the nearer end.
bind RawLinkedList[T]._node_at = fn(self, idx: int) raw.Ptr[_RawNode[T]]:
	unsafe {
		if(idx < 0 or idx >= self._len): func <- raw.null[_RawNode[T]]()
		if(idx <= self._len / 2): {
			let cur = self._head
			let steps = idx
			while(steps > 0): {
				cur = (*cur).next
				steps -= 1
			}
			func <- cur
		}
		let cur = self._tail
		let steps = self._len - 1 - idx
		while(steps > 0): {
			cur = (*cur).prev
			steps -= 1
		}
		cur
	}

// Inserts `item` at the front in O(1) time.
//
// # Ownership
// Takes ownership of `item`.
bind RawLinkedList[T].push_front = fn(&self, item: own T):
	unsafe {
		bind node = _alloc_node(own item, raw.null[_RawNode[T]](), self._head)
		if(not self._head.is_null()): (*self._head).prev = node else: self._tail = node
		self._head = node
		self._len += 1
	}

// Inserts `item` at the back in O(1) time.
//
// # Ownership
// Takes ownership of `item`.
bind RawLinkedList[T].push_back = fn(&self, item: own T):
	unsafe {
		bind node = _alloc_node(own item, self._tail, raw.null[_RawNode[T]]())
		if(not self._tail.is_null()): (*self._tail).next = node else: self._head = node
		self._tail = node
		self._len += 1
	}

// Appends `item` at the back (satisfies [`Collectable`], for comprehensions).
//
// # Ownership
// Takes ownership of `item`.
bind RawLinkedList[T].push = fn(&self, item: own T): self.push_back(own item)

// Removes and returns the front element in O(1) time without copying, or `none` if empty.
bind RawLinkedList[T].pop_front = fn(&self) ?T:
	unsafe {
		if(self._head.is_null()): func <- none
		bind old = self._head
		bind next = (*old).next
		self._head = next
		if(not next.is_null()): (*next).prev = raw.null[_RawNode[T]]()
		else: self._tail = raw.null[_RawNode[T]]()
		self._len -= 1
		_free_node_take(old)
	}

// Removes and returns the back element in O(1) time without copying, or `none` if empty.
bind RawLinkedList[T].pop_back = fn(&self) ?T:
	unsafe {
		if(self._tail.is_null()): func <- none
		bind old = self._tail
		bind prev = (*old).prev
		self._tail = prev
		if(not prev.is_null()): (*prev).next = raw.null[_RawNode[T]]()
		else: self._head = raw.null[_RawNode[T]]()
		self._len -= 1
		_free_node_take(old)
	}

// Moves all elements of `other` onto the back of `self` in O(1) time by stitching pointers.
//
// # Ownership
// Consumes `other` without copying or freeing any nodes.
bind RawLinkedList[T].append = fn(&self, other: own RawLinkedList[T]): {
	let src = own other
	if(src._len == 0): func <-
	unsafe {
		if(self._len == 0): {
			self._head = src._head
			self._tail = src._tail
		} else: {
			(*self._tail).next = src._head
			(*src._head).prev = self._tail
			self._tail = src._tail
		}
		self._len += src._len

		// Zero `src` so its destructor does not free the nodes now owned by `self`.
		src._head = raw.null[_RawNode[T]]()
		src._tail = raw.null[_RawNode[T]]()
		src._len = 0
	}
}

// Reverses the list in place in O(n) time by swapping each node's `prev` and `next` pointers.
bind RawLinkedList[T].reverse = fn(&self):
	unsafe {
		let cur = self._head
		while(not cur.is_null()): {
			bind next = (*cur).next
			(*cur).next = (*cur).prev
			(*cur).prev = next
			cur = next
		}
		bind old_head = self._head
		self._head = self._tail
		self._tail = old_head
	}

// Returns a copy of the front element, or `none` if empty.
bind RawLinkedList[T].front = fn(self) ?T:
	unsafe {
		if(self._head.is_null()): none else: (*self._head).value.copy()
	}

// Returns a copy of the back element, or `none` if empty.
bind RawLinkedList[T].back = fn(self) ?T:
	unsafe {
		if(self._tail.is_null()): none else: (*self._tail).value.copy()
	}

// Lends the front element without copying, or `none` if empty.
bind RawLinkedList[T].front_at = fn(self) scoped ?T:
	unsafe {
		if(self._head.is_null()): none else: (*self._head).value
	}

// Lends the back element without copying, or `none` if empty.
bind RawLinkedList[T].back_at = fn(self) scoped ?T:
	unsafe {
		if(self._tail.is_null()): none else: (*self._tail).value
	}

// Returns a mutable reference to the front element, or `none` if empty.
bind RawLinkedList[T].front_ref = fn(&self) scoped ?Ref[T]:
	unsafe {
		if(self._head.is_null()): none else: raw.ref_at(raw.addr_of((*self._head).value))
	}

// Returns a mutable reference to the back element, or `none` if empty.
bind RawLinkedList[T].back_ref = fn(&self) scoped ?Ref[T]:
	unsafe {
		if(self._tail.is_null()): none else: raw.ref_at(raw.addr_of((*self._tail).value))
	}

// Returns a copy of the element at `idx`, or `none` if out of bounds.
bind RawLinkedList[T].get = fn(self, idx: int) ?T:
	unsafe {
		bind p = self._node_at(idx)
		if(p.is_null()): none else: (*p).value.copy()
	}

// Returns a copy of the element at `idx`.
//
// # Panics
// If `idx < 0` or `idx >= len` (attributed to the caller).
@track_caller
bind RawLinkedList[T].must_get = fn(self, idx: int) T:
	unsafe {
		bind p = self._node_at(idx)
		if(p.is_null()):
			panic("RawLinkedList.must_get: index $idx out of bounds for length ${self._len}")
		(*p).value.copy()
	}

// Lends the element at `idx` without copying, or `none` if out of bounds.
bind RawLinkedList[T].at = fn(self, idx: int) scoped ?T:
	unsafe {
		bind p = self._node_at(idx)
		if(p.is_null()): none else: (*p).value
	}

// Lends the element at `idx` without copying (satisfies [`PlaceIndexable`]).
//
// # Panics
// If `idx < 0` or `idx >= len` (attributed to the caller).
@track_caller
bind RawLinkedList[T].must_at = fn(self, idx: int) scoped T:
	unsafe {
		bind p = self._node_at(idx)
		if(p.is_null()):
			panic("RawLinkedList.must_at: index $idx out of bounds for length ${self._len}")
		(*p).value
	}

// Returns a mutable reference to the element at `idx`, or `none` if out of bounds.
bind RawLinkedList[T].ref = fn(&self, idx: int) scoped ?Ref[T]:
	unsafe {
		bind p = self._node_at(idx)
		if(p.is_null()): none else: raw.ref_at(raw.addr_of((*p).value))
	}

// Returns a mutable reference to the element at `idx` (satisfies [`PlaceIndexable`]).
//
// # Panics
// If `idx < 0` or `idx >= len` (attributed to the caller).
@track_caller
bind RawLinkedList[T].must_ref = fn(&self, idx: int) scoped Ref[T]:
	unsafe {
		bind p = self._node_at(idx)
		if(p.is_null()):
			panic("RawLinkedList.must_ref: index $idx out of bounds for length ${self._len}")
		raw.ref_at(raw.addr_of((*p).value))
	}

// Visits every element front to back without copying.
bind RawLinkedList[T].each = fn(self, f: scoped cl(T)):
	unsafe {
		let cur = self._head
		while(not cur.is_null()): {
			bind next = (*cur).next
			f((*cur).value)
			cur = next
		}
	}

// Visits every element back to front without copying.
bind RawLinkedList[T].each_rev = fn(self, f: scoped cl(T)):
	unsafe {
		let cur = self._tail
		while(not cur.is_null()): {
			bind prev = (*cur).prev
			f((*cur).value)
			cur = prev
		}
	}

// Visits every element front to back with a mutable borrow.
bind RawLinkedList[T].each_mut = fn(&self, f: scoped cl(&T)):
	unsafe {
		let cur = self._head
		while(not cur.is_null()): {
			bind next = (*cur).next
			f(&(*cur).value)
			cur = next
		}
	}

// Reports whether any element equals `item` (satisfies [`Containable`]).
bind RawLinkedList[T].contains = fn(self, item: T) bool:
	unsafe {
		let cur = self._head
		while(not cur.is_null()): {
			if((*cur).value == item): func <- true
			cur = (*cur).next
		}
		false
	}

// Returns copies of all elements from front to back.
bind RawLinkedList[T].to_list = fn(self) [T]:
	unsafe {
		let out = List[T].with_capacity(self._len)
		let cur = self._head
		while(not cur.is_null()): {
			out.push((*cur).value.copy())
			cur = (*cur).next
		}
		out
	}

// Returns an iterator over copies of the elements from front to back (satisfies [`Iterable`]).
bind RawLinkedList[T].iter = fn(self) Iterator[T]: self.to_list().iter()

// Returns an independent deep copy of the list.
bind RawLinkedList[T].copy = fn(self) RawLinkedList[T]:
	unsafe {
		let out = RawLinkedList[T].new()
		let cur = self._head
		while(not cur.is_null()): {
			out.push_back((*cur).value.copy())
			cur = (*cur).next
		}
		out
	}

// Reports whether both lists hold equal elements in the same order (satisfies [`Equatable`]).
bind RawLinkedList[T].eq = fn(self, other: RawLinkedList[T]) bool:
	unsafe {
		if(self._len != other._len): func <- false
		let a = self._head
		let b = other._head
		while(not a.is_null()): {
			if((*a).value != (*b).value): func <- false
			a = (*a).next
			b = (*b).next
		}
		true
	}

// Formats the list as `RawLinkedList[a, b, ...]`, front to back (satisfies [`Printable`]).
bind RawLinkedList[T].to_string = fn(self) string:
	unsafe {
		let out = "RawLinkedList["
		let first = true
		let cur = self._head
		while(not cur.is_null()): {
			if(not first): out.push(", ")
			first = false
			out.push((*cur).value.to_string())
			cur = (*cur).next
		}
		out + "]"
	}

// Destroys and frees every node iteratively in O(1) stack space.
bind RawLinkedList[T].clear = fn(&self):
	unsafe {
		let cur = self._head
		while(not cur.is_null()): {
			bind next = (*cur).next
			comptime if(not type.is_plain[T]()): {
				let _ = raw.addr_of((*cur).value).read()
			}
			raw.free(cur)
			cur = next
		}
		self._head = raw.null[_RawNode[T]]()
		self._tail = raw.null[_RawNode[T]]()
		self._len = 0
	}

// Frees every node iteratively so arbitrarily long lists never overflow the call stack.
bind RawLinkedList[T].drop = fn(&self): self.clear()

@test_only
define _Tracked struct [
	id: int,
	counter: raw.Ptr[int],
]

@test_only
bind _Tracked.drop = fn(&self):
	unsafe {
		*self.counter += 1
	}

@test("RawLinkedList supports push, pop, append, reverse, PlaceIndexable, and traversal")
bind test_raw_list_ops = fn(): {
	let a = RawLinkedList[string].new()
	assert(a.is_empty() and a.pop_front() == none and a.pop_back() == none, "empty")
	a.push_back("b" + "")
	a.push_front("a" + "")
	a.push_back("c" + "")
	assert(a.to_string() == "RawLinkedList[a, b, c]", "push order")
	assert(a[1] == "b", "PlaceIndexable read")
	a[1].push("!")
	if(a.front_ref() as f): f.push("?")
	if(a.back_ref() as b): b.push("*")
	assert(a.to_string() == "RawLinkedList[a?, b!, c*]", "in-place mutations")

	let b = for(i in 0..3) RawLinkedList[string]: "x$i"
	let empty = RawLinkedList[string].new()
	a.append(own empty)
	a.append(own b)
	assert(a.len() == 6 and a.back_at() == "x2", "O(1) append")

	let rev_words: [string] = []
	a.each_rev(cl(s: string): (&rev_words).push(s.copy()))
	assert(rev_words[0] == "x2" and rev_words[5] == "a?", "each_rev")

	let copy = a.copy()
	assert(a == copy and a.contains("b!") and not a.contains("nope"), "copy/eq/contains")
	a.reverse()
	assert(a != copy and a.front() == "x2" and a.back() == "a?", "reverse")
	assert(copy.pop_front() == "a?" and copy.pop_back() == "x2", "pop ends")
	let it = copy.iter()
	assert(it.next() == "b!", "iter")
}

@test("RawLinkedList drops non-Copyable items exactly once and scales to 100k nodes")
bind test_raw_list_drops_and_scale = fn(): {
	let drops = 0
	unsafe {
		let p = raw.addr_of(drops)
		{
			let a = RawLinkedList[_Tracked].new()
			let b = RawLinkedList[_Tracked].new()
			for(i in 0..4): a.push_back(_Tracked[id: i, counter: p])
			for(i in 4..8): b.push_back(_Tracked[id: i, counter: p])
			a.append(own b)
			a.each_mut(cl(x: &_Tracked): {
				x.id += 100
			})
			let f? = a.pop_front()
			assert(f?.id == 100 and drops == 0, "pop_front moved without drop")
			f? = none
			assert(drops == 1, "popped value dropped once")
		}
		assert(drops == 8, "all 8 tracked values dropped exactly once")
	}

	let big = RawLinkedList[int].new()
	for(i in 0..100000): big.push_back(i)
	assert(big.len() == 100000 and big.front() == 0 and big.back() == 99999, "100k nodes")
	assert(big.must_get(75000) == 75000, "near-tail lookup")
	big.clear()
	assert(big.is_empty(), "100k iterative clear")
}
