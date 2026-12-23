package sema_test

import (
	"strings"
	"testing"
)

// TestKeptClosures covers LOW-368 and LOW-369. A closure that a parameter keeps can't borrow the other
// parameters, since what the caller passed for the keeper may live longer than they do. A closure can have
// several keepers, and has to be fine for each.
func TestKeptClosures(t *testing.T) {
	prelude := keptClosurePrelude
	rejected := []struct {
		name, body, want string
	}{
		{"sibling_borrowed_param", `
bind go = fn(n: &int, c: Crew): c.spawn(cl(): { &n += 1 })
bind main = fn(): {}`, `borrows "n", so it can't be kept by "c", which lives longer than what it borrows`},
		{"sibling_read_param", `
bind go = fn(names: [string], c: Crew): c.spawn(cl(): println(names[0]))
bind main = fn(): {}`, `borrows "names", so it can't be kept by "c", which lives longer than what it borrows`},
		{"second_keeper", `
bind main = fn(): {
	let a = Crew.new()
	let late = 0
	let b = Crew.new()
	spawn2(b, a, cl(): { &late += 1 })
}`, `borrows "late", so it can't be kept by "a", which lives longer than what it borrows`},
		{"receiver_and_parameter", `
bind main = fn(): {
	let a = Crew.new()
	let late = 0
	let b = Crew.new()
	a.pair(b, cl(): { &late += 1 })
}`, `borrows "late", so it can't be kept by "a", which lives longer than what it borrows`},
	}
	for _, tc := range rejected {
		t.Run(tc.name, func(t *testing.T) {
			rep := checkSrc(prelude + tc.body)
			if !strings.Contains(rep.Format(), tc.want) {
				t.Fatalf("expected error containing %q, got:\n%s", tc.want, rep.Format())
			}
		})
	}

	rep := checkSrc(prelude + `
bind main = fn(): {
	let names = ["x"]
	let a = Crew.new()
	let b = Crew.new()
	spawn2(a, b, cl(): println(names[0]))
	a.pair(b, cl(): println(names[0]))
}`)
	if rep.HasErrors() {
		t.Fatalf("borrowing a variable declared before every keeper should be accepted:\n%s", rep.Format())
	}
}

const keptClosurePrelude = `
define Crew struct [
	n: int,
]
bind Crew.new = fn() Crew: Crew[n: 0]
bind Crew.spawn = fn(self, task: scoped own cl()): task()
bind Crew.pair = fn(self, other: Crew, task: scoped(self, other) own cl()): task()
bind spawn2 = fn(a: Crew, b: Crew, task: scoped(a, b) own cl()): task()
`

// TestPartialMovesCheckTheirBase covers LOW-372. Moving a field (`own b.s`) or a projection
// (`own d.underlying()`) out of an owned local applies the same checks as moving the local
// itself: not captured by a scoped closure, not already moved, not lent.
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
}`, `a closure can't give away part of captured "b"`},
		{"projection_in_scoped_closure", `
bind main = fn(): {
	let d = Name("x")
	run(cl(): take(own d.underlying()))
}`, `a closure can't give away part of captured "d"`},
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

// TestNonScopedClosureKept checks that LOW-432's exemption is limited to `scoped` params: a plain `own cl()`
// that borrows can't be passed next to something longer-lived that could store it.
func TestNonScopedClosureKept(t *testing.T) {
	rep := checkSrc(`
bind stash = fn(to: &[cl()], task: own cl()): to.push(own task)
bind main = fn(): {
	let keep: [cl()] = []
	{
		let a = Arena.new()
		let r = a.alloc([1])
		stash(&keep, cl(): println(r.len()))
	}
	keep[0]()
}`)
	if !strings.Contains(rep.Format(), "cannot escape into \"keep\"") {
		t.Fatalf("a kept closure that borrows should be rejected, got:\n%s", rep.Format())
	}
}

const laterDecls = `
define Later struct [ fs: raw.Cell[[cl()]], ]
bind Later.new = fn() Later: Later[fs: raw.Cell[[cl()]].new([])]
bind Later.add = fn(self, f: scoped own cl()): unsafe { (*self.fs.get()).push(own f) }
bind Later.drop = fn(&self): unsafe { for(f in *self.fs.get()): f() }
bind add_to = fn(l: Later, f: scoped(l) own cl()): l.add(own f)
bind add_both = fn(l: Later, m: Later, f: scoped(l) own cl(), g: scoped(m) own cl()): { l.add(own f); m.add(own g) }
bind fresh = fn() [string]: ["a" + "b"]
`

