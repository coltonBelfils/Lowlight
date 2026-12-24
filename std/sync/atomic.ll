// std/sync — Atomics, locks, and other ways for threads to work together.
//
// Reach for the highest-level tool that fits: a `thread.Scope` and channels first, then [`Mutex`],
// and [`Atomic`] for single counters and flags.

import "std/raw"

// What [`Atomic.compare_exchange`] did: `value` holds the old value if it was replaced, and
// `mismatch` the value found instead of the expected one.
define ExchangeResult[T] result [
	value: T,
	mismatch: T,
]

// A number, `bool`, or `raw.Ptr[U]` that threads can read and change at the same time without a lock.
//
// Every operation is indivisible, and the plain ones are sequentially consistent: all threads agree
// on their order. The `_with` forms take an [`Ordering`]; a wrong one is a bug, but never unsafe.
//
// # Example
// ```lowlight
// let hits = sync.Atomic[int].new(0)
// let _ = hits.add(1)
// assert(hits.load() == 1)
// ```
@unsafe_guarantee(Sendable when T: Plain, Shareable when T: Plain)
define Atomic[T] struct [_cell: raw.Cell[T]]

// Creates an atomic holding `value`. [`T`] must be an integer type, `bool`, or a `raw.Ptr[U]`.
bind Atomic[T].new = fn(value: T) Atomic[T]: {
	let a = Atomic[T][_cell: raw.Cell[T].new(value)]
	let _ = a.load()
	a
}

// Returns the current value.
bind Atomic[T].load = fn(self) T: unsafe raw.atomic_load(self._cell.get(), Ordering.seq_cst)

// Like [`Atomic.load`], with an explicit ordering.
//
// # Panics
// If `order` is `release` or `acq_rel` (attributed to the caller).
@track_caller
bind Atomic[T].load_with = fn(self, order: Ordering) T:
	match(order):
		when Ordering.relaxed: unsafe raw.atomic_load(self._cell.get(), Ordering.relaxed)
		when Ordering.acquire: unsafe raw.atomic_load(self._cell.get(), Ordering.acquire)
		when Ordering.seq_cst: unsafe raw.atomic_load(self._cell.get(), Ordering.seq_cst)
		default: panic("Atomic.load_with: can't use `Ordering.$order`")

// Replaces the value.
bind Atomic[T].store = fn(self, value: T): unsafe raw.atomic_store(self._cell.get(), value, Ordering.seq_cst)

// Like [`Atomic.store`], with an explicit ordering.
//
// # Panics
// If `order` is `acquire` or `acq_rel` (attributed to the caller).
@track_caller
bind Atomic[T].store_with = fn(self, value: T, order: Ordering):
	match(order):
		when Ordering.relaxed: unsafe raw.atomic_store(self._cell.get(), value, Ordering.relaxed)
		when Ordering.release: unsafe raw.atomic_store(self._cell.get(), value, Ordering.release)
		when Ordering.seq_cst: unsafe raw.atomic_store(self._cell.get(), value, Ordering.seq_cst)
		default: panic("Atomic.store_with: can't use `Ordering.$order`")

// Replaces the value and returns the old one.
bind Atomic[T].swap = fn(self, value: T) T: unsafe raw.atomic_swap(self._cell.get(), value, Ordering.seq_cst)

// Like [`Atomic.swap`], with an explicit ordering.
bind Atomic[T].swap_with = fn(self, value: T, order: Ordering) T:
	match(order):
		when Ordering.relaxed: unsafe raw.atomic_swap(self._cell.get(), value, Ordering.relaxed)
		when Ordering.acquire: unsafe raw.atomic_swap(self._cell.get(), value, Ordering.acquire)
		when Ordering.release: unsafe raw.atomic_swap(self._cell.get(), value, Ordering.release)
		when Ordering.acq_rel: unsafe raw.atomic_swap(self._cell.get(), value, Ordering.acq_rel)
		default: unsafe raw.atomic_swap(self._cell.get(), value, Ordering.seq_cst)

// Adds `value`, wrapping on overflow, and returns the old value. Integers only.
bind Atomic[T].add = fn(self, value: T) T: unsafe raw.atomic_add(self._cell.get(), value, Ordering.seq_cst)

