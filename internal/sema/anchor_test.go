package sema_test

import (
	"strings"
	"testing"
)

// `scoped` in signatures (§7.6): signatures that type-check, and the signature rules.

func TestAnchorSignaturesAccepted(t *testing.T) {
	rep := checkSrc(`
define Pool struct [
	n: int,
]

define Grant scoped struct [
	n: int,
]

bind Pool.take = fn(self) scoped Grant: Grant[n: self.n]

bind Pool.peek = fn(self) int: self.n

bind Pool.lend = fn(&self) scoped Grant: Grant[n: self.n]

bind take_from = fn(p: Pool) scoped(p) Grant: p.take()

define Taker interface [
	take: fn(self) scoped Grant,
]

bind use_taker[T: Taker] = fn(t: T) scoped(t) Grant: t.take()

// scoped is contextual: an ordinary name elsewhere. So is pin, which older code writes as a mode.
bind pin = fn(scoped: int) int: scoped

bind main = fn(): {
	let p = Pool[n: 0]
	println(p.take().n)
	println(take_from(p).n)
	println(use_taker(p).n)
	println(pin(2))
	let f: fn(p: Pool) scoped(p) Grant = take_from
}
`)
	if rep.HasErrors() {
		t.Fatalf("unexpected errors:\n%s", rep.Format())
	}
}

func TestAnchorSignatureRules(t *testing.T) {
	cases := []struct {
		name, src, want string
	}{
		{"scoped_result_without_anchor", `
bind f = fn(x: int) scoped int: x
bind main = fn(): {}
`, "this `scoped` result doesn't say which parameter it is borrowed from"},
		{"pin_param", `
define Pool struct [n: int]
bind f = fn(p: pin &Pool): {}
bind main = fn(): {}
`, "Lowlight has no `pin`"},
		{"pin_receiver", `
define Pool struct [n: int]
bind Pool.f = fn(pin &self): {}
bind main = fn(): {}
`, "Lowlight has no `pin`"},
		{"pin_in_function_type", `
define Pool struct [n: int]
bind f = fn(g: fn(pin &Pool)): {}
bind main = fn(): {}
`, "Lowlight has no `pin`"},
		{"scoped_param_not_closure", `
bind f = fn(g: scoped int): {}
bind main = fn(): {}
`, "a `scoped` parameter must be a closure"},
		{"pin_in_value_position", `
define Pool struct [n: int]
define Holder struct [p: pin Pool]
bind main = fn(): {}
`, "Lowlight has no `pin`"},
		{"scoped_in_value_position", `
bind main = fn(): {
	let x: scoped int = 1
}
`, "`scoped` is only valid on a parameter, a result or a struct field"},
		{"scoped_void", `
define Pool struct [n: int]
bind Pool.f = fn(self) scoped void: {}
bind main = fn(): {}
`, "`scoped void` is not a type"},
		{"interface_needs_read_only_receiver", `
define Pool struct [n: int]
bind Pool.take = fn(&self) int: self.n
define Taker interface [
	take: fn(self) scoped int,
]
bind use[T: Taker] = fn(t: &T) int: t.take()
bind main = fn(): {
	let p = Pool[n: 0]
	println(use(&p))
}
`, "Taker"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rep := checkSrc(tc.src)
			if !rep.HasErrors() || !strings.Contains(rep.Format(), tc.want) {
				t.Fatalf("expected error containing %q, got:\n%s", tc.want, rep.Format())
			}
		})
	}
}

func TestAnchorSignatureErrorReportedOncePerGenericDecl(t *testing.T) {
	rep := checkSrc(`
bind f[T] = fn(x: T) scoped int: 1
bind main = fn(): {
	let _ = f(1)
	let _ = f("a")
}
`)
	if n := strings.Count(rep.Format(), "this `scoped` result doesn't say which parameter it is borrowed from"); n != 1 {
		t.Fatalf("want the error once, got %d times:\n%s", n, rep.Format())
	}
}

// A type of the user's own that lends values gets the same rules as Arena.
const userAnchorPrelude = `
import "std/raw"

define Ticket scoped struct [
	id: int,
]

define Desk struct [
	next: int,
	log: [int],
	issued: raw.Cell[int],
]

bind Desk.new = fn() Desk: Desk[next: 0, log: [], issued: raw.Cell[int].new(0)]

bind Desk.issue = fn(self) scoped Ticket: unsafe {
	*self.issued.get() += 1
	Ticket[id: *self.issued.get()]
}

bind Desk.count = fn(self) int: self.next

bind Desk.clear = fn(&self): {
	self.next = 0
	self.log.clear()
}

bind consume = fn(d: own Desk): {}
bind touch = fn(d: &Desk): {}
`

