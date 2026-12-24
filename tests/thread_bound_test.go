package tests

import "testing"

// An arena can take values that only one thread may destroy, as long as they are destroyed on that thread.
func TestThreadBoundValuesStay(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "thread_bound_values", `import "std/raw"
import "std/thread"
define Handle struct [ p: raw.Ptr[int], name: string ]
bind Handle.new = fn(name: string) Handle: unsafe {
	let p = raw.alloc_uninit[int](1)
	p.write(0)
	Handle[p: p, name: name.copy()]
}
bind Handle.drop = fn(&self): { println("drop ${self.name}"); unsafe raw.free(self.p) }
bind fill = fn(a: Arena, name: string): { let _ = a.alloc(Handle.new(name)) }
bind twice = fn(f: scoped cl()): { f(); f() }

bind main = fn(): {
	let here = Arena.new()
	fill(here, "main")
	let a = Arena.new()
	{ let _ = a.alloc("text".copy()) }
	thread.spawn(cl(): { fill(a, "worker"); twice(cl(): fill(a, "nested")); println("worker ends") }).join()
	thread.spawn(cl(): { let b = Arena.new(); fill(b, "own arena") }).join()
	println("main ends")
}
`, `worker ends
drop nested
drop nested
drop worker
drop own arena
main ends
drop main`)
}
