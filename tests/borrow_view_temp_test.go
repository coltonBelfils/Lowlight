package tests

import "testing"

// LOW-49: read-only borrows that stage a fresh rvalue in a view slot (`_ll_ifcb` for an
// interface passed to an interface parameter, `_ll_arrview` for `[N: T]` passed to `[T]` or
// `Array[T]`) must free it at the end of the statement; a borrowed variable must not be freed.
func TestBorrowAsViewTempLeak(t *testing.T) {
	t.Parallel()
	const src = `
define Named struct [name: string]
bind Named.to_string = fn(self) string: self.name.copy()

bind make_p = fn(s: string) Printable: Named[name: s.copy()]
bind show = fn(p: Printable): println(p.to_string())

bind make_arr = fn() [3: string]: [3: "a" + "1", "b" + "2", "c" + "3"]
bind count = fn(xs: [string]) int: xs.len()
bind first = fn(av: Array[string]) string: av.get(0) ?? "none"

bind main = fn(): {
	show(make_p("hello"))
	let keep = make_p("kept")
	show(keep)
	show(keep)
	println("${count(make_arr())}")
	println(first(make_arr()))
	let arr = make_arr()
	println("${count(arr)}")
	println(first(arr))
	println(arr[2])
}
`
	out := runInlineStrict(t, "borrow_view_temp", src, false)
	want := "hello\nkept\nkept\n3\na1\n3\na1\nc3\n"
	if out != want {
		t.Fatalf("got %q, want %q", out, want)
	}
}

// LOW-768: a slice of a temporary's list is a view, so the temporary must outlive the loop over it.
func TestLoopOverSliceOfTemporary(t *testing.T) {
	t.Parallel()
	const src = `
define Item struct [name: string, parts: [string]]
bind Item.drop = fn(&self): { println("drop ${self.name}") }
bind make = fn(n: string) Item: Item[name: n.copy(), parts: ["p" + n, "q" + n, "r" + n]]
bind list = fn(n: string) [string]: ["p" + n, "q" + n]

bind main = fn(): {
	for(p in make("a").parts[1..]): println(p)
	for(p in list("b")[..1]): println(p)
	for(p in make("c").parts[..2]): {
		if(p == "pc"): next <-
		println(p)
		for <-
	}
}
`
	out := runInlineStrict(t, "loop_slice_temp", src, false)
	want := "qa\nra\ndrop a\npb\nqc\ndrop c\n"
	if out != want {
		t.Fatalf("got %q, want %q", out, want)
	}
}