func TestUserAnchorRulesAccepted(t *testing.T) {
	rep := checkSrc(userAnchorPrelude + `
bind issue_two = fn(d: Desk) scoped(d) Ticket: {
	d.issue()
	d.issue()
}

bind sneak = fn(d: &Desk) int: d.issue().id

bind main = fn(): {
	let desk = Desk.new()
	{
		let t = desk.issue()
		let u = issue_two(desk)
		println(t.id + u.id + desk.count())
	}
	// The block ended, so desk is no longer lent.
	desk.next = 1
	desk.log[0] = 2
	desk.clear()
	touch(&desk)
	desk = Desk.new()
	consume(own desk)
}
`)
	if rep.HasErrors() {
		t.Fatalf("unexpected errors:\n%s", rep.Format())
	}
}

func TestUserAnchorRulesRejected(t *testing.T) {
	cases := []struct {
		name, body, want string
	}{
		{"mut_method_while_lent", `
bind main = fn(): {
	let desk = Desk.new()
	let t = desk.issue()
	desk.clear()
	println(t.id)
}`, "cannot call `&self` method `clear` on \"desk\": it is borrowed by the `scoped` result of `.issue()` until the end of the block"},
		{"move_while_lent", `
bind main = fn(): {
	let desk = Desk.new()
	let t = desk.issue()
	consume(own desk)
	println(t.id)
}`, "cannot move \"desk\": it is borrowed by the `scoped` result of `.issue()` until the end of the block"},
		{"reassign_while_lent", `
bind main = fn(): {
	let desk = Desk.new()
	let t = desk.issue()
	desk = Desk.new()
	println(t.id)
}`, "cannot reassign \"desk\": it is borrowed by the `scoped` result of `.issue()` until the end of the block"},
		{"lent_to_mut_param", `
bind main = fn(): {
	let desk = Desk.new()
	let t = desk.issue()
	touch(&desk)
	println(t.id)
}`, "cannot mutably borrow \"desk\": it is borrowed by the `scoped` result of `.issue()` until the end of the block"},
		{"scoped_value_escapes_block", `
bind main = fn(): {
	let t = {
		let desk = Desk.new()
		desk.issue()
	}
	println(t.id)
}`, "cannot escape"},
		{"scoped_value_stored_outward", `
bind main = fn(): {
	let keep: [Ticket] = []
	{
		let desk = Desk.new()
		keep.push(desk.issue())
	}
	println(keep.len())
}`, "cannot escape"},
		{"mut_method_on_param", `
bind wipe = fn(d: Desk): d.clear()
bind main = fn(): {}`, "cannot call `&self` method `clear` on read-only borrowed variable \"d\""},
		{"scoped_value_returned_without_scoped_result", `
bind leak = fn(d: Desk) Ticket: d.issue()
bind main = fn(): {}`, "cannot escape"},
		{"field_assign_while_lent", `
bind main = fn(): {
	let desk = Desk.new()
	let t = desk.issue()
	desk.next = 0
	println(t.id)
}`, "cannot mutate \"desk\": it is borrowed by the `scoped` result of `.issue()` until the end of the block"},
		{"compound_assign_while_lent", `
bind main = fn(): {
	let desk = Desk.new()
	let t = desk.issue()
	desk.next += 1
	println(t.id)
}`, "cannot mutate \"desk\": it is borrowed by the `scoped` result of `.issue()` until the end of the block"},
		{"element_assign_while_lent", `
bind main = fn(): {
	let desk = Desk.new()
	let t = desk.issue()
	desk.log[0] = 5
	println(t.id)
}`, "cannot mutate \"desk\": it is borrowed by the `scoped` result of `.issue()` until the end of the block"},
		{"field_assign_into_param", `
bind wipe = fn(d: Desk): { d.next = 0 }
bind main = fn(): {}`, "cannot mutate read-only borrowed variable \"d\""},
		{"reassign_param", `
bind swap = fn(d: Desk): { d = Desk.new() }
bind main = fn(): {}`, "cannot reassign deeply immutable `bind` variable \"d\""},
		{"own_into_own_method", `
define Bag struct [items: [Bag]]
bind Bag.keep = fn(self, b: own Bag) scoped Ticket: Ticket[id: 0]
bind main = fn(): {
	let b = Bag[items: []]
	let _ = b.keep(own b)
}`, "cannot move \"b\" while it is actively borrowed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rep := checkSrc(userAnchorPrelude + tc.body)
			if !rep.HasErrors() || !strings.Contains(rep.Format(), tc.want) {
				t.Fatalf("expected error containing %q, got:\n%s", tc.want, rep.Format())
			}
		})
	}
}