// Like [`Atomic.add`], with an explicit ordering.
bind Atomic[T].add_with = fn(self, value: T, order: Ordering) T:
	match(order):
		when Ordering.relaxed: unsafe raw.atomic_add(self._cell.get(), value, Ordering.relaxed)
		when Ordering.acquire: unsafe raw.atomic_add(self._cell.get(), value, Ordering.acquire)
		when Ordering.release: unsafe raw.atomic_add(self._cell.get(), value, Ordering.release)
		when Ordering.acq_rel: unsafe raw.atomic_add(self._cell.get(), value, Ordering.acq_rel)
		default: unsafe raw.atomic_add(self._cell.get(), value, Ordering.seq_cst)

// Subtracts `value`, wrapping on overflow, and returns the old value. Integers only.
bind Atomic[T].sub = fn(self, value: T) T: unsafe raw.atomic_sub(self._cell.get(), value, Ordering.seq_cst)

// Like [`Atomic.sub`], with an explicit ordering.
bind Atomic[T].sub_with = fn(self, value: T, order: Ordering) T:
	match(order):
		when Ordering.relaxed: unsafe raw.atomic_sub(self._cell.get(), value, Ordering.relaxed)
		when Ordering.acquire: unsafe raw.atomic_sub(self._cell.get(), value, Ordering.acquire)
		when Ordering.release: unsafe raw.atomic_sub(self._cell.get(), value, Ordering.release)
		when Ordering.acq_rel: unsafe raw.atomic_sub(self._cell.get(), value, Ordering.acq_rel)
		default: unsafe raw.atomic_sub(self._cell.get(), value, Ordering.seq_cst)

// Combines the value with `value` using `&` and returns the old value. Integers and `bool` only.
bind Atomic[T].bit_and = fn(self, value: T) T: unsafe raw.atomic_and(self._cell.get(), value, Ordering.seq_cst)

// Like [`Atomic.bit_and`], with an explicit ordering.
bind Atomic[T].bit_and_with = fn(self, value: T, order: Ordering) T:
	match(order):
		when Ordering.relaxed: unsafe raw.atomic_and(self._cell.get(), value, Ordering.relaxed)
		when Ordering.acquire: unsafe raw.atomic_and(self._cell.get(), value, Ordering.acquire)
		when Ordering.release: unsafe raw.atomic_and(self._cell.get(), value, Ordering.release)
		when Ordering.acq_rel: unsafe raw.atomic_and(self._cell.get(), value, Ordering.acq_rel)
		default: unsafe raw.atomic_and(self._cell.get(), value, Ordering.seq_cst)

// Combines the value with `value` using `|` and returns the old value. Integers and `bool` only.
bind Atomic[T].bit_or = fn(self, value: T) T: unsafe raw.atomic_or(self._cell.get(), value, Ordering.seq_cst)

// Like [`Atomic.bit_or`], with an explicit ordering.
bind Atomic[T].bit_or_with = fn(self, value: T, order: Ordering) T:
	match(order):
		when Ordering.relaxed: unsafe raw.atomic_or(self._cell.get(), value, Ordering.relaxed)
		when Ordering.acquire: unsafe raw.atomic_or(self._cell.get(), value, Ordering.acquire)
		when Ordering.release: unsafe raw.atomic_or(self._cell.get(), value, Ordering.release)
		when Ordering.acq_rel: unsafe raw.atomic_or(self._cell.get(), value, Ordering.acq_rel)
		default: unsafe raw.atomic_or(self._cell.get(), value, Ordering.seq_cst)

// Combines the value with `value` using `^` and returns the old value. Integers and `bool` only.
bind Atomic[T].bit_xor = fn(self, value: T) T: unsafe raw.atomic_xor(self._cell.get(), value, Ordering.seq_cst)

