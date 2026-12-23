// Title: Pools and handles
// Category: Ownership
// Order: 54

import "std/pool"

// `pool.get` returns a copy, so a task must be copyable.
@derive(Copyable)
define Task struct [
	title: string,
	done: bool,
]

// A Pool stores values addressed by generational handles. `pool[h]` is
// the value itself. A handle to a freed value is detected instead of
// reaching a new value: `pool[h]` panics, and `get`, `at` and `ref`
// give `none`.
bind main = fn(): {
	let tasks = pool.Pool[Task].new()
	let write = tasks.alloc(Task[title: "write", done: false])
	let test = tasks.alloc(Task[title: "test", done: false])

	tasks[write].done = true
	println(tasks[write].done)
	if(tasks.ref(test) as t): t.title.push("!")

	tasks.free(test)
	println(tasks.get(test)?.title ?? "freed")
	println(tasks.len())
}
