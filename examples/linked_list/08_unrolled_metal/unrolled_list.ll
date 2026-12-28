// unrolled_list — Cache-friendly unrolled doubly linked list with inline chunk storage.
//
// Imports only `std/raw`. Each chunk is a single raw allocation consisting of a 24-byte
// `_ChunkHdr` followed by an aligned inline array of `_CHUNK_CAP` (8) elements — the classic
// flexible-array-member (FAM) layout from C systems libraries.
//
// # Trade-offs
// - **~8x fewer heap allocations and pointer chases** than a node-per-element list.
// - **Strong cache locality:** scanning skips across 8 contiguous elements per cache line fetch.
// - **True middle `insert` (chunk split) and `remove` (neighbor coalescing)** in O(n / 8).
// - **Zero-allocation empty list:** all-zero is valid, enabling `Collectable` comprehensions.
// - **Supports `PlaceIndexable[int, T]`:** middle insertion is named [`UnrolledList.insert_at`]
//   rather than `insert`, because any method named `insert` disables `PlaceIndexable` and routes
//   `list[i] = v` to `insert` instead.
// - **Comptime-specialized iterative `Drop`:** skips element drops for Plain types and frees
//   chunks in a flat loop (O(1) stack).

import "std/raw"

const _CHUNK_CAP = 8

define _ChunkHdr struct [
	prev: raw.Ptr[_ChunkHdr],
	next: raw.Ptr[_ChunkHdr],
	len: int,
]

const _align_up = fn(offset: int, align: int) int: offset + align - 1 & ~(align - 1)

// Byte offset of the first inline `T` slot inside a chunk allocation, honoring `T`'s alignment.
const _elem_offset[T] = fn() int: _align_up(type.size_of[_ChunkHdr](), max(type.align_of[T](), 1))

// Total allocation size in bytes for one chunk holding `_CHUNK_CAP` inline values of `T`.
const _chunk_bytes[T] = fn() int: _elem_offset[T]() + _CHUNK_CAP * max(type.size_of[T](), 1)

// Returns a properly aligned pointer to element slot `0` inside chunk `hdr`.
//
// # Safety
// `hdr` must point to a live chunk allocated by `_alloc_chunk[T]`.
bind _chunk_elems[T] = fn(hdr: raw.Ptr[_ChunkHdr]) raw.Ptr[T]:
	unsafe hdr.cast[u8]().add(_elem_offset[T]()).cast[T]()

// Allocates a single uninitialized chunk with an initialized header (`len == 0`).
bind _alloc_chunk[T] = fn() raw.Ptr[_ChunkHdr]:
	unsafe {
		bind raw_mem = raw.alloc_uninit[u8](_chunk_bytes[T]())
		bind hdr = raw_mem.cast[_ChunkHdr]()
		hdr.write(_ChunkHdr[
			prev: raw.null[_ChunkHdr](),
			next: raw.null[_ChunkHdr](),
			len: 0,
		])
		hdr
	}

// Shifts `count` initialized elements right by 1 slot (`[at..at+count)` -> `[at+1..at+count+1)`).
bind _shift_right[T] = fn(elems: raw.Ptr[T], at: int, count: int):
	unsafe {
		if(count > 0): raw.copy_bytes(
			elems.add(at + 1).cast[u8](),
			elems.add(at).cast[u8](),
			count * type.size_of[T](),
		)
	}

// Shifts `count` initialized elements left by 1 slot (`[at+1..at+1+count)` -> `[at..at+count)`).
bind _shift_left[T] = fn(elems: raw.Ptr[T], at: int, count: int):
	unsafe {
		if(count > 0): raw.copy_bytes(
			elems.add(at).cast[u8](),
			elems.add(at + 1).cast[u8](),
			count * type.size_of[T](),
		)
	}

// A cache-friendly unrolled doubly linked list storing up to 8 inline elements per chunk.
//
// # Example
// ```lowlight
// let list = UnrolledList[int].new()
// for(i in 0..20): list.push_back(i)
// assert(list.chunk_count() <= 3 and list[15] == 15)
// ```
@unsafe_guarantee(Sendable, Shareable)
define UnrolledList[T] struct [
	_head: raw.Ptr[_ChunkHdr],
	_tail: raw.Ptr[_ChunkHdr],
	_len: int,
	_chunks: int,
]

