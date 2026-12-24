// std/core/interfaces — Core language contract interfaces and shared data types.
//
// Defines the foundational interfaces wired to compiler hooks via `@lang(...)`,
// including [`Printable`], [`Copyable`], [`Drop`], [`Hashable`], [`Equatable`],
// [`Comparable`], [`Addable`], [`AddAssignable`], [`Iterator`], [`Iterable`], [`Collectable`], and indexing/assignment/containment
// contracts.

// Types that can format themselves as a human-readable [`string`].
//
// Required for string interpolation (`"$val"`) and `println`.
@lang("printable")
@derivable(to_string: derive.to_string)
define Printable interface [
	// Returns a human-readable string representation of `self`.
	to_string: fn(self) string,
]

// Types that support explicit duplication via `.copy()`.
//
// Unlike Plain types (which are bitwise-copied implicitly), Resource types
// must satisfy [`Copyable`] to be duplicated without moving ownership.
@lang("copyable")
@derivable(copy: derive.copy)
define Copyable interface [
	// Returns an independent duplicate of `self`.
	copy: fn(self) Self,
]

// Types with deterministic custom cleanup logic executed when a value leaves scope.
//
// # Ownership
// The compiler invokes `drop(&self)` automatically before reclaiming storage unless
// ownership was moved or the value reached its sentinel state.
@lang("drop")
define Drop interface [
	// Releases owned memory, file descriptors, or OS handles held by `self`.
	drop: fn(&self),
]

// Types capable of producing a 64-bit hash digest for use in [`Set`] and [`Map`].
@lang("hashable")
@derivable(hash: derive.hash)
define Hashable interface [
	// Computes a 64-bit hash code for `self`. Equal values must produce equal hashes.
	hash: fn(self) u64,
]

// Types supporting structural equality comparisons (`==` and `!=`).
@lang("equatable")
@derivable(eq: derive.eq)
define Equatable interface [
	// Reports whether `self` equals `other`.
	eq: fn(self, other: Self) bool,
]

// Types supporting total ordering (`<`, `<=`, `>`, `>=`, and sorting).
@lang("comparable")
@derivable(cmp: derive.cmp)
define Comparable interface [
	// Compares `self` against `other`, returning `-1` if less, `0` if equal, or `1` if greater.
	cmp: fn(self, other: Self) int,
]

// Types supporting `+`. `a + b` calls `a.add(b)` for every type except the numeric types, whose
// `+` is built in (they implement `add` too, so generic code can require [`Addable`]).
@lang("addable")
define Addable interface [
	// Returns `self` combined with `other`; both are only read.
	add: fn(self, other: Self) Self,
]

// Types supporting `+=` in place. `a += b` calls `a.add_assign(b)`; a type that implements only
// [`Addable`] gets `a = a.add(b)` instead.
@lang("add_assignable")
define AddAssignable interface [
	// Adds `other` to `self` in place.
	add_assign: fn(&self, other: Self),
]

// Stateful stream producing a sequence of optional values of type [`T`].
@lang("iterator")
define Iterator[T] interface [
	// Advances the iterator and returns the next item, or `none` when exhausted.
	next: fn(&self) ?T,
]

// Containers that can construct a forward [`Iterator`] over their elements.
@lang("iterable")
define Iterable[T] interface [
	// Returns a new iterator positioned at the beginning of the collection.
	iter: fn(self) Iterator[T],
]

// Mutable containers that can accumulate owned elements appended during comprehension loops.
@lang("collectable")
define Collectable[T] interface [
	// Appends `item` into the collection, taking ownership of it.
	push: fn(&self, item: own T),
]

// Locks that `lock(&v in m): body` can hold, guarding a value of type [`T`].
//
// The implementing type must be marked `@unsafe_guarantee(Lockable)`: the compiler pairs the calls
// but can't check that they lock. Only `lock` and the type's own package may call these methods.
@lang("lockable")
define Lockable[T] interface [
	// Waits until no other thread holds the lock, takes it, and returns the guarded value, which
	// must stay at that address until [`release`].
	acquire: fn(self) Ptr[T],
	// Releases the lock. Everything written while holding it is visible to the next holder.
	release: fn(self),
]

