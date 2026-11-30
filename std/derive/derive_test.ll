@derive(Equatable, Comparable, Hashable, Copyable, Printable)
define _DerivePair struct [
	a: int,
	b: string,
]

@derive(Equatable, Comparable, Hashable, Copyable, Printable)
define _DeriveMode enum [
	off,
	val: int,
]

@test("std/derive @derive struct and enum eq, cmp, hash, copy, and to_string")
bind test_std_derive_inline = fn(): {
	let p1 = _DerivePair[a: 1, b: "x".copy()]
	let p2 = p1.copy()
	assert(p1 == p2 and p1.hash() == p2.hash(), "derived struct eq/copy/hash")
	assert(p1 < _DerivePair[a: 2, b: "a"] and p1 < _DerivePair[a: 1, b: "y"], "derived struct cmp")
	assert("$p1" == "_DerivePair[a: 1, b: x]", "derived struct to_string")

	let m1 = _DeriveMode.val(42)
	let m2 = _DeriveMode.off
	assert(m1 != m2 and m2 < m1, "derived enum eq/cmp")
	assert(m1.copy() == m1 and m1.hash() == _DeriveMode.val(42).hash(), "derived enum copy/hash")
	assert("$m2 $m1" == "_DeriveMode.off _DeriveMode.val(42)", "derived enum to_string")
}
