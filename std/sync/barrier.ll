import "std/raw"

extern ll_rt_thread_id as _thread_id: fn() int

// Locks `m` once `ready` is true for its value and returns a pointer to the value. Returns null,
// with `m` unlocked, if `tok` is cancelled first.
bind _acquire_until[T] = fn(m: Mutex[T], tok: CancelToken, ready: scoped cl(T) bool) raw.Ptr[T]: unsafe {
	let parker = Parker.new()
	tok.add_waiter(raw.addr_of(parker))
	let p = m.acquire()
	(*m._waiters.get()).add(raw.addr_of(parker))
	let ok = ready(*p)
	while(not ok and not tok.is_cancelled()): {
		m._unlock()
		parker.park()
		let _ = m.acquire()
		ok = ready(*p)
	}
	(*m._waiters.get()).remove(raw.addr_of(parker))
	if(not ok): m._unlock()
	tok.remove_waiter(raw.addr_of(parker))
	if(ok): p else: raw.null[T]()
}

define _BarrierState struct [arrived: int, round: int]

// Makes a fixed number of threads wait until all of them have arrived. It can be used again for the
// next round right away.
//
// # Example
// ```lowlight
// let barrier = sync.Barrier.new(1)
// if(barrier.wait().is_leader): println("everyone is here")
// ```
define Barrier struct [
	_count: int,
	_state: Mutex[_BarrierState],
]

// What [`Barrier.wait`] returns.
@derive(Equatable, Printable)
define BarrierWait struct [
	// True for exactly one of the threads in each round: the last to arrive.
	is_leader: bool,
]

// Creates a barrier for `count` threads. Panics if `count` is below 1.
@track_caller
bind Barrier.new = fn(count: int) Barrier: {
	if(count < 1): panic("a Barrier needs at least 1 thread, got $count")
	Barrier[_count: count, _state: Mutex[_BarrierState].new(_BarrierState[arrived: 0, round: 0])]
}

// Counts this thread as arrived. Returns true if it was the last one, which starts the next round.
bind Barrier._arrive = fn(self, s: &_BarrierState) bool: {
	s.arrived += 1
	if(s.arrived < self._count): func <- false
	s.arrived = 0
	s.round += 1
	true
}

// Waits until every thread of this round has called it.
bind Barrier.wait = fn(self) BarrierWait: {
	let round = -1
	lock(&s in self._state): {
		if(not self._arrive(&s)): round = s.round
	}
	if(round >= 0): lock(s in self._state) when(s.round != round): {}
	BarrierWait[is_leader: round < 0]
}

// Like [`Barrier.wait`], but gives up when `tok` is cancelled. It then returns `none`, and the
// round still needs another thread.
bind Barrier.wait_until = fn(self, tok: CancelToken) ?BarrierWait: {
	let round = -1
	lock(&s in self._state): {
		if(not self._arrive(&s)): round = s.round
	}
	if(round < 0): func <- BarrierWait[is_leader: true]
	if(unsafe _acquire_until(self._state, tok, cl(s: _BarrierState): s.round != round).is_null()): {
		// The round may have ended just after the wait did.
		let left = lock(&s in self._state): {
			if(s.round == round): { s.arrived -= 1; true } else: false
		}
		func <- if(left): none else: BarrierWait[is_leader: false]
	}
	self._state.release()
	BarrierWait[is_leader: false]
}

// Lets threads wait until something has happened a number of times. Unlike a [`Barrier`] it is used
// once, and the threads that count need not wait.
//
// # Example
// ```lowlight
// let ready = sync.Latch.new(2)
// ready.count_down()
// ready.count_down()
// ready.wait()
// ```
define Latch struct [_left: Mutex[int]]

// Creates a latch that opens after `count` calls to [`Latch.count_down`]. Panics if `count` is negative.
@track_caller
bind Latch.new = fn(count: int) Latch: {
	if(count < 0): panic("a Latch can't count down from $count")
	Latch[_left: Mutex[int].new(count)]
}

// Counts one down. Does nothing once the latch is open.
bind Latch.count_down = fn(self): lock(&n in self._left): { if(n > 0): n -= 1 }

// Waits until the latch is open.
bind Latch.wait = fn(self): lock(n in self._left) when(n == 0): {}

// Like [`Latch.wait`], but returns false if `tok` is cancelled first.
bind Latch.wait_until = fn(self, tok: CancelToken) bool: {
	if(unsafe _acquire_until(self._left, tok, cl(n: int): n == 0).is_null()): func <- false
	self._left.release()
	true
}

@derive(Equatable)
define _OnceState enum [idle, running, done]

// Runs something once, however many threads ask for it.
//
// # Example
// ```lowlight
// let once = sync.Once.new()
// let n = 0
// for(_ in 0..3): once.call(cl(): { &n += 1 })
// assert(n == 1)
// ```
define Once struct [
	_done: Atomic[bool],
	// The thread running the closure, or 0.
	_runner: Atomic[int],
	_state: Mutex[_OnceState],
]

// Creates one that has not run yet.
bind Once.new = fn() Once: Once[
	_done: Atomic[bool].new(false),
	_runner: Atomic[int].new(0),
	_state: Mutex[_OnceState].new(_OnceState.idle),
]

// Reports whether the closure has finished.
bind Once.is_done = fn(self) bool: self._done.load_with(Ordering.acquire)

// Runs `f` if no call has run its closure yet. Otherwise waits until that closure has finished.
// Panics if the closure calls this on the same [`Once`], which could never finish.
@track_caller
bind Once.call = fn(self, f: scoped cl()): {
	if(self.is_done()): func <-
	let me = unsafe _thread_id()
	if(self._runner.load_with(Ordering.relaxed) == me): panic("a Once called itself")
	let mine = lock(&s in self._state) when(s != _OnceState.running): {
		let idle = s == _OnceState.idle
		if(idle): s = _OnceState.running
		idle
	}
	if(not mine): func <-
	self._runner.store_with(me, Ordering.relaxed)
	f()
	self._runner.store_with(0, Ordering.relaxed)
	self._done.store_with(true, Ordering.release)
	lock(&s in self._state): s = _OnceState.done
}

@test("Barrier, Latch and Once on one thread")
bind test_barrier = fn(): {
	let src = CancelSource.new()
	let b = Barrier.new(1)
	assert(b.wait().is_leader and b.wait().is_leader)
	let two = Barrier.new(2)
	let latch = Latch.new(1)
	src.cancel()
	assert(two.wait_until(src.token()) == none and not latch.wait_until(src.token()))
	latch.count_down()
	latch.count_down()
	latch.wait()
	assert(latch.wait_until(src.token()))
	let once = Once.new()
	let n = 0
	for(_ in 0..3): once.call(cl(): { &n += 1 })
	assert(n == 1 and once.is_done())
}