// Like [`Atomic.bit_xor`], with an explicit ordering.
bind Atomic[T].bit_xor_with = fn(self, value: T, order: Ordering) T:
	match(order):
		when Ordering.relaxed: unsafe raw.atomic_xor(self._cell.get(), value, Ordering.relaxed)
		when Ordering.acquire: unsafe raw.atomic_xor(self._cell.get(), value, Ordering.acquire)
		when Ordering.release: unsafe raw.atomic_xor(self._cell.get(), value, Ordering.release)
		when Ordering.acq_rel: unsafe raw.atomic_xor(self._cell.get(), value, Ordering.acq_rel)
		default: unsafe raw.atomic_xor(self._cell.get(), value, Ordering.seq_cst)

// Keeps the smaller of the value and `value`, and returns the old value. Integers only.
bind Atomic[T].min = fn(self, value: T) T: unsafe raw.atomic_min(self._cell.get(), value, Ordering.seq_cst)

// Like [`Atomic.min`], with an explicit ordering.
bind Atomic[T].min_with = fn(self, value: T, order: Ordering) T:
	match(order):
		when Ordering.relaxed: unsafe raw.atomic_min(self._cell.get(), value, Ordering.relaxed)
		when Ordering.acquire: unsafe raw.atomic_min(self._cell.get(), value, Ordering.acquire)
		when Ordering.release: unsafe raw.atomic_min(self._cell.get(), value, Ordering.release)
		when Ordering.acq_rel: unsafe raw.atomic_min(self._cell.get(), value, Ordering.acq_rel)
		default: unsafe raw.atomic_min(self._cell.get(), value, Ordering.seq_cst)

// Keeps the larger of the value and `value`, and returns the old value. Integers only.
bind Atomic[T].max = fn(self, value: T) T: unsafe raw.atomic_max(self._cell.get(), value, Ordering.seq_cst)

// Like [`Atomic.max`], with an explicit ordering.
bind Atomic[T].max_with = fn(self, value: T, order: Ordering) T:
	match(order):
		when Ordering.relaxed: unsafe raw.atomic_max(self._cell.get(), value, Ordering.relaxed)
		when Ordering.acquire: unsafe raw.atomic_max(self._cell.get(), value, Ordering.acquire)
		when Ordering.release: unsafe raw.atomic_max(self._cell.get(), value, Ordering.release)
		when Ordering.acq_rel: unsafe raw.atomic_max(self._cell.get(), value, Ordering.acq_rel)
		default: unsafe raw.atomic_max(self._cell.get(), value, Ordering.seq_cst)

// Replaces the value with `value` if it equals `expected`. It never fails when they are equal.
//
// # Example
// ```lowlight
// let turn = sync.Atomic[int].new(0)
// let old = turn.compare_exchange(0, 1): default mismatch(seen): panic("someone else went first: $seen")
// assert(old == 0)
// ```
bind Atomic[T].compare_exchange = fn(self, expected: T, value: T) ExchangeResult[T]: {
	let seen = unsafe raw.atomic_compare_exchange(self._cell.get(), expected, value, Ordering.seq_cst, Ordering.seq_cst)
	_exchanged(seen, expected)
}