// Lending (§7.6): a `scoped` result of a method lends the receiver until the end of the
// block, exclusively for `&self` and shared for `self`.
const lendPrelude = `
define View scoped struct [
	first: int,
]

define Shelf struct [
	items: [int],
]

bind Shelf.new = fn() Shelf: Shelf[items: [1, 2]]
bind Shelf.view = fn(self) scoped View: View[first: self.items[0]]
bind Shelf.view_mut = fn(&self) scoped View: View[first: self.items[0]]
bind Shelf.size = fn(self) int: self.items.len()
bind Shelf.add = fn(&self, x: int): self.items.push(x)

// A lending method may hand out a lend of its own receiver.
bind Shelf.front = fn(&self) scoped View: self.view_mut()

bind consume_shelf = fn(s: own Shelf): {}
`

func TestLendRulesAccepted(t *testing.T) {
	rep := checkSrc(lendPrelude + `
bind main = fn(): {
	let s = Shelf.new()
	{
		let v = s.view()
		let w = s.view()
		println(v.first + w.first + s.size())
	}
	{
		let v = s.front()
		println(v.first)
	}
	// Both lends ended with their blocks.
	s.add(3)
	s = Shelf.new()
	consume_shelf(own s)
}
`)
	if rep.HasErrors() {
		t.Fatalf("unexpected errors:\n%s", rep.Format())
	}
}

func TestLendRulesRejected(t *testing.T) {
	cases := []struct {
		name, body, want string
	}{
		{"read_while_exclusively_lent", `
bind main = fn(): {
	let s = Shelf.new()
	let v = s.view_mut()
	println(s.size())
	println(v.first)
}`, "cannot use \"s\": it is exclusively borrowed by the `scoped` result of `.view_mut()`"},
		{"second_exclusive_lend", `
bind main = fn(): {
	let s = Shelf.new()
	let v = s.view_mut()
	let w = s.view_mut()
	println(v.first + w.first)
}`, "exclusively borrowed"},
		{"mutate_while_shared_lent", `
bind main = fn(): {
	let s = Shelf.new()
	let v = s.view()
	s.add(1)
	println(v.first)
}`, "it is borrowed by the `scoped` result of `.view()`"},
		{"field_assign_while_shared_lent", `
bind main = fn(): {
	let s = Shelf.new()
	let v = s.view()
	s.items = []
	println(v.first)
}`, "it is borrowed"},
		{"reassign_while_shared_lent", `
bind main = fn(): {
	let s = Shelf.new()
	let v = s.view()
	s = Shelf.new()
	println(v.first)
}`, "cannot reassign \"s\""},
		{"move_while_shared_lent", `
bind main = fn(): {
	let s = Shelf.new()
	let v = s.view()
	consume_shelf(own s)
	println(v.first)
}`, "cannot move \"s\""},
		{"lent_result_escapes_block", `
bind main = fn(): {
	let s = Shelf.new()
	let v = { s.view() }
	s.add(1)
	println(v.first)
}`, "cannot escape"},
		{"lent_from_plain_param_returned", `
bind peek = fn(s: &Shelf) View: s.view_mut()
bind main = fn(): {}`, "cannot escape"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rep := checkSrc(lendPrelude + tc.body)
			if !rep.HasErrors() || !strings.Contains(rep.Format(), tc.want) {
				t.Fatalf("expected error containing %q, got:\n%s", tc.want, rep.Format())
			}
		})
	}
}

// Field-precise lending (LOW-325): lending `c.shelf` leaves the other fields of `c` free.
const fieldLendPrelude = lendPrelude + `
define Cabinet struct [
	shelf: Shelf,
	other: Shelf,
	count: int,
	label: string,
]
bind Cabinet.new = fn() Cabinet: Cabinet[shelf: Shelf.new(), other: Shelf.new(), count: 0, label: "c"]
bind Cabinet.total = fn(self) int: self.count
bind consume_cabinet = fn(c: own Cabinet): {}
bind bump = fn(n: &int): { n += 1 }
`

func TestFieldLendAccepted(t *testing.T) {
	rep := checkSrc(fieldLendPrelude + `
bind main = fn(): {
	let c = Cabinet.new()
	{
		let v = c.shelf.view_mut()
		println(c.count)
		c.count += 1
		bump(&c.count)
		c.label = "x"
		c.other.add(1)
		println(c.other.size() + c.label.len())
		let w = c.other.view_mut()
		println(v.first + w.first)
	}
	{
		let v = c.shelf.view()
		println(c.shelf.size())
		c.other.add(2)
		println(v.first)
	}
	c.shelf.add(3)
	consume_cabinet(own c)
}
`)
	if rep.HasErrors() {
		t.Fatalf("unexpected errors:\n%s", rep.Format())
	}
}

