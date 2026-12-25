// std/channel — Channels that pass values between threads ([`bounded`], [`unbounded`]).

import "std/raw"
import "std/sync"
import "std/time"

extern ll_rt_deadline as _deadline: fn(nanos: int) int
extern ll_rt_time_left as _time_left: fn(deadline: int) int

define _Item[T] struct [id: int, value: T]

define _State[T] struct [
	// The queue, oldest first: `front` reversed, then `back`.
	front: [_Item[T]],
	back: [_Item[T]],
	next_id: int,
	senders: int,
	receivers: int,
	// How many threads are blocked in a `recv`. Each takes a value that is queued before it leaves.
	receiving: int,
	recv_waiters: raw.WaitList,
	send_waiters: raw.WaitList,
]

define _Chan[T] struct [
	refs: sync.Atomic[int],
	// The most values that can wait, 0 for a rendezvous, or -1 for no limit.
	capacity: int,
	lock: raw.Lock,
	state: raw.Cell[_State[T]],
]

bind _State[T].len = fn(self) int: self.front.len() + self.back.len()

bind _State[T].push = fn(&self, value: own T) int: {
	let id = self.next_id
	self.next_id += 1
	self.back.push(_Item[T][id: id, value: own value])
	id
}

bind _State[T].pop = fn(&self) ?T: {
	if(self.front.is_empty()): {
		while(not self.back.is_empty()): {
			let item = self.back.must_swap_remove(self.back.len() - 1)
			self.front.push(own item)
		}
	}
	let item = self.front.pop() ?? func <- none
	own item.value
}

// Takes item `id` back out, or returns `none` if a receiver has it.
bind _State[T].take_back = fn(&self, id: int) ?T: {
	for(i in 0..self.back.len()): {
		if(self.back[i].id == id): { let item = self.back.must_remove(i); func <- own item.value }
	}
	for(i in 0..self.front.len()): {
		if(self.front[i].id == id): { let item = self.front.must_remove(i); func <- own item.value }
	}
	none
}

bind _State[T].has = fn(self, id: int) bool: {
	for(item in self.back): { if(item.id == id): func <- true }
	for(item in self.front): { if(item.id == id): func <- true }
	false
}

// What [`Receiver.try_recv`], [`Receiver.recv_timeout`] and [`Receiver.recv_until`] return.
@must_use
define RecvResult[T] result [
	value: T,
	// Nothing arrived before the operation gave up.
	empty,
	// Every sender is gone and nothing is left.
	closed,
]

// What [`Sender.send`] returns.
@must_use
define SendResult[T] result [
	value,
	// Every receiver is gone. Holds the value that was not sent.
	closed: T,
]

// What [`Sender.try_send`], [`Sender.send_timeout`] and [`Sender.send_until`] return.
@must_use
define TrySendResult[T] result [
	value,
	// No room was free before the operation gave up. Holds the value that was not sent.
	full: T,
	// Every receiver is gone. Holds the value that was not sent.
	closed: T,
]

// The sending end of a channel. Destroying the last one closes the channel.
@unsafe_guarantee(Sendable when T: Sendable, Shareable when T: Sendable)
define Sender[T] struct [_chan: raw.Ptr[_Chan[T]]]

// The receiving end of a channel. With several receivers, each value goes to one of them.
@unsafe_guarantee(Sendable when T: Sendable, Shareable when T: Sendable)
define Receiver[T] struct [_chan: raw.Ptr[_Chan[T]]]

bind _new[T] = fn(capacity: int) +[Sender[T], Receiver[T]]: unsafe {
	let c = raw.alloc_uninit[_Chan[T]](1)
	c.write(_Chan[T][
		refs: sync.Atomic[int].new(2),
		capacity: capacity,
		lock: raw.Lock.new(),
		state: raw.Cell[_State[T]].new(_State[T][
			front: [],
			back: [],
			next_id: 0,
			senders: 1,
			receivers: 1,
			receiving: 0,
			recv_waiters: raw.WaitList.new(),
			send_waiters: raw.WaitList.new(),
		]),
	])
	+[Sender[T][_chan: c], Receiver[T][_chan: c]]
}

