package sema_test

import "testing"

func TestSliceRef(t *testing.T) {
	const decls = `
define Crew struct [n: int]
bind Crew.new = fn() Crew: Crew[n: 0]
bind Crew.spawn = fn(self, task: scoped own cl() + Sendable): task()
bind Crew.drop = fn(&self): {}
bind join = fn(a: scoped cl() + Sendable, b: scoped cl() + Sendable): { a(); b() }
define Item struct [n: int, name: string]
bind inc = fn(n: &int): { n += 1 }
bind eat = fn(v: own SliceRef[int]) int: v.len()
bind same = fn(v: own SliceRef[int]) SliceRef[int]: v
bind double = fn(xs: &[int]): { let l, r = unpack xs.split_at_mut(xs.len() / 2); for(&x in l): x *= 2; for(&x in r): x *= 2 }
bind deep = fn(v: &SliceRef[int]) void: {
	if(v.len() < 2): func <-
	let mid = v.len() / 2
	let l, r = unpack v.split_at_mut(mid)
	join(cl(): deep(&l), cl(): deep(&r))
}
bind exchange[T] = fn(a: &T, b: &T): {}
`
	const list = "let xs = [1, 2, 3, 4]; "
	const split = list + "let l, r = unpack xs.split_at_mut(2); "
	for _, c := range []struct{ name, body, want string }{
		{"elements", split + `l[0] = 5; l[1] += r[0]; inc(&r[1]); println(l[0] + r.len())`, ""},
		{"loops", split + `for(&x in l): x += 1; for(i, &x in r): x += i; for(x in l): println(x)`, ""},
		{"fields", `let xs = [Item[n: 1, name: "a"]]; let l, r = unpack xs.split_at_mut(1); l[0].n += 1; l[0].name = "b"; println("${l[0].name} ${r.len()}")`, ""},
		{"array", `let xs = [4: 1, 2, 3, 4]; let l, r = unpack xs.split_at_mut(2); l[0] = r[0]`, ""},
		{"usable afterwards", list + `{ let l, r = unpack xs.split_at_mut(2); l[0] = r[0] }; xs.push(5)`, ""},
		{"split again", split + `let a, b = unpack l.split_at_mut(1); a[0] = b[0]; r[0] = 1`, ""},
		{"functions", list + `double(&xs); let l, r = unpack xs.split_at_mut(2); deep(&l); deep(&r)`, ""},
		{"tasks", split + `join(cl(): { &l[0] += 1 }, cl(): { &r[0] += 1 })`, ""},
		{"chunks", list + `let it = xs.chunks_mut(2); while(true): { let c = it.next() ?? while <-; c[0] = 1 }`, ""},
		{"chunk tasks", list + `let crew = Crew.new(); let it = xs.chunks_mut(2); while(true): { let c = it.next() ?? while <-; crew.spawn(cl(): println((own c).len())) }`, ""},
		{"split tasks", split + `let crew = Crew.new(); crew.spawn(cl(): { &l[0] += 1 }); crew.spawn(cl(): (&r).swap(0, 1))`, ""},
		{"optional iterator value", list + `let it = xs.chunks_mut(3); if(it.next() as c): println(c.len())`, ""},

		{"source read", split + `println(xs.len()); l[0] = r[0]`, "exclusively borrowed"},
		{"source changed", split + `xs.push(5); l[0] = r[0]`, "exclusively borrowed"},
		{"split twice", split + `let a, b = unpack xs.split_at_mut(1); a[0] = b[0] + l[0] + r[0]`, "exclusively borrowed"},
		{"parent view", split + `let a, b = unpack l.split_at_mut(1); l[0] = a[0] + b[0] + r[0]`, "exclusively borrowed"},
		{"source during chunks", list + `let it = xs.chunks_mut(2); xs.clear(); let c? = it.next()`, "exclusively borrowed"},
		{"used after move", split + `let a = l; l[0] = a[0] + r[0]`, "moved"},
		{"copy", split + `let a = l.copy(); a[0] = r[0]`, "copy"},
		{"copy iterator", list + `let it = xs.chunks_mut(2); let b = it.copy()`, "copy"},
		{"same view in two tasks", split + `join(cl(): { &l[0] += r.len() }, cl(): { &l[0] += 1 })`, `"l"`},
		{"read-only view", list + `bind l, r = unpack xs.split_at_mut(2); l[0] = r[0]`, "immutable"},
		{"read-only list", `bind xs = [1, 2]; let l, r = unpack xs.split_at_mut(1); l[0] = r[0]`, "immutable"},
		{"temporary", `let l, r = unpack [1, 2].split_at_mut(1); l[0] = r[0]`, "cannot"},
		{"escape", `let keep = { let xs = [1, 2]; let l, r = unpack xs.split_at_mut(1); println(r.len()); own l }; keep[0] = 1`, "cannot escape"},
		{"escape through call", `let keep = { let xs = [1, 2]; let l, r = unpack xs.split_at_mut(1); println(r.len()); same(own l) }; keep[0] = 1`, "cannot escape"},
		{"chunk escape", `let keep? = { let xs = [1, 2]; let it = xs.chunks_mut(1); it.next() }; println(keep? == none)`, "cannot escape"},
		{"exchange", split + `{ let ys = [1, 2]; let a, b = unpack ys.split_at_mut(1); exchange(&l, &a); println(b.len() + r.len()) }`, "this value is scoped to \"ys\""},
		{"later collection in task", `let crew = Crew.new(); let xs = [1, 2]; let l, r = unpack xs.split_at_mut(1); crew.spawn(cl(): println(eat(own l) + r.len()))`, "destroyed before"},
		{"move element out", `let xs = ["a", "b"]; let l, r = unpack xs.split_at_mut(1); let s = l[0]; println("${s} ${r.len()}")`, "cannot move"},
		{"private fields", split + `l._len = 100; println(r.len())`, "unexported"},
		{"construct", `let v = SliceRef[int][_data: unsafe raw.null[int](), _len: 9]; println(v.len())`, "unexported"},
		{"closure elements", `let fs = [cl(): println("a")]; let l, r = unpack fs.split_at_mut(1); println(l.len() + r.len())`, "borrowing type"},
		{"ref elements", `let a = Arena.new(); let rs = [a.alloc(1)]; let it = rs.chunks_mut(1); let c? = it.next()`, "borrowing type"},
	} {
		runPropCase(t, c.name, decls, c.body, c.want)
	}
}