func TestFieldLendRejected(t *testing.T) {
	cases := []struct {
		name, body, want string
	}{
		{"read_lent_field", `
bind main = fn(): {
	let c = Cabinet.new()
	let v = c.shelf.view_mut()
	println(c.shelf.size())
	println(v.first)
}`, "cannot use \"c\": it is exclusively borrowed (\"c.shelf\")"},
		{"read_inside_lent_field", `
bind main = fn(): {
	let c = Cabinet.new()
	let v = c.shelf.view_mut()
	println(c.shelf.items.len())
	println(v.first)
}`, "exclusively borrowed (\"c.shelf\")"},
		{"read_whole_while_field_lent", `
bind main = fn(): {
	let c = Cabinet.new()
	let v = c.shelf.view_mut()
	println(c.total())
	println(v.first)
}`, "exclusively borrowed (\"c.shelf\")"},
		{"mutate_shared_lent_field", `
bind main = fn(): {
	let c = Cabinet.new()
	let v = c.shelf.view()
	c.shelf.add(1)
	println(v.first)
}`, "borrowed (\"c.shelf\")"},
		{"assign_inside_shared_lent_field", `
bind main = fn(): {
	let c = Cabinet.new()
	let v = c.shelf.view()
	c.shelf.items = []
	println(v.first)
}`, "borrowed (\"c.shelf\")"},
		{"move_whole_while_field_lent", `
bind main = fn(): {
	let c = Cabinet.new()
	let v = c.shelf.view()
	consume_cabinet(own c)
	println(v.first)
}`, "cannot move \"c\""},
		{"reassign_whole_while_field_lent", `
bind main = fn(): {
	let c = Cabinet.new()
	let v = c.shelf.view()
	c = Cabinet.new()
	println(v.first)
}`, "cannot reassign \"c\""},
		{"second_exclusive_lend_of_field", `
bind main = fn(): {
	let c = Cabinet.new()
	let v = c.shelf.view_mut()
	let w = c.shelf.view_mut()
	println(v.first + w.first)
}`, "exclusively borrowed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rep := checkSrc(fieldLendPrelude + tc.body)
			if !rep.HasErrors() || !strings.Contains(rep.Format(), tc.want) {
				t.Fatalf("expected error containing %q, got:\n%s", tc.want, rep.Format())
			}
		})
	}
}

// Lending `h.arena` leaves the other fields of `h` free to change.
const fieldArenaPrelude = `
define Node struct [
	value: int,
]

define Holder struct [
	arena: Arena,
	errors: [string],
	count: int,
]

bind Holder.new = fn() Holder: Holder[arena: Arena.new(), errors: [], count: 0]
bind note = fn(errs: &[string]): errs.push("noted")
bind wipe = fn(a: &Arena): a.reset()
bind consume_holder = fn(h: own Holder): {}
`

func TestFieldArenaLendAccepted(t *testing.T) {
	rep := checkSrc(fieldArenaPrelude + `
bind main = fn(): {
	let h = Holder.new()
	{
		let n = h.arena.alloc(Node[value: 1])
		h.errors.push("x")
		h.count += 1
		note(&h.errors)
		let m = h.arena.alloc(Node[value: 2])
		let _ = h.arena.alloc(h.count)
		println(n.value + m.value + h.count)
	}
	h.arena.reset()
	consume_holder(own h)
}
`)
	if rep.HasErrors() {
		t.Fatalf("unexpected errors:\n%s", rep.Format())
	}
}

func TestFieldArenaLendRejected(t *testing.T) {
	cases := []struct {
		name, body, want string
	}{
		{"mut_method_on_lent_field", `
bind main = fn(): {
	let h = Holder.new()
	let n = h.arena.alloc(Node[value: 1])
	h.arena.reset()
	println(n.value)
}`, "cannot call `&self` method `reset` on \"h\": it is borrowed (\"h.arena\") by the `scoped` result of `.alloc()` until the end of the block"},
		{"assign_lent_field", `
bind main = fn(): {
	let h = Holder.new()
	let n = h.arena.alloc(Node[value: 1])
	h.arena = Arena.new()
	println(n.value)
}`, "cannot mutate \"h\": it is borrowed (\"h.arena\") by the `scoped` result of `.alloc()` until the end of the block"},
		{"pass_lent_field_as_mut_borrow", `
bind main = fn(): {
	let h = Holder.new()
	let n = h.arena.alloc(Node[value: 1])
	wipe(&h.arena)
	println(n.value)
}`, "cannot mutably borrow \"h\": it is borrowed (\"h.arena\") by the `scoped` result of `.alloc()` until the end of the block"},
		{"reassign_root_of_lent_field", `
bind main = fn(): {
	let h = Holder.new()
	let n = h.arena.alloc(Node[value: 1])
	h = Holder.new()
	println(n.value)
}`, "cannot reassign \"h\": it is borrowed (\"h.arena\") by the `scoped` result of `.alloc()` until the end of the block"},
		{"move_root_of_lent_field", `
bind main = fn(): {
	let h = Holder.new()
	let n = h.arena.alloc(Node[value: 1])
	consume_holder(own h)
	println(n.value)
}`, "cannot move \"h\": it is borrowed (\"h.arena\") by the `scoped` result of `.alloc()` until the end of the block"},
		{"pass_whole_root_into_field_method", `
bind main = fn(): {
	let h = Holder.new()
	let n = h.arena.alloc(own h)
	println(n.count)
}`, "cannot move \"h\" while it is actively borrowed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rep := checkSrc(fieldArenaPrelude + tc.body)
			if !rep.HasErrors() || !strings.Contains(rep.Format(), tc.want) {
				t.Fatalf("expected error containing %q, got:\n%s", tc.want, rep.Format())
			}
		})
	}
}

