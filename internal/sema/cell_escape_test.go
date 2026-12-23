package sema_test

import (
	"strings"
	"testing"
)

const cellEscapePrelude = `import "std/raw"
import "std/sync"
define Cell[T] struct [c: raw.Cell[T]]
bind Cell[T].new = fn(v: own T) Cell[T]: Cell[T][c: raw.Cell[T].new(own v)]
bind Cell[T].put = fn(self, v: own T): unsafe { *self.c.get() = own v }
define Handle[T] struct [p: raw.Ptr[Cell[T]]]
bind Handle[T].new = fn() Handle[T]: Handle[T][p: unsafe raw.null[Cell[T]]()]
bind Handle[T].put = fn(self, v: own T): unsafe { (*self.p).put(own v) }
bind put_in = fn(c: Cell[[SliceRef[int]]], v: own SliceRef[int]): c.put([own v])
bind later = fn(f: own cl() + Sendable): {}
bind now = fn(f: scoped own cl() + Sendable): f()
define Jobs struct [list: [cl() + Sendable]]
bind Jobs.add = fn(&self, f: own cl() + Sendable): self.list.push(own f)
bind Jobs.start = fn(&self): { if(self.list.pop() as f): later(f.copy()) }
bind relay = fn(f: own cl() + Sendable): later(own f)
bind relay_wrapped = fn(f: own cl() + Sendable, n: int): later(cl(): { if(n > 0): f() })
bind look[T] = fn(v: T): {}
bind gen[T: Sendable] = fn(v: own T): later(cl(): look(v))
`

// A closure may run again, so it keeps what it captured.
func TestClosureKeepsCaptures(t *testing.T) {
	for _, body := range []string{`let a = own xs; println(a.len())`, `eat(own xs)`, `let f = cl(): own xs; let _ = f`, `let a = own p.a; println(a.len())`} {
		runPropCase(t, body, `
define Pair struct [a: [int], b: [int]]
bind eat = fn(x: own [int]): {}
bind hold = fn(f: own cl()): {}
`, `let xs = [1]; let p = Pair[a: [1], b: [2]]; println(p.b.len()); hold(cl(): { `+body+` })`, "closure can")
	}
}

const scopedToXs = "this value is scoped to \"xs\""

