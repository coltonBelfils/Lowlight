// std/raw/cell — Changing a value through a read-only borrow ([`Cell`]).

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
// import "std/raw"
//
// define Counter struct [_hits: raw.Cell[int]]
// bind Counter.hit = fn(self): unsafe { *self._hits.get() += 1 }
// ```
@lang("raw_cell")
@unsafe_guarantee(Sendable when T: Sendable)
define Cell[T] struct [_p: Ptr[T]]

// Moves `value` into a new cell.
bind Cell[T].new = fn(value: own T) Cell[T]: unsafe {
	let p = alloc_uninit[T](1)
	p.write(own value)
	Cell[T][_p: p]
}

// Returns a pointer to the value, valid until the cell is destroyed or emptied by [`into_inner`].
bind Cell[T].get = fn(self) Ptr[T]: self._p

// Destroys the cell and returns its value.
bind Cell[T].into_inner = fn(own self) T: unsafe {
	let cell = own self
	let value = cell._p.read()
	free(cell._p)
	cell._p = null[T]()
	value
}

bind Cell[T].drop = fn(&self): unsafe {
	if(not self._p.is_null()): {
		let _ = self._p.read()
		free(self._p)
	}
}