// Constructs an empty [`UnrolledList`] without allocating.
bind UnrolledList[T].new = fn() UnrolledList[T]: UnrolledList[T][
	_head: unsafe raw.null[_ChunkHdr](),
	_tail: unsafe raw.null[_ChunkHdr](),
	_len: 0,
	_chunks: 0,
]

// Returns the number of elements in the list.
bind UnrolledList[T].len = fn(self) int: self._len

// Reports whether the list contains no elements.
bind UnrolledList[T].is_empty = fn(self) bool: self._len == 0

// Returns the number of allocated chunks backing this list.
bind UnrolledList[T].chunk_count = fn(self) int: self._chunks

// Unlinks empty chunk `ch` from the list and frees its backing allocation.
bind UnrolledList[T]._free_empty_chunk = fn(&self, ch: raw.Ptr[_ChunkHdr]):
	unsafe {
		bind prev = (*ch).prev
		bind next = (*ch).next
		if(not prev.is_null()): (*prev).next = next else: self._head = next
		if(not next.is_null()): (*next).prev = prev else: self._tail = prev
		raw.free(ch.cast[u8]())
		self._chunks -= 1
	}

// Splits full chunk `ch` in half, linking a new successor holding the upper half.
bind UnrolledList[T]._split_chunk = fn(&self, ch: raw.Ptr[_ChunkHdr]) raw.Ptr[_ChunkHdr]:
	unsafe {
		bind right = _alloc_chunk[T]()
		bind half = (*ch).len / 2
		bind move_n = (*ch).len - half
		bind src_elems = _chunk_elems[T](ch)
		bind dst_elems = _chunk_elems[T](right)
		if(move_n > 0): raw.copy_bytes(
			dst_elems.cast[u8](),
			src_elems.add(half).cast[u8](),
			move_n * type.size_of[T](),
		)
		(*ch).len = half
		(*right).len = move_n
		bind after = (*ch).next
		(*right).prev = ch
		(*right).next = after
		(*ch).next = right
		if(not after.is_null()): (*after).prev = right else: self._tail = right
		self._chunks += 1
		right
	}

// Merges `ch.next` into `ch` when both together fit in `_CHUNK_CAP`, then frees `ch.next`.
bind UnrolledList[T]._try_merge_next = fn(&self, ch: raw.Ptr[_ChunkHdr]):
	unsafe {
		bind next = (*ch).next
		if(next.is_null()): func <-
		bind n1 = (*ch).len
		bind n2 = (*next).len
		if(n1 + n2 > _CHUNK_CAP): func <-
		if(n2 > 0): raw.copy_bytes(
			_chunk_elems[T](ch).add(n1).cast[u8](),
			_chunk_elems[T](next).cast[u8](),
			n2 * type.size_of[T](),
		)
		(*ch).len = n1 + n2
		(*next).len = 0
		self._free_empty_chunk(next)
	}

// Returns `(chunk, offset)` for logical position `pos`, skipping whole chunks at a time.
bind UnrolledList[T]._locate = fn(self, pos: int) +[raw.Ptr[_ChunkHdr], int]:
	unsafe {
		if(pos < 0 or pos >= self._len): func <- +[raw.null[_ChunkHdr](), 0]
		if(pos <= self._len / 2): {
			let cur = self._head
			let rem = pos
			while(not cur.is_null()): {
				bind clen = (*cur).len
				if(rem < clen): func <- +[cur, rem]
				rem -= clen
				cur = (*cur).next
			}
			func <- +[raw.null[_ChunkHdr](), 0]
		}
		let cur = self._tail
		let rem = self._len - 1 - pos
		while(not cur.is_null()): {
			bind clen = (*cur).len
			if(rem < clen): func <- +[cur, clen - 1 - rem]
			rem -= clen
			cur = (*cur).prev
		}
		+[raw.null[_ChunkHdr](), 0]
	}

