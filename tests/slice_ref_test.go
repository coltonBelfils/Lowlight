package tests

import (
	"strings"
	"testing"
)

func TestSliceRef(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "slice_ref", `import "std/sort"
define Item struct [n: int, name: string]
bind Item.rename = fn(&self, to: string): { self.name = to.copy() }
define Box struct [items: [Item], grid: [3: int]]
const WORDS = ["c", "b", "a"]

bind fill = fn(v: &SliceRef[int], n: int) void: {
	if(v.len() <= 1): { for(&x in v): x = n; func <- }
	let l, r = unpack v.split_at_mut(v.len() / 2)
	fill(&l, n * 2)
	fill(&r, n * 2 + 1)
}

bind main = fn(): {
	let xs = [5, 4, 3, 2, 1]
	{
		let l, r = unpack xs.split_at_mut(2)
		l[0] += r[2]
		for(i, &x in r): x = x * 10 + i
		let sum = 0
		for(x in r): sum += x
		println("${l.len()} ${l[0]} ${sum} ${r.get(3) ?? -1} ${r.to_list()}")
		r.sort()
		l.swap(0, 1)
	}
	println("$xs")
	{
		let a, b = unpack xs.split_at_mut(5)
		fill(&a, 1)
		println("${a.len()} ${b.is_empty()}")
	}
	println("$xs")

	let box = Box[items: [Item[n: 1, name: "a".copy()], Item[n: 2, name: "b".copy()], Item[n: 3, name: "c".copy()]], grid: [3: 3, 2, 1]]
	{
		let l, r = unpack box.items.split_at_mut(1)
		l[0].name.push("!")
		l[0].n += r[1].n
		r[0].rename("new")
		r[1] = Item[n: 9, name: "last".copy()]
		r.swap(0, 1)
		let moved = own l
		for(&it in moved): it.n += 1
		let g, h = unpack box.grid.split_at_mut(1)
		g[0] += h[0]
		h.sort()
	}
	for(it in box.items): println("${it.n} ${it.name}")
	println("${box.grid}")

	let words: [string] = WORDS.copy()
	{
		let it = words.chunks_mut(2)
		let n = 0
		while(true): {
			let c = it.next() ?? while <-
			n += 1
			for(&w in c): w.push("$n")
			c.sort()
		}
	}
	println("$words $WORDS")
	let none_left: [int] = []
	let it = none_left.chunks_mut(4)
	if(it.next() as c): println(c.len()) else: println("empty")
}
`, strings.TrimSpace(`
2 6 63 -1 [30, 21, 12]
[4, 6, 12, 21, 30]
5 true
[4, 5, 6, 14, 15]
5 a!
9 last
2 new
[5, 1, 2]
[b1, c1, a2] [c, b, a]
empty`))
}

// An empty list has no memory, so its parts must not compute addresses in it.
func TestSliceRefOfEmptyList(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "slice_ref_empty", `bind main = fn(): {
	let xs: [int] = []
	{ let r = &xs[..]; println(r.len()) }
	{ let r = &xs[0..0]; println("${r[..].len()} ${r.to_list().len()}"); let q = &r[0..0]; println(q.len()) }
	{ let l, r = unpack xs.split_at_mut(0); println("${l.len()} ${r.len()}") }
	{ let r = &xs[..]; let a, b = unpack r.split_at_mut(0); println("${a.len()} ${b.len()}") }
	{ let it = xs.chunks_mut(2); if(it.next() as part): println(part.len()) else: println("done") }
}
`, "0\n0 0\n0\n0 0\n0 0\ndone")
}

// Two threads change the two halves of one list.
func TestSliceRefThreads(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "slice_ref_threads", syncExterns+`
bind work = extern fn(arg: raw.Ptr[u8]): {
	let v = unsafe arg.cast[SliceRef[int]]()
	for(i in 0..1000): unsafe { for(&x in *v): x += i }
}
bind main = fn(): {
	let xs = List[int].filled(64, 1)
	{
		let l, r = unpack xs.split_at_mut(32)
		let t = unsafe thread_start(work, raw.addr_of(l).cast[u8](), raw.null[u8]())
		work(unsafe raw.addr_of(r).cast[u8]())
		unsafe thread_join(t)
	}
	let sum = 0
	for(x in xs): sum += x
	println(sum)
}
`, "31968064")
}

