package tests

import (
	"testing"
)

// TestScopedClosuresBorrowCallerLocals runs scoped closure parameters (§7.7) on both backends, in
// debug and release, under ASan/UBSan and leak checking:
// unmarked captures are read through a borrow, a use marked `&` changes the caller's variable
// (including through a `&` parameter and a nested scoped closure), and a use marked `own` moves the
// value in.
func TestScopedClosuresBorrowCallerLocals(t *testing.T) {
	t.Parallel()
	const src = `
import "std/raw"
define Crew struct [
	ran: int,
]
bind Crew.new = fn() Crew: Crew[ran: 0]
bind Crew.spawn = fn(self, task: scoped own cl()): task()

// Keeper stores its tasks in unsafe code and runs them when destroyed, like a scope joining (§7.7).
define Keeper struct [
	tasks: raw.Cell[[cl()]],
]
bind Keeper.new = fn() Keeper: Keeper[tasks: raw.Cell[[cl()]].new([])]
bind Keeper.spawn = fn(self, task: scoped own cl()): unsafe { (*self.tasks.get()).push(own task) }
bind Keeper.drop = fn(&self): unsafe {
	for(t in *self.tasks.get()): t()
}

bind run = fn(f: scoped cl()): f()
bind both = fn(a: scoped cl(), b: scoped cl()): {
	a()
	b()
}
bind bump = fn(n: &int): run(cl(): { &n += 10 })

bind main = fn(): {
	let total = 0
	let names = ["a", "b"]
	run(cl(): { &total += names.len() })
	both(cl(): { &total += 1 }, cl(): println(names[0]))
	let k = 5
	bump(&k)
	run(cl(): { &k = k + 1 })
	let words: [string] = []
	run(cl(): {
		(&words).push("x")
		run(cl(): (&words).push(names[1].copy()))
	})
	{
		let crew = Crew.new()
		crew.spawn(cl(): { &total += 100 })
		crew.spawn(cl(): println(words[1]))
	}
	words.push("y")
	{
		let keeper = Keeper.new()
		keeper.spawn(cl(): { &total += 1000 })
		keeper.spawn(cl(): println("kept ${words[2]}"))
		println("before drop")
	}
	let msg = "moved"
	run(cl(): println(own msg))
	println("total=$total k=$k words=${words.len()}")
}
`
	const want = "a\nb\nbefore drop\nkept y\nmoved\ntotal=1103 k=16 words=3\n"
	for _, release := range []bool{false, true} {
		if got := runInlineStrict(t, "scoped_closures", src, release); got != want {
			t.Fatalf("release=%v: got %q, want %q", release, got, want)
		}
	}
}

// A closure that only overwrites a variable still captures it.
func TestScopedClosureOverwrite(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "scoped_overwrite", `
bind run = fn(f: scoped cl()): f()
bind main = fn(): {
	let n = 1
	let s = "a".copy()
	run(cl(): { &n = 5 })
	run(cl(): run(cl(): { &s = "b".copy() }))
	println("$n $s")
}
`, "5 b")
}
