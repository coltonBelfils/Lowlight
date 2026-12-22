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
bind put_in = fn(c: Cell[[MutView[int]]], v: own MutView[int]): c.put([own v])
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

// A value tied to an inner block can't be put where it outlives the block, even through a read-only
// borrow of something with interior mutability.
func TestCellEscape(t *testing.T) {
	const inner = "tied to an"
	const view = `let xs = [1, 2]; let v, w = unpack xs.split_at_mut(1); println(w.len()); `
	for _, c := range []struct{ name, body, want string }{
		{"method", `let c = Cell[[MutView[int]]].new([]); { ` + view + `c.put([own v]) }`, inner},
		{"method through pointer", `let c = Handle[[MutView[int]]].new(); { ` + view + `c.put([own v]) }`, "can't carry a value that holds a borrow"},
		{"function", `let c = Cell[[MutView[int]]].new([]); { ` + view + `put_in(c, own v) }`, inner},
		{"lock assign", `let m = sync.Mutex[[MutView[int]]].new([]); { ` + view + `lock(&s in m): s = [own v] }`, inner},
		{"lock push", `let m = sync.Mutex[[MutView[int]]].new([]); { ` + view + `lock(&s in m): s.push(own v) }`, inner},
		{"closure", `let m = sync.Mutex[[cl()]].new([]); { ` + view + `lock(&s in m): s.push(cl(): println((own v).len())) }`, inner},
		{"built then moved out", `let o?: ?sync.Mutex[MutView[int]] = none; { ` + view + `o? = sync.Mutex[MutView[int]].new(own v) }; println(o? == none)`, inner},
		{"taken out", `let o?: ?MutView[int] = none; { ` + view + `let m = sync.Mutex[MutView[int]].new(own v); o? = m.into_inner() }; println(o? == none)`, inner},

		{"for loop", `let o: [[MutView[int]]] = [[]]; { ` + view + `for(&s in o): s = [own v] }`, inner},
		{"for loop push", `let o: [[MutView[int]]] = [[]]; { ` + view + `for(&s in o): { s.push(own v); for <- } }`, inner},
		{"if binding", `let o?: ?[MutView[int]] = []; { ` + view + `if(&o?): &o.push(own v) }`, inner},

		{"method, same block", view + `let c = Cell[[MutView[int]]].new([]); c.put([own v])`, ""},
		{"lock, same block", view + `let m = sync.Mutex[[MutView[int]]].new([]); lock(&s in m): s.push(own v)`, ""},
		{"mutex of views", view + `let m = sync.Mutex[MutView[int]].new(own v); lock(&s in m): s[0] += 1`, ""},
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
		{"lambda with a view", `let f = fn(v: own MutView[int]): later(cl(): println((own v).len())); let _ = f`, "may hold the borrow in parameter"},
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
		{"keep", `let xs = [1]; let _ = process.keep(Holds[v: cell_view(xs)])`, "borrow"},
		{"keep from a parameter", `let f = fn(v: view[int]): { let _ = process.keep(Holds[v: v]) }; let _ = f`, "borrow"},
		{"later from a parameter", `let f = fn(v: view[int]): later(cl(): println(v.copy())); let _ = f`, "borrow"},
		{"lazy", `let l = sync.Lazy[int].new(cl() int: 0); { let xs = sync.OnceCell[int].new(); let v = xs.get_or_init(cl(): 1); l = sync.Lazy[int].new(cl() int: v.copy()) }; println(l.get().copy())`, "borrow"},
		{"set", `let o = sync.OnceCell[view[int]].new(); { let i = sync.OnceCell[int].new(); let _ = o.set(i.get_or_init(cl(): 1)) }`, "tied to an anchor"},
		{"init", `let o = sync.OnceCell[view[int]].new(); { let i = sync.OnceCell[int].new(); let v = i.get_or_init(cl(): 1); let _ = o.get_or_init(cl(): v) }`, "tied to an anchor"},
		{"result outlives cell", `let n = 0; let o = process.keep(1); { let i = sync.OnceCell[int].new(); o = i.get_or_init(cl(): 1) }; println(o.copy() + n)`, "tied to an anchor"},
		{"harmless init", `let o = sync.OnceCell[int].new(); { let i = sync.OnceCell[int].new(); let v = i.get_or_init(cl(): 1); let k = [2]; let _ = o.get_or_init(cl(): v.copy() + k[0]) }; println(o.get() == none)`, ""},
		{"keep kept", `let a = process.keep([1]); let b = process.keep(Holds2[v: a]); later(cl(): println(b.v.len()))`, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			rep := checkSrcWithStd(t, "import \"std/process\"\n"+cellEscapePrelude+`

define Holds struct [v: view[int]]
define Holds2 struct [v: view[[int]]]
bind cell_view = fn(xs: pin [int]) scoped view[int]: unsafe raw.view_at(raw.addr_of(xs[0]))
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
	const views = `let tx, rx = unpack channel.unbounded[MutView[int]](); let _ = rx.try_recv(); `
	const jobs = `let tx, rx = unpack channel.unbounded[cl() + Sendable](); let _ = rx.try_recv(); `
	for _, c := range []struct{ name, body, want string }{
		{"view", view + views + `let _ = tx.send(own v)`, no},
		{"try_send", view + views + `let _ = tx.try_send(own v)`, no},
		{"read-only view", `let c = sync.OnceCell[int].new(); let tx, rx = unpack channel.unbounded[view[int]](); let _ = tx.send(c.get_or_init(cl(): 1)); let _ = rx.recv()`, no},
		{"closure", view + jobs + `let _ = tx.send(cl(): println((own v).len()))`, no},
		{"through a function", view + views + `pass_on(tx, own v)`, no},
		{"through a struct", view + views + `let o = Out[tx: own tx]; o.put(own v)`, no},
		{"returned sender", view + `let tx = worker(); let _ = tx.send(cl(): println((own v).len()))`, no},
		{"scoped tasks", view + views + `let s = thread.Scope.new(); s.spawn(cl(): { let _ = tx.send(own v) })`, no},

		{"owned data", `let tx, rx = unpack channel.unbounded[[int]](); let xs = [1]; let _ = tx.send(own xs); let _ = rx.recv()`, ""},
		{"owned job", `let tx = worker(); let xs = [1]; let _ = tx.send(cl(): println((own xs).len()))`, ""},
		{"kept view", `let k = process.keep(1); let tx, rx = unpack channel.unbounded[view[int]](); let _ = tx.send(k); let _ = rx.recv()`, ""},
		{"views, not sending", views + `let s = sync.CancelSource.new(); let _ = rx.recv_until(s.token()); let t = tx.handle(); println(1); let _ = t`, ""},
		{"mutex of views", view + `let m = sync.Mutex[[MutView[int]]].new([]); lock(&s in m): s.push(own v)`, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			rep := checkSrcWithStd(t, `import "std/process"
import "std/channel"
import "std/thread"
`+cellEscapePrelude+`
define Out struct [tx: channel.Sender[MutView[int]]]
bind Out.put = fn(self, v: own MutView[int]): { let _ = self.tx.send(own v) }
bind pass_on = fn(tx: channel.Sender[MutView[int]], v: own MutView[int]): { let _ = tx.send(own v) }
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