// Creates a channel in which up to `capacity` values can wait; after that, senders wait too, so a
// fast producer can't run away from a slow consumer. This is the usual choice.
//
// With a capacity of 0 nothing waits in the channel: `send` returns once a receiver has the value.
// Panics if `capacity` is negative.
//
// # Example
// ```lowlight
// let tx, rx = unpack channel.bounded[int](8)
// let t = thread.spawn(cl(): { for(i in 1..=3): tx.send(i): default panic })
// t.join()
// assert(rx.recv() == 1)
// ```
@track_caller
bind bounded[T: Sendable] = fn(capacity: int) +[Sender[T], Receiver[T]]: {
	if(capacity < 0): panic("a channel can't have capacity $capacity")
	_new[T](capacity)
}

// Creates a channel without a limit, where `send` never waits. If values are sent faster than they
// are received, it grows until memory runs out; prefer [`bounded`].
bind unbounded[T: Sendable] = fn() +[Sender[T], Receiver[T]]: _new[T](-1)

bind _release[T] = fn(c: raw.Ptr[_Chan[T]]): unsafe {
	if((*c).refs.sub_with(1, Ordering.acq_rel) == 1): {
		{ let _ = c.read() }
		raw.free(c)
	}
}

// Returns another sender for the same channel, to move into a task.
bind Sender[T].handle = fn(self) Sender[T]: unsafe {
	let c = self._chan
	let _ = (*c).refs.add_with(1, Ordering.relaxed)
	(*c).lock.lock()
	(*(*c).state.get()).senders += 1
	(*c).lock.unlock()
	Sender[T][_chan: c]
}

bind Sender[T].drop = fn(&self): unsafe {
	let c = self._chan
	let s = (*c).state.get()
	(*c).lock.lock()
	(*s).senders -= 1
	if((*s).senders == 0): (*s).recv_waiters.wake_all()
	(*c).lock.unlock()
	_release(c)
}

// Sends `value`, waiting while the channel is full.
//
// # Errors
// [`SendResult.closed`] with the value if every receiver is gone.
bind Sender[T].send = fn(self, value: own T) SendResult[T]: {
	self._send(own value, -1, unsafe raw.null[sync.CancelToken]()):
		when full(own v): func <- !.closed(own v)
		default closed(own v): func <- !.closed(own v)
	!.value
}

// Sends `value` if that is possible without waiting. With a capacity of 0, that is when a thread is
// waiting in a `recv`.
//
// # Errors
// [`TrySendResult.full`] or [`TrySendResult.closed`], with the value.
bind Sender[T].try_send = fn(self, value: own T) TrySendResult[T]: self._send(own value, 0, unsafe raw.null[sync.CancelToken]())

// Like [`Sender.send`], but gives up after `timeout`.
//
// # Errors
// [`TrySendResult.full`] or [`TrySendResult.closed`], with the value.
bind Sender[T].send_timeout = fn(self, value: own T, timeout: time.Duration) TrySendResult[T]:
	self._send(own value, max(0, timeout.nanos), unsafe raw.null[sync.CancelToken]())

// Like [`Sender.send`], but gives up when `tok` is cancelled.
//
// # Errors
// [`TrySendResult.full`] or [`TrySendResult.closed`], with the value.
bind Sender[T].send_until = fn(self, value: own T, tok: sync.CancelToken) TrySendResult[T]: self._send(own value, -1, unsafe raw.addr_of(tok))

// Reports whether a wait should end: time is up (`nanos` is 0 or more and `deadline` passed) or
// `tok`, unless null, is cancelled.
bind _expired = fn(nanos: int, deadline: int, tok: raw.Ptr[sync.CancelToken]) bool: unsafe {
	if(not tok.is_null() and (*tok).is_cancelled()): func <- true
	nanos == 0 or (nanos > 0 and _time_left(deadline) <= 0)
}

bind _park = fn(p: raw.Parker, nanos: int, deadline: int): {
	if(nanos < 0): p.park()
	else: { let _ = p.park_timeout(unsafe _time_left(deadline)) }
}

