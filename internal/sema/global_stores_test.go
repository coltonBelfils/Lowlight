package sema_test

import (
	"strings"
	"testing"
)

// A function that puts a parameter in a top-level cell, or in a channel, can't be given a borrow.
func TestGloballyKeptParams(t *testing.T) {
	const bad, unseen = "this value holds a borrow, but", "this function keeps a value"
	for _, c := range []struct{ name, body, want string }{
		{"direct", `keep(s.view())`, bad},
		{"helper", `relay(s.view())`, bad},
		{"recursive helper", `again(3, s.view())`, bad},
		{"through a local", `keep_local(s.view())`, bad},
		{"through a loop", `keep_loop(s.view())`, bad},
		{"generic", `keep_any(s.view())`, bad},
		{"method", `A[x: 1].go(s.view())`, bad},
		{"receiver", `W[v: s.view()].store()`, bad},
		{"cell passed along", `keep_in_arg(s.view())`, bad},
		{"channel", `send(s.view())`, bad},
		{"own block", `lock(&g in G): g.push(s.view())`, "cannot"},
		{"interface", `let i: Go = A[x: 1]; i.go(s.view())`, bad},
		{"closure keeps it", `keep_by_closure(s.view())`, bad},
		{"closure calls it", `pass(s.view(), cl(v: V): keep(v))`, "this closure keeps a value"},
		{"lent to closure", `give(cl(v: V): keep(v))`, "this closure keeps a value"},
		{"as closure", `pass(s.view(), keep)`, "keeps a value"},
		{"lent to function", `give(keep)`, "keeps a value"},
		{"module-level function value", `pass_fn(s.view(), keep)`, unseen},
		{"variable", `let f = keep; f(s.view())`, unseen},
		{"fn literal", `let f = fn(v: V): keep(v); f(s.view())`, "keeps a value"},
		{"pin parameter", `println(keep_pin(s).len())`, bad},

		{"behind the caller's reference", `println(1) }
bind link_local = fn(n: Ref[L]): { let a = Arena.new(); let h = H[n: n]; h.link(a.alloc(L[next?: none]))`, "cannot"},

		{"cell that held a parameter", `recell(s.view())`, ""},
		{"operator", `let w = W[v: s.view()]; println((w + w).v.len())`, bad},
		{"stored closure", `let v = s.view(); let a = App[mw: [cl(n: own cl()): n()]]; a.run(cl(): println(v.len()))`, ""},
		{"stored closure calls another", `let v = s.view(); let a = App[mw: [cl(n: own cl()): call(n)]]; a.run(cl(): println(v.len()))`, ""},
		{"stored closure keeps it", `let v = s.view(); let o = Box.new(); let a = App[mw: [cl(n: own cl()): o.put(own n)]]; a.run(cl(): println(v.len()))`, bad},
		{"stored by a method", `let v = s.view(); let o = Box.new(); let a = App[mw: []]; a.use(cl(n: own cl()): o.put(own n)); a.run(cl(): println(v.len()))`, bad},
		{"stored through a function", `let v = s.view(); let o = Box.new(); let a = App[mw: []]; use_in(&a, cl(n: own cl()): o.put(own n)); a.run(cl(): println(v.len()))`, bad},
		{"stored wrapper", `let v = s.view(); let o = Box.new(); let a = App[mw: []]; use_wrapped(&a, cl(n: own cl()): o.put(own n)); a.run(cl(): println(v.len())) }
bind use_wrapped = fn(a: &App, m: own cl(own cl())): { a.use(cl(n: own cl()): m(own n))`, bad},
		{"only read", `show(s.view())`, ""},
		{"read by closure", `show_with(s.view())`, ""},
		{"read by plain closure", `show_plain(s.view())`, ""},
		{"copied", `keep_len(s.view())`, ""},
		{"into a list", `let l: [V] = []; add(&l, s.view()); println(l.len())`, ""},
		{"returned", `println(id(s.view()).len())`, ""},
		{"harmless interface", `let i: Go = B[x: 1]; i.go(s.view())`, ""},
		{"top-level interface", `log(s.view())`, ""},
		{"top-level harmless cell", `count(s.view())`, ""},
		{"owned jobs", `let n = [1]; enqueue(cl(): println(n.len()))`, ""},
		{"kept for good", `keep(forever()); relay(forever())`, ""},
		{"kept function given kept value", `pass(forever(), keep)`, ""},
		{"local list", `local(s.view())`, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			src := strings.ReplaceAll(`
import "std/raw"
import "std/sync"
import "std/channel"
define C struct [c: raw.Cell[[int]]]
@unsafe_guarantee(Pointer, Sendable, Shareable)
define V scoped struct [at: raw.Ptr[[int]]]
bind V.target = fn(self) raw.Ptr[[int]]: self.at
bind C.view = fn(pin self) scoped V: V[at: self.c.get()]
bind G = sync.Mutex[[V]].new([])
bind LENS = sync.Mutex[[int]].new([])
bind JOBS = sync.Mutex[[cl() + Sendable]].new([])
bind keep = fn(v: V): lock(&g in G): g.push(v)
bind relay = fn(v: V): keep(v)
bind again = fn(n: int, v: V) void: if(n > 0): again(n - 1, v) else: keep(v)
bind keep_local = fn(v: V): { let l = [v]; lock(&g in G): g.push(l[0]) }
bind keep_loop = fn(v: V): { let l: [V] = []; for(i in 0..2): { for(x in l): keep(x); l.push(v) } }
bind keep_any[T] = fn(v: T): { let l = [v]; for(x in l): keep(x) }
bind put_in = fn(m: sync.Mutex[[V]], v: V): lock(&g in m): g.push(v)
bind keep_in_arg = fn(v: V): put_in(G, v)
bind keep_by_closure = fn(v: V): pass(v, cl(x: V): lock(&g in G): g.push(x))
bind keep_pin = fn(c: pin C) scoped V: { let v = c.view(); lock(&g in G): g.push(v); v }
bind send = fn(v: V): { let tx, rx = unpack channel.unbounded[V](); let _ = tx.send(v); let _ = rx.try_recv() }
bind pass = fn(v: V, f: scoped cl(V)): f(v)
bind pass_plain = fn(v: V, f: cl(V)): f(v)
bind pass_fn = fn(v: V, f: fn(V)): f(v)
bind give = fn(f: scoped cl(V)): { let s = C[c: raw.Cell[[int]].new([1])]; f(s.view()) }
define W scoped struct [v: V]
bind W.store = fn(self): keep(self.v)
define Go interface [go: fn(self, v: V)]
define A struct [x: int]
bind A.go = fn(self, v: V): keep(v)
define B struct [x: int]
bind B.go = fn(self, v: V): println(v.len() + self.x)
define Log interface [log: fn(self, v: V)]
bind B.log = fn(self, v: V): println(v.len() + self.x)
bind LOG = B[x: 1]
bind log_to = fn(l: Log, v: V): l.log(v)
bind log = fn(v: V): log_to(LOG, v)
define Cell struct [c: raw.Cell[V]]
bind Cell.put = fn(self, v: V): unsafe { *self.c.get() = v }
bind recell = fn(v: V): { let s = C[c: raw.Cell[[int]].new([1])]; let o = Cell[c: raw.Cell[V].new(v)]; o.put(s.view()) }
define L struct [next?: ?Ref[L]]
define H struct [n: Ref[L]]
bind H.link = fn(&self, m: Ref[L]): { self.n.next? = m }
bind W.add = fn(self, o: W) W: { keep(o.v); W[v: self.v] }
define App struct [mw: [cl(own cl())]]
bind App.run = fn(self, next: cl()): for(m in self.mw): m(next.copy())
bind App.use = fn(&self, m: own cl(own cl())): self.mw.push(own m)
bind use_in = fn(a: &App, m: own cl(own cl())): a.use(own m)
bind call = fn(f: cl()): f()
define Box struct [c: raw.Cell[[cl()]]]
bind Box.new = fn() Box: Box[c: raw.Cell[[cl()]].new([])]
bind Box.put = fn(self, f: own cl()): unsafe { (*self.c.get()).push(own f) }
bind show = fn(v: V): println(v.len())
bind show_with = fn(v: V): pass(v, cl(x: V): println(x.len() + v.len()))
bind show_plain = fn(v: V): { pass_plain(v, cl(x: V): println(x.len())); pass_plain(v, show) }
bind keep_len = fn(v: V): lock(&g in LENS): g.push(v.len())
bind count = fn(v: V): { let l = [v]; lock(&g in LENS): { for(x in l): g.push(x.len()) } }
bind add = fn(l: &[V], v: V): l.push(v)
bind id = fn(v: V) V: v
bind enqueue = fn(j: own cl() + Sendable): lock(&g in JOBS): g.push(own j)
bind forever = fn() V: V[at: unsafe raw.null[[int]]()]
bind local = fn(v: V): { let l: [V] = []; add(&l, v); l.push(v); println(l.len()) }
bind main = fn(): {
	let s = C[c: raw.Cell[[int]].new([1])]
	BODY
}
`, "BODY", c.body)
			rep := checkSrcWithStd(t, src)
			if c.want == "" && rep.HasErrors() || c.want != "" && (!rep.HasErrors() || !strings.Contains(rep.Format(), c.want)) {
				t.Fatalf("expected %q, got:\n%s", c.want, rep.Format())
			}
		})
	}
}

