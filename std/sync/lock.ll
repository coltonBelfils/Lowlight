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

// What a lock guards, in one piece of memory.
define _Locked[T] struct [
	// The thread holding the lock exclusively, or 0. Always 0 in release builds. Threads look at it
	// without holding the lock, so it is only used atomically.
	owner: int,
	waiters: raw.WaitList,
	value: T,
]

bind _Locked[T].cell = fn(value: own T) raw.Cell[_Locked[T]]:
	raw.Cell[_Locked[T]].new(_Locked[T][owner: 0, waiters: raw.WaitList.new(), value: own value])

// These take a pointer because a read-only `self` may be a copy.
@track_caller
bind _check_not_owner[T] = fn(s: raw.Ptr[_Locked[T]]): unsafe {
	let me = _lock_owner()
	if(me != 0 and raw.atomic_load(raw.addr_of((*s).owner), Ordering.relaxed) == me): panic("this thread already holds this lock")
}

bind _set_owner[T] = fn(s: raw.Ptr[_Locked[T]], owner: int): unsafe raw.atomic_store(raw.addr_of((*s).owner), owner, Ordering.relaxed)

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
	_state: raw.Cell[_Locked[T]],
]

// Creates an unlocked mutex holding `value`.
bind Mutex[T].new = fn(value: own T) Mutex[T]: Mutex[T][
	_lock: raw.Lock.new(),
	_state: _Locked[T].cell(own value),
]

// Destroys the mutex and returns its value.
bind Mutex[T].into_inner = fn(own self) T: {
	let state = self._state.into_inner()
	own state.value
}

@track_caller
bind Mutex[T].acquire = fn(self) raw.Ptr[T]: unsafe {
	let s = self._state.get()
	_check_not_owner(s)
	self._lock.lock()
	_set_owner(s, _lock_owner())
	raw.addr_of((*s).value)
}

bind Mutex[T].release = fn(self): {
	unsafe { (*self._state.get()).waiters.wake_all() }
	self._unlock()
}

bind Mutex[T]._unlock = fn(self): {
	_set_owner(self._state.get(), 0)
	unsafe self._lock.unlock()
}

bind Mutex[T].wait = fn(self, timeout_ns: int) bool: unsafe {
	let parker = raw.Parker.new()
	(*self._state.get()).waiters.add(parker)
	self._unlock()
	let woken = parker.park_timeout(timeout_ns)
	let _ = self.acquire()
	(*self._state.get()).waiters.remove(parker)
	woken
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
	_state: raw.Cell[_Locked[T]],
]

// Creates an unlocked lock holding `value`.
bind RwLock[T].new = fn(value: own T) RwLock[T]: RwLock[T][
	_lock: _RawRwLock[_l: unsafe _rwlock_new()],
	_state: _Locked[T].cell(own value),
]

// Destroys the lock and returns its value.
bind RwLock[T].into_inner = fn(own self) T: {
	let state = self._state.into_inner()
	own state.value
}

@track_caller
bind RwLock[T].acquire = fn(self) raw.Ptr[T]: unsafe {
	let s = self._state.get()
	_check_not_owner(s)
	_rwlock_write(self._lock._l)
	_set_owner(s, _lock_owner())
	raw.addr_of((*s).value)
}

bind RwLock[T].release = fn(self): {
	unsafe { (*self._state.get()).waiters.wake_all() }
	self._unlock()
}

bind RwLock[T]._unlock = fn(self): {
	_set_owner(self._state.get(), 0)
	unsafe _rwlock_write_unlock(self._lock._l)
}

@track_caller
bind RwLock[T].acquire_shared = fn(self) raw.Ptr[T]: unsafe {
	let s = self._state.get()
	_check_not_owner(s)
	_rwlock_read(self._lock._l)
	raw.addr_of((*s).value)
}

bind RwLock[T].release_shared = fn(self): unsafe _rwlock_read_unlock(self._lock._l)

bind RwLock[T].wait = fn(self, timeout_ns: int) bool: unsafe {
	let parker = raw.Parker.new()
	(*self._state.get()).waiters.add(parker)
	self._unlock()
	let woken = parker.park_timeout(timeout_ns)
	let _ = self.acquire()
	(*self._state.get()).waiters.remove(parker)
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
