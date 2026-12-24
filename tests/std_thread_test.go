package tests

import (
	"strings"
	"testing"
)

func TestStdThread(t *testing.T) {
	t.Parallel()
	runThreaded(t, "threads", `import "std/sync"
import "std/thread"

bind sum = fn(xs: [int]) int: { let n = 0; for(x in xs): n += x; n }

bind main = fn(): {
	// Results come back from joined threads; a handle that is dropped lets its thread run on.
	let parts: [thread.Thread[int]] = []
	for(i in 0..8): { let xs = [i, i]; parts.push(thread.spawn(cl(): sum(xs))) }
	let total = 0
	while(not parts.is_empty()): {
		let t = parts.pop() ?? panic("empty")
		total += t.join()
	}
	println(total)
	let gone = sync.CancelSource.new()
	let done = gone.token()
	{ let _ = thread.spawn(cl(): { gone.cancel(); [1, 2] }) }
	done.wait()

	// Tasks change disjoint parts of a local list.
	let xs = [4, 3, 2, 1]
	{
		let left, right = unpack xs.split_at_mut(2)
		let scope = thread.Scope.new()
		scope.spawn(cl(_: sync.CancelToken): { &left[0] += 10 })
		scope.spawn(cl(_: sync.CancelToken): (own right).swap(0, 1))
	}
	println(xs)

	// Many short tasks in a long-lived scope, then a failure that stops the rest.
	let count = sync.Mutex[int].new(0)
	let scope = thread.Scope.new()
	for(_ in 0..200): scope.spawn(cl(_: sync.CancelToken): { lock(&n in count): n += 1 })
	scope.wait()
	println(lock(n in count): n)
	let tries = thread.TryScope.new()
	for(_ in 0..4): tries.spawn(cl(tok: sync.CancelToken): { tok.wait(); !.value })
	tries.spawn(cl(_: sync.CancelToken): Status.fail_msg("boom"))
	println(tries.wait().is_ok())
}
`, "56\n[14, 3, 1, 2]\n200\nfalse")
}

func TestStdThreadPanicNamesThread(t *testing.T) {
	t.Parallel()
	for _, name := range []string{`"worker"`, `"worker-42"[0..6]`} {
		runSync(t, `import "std/thread"
bind main = fn(): { let t = thread.spawn_named(`+name+`, cl(): panic("boom")); t.join() }
`, 1, func(t *testing.T, stdout, stderr string) {
			if !strings.Contains(stderr, "in thread 'worker'") || !strings.Contains(stderr, "boom") {
				t.Errorf("%s: stderr: %s", name, stderr)
			}
		})
	}
}

// A thread whose handle a top-level value holds may still use other top-level values when main
// returns, so none of them is destroyed then. Once it has finished, they are.
func TestStdThreadHeldAtExit(t *testing.T) {
	t.Parallel()
	const src = `import "std/process"
import "std/sync"
import "std/thread"
define Noisy struct [tag: string]
bind Noisy.drop = fn(&self): println("dropped ${self.tag}")
bind HELD = sync.Mutex[[thread.Thread[int]]].new([])
bind DATA = sync.Mutex[[string]].new(["a".copy(), "b".copy()])
bind NOISY = Noisy[tag: "top".copy()]
bind KEPT = process.keep(Noisy[tag: "kept".copy()])
bind STARTED = sync.Atomic[bool].new(false)
bind work = fn(rounds: int) int: {
	let n = 0
	while(n != rounds): {
		lock(d in DATA): n += d[0].len()
		if(KEPT.get().tag.len() != 4 or NOISY.tag.len() != 3): panic("destroyed")
		STARTED.store(true)
	}
	n
}
bind main = fn(): {
	let t = thread.spawn(cl() int: work(ROUNDS))
	while(not STARTED.load()): {}
	FINISH
}
`
	program := func(rounds, finish string) string {
		return strings.NewReplacer("ROUNDS", rounds, "FINISH", finish).Replace(src)
	}
	runAtomicProgram(t, "held_running", program("-1", "lock(&h in HELD): h.push(own t)"), "")
	runAtomicProgram(t, "held_joined", program("3", "println(t.join())"), "3\ndropped top\ndropped kept")
}

