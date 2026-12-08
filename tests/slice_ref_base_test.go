package tests

import "testing"

func TestSliceRefBase(t *testing.T) {
	t.Parallel()
	src := `
bind eq_ints = fn(a: [int], b: [int]) bool: {
	if(a.len() != b.len()): func <- false
	for(i in 0..a.len()): if(a[i] != b[i]): func <- false
	true
}

bind main = fn(): {
	let arena = Arena.new()

	let rl = arena.alloc([10, 20, 30, 40])
	let ol1 = rl[1..3]
	let ol2 = rl[1..=2]
	let ol3 = rl[2..]
	let ol4 = rl[..2]
	let ol5 = rl[..]
	assert(eq_ints(ol1, [20, 30]))
	assert(eq_ints(ol2, [20, 30]))
	assert(eq_ints(ol3, [30, 40]))
	assert(eq_ints(ol4, [10, 20]))
	assert(eq_ints(ol5, [10, 20, 30, 40]))
	assert(rl[1..3].len() == 2)
	let sum_l = 0
	for(x in rl[1..3]): sum_l += x
	assert(sum_l == 50)

	let ra = arena.alloc([4: 5, 6, 7, 8])
	let oa1 = ra[1..3]
	let oa2 = ra[1..=2]
	let oa3 = ra[2..]
	let oa4 = ra[..2]
	let oa5 = ra[..]
	assert(eq_ints(oa1, [6, 7]))
	assert(eq_ints(oa2, [6, 7]))
	assert(eq_ints(oa3, [7, 8]))
	assert(eq_ints(oa4, [5, 6]))
	assert(eq_ints(oa5, [5, 6, 7, 8]))
	assert(ra[1..3].len() == 2)
	let sum_a = 0
	for(x in ra[1..3]): sum_a += x
	assert(sum_a == 13)

	let rs = arena.alloc("abcdef")
	let os1 = rs[1..4]
	let os2 = rs[1..=3]
	let os3 = rs[2..]
	let os4 = rs[..3]
	let os5 = rs[..]
	assert(os1 == "bcd" and os2 == "bcd")
	assert(os3 == "cdef" and os4 == "abc" and os5 == "abcdef")
	assert(rs[1..4] == "bcd")
	assert(rs[1..4].len() == 3)
	let n_bytes = 0
	for(b in rs[1..4]): n_bytes += 1
	assert(n_bytes == 3)
}
`
	runInlineStrict(t, "slice_ref_base", src, false)
}
