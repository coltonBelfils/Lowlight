// std/raw/sync — What locks, channels and thread scopes are made of ([`Lock`], [`Parker`],
// [`WaitList`], [`Condvar`], [`ThreadLocal`]).
//
// Everything in std that blocks does it the same way. A thread that must wait makes a [`Parker`],
// adds it to the [`WaitList`] of each thing that could wake it, and parks. Whoever changes something
// wakes the parkers on its list and does nothing else: it never takes another lock while holding its
// own, so two wakers can't deadlock. The woken thread takes the locks it needs, checks for itself
// whether to go on, and removes its parker.

extern ll_rt_mutex_new as _mutex_new: fn() Ptr[u8]
extern ll_rt_mutex_free as _mutex_free: fn(m: Ptr[u8])
extern ll_rt_mutex_lock as _mutex_lock: fn(m: Ptr[u8])
extern ll_rt_mutex_unlock as _mutex_unlock: fn(m: Ptr[u8])
extern ll_rt_cond_new as _cond_new: fn() Ptr[u8]
extern ll_rt_cond_free as _cond_free: fn(c: Ptr[u8])
extern ll_rt_cond_wait as _cond_wait: fn(c: Ptr[u8], m: Ptr[u8])
extern ll_rt_cond_wait_timeout as _cond_wait_timeout: fn(c: Ptr[u8], m: Ptr[u8], nanos: int) i32
extern ll_rt_cond_notify_one as _cond_notify_one: fn(c: Ptr[u8])
extern ll_rt_deadline as _deadline: fn(nanos: int) int
extern ll_rt_time_left as _time_left: fn(deadline: int) int
extern ll_rt_thread_locals as _thread_locals: fn() Ptr[Ptr[u8]]
extern ll_rt_note_kept as _note_kept: fn(by: int)

// A plain operating-system lock, for library code that guards its own data. Most code wants
// `sync.Mutex`, which ties the lock to the value it protects.
//
// Nothing checks that it is held or released, so taking and releasing it needs `unsafe`, and data
// guarded by it needs a [`Cell`]. Destroying it while it is held is a bug.
@unsafe_guarantee(Sendable, Shareable)
define Lock struct [_m: Ptr[u8]]

// Creates an unlocked lock.
bind Lock.new = fn() Lock: Lock[_m: unsafe _mutex_new()]

// Waits for the lock and takes it. Locking it twice on one thread deadlocks or panics.
bind Lock.lock = fn(self): unsafe _mutex_lock(self._m)

// Releases the lock, which this thread must hold.
bind Lock.unlock = fn(self): unsafe _mutex_unlock(self._m)

bind Lock.drop = fn(&self): unsafe _mutex_free(self._m)

// What the handles to a parker share.
define _Parked struct [
	refs: int,
	lock: Lock,
	cond: Ptr[u8],
	woken: bool,
]

// Puts one thread to sleep until another wakes it. For library code that builds its own blocking
// operations.
@unsafe_guarantee(Sendable, Shareable)
define Parker struct [_state: Ptr[_Parked]]

// Creates a parker for the current thread.
bind Parker.new = fn() Parker: unsafe {
	let state = alloc_uninit[_Parked](1)
	state.write(_Parked[refs: 1, lock: Lock.new(), cond: _cond_new(), woken: false])
	Parker[_state: state]
}

// Returns another handle to the same parker.
bind Parker.handle = fn(self) Parker: unsafe {
	let _ = atomic_add(addr_of((*self._state).refs), 1, Ordering.relaxed)
	Parker[_state: self._state]
}

// Sleeps until [`Parker.unpark`] is called, or returns at once if it was called since the last park.
bind Parker.park = fn(self): { let _ = self.park_timeout(-1) }

// Like [`Parker.park`], for at most `nanos` nanoseconds. Returns false if time ran out. A negative
// `nanos` waits forever.
bind Parker.park_timeout = fn(self, nanos: int) bool: unsafe {
	let deadline = if(nanos < 0): -1 else: _deadline(nanos)
	let s = self._state
	(*s).lock.lock()
	while(not (*s).woken): {
		if(nanos < 0): _cond_wait((*s).cond, (*s).lock._m)
		else: if(_cond_wait_timeout((*s).cond, (*s).lock._m, _time_left(deadline)) == i32(0)): while <-
	}
	let was_woken = (*s).woken
	(*s).woken = false
	(*s).lock.unlock()
	was_woken
}

