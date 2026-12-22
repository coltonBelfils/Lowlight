// examples/unsafe_and_ffi.ll
// Showcases Lowlight's low-level systems capabilities:
// - `define packed` binary wire-header layout (`size_of` / `align_of`)
// - Explicit `unsafe { ... }` blocks with typed raw pointers (`raw.Ptr[T]`)
// - `raw.alloc`, `raw.Ptr.write`, `raw.Ptr.read`, `raw.Ptr.add`, `raw.Ptr.cast`, `raw.copy_bytes`, `raw.zero_bytes`, `raw.free`
// - Pure Lowlight raw byte-buffer operations (`raw.strlen` / `raw.compare_bytes`)
// - Direct C ABI FFI (`extern "string.h"`, `extern strlen as c_strlen`, `extern memcmp as c_memcmp`, `extern "stdlib.h"`, `extern abs as c_abs`)

import "std/raw"

extern "string.h"
extern strlen as c_strlen: fn(s: raw.Ptr[u8]) u64
extern memcmp as c_memcmp: fn(a: raw.Ptr[u8], b: raw.Ptr[u8], n: u64) i32
extern "stdlib.h"
extern abs as c_abs: fn(x: i32) i32

define packed WireHeader struct [
	magic: u16,
	version: u8,
	flags: u8,
	payload_len: u32,
]

bind checksum_bytes = fn(buf: raw.Ptr[u8], count: int) u32:
	unsafe {
		let sum: u32 = 0
		for(i in 0..count): {
			let b = *buf.add(i)
			sum = sum << 3 ^ u32(b)
		}
		sum
	}

bind main = fn(): {
	// 1. Packed wire layout verification: 2 + 1 + 1 + 4 == 8 bytes exact, alignment == 1!
	assert(type.size_of[WireHeader]() == 8)
	assert(type.align_of[WireHeader]() == 1)

	// 2. Manual raw buffer serialization & deserialization inside `unsafe`
	let payload = "LOWLIGHT_PACKET"
	let total_len = type.size_of[WireHeader]() + payload.len()

	unsafe {
		let raw_buf = raw.alloc[u8](total_len)
		raw.zero_bytes(raw_buf, total_len)

		let hdr_ptr = raw_buf.cast[WireHeader]()
		let hdr = WireHeader[
			magic: 0x4C4C,
			version: 1,
			flags: 0x07,
			payload_len: u32(payload.len()),
		]
		hdr_ptr.write(hdr)

		let body_ptr = raw_buf.add(type.size_of[WireHeader]())
		raw.copy_bytes(body_ptr, raw.c_str(payload), payload.len())

		// Read back header & verify both pure-Lowlight and libc `extern` FFI `strlen` / `memcmp`
		let decoded = hdr_ptr.read()
		assert(decoded.magic == u16(0x4C4C))
		assert(decoded.version == u8(1))
		assert(decoded.flags == u8(0x07))
		assert(int(decoded.payload_len) == payload.len())

		let ll_len = raw.strlen(raw.c_str(payload))
		let ffi_len = int(c_strlen(raw.c_str(payload)))
		assert(ll_len == payload.len() and ffi_len == payload.len())
		assert(raw.compare_bytes(body_ptr, raw.c_str(payload), ll_len) == i32(0))
		assert(c_memcmp(body_ptr, raw.c_str(payload), u64(ffi_len)) == i32(0))
		assert(c_abs(i32(-42)) == i32(42))

		let csum = checksum_bytes(raw_buf, total_len)
		assert(csum > u32(0))

		raw.free(raw_buf)
		println(
			"unsafe_and_ffi: WireHeader=${type.size_of[WireHeader]()}B, payload=${ffi_len}B, checksum=$csum, c_abs(-42)=${c_abs(i32(-42))}"
		)
	}
}
