package sema_test

import (
	"strings"
	"testing"
)

const lockWhenPrelude = lockPrelude + `
@unsafe_guarantee(Lockable)
define Gate[T] struct [m: Mutex[T]]
bind Gate[T].new = fn(v: own T) Gate[T]: Gate[T][m: Mutex[T].new(own v)]
bind Gate[T].acquire = fn(self) raw.Ptr[T]: self.m.p
bind Gate[T].release = fn(self): {}
bind Gate[T].acquire_shared = fn(self) raw.Ptr[T]: self.m.p
bind Gate[T].release_shared = fn(self): {}
bind Gate[T].wait = fn(self, timeout_ns: int) bool: timeout_ns < 0

bind second = fn() time.Duration: time.Duration.from_millis(1000.0)
bind yes = fn(xs: own [int]) bool: xs.len() > 0
bind slow = fn(m: own Gate[int]) time.Duration: second()
bind pop[M] = fn(m: M) int: lock(&v in m) when(v.len() > 0): { v.clear(); v.len() }
bind wants = fn(w: Waitable[int]): {}
bind tail = fn(m: Gate[int]): lock(&v in m) when(v > 0) timeout(second()): { v += 1 }
bind early = fn(m: Gate[int]) int: {
	lock(&v in m) when(v > 0) timeout(second()): func <- v
	0
}
bind always = fn(m: Gate[int]) int: lock(&v in m) when(v > 0): func <- v
`

func TestConcurrencyLockWhen(t *testing.T) {
	gate := "let m = Gate[int].new(1); "
	list := "let m = Gate[[int]].new([1]); "
	cases := []struct{ name, body, want string }{
		{"statement", gate + `lock(&v in m) when(v > 0): v += 1`, ""},
		{"value", gate + `bind n: int = lock(v in m) when(v > 0): v; println(n)`, ""},
		{"timeout value", gate + `bind n? = lock(v in m) when(v > 0) timeout(second()): v; println(n? ?? 0)`, ""},
		{"timeout expected", gate + `bind n?: ?int = lock(v in m) when(v > 0) timeout(second()): v; println(n? ?? 0)`, ""},
		{"timeout flattens", gate + `bind o?: ?int = 1; bind n? = lock(v in m) when(v > 0) timeout(second()): o?; println(n? ?? 0)`, ""},
		{"generic", list + `println(pop(m))`, ""},
		{"implements Waitable", gate + `wants(m)`, ""},
		{"timeout stays a name", `bind timeout = fn(n: int) int: n; println(timeout(1))`, ""},

		{"not waitable", `let m = Mutex[int].new(1); lock(&v in m) when(v > 0): v += 1`, "cannot wait on a lock of type Mutex[int]"},
		{"interface", `bind f = cl(d: Lockable[int]): { lock(&v in d) when(v > 0): v += 1 }; f(Gate[int].new(1))`, "cannot wait on a lock of type Lockable[int]"},
		{"not bool", gate + `lock(&v in m) when(v): v += 1`, "bool"},
		{"mutating condition", list + `lock(&v in m) when({ v.push(1); true }): v.clear()`, "cannot"},
		{"moving condition", list + `let xs = [1]; lock(&v in m) when(yes(own xs)): v.clear()`, `"xs" is moved in a ` + "`when` condition"},
		{"double lock in condition", gate + `lock(&v in m) when(lock(w in m): w > 0): v += 1`, `"m" is already locked`},
		{"variable in timeout", gate + `lock(&v in m) when(v > 0) timeout(time.Duration.from_nanos(v)): v += 1`, `"v"`},
		{"move lock in timeout", gate + `lock(&v in m) when(v > 0) timeout(slow(own m)): v += 1`, "while it is locked"},
		{"timeout type", gate + `lock(&v in m) when(v > 0) timeout(5): v += 1`, "`timeout` expects a `time.Duration`, got int"},
		{"timeout is optional", gate + `bind n: int = lock(v in m) when(v > 0) timeout(second()): v; println(n)`, "?int"},
		{"maybe moved", gate + `let xs = [1]; lock(&v in m) when(v > 0) timeout(second()): println(yes(own xs)); println(xs.len())`, "moved"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rep := checkSrc("import \"std/time\"\n" + propsPrelude + lockWhenPrelude + "\nbind main = fn(): {\n\t" + c.body + "\n}\n")
			if got := rep.Format(); (c.want == "" && got != "") || !strings.Contains(got, c.want) {
				t.Fatalf("expected %q, got:\n%s", c.want, got)
			}
		})
	}
}

// A condition that reads state other than the locked value may never be checked again after it
// changes, so calling a clock, an atomic, a cancel token, or another lock directly is a warning.
func TestConcurrencyLockWhenOutsideState(t *testing.T) {
	for _, c := range []struct{ name, cond, want string }{
		{"locked value", `v > 0`, ""},
		{"constant", `v > limit`, ""},
		{"helper", `late()`, ""},
		{"duration", `time.Duration.from_nanos(v).to_nanos() > 0`, ""},
		{"clock", `time.now_nanos() > v`, "a clock"},
		{"elapsed", `start.elapsed_nanos() > v`, "a clock"},
		{"atomic", `unsafe raw.atomic_load(raw.addr_of(flag), Ordering.acquire)`, "an atomic"},
		{"Atomic", `ready.load()`, "an atomic"},
		{"cancel token", `tok.is_cancelled()`, "a cancel token"},
		{"other lock", `lock(w in other): w > v`, "another lock"},
	} {
		t.Run(c.name, func(t *testing.T) {
			rep := checkSrcWithStd(t, "import \"std/time\"\nimport \"std/sync\"\n" + propsPrelude + lockWhenPrelude + `
bind late = fn() bool: time.now_nanos() > 0
bind main = fn(): {
	let m = Gate[int].new(1); let other = Gate[int].new(1); let flag = true
	bind limit = 0; bind start = time.Instant.now()
	let ready = sync.Atomic[bool].new(true); let tok = sync.CancelSource.new().token()
	println("${ready.load()} ${tok.is_cancelled()} ${other.m.peek() == other.m.peek()} ${limit} ${start.nanos} ${flag}")
	lock(&v in m) when(` + c.cond + `): v += 1
}
`)
			got := rep.Format()
			if rep.HasErrors() || (c.want == "" && got != "") || !strings.Contains(got, c.want) {
				t.Fatalf("expected warning %q, got:\n%s", c.want, got)
			}
		})
	}
}
