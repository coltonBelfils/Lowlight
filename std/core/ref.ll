// std/core/ref — [`Ref[T]`], a reference to a value, and [`Pointer[T]`], which makes a type one.

// Types whose values can be used like the value they point at. For a pointer `r` to a T, `r.field`,
// `r.method()`, `r[i]` and `for(x in r)` read and change that T, and `r` stands for it wherever a T is
// needed: `r + 1`, `let n: int = r`, an argument of type `T`, or `&r` for one of type `&T`. Where the
// pointer itself would fit too, `*r` is the T: `let n = *r`, `*r = v`. A method that the pointer type
// itself declares comes before the T's method of the same name.
//
// The implementing type must be marked `@unsafe_guarantee(Pointer)`: the compiler can't check that the
// address is good, or that `target` changes nothing. Only the compiler and the type's own package may
// call `target`.
//
// # Example
// ```lowlight
// @unsafe_guarantee(Pointer)
// define Handle[T] scoped struct [_at: Ptr[T]]
//
// bind Handle[T].target = fn(self) Ptr[T]: self._at
// ```
@lang("pointer")
define Pointer[T] interface [
	// Returns the address of the value. It must hold a T, and stay at that address, for as long as
	// the pointer can be used.
	target: fn(self) Ptr[T],
]

// A reference to a T that lives elsewhere, such as in an [`Arena`]. It is used like the T itself, and
// changing it changes that T for everyone who refers to it. Copying a `Ref[T]` copies the reference;
// `r.copy()` copies the T.
//
// A `Ref[T]` always points at a live value: it can't outlive what it was made from. One that may be
// missing is a `?Ref[T]`.
@unsafe_guarantee(Pointer)
define Ref[T] scoped struct [_at: Ptr[T]]

const Ref[T].target = fn(self) Ptr[T]: self._at

// Reports whether both refer to the same value, at the same address.
const Ref[T].eq = fn(self, other: Ref[T]) bool: self._at == other._at

// Hashes the address, so that references can be map keys and set elements.
bind Ref[T].hash = fn(self) u64: self._at.hash()

//! `&place` as a value is a call of this.
@lang("ref_to")
const _ref_to[T] = fn(place: &T) scoped(place) Ref[T]: Ref[T][_at: unsafe addr_of(place)]