// Regression tests for the concurrency review (LOW-327): tethering must follow non-`Ref[T]` scoped values.
const reviewPrelude = userAnchorPrelude + `
define View scoped struct [
	first: int,
]

define Shelf struct [
	items: [int],
]

bind Shelf.new = fn() Shelf: Shelf[items: [1, 2]]
bind Shelf.view = fn(self) scoped View: View[first: self.items[0]]
bind Shelf.views = fn(&self) scoped +[View, View]: +[View[first: 1], View[first: 2]]
bind Shelf.view_list = fn(self) scoped [View]: [View[first: 1]]

define Holder enum [
	held: Ticket,
	empty,
]
bind take_desk = fn(d: Desk) scoped(d) Ticket: Ticket[id: d.next]
bind Shelf.make_desk = fn(self) Desk: Desk.new()
bind Desk.issue_held = fn(self) scoped Holder: Holder.held(Ticket[id: self.next])
`

func TestReviewTetheringRejected(t *testing.T) {
	cases := []struct {
		name, body, want string
	}{
		{"lend_on_temporary", `
bind main = fn(): {
	let v = Shelf.new().view()
	println(v.first)
}`, "cannot call `.view()` on a temporary value"},
		{"read_only_method_on_temporary", `
bind main = fn(): {
	let t = Desk.new().issue()
	println(t.id)
}`, "cannot call `.issue()` on a temporary value"},
		{"param_given_temporary", `
bind main = fn(): {
	let n = take_desk(Desk.new())
	println(n.id)
}`, "this is a temporary value: it is destroyed at the end of the statement"},
		{"param_given_method_temporary", `
bind main = fn(): {
	let s = Shelf.new()
	let n = take_desk(s.make_desk())
	println(n.id)
}`, "this is a temporary value: it is destroyed at the end of the statement"},
		{"yield_from_inner_block", `
bind main = fn(): {
	let desk = Desk.new()
	let t = { desk.issue() }
	desk.clear()
	println(t.id)
}`, "cannot escape"},
		{"store_from_inner_block", `
bind main = fn(): {
	let desk = Desk.new()
	let keep: [Ticket] = []
	{
		keep.push(desk.issue())
	}
	desk.clear()
	println(keep.len())
}`, "cannot escape"},
		{"assign_from_inner_block", `
bind main = fn(): {
	let desk = Desk.new()
	let t = Ticket[id: 0]
	{
		t = desk.issue()
	}
	desk.clear()
	println(t.id)
}`, "cannot escape"},
		{"unpacked_scoped_escapes_block", `
bind main = fn(): {
	let keep = {
		let s = Shelf.new()
		let a, b = unpack s.views()
		a
	}
	println(keep.first)
}`, "cannot escape"},
		{"for_bound_scoped_escapes_block", `
bind main = fn(): {
	let keep = View[first: 0]
	{
		let s = Shelf.new()
		for(v in s.view_list()): keep = v
	}
	println(keep.first)
}`, "cannot escape"},
		{"match_bound_scoped_escapes_block", `
bind main = fn(): {
	let keep = {
		let d = Desk.new()
		match(d.issue_held()):
			when held(t): t
			default: Ticket[id: 0]
	}
	println(keep.id)
}`, "cannot escape"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rep := checkSrc(reviewPrelude + tc.body)
			if !rep.HasErrors() || !strings.Contains(rep.Format(), tc.want) {
				t.Fatalf("expected error containing %q, got:\n%s", tc.want, rep.Format())
			}
		})
	}
}

func TestReviewTetheringAccepted(t *testing.T) {
	rep := checkSrc(reviewPrelude + `
bind main = fn(): {
	let desk = Desk.new()
	{
		let t = desk.issue()
		let s = Shelf.new()
		let a, b = unpack s.views()
		let s2 = Shelf.new()
		for(v in s2.view_list()): println(v.first)
		println(t.id + a.first + b.first)
	}
	// Every dependent ended with the block above.
	desk.clear()
}
`)
	if rep.HasErrors() {
		t.Fatalf("unexpected errors:\n%s", rep.Format())
	}
}