// A value scoped to an inner block can't be put where it outlives the block, even through a read-only
// borrow of something with interior mutability.
func TestCellEscape(t *testing.T) {
	const view = `let xs = [1, 2]; let v, w = unpack xs.split_at_mut(1); println(w.len()); `
	for _, c := range []struct{ name, body, want string }{
		{"method", `let c = Cell[[SliceRef[int]]].new([]); { ` + view + `c.put([own v]) }`, scopedToXs},
		{"method through pointer", `let c = Handle[[SliceRef[int]]].new(); { ` + view + `c.put([own v]) }`, "can't carry a value that holds a borrow"},
		{"function", `let c = Cell[[SliceRef[int]]].new([]); { ` + view + `put_in(c, own v) }`, scopedToXs},
		{"lock assign", `let m = sync.Mutex[[SliceRef[int]]].new([]); { ` + view + `lock(&s in m): s = [own v] }`, scopedToXs},
		{"lock push", `let m = sync.Mutex[[SliceRef[int]]].new([]); { ` + view + `lock(&s in m): s.push(own v) }`, scopedToXs},
		{"closure", `let m = sync.Mutex[[cl()]].new([]); { ` + view + `lock(&s in m): s.push(cl(): println((own v).len())) }`, scopedToXs},
		{"built then moved out", `let o?: ?sync.Mutex[SliceRef[int]] = none; { ` + view + `o? = sync.Mutex[SliceRef[int]].new(own v) }; println(o? == none)`, scopedToXs},
		{"taken out", `let o?: ?SliceRef[int] = none; { ` + view + `let m = sync.Mutex[SliceRef[int]].new(own v); o? = m.into_inner() }; println(o? == none)`, scopedToXs},

		{"for loop", `let o: [[SliceRef[int]]] = [[]]; { ` + view + `for(&s in o): s = [own v] }`, scopedToXs},
		{"for loop push", `let o: [[SliceRef[int]]] = [[]]; { ` + view + `for(&s in o): { s.push(own v); for <- } }`, scopedToXs},
		{"if binding", `let o?: ?[SliceRef[int]] = []; { ` + view + `if(&o?): &o.push(own v) }`, scopedToXs},

		{"method, same block", view + `let c = Cell[[SliceRef[int]]].new([]); c.put([own v])`, ""},
		{"lock, same block", view + `let m = sync.Mutex[[SliceRef[int]]].new([]); lock(&s in m): s.push(own v)`, ""},
		{"mutex of views", view + `let m = sync.Mutex[SliceRef[int]].new(own v); lock(&s in m): s[0] += 1`, ""},
		{"owned data", `let m = sync.Mutex[[[int]]].new([]); { let xs = [1]; lock(&s in m): s.push(own xs) }`, ""},
		{"untethered closure", `let m = sync.Mutex[[cl() + Sendable]].new([]); { let xs = [1]; lock(&s in m): s.push(cl(): println((own xs).len())) }`, ""},
		{"untethered closure, method", `let c = Cell[[cl()]].new([]); { let xs = [1]; c.put([cl(): println((own xs).len())]) }`, ""},

		{"later takes a view", view + `later(cl(): println((own v).len()))`, "holds a borrow"},
		{"later, through a variable", view + `let f: cl() + Sendable = cl(): println((own v).len()); later(own f)`, "holds a borrow"},
		{"later takes owned data", `let xs = [1]; later(cl(): println((own xs).len()))`, ""},
		{"relay takes a view", view + `relay(cl(): println((own v).len()))`, "holds a borrow"},
		{"generic with owned data", `gen([1]); relay(cl(): println("x")); relay_wrapped(cl(): println("x"), 1)`, ""},
		{"generic with a view", view + `gen(own v)`, "may hold the borrow in parameter"},
		{"function value", view + `let f = later; f(cl(): println((own v).len()))`, "holds a borrow"},
		{"lambda with a view", `let f = fn(v: own SliceRef[int]): later(cl(): println((own v).len())); let _ = f`, "may hold the borrow in parameter"},
		{"started from a list", view + `let j = Jobs[list: []]; j.list.push(cl(): println((own v).len())); j.start()`, "holds a borrow"},
		{"started owned jobs", `let j = Jobs[list: []]; j.add(cl(): println("x")); j.start()`, ""},
		{"now takes a view", view + `now(cl(): println((own v).len()))`, ""},
		{"a local job list", view + `let j = Jobs[list: []]; j.list.push(cl(): println((own v).len()))`, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			rep := checkSrcWithStd(t, cellEscapePrelude+"\nbind main = fn(): {\n\t"+c.body+"\n}\n")
			if c.want == "" && rep.HasErrors() || c.want != "" && (!rep.HasErrors() || !strings.Contains(rep.Format(), c.want)) {
				t.Fatalf("expected %q, got:\n%s", c.want, rep.Format())
			}
		})
	}
}

// Values that live in a OnceCell, a Lazy or until exit can't hold a shorter borrow.
func TestOnceAndKeepEscape(t *testing.T) {
	for _, c := range []struct{ name, body, want string }{
		{"keep", `let xs = [1]; let _ = process.keep(Holds[v: view(xs)])`, "borrow"},
		{"keep from a parameter", `let f = fn(v: V): { let _ = process.keep(Holds[v: v]) }; let _ = f`, "borrow"},
		{"keep a reference", `let a = Arena.new(); let _ = process.keep(a.alloc(1))`, "Ref[int] is not Sendable"},
		{"later from a parameter", `let f = fn(v: V): later(cl(): println(v.copy())); let _ = f`, "borrow"},
		{"lazy", `let l = sync.Lazy[int].new(cl() int: 0); { let xs = sync.OnceCell[[int]].new(); let scoped v = xs.get_or_init(cl(): [1]); l = sync.Lazy[int].new(cl() int: v.len()) }; println(l.get())`, "cannot capture \"v\", which is lent by \"xs\""},
		{"lazy, copied value", `let l = sync.Lazy[int].new(cl() int: 0); { let xs = sync.OnceCell[int].new(); let scoped v = xs.get_or_init(cl(): 1); l = sync.Lazy[int].new(cl() int: v + 1) }; println(l.get())`, ""},
		{"set", `let o = sync.OnceCell[V].new(); { let xs = [1]; let _ = o.set(view(xs)) }`, scopedToXs},
		{"init", `let o = sync.OnceCell[V].new(); { let xs = [1]; let v = view(xs); println(o.get_or_init(cl(): v).copy()) }`, scopedToXs},
		{"result outlives cell", `let o: [V] = []; { let xs = [1]; let i = sync.OnceCell[V].new(); let scoped v = i.get_or_init(cl(): view(xs)); o.push(v) }; println(o.len())`, "this value is scoped to \"i\""},
		{"harmless init", `let o = sync.OnceCell[int].new(); { let i = sync.OnceCell[int].new(); let scoped v = i.get_or_init(cl(): 1); let k = [2]; println(o.get_or_init(cl(): v.copy() + k[0])) }; println(o.get() == none)`, ""},
		{"keep kept", `let a = process.keep([1]); let b = process.keep(Holds2[v: a]); later(cl(): println(b.get().v.get().len()))`, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			rep := checkSrcWithStd(t, "import \"std/process\"\n"+cellEscapePrelude+`

define Holds struct [v: V]
define Holds2 struct [v: process.Kept[[int]]]
@unsafe_guarantee(Pointer, Sendable, Shareable)
define V scoped struct [at: raw.Ptr[int]]
bind V.target = fn(self) raw.Ptr[int]: self.at
bind view = fn(xs: [int]) scoped(xs) V: V[at: unsafe raw.addr_of(xs[0])]
bind main = fn(): {
	`+c.body+"\n}\n")
			if c.want == "" && rep.HasErrors() || !strings.Contains(rep.Format(), c.want) {
				t.Fatalf("want %q, got:\n%s", c.want, rep.Format())
			}
		})
	}
}