// `&xs[a..b]` is a `SliceRef` (§7.6).
func TestTakenSlices(t *testing.T) {
	const decls = `
import "std/channel"
define Pos struct [ x: int, label: string ]
define Node struct [ items: [int], name: string, up?: ?Ref[Node] ]
define Hold scoped struct [ part: SliceRef[int] ]
bind Node.part = fn(&self, n: int) scoped SliceRef[int]: &self.items[..n]
bind fill = fn(v: &SliceRef[int], n: int): for(&x in v): x = n
bind sum = fn(v: SliceRef[int]) int: { let t = 0; for(x in v): t += x; t }
bind take = fn(v: own SliceRef[int]) int: v.len()
bind grow = fn(v: &[int]): v.push(1)
bind read = fn(v: [int]) int: v.len()
bind put = fn(h: &Hold, part: own SliceRef[int]): { h.part = own part }
bind both = fn(a: &SliceRef[int], b: [int]): a.copy_from(b)
bind after = fn(b: [int], a: &SliceRef[int]): a.copy_from(b)
bind grow_by = fn(xs: &[int]) int: { xs.push(1); 1 }
`
	const xs = `let xs = [1, 2, 3, 4]; `
	const busy = "until the end of the block"
	for _, c := range []struct{ name, body, want string }{
		{"part", xs + `{ let p = &xs[1..3]; p[0] = 9; p.swap(0, 1); println("${p[..1]} ${p.len()}") }; println("$xs")`, ""},
		{"open ends", xs + `{ let p = &xs[..]; p[0] = 9 }; { let p = &xs[1..]; p[0] = 9 }; { let p = &xs[..=2]; p[0] = 9 }`, ""},
		{"array", `let xs: [3: int] = [1, 2, 3]; let p = &xs[1..]; p[0] = 9`, ""},
		{"smaller part", xs + `let p = &xs[..]; { let q = &p[1..]; q[0] = 9 }; p[0] = 8`, ""},
		{"captured", xs + `local(cl(): { let p = &xs[1..]; p[0] = 9 }); println("$xs")`, ""},
		{"behind a reference", `let a = Arena.new(); let n = a.alloc(Node[items: [1, 2], name: "n", up?: none]); fill(&n.items[1..], 3); println("${n.items}")`, ""},
		{"from a method", `let n = Node[items: [1, 2], name: "n", up?: none]; { let p = n.part(1); p[0] = 9 }; println("${n.items}")`, ""},

		{"list used", xs + `let p = &xs[1..]; println(xs.len()); p[0] = 9`, `cannot use "xs" here: it is borrowed by "p" ` + busy},
		{"list grows", xs + `let p = &xs[1..]; xs.push(5); p[0] = 9`, "cannot call `&self` method `push` on \"xs\" here: it is borrowed by \"p\""},
		{"two parts", xs + `let p = &xs[..1]; let q = &xs[1..]; p[0] = q[0]`, `cannot take a reference to "xs" here`},
		{"part used", xs + `let p = &xs[..]; let q = &p[1..]; println(p.len()); q[0] = 1`, `cannot use "p" here: it is borrowed by "q"`},
		{"leaves the block", `let p = { let xs = [1]; &xs[..] }; p[0] = 1`, "cannot escape"},
		{"copied", xs + `let p = &xs[..]; let q = p.copy(); println(q.len())`, "does not implement `Copyable`"},
		{"read-only list", `bind xs = [1]; let p = &xs[..]; p[0] = 1`, "cannot take a reference to deeply immutable"},
		{"temporary", `let p = &[1, 2][1..]; p[0] = 1`, "cannot take a reference to temporary"},
		{"string", `let s = "abc"; let p = &s[1..]; println(p.len())`, "cannot take a reference to part of a string"},
		{"not a list", `let m = #["a": 1]; let p = &m[1..]; println(p.len())`, "cannot slice value of type"},
		{"bad bound", xs + `let p = &xs[0.."a"]; p[0] = 1`, "slice end expects `int`"},
		{"reference elements", `let a = Arena.new(); let rs = [a.alloc(1)]; let p = &rs[..]; println(p.len())`, "borrowing type"},
		{"field through another reference", `let a = Arena.new(); let n = a.alloc(Node[items: [1, 2], name: "n", up?: none]); let m = n; let p = &n.items[..]; println(m.items.len()); p[0] = 1`,
			"has `Node.items` to itself"},
		{"copies strings", `let xs = ["a"]; let p = &xs[..]; p.copy_from(["b"])`, "`copy_from` only copies plain elements"},

		// What can't keep the reference borrows the list for the call only.
		{"for a call", xs + `fill(&xs[..2], 1); fill(&xs[1..], 2); xs.push(5); println(sum(&xs[1..]) + take(&xs[..]))`, ""},
		{"for a method call", xs + `(&xs[1..3]).swap(0, 1); (&xs[1..3]).copy_from([1, 2]); xs.push(5)`, ""},
		{"for a call, list after", xs + `both(&xs[..], xs)`, `cannot use "xs" here`},
		{"for a call, list before", xs + `after(xs, &xs[..])`, `cannot take a reference to "xs" while it is borrowed`},
		{"for a call, two parts", xs + `both(&xs[..1], [grow_by(&xs)])`, `cannot mutably borrow "xs" here`},
		{"kept by the call", xs + `let ys = [1]; let h = Hold[part: &ys[..]]; put(&h, &xs[..]); xs.push(5); println(h.part.len())`, busy},
		{"for a growing list", xs + `grow(&xs[..])`, "argument 1 expects `&[int]`, but this is a `SliceRef[int]`"},
		{"for a list", xs + `println(read(&xs[..]))`, "unexpected `&` on read-only parameter"},
		{"not marked", xs + `fill(xs[..], 1)`, "requires `&` at the call site"},

		// A loop over a part borrows the list for the loop only.
		{"in a loop", xs + `for(&x in &xs[1..3]): x += 1; xs.push(5); while(i, &x in &xs[..]): x = i; let ys = for(&x in &xs[1..]): { x += 1; x }; xs.push(ys.len())`, ""},
		{"in nested loops", `let rows = [[1, 2], [3, 4]]; for(_ in 0..2): for(&row in &rows[..]): for(&x in &row[1..]): x += 1; rows.push([])`, ""},
		{"loop over a smaller part", xs + `let p = &xs[..]; for(&x in &p[1..]): x = 1; p[0] = 1; for(x in p[1..]): println(x)`, ""},
		{"loop behind a reference", `let n = Node[items: [1], name: "n", up?: none]; let r = &n; for(&x in &r.items[..]): x = 1; r.items.push(3)`, ""},
		{"list grows in the loop", xs + `for(&x in &xs[1..]): { x = 1; xs.push(1) }`, "cannot call `&self` method `push` on \"xs\" here: it is borrowed by a reference until the end of the loop"},
		{"list used in the loop", xs + `for(&x in &xs[1..]): x = xs[0]`, `cannot use "xs" here: it is borrowed by a reference until the end of the loop`},
		{"other reference in the loop", `let a = Arena.new(); let n = a.alloc(Node[items: [1, 2], name: "n", up?: none]); let m = n; for(&x in &n.items[1..]): m.items.push(x)`,
			"has `Node.items` to itself"},
		{"element leaves the loop", xs + `let rs: [Ref[int]] = []; for(&x in &xs[1..]): rs.push(&x); xs.push(1); println(*rs[0])`, "cannot escape"},
		{"loop over a read-only part", xs + `for(&x in xs[1..]): x = 1`, "cannot mutably iterate over a slice, which is read-only"},
		{"change of a read-only part", xs + `xs[1..][0] = 1`, "cannot mutate a slice, which is read-only"},
	} {
		runPropCase(t, c.name, decls, c.body, c.want)
	}
}

