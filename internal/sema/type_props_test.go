package sema_test

import (
	"strings"
	"testing"
)

const propsPrelude = `
import "std/raw"
define Shape interface [area: fn(&self) int]
define Raw struct [p: raw.Ptr[int]]
bind Raw.area = fn(&self) int: 1
define Wrap struct [inner: [Raw]]
define Tree struct [kids: [Tree], name: string]
define RawTree struct [kids: [RawTree], raw: raw.Ptr[int]]
@unsafe_guarantee(Sendable when T: Sendable, Shareable when T: Sendable + Shareable)
define Guard[T] struct [p: raw.Ptr[T]]
@unsafe_guarantee(Sendable)
define Moves struct [p: raw.Ptr[int]]
bind nil = fn() raw.Ptr[int]: unsafe raw.null[int]()
bind run = fn(f: scoped cl() + Sendable): f()
bind many = fn(f: scoped cl() + Shareable): f()
bind local = fn(f: scoped cl()): f()
bind keep = fn(f: own cl() + Sendable): f()
bind swap = fn(s: &Shape): {}
bind send[T: Sendable] = fn(x: T): {}
bind share[T: Shareable] = fn(x: T): {}
bind noop = fn(): {}
`

func TestConcurrencyTypeProperties(t *testing.T) {
	cases := []struct{ name, decls, body, want string }{
		// Structural derivation.
		{"composites", "", "send([1]); share(#[\"a\": [1]]); send(+[1, \"a\"]); share(Tree[kids: [], name: \"\"]); send(noop); share(0..3)", ""},
		{"ptr field", "", "send(Wrap[inner: []])", "raw.Ptr[int] is never Sendable (field `p` of Raw in field `inner` of Wrap)"},
		{"recursive with ptr", "", "share(RawTree[kids: [], raw: nil()])", "type RawTree is not Shareable"},
		{"arena sendable", "", "send(Arena.new())", ""},
		{"arena not shareable", "", "share(Arena.new())", "type Arena is not Shareable"},
		{"ref", "", "let a = Arena.new()\n\tsend(a.alloc(1))", "type Ref[int] is not Sendable"},
		{"plain closure type", "", "let n = 1\n\tlet f = cl(): println(n)\n\tsend(f)", "cl() has no `+ Sendable`"},

		// Promises.
		{"claim", "", "send(Moves[p: nil()])", ""},
		{"claim is per property", "", "share(Moves[p: nil()])", "type Moves is not Shareable"},
		{"condition holds", "", "share(Guard[int][p: nil()])", ""},
		{"condition fails", "", "send(Guard[Raw][p: unsafe raw.null[Raw]()])", "is not Sendable"},
		{"condition needs both", "", "share(Guard[Moves][p: unsafe raw.null[Moves]()])", "is not Shareable"},
		{"condition needs one", "", "send(Guard[Moves][p: unsafe raw.null[Moves]()])", ""},
		{"guarantee", "@guarantee(Plain, Sendable, Shareable)\ndefine P struct [x: int]", "", ""},
		{"guarantee broken", "@guarantee(Sendable)\ndefine P struct [x: raw.Ptr[int]]", "", "P is not Sendable, as `@guarantee` promises"},
		{"guarantee plain broken", "@guarantee(Plain)\ndefine P struct [x: string]", "", "P is not Plain, as `@guarantee` promises"},
		{"guarantee generic", "@guarantee(Sendable)\ndefine P[T] struct [x: [T], y?: ?T]", "", ""},
		{"guarantee generic broken", "@guarantee(Sendable)\ndefine P[T] struct [x: T, y: raw.Ptr[T]]", "", "P[T] is not Sendable"},
		{"guarantee generic enum", "@guarantee(Sendable)\ndefine P[T] enum [a: T, b: cl()]", "", "cl() has no `+ Sendable`"},
		{"unsafe plain", "@unsafe_guarantee(Plain)\ndefine P struct [x: int]", "", "`@unsafe_guarantee(Plain)` is not allowed"},
		{"unknown property", "@guarantee(Fast)\ndefine P struct [x: int]", "", "`@guarantee` accepts"},
		{"unknown parameter", "@unsafe_guarantee(Sendable when Q: Sendable)\ndefine P[T] struct [x: T]", "", "\"Q\" is not a type parameter"},
		{"on a function", "@guarantee(Sendable)\nbind f = fn(): {}", "", "@guarantee can only be applied to"},

		// Suffixes.
		{"on int", "bind f = fn(x: int + Sendable): {}", "", "can only be added to a `cl` type or an interface"},
		{"on fn", "bind f = fn(x: fn() + Sendable): {}", "", "drop the suffix"},
		{"on optional", "bind f = fn(x: ?cl() + Sendable): {}", "", "`?(cl() + Sendable)`"},
		{"on return type", "bind f = fn(x: int) Shape + Sendable: Raw[p: nil()]", "", "needs parentheses"},
		{"interface contents", "", "let s: Shape + Sendable = Raw[p: nil()]", "type Raw is not Sendable (required by Shape + Sendable)"},
		{"interface drops", "define N struct [n: int]\nbind N.area = fn(&self) int: 1", "let s: Shape + Sendable = N[n: 1]\n\tlet d: Shape = own s", ""},
		{"never added", "", "let s: Shape = Raw[p: nil()]\n\tlet d: Shape + Sendable = own s", "Shape"},
		{"mutable borrow is invariant", "define N struct [n: int]\nbind N.area = fn(&self) int: 1", "let s: Shape + Sendable = N[n: 1]\n\tswap(&s)", "mutable borrows are invariant"},
		{"list is invariant", "bind f = fn(x: [cl()]): {}", "let xs: [cl() + Sendable] = []\n\tf(xs)", "type mismatch"},

		// An atomic pointer can be shared: following what it holds needs `unsafe` anyway.
		{"atomic pointer", "import \"std/sync\"", "let p = sync.Atomic[raw.Ptr[int]].new(nil())\n\tshare(p)\n\tsend(own p)", ""},
		{"atomic bool", "import \"std/sync\"", "let p = sync.Atomic[bool].new(true)\n\tshare(p)\n\tsend(own p)", ""},
		{"atomic of a resource", "import \"std/sync\"\ndefine A struct [a: sync.Atomic[[Raw]]]\nbind f = fn(x: A): share(x)", "", "is not Shareable"},

		// Top-level constants.
		{"top ptr", "bind P: raw.Ptr[int] = unsafe raw.null[int]()", "", "top-level `bind` \"P\" must be Shareable"},
		{"top closure", "bind H: cl() = noop", "", "write the type as `cl() + Shareable`"},
		{"top shareable closure", "bind H: cl() + Shareable = noop", "", ""},
	}
	for _, tc := range cases {
		runPropCase(t, tc.name, tc.decls, tc.body, tc.want)
	}
}

