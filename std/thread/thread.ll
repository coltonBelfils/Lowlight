// std/thread — Operating-system threads ([`spawn`]) and scopes of tasks that may borrow local
// variables ([`Scope`], [`TryScope`]).

import "std/raw"
import "std/sync"

extern ll_rt_thread_start as _thread_start: fn(entry: extern fn(raw.Ptr[u8]), arg: raw.Ptr[u8], name: raw.Ptr[u8]) raw.Ptr[u8]
extern ll_rt_thread_join as _thread_join: fn(t: raw.Ptr[u8])
extern ll_rt_thread_detach as _thread_detach: fn(t: raw.Ptr[u8])

// Starts a thread that runs `run` and then destroys it.
@track_caller
bind _start = fn(run: own cl(), name: string) raw.Ptr[u8]: unsafe {
	let arg = raw.alloc_uninit[cl()](1)
	arg.write(own run)
	let name_z = name._nul_terminated()
	let handle = _thread_start(_entry, arg.cast[u8](), raw.c_str(name_z))
	if(handle.is_null()): panic("cannot start a thread: the system refused")
	handle
}

bind _entry = extern fn(arg: raw.Ptr[u8]): unsafe {
	let p = arg.cast[cl()]()
	{
		let run = p.read()
		raw.free(p)
		run()
	}
	raw.drop_thread_locals()
}

// Where a thread leaves its result, owned by the thread and its handle together.
define _Slot[T] struct [
	refs: sync.Atomic[int],
	// Null until the thread is done, after it was joined, and always when T is `void`.
	value: raw.Ptr[T],
]

bind _release_slot[T] = fn(slot: raw.Ptr[_Slot[T]]): unsafe {
	if((*slot).refs.sub_with(1, Ordering.acq_rel) != 1): func <-
	comptime if(comp.type_name[T]() != "void"): {
		if(not (*slot).value.is_null()): {
			{ let _ = (*slot).value.read() }
			raw.free((*slot).value)
		}
	}
	{ let _ = slot.read() }
	raw.free(slot)
}

// A running thread that will produce a `T`. Destroying the handle lets the thread run on by itself.
@unsafe_guarantee(Sendable when T: Sendable, Shareable when T: Sendable)
define Thread[T] struct [
	// Null once joined.
	_handle: raw.Ptr[u8],
	_slot: raw.Ptr[_Slot[T]],
]

// Starts a thread that runs `f`. Join it to get the result.
//
// `f` can't borrow local variables, because the thread may outlive them; use a [`Scope`] for that.
// When `main` returns, the process ends without waiting for threads that were not joined, and while
// one is running, top-level values are not destroyed. Panics if the system refuses to start another
// thread.
//
// # Example
// ```lowlight
// let words = ["a", "bc"]
// let t = thread.spawn(cl(): words.join("").len())
// assert(t.join() == 3)
// ```
@track_caller
bind spawn[T: Sendable] = fn(f: own cl() T + Sendable) Thread[T]: spawn_named("", own f)

// Like [`spawn`], with a name that panic messages show.
@track_caller
bind spawn_named[T: Sendable] = fn(name: string, f: own cl() T + Sendable) Thread[T]: unsafe {
	let slot = raw.alloc_uninit[_Slot[T]](1)
	slot.write(_Slot[T][refs: sync.Atomic[int].new(2), value: raw.null[T]()])
	let handle = _start(cl(): unsafe {
		comptime if(comp.type_name[T]() == "void"): f()
		else: {
			let p = raw.alloc_uninit[T](1)
			p.write(f())
			(*slot).value = p
		}
		_release_slot(slot)
	}, name)
	Thread[T][_handle: handle, _slot: slot]
}

// Waits for the thread to finish and returns its result.
bind Thread[T].join = fn(own self) T: unsafe {
	let t = own self
	_thread_join(t._handle)
	t._handle = raw.null[u8]()
	comptime if(comp.type_name[T]() == "void"): _release_slot(t._slot)
	else: {
		let p = (*t._slot).value
		let value = p.read()
		raw.free(p)
		(*t._slot).value = raw.null[T]()
		_release_slot(t._slot)
		value
	}
}

// Lets the thread run on by itself. Its result is destroyed when it finishes.
bind Thread[T].detach = fn(own self): {}

bind Thread[T].drop = fn(&self): {
	if(unsafe self._handle.is_null()): func <-
	unsafe _thread_detach(self._handle)
	_release_slot(self._slot)
}

