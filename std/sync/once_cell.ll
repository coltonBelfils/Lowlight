import "std/raw"

extern ll_rt_note_kept as _note_kept: fn(by: int)

// What [`OnceCell.set`] returns.
@must_use
define SetResult[T] result [
	value,
	// The cell already had a value. Holds the one that was not stored.
	already_set: T,
]

// A value that is stored once and read from then on, by any number of threads.
//
// If the value is known at compile time, use `const` instead.
//
// # Example
// ```lowlight
// let name = sync.OnceCell[string].new()
// assert(name.get() == none)
// assert(name.get_or_init(cl() string: "ada").len() == 3)
// ```
@unsafe_guarantee(Sendable when T: Sendable, Shareable when T: Sendable + Shareable)
define OnceCell[T] struct [
	_once: Once,
	// Holds the value once `_once` is done. It never has more than one.
	_value: raw.Cell[[T]],
	_noted: _Noted,
]

// Whether the leak check of tests counts the value as one that may live until exit. It does until the
// cell is destroyed or emptied.
define _Noted struct [_on: Atomic[bool]]

bind _Noted.drop = fn(&self): if(self._on.load_with(Ordering.relaxed)): unsafe _note_kept(-1)

// Creates an empty cell.
bind OnceCell[T].new = fn() OnceCell[T]: OnceCell[T][
	_once: Once.new(),
	_value: raw.Cell[[T]].new([]),
	_noted: _Noted[_on: Atomic[bool].new(false)],
]

// Returns the value, or `none` if there is none yet. Never waits.
bind OnceCell[T].get = fn(self) scoped ?T: {
	if(not self._once.is_done()): func <- none
	unsafe *self._first()
}

// Returns the value, first storing what `init` returns if the cell is empty. If other threads call
// this at the same time, one runs its `init` and the rest wait for it. Panics if `init` uses the
// same cell this way, which could never finish.
@track_caller
bind OnceCell[T].get_or_init = fn(self, init: scoped cl() T) scoped T: {
	self._once.call(cl(): unsafe self._store(init()))
	unsafe *self._first()
}

// Stores `value` if the cell is empty. Waits if another thread is storing one.
//
// # Errors
// [`SetResult.already_set`], with the value, if the cell has one.
@track_caller
bind OnceCell[T].set = fn(self, value: own T) SetResult[T]: {
	let pending = [own value]
	self._once.call(cl(): self._store((&pending).pop() ?? panic("a OnceCell lost its value")))
	let extra = pending.pop() ?? func <- !.value
	!.already_set(own extra)
}

// Destroys the cell and returns its value.
bind OnceCell[T].into_inner = fn(own self) ?T: {
	let all = self._value.into_inner()
	all.pop()
}

bind OnceCell[T]._store = fn(self, value: own T): unsafe {
	(*self._value.get()).push(own value)
	_note_kept(1)
	self._noted._on.store_with(true, Ordering.relaxed)
}

bind OnceCell[T]._first = fn(self) raw.Ptr[T]: unsafe raw.addr_of((*self._value.get())[0])

// A value computed the first time it is used, by any number of threads.
//
// # Example
// ```lowlight
// bind PRIMES = sync.Lazy[[int]].new(cl(): [2, 3, 5, 7])
//
// bind main = fn(): println(PRIMES.get().len())
// ```
@unsafe_guarantee(Sendable when T: Sendable, Shareable when T: Sendable + Shareable)
define Lazy[T] struct [
	_cell: OnceCell[T],
	_init: cl() T + Sendable,
]

// Creates one that computes its value with `init`.
bind Lazy[T].new = fn(init: own cl() T + Sendable) Lazy[T]: Lazy[T][_cell: OnceCell[T].new(), _init: own init]

// Returns the value, computing it on the first call. Other threads that call this meanwhile wait.
// Panics if `init` uses the same [`Lazy`], which could never finish.
@track_caller
bind Lazy[T].get = fn(self) scoped T: self._cell.get_or_init(self._init)

bind _test_lazy = Lazy[[string]].new(cl(): ["a", "b"])

@test("OnceCell and Lazy")
bind test_once_cell = fn(): {
	let c = OnceCell[string].new()
	{
		assert(c.get() == none)
		assert(c.get_or_init(cl(): "one").len() == 3)
		assert(c.get_or_init(cl(): "three") == "one")
		if(c.get() as v): assert(v == "one") else: panic("no value")
		match(c.set("two")):
			when value: panic("set twice")
			default already_set(s): assert(s == "two")
	}
	assert(c.into_inner() == "one")
	assert(OnceCell[string].new().into_inner() == none)
	let d = OnceCell[int].new()
	d.set(4):
		default panic
	assert(d.get_or_init(cl(): 5) == 4)
	let n = 20
	let l = Lazy[int].new(cl(): n + 1)
	assert(l.get() == 21 and l.get() == 21)
	assert(_test_lazy.get().len() == 2 and _test_lazy.get()[1] == "b")
}