// Gives up after `nanos` (never, if negative), or when `tok` is cancelled, unless it is null.
bind Sender[T]._send = fn(self, value: own T, nanos: int, tok: raw.Ptr[sync.CancelToken]) TrySendResult[T]: unsafe {
	let c = self._chan
	let s = (*c).state.get()
	(*c).lock.lock()
	if((*s).receivers == 0): {
		(*c).lock.unlock()
		func <- !.closed(own value)
	}
	let cap = (*c).capacity
	let room = cap < 0 or (*s).len() < (if(cap == 0): (*s).receiving else: cap)
	if(room): {
		let _ = (*s).push(own value)
		(*s).recv_waiters.wake_one()
		(*c).lock.unlock()
		func <- !.value
	}
	if(nanos == 0): {
		(*c).lock.unlock()
		func <- !.full(own value)
	}

	let deadline = if(nanos < 0): -1 else: _deadline(nanos)
	let parker = raw.Parker.new()
	if(not tok.is_null()): {
		(*c).lock.unlock()
		(*tok).add_waiter(parker)
		(*c).lock.lock()
	}
	// For a rendezvous the value waits in the queue, where a receiver can take it, and this thread
	// waits until one has. Otherwise this thread keeps the value until there is room.
	let held: [T] = []
	let id = -1
	if(cap == 0): {
		id = (*s).push(own value)
		(*s).recv_waiters.wake_one()
	} else: held.push(own value)
	let sent = false
	let gone = false
	// Until this thread has let go of the lock once, no receiver could see what it offers, so its
	// time can't be up yet.
	let waited = false
	while(true): {
		gone = (*s).receivers == 0
		if(cap == 0): sent = not (*s).has(id)
		else: {
			sent = not gone and (*s).len() < cap
			if(sent): {
				let _ = (*s).push(held.must_swap_remove(0))
				(*s).recv_waiters.wake_one()
			}
		}
		if(sent or gone or _expired(if(waited): nanos else: -1, deadline, tok)): while <-
		(*s).send_waiters.remove(parker)
		(*s).send_waiters.add(parker)
		(*c).lock.unlock()
		_park(parker, nanos, deadline)
		(*c).lock.lock()
		waited = true
	}
	(*s).send_waiters.remove(parker)
	if(not sent and cap == 0): {
		let v? = (*s).take_back(id)
		held.push(v? ?? panic("value lost"))
	}
	(*c).lock.unlock()
	if(not tok.is_null()): (*tok).remove_waiter(parker)
	if(sent): func <- !.value
	let back = held.must_swap_remove(0)
	if(gone): !.closed(own back) else: !.full(own back)
}

// Returns another receiver for the same channel, to move into a task.
bind Receiver[T].handle = fn(self) Receiver[T]: unsafe {
	let c = self._chan
	let _ = (*c).refs.add_with(1, Ordering.relaxed)
	(*c).lock.lock()
	(*(*c).state.get()).receivers += 1
	(*c).lock.unlock()
	Receiver[T][_chan: c]
}

bind Receiver[T].drop = fn(&self): unsafe {
	let c = self._chan
	let s = (*c).state.get()
	// Values nobody will receive are destroyed outside the lock, since that can run any code.
	let front: [_Item[T]] = []
	let back: [_Item[T]] = []
	(*c).lock.lock()
	(*s).receivers -= 1
	if((*s).receivers == 0): {
		(*s).send_waiters.wake_all()
		// In a rendezvous channel they still belong to their senders.
		if((*c).capacity != 0): {
			front = raw.addr_of((*s).front).read()
			back = raw.addr_of((*s).back).read()
			raw.addr_of((*s).front).write([])
			raw.addr_of((*s).back).write([])
		}
	}
	(*c).lock.unlock()
	_release(c)
}

// Waits for the next value. Returns `none` once every sender is gone and nothing is left.
//
// # Example
// ```lowlight
// let tx, rx = unpack channel.unbounded[int]()
// tx.send(1): default panic
// { let _ = own tx }
// while(true): {
// 	let x = rx.recv() ?? while <-
// 	println(x)
// }
// ```
bind Receiver[T].recv = fn(self) ?T: {
	let v = self._recv(-1, unsafe raw.null[sync.CancelToken]()): default: func <- none
	v
}

// Returns a value if one is ready.
//
// # Errors
// [`RecvResult.empty`] or [`RecvResult.closed`].
bind Receiver[T].try_recv = fn(self) RecvResult[T]: self._recv(0, unsafe raw.null[sync.CancelToken]())

// Like [`Receiver.recv`], but gives up after `timeout`.
//
// # Errors
// [`RecvResult.empty`] or [`RecvResult.closed`].
bind Receiver[T].recv_timeout = fn(self, timeout: time.Duration) RecvResult[T]: self._recv(max(0, timeout.nanos), unsafe raw.null[sync.CancelToken]())

// Like [`Receiver.recv`], but gives up when `tok` is cancelled.
//
// # Errors
// [`RecvResult.empty`] or [`RecvResult.closed`].
bind Receiver[T].recv_until = fn(self, tok: sync.CancelToken) RecvResult[T]: self._recv(-1, unsafe raw.addr_of(tok))

