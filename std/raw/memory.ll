// std/raw/memory — Allocating, freeing and filling memory.

// Allocates room for `count` values of type T, with every byte zero. [`free`] releases it; nothing
// else does.
//
// # Panics
// If there isn't enough memory, or `count` is negative.
@lang("raw.alloc")
const alloc[T] = fn(count: int) Ptr[T]: unsafe alloc[T](count)

// Like [`alloc`], but whatever was in the memory before is still in it.
@lang("raw.alloc_uninit")
const alloc_uninit[T] = fn(count: int) Ptr[T]: unsafe alloc_uninit[T](count)

// Makes the allocation at `p` hold `count` values, keeping the bytes that fit, and returns where it is
// now. The old address must not be used again.
@lang("raw.realloc")
const realloc[T] = fn(p: Ptr[T], count: int) Ptr[T]: unsafe realloc(p, count)

// Releases memory from [`alloc`], [`alloc_uninit`] or [`realloc`]. The values in it are not destroyed;
// move them out with [`Ptr.read`] first. Freeing a null pointer does nothing.
@lang("raw.free")
const free[T] = fn(p: Ptr[T]): unsafe free(p)

// Copies `count` bytes from `from` to `to`. The two may overlap.
@lang("raw.copy_bytes")
const copy_bytes = fn(to: Ptr[u8], from: Ptr[u8], count: int): unsafe copy_bytes(to, from, count)

// Sets `count` bytes at `to` to zero.
@lang("raw.zero_bytes")
const zero_bytes = fn(to: Ptr[u8], count: int): unsafe zero_bytes(to, count)

// Sets `count` bytes at `to` to `value`.
@lang("raw.fill_bytes")
const fill_bytes = fn(to: Ptr[u8], value: u8, count: int): unsafe fill_bytes(to, value, count)