// A channel is shared, so any of its handles may outlive a block: it can't carry a borrow at all.
func TestChannelCarriesNoBorrow(t *testing.T) {
	const no = "can't carry a value that holds a borrow"
	const view = `let xs = [1, 2]; let v, w = unpack xs.split_at_mut(1); println(w.len()); `
	const views = `let tx, rx = unpack channel.unbounded[SliceRef[int]](); let _ = rx.try_recv(); `
	const jobs = `let tx, rx = unpack channel.unbounded[cl() + Sendable](); let _ = rx.try_recv(); `
	for _, c := range []struct{ name, body, want string }{
		{"view", view + views + `let _ = tx.send(own v)`, no},
		{"try_send", view + views + `let _ = tx.try_send(own v)`, no},
		{"closure", view + jobs + `let _ = tx.send(cl(): println((own v).len()))`, no},
		{"through a function", view + views + `pass_on(tx, own v)`, no},
		{"through a struct", view + views + `let o = Out[tx: own tx]; o.put(own v)`, no},
		{"returned sender", view + `let tx = worker(); let _ = tx.send(cl(): println((own v).len()))`, no},
		{"scoped tasks", view + views + `let s = thread.Scope.new(); s.spawn(cl(): { let _ = tx.send(own v) })`, no},

		{"owned data", `let tx, rx = unpack channel.unbounded[[int]](); let xs = [1]; let _ = tx.send(own xs); let _ = rx.recv()`, ""},
		{"owned job", `let tx = worker(); let xs = [1]; let _ = tx.send(cl(): println((own xs).len()))`, ""},
		{"kept value", `let k = process.keep(1); let tx, rx = unpack channel.unbounded[process.Kept[int]](); let _ = tx.send(k); let _ = rx.recv()`, ""},
		{"views, not sending", views + `let s = sync.CancelSource.new(); let _ = rx.recv_until(s.token()); let t = tx.handle(); println(1); let _ = t`, ""},
		{"mutex of views", view + `let m = sync.Mutex[[SliceRef[int]]].new([]); lock(&s in m): s.push(own v)`, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			rep := checkSrcWithStd(t, `import "std/process"
import "std/channel"
import "std/thread"
`+cellEscapePrelude+`
define Out struct [tx: channel.Sender[SliceRef[int]]]
bind Out.put = fn(self, v: own SliceRef[int]): { let _ = self.tx.send(own v) }
bind pass_on = fn(tx: channel.Sender[SliceRef[int]], v: own SliceRef[int]): { let _ = tx.send(own v) }
bind worker = fn() channel.Sender[cl() + Sendable]: {
	let tx, rx = unpack channel.unbounded[cl() + Sendable]()
	thread.spawn(cl(): { if(rx.recv() as f): f() }).detach()
	own tx
}
bind main = fn(): {
	`+c.body+"\n}\n")
			if c.want == "" && rep.HasErrors() || c.want != "" && (!rep.HasErrors() || !strings.Contains(rep.Format(), c.want)) {
				t.Fatalf("expected %q, got:\n%s", c.want, rep.Format())
			}
		})
	}
}
