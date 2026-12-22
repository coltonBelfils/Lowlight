package sema_test

import "testing"

const viewPrelude = `
@derive(Copyable)
define P struct [x: int, l: [int], o?: ?int, t: +[int, int]]
bind P.grow = fn(&self): { self.x += 1 }
bind P.eat = fn(own self): {}
bind P.sum = fn(self) int: self.x + self.l.len()
define Holder struct [p: P]
bind Holder.get = fn(pin self) scoped view[P]: unsafe raw.view_at(raw.addr_of(self.p))
define E enum [a, b: int]
define W struct [v: view[P]]
define D (view[P])
bind same = fn(v: view[P]) view[P]: v
bind change = fn(p: &P): {}
bind swap_view = fn(a: &view[P], b: view[P]): { a = b }
bind mk = fn() Holder: Holder[p: P[x: 1, l: [1, 2], o?: 3, t: +[1, 2]]]
bind later = fn(f: own cl() + Sendable): {}
`

// A `view[T]` reads the value it refers to and can't change, move or destroy it.
func TestViewReadOnly(t *testing.T) {
	for _, c := range []struct{ name, body, want string }{
		{"read", `println(v.x + v.l[0] + v.sum() + v.l.len()); let c = v.copy(); println(c.x)`, ""},
		{"rebind", `let w = v; w = v; swap_view(&w, v); println(w.x)`, ""},
		{"iterate", `for(x in v.l): println(x)`, ""},
		{"field", `v.x = 2`, "through the read-only view[P]"},
		{"compound", `v.x += 2`, "through the read-only view[P]"},
		{"element", `v.l[0] = 2`, "through the read-only view[P]"},
		{"tuple part", `v.t.0 = 2`, "through the read-only view[P]"},
		{"field method", `v.l.push(2)`, "through the read-only view[P]"},
		{"method", `v.grow()`, "through the read-only view[P]"},
		{"marked argument", `change(&v)`, "requires exact type"},
		{"marked list", `for(&x in v.l): x = 1`, "through the read-only view[P]"},
		{"unwrap", `if(v.o? as &o): o = 1`, "through the read-only view[P]"},
		{"wrapped", `let w = W[v: v]; w.v.x = 1`, "through the read-only view[P]"},
		{"optional", `let w?: ?view[P] = v; if(w? as &q): q.x = 1`, "through the read-only view[P]"},
		{"consume", `v.eat()`, "cannot call consuming `own self` method"},
		{"move field", `let l = own v.l; println(l.len())`, "cannot move"},
		{"not a ref", `let r: ref[P] = v`, "type mismatch"},
		{"whole list", `let l = [1]; let w = unsafe raw.view_at(raw.addr_of(l)); w[0] = 1`, "through the read-only view[[int]]"},
		{"whole list loop", `let l = [1]; let w = unsafe raw.view_at(raw.addr_of(l)); for(&x in w): x = 1`, "through the read-only view[[int]]"},
		{"whole map", `let m = #[1: 2]; let w = unsafe raw.view_at(raw.addr_of(m)); w[1] = 1`, "through the read-only view["},
		{"enum payload", "let e = E.b(1); let w = unsafe raw.view_at(raw.addr_of(e))\n\tmatch(w):\n\t\twhen b(&n): n = 2\n\t\tdefault: {}", "through the read-only view[E]"},
		{"needs unsafe", `let n = 1; let w = raw.view_at(unsafe raw.addr_of(n)); let _ = w`, "unsafe"},
	} {
		runPropCase(t, c.name, viewPrelude, "let h = mk(); let v = h.get()\n\t"+c.body, c.want)
	}
}

// A `view[T]` can't outlive what it was made from, and is as thread-safe as a shared T.
func TestViewTethersAndProps(t *testing.T) {
	for _, c := range []struct{ name, decl, body, want string }{
		{"escape block", "", `let h = mk(); let o = h.get(); { let i = mk(); o = i.get() }; println(o.x)`, "tied to an anchor"},
		{"escape function", `bind f = fn() view[P]: { let h = mk(); h.get() }`, "", "tied to a local anchor"},
		{"escape early return", `bind f = fn() view[P]: { let h = mk(); func <- h.get() }`, "", "tied to a local anchor"},
		{"escape through call", `bind f = fn() view[P]: { let h = mk(); same(h.get()) }`, "", "tied to a local anchor"},
		{"unscoped result", `bind f = fn(h: pin Holder) view[P]: h.get()`, "", "tied to a local anchor"},
		{"escape list", "", `let o = List[view[P]].new(); { let i = mk(); o.push(i.get()) }; println(o.len())`, "tied to an anchor"},
		{"move source", "", `let h = mk(); let v = h.get(); let g = own h; println(v.x + g.p.x)`, "pinned"},
		{"detached", "", `let h = mk(); let v = h.get(); later(cl(): println(v.x))`, "borrow"},
		{"untethered", `bind f = fn(p: raw.Ptr[P]) view[P]: unsafe raw.view_at(p)`, `let v = f(unsafe raw.null[P]()); later(cl(): println(v.x))`, ""},
		{"send", "", `let h = mk(); send(h.get()); share(h.get())`, ""},
		{"not shareable", "", `let c = RawCell[int].new(1); send(unsafe raw.view_at(raw.addr_of(c)))`, "view[RawCell[int]] is not Sendable"},
	} {
		runPropCase(t, c.name, viewPrelude+c.decl, c.body, c.want)
	}
}
