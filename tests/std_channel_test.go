package tests

import "testing"

// Every value sent arrives exactly once, whatever the capacity, with timeouts, cancellation and
// select in the mix.
func TestStdChannel(t *testing.T) {
	t.Parallel()
	runThreaded(t, "channels", `import "std/channel"
import "std/select"
import "std/sync"
import "std/thread"
import "std/time"

bind produce = fn(tx: channel.Sender[[int]], from: int): {
	for(i in from..from + 300): {
		let v = [i]
		if(i % 3 == 0): {
			// Keep trying with short timeouts; the value comes back each time.
			while(true): {
				let back: [[int]] = []
				tx.send_timeout(own v, time.Duration.from_nanos(1000)):
					when full(own w): back.push(own w)
					default panic
				v = back.pop() ?? while <-
			}
		} else: tx.send(own v): default panic
	}
}

bind run = fn(capacity: int): {
	let sum = sync.Atomic[int].new(0)
	let count = sync.Atomic[int].new(0)
	{
		let scope = thread.Scope.new()
		let tx, rx = unpack (if(capacity < 0): channel.unbounded[[int]]() else: channel.bounded[[int]](capacity))
		let tx2, rx2 = unpack channel.bounded[[int]](capacity % 2 + 1)
		for(p in 0..3): {
			let t = tx.handle()
			scope.spawn(cl(_: sync.CancelToken): produce(own t, p * 300))
		}
		let other = tx2.handle()
		scope.spawn(cl(_: sync.CancelToken): produce(own other, 900))
		for(c in 0..4): {
			let a = rx.handle()
			let b = rx2.handle()
			scope.spawn(cl(_: sync.CancelToken): {
				while(true): {
					if(c == 0): {
						let v = (own a).recv_timeout(time.Duration.from_nanos(500)):
							when empty: next <-
							default closed: while <-
						let _ = sum.add(v[0]); let _ = count.add(1)
					} else: {
						match(select.recv2(own a, own b)):
							when first(v): { let _ = sum.add(v[0]); let _ = count.add(1) }
							when second(v): { let _ = sum.add(v[0]); let _ = count.add(1) }
							default closed: while <-
					}
				}
			})
		}
	}
	println("${count.load()} ${sum.load()}")
}

bind main = fn(): {
	for(cap in [0, 1, 7, -1]): run(cap)

	// Cancelling wakes blocked senders and receivers.
	let stopped = sync.Atomic[int].new(0)
	let tx, rx = unpack channel.bounded[int](0)
	let etx, erx = unpack channel.bounded[int](0)
	let scope = thread.Scope.new()
	scope.spawn(cl(tok: sync.CancelToken): { tx.send_until(1, tok): default: { let _ = stopped.add(1) } })
	scope.spawn(cl(tok: sync.CancelToken): {
		let _ = erx.recv_until(tok):
			when empty: { let _ = stopped.add(1); func <- }
			default closed: func <-
	})
	time.sleep_ms(5)
	scope.cancel()
	scope.wait()
	let left = rx.try_recv() ?? -1
	etx.try_send(1): default: { left -= 1 }
	println("${stopped.load()} $left")
}
`, "1200 719400\n1200 719400\n1200 719400\n1200 719400\n2 -2")
}
