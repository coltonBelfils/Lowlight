// std/core/bytes — Numbers in byte slices.
//
// `[u8]` and `SliceRef[u8]` read integers and floats at any position, and a `SliceRef[u8]` writes them.
// `_le` puts the least significant byte first (little-endian), `_be` the most significant (big-endian).
//
// # Example
// ```lowlight
// let header = [u8(0), u8(0), u8(0), u8(0), u8(0), u8(0)]
// {
// 	let out = &header[..]
// 	out.write_be(0, u16(0x0102))
// 	out.write_le(2, i32(-2))
// }
// println(header)    // [1, 2, 254, 255, 255, 255]
// assert(header.read_be[u16](0) == u16(258))
// assert(header.read_le[i32](2) == i32(-2))
// ```

// Reads an integer or float that starts at the byte `at`, with the least significant byte first.
//
// # Panics
// If it doesn't fit between `at` and the end (attributed to the caller).
@track_caller
bind List[T].read_le[N] = fn(self, at: int) N: _read_number[T, N](self.data, self.len, at, false)

// Reads an integer or float that starts at the byte `at`, with the most significant byte first.
//
// # Panics
// If it doesn't fit between `at` and the end (attributed to the caller).
@track_caller
bind List[T].read_be[N] = fn(self, at: int) N: _read_number[T, N](self.data, self.len, at, true)

// Reads an integer or float that starts at the byte `at`, with the least significant byte first.
//
// # Panics
// If it doesn't fit between `at` and the end (attributed to the caller).
@track_caller
bind SliceRef[T].read_le[N] = fn(self, at: int) N:
	_read_number[T, N](self._data, self._len, at, false)

// Reads an integer or float that starts at the byte `at`, with the most significant byte first.
//
// # Panics
// If it doesn't fit between `at` and the end (attributed to the caller).
@track_caller
bind SliceRef[T].read_be[N] = fn(self, at: int) N:
	_read_number[T, N](self._data, self._len, at, true)

// Writes the integer or float `value` over the bytes from `at` on, with the least significant byte first.
//
// # Panics
// If it doesn't fit between `at` and the end (attributed to the caller).
@track_caller
bind SliceRef[T].write_le[N] = fn(&self, at: int, value: N):
	_write_number[T, N](self._data, self._len, at, value, false)

// Writes the integer or float `value` over the bytes from `at` on, with the most significant byte first.
//
// # Panics
// If it doesn't fit between `at` and the end (attributed to the caller).
@track_caller
bind SliceRef[T].write_be[N] = fn(&self, at: int, value: N):
	_write_number[T, N](self._data, self._len, at, value, true)

@track_caller
bind _read_number[T, N] = fn(data: Ptr[T], len: int, at: int, big: bool) N: {
	comptime if(not _is_byte[T]()): comp.compile_error(
		"can only read numbers from bytes (`u8`), not from `${comp.type_name[T]()}` elements"
	)
	comptime if(not _is_number[N]()): comp.compile_error(
		"can only read integers and floats from bytes, not `${comp.type_name[N]()}`"
	)
	let size = type.size_of[N]()
	if(at < 0 or at > len - size): panic("cannot read $size bytes at $at: the length is $len")
	let out = N(0)
	_copy_ordered(unsafe addr_of(out).cast[u8](), unsafe data.add(at).cast[u8](), size, big)
	out
}

@track_caller
bind _write_number[T, N] = fn(data: Ptr[T], len: int, at: int, value: N, big: bool): {
	comptime if(not _is_byte[T]()): comp.compile_error(
		"can only write numbers to bytes (`u8`), not to `${comp.type_name[T]()}` elements"
	)
	comptime if(not _is_number[N]()): comp.compile_error(
		"can only write integers and floats to bytes, not `${comp.type_name[N]()}`"
	)
	let size = type.size_of[N]()
	if(at < 0 or at > len - size): panic("cannot write $size bytes at $at: the length is $len")
	let from = value
	_copy_ordered(unsafe data.add(at).cast[u8](), unsafe addr_of(from).cast[u8](), size, big)
}

//! Copies the bytes of a number between memory, which has the target's byte order, and `big` or little order.
@inline
bind _copy_ordered = fn(to: Ptr[u8], from: Ptr[u8], size: int, big: bool): {
	let native = comptime if(comp.TARGET.endian == comp.Endian.big): big else: not big
	if(native): unsafe copy_bytes(to, from, size)
	else:
		for(i in 0..size):
			unsafe {
				to[i] = from[size - 1 - i]
			}
}

@comptime_only
const _is_byte[T] = fn() bool:
	comp.kind_of[T]() == comp.TypeKind.primitive_kind and comp.type_name[T]() == "u8"

//! Other plain types have bit patterns that aren't valid.
@comptime_only
const _is_number[N] = fn() bool: {
	let name = comp.type_name[N]()
	comp.kind_of[N]() == comp.TypeKind.primitive_kind and name != "bool" and name != "char" and name != "void"
}
