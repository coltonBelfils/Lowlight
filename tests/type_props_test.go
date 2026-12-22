package tests

import "testing"

// `+ Sendable` / `+ Shareable` exist only at compile time: values convert to the plain type without
// any run-time work, alone and inside collections, fields and optionals.
func TestConcurrencyTypePropertySuffixes(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "type_props", `import "std/raw"

define Shape interface [area: fn(self) int]
define Sq struct [n: int]
bind Sq.area = fn(self) int: self.n * self.n

bind run = fn(f: scoped cl() + Sendable): f()
bind keep = fn(f: own cl() int + Sendable + Shareable) (cl() int + Sendable + Shareable): own f
bind plain = fn(f: cl() int) int: f()
bind area = fn(s: Shape) int: s.area()
bind total = fn(ss: [Shape + Sendable]) int: {
	let t = 0
	for(s in ss): t += area(s)
	t
}
define Job struct [go: cl() int + Sendable, shape?: ?(Shape + Sendable)]
bind send[T: Sendable + Shareable] = fn(x: own T) T: own x
@guarantee(Sendable, Shareable)
define Pair[A, B] struct [a: A, b: [B]]
@unsafe_guarantee(Sendable when T: Sendable, Shareable when T: Sendable)
define Cell[T] struct [p: raw.Ptr[T]]
bind inc = fn(x: int) int: x + 1
bind TOP: cl(int) int + Shareable = inc
bind one = fn() int: 1

bind main = fn(): {
	let n = 1
	let names = ["a"]
	run(cl(): { &n += names.len() })
	println(n)
	let k = 5
	let f = keep(cl() int: k + 1)
	println(plain(f))
	let fs: [cl() int + Sendable] = []
	fs.push(cl() int: k)
	fs.push(one)
	fs.push(own f)
	let sum = 0
	for(g in fs): sum += plain(g)
	println(sum)
	println(total([Sq[n: 2], Sq[n: 3]]))
	let sh: Shape + Sendable = Sq[n: 4]
	let j = Job[go: cl() int: k * 2, shape?: own sh]
	println(j.go())
	if(j.shape? as s): println(area(s))
	let boxed: Shape + Sendable = Sq[n: 6]
	let down: Shape = own boxed
	println(down.area())
	let o?: ?(cl() int + Sendable) = cl() int: k
	if(o? as oo): println(plain(oo))
	println(send([1, 2]).len())
	println(TOP(1))
	let c = cl(one)
	let g2: cl() int = fs[0].copy()
	println(c() + g2())
}
`, "2\n6\n12\n13\n10\n16\n36\n5\n2\n2\n6")
}
