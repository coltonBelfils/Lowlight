package sema_test

import "testing"

func TestMatchRefSubject(t *testing.T) {
	rep := checkSrc(`
define Point struct [
	x: int,
	y: int,
]

bind Point.eq = fn(self, other: Point) bool: self.x == other.x and self.y == other.y
bind Point.is_origin = fn(self) bool: self.x == 0 and self.y == 0

bind check_all = fn(
	ri: ref[int],
	rs: ref[string],
	rc: ref[char],
	rb: ref[bool],
	rp: ref[Point],
	ro: ref[?int],
) int: {
	let a = match(ri):
		when 0: 10
		when in 1..=10: 20
		default: 30

	let b = match(rs):
		when "hi": 1
		when "bye": 2
		default: 3

	let c = match(rc):
		when 'a': 1
		when in 'b'..='z': 2
		default: 3

	let d = match(rb):
		when true: 1
		default false: 0

	let target = Point[x: 1, y: 2]
	let e = match(rp):
		when target: 10
		when is_origin(): 20
		default: 30

	let f = match(ro):
		when none: 0
		when 7: 7
		default: 99

	a + b + c + d + e + f
}
`)
	if rep.HasErrors() {
		t.Fatalf("unexpected sema errors matching ref[T] subjects:\n%s", rep.Format())
	}
}
