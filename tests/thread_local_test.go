package tests

import "testing"

// Another thread may destroy a ThreadLocal. The values that main has left are destroyed when it returns, before
// the top-level values that their destructors use.
func TestThreadLocalDestroyedElsewhere(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "thread_local_elsewhere", `import "std/raw"
import "std/sync"
import "std/thread"
define Log struct [names: sync.Mutex[[string]]]
bind Log.drop = fn(&self): println("log ${lock(&n in self.names): n.len()}")
bind LOG = Log[names: sync.Mutex[[string]].new([])]
define D struct [name: string]
bind D.drop = fn(&self): {
	println("drop ${self.name}")
	lock(&n in LOG.names): n.push(self.name.copy())
}
bind main = fn(): {
	let made = sync.Atomic[int].new(0)
	let tl = raw.ThreadLocal[D].new(cl(): D[name: "value ${made.add(1)}"])
	println(unsafe (*tl.get()).name)
	let t = thread.spawn_named("worker", own cl() int: unsafe (*tl.get()).name.len())
	println(t.join())
}
`, "value 0\ndrop value 1\n7\ndrop value 0\nlog 2")
}

// Every thread has its own value, so it needn't be one that threads can share.
func TestThreadLocalOfUnshareable(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "thread_local_arena", `import "std/raw"
import "std/thread"
bind SCRATCH = raw.ThreadLocal[Arena].new(cl(): Arena.new())
bind use = fn(n: int) int: unsafe {
	let at = (*SCRATCH.get()).alloc(n)
	*at + 1
}
bind main = fn(): {
	let t = thread.spawn(cl(): use(1))
	println("${use(2)} ${t.join()}")
}
`, "3 2")
}

// A top-level arena can be used by a thread: destroying it runs no code of the program's threads.
func TestTopLevelArenaUsedByThread(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "arena_top_level", `import "std/sync"
import "std/thread"
define Box struct [arena: sync.Mutex[Arena]]
bind SHARED = Box[arena: sync.Mutex[Arena].new(Arena.new())]
bind use = fn(n: int) int: lock(a in SHARED.arena): { a.alloc("$n"); n + 1 }
bind main = fn(): {
	let t = thread.spawn(cl(): use(1))
	println("${use(2)} ${t.join()}")
}
`, "3 2")
}
