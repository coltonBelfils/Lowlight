package sema_test

import (
	"strings"
	"testing"
)

const hintDecls = `
define Node struct [ name: string, kids: [Node], refs: [Ref[Node]], one?: ?Ref[Node], arena: Arena, byname: #[string: Node], ]
bind mk = fn(s: string) Node: Node[name: s + "!", kids: [], refs: [], one?: none, arena: Arena.new(), byname: #[]]
bind Node.child = fn(&self, i: int) scoped Ref[Node]: &self.kids[i]
bind Node.first = fn(&self) scoped ?Ref[Node]: if(self.kids.len() > 0): &self.kids[0] else: none
bind Node.far = fn(&self) scoped Ref[Node]: { let k = &self.kids[0]; k.refs[0] }
bind Node.stored = fn(self) scoped Ref[Node]: self.refs[0]
bind Node.rename = fn(&self, s: string): { self.name = s.copy() }
bind pick = fn(n: int, r: Ref[Node]) scoped(r) Ref[Node]: r
bind set = fn(r: Ref[Node]): { r.name = "x" }
bind wipe = fn(r: Ref[Node]): { r.kids.clear() }
`

// A change of what a function or a `&place` lent gets a hint that can be followed (§7.4).
func TestLentHints(t *testing.T) {
	const (
		later  = "hint: make the change after the block ends, or borrow in an inner `{ ... }` block"
		child  = "hint: make the change on the place itself, not through the reference that `.child()` returned"
		first  = "hint: make the change on the place itself, not through the reference that `.first()` returned"
		far    = "hint: make the change on the place itself, not through the reference that `.far()` returned"
		ref    = "hint: make the change on the place itself, not through a reference to it"
		update = "hint: make the change in a closure given to `.update()`, not through the reference that `.must_ref()` returned"
		stored = "hint: leave `scoped` out of the result type of `.stored()`: it makes no new reference, so it doesn't need to borrow anything"
		pick   = "hint: leave `scoped(r)` out of the result type of `pick()`: it makes no new reference, so it doesn't need to borrow anything"
	)
	plain := strings.NewReplacer("scoped Ref[Node]: self.refs[0]", "Ref[Node]: self.refs[0]", "scoped(r) Ref[Node]: r", "Ref[Node]: r")
	const pre = `let a = Arena.new(); let r = a.alloc(mk("r")); let b = r; r.kids.push(mk("k")); `
	for _, c := range []struct {
		name, body, hint string
		fixed            string // what following the hint gives, if that isn't to change the function
	}{
		{"method", `r.child(0).rename("x")`, child, `r.kids[0].rename("x")`},
		{"field", `r.child(0).name = "x"`, child, `r.kids[0].name = "x"`},
		{"variable", `let q = r.child(0); q.kids.clear()`, child, `r.kids[0].kids.clear()`},
		{"copied variable", `let q = r.child(0); let p = q; p.name = "x"`, child, `r.kids[0].name = "x"`},
		{"whole value", `let q = r.child(0); *q = mk("x")`, child, `r.kids[0] = mk("x")`},
		{"part by value", `let q = r.child(0); q.kids[0].name = "x"`, child, `r.kids[0].kids[0].name = "x"`},
		{"reference in it", `let q = r.child(0); q.refs[0].name = "x"`, child, `r.kids[0].refs[0].name = "x"`},
		{"if as", `if(r.first() as q): q.name = "x"`, first, `if(r.kids.len() > 0): r.kids[0].name = "x"`},
		{"optional chain", `r.first()?.kids.clear()`, first, `if(r.kids.len() > 0): r.kids[0].kids.clear()`},
		{"read through a place", `r.far().name = "x"`, far, `r.kids[0].refs[0].name = "x"`},
		{"in a function", `set(r.child(0))`, child, `r.kids[0].name = "x"`},
		{"in a function, variable", `let q = r.child(0); set(q)`, child, `r.kids[0].name = "x"`},
		{"taken here", `let q = &r.kids[0]; q.kids.clear()`, ref, `r.kids[0].kids.clear()`},
		{"map", `let q = r.byname.must_ref("k"); q.byname.clear()`, update, `let _ = r.byname.update("k", cl(q: &Node): { q.byname.clear() })`},

		{"not needed", `r.stored().rename("x")`, stored, ""},
		{"not needed, variable", `let q = r.stored(); q.kids.clear()`, stored, ""},
		{"not needed, function", `pick(1, r).name = "x"`, pick, ""},
		{"not needed, in a function", `wipe(pick(1, r))`, pick, ""},
		{"not needed, other reference", `let q = r.stored(); b.kids.clear(); println(q.name)`, stored, ""},

		{"other reference", `let q = r.child(0); b.kids.clear(); println(q.name)`, later, `{ let q = r.child(0); println(q.name) }; b.kids.clear()`},
		{"variable with another reference", `let q = r.child(0); let p = q; q = b; q.kids.clear(); println(p.name)`, later, `{ let q = r.child(0); println(q.name) }; b.kids.clear()`},
		{"other reference, taken here", `let q = &r.kids[0]; b.kids.clear(); println(q.name)`, later, `{ let q = &r.kids[0]; println(q.name) }; b.kids.clear()`},
	} {
		t.Run(c.name, func(t *testing.T) {
			check := func(decls, body string) string {
				rep := checkSrcWithStd(t, decls+"bind main = fn(): { "+pre+body+" }\n")
				if !rep.HasErrors() {
					return ""
				}
				return rep.Format()
			}
			got := check(hintDecls, c.body)
			if !strings.Contains(got, "which may be the same value") || !strings.Contains(got, c.hint) || strings.Count(got, "hint: ") != 1 {
				t.Errorf("want one error with %q, got:\n%s", c.hint, got)
			}
			// The place is shown if it is what the function returns.
			if noted := strings.Contains(got, "it returns a reference to this place"); noted != (c.hint == child || c.hint == first) {
				t.Errorf("a note with the place: %v, in:\n%s", noted, got)
			}
			decls, body := hintDecls, c.fixed
			if body == "" {
				decls, body = plain.Replace(decls), c.body
			}
			if got := check(decls, body); got != "" {
				t.Errorf("following the hint should work, got:\n%s", got)
			}
		})
	}
}