// Borrowing types (§7.6, LOW-331): a value of a type declared `scoped` stays tethered through ordinary
// calls and constructors, while values that cannot borrow (`int`, owned copies) are free.
const borrowingPrelude = lendPrelude + `
define Wrap enum [
	held: View,
	empty,
]
define Pair struct [
	v: View,
	n: int,
]
bind id = fn(v: View) View: v
bind gid[T] = fn(x: T) T: x
bind View.twice = fn(self) View: View[first: self.first * 2]
`

func TestBorrowingTypesRejected(t *testing.T) {
	cases := []struct {
		name, body, want string
	}{
		{"through_plain_function", `
bind leak = fn() View: {
	let s = Shelf.new()
	id(s.view())
}
bind main = fn(): {}`, "cannot escape"},
		{"through_enum_constructor", `
bind leak = fn() Wrap: {
	let s = Shelf.new()
	Wrap.held(s.view())
}
bind main = fn(): {}`, "cannot escape"},
		{"through_struct_literal", `
bind leak = fn() Pair: {
	let s = Shelf.new()
	Pair[v: s.view(), n: 1]
}
bind main = fn(): {}`, "cannot escape"},
		{"through_generic_function", `
bind leak = fn() View: {
	let s = Shelf.new()
	gid(s.view())
}
bind main = fn(): {}`, "cannot escape"},
		{"through_method", `
bind main = fn(): {
	let w = {
		let s = Shelf.new()
		s.view().twice()
	}
	println(w.first)
}`, "cannot escape"},
		{"lend_of_plain_param_returned", `
bind make = fn(s: Shelf) View: s.view()
bind main = fn(): {}`, "cannot escape"},
		{"new_value_as_scoped_result", `
bind Shelf.count = fn(self) scoped int: self.items.len()
bind main = fn(): {}`, "this function lends its result, but this value is new"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rep := checkSrc(borrowingPrelude + tc.body)
			if !rep.HasErrors() || !strings.Contains(rep.Format(), tc.want) {
				t.Fatalf("expected error containing %q, got:\n%s", tc.want, rep.Format())
			}
		})
	}
}

func TestBorrowingTypesAccepted(t *testing.T) {
	rep := checkSrc(borrowingPrelude + `
bind first_of = fn() int: {
	let s = Shelf.new()
	let v = s.view()
	let n = v.first
	n + gid(v).first + id(v).twice().first
}
bind fresh = fn() View: View[first: 3]
bind pass = fn(v: View) Wrap: Wrap.held(id(v))
bind main = fn(): {
	println(first_of())
	let s = Shelf.new()
	let w = pass(s.view())
	println(fresh().first)
	match(w):
		when held(v): println(v.first)
		default: println(0)
}
`)
	if rep.HasErrors() {
		t.Fatalf("unexpected errors:\n%s", rep.Format())
	}
}

// Scoped closure parameters (§7.7, LOW-323, LOW-354): captures borrow unless a use is marked `own`;
// a use marked `&` changes the caller's variable; a closure that a method takes as `scoped own` keeps its
// borrows until the receiver's block ends.
const scopedClosurePrelude = `
import "std/raw"

define Crew struct [
	n: int,
	tag: string,
]
bind Crew.new = fn() Crew: Crew[n: 0, tag: ""]
bind Crew.spawn = fn(self, task: scoped own cl()): task()

define Part scoped struct [
	i: int,
]
define Data struct [
	items: [int],
]
bind Data.new = fn() Data: Data[items: [1, 2]]
bind Data.parts = fn(&self) scoped [Part]: [Part[i: 0], Part[i: 1]]

define Point struct [
	x: int,
]

bind run = fn(f: scoped cl()): f()
bind both = fn(a: scoped cl(), b: scoped cl()): {
	a()
	b()
}
bind add = fn(n: &int, by: int): { n += by }
bind take = fn(s: own string): println(s)

define Keeper struct [
	tasks: raw.Cell[[cl()]],
]
bind Keeper.new = fn() Keeper: Keeper[tasks: raw.Cell[[cl()]].new([])]
bind Keeper.drop = fn(&self): unsafe {
	for(t in *self.tasks.get()): t()
}
`

