package tests

import "testing"

// A plain subject of a `match` is read before what comes after it runs, also if that moves it.
func TestMatchSubjectOrder(t *testing.T) {
	t.Parallel()
	for _, release := range []bool{false, true} {
		name := "match_subject_order"
		if release {
			name += "_release"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if out := runInlineStrict(t, name, matchOrderSrc, release); out != "a\na\na\na\na 1\na\n5\n" {
				t.Fatalf("got:\n%s", out)
			}
		})
	}
}

const matchOrderSrc = `define F enum [ a: int, b: int, ]
define N struct [ ns: [int], fs: [F], ]
bind grow = fn(xs: &[int]) int: { xs[0] = 100; for(i in 0..64): xs.push(i); 1 }
bind grow_ref = fn(r: Ref[N]) int: { grow(&r.ns); r.fs = []; 1 }

bind main = fn(): {
	let xs = [1, 2]
	match(xs[0], grow(&xs)): when 1, 1: println("a") default: println("b")
	let n = 1
	match(n, { n = 2; 1 }): when 1, 1: println("a") default: println("b")
	let ys = [1, 2]
	match(ys[0]): when { grow(&ys); 7 }: println("b") when 1: println("a") default: println("c")
	let a = Arena.new()
	let r = a.alloc(N[ns: [1], fs: [F.a(1)]])
	let q = r
	match(r.ns[0], grow_ref(q)): when 1, 1: println("a") default: println("b")
	r.fs = [F.a(1)]
	match(r.fs[0], grow_ref(q)): when a(x), 1: println("a $x") default: println("b")
	r.fs = [F.a(1)]
	match(r.fs[0], 1): when a(&x), 1: { x = 5; println("a") } default: println("b")
	match(r.fs[0]): when a(x): println(x) default: println("b")
}
`

// What an index does to the list, string or array that it is for happens before that is read: its length and
// its data are loaded afterwards.
func TestIndexChangesItsBase(t *testing.T) {
	t.Parallel()
	for _, release := range []bool{false, true} {
		name := "index_changes_base"
		if release {
			name += "_release"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if out := runInlineStrict(t, name, indexOrderSrc, release); out != indexOrderWant {
				t.Fatalf("got:\n%s\nwant:\n%s", out, indexOrderWant)
			}
		})
	}
}

const indexOrderSrc = `define P struct [ x: int, name: string, ]
define N struct [ xs: [int], ss: [string], ps: [P], name: string, three: [3: int], ]
bind item = fn(i: int) string: "item number $i, long enough to be on the heap"
bind new = fn(a: Arena) scoped(a) Ref[N]: a.alloc(N[xs: [10], ss: [item(0)], ps: [P[x: 1, name: item(0)]], name: "b" + "c", three: [1, 2, 3]])
bind grow = fn(n: Ref[N]) int: { for(i in 1..65): { n.xs.push(i); n.ss.push(item(i)); n.ps.push(P[x: i, name: item(i)]) }; 0 }
bind grow_list = fn(xs: &[int]) int: { for(i in 0..64): xs.push(i); 0 }
bind rename = fn(n: Ref[N]) int: { n.name = "xyz" + item(1); 0 }
bind five = fn(x: &int): { x = 5 }
bind get = fn(n: Ref[N]) Ref[N]: { println("base"); n }
bind at = fn(i: int) int: { println("index"); i }
bind val = fn(i: int) int: { println("value"); i }

bind through_a_reference = fn(): {
	let a = Arena.new()
	{ let n = new(a); let m = n; m.xs[grow(n)] = 999; println(m.xs[0]) }
	{ let n = new(a); let m = n; m.xs[grow(n)] += 1; println(m.xs[0]) }
	{ let n = new(a); let m = n; println(m.xs[grow(n)]) }
	{ let n = new(a); let m = n; m.ss[grow(n)] = "new" + " value"; println(m.ss[0]) }
	{ let n = new(a); let m = n; m.ss[grow(n)] += " more"; println(m.ss[0]) }
	{ let n = new(a); let m = n; println(m.ss[grow(n)]) }
	{ let n = new(a); let m = n; m.ps[grow(n)].x = 7; m.ps[grow(n)].name = "z" + "y"; println("${m.ps[0].x} ${m.ps[0].name}") }
	{ let n = new(a); let m = n; five(&m.xs[grow(n)]); println(m.xs[0]) }
	{ let n = new(a); let m = n; println(m.name[rename(n)]) }
	{ let n = new(a); let m = n; m.three[grow(n)] = 9; println(m.three[grow(n)]) }
}

bind of_a_variable = fn(): {
	{ let xs = [1]; xs[grow_list(&xs)] = 5; println(xs[0]) }
	{ let xs = [1]; xs[grow_list(&xs)] += 5; println(xs[0]) }
	{ let xs = [1]; println(xs[grow_list(&xs)]) }
	{ let xs = [1]; xs[xs.len() - 1] = 3; xs[xs[0] - 3] += 1; println(xs[0]) }
}

bind in_order = fn(): {
	let a = Arena.new()
	let n = new(a)
	println(get(n).xs[at(0)])
	get(n).xs[at(0)] = val(3)
	get(n).xs[at(0)] += val(4)
	five(&get(n).xs[at(0)])
	println(n.xs[0])
}

bind main = fn(): { through_a_reference(); of_a_variable(); in_order() }
`

const indexOrderWant = `999
11
10
new value
item number 0, long enough to be on the heap more
item number 0, long enough to be on the heap
7 zy
5
120
9
5
6
1
4
base
index
10
value
base
index
value
base
index
base
index
5
`