define _Task struct [
	run: cl(sync.CancelToken),
	token: sync.CancelToken,
	done: sync.Atomic[bool],
	handle: raw.Ptr[u8],
]

// Runs tasks on their own threads and waits for all of them when it is destroyed, so tasks may
// borrow any variable declared before the scope.
//
// Each task gets the scope's [`sync.CancelToken`]. Check it in long-running work, or pass it to
// blocking operations, so that [`Scope.cancel`] can stop them early.
//
// # Example
// ```lowlight
// let total = sync.Atomic[int].new(0)
// {
// 	let scope = thread.Scope.new()
// 	for(i in 1..=3): scope.spawn(cl(tok: sync.CancelToken): { let _ = total.add(i) })
// }
// assert(total.load() == 6)
// ```
define Scope struct [
	// In a cell, so that `spawn` can take a read-only `self`, and so that the tasks can point into it
	// when the scope moves.
	_state: raw.Cell[_ScopeState],
]

define _ScopeState struct [
	source: sync.CancelSource,
	tasks: [raw.Ptr[_Task]],
	// Finished tasks are joined once this many have piled up.
	sweep_at: int,
]

// Creates a scope with no tasks.
bind Scope.new = fn() Scope: _new_scope(sync.CancelSource.new())

// Creates a scope that is also cancelled when `parent` is, for use inside another scope's task.
bind Scope.child_of = fn(parent: sync.CancelToken) Scope: _new_scope(sync.CancelSource.child_of(parent))

bind _new_scope = fn(source: own sync.CancelSource) Scope:
	Scope[_state: raw.Cell[_ScopeState].new(_ScopeState[source: own source, tasks: [], sweep_at: 16])]

// Starts a thread that runs `task`. Panics if the system refuses to start another thread.
//
// What `task` borrows stays borrowed until the end of the scope's block.
@track_caller
bind Scope.spawn = fn(self, task: scoped own cl(sync.CancelToken) + Sendable): unsafe (*self._state.get()).spawn(own task)

@track_caller
bind _ScopeState.spawn = fn(&self, task: own cl(sync.CancelToken)): unsafe {
	if(self.tasks.len() >= self.sweep_at): {
		self.join(true)
		self.sweep_at = max(16, self.tasks.len() * 2)
	}
	let t = raw.alloc_uninit[_Task](1)
	t.write(_Task[run: own task, token: self.source.token(), done: sync.Atomic[bool].new(false), handle: raw.null[u8]()])
	(*t).handle = _start(cl(): unsafe {
		(*t).run((*t).token)
		(*t).done.store(true)
	}, "")
	self.tasks.push(t)
}

// Asks every task to stop, through its token.
bind Scope.cancel = fn(self): unsafe (*self._state.get()).source.cancel()

// Returns a handle to the token the tasks get.
bind Scope.token = fn(self) sync.CancelToken: unsafe (*self._state.get()).source.token()

// Waits for every task started so far.
bind Scope.wait = fn(self): unsafe (*self._state.get()).join(false)

bind _ScopeState.join = fn(&self, only_done: bool): unsafe {
	let tasks = self.tasks.copy()
	self.tasks.clear()
	for(t in tasks): {
		if(only_done and not (*t).done.load()): {
			self.tasks.push(t)
			next <-
		}
		_thread_join((*t).handle)
		{ let _ = t.read() }
		raw.free(t)
	}
}

bind Scope.drop = fn(&self): self.wait()

// A [`Scope`] whose tasks can fail. The first failure cancels the other tasks, and
// [`TryScope.wait`] returns it.
//
// # Example
// ```lowlight
// let scope = thread.TryScope.new()
// scope.spawn(cl(tok: sync.CancelToken): Status.fail_msg("no disk"))
// scope.spawn(cl(tok: sync.CancelToken): { tok.wait(); !.value })
// assert(not scope.wait().is_ok())
// ```
define TryScope struct [
	_scope: Scope,
	// In a cell, because the tasks point to it.
	_failure: raw.Cell[sync.Mutex[[Error]]],
]

// Creates a scope with no tasks.
bind TryScope.new = fn() TryScope: _new_try_scope(Scope.new())

// Creates a scope that is also cancelled when `parent` is.
bind TryScope.child_of = fn(parent: sync.CancelToken) TryScope: _new_try_scope(Scope.child_of(parent))

