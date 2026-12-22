package sema_test

import "testing"

func TestMutView(t *testing.T) {
	const decls = `
define Crew struct [n: int]
bind Crew.new = fn() Crew: Crew[n: 0]
bind Crew.spawn = fn(pin &self, task: scoped own cl() + Sendable): task()
bind Crew.drop = fn(&self): {}
bind join = fn(a: scoped cl() + Sendable, b: scoped cl() + Sendable): { a(); b() }
define Item struct [n: int, name: string]
bind inc = fn(n: &int): { n += 1 }
bind eat = fn(v: own MutView[int]) int: v.len()
bind same = fn(v: own MutView[int]) MutView[int]: v
bind double = fn(xs: &[int]): { let l, r = unpack xs.split_at_mut(xs.len() / 2); for(&x in l): x *= 2; for(&x in r): x *= 2 }
bind deep = fn(v: &MutView[int]) void: {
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

		{"source read", split + `println(xs.len()); l[0] = r[0]`, "exclusively lent"},
		{"source changed", split + `xs.push(5); l[0] = r[0]`, "exclusively lent"},
		{"split twice", split + `let a, b = unpack xs.split_at_mut(1); a[0] = b[0] + l[0] + r[0]`, "exclusively lent"},
		{"parent view", split + `let a, b = unpack l.split_at_mut(1); l[0] = a[0] + b[0] + r[0]`, "exclusively lent"},
		{"source during chunks", list + `let it = xs.chunks_mut(2); xs.clear(); let c? = it.next()`, "exclusively lent"},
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
		{"exchange", split + `{ let ys = [1, 2]; let a, b = unpack ys.split_at_mut(1); exchange(&l, &a); println(b.len() + r.len()) }`, "anchor"},
		{"later collection in task", `let crew = Crew.new(); let xs = [1, 2]; let l, r = unpack xs.split_at_mut(1); crew.spawn(cl(): println(eat(own l) + r.len()))`, "destroyed before"},
		{"move element out", `let xs = ["a", "b"]; let l, r = unpack xs.split_at_mut(1); let s = l[0]; println("${s} ${r.len()}")`, "cannot move"},
		{"private fields", split + `l._len = 100; println(r.len())`, "unexported"},
		{"construct", `let v = MutView[int][_data: unsafe null_ptr[int](), _len: 9]; println(v.len())`, "unexported"},
		{"closure elements", `let fs = [cl(): println("a")]; let l, r = unpack fs.split_at_mut(1); println(l.len() + r.len())`, "borrowing type"},
		{"ref elements", `let a = Arena.new(); let rs = [a.alloc(1)]; let it = rs.chunks_mut(1); let c? = it.next()`, "borrowing type"},
	} {
		runPropCase(t, c.name, decls, c.body, c.want)
	}
}
