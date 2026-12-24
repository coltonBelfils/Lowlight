package tests

import (
	"strings"
	"testing"

	"lowlight/internal/driver"
)

// `x[k]` as a place that `must_at` and `must_ref` lead to (§5.7; section 9 of design/references.md).
func TestPlaces(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, src, want string }{
		{"a user type, with a key", `
@derive(Copyable)
define Item struct [n: int, name: string, kids: [int]]
bind Item.add = fn(&self, by: int): { self.n += by }
define Shelf struct [items: [Item], reads: int]
bind Shelf.must_at = fn(self, k: string) scoped Item: {
	for(i, it in self.items): { if(it.name == k): func <- self.items[i] }
	panic("no $k")
}
bind Shelf.must_ref = fn(&self, k: string) scoped Ref[Item]: {
	for(i in 0..self.items.len()): { if(self.items[i].name == k): func <- &self.items[i] }
	panic("no $k")
}
bind bump = fn(n: &int): { n += 100 }
bind main = fn(): {
	let s = Shelf[items: [Item[n: 1, name: "a", kids: []], Item[n: 2, name: "b", kids: [1]]], reads: 0]
	println(s["a"].n)
	s["a"].n = 5
	s["a"].n += s["b"].n
	s["b"].add(s["a"].n)
	s["b"].kids.push(9)
	bump(&s["a"].n)
	for(&k in s["b"].kids): k += 1
	for(k in s["b"].kids): print("$k ")
	println("${s["a"].n} ${s["b"].n} ${s["b"].name.len()}")
	s["b"] = Item[n: 7, name: "c", kids: [3]]
	println(s["c"].kids)
	let x = s["c"].copy()
	println(x.name)
	{
		let r = &s["a"]
		r.n = 1
		r.name.push("a")
	}
	let scoped y = s["aa"]
	println(y.name)
}
`, `1
2 10 107 9 1
[3]
c
aa`},
		{"closures, unpacking and optionals", `
@derive(Copyable)
define Item struct [n: int, name: string, kids: [int]]
bind Item.add = fn(&self, by: int): { self.n += by }
define Shelf struct [items: [Item], n: int]
bind Shelf.must_at = fn(self, k: int) scoped Item: self.items[k]
bind Shelf.must_ref = fn(&self, k: int) scoped Ref[Item]: &self.items[k]
bind Shelf.wipe = fn(&self): { self.items = [] }
bind mk = fn() Shelf: Shelf[items: [Item[n: 1, name: "abcdefghijklmnopqrstuvwxyz0123456789", kids: [1, 2]], Item[n: 2, name: "b", kids: []]], n: 0]
define W struct [shelf: Shelf, other: [int]]
bind wipe = fn(w: Ref[W]): { w.shelf.wipe() }
bind show = fn(s: string, f: cl()): { f(); println(s) }
bind run = fn(f: scoped cl()): f()
bind main = fn(): {
	let a = Arena.new()
	let w = a.alloc(W[shelf: mk(), other: []])
	let c = 1
	let r = a.alloc(W[shelf: mk(), other: []])
	let f = cl(): { r.shelf[0].n = 3 }
	f()
	let s = mk()
	run(cl(): { &s[0].n = 3; (&s[1].kids).push(8) })
	println("${r.shelf[0].n} ${s[0].n} ${s[1].kids}")
	let m = mk()
	let it = m[1].copy()
	m[0] = it
	println(m[0].name)
	m[0].n, m[1].n = unpack +[m[1].n + 5, 11]
	println("${m[0].n} ${m[1].n}")
	match(m[0].n):
		when 7: println("seven")
		default: println("other")
	if(m[0].name == "b"): println("b")
	let o?: ?Shelf = mk()
	if(&o? as q): q[0].n = 77
	o?.wipe()
	println(o?.items.len() ?? 9)
}
`, `3 3 [8]
b
7 11
seven
b
0`},
		{"through references", `
@derive(Copyable)
define Item struct [n: int, name: string, kids: [int]]
bind Item.add = fn(&self, by: int): { self.n += by }
define Shelf struct [items: [Item], n: int]
bind Shelf.must_at = fn(self, k: int) scoped Item: self.items[k]
bind Shelf.must_ref = fn(&self, k: int) scoped Ref[Item]: &self.items[k]
bind Shelf.wipe = fn(&self): { self.items = [] }
bind mk = fn() Shelf: Shelf[items: [Item[n: 1, name: "abcdefghijklmnopqrstuvwxyz0123456789", kids: [1, 2]], Item[n: 2, name: "b", kids: []]], n: 0]
define W struct [shelf: Shelf, other: [int]]
bind wipe = fn(w: Ref[W]): { w.shelf.wipe() }
bind show = fn(s: string, f: cl()): { f(); println(s) }
bind main = fn(): {
	let a = Arena.new()
	let w = a.alloc(W[shelf: mk(), other: []])
	w.shelf[0].n = 5
	w.shelf[0].add(w.shelf[1].n)
	w.shelf[1].kids.push(4)
	for(k in w.shelf[0].kids): w.other.push(k)
	println("${w.shelf[0].n} ${w.shelf[1].kids} ${w.other}")
	let s = &w.shelf
	s[0].n += 1
	println(s[0].n)
	let scoped nm = w.shelf[0].name
	w.other.push(3)
	println(nm)
}
`, `7 [4] [1, 2]
8
abcdefghijklmnopqrstuvwxyz0123456789`},
		{"the right side can change the container", `
@derive(Copyable)
define Item struct [n: int, name: string, kids: [int]]
bind Item.add = fn(&self, by: int): { self.n += by }
define Shelf struct [items: [Item], n: int]
bind Shelf.must_at = fn(self, k: int) scoped Item: self.items[k]
bind Shelf.must_ref = fn(&self, k: int) scoped Ref[Item]: &self.items[k]
bind Shelf.wipe = fn(&self): { self.items = [] }
bind mk = fn() Shelf: Shelf[items: [Item[n: 1, name: "abcdefghijklmnopqrstuvwxyz0123456789", kids: [1, 2]], Item[n: 2, name: "b", kids: []]], n: 0]
define W struct [shelf: Shelf, other: [int]]
bind wipe = fn(w: Ref[W]): { w.shelf.wipe() }
bind show = fn(s: string, f: cl()): { f(); println(s) }
bind main = fn(): {
	let a = Arena.new()
	let w = a.alloc(W[shelf: mk(), other: []])
	let v = w
	w.shelf[0].n = { wipe(v); v.shelf = mk(); 9 }
	println(w.shelf[0].n)
}
`, `9`},
		{"Pool, Map and BTreeMap", `
import "std/pool"
import "std/collections"
define Node struct [name: string, depth: int, kids: [pool.Handle[Node]]]
bind node = fn(n: string) Node: Node[name: n.copy(), depth: 0, kids: []]
bind bump = fn(n: &int): { n += 1 }
bind main = fn(): {
	let p = pool.Pool[Node].new()
	let a = p.alloc(node("a"))
	let b = p.alloc(node("b"))
	p[a].name = "a string long enough to be on the heap for sure"
	p[a].kids.push(b)
	p[b].depth = p[a].depth + 5
	p[b].depth += 1
	bump(&p[b].depth)
	if(p.ref(b) as n): n.name = "bb"
	if(p.at(b) as n): println("${n.name} ${n.depth}")
	for(k in p[a].kids.copy()): p[k].depth += 1
	println("${p[a].name} ${p[b].depth}")
	p[b] = node("new")
	println(p[b].name)
	{
		let r = p.must_ref(a)
		r.depth = 9
		println(r.depth)
	}
	let _ = p.free(b)
	if(p.ref(b) as n): n.name = "never"
	if(p.at(b) as n): println("never ${n.name}")
	println(p.at(b)?.name ?? "gone")
	println(p.at(a)?.depth ?? -1)

	let m = #["x": node("x"), "y": node("y")]
	if(m.ref("x") as n): n.depth = 3
	m.must_ref("y").depth = 4
	println("${m.at("x")?.depth ?? 0} ${m.must_at("y").depth} ${m.at("z")?.depth ?? -1}")
	let t = collections.BTreeMap[int, Node].new()
	for(i in 0..50): t.insert(i, node("t$i"))
	if(t.ref(30) as n): n.depth = 3
	t.must_ref(31).depth = 4
	println("${t.at(30)?.depth ?? 0} ${t.must_at(31).depth} ${t.must_at(12).name}")
	let names = #["k": "v"]
	names["k"] = "w"
	let c = names["k"]
	println(c)
}
`, `bb 7
a string long enough to be on the heap for sure 8
new
9
gone
9
3 4 -1
3 4 t12
w`},
		{"interface values and compile time", `
import "std/pool"
define Box struct [ v: [int], ]
const Box.must_at = fn(self, k: int) scoped int: self.v[k]
const Box.must_ref = fn(&self, k: int) scoped Ref[int]: &self.v[k]
bind first = fn(p: PlaceIndexable[int, int]) int: p[0]
bind set = fn(p: &PlaceIndexable[int, int]): { p[0] = 7; p[0] += 1 }
const calc = fn() int: { let b = Box[v: [1, 2]]; b[1] = 5; b[1] += b[0]; b[1] }
const K = comptime calc()
bind set2 = fn(p: &PlaceIndexable[pool.Handle[int], int], h: pool.Handle[int]): { p[h] += 100 }
bind main = fn(): {
	let b = Box[v: [1]]
	set(&b)
	println(first(b))
	let p = pool.Pool[int].new()
	let h = p.alloc(3)
	p[h] += 9; set2(&p, h); println(p[h])
	println(K)
	let q: PlaceIndexable[int, int] = own b
	q[0] += 1
	println(q[0])
}
`, `8
112
6
9`},
		{"results that aren't kept borrow briefly", `
define P struct [n: int, kids: [int], ok: bool]
define B struct [xs: [P], k: int]
bind B.a = fn(&self) scoped ?Ref[P]: &self.xs[0]
bind B.m = fn(&self) scoped Ref[P]: &self.xs[0]
bind id = fn(p: Ref[P]) Ref[P]: p
bind mk = fn() P: P[n: 2, kids: [], ok: true]
bind B.add = fn(&self) int: { self.xs.push(mk()); self.xs.len() }
bind show = fn(n: int): println(n)
bind main = fn(): {
	let b = B[xs: [mk()], k: 0]
	b.m().n = 5
	let _ = b.add()
	b.m().n += b.xs[0].n
	b.m().kids.push(3)
	let k = b.m().n
	let _ = b.add()
	let kids = b.m().kids.copy()
	let _ = b.add()
	println(b.m().n)
	let _ = b.add()
	show(b.m().n)
	let _ = b.add()
	println("${b.m().n} $k $kids")
	let _ = b.add()
	if(b.m().ok): { let _ = b.add() }
	if(b.m().n > 3 and b.m().ok): { let _ = b.add() }
	while(b.m().n > 7): { let _ = b.add(); b.m().n -= 1 }
	match(b.m().n):
		when 7: { let _ = b.add() }
		default: {}
	for(x in b.m().kids): print(x)
	for(&x in b.m().kids): x += 1
	let _ = b.add()
	id(b.m()).n = 8
	let _ = b.add()
	b.xs[0].n = b.a()?.n ?? 1
	let _ = b.add()
	println("${b.xs.len()} ${b.xs[0].n} ${b.xs[0].kids}")
}
`, `10
10
10 10 [3]
316 8 [4]`},
		{"references to loop variables", `
define P struct [n: int]
define E enum [one: P, two]
define B struct [v?: ?P, xs: [P], e: E]
bind B.at = fn(self, i: int) scoped P: self.xs[i]
bind mk = fn() B: B[v?: P[n: 1], xs: [P[n: 2]], e: E.one(P[n: 3])]
bind main = fn(): { let b = mk(); { if(b.a() as r): r.n += 4 }; if(b.v? as v): println(v.n); println(b.xs.len()) }
bind B.a = fn(&self) scoped ?Ref[P]: { for(i, &x in self.xs): { if(x.n == 2 or i == 7): func <- &x }; none }
`, `1
1`},
		{"references to match bindings", `
define P struct [n: int]
define E enum [one: P, two]
define B struct [e: E]
bind B.a = fn(&self) scoped ?Ref[P]: {
	match(self.e):
		when one(&p): func <- &p
		default: {}
	none
}
bind main = fn(): { let b = B[e: E.one(P[n: 3])]; { if(b.a() as r): r.n += 4 }; match(b.e):
	when one(p): println(p.n)
	default: {}
 }
`, `7`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := strings.TrimSpace(runBothBackends(t, "places", tc.src)); got != tc.want {
				t.Fatalf("got:\n%s\nwant:\n%s", got, tc.want)
			}
		})
	}
}

