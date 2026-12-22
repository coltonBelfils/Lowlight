package tests

import (
	"strings"
	"testing"
)

// std/sync's locks and tokens, used from raw threads.
func TestStdSyncThreads(t *testing.T) {
	t.Parallel()
	runThreaded(t, "locks", `import "std/sync"
`+syncExterns+`

define Shared struct [
	total: sync.Mutex[int],
	pair: sync.RwLock[[int]],
	torn: sync.Atomic[int],
	turn: sync.Mutex[int],
	plain: raw.Lock,
	ready: raw.Cell[bool],
	cv: raw.Condvar,
	stop: sync.CancelSource,
]

bind worker = extern fn(arg: raw.Ptr[u8]): {
	let s = unsafe arg.cast[Shared]()
	for(i in 0..500): unsafe {
		lock(&n in (*s).total): n += 1
		if(i % 8 == 0): lock(&p in (*s).pair): { p[0] += 1; p[1] += 1 }
		else: lock(p in (*s).pair): { if(p[0] != p[1]): { let _ = (*s).torn.add(1) } }
	}
	unsafe { (*s).stop.token().wait() }
}

// Takes the odd turns; main takes the even ones.
bind ponger = extern fn(arg: raw.Ptr[u8]): unsafe {
	let s = arg.cast[Shared]()
	for(_ in 0..100): lock(&n in (*s).turn) when(n % 2 == 1): n += 1
	(*s).plain.lock()
	*(*s).ready.get() = true
	(*s).plain.unlock()
	(*s).cv.notify_one()
}

bind main = fn(): unsafe {
	let shared = Shared[
		total: sync.Mutex[int].new(0),
		pair: sync.RwLock[[int]].new([0, 0]),
		torn: sync.Atomic[int].new(0),
		turn: sync.Mutex[int].new(0),
		plain: raw.Lock.new(),
		ready: raw.Cell[bool].new(false),
		cv: raw.Condvar.new(),
		stop: sync.CancelSource.new(),
	]
	let arg = raw.addr_of(shared).cast[u8]()
	let threads: [raw.Ptr[u8]] = []
	for(_ in 0..4): threads.push(thread_start(worker, arg, raw.null[u8]()))
	lock(n in shared.total) when(n == 2000): println(n)
	shared.stop.cancel()
	for(t in threads): thread_join(t)
	println("${lock(p in shared.pair): p[0] + p[1]} ${shared.torn.load()}")

	let t = thread_start(ponger, arg, raw.null[u8]())
	for(_ in 0..100): lock(&n in shared.turn) when(n % 2 == 0): n += 1
	shared.plain.lock()
	while(not *shared.ready.get()): shared.cv.wait(shared.plain)
	shared.plain.unlock()
	thread_join(t)
	println(lock(n in shared.turn): n)
}
`, "2000\n504 0\n200")
}

// A relock the compiler can't see panics in debug builds.
func TestStdSyncRelockPanics(t *testing.T) {
	t.Parallel()
	for _, body := range []string{
		`let m = sync.Mutex[int].new(0); lock(a in m): peek(m, a)`,
		`let m = sync.RwLock[int].new(0); lock(&a in m): peek_rw(m, a)`,
	} {
		runSync(t, `import "std/sync"
bind peek = fn(m: sync.Mutex[int], a: int): println(lock(b in m): a + b)
bind peek_rw = fn(m: sync.RwLock[int], a: int): println(lock(b in m): a + b)
bind main = fn(): { `+body+` }
`, 1, func(t *testing.T, stdout, stderr string) {
			if !strings.Contains(stderr, "this thread already holds this lock") {
				t.Errorf("stderr: %s", stderr)
			}
		})
	}
}
