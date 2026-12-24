package sema_test

import (
	"strings"
	"testing"
)

// An error about a borrowed value that would live too long names what it is scoped to, and one mistake
// gives one error.
func TestEscapeMessages(t *testing.T) {
	const decls = `
define N struct [n: int]
define User struct [tags: [string]]
define Dir struct [us: [User]]
define V scoped struct [r: Ref[N]]
define H scoped enum [one: Ref[N], two]
define View scoped struct [at: int]
bind Dir.view = fn(self) scoped View: View[at: self.us.len()]
bind Dir.first = fn(self) scoped User: self.us[0]
`
	const in = "bind main = fn(): { let o = Arena.new(); let out = o.alloc(N[n: 0]); "
	const two = "let a = Arena.new(); let r = a.alloc(N[n: 1]); "
	const outer = "which is declared in an outer scope"
	for _, c := range []struct{ name, src, want string }{
		{"variable", in + "{ " + two + "out = r }; println(out.n) }", `this value is scoped to "a", so it cannot escape into "out", ` + outer},
		{"new value", in + "{ let a = Arena.new(); out = a.alloc(N[n: 1]) }; println(out.n) }", `this value is scoped to "a", so it cannot escape into "out", ` + outer},
		{"field", in + "{ " + two + "let v = V[r: r]; out = v.r }; println(out.n) }", `this value is scoped to "a", so it cannot escape into "out", ` + outer},
		{"loop", in + "{ " + two + "let rs = [r]; for(x in rs): { out = x } }; println(out.n) }", `this value is scoped to "a", so it cannot escape into "out", ` + outer},
		{"closure", in + "let fs: [cl()] = []; { " + two + "fs.push(cl(): println(r.n)) }; println(out.n + fs.len()) }", `this value is scoped to "a", so it cannot escape into "fs", ` + outer},
		{"pattern", in + "{ " + two + "let h = H.one(r); match(h):\n\twhen one(y): { out = y }\n\tdefault: {}\n }; println(out.n) }", `this value is scoped to "a", so it cannot escape into "out", ` + outer},
		{"lent for a block", "bind main = fn(): { let d = Dir[us: []]; let keep = View[at: 0]; { let v = d.view(); keep = v }; println(keep.at) }", `this value is borrowed from "d" until the end of the block, so it cannot escape into "keep", ` + outer},
		{"block", in + "let z = { " + two + "r }; println(out.n + z.n) }", `this value is scoped to "a", so it cannot escape the block`},
		{"branch", in + "let z = if(out.n > 1): { " + two + "r } else: out; println(z.n) }", `this value is scoped to "a", so it cannot escape the block`},
		{"loop body", in + "let zs = for(i in 0..2): { " + two + "r }; println(out.n + zs.len()) }", `this value is scoped to "a", so it cannot escape the block`},
		{"labelled exit", in + "let z = l: { " + two + "if(out.n > 1): { l <- r }; out }; println(z.n) }", "this value is scoped to \"a\", so it cannot escape the block via `l <-`"},
		{"function", "bind f = fn() Ref[N]: { " + two + "r }\nbind main = fn(): {}", `this value is scoped to "a", so it cannot escape function "f"`},
		{"early exit", "bind f = fn(x: Ref[N]) Ref[N]: { " + two + "if(x.n > 1): { func <- r }; x }\nbind main = fn(): {}", "this value is scoped to \"a\", so it cannot escape the function via `func <-`"},
		{"parameter", "bind f = fn(a: Arena) Ref[N]: a.alloc(N[n: 1])\nbind main = fn(): {}", `this value is borrowed from "a", so it cannot escape function "f"`},
		{"owned parameter", "bind f = fn(u: own N) Ref[N]: { &u }\nbind main = fn(): {}", `this value is scoped to "u", so it cannot escape function "f"`},
		{"function literal", in + "let c = cl() Ref[N]: { " + two + "r }; println(c().n + out.n) }", `this value is scoped to "a", so it cannot escape the closure`},
	} {
		t.Run(c.name, func(t *testing.T) {
			out := checkSrc(decls + c.src + "\n").Format()
			if n := strings.Count(out, "error:"); n != 1 || !strings.Contains(out, c.want) {
				t.Fatalf("want one error, %q, got:\n%s", c.want, out)
			}
		})
	}
}

// The hint for a result that is borrowed without saying so shows the result type to write.
func TestEscapeHints(t *testing.T) {
	const decls = `
define N struct [n: int]
define Box struct [a: Arena, n: N]
bind Box.new = fn() Box: Box[a: Arena.new(), n: N[n: 1]]
bind main = fn(): {}
`
	const general = "take what it is borrowed from as a parameter"
	for _, c := range []struct{ name, src, want string }{
		{"method", "bind Box.add = fn(self, n: int) Ref[int]: self.a.alloc(n)", "it is borrowed from `self`: make the result type `scoped Ref[int]`"},
		{"&self method", "bind Box.at = fn(&self) Ref[N]: &self.n", "make the result type `scoped Ref[N]`"},
		{"optional", "bind Box.at = fn(&self) ?Ref[N]: { let r = &self.n; r }", "make the result type `scoped ?Ref[N]`"},
		{"early exit", "bind Box.add = fn(self, n: int) Ref[int]: { func <- self.a.alloc(n) }", "make the result type `scoped Ref[int]`"},
		{"generic method", "bind Box.put[T] = fn(self, v: own T) Ref[T]: self.a.alloc(own v)\nbind g = fn(b: Box): { let _ = b.put(1) }", "it is borrowed from `self`: write `scoped` before the result type"},
		{"function", "bind f = fn(a: Arena) Ref[N]: a.alloc(N[n: 1])", "it is borrowed from `a`: make the result type `scoped(a) Ref[N]`"},
		{"other parameter of a method", "bind Box.add = fn(self, b: Arena) Ref[int]: b.alloc(1)", "make the result type `scoped(b) Ref[int]`"},
		{"second source", "bind f = fn(a: Arena, b: Arena, x: bool) scoped(a) Ref[N]: if(x): a.alloc(N[n: 1]) else: b.alloc(N[n: 1])", "make the result type `scoped(a, b) Ref[N]`"},
		{"second source of a method", "bind Box.add = fn(self, b: Arena) scoped Ref[int]: b.alloc(1)", "make the result type `scoped(self, b) Ref[int]`"},
		{"local", "bind f = fn() Ref[N]: { let a = Arena.new(); a.alloc(N[n: 1]) }", general},
		{"owned parameter", "bind f = fn(u: own N) Ref[N]: { &u }", general},
	} {
		t.Run(c.name, func(t *testing.T) {
			out := checkSrc(decls + c.src + "\n").Format()
			if !strings.Contains(out, "so it cannot escape") || !strings.Contains(out, c.want) {
				t.Fatalf("want %q in:\n%s", c.want, out)
			}
		})
	}
}
