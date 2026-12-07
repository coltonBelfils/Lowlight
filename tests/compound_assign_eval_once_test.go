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

	// LHS place is resolved before RHS mutates the index variable.
	let idx = 0
	xs[idx] += {
		idx = 2
		100
	}
	assert(xs[0] == 115 and xs[2] == 30)
}
`
	runInlineStrict(t, "compound_assign_eval_once", src, false)
}
