---
title: "Tutorial: calling C"
nav: Calling C
summary: Declare C functions, pass strings and buffers across the boundary, and wrap unsafe calls in safe functions.
order: 5
group: Tutorials
---

# Tutorial: calling C

Lowlight calls C functions directly, with no wrapper generator and no runtime cost. In this tutorial you'll use a few functions from the C standard library and learn the pattern for using C safely: keep each `unsafe` operation small, and wrap it in a function that safe code can call.

## 1. Declare and call

Declare a C function with `extern`, giving its Lowlight signature. Name the header that declares it with `extern "header.h"`:

```lowlight
extern "stdlib.h"
extern abs as c_abs: fn(n: i32) i32

bind main = fn(): {
	let n = unsafe c_abs(-42)
	println(n)
}
```

```output
42
```

- `as c_abs` gives the function a Lowlight name, avoiding a clash with the built-in `abs`.
- Every call to a C function is `unsafe`, because the compiler cannot check what it does. `unsafe` prefixes the one expression that needs it.
- C's `int` is `i32` in Lowlight. Use the exact sized types that match the C declaration.

## 2. Strings

C strings are pointers to NUL-terminated bytes. The package `std/raw` has the pointer type, `raw.Ptr[T]`, and `raw.c_str(s)`, which gives the address of a Lowlight string's bytes. It is valid as long as the string is alive and unchanged:

```lowlight
import "std/raw"

extern "string.h"
extern strlen: fn(s: raw.Ptr[u8]) u64

bind c_length = fn(s: string) int: int(unsafe strlen(raw.c_str(s)))

bind main = fn(): {
	println(c_length("hello"))
	println(c_length(""))
}
```

```output
5
0
```

`c_length` is a **safe wrapper**: callers pass an ordinary string and get an `int`, and the only `unsafe` expression is inside. That's the pattern to follow. Keep `unsafe` at the edge of your program, in small functions whose safety you can check by reading them.

## 3. Buffers

When C writes into memory you provide, use a `raw.Buffer`, which frees it for you:

```lowlight
import "std/raw"

extern "string.h"
extern strcpy: fn(dst: raw.Ptr[u8], src: raw.Ptr[u8]) raw.Ptr[u8]
extern strcat: fn(dst: raw.Ptr[u8], src: raw.Ptr[u8]) raw.Ptr[u8]

bind c_join = fn(a: string, b: string) string: {
	let buf = raw.Buffer[u8].new(a.len() + b.len() + 1)
	let _ = unsafe strcpy(buf.ptr(), raw.c_str(a))
	let _ = unsafe strcat(buf.ptr(), raw.c_str(b))
	unsafe raw.string_at(buf.ptr())
}

bind main = fn(): println(c_join("hello, ", "world"))
```

```output
hello, world
```

- `raw.Buffer[u8].new(n)` makes room for `n` bytes, and `buf.ptr()` is their address, a `raw.Ptr[u8]`. The room must be big enough for what C writes, including the zero byte at the end: C doesn't check.
- `raw.string_at(p)` copies a C string into a Lowlight string, so the result doesn't depend on the buffer, which is freed at the end of the function.
- `raw.alloc[u8](n)` and `raw.free(p)` do the same by hand, for memory that has to outlive the function. Nothing frees that memory automatically: that is what makes it raw.
- `let _ = ...` explicitly discards the pointer that `strcpy` and `strcat` return.

C **variadic** functions such as `printf` and `snprintf` cannot be declared with `extern`: their calling convention differs from fixed-parameter functions on several platforms. Wrap them in a small C function with fixed parameters, or use the Lowlight standard library (`std/strfmt` formats numbers).

## 4. Linking libraries

Functions outside the C standard library need their library linked. In a project, list it in the manifest:

```toml
[build]
c_libs = ["z"]

[target.linux]
c_libs = ["m"]
```

For a one-off build, pass flags through the C compiler with `--cc` and environment variables, or put the declarations in a package that your project imports.

## 5. What `unsafe` does and doesn't promise

Inside an `unsafe` expression, you take responsibility for:

- pointers being valid, aligned, and pointing to live memory of the right type;
- memory allocated with `raw.alloc` being freed exactly once;
- C functions being called according to their documentation.

Everything outside `unsafe` keeps Lowlight's guarantees. A wrapper like `c_length` is safe only if its `unsafe` part is correct for **every** input, which is why wrappers should be small enough to verify by reading.

Read [Unsafe code and C](/guides/unsafe-ffi.html) for pointers, packed structs, and more of what `std/raw` offers.
