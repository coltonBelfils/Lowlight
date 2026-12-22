package tests

import (
	"strings"
	"testing"
)

// Every way out of a `lock` body releases the lock once, after the body's locals are destroyed and
// before a temporary lock is.
func TestConcurrencyLockRelease(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "lock_release", `
import "std/raw"

define Noisy struct [name: string]
bind Noisy.drop = fn(&self): println("drop ${self.name}")

@unsafe_guarantee(Lockable)
define Mutex[T] struct [name: string, p: raw.Ptr[T]]
bind Mutex[T].new = fn(name: string, v: own T) Mutex[T]: unsafe {
	let p = raw.alloc[T](1)
	p.write(own v)
	Mutex[T][name: name.copy(), p: p]
}
bind Mutex[T].acquire = fn(self) raw.Ptr[T]: { println("+${self.name}"); self.p }
bind Mutex[T].release = fn(self): println("-${self.name}")
bind Mutex[T].acquire_shared = fn(self) raw.Ptr[T]: { println("+${self.name} shared"); self.p }
bind Mutex[T].release_shared = fn(self): println("-${self.name} shared")
bind Mutex[T].drop = fn(&self): {
	println("free ${self.name}")
	unsafe { bind old = self.p.read(); raw.free(self.p) }
}

bind bump[M] = fn(m: M) int: lock(&v in m): { v.push(0); v.len() }
bind dyn = fn(m: SharedLockable[[int]]) int: lock(v in m): v.len()
bind early = fn(m: Mutex[[int]], stop: bool) string: {
	lock(&v in m): {
		bind n = Noisy[name: "local"]
		if(stop): func <- "early ${v.len()}"
		v.push(v.len())
		println(n.name)
	}
	"late"
}

bind main = fn(): {
	let m = Mutex[[int]].new("m", [1])
	lock(&v in m): v.push(2)
	println(lock(v in m): v.copy().len())
	println(bump(m))
	println(dyn(m))
	println(early(m, true))
	println(early(m, false))
	for(i in 0..3): {
		lock(&v in m): {
			if(i == 0): next <-
			if(i == 1): for <-
			v.clear()
		}
	}
	let words = lock(v in m): for(x in v): "w${x}"
	println(words.len())
	let maybe?: ?string = lock(v in m): "n${v.len()}"
	println(maybe? ?? "none")
	println(lock(&v in Mutex[string].new("tmp", "x".copy())): { v = "y".copy(); v.copy() })
	let ms = [Mutex[int].new("a", 1), Mutex[int].new("b", 2)]
	lock(&a in ms[0]): { lock(&b in ms[1]): { a += b; println(a) } }
}
`, strings.TrimSpace(`
+m
-m
+m shared
-m shared
2
+m
-m
3
+m shared
-m shared
3
+m
drop local
-m
early 3
+m
local
drop local
-m
late
+m
-m
+m
-m
+m shared
-m shared
4
+m shared
-m shared
n4
+tmp
-tmp
free tmp
y
+a
+b
3
-b
-a
free b
free a
free m`))
}