func TestSliceRefPanics(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ body, want string }{
		{"let l, r = unpack xs.split_at_mut(4); l[0] = r[0]", "split_at_mut: 4 is out of range for length 3"},
		{"let l, r = unpack xs.split_at_mut(1); l[1] = r[0]", "index 1 out of bounds for length 1"},
		{"let l, r = unpack xs.split_at_mut(1); println(l[0] + r[-1])", "index -1 out of bounds for length 2"},
		{"let it = xs.chunks_mut(0); if(it.next() as c): println(c.len())", "chunks_mut: size must be positive"},
	} {
		runSync(t, "bind main = fn(): { let xs = [1, 2, 3]; "+c.body+" }\n", 1, func(t *testing.T, _, stderr string) {
			if !strings.Contains(stderr, c.want) {
				t.Errorf("%s: want %q, got:\n%s", c.body, c.want, stderr)
			}
		})
	}
}

// `&xs[a..b]` makes a `SliceRef`.
func TestTakenSlices(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "taken_slices", `import "std/sort"
bind fill = fn(v: &SliceRef[int], n: int): for(&x in v): x = n
bind sum = fn(v: SliceRef[int]) int: { let t = 0; for(x in v): t += x; t }
bind take = fn(v: own SliceRef[int]) int: v.len()
bind both = fn(a: &SliceRef[int], b: [int]): a.copy_from(b)
define Node struct [ items: [int], name: string ]
bind Node.part = fn(&self, n: int) scoped SliceRef[int]: &self.items[..n]
bind main = fn(): {
	let xs = [1, 2, 3, 4, 5]
	{
		let p = &xs[1..4]
		p[0] = 20
		p[2] += 1
		println("${p.len()} ${p[1..]} ${p[..=0]} ${p[1..2].len()}")
		{ let q = &p[1..=2]; q[0] = 7 }
		println("${p.to_list()}")
	}
	println("$xs")
	fill(&xs[..2], 9)
	println("$xs ${sum(&xs[3..])} ${take(&xs[..=2])}")
	println("$xs")
	(&xs[0..4]).sort()
	println("$xs")
	(&xs[1..3]).copy_from([70, 80])
	println("$xs")
	let arr: [4: int] = [4, 3, 2, 1]
	{ let p = &arr[1..]; p.sort(); p.copy_from(xs[..3]) }
	println("$arr")
	let n = Node[items: [1, 2, 3], name: "n"]
	{ let p = n.part(2); p.swap(0, 1) }
	println("${n.items}")
	let a = Arena.new()
	let r = a.alloc(Node[items: [5, 6, 7], name: "r"])
	fill(&r.items[1..], 0)
	println("${r.items} ${r.name}")
	{ let e = &xs[5..]; println("${e.len()} ${e.is_empty()}") }
	let words = ["a", "b", "c"]
	{ let w = &words[1..]; w[0].push("!"); w.swap(0, 1); println("${w[..]}") }
	println("$words")
	for(&x in xs): { let k = &x; *k += 1 }
	println("$xs")
}
`, `3 [3, 5] [20] 1
[20, 7, 5]
[1, 20, 7, 5, 5]
[9, 9, 7, 5, 5] 10 3
[9, 9, 7, 5, 5]
[5, 7, 9, 9, 5]
[5, 70, 80, 9, 5]
[4, 5, 70, 80]
[2, 1, 3]
[5, 0, 0] r
0 true
[c, b!]
[a, c, b!]
[6, 71, 81, 10, 6]`)
}

func TestLoopsOverPartOfAList(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "taken_slice_loops", `define P struct [n: int, name: string]
bind main = fn(): {
	let xs = [1, 2, 3, 4]
	for(&x in &xs[1..3]): x += 1
	xs.push(9)
	println("$xs")
	for(i, &x in &xs[..=1]): x = i * 10
	let ys = for(&x in &xs[2..]): { x += 1; x * 2 }
	xs.push(1)
	println("$xs $ys")
	let p = &xs[1..]
	for(&x in &p[1..]): x += 100
	for(x in &p[..2]): println(x)
	let ps = [P[n: 1, name: "a".copy()], P[n: 2, name: "b".copy()]]
	for(_ in 1..3): for(&q in &ps[1..]): q.name.push("!")
	for(q in ps): println("${q.n}${q.name}")
	let grid = [[1, 2], [3, 4, 5]]
	for(&row in &grid[..]): for(&x in &row[1..]): x = 0
	println("$grid")
}
`, `[1, 3, 4, 4, 9]
[0, 10, 5, 5, 10, 1] [10, 10, 20]
10
105
1a
2b!!
[[1, 0], [3, 0, 0]]`)
}