// The hint to leave `scoped` out is given if the function compiles without it, and never if it doesn't. If it isn't
// clear what a variable holds, the hint isn't given.
func TestScopedNeeded(t *testing.T) {
	const unclear = "stored, reassigned"
	const leave = "hint: leave `scoped` out of the result type of `.f()`"
	for _, c := range []struct {
		name, body string
		result     string // Ref[Node] if empty
		needed     bool
	}{
		{"stored", `self.refs[0]`, "", false},
		{"stored, variable", `{ let k = self.refs[0]; k }`, "", false},
		{"stored, changed", `{ let k = self.refs[0]; k.name = "z"; k }`, "", false},
		{unclear, `{ let k = self.refs[0]; k = self.refs[1]; k }`, "", false},
		{"stored, loop", `{ for(k in self.refs): if(k.name == "k"): func <- k; self.refs[0] }`, "", false},
		{"stored, optional", `self.one?`, "?Ref[Node]", false},
		{"stored, if as", `{ if(self.one? as k): func <- k; self.refs[0] }`, "", false},
		{"stored, further", `self.refs[0].refs[0]`, "", false},
		{"stored, through a function", `same(self.refs[0])`, "", false},
		{"stored, list", `self.refs.copy()`, "[Ref[Node]]", false},
		{"stored, match", `match(self.name): when "a": self.refs[0] default: self.refs[1]`, "", false},

		{"place", `&self.kids[0]`, "", true},
		{"place, variable", `{ let k = &self.kids[0]; k }`, "", true},
		{"place, further", `{ let k = &self.kids[0]; k.refs[0] }`, "", true},
		{"place, loop", `{ for(&k in self.kids): if(k.name == "k"): func <- &k; self.refs[0] }`, "", true},
		{"place, one branch", `if(self.kids.len() > 0): &self.kids[0] else: self.refs[0]`, "", true},
		{"place, early", `{ if(self.kids.len() > 0): func <- &self.kids[0]; self.refs[0] }`, "", true},
		{"place, optional", `if(self.kids.len() > 0): &self.kids[0] else: none`, "?Ref[Node]", true},
		{"place, through a function", `same(&self.kids[0])`, "", true},
		{"place, list", `[self.refs[0], &self.kids[0]]`, "[Ref[Node]]", true},
		{"place, filled list", `{ let out = [self.refs[0]]; out.push(&self.kids[0]); out }`, "[Ref[Node]]", true},
		{"arena", `self.arena.alloc(mk("n"))`, "", true},
		{"arena, variable", `{ let n = self.arena.alloc(mk("n")); n.name = "z"; n }`, "", true},
		{"map", `self.byname.must_ref("k")`, "", true},
		{"scoped function", `self.child(0)`, "", true},
		{"place, reassigned", `{ let k = self.refs[0]; k = &self.kids[0]; k }`, "", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			result := c.result
			if result == "" {
				result = "Ref[Node]"
			}
			src := func(scoped string) string {
				use := `let q = r.f(); b.kids.clear(); let p = q`
				if result[0] == '?' {
					use = `let q? = r.f(); b.kids.clear(); let p? = q?`
				}
				return hintDecls + `
bind same = fn(r: Ref[Node]) Ref[Node]: r
bind Node.f = fn(&self) ` + scoped + result + `: ` + c.body + `
bind main = fn(): { let a = Arena.new(); let r = a.alloc(mk("r")); let b = r; ` + use + ` }
`
			}
			rep := checkSrcWithStd(t, src("scoped "))
			got := rep.Format()
			if strings.Count(got, "error: ") != 1 || !strings.Contains(got, "which may be the same value") {
				t.Fatalf("want one error of the by-field rule, got:\n%s", got)
			}
			if strings.Contains(got, leave) == (c.needed || c.name == unclear) {
				t.Errorf("`scoped` needed: %v, but got:\n%s", c.needed, got)
			}
			if without := checkSrcWithStd(t, src("")); without.HasErrors() != c.needed {
				t.Errorf("`scoped` needed: %v, but without it:\n%s", c.needed, without.Format())
			}
		})
	}
}
