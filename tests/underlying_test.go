package tests

import "testing"

// `x.underlying()` is x under another type: reading it takes nothing from x.
func TestUnderlyingIsPartOfItsValue(t *testing.T) {
	t.Parallel()
	comptimeAgrees(t, "underlying", `define Names [string]
define Title string
define Maybe ?[int]
define Book struct [names: Names, title: Title]
const names = fn() Names: Names(["a", "b${1}"])
const book = fn() Book: Book[names: names(), title: Title("t${2}")]
const len = fn(xs: [string]) int: xs.len()
const inner = fn(n: Names) scoped(n) [string]: n.underlying()
const Book.list = fn(self) scoped [string]: self.names.underlying()
`, []comptimeCase{
		{`{ let n = names(); "${n.underlying().len()} ${len(n.underlying())} ${n.underlying()[1]} ${n.underlying()}" }`, "2 2 b1 [a, b1]"},
		{`{ let n = names(); n.underlying(); "${n.underlying()}" }`, "[a, b1]"},
		{`{ let n = names(); let l = n.underlying().copy(); l.push("c"); "$l ${n.underlying()}" }`, "[a, b1, c] [a, b1]"},
		{`{ let n = names(); let s = ""; for(x in n.underlying()): s += x; for(x in n.underlying()): s += x; s }`, "ab1ab1"},
		{`{ let n = names(); let l = own n.underlying(); l.push("c"); "$l" }`, "[a, b1, c]"},
		{`{ let b = book(); "${b.title.underlying().len()} ${b.names.underlying()[0]} ${b.title.underlying()}" }`, "2 a t2"},
		{`"${names().underlying().len()} ${len(names().underlying())} ${book().title.underlying()}"`, "2 2 t2"},
		{`{ let s = ""; for(x in names().underlying()): s += x; for(x in book().names.underlying()): s += x; s }`, "ab1ab1"},
		{`{ let l = names().underlying(); l.push("c"); "$l" }`, "[a, b1, c]"},
		{`{ let n = names(); "${inner(n)[1]} ${inner(n).len()} ${n.underlying()}" }`, "b1 2 [a, b1]"},
		{`{ let b = book(); { let scoped l = b.list(); l.len() }; "${b.list()}" }`, "[a, b1]"},
		{`{ let l?: ?[int] = [1, 2]; let m = Maybe(own l?); let n = if(m.underlying() as l): l.len() else: 0; "$n ${m.underlying() == none}" }`, "2 false"},
		{`{ let o?: ?Names = names(); let l? = o?.underlying(); "${if(l?): l.len() else: 0} ${if(o?): o.underlying().len() else: 0}" }`, "2 2"},
	})
}

// A loop, match or `if ... as` over a part of a temporary leaves the part to the temporary.
func TestPartsOfTemporaries(t *testing.T) {
	t.Parallel()
	got := runInlineStrict(t, "parts_of_temporaries", `define H struct [xs: [string], o?: ?string]
define E enum [one: [string], none_]
bind mkh = fn() H: H[xs: ["a", "b${1}"], o?: "o${2}"]
bind mke = fn() E: E.one(["c${3}"])
bind mkt = fn() +[[string], int]: +[["d${4}"], 1]
bind show[T, V, U] = fn(h: scoped cl() T, e: scoped cl() V, t: scoped cl() U): {
	comptime for(f in comp.fields_of[T]()): comptime if(f.name == "xs"): {
		for(x in h().field(f)): println(x)
		println(h().field(f).len())
		match(h().field(f)):
			default: println("m")
	}
	comptime for(f in comp.fields_of[T]()): comptime if(f.name == "o?"): {
		if(h().field(f) as x): println(x)
	}
	comptime for(v in comp.variants_of[V]()): comptime if(v.name == "one"): {
		for(x in e().payload(v)): println(x)
	}
	comptime for(x in comp.elems_of[U]()): comptime if(x.index == 0): {
		for(y in t().elem(x)): println(y)
	}
}
bind main = fn(): show(cl() H: mkh(), cl() E: mke(), cl() +[[string], int]: mkt())
`, false)
	if want := "a\nb1\n2\nm\no2\nc3\nd4\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// So does one that says `own`: nothing in the header takes the part.
func TestOwnPartsOfTemporaries(t *testing.T) {
	t.Parallel()
	got := runInlineStrict(t, "own_parts_of_temporaries", `define D struct [n: int, s: string]
bind D.drop = fn(&self): println("drop${self.n}")
bind mk = fn(n: int) D: D[n: n, s: "s${n}"]
define L struct [xs: [D], o?: ?D, d: D]
bind mkl = fn() L: L[xs: [mk(1), mk(2)], o?: mk(3), d: mk(4)]
bind main = fn(): {
	for(x in own mkl().xs): println(x.s)
	println("--")
	if(own mkl().o? as x): println(x.s)
	println("--")
}
`, false)
	if want := "s1\ns2\ndrop4\ndrop3\ndrop2\ndrop1\n--\ns3\ndrop4\ndrop3\ndrop2\ndrop1\n--\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
