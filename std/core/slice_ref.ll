// std/core/slice_ref — References to part of a list or array ([`SliceRef`], [`MutChunks`]).
//
// The ones made by one call never overlap, so each can be changed on its own, even by different threads.

// A reference to some consecutive elements of a list or array, to read and to change them.
//
// `&xs[a..b]` makes one, as do `xs.split_at_mut(i)` and `xs.chunks_mut(n)`. `part[i]` and
// `for(&x in part)` reach the elements in place, like on a list, `part[a..b]` reads some of them, and
// `&part[a..b]` is a smaller `SliceRef`. Its length is fixed.
//
// It is exclusive: it can't be copied, and until the block that it was made in ends, the collection
// can't be used in any other way. It can't leave that block.
//
// The elements can't be borrowing types: closures, interface values, `Ref[T]`, `scoped` types, or
// anything containing one.
//
// # Example
// ```lowlight
// let xs = [1, 2, 3, 4]
// {
// 	let part = &xs[1..3]
// 	part[0] = 20
// 	for(&x in part): x += 1
// }
// println(xs)    // [1, 21, 4, 4]
// {
// 	let left, right = unpack xs.split_at_mut(2)
// 	left.copy_from(right[..])
// }
// println(xs)    // [4, 4, 4, 4]
// ```
@lang("slice_ref")
@unsafe_guarantee(Sendable, Shareable)
define SliceRef[T] scoped struct [
	_data: Ptr[T],
	_len: int,
]

// Returns the number of elements.
bind SliceRef[T].len = fn(self) int: self._len

// Reports whether there are no elements.
bind SliceRef[T].is_empty = fn(self) bool: self._len == 0

// Returns a copy of the element at `idx`, or `none` if out of bounds.
bind SliceRef[T].get = fn(self, idx: int) ?T: {
	if(idx < 0 or idx >= self._len): func <- none
	unsafe self._data[idx].copy()
}

// Returns a copy of the element at `idx`, like [`SliceRef.get`], for an index known to be valid.
//
// # Panics
// If `idx < 0` or `idx >= len` (attributed to the caller).
@track_caller
bind SliceRef[T].must_get = fn(self, idx: int) T: {
	if(idx < 0 or idx >= self._len):
		panic("SliceRef.must_get: index $idx out of bounds for length ${self._len}")
	unsafe self._data[idx].copy()
}

// Exchanges the elements at indexes `i` and `j`.
//
// # Panics
// If either index is out of range (attributed to the caller).
@track_caller
bind SliceRef[T].swap = fn(&self, i: int, j: int): {
	if(i < 0 or i >= self._len): panic("SliceRef.swap: index $i out of bounds for length ${self._len}")
	if(j < 0 or j >= self._len): panic("SliceRef.swap: index $j out of bounds for length ${self._len}")
	if(i == j): func <-
	unsafe {
		let a = self._data.add(i).read()
		let b = self._data.add(j).read()
		self._data.add(i).write(own b)
		self._data.add(j).write(own a)
	}
}

// Returns a new list with copies of the elements.
bind SliceRef[T].to_list = fn(self) [T]: {
	let out: List[T] = List[T].with_capacity(self._len)
	for(i in 0..self._len): out.push(unsafe self._data[i].copy())
	out
}

// Copies all elements of `other` over the ones of this, which must be as many.
//
// # Example
// ```lowlight
// let xs = [0, 0, 0, 0]
// (&xs[1..3]).copy_from([7, 8])
// println(xs)    // [0, 7, 8, 0]
// ```
//
// # Panics
// If the lengths differ (attributed to the caller).
@track_caller
bind SliceRef[T].copy_from = fn(&self, other: [T]): {
	comptime if(not type.is_plain[T]()): comp.compile_error("`copy_from` only copies plain elements")
	if(other.len != self._len): panic("copy_from: ${other.len} elements don't fit in place of ${self._len}")
	unsafe copy_bytes(self._data.cast[u8](), other.data.cast[u8](), other.len * type.size_of[T]())
}

// Splits this into its first `mid` elements and the rest.
//
// # Panics
// If `mid < 0` or `mid > len` (attributed to the caller).
@track_caller
bind SliceRef[T].split_at_mut = fn(&self, mid: int) scoped +[SliceRef[T], SliceRef[T]]: {
	if(mid < 0 or mid > self._len): panic("split_at_mut: $mid is out of range for length ${self._len}")
	_split(self._data, self._len, mid)
}

