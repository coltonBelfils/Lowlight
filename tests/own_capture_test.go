package tests

import "testing"

// Scoped closures change the variables they took with `own`, and keep them between calls.
func TestChangeOwnCapture(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "own_capture", `import "std/raw"
import "std/sort"
define Crew struct [tasks: raw.Cell[[cl()]]]
bind Crew.new = fn() Crew: Crew[tasks: raw.Cell[[cl()]].new([])]
bind Crew.spawn = fn(self, task: scoped own cl() + Sendable): unsafe { (*self.tasks.get()).push(own task) }
bind Crew.drop = fn(&self): unsafe { for(t in *self.tasks.get()): t() }
define Item struct [n: int, tags: [string]]
bind twice = fn(f: scoped cl()): { f(); f() }
bind fill = fn(xs: &[string], s: string): xs.push(s.copy())
const WORDS = ["x", "y"]

bind main = fn(): {
	let xs = [6, 5, 4, 3, 2, 1, 0]
	{
		let crew = Crew.new()
		let it = xs.chunks_mut(3)
		while(true): {
			let c = it.next() ?? while <-
			crew.spawn(cl(): {
				(own c).sort()
				(own c)[0] *= 10
				for(&x in own c): x += 1
			})
		}
	}
	println("$xs")
	let item = Item[n: 1, tags: ["a".copy()]]
	let words = WORDS.copy()
	let ages = #["a": 1]
	let arr: [2: int] = [2: 1, 2]
	twice(cl(): {
		(own item).n += 1
		(own item).tags[0].push("!")
		fill(&own words, "z")
		(own words)[0] = "first".copy()
		for(&w in own words): w.push(".")
		(own ages)["k${ages.len()}"] = 5
		(own arr)[0] += 1
		println("${item.n} ${item.tags} $words ${ages.len()} $arr")
	})
	println("$arr $WORDS")
}
`, `[41, 6, 7, 11, 3, 4, 1]
2 [a!] [first., y., z.] 2 [2, 2]
3 [a!!] [first., y.., z.., z.] 3 [3, 2]
[1, 2] [x, y]`)
}

// The compile-time evaluator agrees with the compiled program.
func TestChangeOwnCaptureComptime(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "own_capture_comptime", `
const run = fn(f: scoped cl()): { f(); f() }
const push = fn(xs: &[int], n: int): xs.push(n)
const add = fn(n: &int, by: int): run(cl(): { &n += by })
const total = fn() int: {
	let out = 0
	let xs = [1, 2]
	let arr: [2: int] = [2: 1, 2]
	run(cl(): {
		(own xs)[0] += 1
		(own xs).push(3)
		push(&own xs, 4)
		(own arr)[0] += 1
		&out = xs[0] * 100 + xs.len() * 10 + arr[0]
	})
	let words = ["a"]
	run(cl(): run(cl(): (&words).push("b")))
	add(&out, words.len())
	out * 10 + arr[0]
}
const N = comptime total()
bind main = fn(): println("$N ${total()}")
`, "3731 3731")
}
