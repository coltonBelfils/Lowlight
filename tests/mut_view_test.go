package tests

import (
	"strings"
	"testing"
)

func TestMutView(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "mut_view", `import "std/sort"
define Item struct [n: int, name: string]
bind Item.rename = fn(&self, to: string): { self.name = to.copy() }
define Box struct [items: [Item], grid: [3: int]]
const WORDS = ["c", "b", "a"]

bind fill = fn(v: &MutView[int], n: int) void: {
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

// Two threads change the two halves of one list.
func TestMutViewThreads(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "mut_view_threads", syncExterns+`
bind work = extern fn(arg: raw.Ptr[u8]): {
	let v = unsafe arg.cast[MutView[int]]()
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

func TestMutViewPanics(t *testing.T) {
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