// Wakes the parked thread, or makes its next park return at once.
bind Parker.unpark = fn(self): unsafe {
	let s = self._state
	(*s).lock.lock()
	(*s).woken = true
	_cond_notify_one((*s).cond)
	(*s).lock.unlock()
}

bind Parker.drop = fn(&self): unsafe {
	let s = self._state
	if(atomic_sub(addr_of((*s).refs), 1, Ordering.acq_rel) != 1): func <-
	_cond_free((*s).cond)
	{ let _ = s.read() }
	free(s)
}

// The parkers of threads waiting for one thing, oldest first. It has no lock of its own: keep it
// next to the data it is about, under the same lock.
define WaitList struct [_waiters: [Parker]]

// Creates an empty list.
bind WaitList.new = fn() WaitList: WaitList[_waiters: []]

// Reports whether nobody is waiting.
bind WaitList.is_empty = fn(self) bool: self._waiters.is_empty()

// Adds a handle to `p` at the end.
bind WaitList.add = fn(&self, p: Parker): self._waiters.push(p.handle())

// Removes `p`. Does nothing if it isn't on the list.
bind WaitList.remove = fn(&self, p: Parker): {
	for(i in 0..self._waiters.len()): {
		if(self._waiters[i]._state == p._state): {
			let _ = self._waiters.remove(i)
			func <-
		}
	}
}

// Wakes everyone. They stay on the list until they remove themselves.
bind WaitList.wake_all = fn(self): { for(w in self._waiters): w.unpark() }

// Takes the thread that has waited longest off the list and wakes it.
bind WaitList.wake_one = fn(&self): { if(self._waiters.remove(0) as w): w.unpark() }

// A condition variable, for code that builds its own primitives on a [`Lock`]. Other code should use
// `lock ... when(cond)`, which can't miss a wake-up.
@unsafe_guarantee(Sendable, Shareable)
define Condvar struct [
	_lock: Lock,
	_waiters: Cell[WaitList],
]

// Creates a condition variable with nobody waiting.
bind Condvar.new = fn() Condvar: Condvar[_lock: Lock.new(), _waiters: Cell[WaitList].new(WaitList.new())]

// Releases `held`, which this thread must have locked, sleeps until notified, and locks it again.
bind Condvar.wait = fn(self, held: Lock): { let _ = unsafe self.wait_timeout(held, -1) }

// Like [`Condvar.wait`], for at most `nanos` nanoseconds. Returns false if time ran out. A negative
// `nanos` waits forever.
bind Condvar.wait_timeout = fn(self, held: Lock, nanos: int) bool: unsafe {
	let parker = Parker.new()
	self._with(cl(waiters: &WaitList): waiters.add(parker))
	held.unlock()
	let woken = parker.park_timeout(nanos)
	self._with(cl(waiters: &WaitList): waiters.remove(parker))
	held.lock()
	// It may have been notified just after time ran out.
	woken or parker.park_timeout(0)
}

// Wakes the thread that has waited longest, if any.
bind Condvar.notify_one = fn(self): self._with(cl(waiters: &WaitList): waiters.wake_one())

// Wakes every waiting thread.
bind Condvar.notify_all = fn(self): self._with(cl(waiters: &WaitList): waiters.wake_all())

bind Condvar._with = fn(self, f: scoped cl(&WaitList)): unsafe {
	self._lock.lock()
	f(&*self._waiters.get())
	self._lock.unlock()
}

// One thread's value of one [`ThreadLocal`], and the function that destroys it, given this. No other function
// has such a parameter, so the compiler knows which destructors that one runs.
define _Local struct [
	key: Ptr[int],
	value: Ptr[u8],
	destroy: fn(Ptr[_Local]),
	next: Ptr[_Local],
]

// A key's address identifies a [`ThreadLocal`], and the number there counts it and its values. So a
// value left by one that is gone can't be taken for another's.
//
// This type makes the promise that threads may share a [`ThreadLocal`], so that it doesn't depend on
// `T`: each value is made, used and destroyed by one thread.
@unsafe_guarantee(Sendable, Shareable)
define _Key struct [at: Ptr[int]]

bind _release_key = fn(key: Ptr[int]): unsafe { if(atomic_sub(key, 1, Ordering.acq_rel) == 1): free(key) }

bind _locals = fn() Ptr[Ptr[_Local]]: unsafe _thread_locals().cast[Ptr[_Local]]()

