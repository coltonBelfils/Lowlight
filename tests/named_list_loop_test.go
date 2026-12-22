package tests

import "testing"

// A list or array whose type is the named struct loops like `[T]` and `[N: T]`.
func TestLoopOverNamedListAndArray(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "named_list_loop", `
define Bag struct [items: List[string]]
bind Array[T].count_up = fn(&self, by: T) int: {
	let n = 0
	for(x in self): n += 1
	for(i, &x in self): { x += by; n += i }
	n
}
bind make = fn() List[int]: List[int].filled(3, 2)
bind main = fn(): {
	let xs = List[int].filled(4, 1)
	for(&x in xs): x += 1
	for(i, &x in xs): x += i
	let n = 0
	for(x in xs): n += x
	for(x in make()): n += x
	println("$xs $n")
	let bag = Bag[items: List[string].filled(2, "a".copy())]
	for(&s in bag.items): s.push("!")
	for(i, s in bag.items): println("$i $s")
	let arr: [3: int] = [3: 1, 2, 3]
	println("${arr.count_up(10)} $arr")
}
`, "[2, 3, 4, 5] 20\n0 a!\n1 a!\n6 [11, 12, 13]")
}