// Like [`Atomic.compare_exchange`], with explicit orderings for success and failure.
//
// # Panics
// If `failure` is `release` or `acq_rel` (attributed to the caller).
@track_caller
bind Atomic[T].compare_exchange_with = fn(self, expected: T, value: T, success: Ordering, failure: Ordering) ExchangeResult[T]: {
	let p = self._cell.get()
	let seen = match(failure):
		when Ordering.relaxed: match(success):
			when Ordering.relaxed: unsafe raw.atomic_compare_exchange(p, expected, value, Ordering.relaxed, Ordering.relaxed)
			when Ordering.acquire: unsafe raw.atomic_compare_exchange(p, expected, value, Ordering.acquire, Ordering.relaxed)
			when Ordering.release: unsafe raw.atomic_compare_exchange(p, expected, value, Ordering.release, Ordering.relaxed)
			when Ordering.acq_rel: unsafe raw.atomic_compare_exchange(p, expected, value, Ordering.acq_rel, Ordering.relaxed)
			default: unsafe raw.atomic_compare_exchange(p, expected, value, Ordering.seq_cst, Ordering.relaxed)
		when Ordering.acquire: match(success):
			when Ordering.relaxed: unsafe raw.atomic_compare_exchange(p, expected, value, Ordering.relaxed, Ordering.acquire)
			when Ordering.acquire: unsafe raw.atomic_compare_exchange(p, expected, value, Ordering.acquire, Ordering.acquire)
			when Ordering.release: unsafe raw.atomic_compare_exchange(p, expected, value, Ordering.release, Ordering.acquire)
			when Ordering.acq_rel: unsafe raw.atomic_compare_exchange(p, expected, value, Ordering.acq_rel, Ordering.acquire)
			default: unsafe raw.atomic_compare_exchange(p, expected, value, Ordering.seq_cst, Ordering.acquire)
		when Ordering.seq_cst: match(success):
			when Ordering.relaxed: unsafe raw.atomic_compare_exchange(p, expected, value, Ordering.relaxed, Ordering.seq_cst)
			when Ordering.acquire: unsafe raw.atomic_compare_exchange(p, expected, value, Ordering.acquire, Ordering.seq_cst)
			when Ordering.release: unsafe raw.atomic_compare_exchange(p, expected, value, Ordering.release, Ordering.seq_cst)
			when Ordering.acq_rel: unsafe raw.atomic_compare_exchange(p, expected, value, Ordering.acq_rel, Ordering.seq_cst)
			default: unsafe raw.atomic_compare_exchange(p, expected, value, Ordering.seq_cst, Ordering.seq_cst)
		default: panic("Atomic.compare_exchange_with: failure can't use `Ordering.$failure`")
	_exchanged(seen, expected)
}

bind _exchanged[T] = fn(seen: T, expected: T) ExchangeResult[T]:
	if(seen == expected): ExchangeResult[T].value(seen) else: ExchangeResult[T].mismatch(seen)

// Orders the memory operations around it, without touching a value.
//
// # Panics
// If `order` is `relaxed` (attributed to the caller).
@track_caller
bind fence = fn(order: Ordering):
	match(order):
		when Ordering.acquire: unsafe raw.atomic_fence(Ordering.acquire)
		when Ordering.release: unsafe raw.atomic_fence(Ordering.release)
		when Ordering.acq_rel: unsafe raw.atomic_fence(Ordering.acq_rel)
		when Ordering.seq_cst: unsafe raw.atomic_fence(Ordering.seq_cst)
		default: panic("sync.fence can't use `Ordering.$order`")

@test("Atomic integers, bools and pointers")
bind test_atomic_ops = fn(): {
	let n = Atomic[int].new(5)
	assert(n.add(3) == 5 and n.sub(1) == 8 and n.load() == 7)
	assert(n.bit_and(6) == 7 and n.bit_or(8) == 6 and n.bit_xor(2) == 14 and n.load() == 12)
	assert(n.min(4) == 12 and n.max(9) == 4 and n.swap(1) == 9)
	n.store(2)
	// Mismatches are negated here.
	let first = n.compare_exchange(2, 3): default mismatch(seen): -seen
	let second = n.compare_exchange(2, 4): default mismatch(seen): -seen
	let third = n.compare_exchange_with(3, 5, Ordering.acq_rel, Ordering.acquire): default mismatch(seen): -seen
	assert(first == 2 and second == -3 and third == 3)

	let b = Atomic[u8].new(u8(255))
	assert(b.add(u8(1)) == u8(255) and b.load() == u8(0))

	let flag = Atomic[bool].new(false)
	assert(not flag.bit_or(true) and flag.load())

	let p = Atomic[raw.Ptr[u8]].new(unsafe raw.null[u8]())
	assert(unsafe p.load().is_null())
}

@test("Atomic operations with explicit orderings")
bind test_atomic_orderings = fn(): {
	let n = Atomic[int].new(0)
	for(o in [Ordering.relaxed, Ordering.acquire, Ordering.release, Ordering.acq_rel, Ordering.seq_cst]): {
		let _ = n.add_with(1, o)
		if(o != Ordering.relaxed): fence(o)
		if(o != Ordering.release and o != Ordering.acq_rel): assert(n.load_with(o) > 0)
		if(o != Ordering.acquire and o != Ordering.acq_rel): n.store_with(n.load(), o)
	}
	assert(n.load() == 5)
}
