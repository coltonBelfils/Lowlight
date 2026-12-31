package tests

import "testing"

const temporariesProgram = `
define Row struct [s: string, n: int]
@derive(Printable)
define Names struct [first: string, last: string]
define Loud struct [name: string]
bind Loud.drop = fn(&self): println("drop ${self.name}")
bind Loud.size = fn(self) int: { println("size ${self.name}")
	self.name.len() }

const Row.new = fn(s: string) Row: Row[s: s.copy(), n: s.len()]
const Row.len = fn(self) int: self.s.len()
const id = fn(p: string) string: p.copy()
const ln = fn(p: string) int: p.len()
const sum = fn(xs: [int]) int: { let t = 0
	for(x in xs): t += x
	t }
const total = fn(r: Row) int: r.n + r.s.len()
const words = fn(s: string) #[string]: #[s.copy(), "w"]
bind shout = fn(p: string) int: { println("shout $p")
	p.len() }
const make = fn(p: string) cl() string: { let q = p.copy()
	cl(): q.copy() }

bind text = id("ba" + "se")
bind size = ("ab" + "c").len()
bind items = ["q", "r"].len()
bind row_len = Row.new("abc" + "d").len()
bind called = make("a" + "b")()
bind pair = +[Row.new("a" + "b"), 1].0.len()
bind loud = Loud[name: "top"].size()

const loops = fn(xs: [string]) string: {
	let out: [string] = []
	out.push("${for(x in xs): "<" + x + ">"}")
	out.push("${for(i in 0..3): id("f$i")}")
	out.push("${for(i in 0..3): ln("f$i")}")
	out.push("${for(x in xs): (x + "a" + "b").len()}")
	out.push("${for(x in xs): (x + "abc")[1..3]}")
	out.push("${for(i in 0..3): sum([i] + [i, 1])}")
	out.push("${for(i in 0..2): [i] + [i] + [i]}")
	out.push("${for(x in xs): total(Row.new(x + "!"))}")
	out.push("${for(x in xs): Row.new(x + "!").s}")
	out.push("${for(i in 0..2): (for(x in xs): x + "$i" + ".")}")
	out.push("${for(x in words("v" + "1")): x + "/" + x + "/"}".len().to_string())
	let seen = for(x in xs) #[string]: "<" + x + ">"
	out.push("${seen.len()} ${seen.contains("<b>")}")
	let sizes = for(x in xs) #[string: int]: MapEntry[key: "<" + x + ">", value: ln(x + "!")]
	out.push("${sizes["<a>"]} ${sizes["<b>"]}")
	let rows = for(x in xs): Row.new("<" + x + ">")
	out.push("${for(r in rows): r.s + "." + r.s}")
	out.join(" ")
}

bind fields = fn() string: {
	let xs = comptime for(i in 0..3) [string]: id("c$i")
	let three = comptime for(i in 0..3) [3: string]: id("a$i")
	let names = Names[first: "x", last: "y"]
	let more = comptime for(f in comp.fields_of[Names]()) Names: id("u" + names.field(f))
	"$xs ${three[0]} ${three[2]} ${more.first} ${more.last}"
}

const LOOPS = loops(["a", "b"])

bind main = fn(): {
	println("$text $size $items $row_len $called $pair $loud")
	println(loops(["a", "b"]))
	println(LOOPS)
	println(fields())
	let sizes = for(i in 0..2): Loud[name: "l$i"].size()
	println("$sizes")
	unsafe forget(shout("a" + "b"))
}
`

// LOW-725: the temporaries of a value are destroyed after the value was made from them.
func TestTemporariesOutliveTheirValue(t *testing.T) {
	t.Parallel()
	const loops = `[<a>, <b>] [f0, f1, f2] [2, 2, 2] [3, 3] [ab, ab] [1, 3, 5] [[0, 0, 0], [1, 1, 1]] [4, 4] [a!, b!] [[a0., b0.], [a1., b1.]] 14 2 true 2 2 [<a>.<a>, <b>.<b>]`
	want := "size top\ndrop top\nbase 3 2 4 ab 2 3\n" + loops + "\n" + loops + "\n[c0, c1, c2] a0 a2 ux uy\n" +
		"size l0\ndrop l0\nsize l1\ndrop l1\n[2, 2]\nshout ab\n"
	for _, release := range []bool{false, true} {
		if out := runInlineStrict(t, "temporaries_order", temporariesProgram, release); out != want {
			t.Errorf("release=%v: got\n%s\nwant\n%s", release, out, want)
		}
	}
}
