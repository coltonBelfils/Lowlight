// std/core/atomic — Memory orderings for atomic operations.


// How an atomic operation orders the memory operations around it, as seen by other threads.
//
// Use `seq_cst` unless you have measured a reason not to: a weaker ordering that is wrong is a
// bug that may only show up on some machines.
//
// # Example
// ```lowlight
// let ready = false
// unsafe raw.atomic_store(raw.addr_of(ready), true, Ordering.release)
// assert(unsafe raw.atomic_load(raw.addr_of(ready), Ordering.acquire))
// ```
@lang("ordering")
@derive(Equatable, Printable)
define Ordering enum [
	// Atomic, but orders nothing else.
	relaxed,
	// Later operations stay after this load, and see what the matching `release` store made visible.
	acquire,
	// Earlier operations stay before this store, and are visible to an `acquire` load that reads it.
	release,
	// Both `acquire` and `release`, for operations that read and write.
	acq_rel,
	// Like `acq_rel`, and all `seq_cst` operations happen in one order that every thread agrees on.
	seq_cst,
]
