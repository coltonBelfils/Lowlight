package tests

import (
	"strings"
	"testing"

	"lowlight/internal/driver"
)

// Fields scoped to a sibling (§7.6; section 8.3 of design/references.md): data structures whose nodes refer
// to each other, written without `unsafe`, that can be moved like any other value.
func TestSiblingFields(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, src, want string }{
		{"a stack", `
define _Node[T] struct [
	value: T,
	next?: ?Ref[_Node[T]],
]
define Stack[T] struct [
	arena: Arena,
	head?: scoped(arena) ?Ref[_Node[T]],
]
bind Stack[T].new = fn() Stack[T]: Stack[T][arena: Arena.new(), head?: none]
bind Stack[T].push = fn(&self, value: own T): {
	self.head? = self.arena.alloc(_Node[T][value: own value, next?: self.head?])
}
bind Stack[T].pop = fn(&self): {
	if(self.head? as n): self.head? = n.next?
}
bind Stack[T].top = fn(self) scoped ?Ref[_Node[T]]: self.head?
bind Stack[T].each = fn(self, f: scoped cl(T)): {
	let at? = self.head?
	while(true): {
		let n = at? ?? while <-
		f(n.value)
		at? = n.next?
	}
}
bind make = fn(n: int) Stack[string]: {
	let s = Stack[string].new()
	for(i in 0..n): s.push("item number $i, on the heap")
	s
}
bind show = fn(s: Stack[string]): s.each(cl(x: string): println(x))
bind main = fn(): {
	let s = make(3)
	show(s)
	let t = own s
	t.pop()
	t.push("new".copy())
	if(t.top() as n): n.value.push("er")
	show(t)
	let all = [own t, make(1)]
	all.push(make(2))
	all[1].push("last".copy())
	let first? = all.remove(0)
	first?.pop()
	if(first? as f): show(f)
	for(x in all): show(x)
	all[0] = make(1)
	show(all[0])
}
`, `item number 2, on the heap
item number 1, on the heap
item number 0, on the heap
newer
item number 1, on the heap
item number 0, on the heap
item number 1, on the heap
item number 0, on the heap
last
item number 0, on the heap
item number 1, on the heap
item number 0, on the heap
item number 0, on the heap`},
		{"lists and maps of references", `
define Tag struct [name: string, parent?: ?Ref[Tag], kids: [Ref[Tag]]]
define Doc struct [
	title: string,
	arena: Arena,
	root?: scoped(arena) ?Ref[Tag],
	order: scoped(arena) [Ref[Tag]],
	by_name: scoped(arena) #[string: Ref[Tag]],
]
bind Doc.new = fn(title: string) Doc: Doc[title: title.copy(), arena: Arena.new(), root?: none, order: [], by_name: #[]]
bind Doc.add = fn(&self, name: string, under: string): {
	let t = self.arena.alloc(Tag[name: name.copy(), parent?: self.by_name.get(under), kids: []])
	if(t.parent? as p): p.kids.push(t)
	else: { self.root? = t }
	self.order.push(t)
	self.by_name[name.copy()] = t
}
bind print_tag = fn(t: Ref[Tag], depth: int) void: {
	for(_ in 0..depth): print("  ")
	println(t.name)
	for(k in t.kids): print_tag(k, depth + 1)
}
bind main = fn(): {
	let d = Doc.new("page")
	d.add("html", "")
	d.add("head", "html")
	d.add("body", "html")
	d.add("p", "body")
	let e = own d
	e.add("b", "p")
	if(e.root? as r): print_tag(r, 0)
	if(e.order.pop() as t): { if(t.parent? as p): println("${t.name} in ${p.name} in ${e.title}") }
	for(t in e.order): { t.name.push("!") }
	if(e.by_name.get("body") as b): { print_tag(b, 0) }
	e.root?.name.push("!")
	if(e.root? as r): println(r.name)
}
`, `html
  head
  body
    p
      b
b in p in page
body!
  p!
    b
html!!`},
		{"owning pointers", `
import "std/raw"
define _Box[T] struct [n: int, value: T]
@unsafe_guarantee(Pointer)
define Rc[T] struct [_at: raw.Ptr[_Box[T]]]
bind Rc[T].target = fn(self) raw.Ptr[T]: unsafe raw.addr_of((*self._at).value)
bind Rc[T].new = fn(v: own T) Rc[T]: unsafe {
	let p = raw.alloc[_Box[T]](1)
	p.write(_Box[T][n: 1, value: own v])
	Rc[T][_at: p]
}
bind Rc[T].share = fn(self) Rc[T]: unsafe { (*self._at).n += 1; Rc[T][_at: self._at] }
bind Rc[T].drop = fn(&self): unsafe {
	(*self._at).n -= 1
	if((*self._at).n == 0): { let _ = self._at.read(); raw.free(self._at) }
}
define N struct [name: string, next?: ?Ref[N]]
bind N.drop = fn(&self): println("drop ${self.name}")
define G struct [arena: Arena, first?: scoped(arena) ?Ref[N], n: int]
bind G.add = fn(&self, name: string): {
	self.first? = self.arena.alloc(N[name: name.copy(), next?: none])
	self.n += 1
}
bind main = fn(): {
	let g = Rc[G].new(G[arena: Arena.new(), first?: none, n: 0])
	g.add("a")
	{
		let h = g.share()
		h.add("b")
		if(h.first? as x): println(x.name)
	}
	println(g.n)
	let r = Rc[Arena].new(Arena.new())
	let x = r.alloc(N[name: "c", next?: none])
	let y = r.share()
	let z = y.alloc(N[name: "d", next?: none])
	println(x.name + z.name)
}
`, `b
2
cd
drop d
drop c
drop b
drop a`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
				for _, release := range []bool{false, true} {
					if got := strings.TrimSpace(runInlineStrictBackend(t, "sibling", tc.src, release, backend)); got != tc.want {
						t.Fatalf("[%s, release %v] got:\n%s\nwant:\n%s", backend, release, got, tc.want)
					}
				}
			}
		})
	}
}