// Inserts `item` at the front in O(1) amortized time.
//
// # Ownership
// Takes ownership of `item`.
bind UnrolledList[T].push_front = fn(&self, item: own T):
	unsafe {
		if(self._head.is_null() or (*self._head).len == _CHUNK_CAP): {
			bind ch = _alloc_chunk[T]()
			(*ch).next = self._head
			if(not self._head.is_null()): (*self._head).prev = ch else: self._tail = ch
			self._head = ch
			self._chunks += 1
		}
		bind elems = _chunk_elems[T](self._head)
		bind clen = (*self._head).len
		_shift_right(elems, 0, clen)
		elems.write(own item)
		(*self._head).len = clen + 1
		self._len += 1
	}

// Inserts `item` at the back in O(1) amortized time (allocating once every 8 appends).
//
// # Ownership
// Takes ownership of `item`.
bind UnrolledList[T].push_back = fn(&self, item: own T):
	unsafe {
		if(self._tail.is_null() or (*self._tail).len == _CHUNK_CAP): {
			bind ch = _alloc_chunk[T]()
			(*ch).prev = self._tail
			if(not self._tail.is_null()): (*self._tail).next = ch else: self._head = ch
			self._tail = ch
			self._chunks += 1
		}
		bind clen = (*self._tail).len
		_chunk_elems[T](self._tail).add(clen).write(own item)
		(*self._tail).len = clen + 1
		self._len += 1
	}

// Appends `item` at the back (satisfies [`Collectable`], for comprehensions).
//
// # Ownership
// Takes ownership of `item`.
bind UnrolledList[T].push = fn(&self, item: own T): self.push_back(own item)

// Removes and returns the front element without copying, or `none` if empty.
bind UnrolledList[T].pop_front = fn(&self) ?T:
	unsafe {
		if(self._head.is_null()): func <- none
		bind ch = self._head
		bind elems = _chunk_elems[T](ch)
		bind out = elems.read()
		bind rem = (*ch).len - 1
		_shift_left(elems, 0, rem)
		(*ch).len = rem
		self._len -= 1
		if(rem == 0): self._free_empty_chunk(ch)
		out
	}

// Removes and returns the back element without copying, or `none` if empty.
bind UnrolledList[T].pop_back = fn(&self) ?T:
	unsafe {
		if(self._tail.is_null()): func <- none
		bind ch = self._tail
		bind idx = (*ch).len - 1
		bind out = _chunk_elems[T](ch).add(idx).read()
		(*ch).len = idx
		self._len -= 1
		if(idx == 0): self._free_empty_chunk(ch)
		out
	}

// Inserts `item` at logical position `pos` (`0..=len`), splitting a full chunk in half.
//
// # Errors
// Fails, dropping `item`, if `pos < 0` or `pos > len`.
bind UnrolledList[T].insert_at = fn(&self, pos: int, item: own T) Status: {
	if(pos < 0 or pos > self._len): func <- !.err(
		Error.new("UnrolledList.insert_at: index $pos out of bounds for length ${self._len}")
	)
	if(pos == 0): {
		self.push_front(own item)
		func <- !.value
	}
	if(pos == self._len): {
		self.push_back(own item)
		func <- !.value
	}
	unsafe {
		bind loc = self._locate(pos)
		let ch = loc.0
		let off = loc.1
		if((*ch).len == _CHUNK_CAP): {
			bind right = self._split_chunk(ch)
			if(off > (*ch).len): {
				off -= (*ch).len
				ch = right
			}
		}
		bind elems = _chunk_elems[T](ch)
		bind clen = (*ch).len
		_shift_right(elems, off, clen - off)
		elems.add(off).write(own item)
		(*ch).len = clen + 1
		self._len += 1
	}
	!.value
}

// Inserts `item` at logical position `pos` (`0..=len`).
//
// # Panics
// If `pos < 0` or `pos > len` (attributed to the caller).
@track_caller
bind UnrolledList[T].must_insert_at = fn(&self, pos: int, item: own T):
	self.insert_at(pos, own item):
		default err(own e): panic(e.message())

// Removes and returns the element at `pos` without copying, coalescing sparse neighbors.
//
// Returns `none` if `pos` is out of bounds.
bind UnrolledList[T].remove = fn(&self, pos: int) ?T:
	unsafe {
		if(pos < 0 or pos >= self._len): func <- none
		bind loc = self._locate(pos)
		bind ch = loc.0
		bind off = loc.1
		bind elems = _chunk_elems[T](ch)
		bind out = elems.add(off).read()
		bind rem = (*ch).len - 1
		_shift_left(elems, off, rem - off)
		(*ch).len = rem
		self._len -= 1
		if(rem == 0): self._free_empty_chunk(ch) else: self._try_merge_next(ch)
		out
	}

