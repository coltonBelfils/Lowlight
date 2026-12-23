---
title: Unsafe code and C
summary: Raw pointers and memory, packed structs, foreign functions, and keeping unsafe code safe.
order: 22
group: Working with code
---

# Unsafe code and C

Lowlight's safety rules are checked by the compiler. A few operations can't be checked: following a raw pointer, managing memory by hand, and calling C. Those are marked `unsafe`, and they are the only places where memory errors are possible.

Pointers and everything that works on them are in the package `std/raw`. Most programs never import it: a [`Ref`](/guides/memory.html) refers to a value that lives elsewhere, a `SliceRef` changes part of a list, and `sync.Mutex` and `sync.Atomic` share values between threads, all without `unsafe`.

## `unsafe` is an expression prefix

`unsafe` applies to one expression or one block:

```lowlight
import "std/raw"

bind main = fn(): {
	let x = 41
	let p = unsafe raw.addr_of(x)
	unsafe { *p = 42 }
	println(x)
	let total = unsafe {
		let q = raw.alloc[int](3)
		for(i in 0..3): q.add(i).write(i * 10)
		let t = q[1] + q[2]
		raw.free(q)
		t
	}
	println(total)
}
```

```output
42
30
```

Keeping `unsafe` tight makes it easy to find and review: search for `unsafe` and you have every place that needs extra care.

## Raw pointers

`raw.Ptr[T]` is an address, or null: plain, copyable, never freed automatically. In `unsafe` code:

| Operation | Meaning |
|---|---|
| `*p` · `p[i]` | the value at `p`, or `i` elements further on: read it, change it, assign to it |
| `p.read()` · `p.write(v)` | move a value out of memory, or into memory that holds none |
| `p.add(n)` | the address `n` elements further on |
| `p.cast[U]()` · `p.addr()` | the same address as another type; the address as a number |
| `p.is_null()` · `raw.null[T]()` | a null check; a null pointer |
| `raw.addr_of(place)` | the address of a variable, field, or element |

Assigning to `*p` destroys the value it replaces, like any assignment. Memory you just allocated holds no value yet, so fill it with `p.write(v)`.

## Raw memory

| Operation | Does |
|---|---|
| `raw.Buffer[T].new(n)` | makes room for `n` values and frees it when destroyed; `ptr()` is its address, `resize(n)` changes its size |
| `raw.alloc[T](n)` · `raw.alloc_uninit[T](n)` | allocate room for `n` values by hand, zeroed or uninitialized |
| `raw.realloc(p, n)` · `raw.free(p)` | resize and free |
| `raw.copy_bytes(to, from, n)` · `raw.zero_bytes(p, n)` · `raw.fill_bytes(p, b, n)` | bulk memory operations |
| `raw.atomic_load(p, order)` · `raw.atomic_store(p, v, order)` · `raw.atomic_add(p, v, order)` · … | atomic operations, with an `Ordering` such as `_.seq_cst` (short for `Ordering.seq_cst`) |
| `type.size_of[T]()` · `type.align_of[T]()` · `type.is_plain[T]()` | layout queries (safe, and need no import) |

Freeing memory doesn't destroy the values in it, and neither does destroying a `raw.Buffer`. Store only plain values there, or move the others out with `read` first.

## Data layout

Structs are laid out in field order with C alignment rules, so a Lowlight struct of C-compatible fields matches the equivalent C struct. `define packed Name struct [...]` removes padding for binary formats and hardware registers.

## Calling C

```lowlight
extern "math.h"
extern cbrt: fn(x: f64) f64

bind main = fn(): println(unsafe cbrt(27.0))
```

```output
3
```

- `extern "header.h"` includes a C header; `extern name: fn(params) Ret` declares a function.
- `extern name as alias: ...` gives it a different Lowlight name.
- Parameter and return types should be plain types that match the C declaration exactly: `i32` for C `int`, `u64` for `size_t` on 64-bit systems, `raw.Ptr[u8]` for `char *`, `f64` for `double`.
- Pass Lowlight strings as `raw.c_str(s)`; the pointer is valid while the string is alive and unchanged. `raw.string_at(p)` copies a C string into a Lowlight one.
- A parameter that C writes one value through can be a borrow, `x: &int`, instead of a pointer. It needs no `std/raw`.
- C variadic functions (`printf`) can't be declared; wrap them in a fixed-parameter C function.
- Link libraries with `c_libs` in the manifest's `[build]` or `[target.*]` tables.

## Writing safe wrappers

The goal is that code using your package never writes `unsafe`. Wrap each foreign or raw operation in a function with a safe signature, and make sure it is correct for every possible input:

```lowlight fragment
extern "unistd.h"
extern getpid as c_getpid: fn() i32

// Returns the operating system's id for this process.
bind process_id = fn() int: int(unsafe c_getpid())
```

Checklist for a wrapper:

- Every pointer passed to C is valid for as long as C uses it.
- Every allocation is freed exactly once, on every path, including early returns.
- Sizes passed to C match the buffers.
- Failures C reports through return codes or `errno` become a `Result` or an optional.
- Resources that need cleanup (file descriptors, handles) live in a struct with a `drop` method, so cleanup happens automatically.

## Testing unsafe code

`lowlight test` checks every test for leaked heap allocations, and the compiler's own test suite builds with AddressSanitizer. Write tests that exercise every path through your wrappers, including error paths.

For the complete rules, see [chapter 10 of the specification](/spec/unsafe-code-and-foreign-functions.html).