// A closure passed to `scoped own cl()` in a method, or to `scoped(x) own cl()`, stays with the receiver or
// with x (§7.7).
func TestClosureKeepers(t *testing.T) {
	const kept = `, so it can't be kept by "l", which lives longer than what it borrows`
	const lent = "until the end of the block of what keeps that closure"
	for _, c := range []struct{ name, body, want string }{
		{"parameter", `let x = fresh(); let l = Later.new(); add_to(l, cl(): println(x[0])); l.add(cl(): println(x.len()))`, ""},
		{"two keepers", `let x = fresh(); let l = Later.new(); let m = Later.new(); add_both(l, m, cl(): println(x[0]), cl(): println(x[0]))`, ""},
		{"change after the block", `let x = fresh(); { let l = Later.new(); add_to(l, cl(): println(x[0])) }; x.clear()`, ""},
		{"changes a variable", `let n = 0; { let l = Later.new(); add_to(l, cl(): { &n += 1 }) }; println(n)`, ""},
		{"keeper of nothing borrowed moves", `let l = { let x = fresh(); let l = Later.new(); l.add(cl(): println((own x)[0])); own l }; println(1)`, ""},
		{"reference from an earlier arena", `let a = Arena.new(); let r = a.alloc(fresh()); let l = Later.new(); l.add(cl(): println(r[0]))`, ""},

		{"later variable", `let l = Later.new(); let x = fresh(); add_to(l, cl(): println(x[0]))`, `borrows "x"` + kept},
		{"change", `let x = fresh(); let l = Later.new(); add_to(l, cl(): println(x[0])); x.clear()`, lent},
		{"change after an inner block", `let x = fresh(); let l = Later.new(); { add_to(l, cl(): println(x[0])) }; x.clear()`, lent},
		{"move", `let x = fresh(); let l = Later.new(); add_to(l, cl(): println(x[0])); let y = own x`, lent},
		{"use of a changed variable", `let n = 0; let l = Later.new(); add_to(l, cl(): { &n += 1 }); println(n)`, lent},
		{"keeper leaves the block", `let l = { let x = fresh(); let l = Later.new(); l.add(cl(): println(x[0])); own l }`, `cannot move "l": it keeps a closure passed to ` + "`.add()`"},
		{"keeper moves in its block", `let x = fresh(); let l = Later.new(); l.add(cl(): println(x[0])); let k = own l`, `cannot move "l"`},
		{"keeper in a list", `let l = [Later.new()]; let x = fresh(); l[0].add(cl(): println(x[0]))`, `borrows "x"` + kept},
		{"temporary keeper", `let x = fresh(); Later.new().add(cl(): println(x[0]))`, "can't keep a closure in a temporary value"},
		{"keeper behind a reference", `let a = Arena.new(); let x = fresh(); let l = a.alloc(Later.new()); l.add(cl(): println(x[0]))`, `borrows "x"` + kept},
		{"reference from a later arena", `let l = Later.new(); let b = Arena.new(); let r = b.alloc(fresh()); l.add(cl(): println(r[0]))`, "follows its references when it is destroyed"},
		{"reset under a kept reference", `let a = Arena.new(); let r = a.alloc(fresh()); let l = Later.new(); l.add(cl(): println(r[0])); a.reset()`, `cannot call ` + "`&self`" + ` method ` + "`reset`" + ` on "a"`},
		{"in a function, not said", `let f = fn(l: Later, f: scoped own cl()): l.add(own f); let _ = f`, `"l" keeps the closure "f" past this call, but the signature doesn't say so`},
		{"in a function, wrong keeper", `let f = fn(l: Later, m: Later, f: scoped(l) own cl()): m.add(own f); let _ = f`, `"m" keeps the closure "f" past this call`},
	} {
		runPropCase(t, c.name, laterDecls, c.body, c.want)
	}
}

func TestClosureKeeperSignatures(t *testing.T) {
	for _, c := range []struct{ name, decl, want string }{
		{"unknown", `bind f = fn(l: Later, g: scoped(m) own cl()): {}`, `there is no parameter "m" to keep the closure`},
		{"self in a function", `bind f = fn(l: Later, g: scoped(self) own cl()): {}`, "there is no `self` here to keep the closure"},
		{"twice", `bind f = fn(l: Later, g: scoped(l, l) own cl()): {}`, `"l" is listed twice`},
		{"only borrowed", `bind f = fn(l: Later, g: scoped(l) cl()): {}`, `"l" can't keep a closure that this function only borrows`},
		{"given away", `bind f = fn(l: own Later, g: scoped(l) own cl()): {}`, "can't keep the closure for the caller"},
		{"itself", `bind f = fn(l: Later, g: scoped(g) own cl()): {}`, "is a `scoped` closure, which can't keep another one"},
	} {
		t.Run(c.name, func(t *testing.T) {
			rep := checkSrc("import \"std/raw\"\n" + laterDecls + c.decl + "\nbind main = fn(): {}\n")
			if !strings.Contains(rep.Format(), c.want) {
				t.Fatalf("want %q, got:\n%s", c.want, rep.Format())
			}
		})
	}
}