// Reaching a value that isn't there panics at the line that asked for it.
func TestPlacesMissing(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, stmt, want string }{
		{"freed, changed", `p[a].push(1)`, "Pool.must_ref: handle 0 is out of bounds or stale"},
		{"freed, assigned", `p[a] = [2]`, "Pool.must_ref: handle 0 is out of bounds or stale"},
		{"freed, read", `println(p[a].len())`, "Pool.must_at: handle 0 is out of bounds or stale"},
		{"no key, map", `m.must_ref("b").push(1)`, "Map.must_ref: key not found"},
		{"no key, map, read", `println(m.must_at("b").len())`, "Map.must_at: key not found"},
		{"no key, tree", `t.must_ref(4).push(1)`, "BTreeMap.must_ref: key not found"},
		{"no key, tree, read", `println(t.must_at(4).len())`, "BTreeMap.must_at: key not found"},
	} {
		src := `import "std/pool"
import "std/collections"
bind main = fn(): {
	let p = pool.Pool[[int]].new()
	let a = p.alloc([1])
	let _ = p.free(a)
	let m = #["a": [1]]
	let t = collections.BTreeMap[int, [int]].new()
	t.insert(1, m["a"])
	` + tc.stmt + `
}
`
		for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
			t.Run(tc.name+"/"+string(backend), func(t *testing.T) {
				t.Parallel()
				rc, _, stderr := runPanicking(t, "places_missing", src, backend)
				if want := "places_missing.ll:10:"; rc == 0 || !strings.Contains(stderr, want) || !strings.Contains(stderr, tc.want) {
					t.Fatalf("exit code %d, want a panic at %s with %q, got:\n%s", rc, want, tc.want, stderr)
				}
			})
		}
	}
}
