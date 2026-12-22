import "std/raw"
import "std/time"

// What tokens and their source share, counted by the handles to it.
define _CancelState struct [
	refs: Atomic[int],
	cancelled: Atomic[bool],
	// Guards the fields below. `lock` of a parent may be held while looking at a child's `refs`,
	// but never while taking the child's lock.
	lock: RawLock,
	waiters: WaitList,
	children: [raw.Ptr[_CancelState]],
	// A counted handle, or null.
	parent: raw.Ptr[_CancelState],
]

bind _new_state = fn(parent: raw.Ptr[_CancelState]) raw.Ptr[_CancelState]: unsafe {
	let s = raw.alloc[_CancelState](1)
	s.write(_CancelState[
		refs: Atomic[int].new(1),
		cancelled: Atomic[bool].new(false),
		lock: RawLock.new(),
		waiters: WaitList.new(),
		children: [],
		parent: parent,
	])
	if(not parent.is_null()): {
		let _ = (*parent).refs.add_with(1, Ordering.relaxed)
		(*parent).lock.lock()
		(*parent).children.push(s)
		if((*parent).cancelled.load()): (*s).cancelled.store(true)
		(*parent).lock.unlock()
	}
	s
}

bind _release_state = fn(state: raw.Ptr[_CancelState]): unsafe {
	let s = state
	while(not s.is_null()): {
		if((*s).refs.sub_with(1, Ordering.acq_rel) != 1): func <-
		let parent = (*s).parent
		if(not parent.is_null()): {
			(*parent).lock.lock()
			for(i in 0..(*parent).children.len()): {
				if((*parent).children[i].addr() == s.addr()): {
					let _ = (*parent).children.swap_remove(i)
					for <-
				}
			}
			(*parent).lock.unlock()
		}
		{ let _ = s.read() }
		raw.free(s)
		s = parent
	}
}

// Takes a handle to `s` unless its last one is already gone.
bind _try_retain = fn(s: raw.Ptr[_CancelState]) bool: unsafe {
	let n = (*s).refs.load_with(Ordering.relaxed)
	while(n > 0): {
		let seen = (*s).refs.compare_exchange_with(n, n + 1, Ordering.acquire, Ordering.relaxed): default mismatch(m): {
			n = m
			next <-
		}
		func <- seen > 0
	}
	false
}

bind _cancel_all = fn(root: raw.Ptr[_CancelState]): unsafe {
	let _ = (*root).refs.add_with(1, Ordering.relaxed)
	let todo = [root]
	while(not todo.is_empty()): {
		let s = todo.pop() ?? root
		(*s).lock.lock()
		(*s).cancelled.store(true)
		(*s).waiters.wake_all()
		for(c in (*s).children): { if(_try_retain(c)): todo.push(c) }
		(*s).lock.unlock()
		_release_state(s)
	}
}

// Tells running work that it should stop.
//
// Cancelling is a request: work stops when it checks [`CancelToken.is_cancelled`], or when a blocking
// operation that takes a token returns early. Code that does neither runs to completion.
//
// Get one from a `thread.Scope`, which passes it to each task, or from a [`CancelSource`].
@unsafe_guarantee(Sendable, Shareable)
define CancelToken struct [_state: raw.Ptr[_CancelState]]

// Reports whether the work was asked to stop.
bind CancelToken.is_cancelled = fn(self) bool: unsafe (*self._state).cancelled.load()

// Returns another handle to the same token, to move into a task.
bind CancelToken.handle = fn(self) CancelToken: unsafe {
	let _ = (*self._state).refs.add_with(1, Ordering.relaxed)
	CancelToken[_state: self._state]
}

// Sleeps for `d`, or until cancelled. Returns false if it was cancelled.
bind CancelToken.sleep = fn(self, d: time.Duration) bool: self._wait(_nanos(d))

// Waits until cancelled.
bind CancelToken.wait = fn(self): { let _ = self._wait(-1) }

// Returns false if cancelled before `nanos` nanoseconds passed.
bind CancelToken._wait = fn(self, nanos: int) bool: unsafe {
	let parker = Parker.new()
	self.add_waiter(raw.addr_of(parker))
	let woken = self.is_cancelled() or parker.park_timeout(nanos)
	self.remove_waiter(raw.addr_of(parker))
	not woken
}

// Adds `p` to the parkers woken by cancelling. Check [`CancelToken.is_cancelled`] after adding and
// before parking. For library code, under the rules of [`WaitList`].
bind CancelToken.add_waiter = fn(self, p: raw.Ptr[Parker]): unsafe {
	(*self._state).lock.lock()
	(*self._state).waiters.add(p)
	(*self._state).lock.unlock()
}

// Removes `p` again.
bind CancelToken.remove_waiter = fn(self, p: raw.Ptr[Parker]): unsafe {
	(*self._state).lock.lock()
	(*self._state).waiters.remove(p)
	(*self._state).lock.unlock()
}

bind CancelToken.drop = fn(&self): _release_state(self._state)

// Makes a [`CancelToken`] and cancels it. Destroying the source cancels nothing.
//
// # Example
// ```lowlight
// let stop = sync.CancelSource.new()
// let tok = stop.token()
// stop.cancel()
// assert(tok.is_cancelled())
// ```
@unsafe_guarantee(Sendable, Shareable)
define CancelSource struct [_token: CancelToken]

// Creates a source whose token is not cancelled yet.
bind CancelSource.new = fn() CancelSource: CancelSource[_token: CancelToken[_state: _new_state(unsafe raw.null[_CancelState]())]]

// Creates a source that is also cancelled when `parent` is.
bind CancelSource.child_of = fn(parent: CancelToken) CancelSource: CancelSource[_token: CancelToken[_state: _new_state(parent._state)]]

// Returns a handle to the source's token.
bind CancelSource.token = fn(self) CancelToken: self._token.handle()

// Cancels the token and every token made from it with [`CancelSource.child_of`].
bind CancelSource.cancel = fn(self): _cancel_all(self._token._state)

@test("cancelling reaches child tokens but not parents")
bind test_cancel_tree = fn(): {
	let root = CancelSource.new()
	let mid = CancelSource.child_of(root.token())
	let leaf = CancelSource.child_of(mid.token())
	let other = CancelSource.child_of(root.token())
	{ let gone = CancelSource.child_of(mid.token()); assert(not gone.token().is_cancelled()) }
	mid.cancel()
	assert(leaf.token().is_cancelled() and not root.token().is_cancelled() and not other.token().is_cancelled())
	assert(CancelSource.child_of(mid.token()).token().is_cancelled(), "a child of a cancelled token starts cancelled")
	root.cancel()
	assert(other.token().is_cancelled())
	other.token().wait()
}

@test("CancelToken.sleep")
bind test_cancel_sleep = fn(): {
	let src = CancelSource.new()
	assert(src.token().sleep(time.Duration.from_millis(1.0)))
	src.cancel()
	assert(not src.token().sleep(time.Duration.from_secs(60.0)))
}
