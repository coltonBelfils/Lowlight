package sema_test

import (
	"regexp"
	"strings"
	"testing"
)

// A closure's captures and the value behind an interface can keep what a call passes them, so a borrow
// passed that way must live long enough.
func TestKeptParams(t *testing.T) {
	const bad = "this closure keeps a value"
	for _, c := range []struct{ name, body, want string }{
		{"push", `let o: [V] = []; give(cl(x: V): (&o).push(x)); println(o.len())`, bad},
		{"assign", `let o = k; give(cl(x: V): { &o = x }); println(o.len())`, bad},
		{"map", `let o: #[int: V] = #[]; give(cl(x: V): { &o[1] = x }); println(o.len())`, bad},
		{"cell", `let o = Cell[V].new(k); give(cl(x: V): o.put(x))`, bad},
		{"function", `let o = Cell[V].new(k); give(cl(x: V): put_in(o, x))`, bad},
		{"through a local", `let o: [V] = []; give(cl(x: V): { let y = [x]; (&o).push(y[0]) }); println(o.len())`, bad},
		{"inner closure", `let o: [V] = []; give(cl(x: V): pass(x, cl(y: V): (&o).push(y))); println(o.len())`, bad},
		{"inner closure keeps outer parameter", `let o: [V] = []; give(cl(x: V): pass(k, cl(y: V): { (&o).push(x); println(y.len()) })); println(o.len())`, bad},
		{"relayed", `let o: [V] = []; relay(cl(x: V): (&o).push(x)); println(o.len())`, bad},
		{"wrapped", `let o: [V] = []; wrap(cl(x: V): (&o).push(x)); println(o.len())`, bad},
		{"generic", `let o: [V] = []; apply_local(cl(x: V) int: { (&o).push(x); 1 }); println(o.len())`, bad},
		{"function value", `let g = give; let o: [V] = []; g(cl(x: V): (&o).push(x)); println(o.len())`, bad},
		{"interface method", `let g: Giver = G[n: 1]; let o: [V] = []; g.give(cl(x: V): (&o).push(x)); println(o.len())`, bad},
		{"local closure", `let o = Cell[V].new(k); let f = cl(x: V): o.put(x); { let s = C.new(); f(s.view()) }`, bad},
		{"local closure given", `let o = Cell[V].new(k); let f = cl(x: V): o.put(x); give(f)`, bad},
		{"stored closure", `let o = Cell[V].new(k); let h = H[f: cl(x: V): o.put(x)]; { let s = C.new(); let f = h.f.copy(); f(s.view()) }`, bad},
		{"made from its parameter", `let o: [Ref[N]] = []; with_arena(cl(a: Arena): (&o).push(a.alloc(N[x: 1]))); println(o.len())`, "cannot escape into \"o\""},
		{"closure parameter", `let o = Cell[[cl()]].new([]); give_cl(cl(g: own cl()): o.put([own g]))`, bad},
		{"inner block's value", `let o: [V] = []; { let s = C.new(); pass(s.view(), cl(y: V): (&o).push(y)) }; println(o.len())`, bad},
		{"captured borrow with a parameter", `let o: [[V]] = []; { let s = C.new(); let v = s.view(); pass(k, cl(y: V): (&o).push([v, y])) }; println(o.len())`, "this value is scoped to"},
		{"stored closure given", `let o = Cell[[cl()]].new([]); let h = [cl(g: own cl()): o.put([own g])]; give_cl(h[0])`, bad},
		{"stored closure called", `let o = Cell[[cl()]].new([]); let h = [cl(g: own cl()): o.put([own g])]; { let s = C.new(); let v = s.view(); h[0](cl(): println(v.len())) }`, "stored elsewhere and may keep it"},
		{"interface parameter", `let p: Put = Keep.new(); give(cl(x: V): p.put(x))`, bad},
		{"scoped closure parameter", `let o = Cell[[cl()]].new([]); give_scoped(cl(g: scoped cl()): o.put([g.copy()]))`, bad},
		{"reassigned", `let o = Cell[V].new(k); let f = cl(x: V): println(x.len()); f = cl(x: V): o.put(x); { let s = C.new(); f(s.view()) }`, bad},
		{"walk inner arena", `let o: [Ref[L]] = []; { let a = Arena.new(); walk(a.alloc(L[next?: none]), cl(m: Ref[L]): (&o).push(m)) }; println(o.len())`, bad},
		{"subscribe", `let o = Cell[V].new(k); let b = Bus[subs: []]; b.on(cl(v: V): o.put(v)); b.emit()`, bad},
		{"optional", `let o = Cell[V].new(k); maybe(cl(v: V): o.put(v))`, bad},
		{"interface", `let p: Put = Keep.new(); { let s = C.new(); p.put(s.view()) }`, "a type used as Put can keep it"},

		{"visit", `let o: [V] = []; each([k, k], cl(x: V): (&o).push(x)); println(o.len())`, ""},
		{"visit refs", `let a = Arena.new(); let n = a.alloc(N[x: 1]); let o: [Ref[N]] = []; each([n], cl(x: Ref[N]): (&o).push(x)); println(o.len())`, ""},
		{"walk", `let a = Arena.new(); let o: [Ref[L]] = []; walk(a.alloc(L[next?: none]), cl(m: Ref[L]): (&o).push(m)); println(o.len())`, ""},
		{"link", `let a = Arena.new(); let h = a.alloc(L[next?: none]); each([a.alloc(L[next?: none])], cl(m: Ref[L]): { &h.next? = m }); println(h.next? == none)`, ""},
		{"subscribe", `let b = Bus[subs: []]; b.on(cl(v: V): println(v.len())); b.emit()`, ""},
		{"passed along", `let o: [V] = []; pass(k, cl(x: V): (&o).push(x)); println(o.len())`, ""},
		{"same block", `let s = C.new(); let o: [V] = []; pass(s.view(), cl(x: V): (&o).push(x)); println(o.len())`, ""},
		{"only used", `let n = 0; give(cl(x: V): { let y = [x]; &n += y[0].len() }); println(n)`, ""},
		{"copied out", `let o: [[int]] = []; give(cl(x: V): (&o).push(to_list(x))); println(o.len())`, ""},
		{"returned", `map_local(cl(x: V) V: x)`, ""},
		{"into its own parameter", `let f = cl(o: &[V], x: V): o.push(x); let o: [V] = []; f(&o, k); println(o.len())`, ""},
		{"owned closures", `let o = Cell[[cl()]].new([]); give_owned(cl(g: own cl()): o.put([own g]))`, ""},
		{"local closure, same block", `let s = C.new(); let o = Cell[V].new(k); let f = cl(x: V): o.put(x); f(s.view())`, ""},
		{"stored harmless closure", `let h = H[f: cl(x: V): println(x.len())]; { let s = C.new(); let f = h.f.copy(); f(s.view()) }`, ""},
		{"arena used", `with_arena(cl(a: Arena): { let o = [a.alloc(N[x: 1])]; println(o.len()) })`, ""},
		{"harmless interface", `let p: Show = Len[n: 1]; show_local(p)`, ""},
		{"interface, same block", `let s = C.new(); let p: Put = Keep.new(); p.put(s.view())`, ""},
		{"recursive visitor", `let n = 0; visit(3, cl(i: int, f: scoped cl(int)): { &n += i; if(i > 0): f(i - 1) }); println(n)`, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			src := strings.ReplaceAll(`
import "std/raw"

define N struct [x: int]
define C struct [c: raw.Cell[[int]]]
bind C.new = fn() C: C[c: raw.Cell[[int]].new([1])]
bind C.view = fn(self) scoped V: unsafe raw.ref_at(self.c.get())
define Cell[T] struct [c: raw.Cell[T]]
bind Cell[T].new = fn(v: own T) Cell[T]: Cell[T][c: raw.Cell[T].new(own v)]
bind Cell[T].put = fn(self, v: own T): unsafe { *self.c.get() = own v }
define H struct [f: cl(V)]
bind to_list = fn(v: V) [int]: [v.len()]
bind put_in = fn(c: Cell[V], v: V): c.put(v)
bind give = fn(f: scoped cl(V)): { let s = C.new(); f(s.view()) }
bind relay = fn(f: scoped cl(V)): give(f)
bind wrap = fn(f: scoped cl(V)): give(cl(x: V): f(x))
bind pass = fn(v: V, f: scoped cl(V)): f(v)
bind apply_local[T] = fn(f: scoped cl(V) T): { let s = C.new(); let _ = f(s.view()) }
bind each[T] = fn(xs: [T], f: scoped cl(T)): for(x in xs): f(x)
bind map_local = fn(f: scoped cl(V) V): { let s = C.new(); println(f(s.view()).len()) }
bind with_arena = fn(f: scoped cl(p: Arena)): { let a = Arena.new(); f(a) }
bind give_cl = fn(f: scoped cl(own cl())): { let s = C.new(); let v = s.view(); f(cl(): println(v.len())) }
bind give_scoped = fn(f: scoped cl(scoped cl())): { let s = C.new(); let v = s.view(); f(cl(): println(v.len())) }
bind give_owned = fn(f: scoped cl(own cl())): { let s = [1]; f(cl(): println(s.len())) }
bind visit = fn(i: int, f: scoped cl(int, scoped cl(int))) void: f(i, cl(k: int): visit(k, f))
define L struct [next?: ?Ref[L]]
bind walk = fn(n: Ref[L], f: scoped cl(Ref[L])) void: { f(n); if(n.next? as m): walk(m, f) }
define Bus struct [subs: [cl(V)]]
bind Bus.on = fn(&self, f: own cl(V)): self.subs.push(own f)
bind Bus.emit = fn(self): { let c = C.new(); for(s in self.subs): s(c.view()) }
bind maybe = fn(f?: ?cl(V)): { let c = C.new(); if(f? as g): g(c.view()) }
define Giver interface [give: fn(self, f: scoped cl(V))]
define G struct [n: int]
bind G.give = fn(self, f: scoped cl(V)): give(f)
define Put interface [put: fn(self, v: V)]
define Keep struct [l: raw.Cell[[V]]]
bind Keep.new = fn() Keep: Keep[l: raw.Cell[[V]].new([])]
bind Keep.put = fn(self, v: V): unsafe { (*self.l.get()).push(v) }
define Show interface [show: fn(self, v: V)]
define Len struct [n: int]
bind Len.show = fn(self, v: V): println(v.len() + self.n)
bind show_local = fn(p: Show): { let s = C.new(); p.show(s.view()) }
bind test = fn(k: V): {
	BODY
}
bind main = fn(): {}
`, "BODY", c.body)
			src = regexp.MustCompile(`\bV\b`).ReplaceAllString(src, "Ref[[int]]")
			rep := checkSrcWithStd(t, src)
			if c.want == "" && rep.HasErrors() || c.want != "" && (!rep.HasErrors() || !strings.Contains(rep.Format(), c.want)) {
				t.Fatalf("expected %q, got:\n%s", c.want, rep.Format())
			}
		})
	}
}