// Locks that several readers may hold at once, through `lock(v in m): body`.
//
// Needs `@unsafe_guarantee(Lockable)`, like [`Lockable`].
@lang("shared_lockable")
define SharedLockable[T] interface [
	// Waits until no thread holds the lock exclusively, takes it shared, and returns the guarded value.
	acquire_shared: fn(self) Ptr[T],
	// Releases the shared lock.
	release_shared: fn(self),
]

// Locks that `lock(&v in m) when(cond): body` can wait on, besides being [`Lockable`].
//
// Nothing notifies the waiters, so [`Lockable.release`] must wake every thread in [`wait`].
// Needs `@unsafe_guarantee(Lockable)`, like [`Lockable`].
@lang("waitable")
define Waitable[T] interface [
	// Called with the lock held exclusively. Releases it, sleeps until another thread releases it
	// exclusively or `timeout_ns` nanoseconds pass, and takes it again. The guarded value must not
	// move. Returns false if time ran out. Waking early is allowed. A negative timeout waits forever.
	wait: fn(self, timeout_ns: int) bool,
]

// Sequence containers indexable by non-negative integer positions.
@lang("indexable")
define Indexable[T] interface [
	// Returns the number of elements in the sequence.
	len: fn(self) int,
	// Returns a copy of the element at `idx`, or `none` if out of bounds.
	get: fn(self, idx: int) ?T,
	// Returns a copy of the element at `idx`, panicking if out of bounds.
	must_get: fn(self, idx: int) T,
]

// Sequence containers whose elements can be replaced by integer position.
define IndexAssignable[T] interface [
	// Replaces the element at `idx` with `val`, failing (and dropping `val`) if out of bounds.
	set: fn(&self, idx: int, val: own T) Status,
	// Replaces the element at `idx` with `val`, panicking if out of bounds.
	must_set: fn(&self, idx: int, val: own T),
]

// Associative containers indexable by hashable keys of type [`K`].
@lang("key_indexable")
define KeyIndexable[K, V] interface [
	// Returns the number of entries in the map.
	len: fn(self) int,
	// Reports whether `key` exists in the container.
	has: fn(self, key: K) bool,
	// Returns a copy of the value mapped to `key`, or `none` if absent.
	get: fn(self, key: K) ?V,
	// Returns a copy of the value mapped to `key`, panicking if absent.
	must_get: fn(self, key: K) V,
]

// Associative containers that accept `c[k] = v`.
define KeyIndexAssignable[K, V] interface [
	// Maps `key` to `val`, replacing (and dropping) any previous value.
	insert: fn(&self, key: own K, val: own V),
]

// Containers that hold their values in place, so that `c[k]` can stand for the value itself, like
// `xs[i]` on a list: reading `c[k]` reads what [`must_at`] lends, and changing it (`c[k].name = "b"`,
// `c[k] = v`, `c[k].push(1)`) changes what [`must_ref`] refers to. Neither copies the value.
//
// `c[k]` works this way on every type with these two methods, unless it also has `insert`
// ([`KeyIndexAssignable`]): there `c[k] = v` can add a value, and `c[k]` is a copy. By convention such
// a type also has `at` and `ref`, which return `none` where these panic.
//
// ```lowlight
// define Grid struct [cells: [Cell], width: int]
// bind Grid.must_at = fn(self, p: Point) scoped Cell: self.cells[p.y * self.width + p.x]
// bind Grid.must_ref = fn(&self, p: Point) scoped Ref[Cell]: &self.cells[p.y * self.width + p.x]
//
// grid[p].alive = true
// ```
define PlaceIndexable[K, V] interface [
	// Lends the value at `key`, panicking if there is none.
	must_at: fn(self, key: K) scoped V,
	// Returns a reference to the value at `key`, panicking if there is none.
	must_ref: fn(&self, key: K) scoped Ref[V],
]

// Containers supporting `when in container` pattern matching and membership tests.
@lang("containable")
define Containable[T] interface [
	// Reports whether `item` is contained within `self`.
	contains: fn(self, item: T) bool,
]

// Key-value pair yielded while iterating over a [`Map`].
@derive(Equatable, Copyable, Printable)
define MapEntry[K: Hashable, V] struct [
	// Entry lookup key.
	key: K,
	// Entry associated value.
	value: V,
]
