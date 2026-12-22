package tests

import "testing"

// `for(&x in xs)` changes the collection at compile time too, and never a constant it came from.
func TestComptimeMutLoop(t *testing.T) {
	t.Parallel()
	const want = "[12, 23] [2, 3] [ab, new] 6 [kx, k] [2, 3] [7] [2, 3] [[2], [3]] [] [1, 9] 12\n[11, 12] [11, 12] [ax, bx] [1, 2] [1, 2] [a, b]"
	runAtomicProgram(t, "comptime_mut_loop", `
const NUMS = [1, 2]
const BYTES: [u8] = [1, 2]
const WORDS = ["a", "b"]
define Bag struct [items: [int]]
const bump = fn(xs: &[int]): { for(&x in xs): x += 1 }
const run = fn(f: scoped cl() int) int: f() + f()
const t = fn() string: {
	let xs = [1, 2]
	for(&x in xs): x += 1
	for(i, &x in xs): x += (i + 1) * 10
	let a: [2: int] = [2: 1, 2]
	for(&x in a): x += 1
	let ss = ["a", "b"]
	for(i, &s in ss): { if(i == 0): s.push("b") else: s = "new".copy() }
	let m = #["k": 1]
	for(k, &v in m): v += k.len() + 4
	let ks = ["k", "k"]
	for(&s in ks): { s.push("x"); for <- }
	let bs: [u8] = [1, 2]
	for(&b in bs): b += 1
	let bag = Bag[items: [6]]
	for(&x in bag.items): x += 1
	let ys = [1, 2]
	bump(&ys)
	let nested = [[1], [2]]
	for(&n in nested): { for(&x in n): x += 1 }
	let empty: [int] = []
	for(&x in empty): x += 1
	let cut = [1, 2]
	for(i, &x in cut): { if(i == 0): next <-; x = 9 }
	let taken = [1, 2]
	let sum = run(cl() int: { for(&x in own taken): x += 1; let n = 0; for(x in own taken): n += x; n })
	"$xs $a $ss ${m["k"]} $ks $bs ${bag.items} $ys $nested $empty $cut $sum"
}
const from_const = fn() string: {
	let ns = NUMS.copy()
	for(&n in ns): n += 10
	let bs = BYTES.copy()
	for(&b in bs): b += 10
	let ws = WORDS.copy()
	for(&w in ws): w.push("x")
	"$ns $bs $ws $NUMS $BYTES $WORDS"
}
const A = comptime t()
const B = comptime from_const()
bind main = fn(): { println(A); println(B); assert(A == t(), t()); assert(B == from_const(), from_const()) }
`, want)
}