// Destroys the first of `at`, a link of the calling thread's list.
bind _drop_local = fn(at: Ptr[Ptr[_Local]]): unsafe {
	let l = *at
	*at = (*l).next
	let destroy = (*l).destroy
	destroy(l)
	_release_key((*l).key)
	free(l)
	_note_kept(-1)
}

// The calling thread's value of the [`ThreadLocal`] with this key, or null.
bind _find_local = fn(key: Ptr[int]) Ptr[u8]: unsafe {
	let l = *_locals()
	while(not l.is_null()): {
		if((*l).key == key): func <- (*l).value
		l = (*l).next
	}
	null[u8]()
}

// Destroys all of the calling thread's [`ThreadLocal`] values, newest first, including any their
// destructors make. Threads from `std/thread` do this when they end; one that C code started has to
// do it itself. Nothing may use a pointer from [`ThreadLocal.get`] afterwards.
bind drop_thread_locals = fn(): unsafe { while(not (*_locals()).is_null()): _drop_local(_locals()) }

// Destroys what is left of the main thread's values when `main` returns: those whose [`ThreadLocal`] was
// destroyed by another thread.
define _MainLocals struct []
bind _MainLocals.drop = fn(&self): unsafe drop_thread_locals()
bind _main_locals = _MainLocals[]

// A value that each thread has its own copy of, for library and FFI code such as allocator caches.
// Application code should use a local variable in the thread's closure, or pass the value along.
//
// A thread's value is created when the thread first asks for it, and destroyed when the thread ends.
// Destroying the [`ThreadLocal`] destroys the value of the thread that does so. The main thread's other
// values are destroyed when `main` returns.
//
// # Example
// ```lowlight
// import "std/raw"
//
// bind DEPTH = raw.ThreadLocal[int].new(cl(): 0)
//
// bind enter = fn(): unsafe { *DEPTH.get() += 1 }
// ```
define ThreadLocal[T] struct [
	_key: _Key,
	_init: cl() T + Sendable + Shareable,
]

// Creates one whose values are made by `init`, which may run on several threads at once, and is destroyed
// by any of them.
bind ThreadLocal[T].new = fn(init: own cl() T + Sendable + Shareable) ThreadLocal[T]: unsafe {
	let key = alloc_uninit[int](1)
	key.write(1)
	ThreadLocal[T][_key: _Key[at: key], _init: own init]
}

// Returns a pointer to the calling thread's value. Use it only on this thread, and not after the
// value is destroyed.
//
// If the function that makes the value calls this itself, the value made by that inner call stays,
// and the other one is destroyed.
bind ThreadLocal[T].get = fn(self) Ptr[T]: unsafe {
	let found = _find_local(self._key.at)
	if(not found.is_null()): func <- found.cast[T]()
	let made = self._init()
	// The function may have asked for the value itself. Then pointers to that one may be in use.
	let nested = _find_local(self._key.at)
	if(not nested.is_null()): func <- nested.cast[T]()
	let value = alloc_uninit[T](1)
	value.write(own made)
	let fresh = alloc_uninit[_Local](1)
	fresh.write(_Local[
		key: self._key.at,
		value: value.cast[u8](),
		destroy: fn(l: Ptr[_Local]): unsafe {
			let at = (*l).value.cast[T]()
			{ let _ = at.read() }
			free(at)
		},
		next: *_locals(),
	])
	let _ = atomic_add(self._key.at, 1, Ordering.relaxed)
	*_locals() = fresh
	_note_kept(1)
	value
}

bind ThreadLocal[T].drop = fn(&self): unsafe {
	let at = _locals()
	while(not (*at).is_null()): {
		if((**at).key == self._key.at): {
			_drop_local(at)
			while <-
		}
		at = addr_of((**at).next)
	}
	_release_key(self._key.at)
}

@test("Lock and Condvar")
bind test_condvar = fn(): unsafe {
	let l = Lock.new()
	let cv = Condvar.new()
	cv.notify_one()
	l.lock()
	assert(not cv.wait_timeout(l, 1000))
	l.unlock()
}

@test("a Parker outlives the list it is on")
bind test_parker = fn(): {
	let waiting = WaitList.new()
	{
		let p = Parker.new()
		waiting.add(p)
		waiting.wake_all()
		p.park()
		assert(not p.park_timeout(0))
		waiting.remove(p)
		assert(waiting.is_empty())
		waiting.add(p)
	}
	assert(not waiting.is_empty())
	waiting.wake_one()
	assert(waiting.is_empty())
}
