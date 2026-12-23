import "std/raw"
import "std/time"

// The current thread's id, or 0 in release builds.
extern ll_rt_lock_owner as _lock_owner: fn() int
extern ll_rt_rwlock_new as _rwlock_new: fn() raw.Ptr[u8]
extern ll_rt_rwlock_free as _rwlock_free: fn(l: raw.Ptr[u8])
extern ll_rt_rwlock_read as _rwlock_read: fn(l: raw.Ptr[u8])
extern ll_rt_rwlock_read_unlock as _rwlock_read_unlock: fn(l: raw.Ptr[u8])
extern ll_rt_rwlock_write as _rwlock_write: fn(l: raw.Ptr[u8])
extern ll_rt_rwlock_write_unlock as _rwlock_write_unlock: fn(l: raw.Ptr[u8])

// A value that one thread at a time can use, inside a `lock` block.
//
// Locking it again on the thread that already holds it panics in debug builds. Release builds don't
// check, and deadlock or panic.
//
// # Example
// ```lowlight
// let total = sync.Mutex[int].new(0)
// lock(&t in total): t += 1
// assert(lock(t in total): t == 1)
// ```
//
// To wait until the value changes, add a condition:
//
// ```lowlight
// let job? = lock(&q in queue) when(not q.is_empty()): q.pop()
// ```
@unsafe_guarantee(Lockable, Sendable when T: Sendable, Shareable when T: Sendable)
define Mutex[T] struct [
	_lock: raw.Lock,
	// The thread holding the lock, or 0. Always 0 in release builds.
	_owner: Atomic[int],
	_waiters: raw.Cell[raw.WaitList],
	_cell: raw.Cell[T],
]

// Creates an unlocked mutex holding `value`.
bind Mutex[T].new = fn(value: own T) Mutex[T]: Mutex[T][
	_lock: raw.Lock.new(),
	_owner: Atomic[int].new(0),
	_waiters: raw.Cell[raw.WaitList].new(raw.WaitList.new()),
	_cell: raw.Cell[T].new(own value),
]

// Destroys the mutex and returns its value.
bind Mutex[T].into_inner = fn(own self) T: self._cell.into_inner()

@track_caller
bind Mutex[T].acquire = fn(self) raw.Ptr[T]: {
	_check_not_owner(self._owner)
	unsafe self._lock.lock()
	self._owner.store_with(unsafe _lock_owner(), Ordering.relaxed)
	self._cell.get()
}

bind Mutex[T].release = fn(self): {
	unsafe { (*self._waiters.get()).wake_all() }
	self._unlock()
}

bind Mutex[T]._unlock = fn(self): {
	self._owner.store_with(0, Ordering.relaxed)
	unsafe self._lock.unlock()
}

bind Mutex[T].wait = fn(self, timeout_ns: int) bool: unsafe {
	let parker = raw.Parker.new()
	(*self._waiters.get()).add(parker)
	self._unlock()
	let woken = parker.park_timeout(timeout_ns)
	let _ = self.acquire()
	(*self._waiters.get()).remove(parker)
	woken
}

@track_caller
bind _check_not_owner = fn(owner: Atomic[int]): {
	let me = unsafe _lock_owner()
	if(me != 0 and owner.load_with(Ordering.relaxed) == me): panic("this thread already holds this lock")
}

@unsafe_guarantee(Sendable, Shareable)
define _RawRwLock struct [_l: raw.Ptr[u8]]

bind _RawRwLock.drop = fn(&self): unsafe _rwlock_free(self._l)

// A value that many threads can read at once, or one can change, inside a `lock` block.
//
// `lock(v in rw)` reads and `lock(&v in rw)` changes. Use it when reads are long and far more common
// than changes; otherwise [`Mutex`] is usually faster. Locking it on a thread that is already
// changing it panics in debug builds. Release builds don't check that, and no build checks changing
// it on a thread that is already reading it: both deadlock or panic.
//
// # Example
// ```lowlight
// let names = sync.RwLock[[string]].new(["ann"])
// lock(&n in names): n.push("bob")
// assert(lock(n in names): n.len() == 2)
// ```
@unsafe_guarantee(Lockable, Sendable when T: Sendable, Shareable when T: Sendable + Shareable)
define RwLock[T] struct [
	_lock: _RawRwLock,
	// The thread holding the lock exclusively, or 0. Always 0 in release builds.
	_owner: Atomic[int],
	_waiters: raw.Cell[raw.WaitList],
	_cell: raw.Cell[T],
]

// Creates an unlocked lock holding `value`.
bind RwLock[T].new = fn(value: own T) RwLock[T]: RwLock[T][
	_lock: _RawRwLock[_l: unsafe _rwlock_new()],
	_owner: Atomic[int].new(0),
	_waiters: raw.Cell[raw.WaitList].new(raw.WaitList.new()),
	_cell: raw.Cell[T].new(own value),
]

// Destroys the lock and returns its value.
bind RwLock[T].into_inner = fn(own self) T: self._cell.into_inner()

@track_caller
bind RwLock[T].acquire = fn(self) raw.Ptr[T]: {
	_check_not_owner(self._owner)
	unsafe _rwlock_write(self._lock._l)
	self._owner.store_with(unsafe _lock_owner(), Ordering.relaxed)
	self._cell.get()
}

bind RwLock[T].release = fn(self): {
	unsafe { (*self._waiters.get()).wake_all() }
	self._unlock()
}

bind RwLock[T]._unlock = fn(self): {
	self._owner.store_with(0, Ordering.relaxed)
	unsafe _rwlock_write_unlock(self._lock._l)
}

@track_caller
bind RwLock[T].acquire_shared = fn(self) raw.Ptr[T]: {
	_check_not_owner(self._owner)
	unsafe _rwlock_read(self._lock._l)
	self._cell.get()
}

bind RwLock[T].release_shared = fn(self): unsafe _rwlock_read_unlock(self._lock._l)

bind RwLock[T].wait = fn(self, timeout_ns: int) bool: unsafe {
	let parker = raw.Parker.new()
	(*self._waiters.get()).add(parker)
	self._unlock()
	let woken = parker.park_timeout(timeout_ns)
	let _ = self.acquire()
	(*self._waiters.get()).remove(parker)
	woken
}

// A duration as a timeout: negative ones mean no time, not forever.
bind _nanos = fn(d: time.Duration) int: if(d.nanos < 0): 0 else: d.nanos

@test("Mutex and RwLock guard their value")
bind test_locks = fn(): {
	let m = Mutex[[int]].new([1])
	lock(&xs in m): xs.push(2)
	assert(lock(xs in m): xs.len() == 2)
	let left = m.into_inner()
	assert(left.len() == 2)

	let rw = RwLock[string].new("a")
	lock(&s in rw): s.push("b")
	assert(lock(s in rw): s == "ab")
	assert(rw.into_inner() == "ab")
}

@test("lock ... when(cond) timeout(d) gives up")
bind test_lock_timeout = fn(): {
	let soon = time.Duration.from_millis(5.0)
	let m = Mutex[int].new(0)
	let rw = RwLock[int].new(0)
	let a? = lock(&n in m) when(n > 0) timeout(soon): n
	let b? = lock(&n in rw) when(n > 0) timeout(soon): n
	let c? = lock(&n in m) when(n == 0) timeout(soon): n
	assert(a? == none and b? == none and c? == 0)
}
