package sema_test

import "testing"

func TestSliceRefBase(t *testing.T) {
	rep := checkSrc(`
bind check_slices = fn(
	rl: ref[[int]],
	ra: ref[[4: int]],
	rs: ref[string],
) int: {
	let l1 = rl[1..3]
	let l2 = rl[1..=2]
	let l3 = rl[2..]
	let l4 = rl[..2]
	let l5 = rl[..]

	let a1 = ra[1..3]
	let a2 = ra[1..=2]
	let a3 = ra[2..]
	let a4 = ra[..2]
	let a5 = ra[..]

	let s1 = rs[1..4]
	let s2 = rs[1..=3]
	let s3 = rs[2..]
	let s4 = rs[..3]
	let s5 = rs[..]

	l1.len() + l2.len() + l3.len() + l4.len() + l5.len() +
		a1.len() + a2.len() + a3.len() + a4.len() + a5.len() +
		s1.len() + s2.len() + s3.len() + s4.len() + s5.len()
}
`)
	if rep.HasErrors() {
		t.Fatalf("unexpected sema errors slicing ref[T] bases:\n%s", rep.Format())
	}
}
