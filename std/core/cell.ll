// std/core/cell — Interior mutability for `unsafe` code ([`RawCell`]).

// A value that `unsafe` code may change through a read-only borrow.
//
// This is the only legal way to do that; locks and atomics are built on it. It does no locking, so
// it is not `Shareable`: a type that wraps one and synchronizes access to it says so with
// `@unsafe_guarantee(Shareable when T: Sendable)`.
//
// The value has its own heap allocation, so its address stays the same when the cell moves.
//
// # Example
// ```lowlight
// define Counter struct [_hits: RawCell[int]]
// bind Counter.hit = fn(self): unsafe { *self._hits.get() += 1 }
// ```
@lang("raw_cell")
@unsafe_guarantee(Sendable when T: Sendable)
define RawCell[T] struct [_p: ptr[T]]

// Moves `value` into a new cell.
bind RawCell[T].new = fn(value: own T) RawCell[T]: unsafe {
	let p = alloc_raw[T](1)
	ptr_write(p, own value)
	RawCell[T][_p: p]
}

// Returns a pointer to the value, valid until the cell is destroyed or emptied by [`into_inner`].
bind RawCell[T].get = fn(self) ptr[T]: self._p

// Destroys the cell and returns its value.
bind RawCell[T].into_inner = fn(own self) T: unsafe {
	let cell = own self
	let value = ptr_read(cell._p)
	free_raw(cell._p)
	cell._p = null_ptr[T]()
	value
}

bind RawCell[T].drop = fn(&self): unsafe {
	if(not is_null(self._p)): {
		let _ = ptr_read(self._p)
		free_raw(self._p)
	}
}
