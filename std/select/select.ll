// std/select — Waiting on several channels at once ([`recv2`], [`recv3`], [`recv4`]).
//
// When several channels are ready, one of them is picked at random, so a busy channel can't starve
// the others. A closed channel is ignored until all of them are closed.
//
// # Example
// ```lowlight
// let numbers_tx, numbers = unpack channel.bounded[int](1)
// let words_tx, words = unpack channel.bounded[string](1)
// numbers_tx.send(7): default panic
// match(select.recv2(numbers, words)):
// 	when first(n): println(n)
// 	when second(w): println(w)
// 	default closed: println("nothing left")
// words_tx.send("bye"): default panic
// ```

import "std/channel"
import "std/raw"
import "std/sync"
import "std/time"

extern ll_rt_deadline as _deadline: fn(nanos: int) int
extern ll_rt_time_left as _time_left: fn(deadline: int) int

// What polling one channel found.
@derive(Equatable)
define _Poll enum [empty, got, closed]

bind _poll[T] = fn(rx: channel.Receiver[T], keep: scoped cl(own T)) _Poll: {
	let v = rx.try_recv():
		when empty: func <- _Poll.empty
		default closed: func <- _Poll.closed
	keep(own v)
	_Poll.got
}

// Polls channels `0..n` in random order until one has a value. Returns false if `nanos` ran out
// first; a negative `nanos` waits forever. Returns true without a value if all are closed.
bind _wait = fn(n: int, nanos: int, poll: scoped cl(int) _Poll, add: scoped cl(raw.Ptr[sync.Parker]), remove: scoped cl(raw.Ptr[sync.Parker])) bool: {
	let deadline = if(nanos < 0): -1 else: unsafe _deadline(nanos)
	let parker = sync.Parker.new()
	let p = unsafe raw.addr_of(parker)
	let order = for(i in 0..n) [int]: i
	let seed = time.now_nanos()
	let waiting = false
	let done = false
	while(not done): {
		for(i in 1..n): {
			seed = (seed ^ (seed >> 7)) % 1000003 * 48271 + 11
			order.swap(i, seed / 16 % (i + 1))
		}
		// Added before polling, so a value that arrives in between wakes this thread.
		if(nanos != 0): { add(p); waiting = true }
		let closed = 0
		for(i in order): {
			let found = poll(i)
			if(found == _Poll.got): { done = true; for <- }
			if(found == _Poll.closed): closed += 1
		}
		if(closed == n): done = true
		if(done): while <-
		if(nanos == 0 or (nanos > 0 and unsafe _time_left(deadline) <= 0)): while <-
		if(nanos < 0): parker.park()
		else: { let _ = parker.park_timeout(unsafe _time_left(deadline)) }
	}
	if(waiting): remove(p)
	done
}

// The value [`recv2`] received, named after the channel it came from.
define Select2[A, B] enum [
	first: A,
	second: B,
	// Every channel is closed and empty.
	closed,
]

// Waits until one of two channels has a value, or all are closed.
bind recv2[A: Sendable, B: Sendable] = fn(a: channel.Receiver[A], b: channel.Receiver[B]) Select2[A, B]:
	_recv2(a, b, -1) ?? panic("select ended early")

// Like [`recv2`], but returns `none` if no channel is ready now.
bind try_recv2[A: Sendable, B: Sendable] = fn(a: channel.Receiver[A], b: channel.Receiver[B]) ?Select2[A, B]: _recv2(a, b, 0)

// Like [`recv2`], but returns `none` after `timeout`.
bind recv2_timeout[A: Sendable, B: Sendable] = fn(a: channel.Receiver[A], b: channel.Receiver[B], timeout: time.Duration) ?Select2[A, B]:
	_recv2(a, b, max(0, timeout.nanos))

bind _recv2[A: Sendable, B: Sendable] = fn(a: channel.Receiver[A], b: channel.Receiver[B], nanos: int) ?Select2[A, B]: {
	let got: [Select2[A, B]] = []
	let done = _wait(2, nanos, cl(i: int):
		match(i):
			when 0: _poll(a, cl(v: own A): (&got).push(Select2[A, B].first(own v)))
			default: _poll(b, cl(v: own B): (&got).push(Select2[A, B].second(own v)))
	, cl(p: raw.Ptr[sync.Parker]): { a.add_waiter(p); b.add_waiter(p) }, cl(p: raw.Ptr[sync.Parker]): { a.remove_waiter(p); b.remove_waiter(p) })
	if(not done): func <- none
	got.pop() ?? Select2[A, B].closed
}

// The value [`recv3`] received, named after the channel it came from.
define Select3[A, B, C] enum [
	first: A,
	second: B,
	third: C,
	// Every channel is closed and empty.
	closed,
]

// Waits until one of three channels has a value, or all are closed.
bind recv3[A: Sendable, B: Sendable, C: Sendable] = fn(a: channel.Receiver[A], b: channel.Receiver[B], c: channel.Receiver[C]) Select3[A, B, C]:
	_recv3(a, b, c, -1) ?? panic("select ended early")

// Like [`recv3`], but returns `none` if no channel is ready now.
bind try_recv3[A: Sendable, B: Sendable, C: Sendable] = fn(a: channel.Receiver[A], b: channel.Receiver[B], c: channel.Receiver[C]) ?Select3[A, B, C]: _recv3(a, b, c, 0)

