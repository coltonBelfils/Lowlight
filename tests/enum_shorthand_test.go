package tests

import "testing"

func TestEnumShorthand(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "enum_shorthand", `
import "std/raw"

@derive(Equatable, Hashable, Printable)
define Color enum [red, green, blue]

@derive(Printable)
define Shape enum [empty, circle: int, named: string]

define Tree[T] enum [leaf, node: T]

define Pen struct [color: Color, alt?: ?Color]

const FAVORITE: Color = _.blue
const SIZES: Shape = _.circle(4)

bind paint = fn(c: Color) string: "${c}"
bind keep = fn(s: own Shape) Shape: own s
bind pick = fn(warm: bool) Color: if (warm): _.red else: _.blue
bind early = fn(n: int) Shape: {
	if (n == 0): func <- _.empty
	if (n == 1): func <- _.named("one" + "!")
	match (n):
		when 2: _.circle(n)
		default: _.empty
}
bind show[T] = fn(v: T, c: Color) string: "${c}"
bind count[T] = fn(v: T, cs: [Color]) int: cs.len()
define Tagged[T] struct [v: T, color: Color]
bind same[T: Equatable] = fn(a: T, b: T) bool: a == b
bind size = fn(t: Tree[int]) int: match (t):
	when leaf: 0
	default node(n): n

bind main = fn(): {
	let red = 3
	let _ = "unrelated"
	println("${paint(_.red)} ${paint(Color.green)} ${red}")
	println("${keep(_.named("a" + "b"))} ${keep(_.empty)} ${keep(Shape.circle(1))}")
	println("${pick(true)} ${pick(false)} ${early(0)} ${early(1)} ${early(2)}")
	let c: Color = _.green
	c = _.blue
	let maybe?: ?Color = _.red
	println("${c == _.blue} ${_.red != c} ${c == _.red} ${maybe? == _.red} ${maybe? ?? _.green}")
	let pen = Pen[color: _.green, alt?: _.red]
	pen.color = _.blue
	println("${pen.color} ${pen.alt? ?? _.green}")
	let cs: [Color] = [_.red, Color.green, _.blue]
	cs.push(_.red)
	println("${cs.len()} ${cs[2]} ${cs[3]}")
	println("${show(1, _.green)} ${same(c, _.blue)}")
	println("${size(_.leaf)} ${size(_.node(7))}")
	println("${FAVORITE} ${SIZES}")
	println("${count(1, [_.red, _.blue])} ${show(1, if (c == _.red): _.red else: _.green)}")
	let tagged = Tagged[v: 1, color: if (c == _.red): _.red else: _.green]
	let names: #[Color: Shape] = #[_.red: _.circle(1), _.blue: _.empty]
	println("${tagged.color} ${names.len()}")
	match (c):
		when in [_.red, _.green]: println("other")
		default: println("blue")
	let n = 1
	unsafe {
		raw.atomic_store(raw.addr_of(n), 5, _.release)
		println("${raw.atomic_load(raw.addr_of(n), _.acquire)}")
	}
}
`, `Color.red Color.green 3
Shape.named(ab) Shape.empty Shape.circle(1)
Color.red Color.blue Shape.empty Shape.named(one!) Shape.circle(2)
true true false true Color.red
Color.blue Color.red
4 Color.blue Color.red
Color.green true
0 7
Color.blue Shape.circle(4)
2 Color.green
Color.green 2
blue
5`)
}
