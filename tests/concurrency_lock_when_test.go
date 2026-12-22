package tests

import (
	"strings"
	"testing"
)

// A mutex with a condition variable, built the way std will build it.
const whenMutex = syncExterns + `
@unsafe_guarantee(Lockable, Sendable when T: Sendable, Shareable when T: Sendable)
define Mutex[T] struct [m: raw.Ptr[u8], c: raw.Ptr[u8], cell: raw.Cell[T]]
bind Mutex[T].new = fn(v: own T) Mutex[T]: unsafe { Mutex[T][m: mutex_new(), c: cond_new(), cell: raw.Cell[T].new(own v)] }
bind Mutex[T].acquire = fn(self) raw.Ptr[T]: { unsafe { mutex_lock(self.m) }; self.cell.get() }
bind Mutex[T].release = fn(self): unsafe { cond_notify_all(self.c); mutex_unlock(self.m) }
bind Mutex[T].wait = fn(self, timeout_ns: int) bool: unsafe {
	if(timeout_ns < 0): { cond_wait(self.c, self.m); func <- true }
	cond_wait_timeout(self.c, self.m, timeout_ns) != 0
}
bind Mutex[T].drop = fn(&self): unsafe { cond_free(self.c); mutex_free(self.m) }
`

// Two threads hand values through a one-item queue, each waiting for the other.
func TestConcurrencyLockWhenThreads(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "lock_when_threads", `import "std/time"
`+whenMutex+`
bind produce = extern fn(arg: raw.Ptr[u8]): {
	let q = unsafe arg.cast[Mutex[[string]]]()
	for(i in 0..500): unsafe { lock(&v in *q) when(v.len() == 0): v.push("n${i}") }
}

bind main = fn(): {
	let q = Mutex[[string]].new([])
	let t = unsafe thread_start(produce, raw.addr_of(q).cast[u8](), raw.null[u8]())
	let total = 0
	let last = ""
	for(i in 0..500): {
		if(i % 2 == 0): {
			last = lock(&v in q) when(v.len() > 0): v.pop() ?? ""
		} else: {
			last = (lock(&v in q) when(v.len() > 0) timeout(time.Duration.from_secs(60.0)): v.pop() ?? "") ?? "late"
		}
		total += last.len()
	}
	unsafe thread_join(t)
	println("${total} ${last}")
}
`, "1890 n499")
}

// The condition is checked before waiting and once more after time runs out, wake-ups do not extend
// the timeout, and every exit releases the lock.
func TestConcurrencyLockWhenTimeout(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "lock_when_timeout", `import "std/time"
`+whenMutex+`
define Noisy struct [n: Mutex[int], stop: int]
bind churn = extern fn(arg: raw.Ptr[u8]): unsafe {
	let s = arg.cast[Noisy]()
	while(raw.atomic_load(raw.addr_of((*s).stop), Ordering.acquire) == 0): {
		lock(&v in (*s).n): v += 2
		thread_yield()
	}
}

// Logs each call; waiting takes no time and succeeds for "wakes" calls.
@unsafe_guarantee(Lockable)
define Fake struct [p: raw.Ptr[int], wakes: raw.Ptr[int]]
bind Fake.acquire = fn(self) raw.Ptr[int]: { println("+"); self.p }
bind Fake.release = fn(self): println("-")
bind Fake.wait = fn(self, timeout_ns: int) bool: unsafe {
	*self.p += 1
	*self.wakes -= 1
	println("wait ${timeout_ns < 0}")
	*self.wakes >= 0
}
bind any_of = fn(xs: [string], f: scoped cl(string) bool) bool: { for(x in xs): { if(f(x)): func <- true }; false }
bind long = fn() time.Duration: { println("d"); time.Duration.from_secs(60.0) }
bind leave = fn(f: Fake) string: {
	lock(&v in f) when({ if(v > 1): func <- "left in the condition"; false }): v = 0
	"unreachable"
}

bind main = fn(): {
	let m = Mutex[[string]].new(["a".copy()])
	bind zero = time.Duration.from_nanos(0)
	println((lock(&v in m) when(v.len() == 1) timeout(zero): v[0].copy()) ?? "none")
	println((lock(&v in m) when(v.len() == 2) timeout(zero): v[0].copy()) ?? "none")
	println((lock(&v in m) when(v.len() == 2) timeout(time.Duration.from_nanos(-5)): v[0].copy()) ?? "none")
	lock(&v in m) when(v.len() == 2) timeout(time.Duration.from_millis(5.0)): println("no")
	lock(&v in m): v.push("b".copy())
	println((lock(&v in m) when("${v.len()}" == "2") timeout(zero): v[1].copy()) ?? "none")
	println((lock(v in m) when(any_of(v, cl(s: string): s == "b")) timeout(zero): v.len()) ?? 0)
	println((lock(&v in m) when(any_of(v, cl(s: string): s.len() < v.len())) timeout(zero): v.len()) ?? 0)

	let s = Noisy[n: Mutex[int].new(0), stop: 0]
	let t = unsafe thread_start(churn, raw.addr_of(s).cast[u8](), raw.null[u8]())
	bind start = time.Instant.now()
	println((lock(v in s.n) when(v % 2 == 1) timeout(time.Duration.from_millis(30.0)): "odd") ?? "gave up")
	println(start.elapsed_millis() >= 29.0)
	unsafe { raw.atomic_store(raw.addr_of(s.stop), 1, Ordering.release); thread_join(t) }

	let n = 0
	let wakes = 2
	let f = unsafe Fake[p: raw.addr_of(n), wakes: raw.addr_of(wakes)]
	println((lock(v in f) when(v == 3) timeout(long()): "last check ${v}") ?? "none")
	wakes = 1
	println((lock(v in f) when(v == 9) timeout(long()): "got") ?? "none")
	n = 0
	wakes = 5
	lock(v in f) when(v == 1): println("body ${v}")
	println(leave(f))
	for(i in 0..2): { lock(v in f) when(v > 0): { if(i == 0): next <-; println("second") } }
}
`, strings.TrimSpace(`
a
none
none
b
2
2
gave up
true
d
+
wait false
wait false
wait false
-
last check 3
d
+
wait false
wait false
-
none
+
wait true
body 1
-
+
wait true
-
left in the condition
+
-
+
second
-`))
}
