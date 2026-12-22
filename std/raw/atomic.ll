// std/raw/atomic — Reading and changing shared memory in one indivisible step.
//
// `sync.Atomic[T]` offers the same operations on a value of its own, and is safe. The [`Ordering`] has
// to be written out, as in `Ordering.seq_cst`: the compiler has to know it.

// Reads the integer, `bool` or pointer at `p`.
@lang("raw.atomic_load")
bind atomic_load[T] = fn(p: Ptr[T], order: Ordering) T: unsafe atomic_load(p, order)

// Writes `val`, an integer, `bool` or pointer, to `p`.
@lang("raw.atomic_store")
bind atomic_store[T] = fn(p: Ptr[T], val: T, order: Ordering): unsafe atomic_store(p, val, order)

// Replaces the value at `p` with `val`, and returns the old one.
@lang("raw.atomic_swap")
bind atomic_swap[T] = fn(p: Ptr[T], val: T, order: Ordering) T: unsafe atomic_swap(p, val, order)

// Adds `val` to the integer at `p`, wrapping around on overflow, and returns the old value.
@lang("raw.atomic_add")
bind atomic_add[T] = fn(p: Ptr[T], val: T, order: Ordering) T: unsafe atomic_add(p, val, order)

// Subtracts `val` from the integer at `p`, wrapping around on overflow, and returns the old value.
@lang("raw.atomic_sub")
bind atomic_sub[T] = fn(p: Ptr[T], val: T, order: Ordering) T: unsafe atomic_sub(p, val, order)

// Stores `*p & val` at `p`, an integer or `bool`, and returns the old value.
@lang("raw.atomic_and")
bind atomic_and[T] = fn(p: Ptr[T], val: T, order: Ordering) T: unsafe atomic_and(p, val, order)

// Stores `*p | val` at `p`, an integer or `bool`, and returns the old value.
@lang("raw.atomic_or")
bind atomic_or[T] = fn(p: Ptr[T], val: T, order: Ordering) T: unsafe atomic_or(p, val, order)

// Stores `*p ^ val` at `p`, an integer or `bool`, and returns the old value.
@lang("raw.atomic_xor")
bind atomic_xor[T] = fn(p: Ptr[T], val: T, order: Ordering) T: unsafe atomic_xor(p, val, order)

// Stores the smaller of `val` and the integer at `p`, and returns the old value.
@lang("raw.atomic_min")
bind atomic_min[T] = fn(p: Ptr[T], val: T, order: Ordering) T: unsafe atomic_min(p, val, order)

// Stores the larger of `val` and the integer at `p`, and returns the old value.
@lang("raw.atomic_max")
bind atomic_max[T] = fn(p: Ptr[T], val: T, order: Ordering) T: unsafe atomic_max(p, val, order)

// Stores `val` at `p` if the value there equals `expected`. Returns the value that was there, so it
// stored `val` if the result equals `expected`. `failure` is the ordering of the read if it didn't.
@lang("raw.atomic_compare_exchange")
bind atomic_compare_exchange[T] = fn(p: Ptr[T], expected: T, val: T, success: Ordering, failure: Ordering) T:
	unsafe atomic_compare_exchange(p, expected, val, success, failure)

// Orders the memory operations before it and after it, without accessing memory itself.
@lang("raw.atomic_fence")
bind atomic_fence = fn(order: Ordering): {
	let _ = order
	unsafe atomic_fence(Ordering.seq_cst)
}
