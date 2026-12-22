package sema_test

import (
	"strings"
	"testing"
)

const lockPrelude = `
@unsafe_guarantee(Lockable, Sendable when T: Sendable, Shareable when T: Sendable)
define Mutex[T] struct [p: raw.Ptr[T]]
bind Mutex[T].new = fn(v: own T) Mutex[T]: unsafe {
	let p = raw.alloc[T](1)
	p.write(own v)
	Mutex[T][p: p]
}
bind Mutex[T].acquire = fn(self) raw.Ptr[T]: self.p
bind Mutex[T].release = fn(self): {}
bind Mutex[T].peek = fn(self) raw.Ptr[T]: { let p = self.acquire(); self.release(); p }
bind Mutex[T].reset = fn(&self): {}
bind Mutex[T].drop = fn(&self): {}

@unsafe_guarantee(Lockable)
define RwLock[T] struct [m: Mutex[T]]
bind RwLock[T].new = fn(v: own T) RwLock[T]: RwLock[T][m: Mutex[T].new(own v)]
bind RwLock[T].acquire = fn(self) raw.Ptr[T]: self.m.p
bind RwLock[T].release = fn(self): {}
bind RwLock[T].acquire_shared = fn(self) raw.Ptr[T]: self.m.p
bind RwLock[T].release_shared = fn(self): {}

define Bare struct [p: raw.Ptr[int]]
bind Bare.acquire = fn(self) raw.Ptr[int]: self.p
bind Bare.release = fn(self): {}

@unsafe_guarantee(Lockable)
define Slot struct [p: raw.Ptr[?int]]
bind Slot.acquire = fn(self) raw.Ptr[?int]: self.p
bind Slot.release = fn(self): {}

define Two struct [a: Mutex[int], b: Mutex[int], n: int]
bind bump[M] = fn(m: M): lock(&v in m): v += 1
bind dyn = fn(m: Lockable[int]) int: lock(v in m): v
bind stash = fn(f: own cl()): {}
bind eat = fn(m: own Mutex[int]): {}
`

func TestConcurrencyLock(t *testing.T) {
	cases := []struct{ name, body, want string }{
		{"exclusive", `let m = Mutex[int].new(1); lock(&v in m): v += 1`, ""},
		{"read-only", `let m = Mutex[[int]].new([1]); println(lock(v in m): v.len())`, ""},
		{"shared", `let m = RwLock[[int]].new([1]); bind n: int = lock(v in m): v.len(); println(n)`, ""},
		{"block value", `let m = Mutex[int].new(1); bind n = lock(&v in m): { v += 1; v }; println(n + 1)`, ""},
		{"optional expected", `let m = Mutex[int].new(1); bind n?: ?int = lock(v in m): v; println(n? ?? 0)`, ""},
		{"optional value", `let m = Slot[p: unsafe raw.null[?int]()]; lock(&v? in m): v? = none`, ""},
		{"generic and dynamic", `let m = Mutex[int].new(1); bump(m); println(dyn(m))`, ""},
		{"siblings stay usable", `let t = Two[a: Mutex[int].new(1), b: Mutex[int].new(2), n: 0]; lock(&v in t.a): { lock(&w in t.b): { v += w }; t.n = v }`, ""},
		{"elements may differ", `let ms = [Mutex[int].new(1), Mutex[int].new(2)]; lock(&a in ms[0]): { lock(&b in ms[1]): { a += b } }`, ""},
		{"one after another", `let m = Mutex[int].new(1); lock(&v in m): v += 1; lock(&v in m): v += 1`, ""},
		{"temporary", `lock(&v in Mutex[int].new(1)): v += 1`, ""},
		{"lock stays a name", `bind lock = fn(b: bool) bool: b; println(lock(true))`, ""},
		{"exits", `let m = Mutex[int].new(1); for(i in 0..3): { lock(&v in m): { if(i == 1): { next <- }; v += i } }`, ""},

		{"no claim", `let b = Bare[p: nil()]; lock(&v in b): v += 1`, "add `@unsafe_guarantee(Lockable)`"},
		{"no claim, generic", `let b = Bare[p: nil()]; bump(b)`, "does not promise"},
		{"not lockable", `let n = 1; lock(&v in n): v += 1`, "cannot lock a value of type int"},
		{"read-only binding", `let m = Mutex[int].new(1); lock(v in m): { v += 1 }`, "cannot mutate read-only borrowed variable"},
		{"optional name", `let m = Slot[p: unsafe raw.null[?int]()]; lock(&v in m): v = none`, "`lock` variable"},
		{"double lock", `let m = Mutex[int].new(1); lock(&v in m): { lock(&w in m): v += w }`, `"m" is already locked`},
		{"double field lock", `let t = Two[a: Mutex[int].new(1), b: Mutex[int].new(2), n: 0]; lock(&v in t.a): { lock(&w in t.a): v += w }`, `"t.a" is already locked`},
		{"double shared lock", `let m = RwLock[int].new(1); lock(v in m): { lock(w in m): println(v + w) }`, `"m" is already locked`},
		{"move out of binding", `let m = Mutex[[int]].new([1]); bind xs = lock(&v in m): v; println(xs.len())`, "cannot move borrowed"},
		{"store binding", `let m = Mutex[[int]].new([1]); let out = [[0]]; lock(&v in m): out.push(own v)`, "cannot move borrowed"},
		{"capture binding", `let m = Mutex[[int]].new([1]); lock(&v in m): stash(cl(): println(v.len()))`, "capture"},
		{"move the lock", `let m = Mutex[int].new(1); lock(&v in m): eat(own m)`, `while it is locked`},
		{"reassign the lock", `let m = Mutex[int].new(1); lock(&v in m): { m = Mutex[int].new(2) }`, `while it is locked`},
		{"change the lock", `let m = Mutex[int].new(1); lock(&v in m): m.reset()`, `while it is locked`},
		{"value expected", `let m = Mutex[int].new(1); bind s: string = lock(v in m): v; println(s)`, "`lock` body expects `string`"},
		{"compile time", `const n = { let m = Mutex[int].new(1); lock(v in m): v }; println(n)`, "compile"},
	}
	for _, c := range cases {
		runPropCase(t, c.name, lockPrelude, c.body, c.want)
	}
}

// The hooks may be called only by `lock` and inside the implementing type's package.
func TestConcurrencyLockHooks(t *testing.T) {
	for _, c := range []struct{ name, use, want string }{
		{"method", "bind f = fn(m: locks.Mutex[int]): { m.release() }", "`release` can only be called by `lock`"},
		{"interface", "bind f = fn(m: Lockable[int]): { m.release() }", "`release` can only be called by `lock`"},
		{"lock", "bind f = fn(m: locks.Mutex[int]): lock(&v in m): v += 1", ""},
		{"unclaimed", "define Door struct [n: int]\nbind Door.release = fn(self): {}\nbind f = fn(d: Door): d.release()", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			rep := checkSrcInTempDir(t, map[string]string{
				"locks/locks.ll": "import \"std/raw\"\n" + strings.Split(lockPrelude, "@unsafe_guarantee(Lockable)\ndefine RwLock")[0],
				"main.ll":        "import \"locks\"\n" + c.use + "\nbind g = fn(m: locks.Mutex[int]): { m.peek() }\nbind main = fn(): {}\n",
			}, "main.ll")
			if got := rep.Format(); (c.want == "" && rep.HasErrors()) || !strings.Contains(got, c.want) {
				t.Fatalf("expected %q, got:\n%s", c.want, got)
			}
		})
	}
}