// Every width goes both ways round, at any position.
func TestNumbersInBytes(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "bytes_numbers", `bind check[N] = fn(v: N, le: [u8]) void: {
	let bytes: [u8] = for(_ in 0..12): u8(0xAA)
	let n = le.len()
	{
		let out = &bytes[..]
		out.write_le(1, v)
		assert(out.read_le[N](1) == v)
	}
	for(i in 0..n): assert(bytes[i + 1] == le[i])
	assert(bytes[0] == u8(0xAA) and bytes[n + 1] == u8(0xAA))
	assert(bytes.read_le[N](1) == v)
	(&bytes[..]).write_be(12 - n, v)
	for(i in 0..n): assert(bytes[11 - i] == le[i])
	assert(bytes.read_be[N](12 - n) == v and bytes[..].read_be[N](12 - n) == v)
	assert(le.read_le[N](0) == v)
	print("$v ")
}

bind main = fn(): {
	check(i8(-2), [u8(0xfe)])
	check(u8(0x80), [u8(0x80)])
	check(i16(-2), [u8(0xfe), u8(0xff)])
	check(u16(0x0102), [u8(2), u8(1)])
	check(i32(-3), [u8(0xfd), u8(0xff), u8(0xff), u8(0xff)])
	check(u32(0x01020304), [u8(4), u8(3), u8(2), u8(1)])
	check(-4, [u8(0xfc), u8(0xff), u8(0xff), u8(0xff), u8(0xff), u8(0xff), u8(0xff), u8(0xff)])
	check(u64(0x0102030405060708), [u8(8), u8(7), u8(6), u8(5), u8(4), u8(3), u8(2), u8(1)])
	check(f32(1.5), [u8(0), u8(0), u8(0xc0), u8(0x3f)])
	check(-2.0, [u8(0), u8(0), u8(0), u8(0), u8(0), u8(0), u8(0), u8(0xc0)])
	println("done")
}
`, "-2 128 -2 258 -3 16909060 -4 72623859790382856 1.5 -2 done")
}

func TestTakenSlicePanics(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ body, want string }{
		{"let p = &xs[1..4]; p[0] = u8(1)", "slice 1..4 is out of range for length 3"},
		{"let p = &xs[..=3]; p[0] = u8(1)", "slice 0..=3 is out of range for length 3"},
		{"let p = &xs[2..1]; p[0] = u8(1)", "slice 2..1 is out of range for length 3"},
		{"let p = &xs[2..=0]; p[0] = u8(1)", "slice 2..=0 is out of range for length 3"},
		{"let p = &xs[4..=3]; p[0] = u8(1)", "slice 4..=3 is out of range for length 3"},
		{"let p = &xs[0..=9223372036854775807]; p[0] = u8(1)", "slice 0..=9223372036854775807 is out of range for length 3"},
		{"let p = &xs[-1..]; p[0] = u8(1)", "slice -1..3 is out of range for length 3"},
		{"let p = &xs[1..]; let q = &p[1..3]; q[0] = u8(1)", "slice 1..3 is out of range for length 2"},
		{"(&xs[1..]).copy_from([u8(1)])", "copy_from: 1 elements don't fit in place of 2"},
		{"println(xs.read_le[u32](0))", "cannot read 4 bytes at 0: the length is 3"},
		{"println(xs[1..].read_be[u16](1))", "cannot read 2 bytes at 1: the length is 2"},
		{"println(xs.read_be[u8](-1))", "cannot read 1 bytes at -1"},
		{"println(xs.read_be[u16](9223372036854775807))", "cannot read 2 bytes at 9223372036854775807"},
		{"(&xs[1..]).write_le(1, u16(1))", "cannot write 2 bytes at 1: the length is 2"},
	} {
		runSync(t, "bind main = fn(): { let xs = [u8(1), u8(2), u8(3)]; "+c.body+" }\n", 1, func(t *testing.T, _, stderr string) {
			if !strings.Contains(stderr, c.want) || !strings.Contains(stderr, "sync.ll:") {
				t.Errorf("%s: want %q in the program, got:\n%s", c.body, c.want, stderr)
			}
		})
	}
}

// `&xs[a..=b]` takes the same ranges as `xs[a..=b]`, also empty ones.
func TestSliceRefInclusiveRanges(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "slice_ref_inclusive", `bind lens = fn(a: int, b: int) string: {
	let xs = [1, 2, 3]
	let copied = xs[a..=b].len()
	let part = &xs[a..=b]
	"$copied ${part.len()}"
}
bind main = fn(): println([lens(0, 2), lens(1, 0), lens(0, -1), lens(3, 2)])
`, "[3 3, 0 0, 0 0, 0 0]")
}