// Removes and returns the element at `pos` without copying.
//
// # Panics
// If `pos < 0` or `pos >= len` (attributed to the caller).
@track_caller
bind UnrolledList[T].must_remove = fn(&self, pos: int) T: self.remove(pos) ?? panic(
	"UnrolledList.must_remove: index $pos out of bounds for length ${self._len}"
)

// Returns a copy of the front element, or `none` if empty.
bind UnrolledList[T].front = fn(self) ?T:
	unsafe {
		if(self._head.is_null()): none else: _chunk_elems[T](self._head)[0].copy()
	}

// Returns a copy of the back element, or `none` if empty.
bind UnrolledList[T].back = fn(self) ?T:
	unsafe {
		if(self._tail.is_null()): none
		else: _chunk_elems[T](self._tail)[(*self._tail).len - 1].copy()
	}

// Lends the front element without copying, or `none` if empty.
bind UnrolledList[T].front_at = fn(self) scoped ?T:
	unsafe {
		if(self._head.is_null()): none else: _chunk_elems[T](self._head)[0]
	}

// Lends the back element without copying, or `none` if empty.
bind UnrolledList[T].back_at = fn(self) scoped ?T:
	unsafe {
		if(self._tail.is_null()): none else: _chunk_elems[T](self._tail)[(*self._tail).len - 1]
	}

// Returns a mutable reference to the front element, or `none` if empty.
bind UnrolledList[T].front_ref = fn(&self) scoped ?Ref[T]:
	unsafe {
		if(self._head.is_null()): none else: raw.ref_at(_chunk_elems[T](self._head))
	}

// Returns a mutable reference to the back element, or `none` if empty.
bind UnrolledList[T].back_ref = fn(&self) scoped ?Ref[T]:
	unsafe {
		if(self._tail.is_null()): none
		else: raw.ref_at(_chunk_elems[T](self._tail).add((*self._tail).len - 1))
	}

// Returns a copy of the element at `pos`, or `none` if out of bounds.
bind UnrolledList[T].get = fn(self, pos: int) ?T:
	unsafe {
		bind loc = self._locate(pos)
		if(loc.0.is_null()): none else: _chunk_elems[T](loc.0)[loc.1].copy()
	}

// Returns a copy of the element at `pos`.
//
// # Panics
// If `pos < 0` or `pos >= len` (attributed to the caller).
@track_caller
bind UnrolledList[T].must_get = fn(self, pos: int) T:
	unsafe {
		bind loc = self._locate(pos)
		if(loc.0.is_null()):
			panic("UnrolledList.must_get: index $pos out of bounds for length ${self._len}")
		_chunk_elems[T](loc.0)[loc.1].copy()
	}

// Lends the element at `pos` without copying, or `none` if out of bounds.
bind UnrolledList[T].at = fn(self, pos: int) scoped ?T:
	unsafe {
		bind loc = self._locate(pos)
		if(loc.0.is_null()): none else: _chunk_elems[T](loc.0)[loc.1]
	}

// Lends the element at `pos` without copying (satisfies [`PlaceIndexable`]).
//
// # Panics
// If `pos < 0` or `pos >= len` (attributed to the caller).
@track_caller
bind UnrolledList[T].must_at = fn(self, pos: int) scoped T:
	unsafe {
		bind loc = self._locate(pos)
		if(loc.0.is_null()):
			panic("UnrolledList.must_at: index $pos out of bounds for length ${self._len}")
		_chunk_elems[T](loc.0)[loc.1]
	}

// Returns a mutable reference to the element at `pos`, or `none` if out of bounds.
bind UnrolledList[T].ref = fn(&self, pos: int) scoped ?Ref[T]:
	unsafe {
		bind loc = self._locate(pos)
		if(loc.0.is_null()): none else: raw.ref_at(_chunk_elems[T](loc.0).add(loc.1))
	}

