import "std/raw"
import "std/time"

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
	_lock: RawLock,
	// The thread holding the lock, or 0. Always 0 in release builds.
	_owner: Atomic[int],
	_waiters: RawCell[WaitList],
	_cell: RawCell[T],
]

// Creates an unlocked mutex holding `value`.
bind Mutex[T].new = fn(value: own T) Mutex[T]: Mutex[T][
	_lock: RawLock.new(),
	_owner: Atomic[int].new(0),
	_waiters: RawCell[WaitList].new(WaitList.new()),
	_cell: RawCell[T].new(own value),
]

// Destroys the mutex and returns its value.
bind Mutex[T].into_inner = fn(own self) T: self._cell.into_inner()

@track_caller
bind Mutex[T].acquire = fn(self) raw.Ptr[T]: {
	_check_not_owner(self._owner)
	self._lock.lock()
	self._owner.store_with(unsafe _lock_owner(), Ordering.relaxed)
	self._cell.get()
}

bind Mutex[T].release = fn(self): {
	unsafe { (*self._waiters.get()).wake_all() }
	self._unlock()
}

bind Mutex[T]._unlock = fn(self): {
	self._owner.store_with(0, Ordering.relaxed)
	self._lock.unlock()
}

bind Mutex[T].wait = fn(self, timeout_ns: int) bool: unsafe {
	let parker = Parker.new()
	(*self._waiters.get()).add(raw.addr_of(parker))
	self._unlock()
	let woken = parker.park_timeout(timeout_ns)
	let _ = self.acquire()
	(*self._waiters.get()).remove(raw.addr_of(parker))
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
	_waiters: RawCell[WaitList],
	_cell: RawCell[T],
]

// Creates an unlocked lock holding `value`.
bind RwLock[T].new = fn(value: own T) RwLock[T]: RwLock[T][
	_lock: _RawRwLock[_l: unsafe _rwlock_new()],
	_owner: Atomic[int].new(0),
	_waiters: RawCell[WaitList].new(WaitList.new()),
	_cell: RawCell[T].new(own value),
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
	let parker = Parker.new()
	(*self._waiters.get()).add(raw.addr_of(parker))
	self._unlock()
	let woken = parker.park_timeout(timeout_ns)
	let _ = self.acquire()
	(*self._waiters.get()).remove(raw.addr_of(parker))
	woken
}

// A condition variable, for `unsafe` code that builds its own primitives on a [`Mutex`]. Other code
// should use `lock ... when(cond)`, which can't miss a wake-up.
//
// # Safety
// The thread calling [`Condvar.wait`] must hold `m`, from a `lock` around the call.
@unsafe_guarantee(Sendable, Shareable)
define Condvar struct [
	_lock: RawLock,
	_waiters: RawCell[WaitList],
]

// Creates a condition variable with nobody waiting.
bind Condvar.new = fn() Condvar: Condvar[_lock: RawLock.new(), _waiters: RawCell[WaitList].new(WaitList.new())]

// Releases `m`, sleeps until notified, and takes `m` again.
bind Condvar.wait[T] = fn(self, m: raw.Ptr[Mutex[T]]): { let _ = self._wait(m, -1) }

// Like [`Condvar.wait`], for at most `timeout`. Returns false if time ran out.
bind Condvar.wait_timeout[T] = fn(self, m: raw.Ptr[Mutex[T]], timeout: time.Duration) bool: self._wait(m, _nanos(timeout))

bind Condvar._wait[T] = fn(self, m: raw.Ptr[Mutex[T]], nanos: int) bool: unsafe {
	let parker = Parker.new()
	self._lock.lock()
	(*self._waiters.get()).add(raw.addr_of(parker))
	self._lock.unlock()
	(*m).release()
	let woken = parker.park_timeout(nanos)
	self._lock.lock()
	(*self._waiters.get()).remove(raw.addr_of(parker))
	self._lock.unlock()
	let _ = (*m).acquire()
	// It may have been notified just after time ran out.
	woken or parker.park_timeout(0)
}

// Wakes the thread that has waited longest, if any.
bind Condvar.notify_one = fn(self): unsafe {
	self._lock.lock()
	(*self._waiters.get()).wake_one()
	self._lock.unlock()
}

// Wakes every waiting thread.
bind Condvar.notify_all = fn(self): unsafe {
	self._lock.lock()
	(*self._waiters.get()).wake_all()
	self._lock.unlock()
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
	let cv = Condvar.new()
	lock(n in m): { let _ = n; assert(not unsafe cv.wait_timeout(raw.addr_of(m), soon)) }
}