func TestScopedClosuresAccepted(t *testing.T) {
	rep := checkSrc(scopedClosurePrelude + `
bind bump = fn(n: &int): run(cl(): { &n += 1 })
bind forward = fn(f: scoped cl()): run(f)
bind Keeper.spawn = fn(self, task: scoped own cl()): unsafe { (*self.tasks.get()).push(own task) }

bind main = fn(): {
	let total = 0
	let names = ["a"]
	run(cl(): { &total += names.len() })
	both(cl(): { &total += 1 }, cl(): println(names[0]))
	run(cl(): add(&total, 2))
	run(cl(): { &total = 7 })
	bump(&total)
	let words: [string] = []
	run(cl(): {
		(&words).push("x")
		run(cl(): (&words).push(names[0].copy()))
	})
	let pt = Point[x: 1]
	run(cl(): { &pt.x = 2 })
	run(cl(): { (&pt).x += 1 })
	let msg = "x"
	run(cl(): println(own msg))
	let data = Data.new()
	{
		let crew = Crew.new()
		crew.spawn(cl(): { &total += 1 })
		crew.spawn(cl(): println(names[0]))
		{
			for(p in data.parts()):
				crew.spawn(cl(): println((own p).i))
		}
	}
	{
		let keeper = Keeper.new()
		keeper.spawn(cl(): { &total += 1 })
	}
	names.push("b")
	data.items.push(3)
	println(total)
	println(pt.x)
	println(words.len())
}
`)
	if rep.HasErrors() {
		t.Fatalf("unexpected errors:\n%s", rep.Format())
	}
}

func TestScopedClosuresRejected(t *testing.T) {
	cases := []struct {
		name, body, want string
	}{
		{"mark_on_plain_closure", `
bind main = fn(): {
	let t = 0
	let q = cl(): { &t += 1 }
	q()
}`, "captured variable \"t\" inside lambda"},
		{"mutate_unmarked_capture", `
bind main = fn(): {
	let t = 0
	run(cl(): { t += 1 })
}`, "captured variable \"t\" without a `&` mark"},
		{"reassign_unmarked_capture", `
bind main = fn(): {
	let t = 0
	run(cl(): { t = 1 })
}`, "captured variable \"t\" without a `&` mark"},
		{"method_on_unmarked_capture", `
bind main = fn(): {
	let xs = [1]
	run(cl(): xs.push(2))
}`, "captured variable \"xs\" without a `&` mark"},
		{"mark_on_local_assignment", `
bind main = fn(): {
	let t = 0
	&t += 1
}`, "but \"t\" isn't captured"},
		{"mark_on_local_receiver", `
bind main = fn(): {
	let xs = [1]
	(&xs).push(2)
}`, "but \"xs\" isn't captured"},
		{"own_mark_not_captured", `
bind main = fn(): {
	let s = "a"
	println((own s).len())
}`, "`(own x)` marks a variable a scoped closure takes"},
		{"give_away_capture", `
bind main = fn(): {
	let msg = "x"
	run(cl(): take(own msg))
}`, "a closure can't give away captured \"msg\""},
		{"own_and_mut_mark", `
bind main = fn(): {
	let n = 1
	run(cl(): {
		println(own n)
		&n += 1
	})
}`, "this closure both takes \"n\" (`own`) and changes it (`&`)"},
		{"nested_own_from_enclosing", `
bind main = fn(): {
	let msg = "x"
	run(cl(): run(cl(): println(own msg)))
}`, "this closure can't take \"msg\": it belongs to an enclosing closure"},
		{"two_mut_captures_one_call", `
bind main = fn(): {
	let t = 0
	both(cl(): { &t += 1 }, cl(): { &t += 2 })
}`, "cannot borrow \"t\" mutably more than once in the same call"},
		{"mut_capture_and_shared_borrow", `
bind main = fn(): {
	let xs = [1]
	both(cl(): (&xs).push(2), cl(): println(xs.len()))
}`, "cannot read or borrow \"xs\" while it is also mutably borrowed"},
		{"mut_capture_of_bind", `
bind main = fn(): {
	bind fixed = 1
	run(cl(): { &fixed += 1 })
}`, "deeply immutable `bind` variable \"fixed\""},
		{"scoped_param_returned", `
bind keep = fn(f: scoped cl()) cl(): f
bind main = fn(): {}`, "cannot escape"},
		{"scoped_param_stored", `
bind stash = fn(fs: &[cl()], f: scoped cl()): fs.push(f.copy())
bind main = fn(): {}`, "cannot escape"},
		{"scoped_param_not_closure", `
bind f = fn(x: scoped int): {}
bind main = fn(): {}`, "a `scoped` parameter must be a closure"},
		{"store_scoped_param_outside_unsafe", `
define Chest struct [tasks: [cl()]]
bind Chest.spawn = fn(&self, task: scoped own cl()): self.tasks.push(own task)
bind main = fn(): {}`, "cannot escape into \"self\""},
		{"store_scoped_param_by_assignment", `
define Chest struct [tasks: [cl()]]
bind Chest.spawn = fn(&self, task: scoped own cl()): {
	self.tasks = [own task]
}
bind main = fn(): {}`, "cannot escape into \"self\""},
		{"task_borrows_later_variable", `
bind main = fn(): {
	let crew = Crew.new()
	let late = 3
	crew.spawn(cl(): { &late += 1 })
}`, "borrows \"late\", so it can't be kept by \"crew\", which lives longer than what it borrows"},
		{"task_borrow_held_to_block_end", `
bind main = fn(): {
	let names = ["a"]
	let crew = Crew.new()
	crew.spawn(cl(): println(names[0]))
	names.push("b")
}`, "it is borrowed by a closure passed to `.spawn()` until the end of the block of what keeps that closure"},
		{"task_keeper_lent_to_its_own_block", `
bind give = fn(c: own Crew): {}
bind main = fn(): {
	let names = ["a"]
	let crew = Crew.new()
	{
		crew.spawn(cl(): println(names[0]))
	}
	give(own crew)
}`, "cannot move \"crew\": it keeps a closure passed to `.spawn()`"},
		{"moved_view_keeps_lend_to_anchor_block", `
bind main = fn(): {
	let data = Data.new()
	let crew = Crew.new()
	{
		for(p in data.parts()):
			crew.spawn(cl(): println((own p).i))
	}
	data.items.push(3)
}`, "cannot call `&self` method `push` on \"data\": it is exclusively borrowed"},
		{"moved_view_of_later_collection", `
bind main = fn(): {
	let crew = Crew.new()
	let data = Data.new()
	for(p in data.parts()):
		crew.spawn(cl(): println((own p).i))
}`, "takes \"p\", which borrows from \"data\""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rep := checkSrc(scopedClosurePrelude + tc.body)
			if !rep.HasErrors() || !strings.Contains(rep.Format(), tc.want) {
				t.Fatalf("expected error containing %q, got:\n%s", tc.want, rep.Format())
			}
		})
	}
}