func TestImplicitMethodGlobalKeeps(t *testing.T) {
	const kept = "may store a borrow somewhere that outlives it"
	for _, c := range []struct {
		name  string
		extra string
		body  string
		want  string
	}{
		{
			name:  "eq keeps self",
			extra: `bind W.eq = fn(self, o: W) bool: { keep(self.v); self.v.len() == o.v.len() }`,
			body:  `let a = W[v: s.view()]; let b = W[v: s.view()]; println(a == b)`,
			want:  kept,
		},
		{
			name:  "eq keeps rhs",
			extra: `bind W.eq = fn(self, o: W) bool: { keep(o.v); self.v.len() == o.v.len() }`,
			body:  `let a = W[v: s.view()]; let b = W[v: s.view()]; println(a == b)`,
			want:  kept,
		},
		{
			name:  "cmp keeps self",
			extra: `bind W.cmp = fn(self, o: W) int: { keep(self.v); self.v.len() - o.v.len() }`,
			body:  `let a = W[v: s.view()]; let b = W[v: s.view()]; println(a < b)`,
			want:  kept,
		},
		{
			name:  "hash keeps self",
			extra: `bind W.hash = fn(self) int: { keep(self.v); self.v.len() }`,
			body:  `let a = W[v: s.view()]; println(a.v.len())`,
			want:  kept,
		},
		{
			name:  "to_string keeps self",
			extra: `bind W.to_string = fn(self) string: { keep(self.v); "${self.v.len()}" }`,
			body:  `let a = W[v: s.view()]; println("$a")`,
			want:  kept,
		},
		{
			name:  "to_string keeps via helper",
			extra: `bind W.to_string = fn(self) string: { relay(self.v); "${self.v.len()}" }`,
			body:  `let a = W[v: s.view()]; println("$a")`,
			want:  kept,
		},
		{
			name:  "to_string keeps via channel",
			extra: `bind W.to_string = fn(self) string: { send(self.v); "${self.v.len()}" }`,
			body:  `let a = W[v: s.view()]; println("$a")`,
			want:  kept,
		},
		{
			name:  "contains keeps self",
			extra: `bind W.contains = fn(self, x: int) bool: { keep(self.v); self.v.len() == x }`,
			body:  `let a = W[v: s.view()]; match(1): when in a: println("y") default: println("n")`,
			want:  kept,
		},
		{
			name: "contains keeps item",
			extra: `
define Bag struct [x: int]
bind Bag.contains = fn(self, item: V) bool: { keep(item); item.len() == self.x }`,
			body: `let b = Bag[x: 1]; match(s.view()): when in b: println("y") default: println("n")`,
			want: kept,
		},
		{
			name:  "copy keeps self",
			extra: `bind W.copy = fn(self) W: { keep(self.v); W[v: self.v] }`,
			body:  `let a = W[v: s.view()]; let _ = [a]`,
			want:  kept,
		},
		{
			name:  "drop keeps self",
			extra: `bind W.drop = fn(&self): keep(self.v)`,
			body:  `let a = W[v: s.view()]; println(a.v.len())`,
			want:  kept,
		},
		{
			name: "implicit methods that do not keep borrow are allowed",
			extra: `
bind W.eq = fn(self, o: W) bool: { keep_len(self.v); self.v.len() == o.v.len() }
bind W.cmp = fn(self, o: W) int: self.v.len() - o.v.len()
bind W.hash = fn(self) int: self.v.len()
bind W.to_string = fn(self) string: { keep_len(self.v); "${self.v.len()}" }
bind W.contains = fn(self, x: int) bool: self.v.len() == x
bind W.copy = fn(self) W: W[v: self.v]
bind W.drop = fn(&self): keep_len(self.v)`,
			body: `
let a = W[v: s.view()]
let b = W[v: s.view()]
println("${a == b} ${a < b} $a")
match(1):
	when in a: println("y")
	default: println("n")`,
			want: "",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			src := strings.ReplaceAll(strings.ReplaceAll(`
import "std/raw"
import "std/sync"
import "std/channel"
define C struct [c: raw.Cell[[int]]]
@unsafe_guarantee(Pointer, Sendable, Shareable)
define V scoped struct [at: raw.Ptr[[int]]]
bind V.target = fn(self) raw.Ptr[[int]]: self.at
bind C.view = fn(pin self) scoped V: V[at: self.c.get()]
define W scoped struct [v: V]
bind G = sync.Mutex[[V]].new([])
bind LENS = sync.Mutex[[int]].new([])
bind keep = fn(v: V): lock(&g in G): g.push(v)
bind relay = fn(v: V): keep(v)
bind send = fn(v: V): { let tx, rx = unpack channel.unbounded[V](); let _ = tx.send(v); let _ = rx.try_recv() }
bind keep_len = fn(v: V): lock(&g in LENS): g.push(v.len())
EXTRA
bind main = fn(): {
	let s = C[c: raw.Cell[[int]].new([1])]
	BODY
}
`, "EXTRA", c.extra), "BODY", c.body)
			rep := checkSrcWithStd(t, src)
			if c.want == "" && rep.HasErrors() || c.want != "" && (!rep.HasErrors() || !strings.Contains(rep.Format(), c.want)) {
				t.Fatalf("expected %q, got:\n%s", c.want, rep.Format())
			}
		})
	}
}
