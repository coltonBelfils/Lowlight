// std/raw — Direct access to memory: pointers, allocation, atomics, and what C code needs.
//
// Everything here can break the rules the rest of the language keeps, so using it takes both
// `import "std/raw"` and `unsafe`. Most programs never need it. To refer to a value that lives
// elsewhere, use a [`Ref`]; to change part of a list, a [`MutView`]; to share a value between threads,
// `sync.Mutex` or `sync.Atomic`.
//
// The usual place for it is inside a type that keeps what it does with memory to itself and offers
// safe methods, as the collections and locks of the standard library do.

// The address of a T, or null. It says nothing about who owns the value, whether it is still there,
// or whether anyone else is using it.
//
// `*p` is the value itself and `p[i]` is `*p.add(i)`; both can be read, changed and assigned.
//
// # Example
// ```lowlight
// import "std/raw"
//
// bind main = fn(): unsafe {
// 	let p = raw.alloc[int](2)
// 	p.write(1)
// 	p.add(1).write(2)
// 	println(p[0] + p[1])
// 	raw.free(p)
// }
// ```
@lang("ptr")
define Ptr[T] struct []

// Returns the address `count` elements further on, or further back if it is negative. The result must
// lie in the same allocation, or just after its end.
@lang("ptr.add")
const Ptr[T].add = fn(self, count: int) Ptr[T]: unsafe self.add(count)

// Returns the same address as a pointer to a U.
@lang("ptr.cast")
const Ptr[T].cast[U] = fn(self) Ptr[U]: unsafe self.cast[U]()

// Returns the address as a number. [`from_addr`] is the opposite.
@lang("ptr.addr")
const Ptr[T].addr = fn(self) u64: unsafe self.addr()

// Reports whether the pointer is null, the address of nothing.
@lang("ptr.is_null")
const Ptr[T].is_null = fn(self) bool: unsafe self.is_null()

// Moves the value out. The memory counts as empty afterwards: reading it again would give a second
// owner of the same value.
@lang("ptr.read")
const Ptr[T].read = fn(self) T: unsafe self.read()

// Moves `value` into memory that holds no value yet. Nothing is destroyed; to replace a value that is
// there, assign to `*p`.
@lang("ptr.write")
const Ptr[T].write = fn(self, value: own T): unsafe self.write(own value)

// Returns a null pointer.
@lang("raw.null")
const null[T] = fn() Ptr[T]: unsafe null[T]()

// Returns a pointer to the address `addr`, as [`Ptr.addr`] or a system call gave it.
@lang("raw.from_addr")
const from_addr[T] = fn(addr: u64) Ptr[T]: unsafe from_addr[T](addr)

// Returns the address of a variable, field, or element. It is good for as long as the value stays
// where it is: moving the value, or growing the list it is in, leaves it behind.
@lang("raw.addr_of")
const addr_of[T] = fn(place: T) Ptr[T]: unsafe addr_of(place)

// Returns a reference to the value at `p`. The caller promises that the value stays there for as long
// as the reference can be used.
@lang("raw.ref_at")
bind ref_at[T] = fn(p: Ptr[T]) ref[T]: unsafe ref_at(p)

// Returns a read-only reference to the value at `p`. The caller promises that the value stays there,
// unchanged, for as long as the reference can be used.
@lang("raw.view_at")
bind view_at[T] = fn(p: Ptr[T]) view[T]: unsafe view_at(p)