// Returns a mutable reference to the element at `pos` (satisfies [`PlaceIndexable`]).
//
// # Panics
// If `pos < 0` or `pos >= len` (attributed to the caller).
@track_caller
bind UnrolledList[T].must_ref = fn(&self, pos: int) scoped Ref[T]:
	unsafe {
		bind loc = self._locate(pos)
		if(loc.0.is_null()):
			panic("UnrolledList.must_ref: index $pos out of bounds for length ${self._len}")
		raw.ref_at(_chunk_elems[T](loc.0).add(loc.1))
	}

// Visits every element front to back without copying.
bind UnrolledList[T].each = fn(self, f: scoped cl(T)):
	unsafe {
		let cur = self._head
		while(not cur.is_null()): {
			bind elems = _chunk_elems[T](cur)
			for(i in 0..(*cur).len): f(elems[i])
			cur = (*cur).next
		}
	}

// Visits every element back to front without copying.
bind UnrolledList[T].each_rev = fn(self, f: scoped cl(T)):
	unsafe {
		let cur = self._tail
		while(not cur.is_null()): {
			bind elems = _chunk_elems[T](cur)
			let i = (*cur).len - 1
			while(i >= 0): {
				f(elems[i])
				i -= 1
			}
			cur = (*cur).prev
		}
	}

// Visits every element front to back with a mutable borrow.
bind UnrolledList[T].each_mut = fn(&self, f: scoped cl(&T)):
	unsafe {
		let cur = self._head
		while(not cur.is_null()): {
			bind elems = _chunk_elems[T](cur)
			for(i in 0..(*cur).len): f(&elems[i])
			cur = (*cur).next
		}
	}

// Reports whether any element equals `item` (satisfies [`Containable`]).
bind UnrolledList[T].contains = fn(self, item: T) bool:
	unsafe {
		let cur = self._head
		while(not cur.is_null()): {
			bind elems = _chunk_elems[T](cur)
			for(i in 0..(*cur).len): if(elems[i] == item): func <- true
			cur = (*cur).next
		}
		false
	}

// Returns copies of all elements from front to back.
bind UnrolledList[T].to_list = fn(self) [T]:
	unsafe {
		let out = List[T].with_capacity(self._len)
		let cur = self._head
		while(not cur.is_null()): {
			bind elems = _chunk_elems[T](cur)
			for(i in 0..(*cur).len): out.push(elems[i].copy())
			cur = (*cur).next
		}
		out
	}

// Returns an iterator over copies of the elements from front to back (satisfies [`Iterable`]).
bind UnrolledList[T].iter = fn(self) Iterator[T]: self.to_list().iter()

// Returns an independent deep copy of the list.
bind UnrolledList[T].copy = fn(self) UnrolledList[T]:
	unsafe {
		let out = UnrolledList[T].new()
		let cur = self._head
		while(not cur.is_null()): {
			bind elems = _chunk_elems[T](cur)
			for(i in 0..(*cur).len): out.push_back(elems[i].copy())
			cur = (*cur).next
		}
		out
	}

// Reports whether both lists hold equal elements in the same order (satisfies [`Equatable`]).
bind UnrolledList[T].eq = fn(self, other: UnrolledList[T]) bool:
	unsafe {
		if(self._len != other._len): func <- false
		let ca = self._head
		let cb = other._head
		let ia = 0
		let ib = 0
		while(not ca.is_null()): {
			if(_chunk_elems[T](ca)[ia] != _chunk_elems[T](cb)[ib]): func <- false
			ia += 1
			ib += 1
			if(ia == (*ca).len): {
				ca = (*ca).next
				ia = 0
			}
			if(ib == (*cb).len): {
				cb = (*cb).next
				ib = 0
			}
		}
		true
	}

// Formats the list as `UnrolledList[a, b, ...]`, front to back (satisfies [`Printable`]).
bind UnrolledList[T].to_string = fn(self) string:
	unsafe {
		let out = "UnrolledList["
		let first = true
		let cur = self._head
		while(not cur.is_null()): {
			bind elems = _chunk_elems[T](cur)
			for(i in 0..(*cur).len): {
				if(not first): out.push(", ")
				first = false
				out.push(elems[i].to_string())
			}
			cur = (*cur).next
		}
		out + "]"
	}

