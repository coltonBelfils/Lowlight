// std/raw/c — Exchanging strings, functions and system calls with C.

// Returns the address of the bytes of `s`, which end with a zero byte. It is good for as long as `s`
// is there and isn't changed.
@lang("raw.c_str")
bind c_str = fn(s: string) Ptr[u8]: unsafe c_str(s)

// Copies the zero-terminated C string at `s` into a new string. A null pointer gives `""`.
const string_at = fn(s: Ptr[u8]) string: unsafe string_from(s, strlen(s))

// Copies `count` bytes at `data` into a new string. A null pointer or a `count` of 0 or less gives `""`.
const string_from = fn(data: Ptr[u8], count: int) string: {
	if(count <= 0 or unsafe data.is_null()): func <- ""
	let out = ""
	out._push_bytes(data, count)
	out
}

// Adds the `count` bytes at `data` to the end of `to`. They may be bytes of `to` itself.
//
// # Panics
// If the new length would not fit in an `int`.
const push_bytes = fn(to: &string, data: Ptr[u8], count: int): to._push_bytes(data, count)

// Returns the number of bytes before the zero that ends the C string at `s`, or 0 for a null pointer.
const strlen = fn(s: Ptr[u8]) int: unsafe {
	if(s.is_null()): func <- 0
	let n = 0
	for(s[n] != u8(0)): n += 1
	n
}

// Compares the first `count` bytes at `a` and `b`. Returns -1 if `a` comes first, 0 if they are the
// same, and 1 if `b` comes first.
const compare_bytes = fn(a: Ptr[u8], b: Ptr[u8], count: int) i32: unsafe {
	for(i in 0..count): {
		if(a[i] < b[i]): func <- i32(-1)
		if(a[i] > b[i]): func <- i32(1)
	}
	i32(0)
}

// Returns the C function at address `p`, such as one from `dlsym` or a C struct. F is its type, an
// `extern fn(...)`, and nothing checks that it is the right one.
@lang("raw.fn_at")
bind fn_at[F] = fn(p: Ptr[u8]) F: unsafe fn_at[F](p)

// Returns the address of `f`, an `extern fn`.
@lang("raw.fn_addr")
bind fn_addr[F] = fn(f: F) u64: unsafe fn_addr(f)

// Makes system call `number` with up to six arguments; leave out the ones it doesn't take. Returns its
// result, or `-errno` if it failed, on every platform. The numbers differ between operating systems
// and processors, and macOS may change them.
@lang("raw.syscall")
bind syscall = fn(number: int, a1: int, a2: int, a3: int, a4: int, a5: int, a6: int) int:
	unsafe syscall(number, a1, a2, a3, a4, a5, a6)
