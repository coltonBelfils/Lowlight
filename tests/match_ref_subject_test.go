package tests

import "testing"

func TestMatchRefSubject(t *testing.T) {
	t.Parallel()
	src := `
define Point struct [
	x: int,
	y: int,
]

bind Point.eq = fn(self, other: Point) bool: self.x == other.x and self.y == other.y
bind Point.is_origin = fn(self) bool: self.x == 0 and self.y == 0

bind match_int = fn(r: Ref[int]) int: {
	match(r):
		when 0: 100
		when in 1..10: 200
		default: 300
}

bind match_str = fn(r: Ref[string]) int: {
	match(r):
		when "alpha": 1
		when "beta": 2
		default: 3
}

bind match_char = fn(r: Ref[char]) int: {
	match(r):
		when 'x': 10
		when in 'a'..='f': 20
		default: 30
}

bind match_bool = fn(r: Ref[bool]) int: {
	match(r):
		when true: 11
		default false: 22
}

bind match_struct = fn(r: Ref[Point]) int: {
	let target = Point[x: 3, y: 4]
	match(r):
		when target: 34
		when is_origin(): 1
		default: 99
}

define Slot struct [value?: ?int]

bind match_opt = fn(r: Ref[Slot]) int: {
	match(r.value?):
		when none: -1
		when 7: 77
		default: 55
}

bind main = fn(): {
	let arena = Arena.new()

	let i0 = arena.alloc(0)
	let i5 = arena.alloc(5)
	let i10 = arena.alloc(10)
	assert(match_int(i0) == 100)
	assert(match_int(i5) == 200)
	assert(match_int(i10) == 300)

	let s1 = arena.alloc("alpha")
	let s2 = arena.alloc("gamma")
	assert(match_str(s1) == 1)
	assert(match_str(s2) == 3)

	let c1 = arena.alloc('x')
	let c2 = arena.alloc('c')
	let c3 = arena.alloc('z')
	assert(match_char(c1) == 10)
	assert(match_char(c2) == 20)
	assert(match_char(c3) == 30)

	let b1 = arena.alloc(true)
	let b2 = arena.alloc(false)
	assert(match_bool(b1) == 11)
	assert(match_bool(b2) == 22)

	let p1 = arena.alloc(Point[x: 3, y: 4])
	let p2 = arena.alloc(Point[x: 0, y: 0])
	let p3 = arena.alloc(Point[x: 5, y: 6])
	assert(match_struct(p1) == 34)
	assert(match_struct(p2) == 1)
	assert(match_struct(p3) == 99)

	assert(match_opt(arena.alloc(Slot[value?: none])) == -1)
	assert(match_opt(arena.alloc(Slot[value?: 7])) == 77)
	assert(match_opt(arena.alloc(Slot[value?: 8])) == 55)
}
`
	runInlineStrict(t, "match_ref_subject", src, false)
}
