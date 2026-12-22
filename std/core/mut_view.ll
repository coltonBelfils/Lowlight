// std/core/mut_view — Mutable views of part of a list or array ([`MutView`], [`MutChunks`]).
//
// Views made by one call never overlap, so each can be changed on its own, even by different threads.

// Exclusive access to some consecutive elements of a list or array.
//
// `v[i]` and `for(&x in v)` reach the elements in place, like on a list. A view can't grow or shrink,
// can't be copied, and can't outlive the block it was made in. Until that block ends, the collection
// it came from can't be used.
//
// The elements can't be borrowing types: closures, interface values, `ref[T]`, `scoped` types, or
// anything containing one.
//
// # Example
// ```lowlight
// let xs = [1, 2, 3, 4]
// {
// 	let left, right = unpack xs.split_at_mut(2)
// 	left[0] = 10
// 	for(&x in right): x += 1
// }
// assert(xs == [10, 2, 4, 5])
// ```
@lang("mut_view")
@unsafe_guarantee(Sendable, Shareable)
define MutView[T] scoped struct [
	_data: ptr[T],
	_len: int,
]

// Returns the number of elements in the view.
bind MutView[T].len = fn(self) int: self._len

// Reports whether the view has no elements.
bind MutView[T].is_empty = fn(self) bool: self._len == 0

// Returns a pointer to the first element, for `unsafe` code.
bind MutView[T].as_ptr = fn(self) ptr[T]: self._data

// Returns a copy of the element at `idx`, or `none` if out of bounds.
bind MutView[T].get = fn(self, idx: int) ?T: {
	if(idx < 0 or idx >= self._len): func <- none
	unsafe self._data[idx].copy()
}

// Returns a copy of the element at `idx`, like [`MutView.get`], for an index known to be valid.
//
// # Panics
// If `idx < 0` or `idx >= len` (attributed to the caller).
@track_caller
bind MutView[T].must_get = fn(self, idx: int) T: {
	if(idx < 0 or idx >= self._len):
		panic("MutView.must_get: index $idx out of bounds for length ${self._len}")
	unsafe self._data[idx].copy()
}

// Exchanges the elements at indexes `i` and `j`.
//
// # Panics
// If either index is out of range (attributed to the caller).
@track_caller
bind MutView[T].swap = fn(&self, i: int, j: int): {
	if(i < 0 or i >= self._len): panic("MutView.swap: index $i out of bounds for length ${self._len}")
	if(j < 0 or j >= self._len): panic("MutView.swap: index $j out of bounds for length ${self._len}")
	if(i == j): func <-
	unsafe {
		let a = ptr_read(ptr_add(self._data, i))
		let b = ptr_read(ptr_add(self._data, j))
		ptr_write(ptr_add(self._data, i), own b)
		ptr_write(ptr_add(self._data, j), own a)
	}
}

// Returns a new list with copies of the view's elements.
bind MutView[T].to_list = fn(self) [T]: {
	let out: List[T] = List[T].with_capacity(self._len)
	for(i in 0..self._len): out.push(unsafe self._data[i].copy())
	out
}

// Splits the view into its first `mid` elements and the rest.
//
// # Panics
// If `mid < 0` or `mid > len` (attributed to the caller).
@track_caller
bind MutView[T].split_at_mut = fn(&self, mid: int) scoped +[MutView[T], MutView[T]]: {
	if(mid < 0 or mid > self._len): panic("split_at_mut: $mid is out of range for length ${self._len}")
	_split_views(self._data, self._len, mid)
}

// Returns an iterator over views of `size` elements each; the last may be shorter.
//
// # Panics
// If `size <= 0` (attributed to the caller).
@track_caller
bind MutView[T].chunks_mut = fn(&self, size: int) scoped MutChunks[T]: {
	if(size <= 0): panic("chunks_mut: size must be positive, got $size")
	MutChunks[T][_data: self._data, _len: self._len, _size: size]
}

// Having a destructor keeps a view from being copied, which would give two views of one element.
bind MutView[T].drop = fn(&self): {}

// Splits the list into views of its first `mid` elements and the rest.
//
// # Panics
// If `mid < 0` or `mid > len` (attributed to the caller).
@track_caller
bind List[T].split_at_mut = fn(&self, mid: int) scoped +[MutView[T], MutView[T]]: {
	if(mid < 0 or mid > self.len): panic("split_at_mut: $mid is out of range for length ${self.len}")
	_split_views(self._data_mut(), self.len, mid)
}

// Returns an iterator over views of `size` elements each; the last may be shorter.
//
// # Panics
// If `size <= 0` (attributed to the caller).
@track_caller
bind List[T].chunks_mut = fn(&self, size: int) scoped MutChunks[T]: {
	if(size <= 0): panic("chunks_mut: size must be positive, got $size")
	MutChunks[T][_data: self._data_mut(), _len: self.len, _size: size]
}

// Splits the array into views of its first `mid` elements and the rest.
//
// # Panics
// If `mid < 0` or `mid > len` (attributed to the caller).
@track_caller
bind Array[T].split_at_mut = fn(&self, mid: int) scoped +[MutView[T], MutView[T]]: {
	if(mid < 0 or mid > self.len): panic("split_at_mut: $mid is out of range for length ${self.len}")
	_split_views(self.data, self.len, mid)
}

// Returns an iterator over views of `size` elements each; the last may be shorter.
//
// # Panics
// If `size <= 0` (attributed to the caller).
@track_caller
bind Array[T].chunks_mut = fn(&self, size: int) scoped MutChunks[T]: {
	if(size <= 0): panic("chunks_mut: size must be positive, got $size")
	MutChunks[T][_data: self.data, _len: self.len, _size: size]
}

bind _split_views[T] = fn(data: ptr[T], len: int, mid: int) +[MutView[T], MutView[T]]:
	+[MutView[T][_data: data, _len: mid], MutView[T][_data: unsafe ptr_add(data, mid), _len: len - mid]]

// The [`Iterator`] of views returned by `chunks_mut`.
@unsafe_guarantee(Sendable, Shareable)
define MutChunks[T] scoped struct [
	_data: ptr[T],
	_len: int,
	_size: int,
]

// Returns the next view, or `none` when no elements are left.
bind MutChunks[T].next = fn(&self) ?MutView[T]: {
	if(self._len == 0): func <- none
	let n = if(self._size < self._len): self._size else: self._len
	let view = MutView[T][_data: self._data, _len: n]
	self._data = unsafe ptr_add(self._data, n)
	self._len -= n
	view
}

// Keeps the iterator from being copied, like [`MutView.drop`].
bind MutChunks[T].drop = fn(&self): {}
