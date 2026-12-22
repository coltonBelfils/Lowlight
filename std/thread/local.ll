import "std/sync"

extern ll_rt_thread_locals as _thread_locals: fn() ptr[ptr[u8]]
extern ll_rt_note_kept as _note_kept: fn()

// One thread's value of one [`ThreadLocal`].
define _Local struct [
	id: int,
	value: ptr[u8],
	destroy: fn(ptr[u8]),
	next: ptr[_Local],
]

// Ids are never reused, so a value left by a destroyed [`ThreadLocal`] can't be taken for another's.
bind _next_id = sync.Atomic[int].new(1)

bind _locals = fn() ptr[ptr[_Local]]: unsafe ptr_cast[ptr[_Local]](_thread_locals())

// Destroys the first of `at`, a link of the calling thread's list.
bind _drop_local = fn(at: ptr[ptr[_Local]]): unsafe {
	let l = *at
	*at = (*l).next
	let destroy = (*l).destroy
	destroy((*l).value)
	free_raw(l)
}

// Destroys all of the calling thread's values, newest first, including any their destructors make.
bind _drop_locals = fn(): unsafe { while(not is_null(*_locals())): _drop_local(_locals()) }

// A value that each thread has its own copy of, for library and FFI code such as allocator caches.
// Application code should use a local variable in the thread's closure, or pass the value along.
//
// A thread's value is created when the thread first asks for it, and destroyed when the thread ends.
// Destroying the [`ThreadLocal`] destroys the value of the thread that does so. The main thread's
// values, and those of threads started by C code, are destroyed only that way.
//
// # Example
// ```lowlight
// bind DEPTH = thread.ThreadLocal[int].new(cl(): 0)
//
// bind enter = fn(): unsafe { *DEPTH.get() += 1 }
// ```
@unsafe_guarantee(Sendable, Shareable)
define ThreadLocal[T] struct [
	_id: int,
	_init: cl() T + Shareable,
]

// Creates one whose values are made by `init`, which may run on several threads at once.
bind ThreadLocal[T].new = fn(init: own cl() T + Shareable) ThreadLocal[T]: ThreadLocal[T][_id: _next_id.add(1), _init: own init]

// Returns a pointer to the calling thread's value. Use it only on this thread, and not after the
// value is destroyed.
bind ThreadLocal[T].get = fn(self) ptr[T]: unsafe {
	let l = *_locals()
	while(not is_null(l)): {
		if((*l).id == self._id): func <- ptr_cast[T]((*l).value)
		l = (*l).next
	}
	let value = alloc_raw[T](1)
	ptr_write(value, self._init())
	let fresh = alloc_raw[_Local](1)
	ptr_write(fresh, _Local[
		id: self._id,
		value: ptr_cast[u8](value),
		destroy: fn(p: ptr[u8]): unsafe {
			{ let _ = ptr_read(ptr_cast[T](p)) }
			free_raw(p)
		},
		next: *_locals(),
	])
	*_locals() = fresh
	_note_kept()
	value
}

bind ThreadLocal[T].drop = fn(&self): unsafe {
	let at = _locals()
	while(not is_null(*at)): {
		if((**at).id == self._id): {
			_drop_local(at)
			func <-
		}
		at = addr_of((**at).next)
	}
}

bind _test_local = ThreadLocal[[int]].new(cl(): [])

@test("ThreadLocal")
bind test_thread_local = fn(): unsafe {
	(*_test_local.get()).push(1)
	let other = spawn(cl() int: unsafe { (*_test_local.get()).push(2); (*_test_local.get()).push(3); (*_test_local.get()).len() })
	assert(other.join() == 2 and (*_test_local.get()).len() == 1)
	let a = ThreadLocal[string].new(cl(): "a")
	{ let b = ThreadLocal[string].new(cl(): "b"); assert(*a.get() == "a" and *b.get() == "b") }
	assert(*a.get() == "a")
}
