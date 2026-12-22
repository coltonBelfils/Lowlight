package tests

import "testing"

// Moving a field out of an owned variable destroys the other fields, and the moved one only once.
func TestFieldMoveDropsOnce(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "field_move", `
define R struct [n: int]
bind R.drop = fn(&self): print("-${self.n} ")
define Item struct [other: R, value: R, words: [string]]
define Box[T] struct [value: T, id: int]
bind item = fn(n: int) Item: Item[other: R[n: n * 10], value: R[n: n], words: ["a", "b"]]
bind eat = fn(r: own R): print("eat${r.n} ")
bind tail = fn() R: { let i = item(1); own i.value }
bind opt = fn(give: bool) ?R: { let i = item(2); if(not give): func <- none; func <- own i.value }
bind param[T] = fn(b: own Box[T]) T: own b.value
bind temp = fn() [string]: item(5).words
bind main = fn(): {
	{ let r = tail(); print("got${r.n} ") }
	println("")
	{ let r? = opt(true); print("got${r? == none} "); let s? = opt(false); print("got${s? == none} ") }
	println("")
	{ let r = param(Box[R][value: R[n: 3], id: 1]); print("got${r.n} ") }
	println("")
	{ let i = item(4); eat(own i.value) }
	println("")
	println(temp().len())
	let i = item(6)
	let words = own i.words
	println("${words.len()}")
}
`, "-10 got1 -1 \n-20 gotfalse -2 -20 gottrue -2 \ngot3 -3 \n-40 eat4 -4 \n-5 -50 2\n-6 -60 2")
}