// Returns an iterator over `SliceRef`s of `size` elements each; the last may be shorter.
//
// # Panics
// If `size <= 0` (attributed to the caller).
@track_caller
bind SliceRef[T].chunks_mut = fn(&self, size: int) scoped MutChunks[T]: {
	if(size <= 0): panic("chunks_mut: size must be positive, got $size")
	MutChunks[T][_data: self._data, _len: self._len, _size: size]
}

// Having a destructor keeps this from being copied, which would give two ways to change one element.
bind SliceRef[T].drop = fn(&self): {}

// Splits the list into its first `mid` elements and the rest.
//
// # Panics
// If `mid < 0` or `mid > len` (attributed to the caller).
@track_caller
bind List[T].split_at_mut = fn(&self, mid: int) scoped +[SliceRef[T], SliceRef[T]]: {
	if(mid < 0 or mid > self.len): panic("split_at_mut: $mid is out of range for length ${self.len}")
	_split(self._data_mut(), self.len, mid)
}

// Returns an iterator over `SliceRef`s of `size` elements each; the last may be shorter.
//
// # Panics
// If `size <= 0` (attributed to the caller).
@track_caller
bind List[T].chunks_mut = fn(&self, size: int) scoped MutChunks[T]: {
	if(size <= 0): panic("chunks_mut: size must be positive, got $size")
	MutChunks[T][_data: self._data_mut(), _len: self.len, _size: size]
}

// Splits the array into its first `mid` elements and the rest.
//
// # Panics
// If `mid < 0` or `mid > len` (attributed to the caller).
@track_caller
bind Array[T].split_at_mut = fn(&self, mid: int) scoped +[SliceRef[T], SliceRef[T]]: {
	if(mid < 0 or mid > self.len): panic("split_at_mut: $mid is out of range for length ${self.len}")
	_split(self.data, self.len, mid)
}

// Returns an iterator over `SliceRef`s of `size` elements each; the last may be shorter.
//
// # Panics
// If `size <= 0` (attributed to the caller).
@track_caller
bind Array[T].chunks_mut = fn(&self, size: int) scoped MutChunks[T]: {
	if(size <= 0): panic("chunks_mut: size must be positive, got $size")
	MutChunks[T][_data: self.data, _len: self.len, _size: size]
}

//! `&xs[lo..hi]` is a call of this. `hi?` is `none` for `&xs[lo..]`; `incl` is set for `&xs[lo..=hi]`.
@track_caller
bind List[T]._slice_ref = fn(&self, lo: int, hi?: ?int, incl: bool) scoped SliceRef[T]: _slice(self._data_mut(), self.len, lo, hi?, incl)

@track_caller
bind Array[T]._slice_ref = fn(&self, lo: int, hi?: ?int, incl: bool) scoped SliceRef[T]: _slice(self.data, self.len, lo, hi?, incl)

@track_caller
bind SliceRef[T]._slice_ref = fn(&self, lo: int, hi?: ?int, incl: bool) scoped SliceRef[T]: _slice(self._data, self._len, lo, hi?, incl)

@track_caller
bind _slice[T] = fn(data: Ptr[T], len: int, lo: int, hi?: ?int, incl: bool) SliceRef[T]: {
	let end = hi? ?? len
	if(lo < 0 or end > len or incl and end == len or lo > (if(incl): end + 1 else: end)):
		panic("slice $lo${if(incl): "..=" else: ".."}$end is out of range for length $len")
	SliceRef[T][_data: _at(data, lo), _len: (if(incl): end + 1 else: end) - lo]
}

bind _split[T] = fn(data: Ptr[T], len: int, mid: int) +[SliceRef[T], SliceRef[T]]:
	+[SliceRef[T][_data: data, _len: mid], SliceRef[T][_data: _at(data, mid), _len: len - mid]]

// Where element `idx` is. An empty list has no memory, and even adding 0 to null is undefined.
bind _at[T] = fn(data: Ptr[T], idx: int) Ptr[T]: if(idx == 0): data else: unsafe data.add(idx)

// The [`Iterator`] of `SliceRef`s returned by `chunks_mut`.
@unsafe_guarantee(Sendable, Shareable)
define MutChunks[T] scoped struct [
	_data: Ptr[T],
	_len: int,
	_size: int,
]

// Returns the next one, or `none` when no elements are left.
bind MutChunks[T].next = fn(&self) ?SliceRef[T]: {
	if(self._len == 0): func <- none
	let n = if(self._size < self._len): self._size else: self._len
	let part = SliceRef[T][_data: self._data, _len: n]
	self._data = unsafe self._data.add(n)
	self._len -= n
	part
}

// Keeps the iterator from being copied, like [`SliceRef.drop`].
bind MutChunks[T].drop = fn(&self): {}
