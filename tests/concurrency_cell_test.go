package tests

import (
	"strings"
	"testing"
)

// A change made through a read-only borrow is seen by everyone who has the cell, and the value's
// address survives moves.
func TestConcurrencyRawCell(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "raw_cell", `
import "std/raw"

define Noisy struct [name: string]
bind Noisy.drop = fn(&self): println("drop ${self.name}")

define Counter struct [hits: raw.Cell[int]]
bind Counter.hit = fn(self) int: unsafe { *self.hits.get() += 1; *self.hits.get() }
bind hit_twice = fn(c: Counter): { c.hit(); c.hit() }
bind TOTAL = fn(c: own Counter) int: c.hit()

bind main = fn(): {
	bind c = Counter[hits: raw.Cell[int].new(5)]
	hit_twice(c)
	bind f = fn(x: Counter) int: x.hit()
	println(f(c))
	bind before = c.hits.get()
	bind moved = own c
	println(before == moved.hits.get())
	println(TOTAL(own moved))

	bind names = raw.Cell[[string]].new(["a".copy()])
	unsafe { (*names.get()).push("b".copy()) }
	println(names.into_inner().len())
	bind n = raw.Cell[Noisy].new(Noisy[name: "cell"])
	{ bind kept = raw.Cell[Noisy].new(Noisy[name: "inner"]).into_inner(); println(kept.name) }
	println("end")
}
`, strings.TrimSpace(`
8
true
9
2
inner
drop inner
end
drop cell`))
}