// `f(&place)` for a `Ref[T]` parameter borrows the place for the call only if f can't keep the reference.
func TestTakenRefsForACall(t *testing.T) {
	const decls = `
import "std/sync"
define Pos struct [ x: int, label: string ]
define Node struct [ name: string, up?: ?Ref[Node] ]
define Slot struct [ v?: ?Ref[Pos] ]
define Keeper interface [ keep: fn(&self, r: Ref[Pos]) ]
bind bump = fn(r: Ref[Pos], n: int) int: { r.x += n; r.x }
bind Slot.keep = fn(&self, r: Ref[Pos]): { self.v? = r }
bind Pos.meet = fn(&self, r: Ref[Pos]): { self.x += r.x }
bind tie = fn(r: Ref[Node]): { r.up? = r }
bind same = fn(r: Ref[Pos]) Ref[Pos]: r
bind reader = fn(r: Ref[Pos]) cl() int: cl() int: r.x
bind hand = fn(r: Ref[Pos], f: scoped cl(r: Ref[Pos])): f(r)
bind keep_in = fn(s: Ref[Slot], r: Ref[Pos]): { s.v? = r }
bind any_keep = fn(k: &Keeper, r: Ref[Pos]): k.keep(r)
bind lock_in = fn(m: sync.Mutex[[Ref[Pos]]], r: Ref[Pos]): lock(&v in m): v.push(r)
`
	const p = `let p = Pos[x: 1, label: "p"]; `
	const kept = `borrowed by a reference until the end of the block`
	for _, c := range []struct{ name, body, want string }{
		{"no place to keep it", p + `println(bump(&p, 1) + bump(&p, 2) + p.x); p.x = 3; let q = own p; println(q.x)`, ""},
		{"receiver", p + `let q = Pos[x: 2, label: "q"]; p.meet(&q); q.x = p.x`, ""},
		{"in a loop", p + `for(i in 0..3): { let _ = bump(&p, i); p.x += 1 }`, ""},
		{"behind itself", `let n = Node[name: "n", up?: none]; tie(&n); let m = own n; println(m.name)`, kept},
		{"in the result", p + `let r = same(&p); println(p.x + r.x)`, kept},
		{"in a closure", p + `let r = reader(&p); p.x = 2; println(r())`, kept},
		{"by a closure", p + `let last?: ?Ref[Pos] = none; hand(&p, cl(r: Ref[Pos]): { &last? = r }); println(p.x)`, kept},
		{"in the receiver", p + `let s = Slot[v?: none]; s.keep(&p); p.x = 2; println(s.v?.x ?? 0)`, kept},
		{"behind another", p + `let s = Slot[v?: none]; let q = &s; keep_in(q, &p); p.x = 2; println(q.v?.x ?? 0)`, kept},
		{"in an interface", p + `let s = Slot[v?: none]; any_keep(&s, &p); println(s.v?.x ?? 0)`, "and may store it"},
		{"in a mutex", p + `let m = sync.Mutex[[Ref[Pos]]].new([]); lock_in(m, &p); p.x = 2`, "and may store it"},
	} {
		runPropCase(t, c.name, decls, c.body, c.want)
	}
}