bind Receiver[T]._recv = fn(self, nanos: int, tok: raw.Ptr[sync.CancelToken]) RecvResult[T]: unsafe {
	let c = self._chan
	let s = (*c).state.get()
	// Set while `tok` has to wake it.
	let waiting?: ?raw.Parker = none
	(*c).lock.lock()
	if((*s).len() == 0 and (*s).senders > 0 and nanos != 0): {
		let deadline = if(nanos < 0): -1 else: _deadline(nanos)
		let parker = raw.Parker.new()
		if(not tok.is_null()): {
			(*c).lock.unlock()
			(*tok).add_waiter(parker)
			(*c).lock.lock()
		}
		(*s).receiving += 1
		// As in `_send`: a sender has to be able to see `receiving` before time can be up.
		let waited = false
		while((*s).len() == 0 and (*s).senders > 0 and not _expired(if(waited): nanos else: -1, deadline, tok)): {
			(*s).recv_waiters.remove(parker)
			(*s).recv_waiters.add(parker)
			(*c).lock.unlock()
			_park(parker, nanos, deadline)
			(*c).lock.lock()
			waited = true
		}
		(*s).receiving -= 1
		(*s).recv_waiters.remove(parker)
		if(not tok.is_null()): waiting? = own parker
	}
	let v? = (*s).pop()
	let open = (*s).senders > 0
	if((*c).capacity == 0): (*s).send_waiters.wake_all()
	else: (*s).send_waiters.wake_one()
	(*c).lock.unlock()
	if(waiting? as p): (*tok).remove_waiter(p)
	let got = v? ?? func <- (if(open): !.empty else: !.closed)
	!.value(own got)
}

// Adds `p` to the parkers woken when a value arrives or the channel closes, or moves it to the end
// if it is there. A wake-up takes it off again. For library code.
bind Receiver[T].add_waiter = fn(self, p: raw.Parker): unsafe {
	let s = (*self._chan).state.get()
	(*self._chan).lock.lock()
	(*s).recv_waiters.remove(p)
	(*s).recv_waiters.add(p)
	(*self._chan).lock.unlock()
}

// Removes `p`. If it was woken but a value is still there, another waiting receiver is woken instead.
bind Receiver[T].remove_waiter = fn(self, p: raw.Parker): unsafe {
	let s = (*self._chan).state.get()
	(*self._chan).lock.lock()
	(*s).recv_waiters.remove(p)
	if((*s).len() > 0): (*s).recv_waiters.wake_one()
	(*self._chan).lock.unlock()
}

bind _sent = fn(r!: own TrySendResult[int]) string:
	match(r!):
		when value: "sent"
		when full(v): "full $v"
		default closed(v): "closed $v"

bind _got = fn(r!: own RecvResult[int]) string:
	match(r!):
		when value(v): "$v"
		when empty: "empty"
		default closed: "closed"

@test("bounded channels keep order, fill up and close")
bind test_bounded = fn(): {
	let tx, rx = unpack bounded[int](2)
	tx.send(1): default panic
	tx.send(2): default panic
	assert(_sent(tx.try_send(3)) == "full 3")
	assert(rx.recv() == 1)
	{ let last = own tx; last.send(3): default panic }
	let sum = 0
	while(true): { let x = rx.recv() ?? while <-; sum = sum * 10 + x }
	assert(sum == 23)
	assert(rx.recv() == none)
	assert(_got(rx.try_recv()) == "closed")
}

@test("send fails when every receiver is gone")
bind test_no_receiver = fn(): {
	let tx, rx = unpack unbounded[[int]]()
	tx.send([1]): default panic
	{ let _ = own rx }
	let left = 0
	tx.send([1, 2]): default closed(v): left = v.len()
	assert(left == 2)
}

@test("a rendezvous channel holds nothing")
bind test_rendezvous = fn(): {
	let tx, rx = unpack bounded[int](0)
	let soon = time.Duration.from_millis(2.0)
	assert(_sent(tx.try_send(1)) == "full 1")
	assert(_sent(tx.send_timeout(2, soon)) == "full 2")
	assert(_got(rx.recv_timeout(soon)) == "empty")
	let stop = sync.CancelSource.new()
	stop.cancel()
	assert(_got(rx.recv_until(stop.token())) == "empty")
	assert(_sent(tx.send_until(3, stop.token())) == "full 3")
}
