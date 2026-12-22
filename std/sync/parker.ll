// Waiting and waking, shared by everything in std that blocks.
//
// A thread that must wait makes a [`Parker`], adds it to the [`WaitList`] of each thing that could
// wake it, and parks. Whoever changes something wakes the parkers on its list and does nothing else:
// it never takes another lock while holding its own, so two wakers can't deadlock. The woken thread
// takes the locks it needs, checks for itself whether to go on, and removes its parker.

import "std/raw"

// The current thread's id, or 0 in release builds.
extern ll_rt_lock_owner as _lock_owner: fn() int
extern ll_rt_mutex_new as _mutex_new: fn() raw.Ptr[u8]
extern ll_rt_mutex_free as _mutex_free: fn(m: raw.Ptr[u8])
extern ll_rt_mutex_lock as _mutex_lock: fn(m: raw.Ptr[u8])
extern ll_rt_mutex_unlock as _mutex_unlock: fn(m: raw.Ptr[u8])
extern ll_rt_cond_new as _cond_new: fn() raw.Ptr[u8]
extern ll_rt_cond_free as _cond_free: fn(c: raw.Ptr[u8])
extern ll_rt_cond_wait as _cond_wait: fn(c: raw.Ptr[u8], m: raw.Ptr[u8])
extern ll_rt_cond_wait_timeout as _cond_wait_timeout: fn(c: raw.Ptr[u8], m: raw.Ptr[u8], nanos: int) i32
extern ll_rt_cond_notify_one as _cond_notify_one: fn(c: raw.Ptr[u8])
extern ll_rt_deadline as _deadline: fn(nanos: int) int
extern ll_rt_time_left as _time_left: fn(deadline: int) int

// A plain operating-system lock, for library code that guards its own data. Most code wants
// [`Mutex`], which ties the lock to the value it protects.
//
// Nothing checks that it is held or released, so data guarded by it needs [`RawCell`] and `unsafe`.
@unsafe_guarantee(Sendable, Shareable)
define RawLock struct [_m: raw.Ptr[u8]]

// Creates an unlocked lock.
bind RawLock.new = fn() RawLock: RawLock[_m: unsafe _mutex_new()]

// Waits for the lock and takes it. Locking it twice on one thread deadlocks or panics.
bind RawLock.lock = fn(self): unsafe _mutex_lock(self._m)

// Releases the lock, which this thread must hold.
bind RawLock.unlock = fn(self): unsafe _mutex_unlock(self._m)

bind RawLock.drop = fn(&self): unsafe _mutex_free(self._m)

// Puts one thread to sleep until another wakes it. For library code that builds its own blocking
// operations.
@unsafe_guarantee(Sendable, Shareable)
define Parker struct [
	_lock: RawLock,
	_cond: raw.Ptr[u8],
	_woken: RawCell[bool],
]

// Creates a parker for the current thread.
bind Parker.new = fn() Parker: Parker[_lock: RawLock.new(), _cond: unsafe _cond_new(), _woken: RawCell[bool].new(false)]

// Sleeps until [`Parker.unpark`] is called, or returns at once if it was called since the last park.
bind Parker.park = fn(self): { let _ = self.park_timeout(-1) }

// Like [`Parker.park`], for at most `nanos` nanoseconds. Returns false if time ran out. A negative
// `nanos` waits forever.
bind Parker.park_timeout = fn(self, nanos: int) bool: unsafe {
	let deadline = if(nanos < 0): -1 else: _deadline(nanos)
	let woken = self._woken.get()
	self._lock.lock()
	while(not *woken): {
		if(nanos < 0): _cond_wait(self._cond, self._lock._m)
		else: if(_cond_wait_timeout(self._cond, self._lock._m, _time_left(deadline)) == i32(0)): while <-
	}
	let was_woken = *woken
	*woken = false
	self._lock.unlock()
	was_woken
}

// Wakes the parked thread, or makes its next park return at once.
bind Parker.unpark = fn(self): unsafe {
	self._lock.lock()
	*self._woken.get() = true
	_cond_notify_one(self._cond)
	self._lock.unlock()
}

bind Parker.drop = fn(&self): unsafe _cond_free(self._cond)

// The parkers of threads waiting for one thing, oldest first. It has no lock of its own: keep it
// next to the data it is about, under the same lock.
//
// # Safety
// A parker must stay where it is, and must not be destroyed, while it is on a list.
@unsafe_guarantee(Sendable, Shareable)
define WaitList struct [_waiters: [raw.Ptr[Parker]]]

// Creates an empty list.
bind WaitList.new = fn() WaitList: WaitList[_waiters: []]

// Reports whether nobody is waiting.
bind WaitList.is_empty = fn(self) bool: self._waiters.is_empty()

// Adds `p` at the end.
bind WaitList.add = fn(&self, p: raw.Ptr[Parker]): self._waiters.push(p)

// Removes `p`. Does nothing if it isn't on the list.
bind WaitList.remove = fn(&self, p: raw.Ptr[Parker]): {
	for(i in 0..self._waiters.len()): {
		if(unsafe (self._waiters[i].addr() == p.addr())): {
			let _ = self._waiters.remove(i)
			func <-
		}
	}
}

// Wakes everyone. They stay on the list until they remove themselves.
bind WaitList.wake_all = fn(self): { for(w in self._waiters): unsafe (*w).unpark() }

// Takes the thread that has waited longest off the list and wakes it.
bind WaitList.wake_one = fn(&self): { if(self._waiters.remove(0) as w): unsafe (*w).unpark() }