// Built-in types have private methods as well (LOW-780).
func TestPrivateMethodsOfBuiltInTypes(t *testing.T) {
	for _, call := range []string{`[1]._slice_view(0, 1)`, `xs._slice_ref(0, none, false)`, `xs._data_mut()`, `"a"._nul_terminated()`} {
		runPropCase(t, call, "", `let xs = [1]; let _ = `+call+`; println(xs.len())`, "cannot call unexported method")
	}
}

func TestNumbersInBytes(t *testing.T) {
	const xs = `let xs = [u8(1), u8(2)]; `
	for _, c := range []struct{ name, body, want string }{
		{"read", xs + `println(xs.read_le[u16](0)); println(xs[1..].read_be[i8](0)); let p = &xs[..]; println(p.read_le[u16](0))`, ""},
		{"write", xs + `(&xs[..]).write_be(0, u16(1)); { let p = &xs[..]; p.write_le(0, i8(1)) }; println(xs[0])`, ""},
		{"bool", xs + `println(xs.read_le[bool](0))`, "can only read integers and floats from bytes, not `bool`"},
		{"char", xs + `println(xs.read_be[char](0))`, "not `char`"},
		{"string", xs + `println(xs.read_be[string](0))`, "not `string`"},
		{"enum", xs + `println(xs.read_be[Shape](0))`, "not `Shape`"},
		{"write bool", xs + `(&xs[..]).write_le(0, true)`, "can only write integers and floats to bytes, not `bool`"},
		{"write reference", xs + `let a = Arena.new(); (&xs[..]).write_le(0, a.alloc(1))`, "can only write integers and floats to bytes"},
		{"not bytes", `println([1, 2].read_le[int](0))`, "can only read numbers from bytes (`u8`), not from `int` elements"},
		{"list", xs + `xs.write_le(0, u8(1))`, "has no method \"write_le\""},
		{"no type", xs + `println(xs.read_le(0))`, "write `.read_le[N](...)` with types in the brackets"},
	} {
		runPropCase(t, c.name, "", c.body, c.want)
	}
}
