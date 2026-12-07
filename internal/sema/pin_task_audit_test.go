package sema_test

import (
	"strings"
	"testing"
)

// TestPinTasksHeldOnEveryAnchor covers LOW-368 and LOW-369. A task held by a `pin` parameter
// anchor can't borrow sibling parameters, since the caller's anchor outlives them. Every `pin`
// anchor of a call holds the call's scoped closures: each `pin` parameter and a `pin` receiver.
func TestPinTasksHeldOnEveryAnchor(t *testing.T) {
	prelude := scopedClosurePreludeForAudit
	rejected := []struct {
		name, body, want string
	}{
		{"sibling_borrowed_param", `
bind go = fn(n: &int, c: pin &Crew): c.spawn(cl(): { &n += 1 })
bind main = fn(): {}`, `borrows "n", which is not declared before "c"`},
		{"sibling_read_param", `
bind go = fn(names: [string], c: pin &Crew): c.spawn(cl(): println(names[0]))
bind main = fn(): {}`, `borrows "names", which is not declared before "c"`},
		{"second_pin_param", `
bind main = fn(): {
	let a = Crew.new()
	let late = 0
	let b = Crew.new()
	spawn2(&b, &a, cl(): { &late += 1 })
}`, `borrows "late", which is not declared before "a"`},
		{"pin_receiver_after_pin_param", `
bind main = fn(): {
	let a = Crew.new()
	let late = 0
	let b = Crew.new()
	a.pair(&b, cl(): { &late += 1 })
}`, `borrows "late", which is not declared before "a"`},
	}
	for _, tc := range rejected {
		t.Run(tc.name, func(t *testing.T) {
			rep := checkSrc(prelude + tc.body)
			if !strings.Contains(rep.Format(), tc.want) {
				t.Fatalf("expected error containing %q, got:\n%s", tc.want, rep.Format())
			}
		})
	}

	// Borrowing a variable declared before every anchor holds the tasks on each anchor; a local
	// passed to a `pin` parameter next to a `scoped` task is fine (LOW-432).
	rep := checkSrc(prelude + `
bind main = fn(): {
	let names = ["x"]
	let a = Crew.new()
	let b = Crew.new()
	spawn2(&a, &b, cl(): println(names[0]))
	a.pair(&b, cl(): println(names[0]))
}`)
	if rep.HasErrors() {
		t.Fatalf("borrowing a variable declared before every anchor should be accepted:\n%s", rep.Format())
	}
}

const scopedClosurePreludeForAudit = `
define Crew struct [
	n: int,
]
bind Crew.new = fn() Crew: Crew[n: 0]
bind Crew.spawn = fn(pin &self, task: scoped own cl()): task()
bind Crew.pair = fn(pin &self, other: pin &Crew, task: scoped own cl()): task()
bind spawn2 = fn(a: pin &Crew, b: pin &Crew, task: scoped own cl()): task()
`

// TestPartialMovesCheckTheirBase covers LOW-372. Moving a field (`own b.s`) or a projection
// (`own d.underlying()`) out of an owned local applies the same checks as moving the local
// itself: not captured by a scoped closure, not already moved, not lent, not pinned.
func TestPartialMovesCheckTheirBase(t *testing.T) {
	prelude := `
define Box struct [
	s: string,
	n: int,
]
define Name string
bind take = fn(s: own string): println(s)
bind run = fn(f: scoped cl()): f()

define Shelf struct [
	items: [string],
]
define View scoped struct [
	n: int,
]
bind Shelf.view = fn(self) scoped View: View[n: self.items.len()]
`
	cases := []struct{ name, body, want string }{
		{"member_in_scoped_closure", `
bind main = fn(): {
	let b = Box[s: "x", n: 1]
	run(cl(): take(own b.s))
}`, `a scoped closure can't give away part of captured "b"`},
		{"projection_in_scoped_closure", `
bind main = fn(): {
	let d = Name("x")
	run(cl(): take(own d.underlying()))
}`, `a scoped closure can't give away part of captured "d"`},
		{"projection_after_move", `
bind main = fn(): {
	let d = Name("x")
	let e = own d
	take(own d.underlying())
	println(e.underlying())
}`, `cannot move part of "d" after "d" has already been moved`},
		{"projection_while_lent", `
define Wrap Shelf
bind main = fn(): {
	let w = Wrap(Shelf[items: ["a"]])
	let v = w.underlying().view()
	let s = own w.underlying()
	println(v.n)
	println(s.items.len())
}`, `move a part of "w"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rep := checkSrc(prelude + tc.body)
			if !strings.Contains(rep.Format(), tc.want) {
				t.Fatalf("expected error containing %q, got:\n%s", tc.want, rep.Format())
			}
		})
	}

	rep := checkSrc(prelude + `
bind main = fn(): {
	let b = Box[s: "x", n: 1]
	take(own b.s)
	let d = Name("y")
	take(own d.underlying())
}`)
	if rep.HasErrors() {
		t.Fatalf("plain partial moves should be accepted:\n%s", rep.Format())
	}
}

// TestNonScopedClosureStillGuardsPinArgs checks that LOW-432's exemption is limited to `scoped`
// params: a plain `own cl()` that may store a value is still rejected next to a pinned local.
func TestNonScopedClosureStillGuardsPinArgs(t *testing.T) {
	rep := checkSrc(scopedClosurePreludeForAudit + `
bind keep = fn(a: pin &Crew, task: own cl()): task()
bind main = fn(): {
	let a = Crew.new()
	keep(&a, cl(): println("x"))
}`)
	if !strings.Contains(rep.Format(), "cannot be passed alongside outer") {
		t.Fatalf("expected the alongside rule for a non-scoped closure, got:\n%s", rep.Format())
	}
}