func TestStdSyncBarrierLatchOnce(t *testing.T) {
	t.Parallel()
	runThreaded(t, "barrier", `import "std/sync"
import "std/thread"

bind main = fn(): {
	let leaders = sync.Atomic[int].new(0)
	let runs = sync.Atomic[int].new(0)
	let early = sync.Atomic[int].new(0)
	let gave_up = sync.Atomic[int].new(0)
	let barrier = sync.Barrier.new(4)
	let alone = sync.Barrier.new(2)
	let once = sync.Once.new()
	let ready = sync.Latch.new(4)
	let never = sync.Latch.new(1)
	let scope = thread.Scope.new()
	for(_ in 0..4): scope.spawn(cl(tok: sync.CancelToken): {
		for(_ in 0..100): { if(barrier.wait().is_leader): { let _ = leaders.add(1) } }
		once.call(cl(): { let _ = runs.add(1) })
		if(runs.load() != 1): { let _ = early.add(1) }
		ready.count_down()
		if(not never.wait_until(tok)): { let _ = gave_up.add(1) }
	})
	scope.spawn(cl(tok: sync.CancelToken): { if(alone.wait_until(tok) == none): { let _ = gave_up.add(1) } })
	ready.wait()
	println("${leaders.load()} ${runs.load()} ${early.load()}")
	scope.cancel()
	scope.wait()
	println(gave_up.load())
}
`, "100 1 0\n5")
	runSync(t, `import "std/sync"
bind again = fn(o: sync.Once): o.call(cl(): println("inner"))
bind main = fn(): { let o = sync.Once.new(); o.call(cl(): again(o)) }
`, 1, func(t *testing.T, stdout, stderr string) {
		if !strings.Contains(stderr, "a Once called itself") {
			t.Errorf("stderr: %s", stderr)
		}
	})
}

func TestLazyAndKeep(t *testing.T) {
	t.Parallel()
	runThreaded(t, "lazy_keep", `
import "std/process"
import "std/sync"
import "std/thread"
define R struct [n: int]
bind R.drop = fn(&self): println("drop ${self.n}")
define Named struct [r: process.Kept[R], name: string]
bind Named.drop = fn(&self): println("${self.name} saw ${self.r.get().n}")
bind RUNS = sync.Atomic[int].new(0)
bind TABLE = sync.Lazy[[int]].new(cl(): { let _ = RUNS.add(1); for(i in 0..100) [int]: i })
bind CONFIG = process.keep(["x", "y"])
bind main = fn(): {
	let cell = sync.OnceCell[string].new()
	let sum = sync.Atomic[int].new(0)
	let stored = sync.Atomic[int].new(0)
	{
		let s = thread.Scope.new()
		for(i in 0..8): s.spawn(cl(tok: sync.CancelToken): {
			let _ = sum.add(TABLE.get()[99])
			match(cell.set("v")):
				when value: { let _ = stored.add(1) }
				default already_set(_): {}
			let _ = sum.add(cell.get_or_init(cl(): "long").len())
		})
	}
	println("${RUNS.load()} ${sum.load()} ${stored.load()}")
	let r = process.keep(R[n: 7])
	let _ = process.keep(Named[r: r, name: "late"])
	let seen = thread.spawn(cl() int: r.get().n + CONFIG.get().len()).join()
	println(seen)
}
`, "1 800 1\n9\nlate saw 7\ndrop 7")
}

// A kept value's destructor may itself keep a value: that one is destroyed as well.
func TestKeepWhileKeptValuesAreDestroyed(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "rekeep", `import "std/process"
define D struct [n: int]
bind D.drop = fn(&self): {
	println("drop ${self.n}")
	if(self.n < 3): { let k = process.keep(D[n: self.n + 1]); println("kept ${k.get().n}") }
}
bind main = fn(): {
	let first = process.keep(D[n: 1])
	let _ = process.keep(D[n: 7])
	println(first.get().n)
}
`, "1\ndrop 7\ndrop 1\nkept 2\ndrop 2\nkept 3\ndrop 3")
}

// If the function that makes a thread's value asks for that value itself, the thread keeps the one
// made first, because pointers to it may be in use.
func TestThreadLocalMadeWhileMakingIt(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "thread_local_nested", `import "std/raw"
import "std/sync"
define D struct [n: int]
bind D.drop = fn(&self): println("drop ${self.n}")
bind MADE = sync.Atomic[int].new(0)
bind LOCAL: raw.ThreadLocal[D] = raw.ThreadLocal[D].new(cl(): make())
bind make = fn() D: {
	let n = MADE.add(1)
	if(n == 0): unsafe { println("inner ${(*LOCAL.get()).n}") }
	D[n: n]
}
bind main = fn(): unsafe {
	println("outer ${(*LOCAL.get()).n}")
	println("again ${(*LOCAL.get()).n}")
}
`, "inner 1\ndrop 0\nouter 1\nagain 1\ndrop 1")
}
