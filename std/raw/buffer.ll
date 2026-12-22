// std/raw/buffer — Memory that frees itself ([`Buffer`]).

// Room for a number of values, for building a collection. It frees the memory when it is destroyed.
//
// It doesn't know which of its slots hold a value. The type that uses it has to: it fills a slot with
// `write` and, before the buffer goes, takes every value out again with `read`. Otherwise they are
// never destroyed.
//
// # Example
// ```lowlight
// import "std/raw"
//
// define Stack[T] struct [_items: raw.Buffer[T], _len: int]
//
// bind Stack[T].new = fn() Stack[T]: Stack[T][_items: raw.Buffer[T].new(0), _len: 0]
//
// bind Stack[T].push = fn(&self, value: own T): {
// 	if(self._len == self._items.cap()): self._items.resize(self._len * 2 + 4)
// 	unsafe self._items.ptr().add(self._len).write(own value)
// 	self._len += 1
// }
//
// bind Stack[T].pop = fn(&self) ?T: {
// 	if(self._len == 0): func <- none
// 	self._len -= 1
// 	unsafe self._items.ptr().add(self._len).read()
// }
//
// bind Stack[T].drop = fn(&self): { while(self._len > 0): { let _ = self.pop() } }
// ```
@unsafe_guarantee(Sendable, Shareable)
define Buffer[T] struct [
	// Null when there is no room.
	_data: Ptr[T],
	_cap: int,
]

// Creates a buffer with room for `cap` values, all of its slots empty. With 0 it allocates nothing.
//
// # Panics
// If there isn't enough memory, or `cap` is negative.
@track_caller
const Buffer[T].new = fn(cap: int) Buffer[T]:
	Buffer[T][_data: unsafe (if(cap == 0): null[T]() else: alloc_uninit[T](cap)), _cap: cap]

// Returns how many values there is room for.
const Buffer[T].cap = fn(self) int: self._cap

// Returns the address of the first slot, or null if there is no room. It is good until the buffer is
// resized or destroyed; moving the buffer doesn't matter.
const Buffer[T].ptr = fn(self) Ptr[T]: self._data

// Makes room for `cap` values, keeping what is in the slots that remain. Values in slots that are cut
// off are not destroyed.
//
// # Panics
// If there isn't enough memory, or `cap` is negative.
@track_caller
const Buffer[T].resize = fn(&self, cap: int): unsafe {
	if(cap == self._cap): func <-
	if(cap == 0): {
		free(self._data)
		self._data = null[T]()
	} else: self._data = if(self._cap == 0): alloc_uninit[T](cap) else: realloc(self._data, cap)
	self._cap = cap
}

const Buffer[T].drop = fn(&self): unsafe free(self._data)

@test("Buffer")
bind test_buffer = fn(): unsafe {
	let b = Buffer[string].new(0)
	assert(b.cap() == 0 and b.ptr().is_null())
	b.resize(2)
	b.ptr().write("a".copy())
	b.ptr().add(1).write("b".copy())
	b.resize(100)
	let moved = own b
	assert(moved.cap() == 100 and moved.ptr()[0] == "a" and moved.ptr()[1] == "b")
	{ let _ = moved.ptr().add(1).read() }
	moved.resize(1)
	assert(moved.ptr()[0] == "a")
	{ let _ = moved.ptr().read() }
	moved.resize(0)
	assert(moved.cap() == 0 and moved.ptr().is_null())
}