// Like [`recv3`], but returns `none` after `timeout`.
bind recv3_timeout[A: Sendable, B: Sendable, C: Sendable] = fn(a: channel.Receiver[A], b: channel.Receiver[B], c: channel.Receiver[C], timeout: time.Duration) ?Select3[A, B, C]:
	_recv3(a, b, c, max(0, timeout.nanos))

bind _recv3[A: Sendable, B: Sendable, C: Sendable] = fn(a: channel.Receiver[A], b: channel.Receiver[B], c: channel.Receiver[C], nanos: int) ?Select3[A, B, C]: {
	let got: [Select3[A, B, C]] = []
	let done = _wait(3, nanos, cl(i: int):
		match(i):
			when 0: _poll(a, cl(v: own A): (&got).push(Select3[A, B, C].first(own v)))
			when 1: _poll(b, cl(v: own B): (&got).push(Select3[A, B, C].second(own v)))
			default: _poll(c, cl(v: own C): (&got).push(Select3[A, B, C].third(own v)))
	, cl(p: raw.Ptr[sync.Parker]): { a.add_waiter(p); b.add_waiter(p); c.add_waiter(p) }, cl(p: raw.Ptr[sync.Parker]): { a.remove_waiter(p); b.remove_waiter(p); c.remove_waiter(p) })
	if(not done): func <- none
	got.pop() ?? Select3[A, B, C].closed
}

// The value [`recv4`] received, named after the channel it came from.
define Select4[A, B, C, D] enum [
	first: A,
	second: B,
	third: C,
	fourth: D,
	// Every channel is closed and empty.
	closed,
]

// Waits until one of four channels has a value, or all are closed.
bind recv4[A: Sendable, B: Sendable, C: Sendable, D: Sendable] = fn(a: channel.Receiver[A], b: channel.Receiver[B], c: channel.Receiver[C], d: channel.Receiver[D]) Select4[A, B, C, D]:
	_recv4(a, b, c, d, -1) ?? panic("select ended early")

// Like [`recv4`], but returns `none` if no channel is ready now.
bind try_recv4[A: Sendable, B: Sendable, C: Sendable, D: Sendable] = fn(a: channel.Receiver[A], b: channel.Receiver[B], c: channel.Receiver[C], d: channel.Receiver[D]) ?Select4[A, B, C, D]: _recv4(a, b, c, d, 0)

// Like [`recv4`], but returns `none` after `timeout`.
bind recv4_timeout[A: Sendable, B: Sendable, C: Sendable, D: Sendable] = fn(a: channel.Receiver[A], b: channel.Receiver[B], c: channel.Receiver[C], d: channel.Receiver[D], timeout: time.Duration) ?Select4[A, B, C, D]:
	_recv4(a, b, c, d, max(0, timeout.nanos))

bind _recv4[A: Sendable, B: Sendable, C: Sendable, D: Sendable] = fn(a: channel.Receiver[A], b: channel.Receiver[B], c: channel.Receiver[C], d: channel.Receiver[D], nanos: int) ?Select4[A, B, C, D]: {
	let got: [Select4[A, B, C, D]] = []
	let done = _wait(4, nanos, cl(i: int):
		match(i):
			when 0: _poll(a, cl(v: own A): (&got).push(Select4[A, B, C, D].first(own v)))
			when 1: _poll(b, cl(v: own B): (&got).push(Select4[A, B, C, D].second(own v)))
			when 2: _poll(c, cl(v: own C): (&got).push(Select4[A, B, C, D].third(own v)))
			default: _poll(d, cl(v: own D): (&got).push(Select4[A, B, C, D].fourth(own v)))
	, cl(p: raw.Ptr[sync.Parker]): { a.add_waiter(p); b.add_waiter(p); c.add_waiter(p); d.add_waiter(p) }, cl(p: raw.Ptr[sync.Parker]): { a.remove_waiter(p); b.remove_waiter(p); c.remove_waiter(p); d.remove_waiter(p) })
	if(not done): func <- none
	got.pop() ?? Select4[A, B, C, D].closed
}

@test("select takes what is ready, then reports closed")
bind test_select = fn(): {
	let atx, a = unpack channel.bounded[int](4)
	let btx, b = unpack channel.bounded[string](4)
	let ctx, c = unpack channel.unbounded[[int]]()
	let dtx, d = unpack channel.bounded[int](0)
	assert(try_recv2(a, b) == none)
	assert(recv4_timeout(a, b, c, d, time.Duration.from_millis(2.0)) == none)
	btx.send("x"): default panic
	ctx.send([1]): default panic
	let seen = ""
	for(_ in 0..2): {
		match(recv4(a, b, c, d)):
			when second(s): seen.push(s)
			when third(xs): seen.push("${xs.len()}")
			default: panic("wrong channel")
	}
	assert(seen == "x1" or seen == "1x")
	{ let _ = +[own atx, own dtx] }
	btx.send("y"): default panic
	{ let _ = +[own btx, own ctx] }
	match(recv3(a, b, c)):
		when second(s): assert(s == "y")
		default: panic("wrong channel")
	match(recv3(a, b, c)):
		when closed: {}
		default: panic("not closed")
}

@test("select is fair")
bind test_fair = fn(): {
	let atx, a = unpack channel.bounded[int](200)
	let btx, b = unpack channel.bounded[int](200)
	for(i in 0..200): { atx.send(i): default panic; btx.send(i): default panic }
	let firsts = 0
	for(_ in 0..200): {
		match(recv2(a, b)):
			when first(_): firsts += 1
			default: {}
	}
	assert(firsts > 40 and firsts < 160, "$firsts")
}