// A closure passed to a `+ Sendable` / `+ Shareable` parameter may run on other threads, so its
// captures are checked at the call (§21.4). One without the suffix is not checked.
func TestConcurrencyClosureParameterCaptures(t *testing.T) {
	cases := []struct{ name, decls, body, want string }{
		{"read shareable", "", "let xs = [1]\n\trun(cl(): println(xs.len()))\n\tmany(cl(): println(xs.len()))", ""},
		{"read needs shareable", "", "let a = Arena.new()\n\trun(cl(): println(a.used()))", "it borrows \"a\", and Arena is not Shareable"},
		{"change needs sendable only", "", "let m = Moves[p: nil()]\n\trun(cl(): { &m = Moves[p: nil()] })", ""},
		{"change not sendable", "", "let m = Raw[p: nil()]\n\trun(cl(): { &m = Raw[p: nil()] })", "Raw is not Sendable"},
		{"shareable can't change", "", "let n = 0\n\tmany(cl(): { &n += 1 })", "can't be Shareable: it changes captured variable \"n\""},
		{"copied plain", "", "let p = nil()\n\trun(cl(): { let _ = p })", "it copies \"p\", and raw.Ptr[int] is not Sendable"},
		{"moved", "", "let w = Wrap[inner: []]\n\tkeep(cl(): println(w.inner.len()))", "it moves \"w\", and Wrap is not Sendable"},
		{"nested capture", "", "let w = Wrap[inner: []]\n\trun(cl(): local(cl(): println(w.inner.len())))", "it borrows \"w\", and Wrap is not Shareable"},
		{"captured closure", "bind f = fn(g: scoped cl()): run(cl(): g())", "", "cl() is not Shareable"},
		{"no suffix is unchecked", "", "let w = Wrap[inner: []]\n\tlet n = 0\n\tlocal(cl(): { &n += w.inner.len() })", ""},
		{"can't forward without suffix", "bind f = fn(g: scoped cl()): run(g)", "", "argument 1 expects `cl() + Sendable`"},
		{"forward with suffix", "bind f = fn(g: scoped cl() + Sendable): run(g)", "", ""},
		{"forward to fewer", "bind f = fn(g: scoped cl() + Sendable + Shareable): {\n\tmany(g)\n\tlocal(g)\n}", "", ""},
		{"sendable isn't shareable", "bind f = fn(g: scoped cl() + Sendable): many(g)", "", "argument 1 expects `cl() + Shareable`"},
		{"function", "", "run(noop)\n\tmany(noop)\n\tkeep(noop)", ""},
		{"generic", "bind both[A: Sendable] = fn(a: scoped cl() A + Sendable) A: a()", "let x = 2\n\tprintln(both(cl() int: x) + 1)", ""},
		{"generic result", "bind both[A: Sendable] = fn(a: scoped cl() A + Sendable) A: a()", "let _ = both(cl() Raw: Raw[p: nil()])", "type Raw is not Sendable (required by both)"},
	}
	for _, tc := range cases {
		runPropCase(t, tc.name, tc.decls, tc.body, tc.want)
	}
}

// runPropCase checks a program, expecting an error containing want, or none if it is empty.
func runPropCase(t *testing.T, name, decls, body, want string) {
	t.Run(name, func(t *testing.T) {
		rep := checkSrc(propsPrelude + decls + "\nbind main = fn(): {\n\t" + body + "\n}\n")
		if want == "" {
			if rep.HasErrors() {
				t.Fatalf("unexpected errors:\n%s", rep.Format())
			}
		} else if !strings.Contains(rep.Format(), want) {
			t.Fatalf("expected error containing %q, got:\n%s", want, rep.Format())
		}
	})
}

// Whether threads can share a ThreadLocal depends on what its function captures, not on its values: each
// thread makes and destroys its own.
func TestThreadLocalProps(t *testing.T) {
	decls := `
@unsafe_guarantee(Shareable)
define Bound struct [_p: raw.Ptr[int], n: int]
bind Bound.drop = fn(&self): {}
bind shared[T: Sendable + Shareable] = fn(x: T): {}
`
	runPropCase(t, "the thread that destroys it destroys what is captured", decls,
		`let b = Bound[_p: unsafe raw.null[int](), n: 7]; let _ = raw.ThreadLocal[int].new(cl() int: b.n)`,
		`this closure can't be Sendable: it moves "b", and Bound is not Sendable`)
	runPropCase(t, "values that can't be shared", decls, `shared(raw.ThreadLocal[Arena].new(cl(): Arena.new()))`, "")
}