// A value made from a parameter can leave the block it was made in, since the function may return it. The
// parameter then stays lent for as long (LOW-776).
func TestLentParamLeavesBlock(t *testing.T) {
	const prelude = `
define View scoped struct [ n: int, ]
define Box struct [ l: [int], n: int, ]
bind Box.view = fn(self) scoped View: View[n: self.l.len()]
bind Box.clear = fn(&self): self.l.clear()
bind yes = fn() bool: true
bind main = fn(): {}
`
	const lent = "it is borrowed by the `scoped` result of `.view()`"
	const loop = "an earlier iteration may have left it borrowed"
	for _, c := range []struct{ name, body, want string }{
		{"block", `let v = { b.view() }; b.clear(); v`, lent},
		{"assignment", `let v?: ?View = none; { v? = b.view() }; b.clear(); v? ?? b.view()`, lent},
		{"through a variable", `let v?: ?View = none; { let x = b.view(); v? = x }; b.clear(); v? ?? b.view()`, lent},
		{"push", `let v: [View] = []; if(yes()): { v.push(b.view()) }; b.clear(); v[0].copy()`, lent},
		{"if", `let v = if(yes()): b.view() else: b.view(); b.clear(); v`, lent},
		{"if with blocks", `let v = if(yes()): { b.view() } else: { b.view() }; b.clear(); v`, lent},
		{"match", `let v = match(b.n): when 0: b.view() default: { let x = b.view(); x }; b.clear(); v`, lent},
		{"label", `let v = out: { if(yes()): { let x = b.view(); out <- x }; b.view() }; b.clear(); v`, lent},
		{"list", `let v = for(i in 0..3): { let x = b.view(); <- x }; b.clear(); v[0].copy()`, lent},
		{"closure", `let f = cl(): println("x"); { let x = b.view(); f = cl(): println(x.n) }; b.clear(); f(); b.view()`, lent},
		{"next iteration", `let v?: ?View = none; for(i in 0..3): { if(v? as x): println(x.n); if(i == 1): b.clear(); v? = b.view() }; b.view()`, loop},

		{"used in the block", `{ let v = b.view(); println(v.n) }; b.clear(); b.view()`, ""},
		{"number from it", `let n = { let v = b.view(); v.n }; b.n = n; b.view()`, ""},
		{"return in a loop", `for(i in 0..3): { let v = b.view(); if(v.n > i): func <- v }; b.clear(); b.view()`, ""},
		{"result of a branch", `if(yes()): { let v = b.view(); println(v.n) }; b.n += 1; if(yes()): b.view() else: { let v = b.view(); v }`, ""},
		{"change in each iteration", `for(i in 0..3): { b.n += 1; let v = b.view(); println(v.n) }; b.view()`, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			rep := checkSrc(prelude + "bind f = fn(b: &Box) scoped(b) View: { " + c.body + " }\n")
			if c.want == "" && rep.HasErrors() || !strings.Contains(rep.Format(), c.want) {
				t.Fatalf("want %q, got:\n%s", c.want, rep.Format())
			}
		})
	}
}