// Destroys every element and frees every chunk iteratively in O(1) stack space.
bind UnrolledList[T].clear = fn(&self):
	unsafe {
		let cur = self._head
		while(not cur.is_null()): {
			bind next = (*cur).next
			comptime if(not type.is_plain[T]()): {
				bind elems = _chunk_elems[T](cur)
				for(i in 0..(*cur).len): {
					let _ = elems.add(i).read()
				}
			}
			raw.free(cur.cast[u8]())
			cur = next
		}
		self._head = raw.null[_ChunkHdr]()
		self._tail = raw.null[_ChunkHdr]()
		self._len = 0
		self._chunks = 0
	}

// Frees every chunk iteratively so long lists never overflow the call stack.
bind UnrolledList[T].drop = fn(&self): self.clear()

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

@test("UnrolledList packs chunks, splits on insert, coalesces on remove, and compares across chunk boundaries")
bind test_unrolled_list_chunks = fn(): {
	let list = UnrolledList[int].new()
	assert(list.is_empty() and list.chunk_count() == 0, "empty")
	for(i in 0..20): list.push_back(i)
	assert(list.len() == 20 and list.chunk_count() == 3, "20 ints pack into 3 chunks of 8")
	assert(list[15] == 15 and list.must_get(0) == 0 and list.back() == 19, "PlaceIndexable & ends")
	list[15] = 150
	assert(list.get(15) == 150, "in-place mutate")
	list[15] = 15

	// Insert into the middle of full chunk 0, forcing a split.
	list.must_insert_at(4, 999)
	assert(
		list.len() == 21 and list.chunk_count() == 4,
		"split created 4th chunk: len=${list.len()} chunks=${list.chunk_count()}",
	)
	assert(list[4] == 999 and list[5] == 4, "split preserved ordering")

	// Remove elements to trigger neighbor coalescing.
	assert(list.must_remove(4) == 999, "remove split element")
	assert(list.chunk_count() <= 3, "neighbor chunks coalesced back")
	assert(list.pop_front() == 0 and list.pop_back() == 19, "pop ends")
	assert(list.len() == 18, "len after pops")

	// Compare two lists with different chunk boundaries (front-pushed vs back-pushed).
	let a = UnrolledList[string].new()
	let b = UnrolledList[string].new()
	for(i in 0..12): a.push_back("v$i")
	let j = 11
	while(j >= 0): {
		b.push_front("v$j")
		j -= 1
	}
	assert(a == b and a.contains("v7") and not a.contains("zz"), "eq across chunk boundaries")
	assert(a.copy() == b, "copy")
	let it = a.iter()
	assert(it.next() == "v0", "iter")
	assert(a.insert_at(99, "bad" + "").is_err(), "oob insert_at fails cleanly")

	let rev_first = ""
	a.each_rev(cl(s: string): if(rev_first.len() == 0): &rev_first = s.copy())
	assert(rev_first == "v11", "each_rev")
}

@test("UnrolledList tracks non-Copyable drops across splits/merges and scales to 50k")
bind test_unrolled_list_drops_and_scale = fn(): {
	let drops = 0
	unsafe {
		let p = raw.addr_of(drops)
		{
			let list = UnrolledList[_Tracked].new()
			for(i in 0..12): list.push_back(_Tracked[id: i, counter: p])

			// Force split in full first chunk.
			list.must_insert_at(3, _Tracked[id: 99, counter: p])

			// Force coalescing / removals.
			let r1? = list.remove(3)
			let r2? = list.pop_front()
			let r3? = list.pop_back()
			assert(r1?.id == 99 and r2?.id == 0 and r3?.id == 11, "removed values intact")
			assert(drops == 0, "no premature drops during copy_bytes moves")
			r1? = none
			r2? = none
			r3? = none
			assert(drops == 3, "removed values dropped exactly once")
			list.each_mut(cl(x: &_Tracked): {
				x.id += 1
			})
			assert(list.front_at()?.id == 2 and list.back_at()?.id == 11, "each_mut")
		}
		assert(drops == 13, "all 13 tracked values dropped exactly once")
	}

	let big = for(i in 0..50000) UnrolledList[int]: i
	assert(big.len() == 50000 and big.chunk_count() == 6250, "50k ints pack into exact 6250 chunks")
	assert(big.must_at(49999) == 49999, "near-tail lookup")
	big.clear()
	assert(big.is_empty() and big.chunk_count() == 0, "50k clear")
}