bind _new_try_scope = fn(scope: own Scope) TryScope:
	TryScope[_scope: own scope, _failure: raw.Cell[sync.Mutex[[Error]]].new(sync.Mutex[[Error]].new([]))]

// Starts a thread that runs `task`. Panics if the system refuses to start another thread.
//
// What `task` borrows stays borrowed until the end of the scope's block.
@track_caller
bind TryScope.spawn = fn(self, task: scoped own cl(sync.CancelToken) Status + Sendable): unsafe {
	let failure = self._failure.get()
	let state = self._scope._state.get()
	// The task gets a pointer to the source alone, because this thread changes the rest of the state.
	let source = raw.addr_of((*state).source)
	let run: cl(sync.CancelToken) Status = own task
	(*state).spawn(cl(tok: sync.CancelToken): unsafe {
		run(tok): default err(own e): {
			lock(&f in *failure): { if(f.is_empty()): f.push(own e) }
			(*source).cancel()
		}
	})
}

// Asks every task to stop, through its token.
bind TryScope.cancel = fn(self): self._scope.cancel()

// Returns a handle to the token the tasks get.
bind TryScope.token = fn(self) sync.CancelToken: self._scope.token()

// Waits for every task started so far. Returns the first failure since the last call, if any.
bind TryScope.wait = fn(self) Status: unsafe {
	self._scope.wait()
	let failed? = lock(&f in *self._failure.get()): f.pop()
	let e = failed? ?? func <- !.value
	!.err(own e)
}

bind TryScope.drop = fn(&self): self._scope.wait()

@test("spawn returns a result")
bind test_spawn = fn(): {
	let xs = [1, 2, 3]
	let t = spawn(cl(): xs + [4])
	assert(t.join().len() == 4)
	let named = spawn_named("worker", cl(): "done")
	assert(named.join() == "done")
	let quiet = spawn(cl(): println(""))
	quiet.join()
}

@test("a detached thread runs on")
bind test_detach = fn(): {
	let src = sync.CancelSource.new()
	let tok = src.token()
	let t = spawn(cl(): { src.cancel(); [1] })
	t.detach()
	tok.wait()
}

@test("Scope tasks borrow and are joined")
bind test_scope = fn(): {
	let total = sync.Atomic[int].new(0)
	let xs = [1, 2, 3, 4]
	{
		let scope = Scope.new()
		for(i in 0..100): scope.spawn(cl(_: sync.CancelToken): { let _ = total.add(xs[i % 4]) })
		scope.wait()
		assert(total.load() == 250)
		scope.spawn(cl(tok: sync.CancelToken): { tok.wait(); let _ = total.add(1) })
		scope.cancel()
	}
	assert(total.load() == 251)
}

@test("cancelling a scope reaches nested scopes")
bind test_nested_scope = fn(): {
	let stopped = sync.Atomic[int].new(0)
	let scope = Scope.new()
	scope.spawn(cl(tok: sync.CancelToken): {
		let inner = Scope.child_of(tok)
		for(_ in 0..3): inner.spawn(cl(t: sync.CancelToken): { t.wait(); let _ = stopped.add(1) })
	})
	scope.cancel()
	scope.wait()
	assert(stopped.load() == 3)
}

@test("TryScope stops at the first failure")
bind test_try_scope = fn(): {
	let scope = TryScope.new()
	scope.spawn(cl(tok: sync.CancelToken): { tok.wait(); Status.fail_msg("second") })
	scope.spawn(cl(_: sync.CancelToken): Status.fail_msg("first"))
	let res! = scope.wait()
	assert(not res!.is_ok())
	assert("${res!}".contains("first"))
	scope.spawn(cl(_: sync.CancelToken): !.value)
	assert(scope.wait().is_ok())
}

bind _test_local = raw.ThreadLocal[[int]].new(cl(): [])

@test("ThreadLocal")
bind test_thread_local = fn(): unsafe {
	(*_test_local.get()).push(1)
	let other = spawn(cl() int: unsafe { (*_test_local.get()).push(2); (*_test_local.get()).push(3); (*_test_local.get()).len() })
	assert(other.join() == 2 and (*_test_local.get()).len() == 1)
	let a = raw.ThreadLocal[string].new(cl(): "a")
	{ let b = raw.ThreadLocal[string].new(cl(): "b"); assert(*a.get() == "a" and *b.get() == "b") }
	assert(*a.get() == "a")
}
