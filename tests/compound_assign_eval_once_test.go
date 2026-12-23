package tests

import "testing"

func TestCompoundAssignEvalOnce(t *testing.T) {
	t.Parallel()
	src := `
bind next_idx = fn(c: &int) int: {
	let v = c
	c += 1
	v
}

bind main = fn(): {
	let xs = [10, 20, 30]
	let c1 = 0
	xs[next_idx(&c1)] += 5
	assert(c1 == 1 and xs[0] == 15 and xs[1] == 20)

	let arr = [3: 2, 3, 4]
	let c2 = 1
	arr[next_idx(&c2)] *= 10
	assert(c2 == 2 and arr[1] == 30 and arr[2] == 4)

	let mat = [[1, 2], [3, 4]]
	let r = 1
	let c3 = 0
	mat[next_idx(&r)][next_idx(&c3)] += 7
	assert(r == 2 and c3 == 1 and mat[1][0] == 10 and mat[1][1] == 4)

	// The right side runs before the target, like in a plain assignment.
	let idx = 0
	xs[idx] += {
		idx = 2
		100
	}
	assert(xs[0] == 15 and xs[2] == 130)
	idx = 0
	xs[idx] = {
		idx = 1
		7
	}
	assert(xs[0] == 15 and xs[1] == 7)
	const AT = comptime {
		let ys = [1, 2]
		let i = 0
		ys[i] += {
			i = 1
			5
		}
		ys
	}
	assert(AT[0] == 1 and AT[1] == 7)
}
`
	runInlineStrict(t, "compound_assign_eval_once", src, false)
}

// The right side can change what the target is in, so that its address is taken afterwards (LOW-782).
func TestCompoundAssignTargetMoves(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "compound_assign_target_moves", `
define Node struct [xs: [int], at: +[int, int]]
bind Node.grow = fn(&self) int: {
	for(_ in 1..1000): self.xs.push(1)
	func <- 5
}
bind grow = fn(r: Ref[Node]) int: r.grow()
bind both = fn(r: Ref[Node], s: Ref[Node]): { r.xs[1] += grow(s) }

bind main = fn(): {
	let n = Node[xs: [1, 2], at: +[1, 2]]
	n.xs[0] += n.grow()
	let r = &n
	r.xs[0] *= r.grow()
	both(r, r)
	r.at.1 -= grow(r)
	println("${r.xs[0]} ${r.xs[1]} ${r.xs.len()} ${r.at.1}")
}
`, "30 7 3998 -3")
}
