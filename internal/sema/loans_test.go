package sema_test

import (
	"path/filepath"
	"strings"
	"testing"

	"lowlight/internal/diag"
	"lowlight/internal/format"
	"lowlight/internal/sema"
)

const loanDecls = `
define Tag struct [ text: string, ]
define User struct [ name: string, tags: [Tag], age: int, ]
define Dir struct [ owner: User, users: [User], count: int, ]
define Keep struct [ u?: ?User, us: [User], ]
bind Dir.total_pair = fn(self) scoped +[int, int]: PAIR
bind PAIR = +[1, 2]
bind Tag.drop = fn(&self): println("-")
bind Tag.copy = fn(self) Tag: Tag[text: self.text.copy()]
bind User.copy = fn(self) User: User[name: self.name.copy(), tags: self.tags.copy(), age: 1]
bind User.rename = fn(&self, n: string): { self.name = n.copy() }
bind mk = fn() Dir: Dir[owner: User[name: "a".copy(), tags: [], age: 1], users: [], count: 0]
bind Dir.owner_of = fn(self) scoped User: self.owner
bind Dir.first = fn(self) scoped ?User: if(self.users.len() > 0): self.users[0]
bind Dir.total = fn(self) scoped int: self.count
bind Dir.opt = fn(self) scoped ?int: self.count
bind Dir.fresh_int = fn(&self) scoped int: self.count
bind Dir.touch = fn(&self) int: { self.count += 1; self.users.clear(); 1 }
bind Dir.fresh = fn(&self) scoped User: { self.count += 1; self.owner }
bind show = fn(u: User, n: int): println(u.name)
bind take = fn(u: own User): println(u.name)
bind takei = fn(u: own int): println(u)
bind edit = fn(u: &User): { u.age = 2 }
bind call_it = fn(f: cl()): f()
bind srun = fn(f: scoped cl()): f()
bind Dir.all = fn(self) scoped [User]: self.users
bind Dir.with = fn(&self, u: User): { self.users.clear(); println(u.name) }
bind two = fn(a: string, n: int): println(a)
bind two_mut = fn(a: User, b: &Dir): b.users.clear()
bind User.vtags = fn(self) scoped Ref[[Tag]]: unsafe raw.ref_at(raw.addr_of(self.tags))
bind User.scan = fn(self) scoped W: W[u: self.tags.len()]
bind h = fn(u: User) scoped(u) Ref[[Tag]]: u.vtags()
define W scoped struct [ u: int, ]
define E enum [ a: User, b, ]
define H struct [ e: E, ]
bind H.get = fn(self) scoped E: self.e
bind H.reset = fn(&self): { self.e = E.b }
`

// What a caller can do with a value that a function only lends (section 6.1 of design/references.md).
func TestLoanUses(t *testing.T) {
	for _, c := range []struct{ name, body, want string }{
		{`view of temp loan`, `let v = mk().owner_of().vtags(); println(v.len())`, "cannot call `.vtags()` on a temporary value: it is destroyed at the end of the statement while its `scoped` result may still be live"},
		{`scoped struct from a loan`, `let v = d.owner_of().scan(); d.touch(); println(v.u)`, "it is borrowed by the `scoped` result"},
		{`struct of loan arg`, `println(d.owner_of().scan().u); d.count = 1`, ``},
		{`struct of loan arg, kept`, `let v = d.owner_of().scan(); d.count = 1; println(v.u)`, "it is borrowed by the `scoped` result"},
		{`reference from a field`, `let v = d.owner.vtags(); println(v.len())`, ``},
		{`reference from a loan`, `let v = h(d.owner_of()); println(v.len())`, ``},
		{`change under a reference from a loan`, `let v = h(d.owner_of()); d.touch(); println(v.len())`, "it is borrowed"},
		{`let with a slice copies`, `let v = d.owner_of().tags[0..]; d.touch(); println(v.len())`, ``},
		{`slice of a temporary copies`, `let v = mk().owner_of().tags[0..]; println(v.len())`, ``},
		{`inside a scoped closure`, `srun(cl(): println(d.owner_of().name)); d.touch()`, ``},
		{`addr_of`, `let p = unsafe raw.addr_of(d.owner_of()); println(1)`, "cannot take the address of `d.owner_of()`, which is only lent"},
		{`result of a closure`, `let f = cl(x: Dir) User: x.owner_of()`, "`x.owner_of()` is lent, not given"},
		{`inferred result of a closure`, `let f = cl(x: Dir): x.owner_of(); println(f(d).age)`, "`x.owner_of()` is lent, not given"},
		{`plain result of a closure`, `let f = cl(x: Dir): x.total(); println(f(d)); d.touch()`, ``},
		{`two loans`, `show(d.owner_of(), d.owner_of().age)`, ``},
		{`two exclusive loans`, `show(d.fresh(), d.fresh().age)`, `while it is borrowed`},
		{`copy pushed into the source`, `d.users.push(d.owner_of().copy())`, ``},
		{`loan assigned to the source`, `d.owner = d.owner_of().copy(); d.count = d.total(); d.touch()`, ``},
		{`mut arg`, `two_mut(d.owner_of(), &d)`, `while it is borrowed`},
		{`mut recv`, `d.with(d.owner_of())`, `while it is also mutably borrowed`},
		{`mut recv elem`, `d.with(d.users[0])`, `while it is also mutably borrowed`},
		{`alias for`, `for(t in d.owner_of().tags): { d.owner.tags.clear(); println(t.text) }`, `while it is borrowed`},
		{`alias if`, `if(d.first() as u): { d.owner.tags.clear(); println(u.name) }`, `while it is borrowed`},
		{`alias arg`, `two(d.owner_of().name, { d.owner.name = "z".copy(); 1 })`, `while it is borrowed`},
		{`alias arg elem`, `two(d.owner_of().tags[0].text, { d.owner.tags.clear(); 1 })`, `while it is borrowed`},
		{`change field`, `d.owner_of().age = 2`, "cannot mutate `d.owner_of()`, which is only lent"},
		{`mut method`, `d.owner_of().rename("x")`, "cannot call `&self` method `rename` on `d.owner_of()`, which is only lent"},
		{`mut method deep`, `d.owner_of().tags.push(Tag[text: "x".copy()])`, "cannot call `&self` method `push` on `d.owner_of()`, which is only lent"},
		{`pass &`, `edit(&d.owner_of())`, "cannot mutably borrow `d.owner_of()`, which is only lent"},
		{`pass own`, `take(d.owner_of())`, "`d.owner_of()` is lent, not given"},
		{`pass own marked`, `take(own d.owner_of())`, "`d.owner_of()` is lent, not given"},
		{`pass own int`, `takei(d.total()); d.touch()`, ``},
		{`let`, `let u = d.owner_of()`, "`d.owner_of()` is lent, not given"},
		{`let int`, `let n = d.total(); d.touch(); println(n)`, ``},
		{`let scoped int`, `let scoped n = d.total(); d.touch(); println(n)`, `here: it is borrowed by "n"`},
		{`let int of a temporary`, `let n = mk().total(); println(n)`, ``},
		{`let int of a & method`, `let n = d.fresh_int(); d.touch(); println(n)`, ``},
		{`let typed int`, `let n: ?int = d.total(); d.touch(); println(n? ?? 0)`, "must"},
		{`let ?int`, `let n? = d.opt(); d.touch(); println(n? ?? 0)`, ``},
		{`let tuple`, `let p = d.total_pair(); d.touch(); println(p.0)`, ``},
		{`unpack plain`, `let a, b = unpack d.total_pair(); d.touch(); println(a + b)`, ``},
		{`store int`, `let k = [d.total()]; k.push(d.total()); let m = #["a": d.total()]; d.touch(); println(k.len() + m.len())`, ``},
		{`int from a block`, `show(d.owner, { d.total() }); let n = if(d.count > 0): d.total() else: 2; d.touch(); println(n)`, ``},
		{`collect int`, `let xs = for(i in 0..2): d.total(); d.touch(); println(xs.len())`, ``},
		{`let _`, `let _ = d.owner_of()`, "leave out `let _ =`: there is nothing to throw away"},
		{`let scoped _`, `let scoped _ = d.owner_of()`, "leave out `let scoped _ =`: nothing would use what it borrows"},
		{`let scoped _ part`, `let scoped _ = d.owner.name`, "leave out `let scoped _ =`: nothing would use what it borrows"},
		{`let ?? int`, `let n = d.opt() ?? 0; println(n)`, ``},
		{`let ?? unwind`, `let n = d.opt() ?? func <-; d.touch(); println(n)`, ``},
		{`let ?? unwind, resource`, `let u = d.first() ?? func <-; println(u.name)`, "`d.first()` is lent, not given"},
		{`let opt`, `let u? = d.first()`, "`d.first()` is lent, not given"},
		{`bind`, `bind u = d.owner_of()`, "`d.owner_of()` is lent, not given"},
		{`let part`, `let s = d.owner_of().name`, "or `let scoped s = ...` to borrow it"},
		{`assign`, `let k = d.owner.copy(); k = d.owner_of()`, "`d.owner_of()` is lent, not given"},
		{`assign int`, `let k = 1; k = d.total(); d.touch(); println(k)`, ``},
		{`store field`, `let k = Keep[u?: d.owner_of(), us: []]`, "`d.owner_of()` is lent, not given"},
		{`store list`, `let k = [d.owner_of()]`, "`d.owner_of()` is lent, not given"},
		{`push`, `let k: [User] = []; k.push(d.owner_of())`, "`d.owner_of()` is lent, not given"},
		{`unpack`, `let a, b = unpack +[d.owner_of(), 1]`, "`d.owner_of()` is lent, not given"},
		{`block result`, `show({ d.owner_of() }, 1)`, "`d.owner_of()` is lent, not given"},
		{`if result`, `show(if(true): d.owner_of() else: d.owner_of(), 1)`, "`d.owner_of()` is lent, not given"},
		{`collect`, `let xs = for(i in 0..2): d.owner_of()`, "`d.owner_of()` is lent, not given"},
		{`arg while lent`, `show(d.owner_of(), d.touch())`, `while it is borrowed`},
		{`arg part while lent`, `show(d.owner_of(), { d.users.clear(); 1 })`, `while it is borrowed`},
		{`if as body`, `if(d.first() as u): { d.touch(); println(u.name) }`, `while it is borrowed`},
		{`if as else`, `if(d.first() as u): println(u.name) else: d.touch()`, ``},
		{`if as &`, `if(d.first() as &u): println(u.name)`, "cannot mutably unwrap `d.first()`, which is only lent"},
		{`if cond`, `if(d.owner_of().age > 0): d.touch()`, ``},
		{`for body`, `for(u in d.all()): { d.touch(); println(u.name) }`, `while it is borrowed`},
		{`for &`, `for(&u in d.all()): { u.age = 1 }`, "cannot mutably iterate over `d.all()`, which is only lent"},
		{`bind scoped`, `bind scoped u = d.owner_of()`, "only `let` takes `scoped` in a variable declaration"},
		{`temp`, `println(mk().owner_of().name)`, ``},
		{`temp if`, `if(mk().first() as u): println(u.name)`, ``},
		{`lent in interp`, `println("${d.owner_of().name}")`, ``},
		{`compare`, `println(d.owner_of().name == "a"); println(d.total() < 3); d.touch()`, ``},
		{`compound`, `d.total() += 1`, "cannot mutate `d.total()`, which is only lent"},
		{`for collected copy`, `let xs = for(i in 0..2): d.owner_of().copy(); println(xs.len())`, ``},
		{`field int`, `let n = d.owner_of().age; println(n)`, ``},
		{`lent int arith`, `let n = d.total() + 1; println(n)`, ``},
		{`?? own right`, `let u = d.first() ?? mk().owner`, "`d.first()` is lent, not given"},
		{`?? loan right`, `show(d.first() ?? d.owner_of(), 1)`, "`d.first()` is lent, not given"},
		{`loop`, `for(i in 0..3): { println(d.owner_of().name); d.touch() }`, ``},
	} {
		runPropCase(t, c.name, loanDecls, "let d = mk()\n\t"+c.body+"\n\tprintln(d.count)", c.want)
	}
}

// `let scoped` borrows until the end of the block (section 6.2).
func TestLoanVariables(t *testing.T) {
	for _, c := range []struct{ name, body, want string }{
		{`reference from a loan variable`, `let scoped u = d.owner_of(); let v = u.vtags(); println(v.len())`, ``},
		{`change under a reference from a loan variable`, `let scoped u = d.owner_of(); let v = u.vtags(); d.touch(); println(v.len())`, "here"},
		{`reference from a loan variable leaves the block`, `let v = d.owner.vtags(); { let e = mk(); let scoped u = e.owner_of(); v = u.vtags() }; println(v.len())`, "escape"},
		{`scoped lit mut`, `let scoped u = d.owner_of(); srun(cl(): println(d.touch())); println(u.name)`, "without a `&` mark"},
		{`alias let scoped`, `let scoped t = d.owner_of().tags; d.owner.tags.clear(); println(t.len())`, `here: it is borrowed by "t"`},
		{`alias let scoped elem`, `let scoped t = d.owner_of().tags[0]; d.owner.tags.clear(); println(t.text)`, `here: it is borrowed by "t"`},
		{`closure capture`, `let scoped u = d.owner_of(); call_it(cl(): println(u.name))`, `lambda cannot capture "u", which is lent by "d"`},
		{`scoped closure`, `let scoped u = d.owner_of(); srun(cl(): println(u.name))`, ``},
		{`change var`, `let scoped u = d.owner_of(); u.age = 2`, `cannot mutate "u", which is lent by "d"`},
		{`mut var`, `let scoped u = d.owner_of(); u.rename("x")`, "cannot call `&self` method `rename` on \"u\", which is lent by \"d\""},
		{`reassign var`, `let scoped u = d.owner_of(); u = d.owner_of()`, "cannot reassign \"u\": a `let scoped` variable borrows one value"},
		{`move var`, `let scoped u = d.owner_of(); take(own u)`, `cannot move "u", which is lent by "d", into an owned value`},
		{`store var`, `let scoped u = d.owner_of(); let k = [u]`, `cannot move "u", which is lent by "d", into an owned value`},
		{`edit var`, `let scoped u = d.owner_of(); edit(&u)`, `cannot mutably borrow "u", which is lent by "d"`},
		{`change source`, `let scoped u = d.owner_of(); d.touch(); println(u.name)`, `here: it is borrowed by "u"`},
		{`change source field`, `let scoped u = d.owner_of(); d.count = 2; println(u.name)`, `here: it is borrowed by "u"`},
		{`replace source`, `let scoped u = d.owner_of(); d = mk(); println(u.name)`, `here: it is borrowed by "u"`},
		{`move source`, `let scoped u = d.owner_of(); let e = own d; println(u.name)`, `here: it is borrowed by "u"`},
		{`move source field`, `let scoped u = d.owner_of(); let e = own d.owner; println(u.name)`, `here: it is borrowed by "u"`},
		{`a place`, `let scoped u = d.users[0]; d.users.clear(); println(u.name)`, `here: "d.users[..]" is borrowed by "u"`},
		{`a place, other field changed`, `let scoped u = d.owner; d.users.clear(); d.count = 3; println(u.name)`, ``},
		{`part of a loan`, `let scoped t = d.owner_of().tags[0]; d.touch(); println(t.text)`, `here: it is borrowed by "t"`},
		{`exclusive read`, `let scoped u = d.fresh(); println(d.count); println(u.name)`, `here: it is borrowed by "u"`},
		{`ends with block`, `{ let scoped u = d.owner_of(); println(u.name) }; d.touch()`, ``},
		{`let scoped new`, `let scoped u = mk()`, "`let scoped` needs a value that belongs to something else"},
		{`let scoped lit`, `let scoped u = 5`, "`let scoped` needs a value that belongs to something else"},
		{`let scoped temp`, `let scoped u = mk().owner_of()`, `belongs to a temporary value`},
		{`let scoped temp field`, `let scoped u = mk().owner`, "`let scoped` needs a value that belongs to something else"},
		{`let scoped ??`, `let scoped u = d.first() ?? d.owner_of(); println(u.name)`, ``},
		{`let scoped ?? panic`, `let scoped u = d.first() ?? panic("x"); println(u.name)`, ``},
		{`let scoped ?? new`, `let scoped u = d.first() ?? mk().owner; println(u.name)`, "`let scoped` needs a value that belongs to something else"},
		{`let scoped ?? held`, `let e = mk(); let scoped u = d.first() ?? e.owner; e.touch(); println(u.name)`, `here: "e.owner" is borrowed by "u"`},
		{`let scoped ?? held left`, `let e = mk(); let scoped u = d.first() ?? e.owner; d.touch(); println(u.name)`, `here: it is borrowed by "u"`},
		{`unpack`, `let scoped a, b = unpack d.total_pair(); println(a)`, "`let scoped` borrows one value, so it can't unpack a tuple"},
		{`tuple`, `let scoped p = d.total_pair(); println(p.0)`, ``},
		{`loop let`, `for(i in 0..3): { { let scoped u = d.owner_of(); println(u.name) }; d.touch() }`, ``},
		{`var kept in loop`, `let k? : ?User = none; for(i in 0..3): { let scoped u = d.owner_of(); k? = u }`, `cannot move "u", which is lent by "d", into an owned value`},
	} {
		runPropCase(t, c.name, loanDecls, "let d = mk()\n\t"+c.body+"\n\tprintln(d.count)", c.want)
	}
}

// What a lending function may return, and who may return a loan (section 6.3).
func TestLendingFunctions(t *testing.T) {
	for _, c := range []struct{ name, decls, want string }{
		{`mut param`, `bind f = fn(x: &Dir): { let scoped u = x.owner_of(); x.touch(); println(u.name) }`, `here: it is borrowed by "u"`},
		{`read param`, `bind f = fn(x: Dir): { let scoped u = x.owner_of(); println(u.name) }`, ``},
		{`self`, `bind Dir.f = fn(&self): { let scoped u = self.owner_of(); self.touch(); println(u.name) }`, `here: it is borrowed by "u"`},
		{`inferred result`, `bind f = fn(x: Dir): x.owner_of()`, "`x.owner_of()` is lent, not given"},
		{`return`, `bind f = fn(d: Dir) User: d.owner_of()`, "`d.owner_of()` is lent, not given"},
		{`return early`, `bind f = fn(d: Dir) User: { func <- d.owner_of() }`, "`d.owner_of()` is lent, not given"},
		{`return method`, `bind Dir.f = fn(self) User: self.owner_of()`, "`self.owner_of()` is lent, not given"},
		{`return int`, `bind Dir.f = fn(self) int: self.total()`, ``},
		{`return int early`, `bind Dir.f = fn(self) int: { func <- self.total() }`, ``},
		{`lend int on`, `bind Dir.f = fn(self) scoped int: self.total()`, ``},
		{`return part`, `bind Dir.f = fn(self) string: self.owner_of().name`, `cannot move Resource field "name" (type string) out of struct`},
		{`escape var`, `bind f = fn(d: Dir) User: { let scoped u = d.owner_of(); u }`, `cannot move "u", which is lent by "d", into an owned value`},
		{`lend new`, `bind Dir.f = fn(self) scoped User: mk().owner.copy()`, `this function lends its result, but this value is new`},
		{`lend local`, `bind Dir.f = fn(self) scoped User: { let x = mk(); x.owner }`, `"x" is destroyed when the function returns, so it can't be lent`},
		{`lend local loan`, `bind Dir.f = fn(self) scoped User: { let x = mk(); x.owner_of() }`, `"x" is destroyed when the function returns, so it can't be lent`},
		{`lend other`, `bind Dir.f = fn(self, o: Dir) scoped User: o.owner`, "the result is borrowed from `self`, but this value belongs to \"o\""},
		{`lend other loan`, `bind Dir.f = fn(self, o: Dir) scoped User: { let scoped u = o.owner_of(); u }`, "the result is borrowed from `self`, but this value belongs to \"o\""},
		{`lend other loop`, `bind Dir.f = fn(self, o: Dir) scoped ?User: { for(u in o.users): func <- u; none }`, "the result is borrowed from `self`, but this value belongs to \"o\""},
		{`lend early`, `bind Dir.f = fn(self, o: Dir) scoped User: { if(true): func <- o.owner; self.owner }`, "the result is borrowed from `self`, but this value belongs to \"o\""},
		{`lend loop`, `bind Dir.f = fn(self) scoped ?User: { for(u in self.users): func <- u; none }`, ``},
		{`lend by label`, `bind Dir.f = fn(self, o: Dir) scoped ?User: x: { if(true): x <- self.users[0]; none }`, ``},
		{`lend by label, other source`, `bind Dir.f = fn(self, o: Dir) scoped ?User: x: { if(true): x <- o.users[0]; none }`, "the result is borrowed from `self`, but this value belongs to \"o\""},
		{`iface own self`, `define I interface [ f: fn(own self) scoped User, ]`, "a `scoped` result is borrowed from `self`, but this method takes `self` away with `own`"},
		{`return loan var part`, `bind Dir.f = fn(self) scoped string: { let scoped u = self.owner_of(); u.name }`, ``},
		{`return var part own`, `bind Dir.f = fn(self) string: { let scoped u = self.owner_of(); u.name }`, `cannot move Resource field "name" (type string) out of struct`},
		{`lend ?? other`, `bind Dir.f = fn(self, o: Dir) scoped User: self.first() ?? o.owner`, "the result is borrowed from `self`, but this value belongs to \"o\""},
		{`lend ?? new`, `bind Dir.f = fn(self) scoped User: self.first() ?? mk().owner`, `this function lends its result, but this value is new`},
		{`lend ??`, `bind Dir.f = fn(self) scoped User: self.first() ?? self.owner`, ``},
		{`match arm changes source`, `bind g = fn(h: &H): match(h.get()):
	when a(u): { h.reset(); println(u.name) }
	default: println(0)`, `while it is borrowed`},
		{`match arm`, `bind g = fn(h: &H): match(h.get()):
	when a(u): println(u.name)
	default: println(0)`, ``},
		{`match arm gives it away`, `bind g = fn(h: &H) User: match(h.get()):
	when a(u): u
	default: mk().owner.copy()`, `cannot move borrowed variable "u" into an owned value`},
		{`match own`, `bind g = fn(h: &H) User: match(own h.get()):
	when a(own u): u
	default: mk().owner.copy()`, "`h.get()` is lent, not given"},
		{`match mut`, `bind g = fn(h: &H): match(h.get()):
	when a(&u): u.rename("q")
	default: println(0)`, "cannot mutably destructure `h.get()`, which is only lent"},
		{`lend sum`, `bind Dir.f = fn(self) scoped int: self.count + 1`, `this function lends its result, but this value is new`},
		{`lend interp`, `bind Dir.f = fn(self) scoped string: "${self.count}"`, `this function lends its result, but this value is new`},
		{`lend copy`, `bind Dir.f = fn(self) scoped User: self.owner.copy()`, `this function lends its result, but this value is new`},
		{`no source`, `bind f = fn(d: Dir) scoped User: d.owner`, "this `scoped` result doesn't say which parameter it is borrowed from"},
		{`own self`, `bind Dir.f = fn(own self) scoped User: self.owner`, "a `scoped` result is borrowed from `self`, but this method takes `self` away with `own`"},
	} {
		runPropCase(t, c.name, loanDecls+c.decls, "", c.want)
	}
}

const sourceDecls = `
define User struct [ name: string, age: int, ]
define Dir struct [ owner: User, users: [User], ]
define View scoped struct [ at: [User], ]
define E enum [ a: User, b: User, ]
bind User.copy = fn(self) User: user(self.name)
bind user = fn(name: string) User: User[name: name.copy(), age: 1]
bind mk = fn() Dir: Dir[owner: user("owner"), users: [user("a"), user("b")]]
bind longest = fn(a: string, b: string) scoped(a, b) string: if(a.len() >= b.len()): a else: b
bind older = fn(a: User, b: User) scoped(a, b) User: if(a.age >= b.age): a else: b
bind first = fn(us: [User]) scoped(us) ?User: if(us.len() > 0): us[0]
bind pick[T] = fn(a: T, b: T, l: bool) scoped(a, b) T: if(l): a else: b
bind owner = fn(d: Dir) scoped(d) User: d.owner
bind fresh = fn(d: &Dir) scoped(d) User: { d.owner.age += 1; d.owner }
bind view = fn(us: [User]) scoped(us) View: View[at: []]
bind Dir.either = fn(self, o: User) scoped(self, o) User: older(self.owner, o)
bind Dir.other = fn(self, o: User) scoped(o) User: o
bind name_of = fn(r: Ref[User]) scoped(r) string: r.name
bind show = fn(u: User): println(u.name)
bind take = fn(u: own User): println(u.name)
bind both = fn(u: User, n: int): show(u)
bind both_mut = fn(u: User, n: &User): { n.age = 3; show(u) }
define Chooser interface [ choose: fn(self, o: User) scoped(self, o) User, ]
bind Dir.choose = fn(self, o: User) scoped(self, o) User: older(self.owner, o)
`

// `scoped(a, b) T` names the parameters that a result is borrowed from (section 5 of
// design/references.md). Each of them is held as the receiver of a `scoped T` method is.
func TestLoanSources(t *testing.T) {
	const vars = "let d = mk(); let x = user(\"x\"); let y = user(\"yy\"); "
	for _, c := range []struct{ name, body, want string }{
		{"temporaries", "show(older(user(\"t\"), user(\"u\"))); if(first([user(\"t\")]) as u): show(u); for(u in pick(mk(), mk(), true).users): show(u)", ""},
		{"literals", "let scoped z = longest(\"abc\", x.name); println(z)", ""},
		{"loan of loans", "show(older(older(x, y), d.owner)); let scoped o = older(x, y); let scoped p = older(o, d.owner); show(p)", ""},
		{"let", "let o = older(x, y)", "`older(...)` is lent, not given"},
		{"let scoped of a temporary", "let scoped o = older(x, user(\"t\"))", "`older(...)` belongs to a temporary value"},
		{"change first", "let scoped o = older(x, y); x.age = 3; show(o)", "cannot mutate \"x\" here: it is borrowed by \"o\" until the end of the block"},
		{"change second", "let scoped o = older(x, y); y.age = 3; show(o)", "cannot mutate \"y\" here: it is borrowed by \"o\" until the end of the block"},
		{"move second", "let scoped o = older(x, y); take(y); show(o)", "cannot move \"y\" here: it is borrowed by \"o\" until the end of the block"},
		{"if", "let e = mk(); if(first(pick(e.users, d.users, false)) as u): { d.users.clear(); show(u) }", "while it is borrowed"},
		{"for", "let e = mk(); for(u in pick(e.users, d.users, false)): { d.users.clear(); show(u) }", "while it is borrowed"},
		{"match", "let e = E.a(user(\"p\")); let g = E.b(user(\"q\")); match(pick(e, g, false)): when a(u): show(u) default b(u): { g = E.a(user(\"z\")); show(u) }", "cannot reassign \"g\" while it is borrowed"},
		{"argument", "both(older(x, y), { y.age = 3; 1 })", "while it is borrowed"},
		{"& argument", "both_mut(older(x, y), &y)", "while it is borrowed"},
		{"own argument", "take(older(x, y))", "`older(...)` is lent, not given"},
		{"after the statement", "show(older(x, y)); take(older(x, y).copy()); y.age = 9; take(own x)", ""},
		{"& source", "show(fresh(&d)); let scoped o = fresh(&d); show(o)", ""},
		{"& source used", "let scoped o = fresh(&d); println(d.owner.age); show(o)", "cannot use \"d\" here: it is borrowed by \"o\" until the end of the block"},
		{"method, second source", "let scoped z = d.either(x); x.age = 2; show(z)", "cannot mutate \"x\" here: it is borrowed by \"z\" until the end of the block"},
		{"method, self not a source", "let scoped z = d.other(x); d.users.clear(); show(z)", ""},
		{"method, only source", "let scoped z = d.other(x); x.age = 2; show(z)", "cannot mutate \"x\" here: it is borrowed by \"z\" until the end of the block"},
		{"function value", "let f = older; show(f(x, y)); let scoped z = f(x, y); show(z)", ""},
		{"function value, change", "let f = older; let scoped z = f(x, y); y.age = 2; show(z)", "cannot mutate \"y\" here: it is borrowed by \"z\" until the end of the block"},
		{"function value, let", "let f = older; let z = f(x, y)", "`f(...)` is lent, not given"},
		{"closure", "let f = cl(a: User, b: User) scoped(a, b) User: if(a.age > b.age): a else: b; let scoped z = f(x, y); show(z)", ""},
		{"closure, other parameter", "let f = cl(a: User, b: User) scoped(a) User: b", "the result is borrowed from \"a\", but this value belongs to \"b\""},
		{"closure, captured", "let f = cl(a: User) scoped(a) User: d.owner", "the result is borrowed from \"a\", but this value belongs to \"d\", which the closure captured"},
		{"generic, plain type", "println(pick(1, 2, true)); let scoped n = pick(1, 2, true); println(n)", ""},
		{"generic, plain type, let", "let n = pick(1, 2, true); println(n)", ""},
		{"generic, resource, let", "let n = pick(x, y, true)", "`pick(...)` is lent, not given"},
		{"generic, reference, let", "let a = Arena.new(); let r = a.alloc(user(\"r\")); let q = pick(r, r, true); println(q.age)", ""},
		{"scoped type", "let v = view(d.users); println(v.at.len())", ""},
		{"scoped type, change", "let v = view(d.users); d.users.clear(); println(v.at.len())", "it is borrowed (\"d.users\") by the `scoped` result of `view()` until the end of the block"},
		{"scoped type of a temporary", "let v = view([user(\"t\")]); println(v.at.len())", "this is a temporary value: it is destroyed at the end of the statement while the `scoped` result of `view()` may still be live"},
		{"through a reference", "let a = Arena.new(); let r = a.alloc(user(\"r\")); let q = r; let scoped n = name_of(r); q.age = 2; println(n)", ""},
		{"through a reference, change a plain field of the value", "let a = Arena.new(); let r = a.alloc(user(\"r\")); let q = r; let scoped n = older(x, r); q.age = 2; show(n)", "while \"n\" reads `User`, which may be the same value"},
		{"through a reference, change", "let a = Arena.new(); let r = a.alloc(user(\"r\")); let q = r; let scoped n = name_of(r); q.name = \"z\".copy(); println(n)", "while \"n\" reads `User`, which may be the same value"},
		{"first through a reference", "let a = Arena.new(); let r = a.alloc(user(\"r\")); let q = r; let scoped n = older(r, x); q.name = \"z\".copy(); show(n)", "while \"n\" reads `User`, which may be the same value"},
		{"second through a reference", "let a = Arena.new(); let r = a.alloc(user(\"r\")); let q = r; let scoped n = older(x, r); q.name = \"z\".copy(); show(n)", "while \"n\" reads `User`, which may be the same value"},
		{"second through a reference, loop", "let a = Arena.new(); let r = a.alloc(mk()); for(u in pick(d.users, r.users, false)): { r.users.clear(); show(u) }", "while this loop reads `Dir.users`"},
	} {
		runPropCase(t, c.name, sourceDecls, vars+c.body, c.want)
	}
	for _, c := range []struct{ name, decls, want string }{
		{"other parameter", "bind f = fn(a: User, b: User) scoped(a) User: b", "the result is borrowed from \"a\", but this value belongs to \"b\""},
		{"part of a call", "bind f = fn(d: Dir, u: User) scoped(d, u) User: older(owner(d), older(u, d.owner))", ""},
		{"part of a call, other parameter", "bind f = fn(d: Dir, u: User) scoped(d) User: older(owner(d), u)", "the result is borrowed from \"d\", but this value belongs to \"u\""},
		{"new value", "bind f = fn(a: User) scoped(a) User: user(\"n\")", "this value is new"},
		{"local", "bind f = fn(a: User) scoped(a) User: { let q = a.copy(); q }", "\"q\" is destroyed when the function returns, so it can't be lent"},
		{"unknown name", "bind f = fn(a: User) scoped(b) User: a", "there is no parameter \"b\" to borrow the result from"},
		{"twice", "bind f = fn(a: User) scoped(a, a) User: a", "\"a\" is listed twice"},
		{"own", "bind f = fn(a: own User) scoped(a) User: a", "the result is borrowed from \"a\", but this function takes \"a\" away with `own`"},
		{"no name", "bind f = fn(a: User, b: int) scoped User: a", "hint: name the parameter: `scoped(a) ...`\n"},
		{"no parameters", "bind f = fn() scoped User: user(\"a\")", "a `scoped` result is borrowed from a parameter, but this function has none"},
		{"self in a function", "bind f = fn(a: User) scoped(self) User: a", "there is no `self` here to borrow the result from"},
		{"nothing named", "bind f = fn(a: User) scoped() User: a", "`scoped()` doesn't say what the value is borrowed from"},
		{"optional parameter", "bind f = fn(u?: ?User, v: User) scoped(u?, v) User: u? ?? v", ""},
		{"early", "bind f = fn(us: [User], n: string) scoped(us) ?User: { for(u in us): { if(u.name == n): { func <- u } }; none }", ""},
		{"closure in a method", "bind Dir.f = fn(self, o: User) scoped(self) User: { let g = cl(a: User) scoped(a) User: self.owner; show(g(o)); self.owner }", "this value belongs to \"self\", which the closure captured"},
		{"closure in a method, passed on", "bind Dir.f = fn(self, o: User) scoped(self) User: { let g = cl(a: User) scoped(a) User: a; g(self.owner) }", ""},
		{"function type", "bind f = fn(g: fn(a: User, b: User) scoped(a, b) User, a: User): show(g(a, a))\nbind h = fn(): f(older, user(\"x\"))", ""},
		{"function type, other sources", "bind f = fn(g: fn(a: User, b: User) scoped(a) User, a: User): show(g(a, a))\nbind h = fn(): f(older, user(\"x\"))", "expects `fn(a: User, b: User) scoped(a) User`, but this is `fn(a: User, b: User) scoped(a, b) User`"},
		{"function type, own", "bind f = fn(g: fn(User, User) User, a: User): show(g(a, a))\nbind h = fn(): f(older, user(\"x\"))", "expects `fn(User, User) User`, but this is `fn(a: User, b: User) scoped(a, b) User`"},
		{"function type, no name", "bind f = fn(g: fn(User) scoped User): {}", "this `scoped` result doesn't say which parameter it is borrowed from"},
		{"closure for a function type", "bind f = fn(u: User, key: cl(u: User) scoped(u) string): println(key(u))\nbind h = fn(): f(user(\"x\"), cl(u: User): u.name)", ""},
		{"closure for a function type, new", "bind f = fn(u: User, key: cl(u: User) scoped(u) string): println(key(u))\nbind h = fn(): f(user(\"x\"), cl(u: User): u.name + \"z\")", "this value is new"},
		{"interface", "bind f = fn(c: Chooser, o: User): { let scoped z = c.choose(o); show(z) }\nbind h = fn(): f(mk(), user(\"x\"))", ""},
		{"interface, change", "bind f = fn(c: Chooser, o: &User): { let scoped z = c.choose(o); o.age = 1; show(z) }", "cannot mutate \"o\" here: it is borrowed by \"z\" until the end of the block"},
		{"interface, other sources", "define J interface [ other: fn(self, o: User) scoped User, ]\nbind f = fn(c: J): {}\nbind h = fn(): f(mk())", "expects `J`, but this is `Dir`"},
	} {
		runPropCase(t, "decl "+c.name, sourceDecls+c.decls, "", c.want)
	}
}

const branchDecls = `
define User struct [ name: string, age: int, ]
define What enum[ person: User, group: [User], nobody, ]
define Dir struct [ owner: User, other: User, users: [User], hits: int, shape: What, spare?: ?User, ]
bind User.copy = fn(self) User: User[name: self.name.copy(), age: 1]
bind u = fn(n: string) User: User[name: n + "!", age: n.len()]
bind dir = fn() Dir: Dir[owner: u("o"), other: u("pp"), users: [u("a")], hits: 0, shape: What.person(u("shp")), spare?: u("sp")]
bind Dir.owner_of = fn(self) scoped User: self.owner
bind Dir.first = fn(self) scoped ?User: if(self.users.len() > 0): self.users[0]
bind Dir.touch = fn(&self): { self.owner = u("new"); self.other = u("new2"); self.users.clear(); self.shape = What.nobody; self.spare? = none }
bind say = fn(x: User): println(x.name)
`

// A `let scoped` variable can take what one of several branches gives, and borrows from what every one
// of them names, also when it is changed through another reference.
func TestLoanVariableBranches(t *testing.T) {
	for _, c := range []struct{ name, body, want string }{
		{"if", `let scoped x = if(c): r.owner else: r.other; say(x)`, ""},
		{"nested if", `let scoped x = if(c): { if(r.hits == 0): r.owner else: s.other } else: r.first() ?? s.owner; say(x)`, ""},
		{"if as", `let scoped x = if(r.first() as v): v else: r.owner; say(x)`, ""},
		{"if as, part", `let scoped x = if(r.spare? as v): v.name else: "none"; println(x)`, ""},
		{"match", `let scoped x = match(r.shape): when person(p): p.name when group(g): g[0].name default: "nobody"; println(x)`, ""},
		{"match, plain", `let scoped x = match(r.shape): when person(p): p.age when group(g): g[0].age default: 0; println("${x}")`, ""},
		{"if without else", `let scoped x? = if(c): r.owner; if(x? as y): say(y) else: println("none")`, ""},
		{"block", `let scoped x = { let scoped y = r.owner; y.name }; println(x)`, ""},
		{"block, local owner", `let d = dir(); let scoped x = { let scoped y = if(c): d.owner else: d.other; y }; say(x)`, ""},
		{"label", `let scoped x = out: { if(c): out <- r.owner; r.other }; say(x)`, ""},
		{"if, early return", `let scoped x = if(c): r.owner else: { func <- }; say(x)`, ""},
		{"?? early return", `let scoped x = r.first() ?? func <-; say(x)`, ""},
		{"if, literal", `let scoped x = if(c): r.owner.name else: "lit"; println(x)`, ""},
		{"if, slice", `let scoped x = if(c): r.users[0..1] else: r.users; say(x[0])`, ""},
		{"if, other value changed", `let scoped x = if(c): r.owner else: r.other; let d = dir(); d.touch(); say(x)`, ""},
		{"if, after the block", `{ let scoped x = if(c): r.owner else: r.other; say(x) }; s.touch()`, ""},
		{"if, copied", `let scoped x = if(c): r.owner else: r.other; let y = x.copy(); s.hits += 1; say(y)`, ""},
		{"if, change", `let scoped x = if(c): r.owner else: r.other; s.touch(); say(x)`, "this call changes `Dir.other` while \"x\" reads `Dir.other`"},
		{"if, one field", `let scoped x = if(c): r.owner else: r.other; s.other = u("z"); say(x)`, "this changes `Dir.other` while \"x\" reads `Dir.other`"},
		{"if as, change", `let scoped x = if(r.first() as v): v else: r.owner; s.users.clear(); say(x)`, "this call changes `Dir.users` while \"x\" reads `Dir`"},
		{"if as, part, change", `let scoped x = if(r.spare? as v): v.name else: "none"; s.spare? = none; println(x)`, "this changes `Dir.spare?` while \"x\" reads `Dir.spare?.name`"},
		{"match, change", `let scoped x = match(r.shape): when person(p): p.name when group(g): g[0].name default: "nobody"; s.shape = What.nobody; println(x)`, "this changes `Dir.shape` while \"x\" reads `Dir.shape.name`"},
		{"if without else, change", `let scoped x? = if(c): r.owner; s.touch(); if(x? as y): say(y)`, "this call changes `Dir.owner` while \"x?\" reads `Dir.owner`"},
		{"block, change", `let scoped x = { let scoped y = r.owner; y.name }; s.touch(); println(x)`, "this call changes `Dir.owner` while \"x\" reads `Dir.owner.name`"},
		{"label, change", `let scoped x = out: { if(c): out <- r.owner; r.other }; s.owner = u("n"); say(x)`, "this changes `Dir.owner` while \"x\" reads `Dir.owner`"},
		{"block, local", `let scoped x = { let d = dir(); d.owner }; say(x)`, "\"d\" is gone at the end of its block, so \"x\" can't borrow it"},
		{"block, part of a local", `let scoped x = { let d = dir(); let scoped y = d.owner; y.name }; println(x)`, "\"d\" is gone at the end of its block, so \"x\" can't borrow it"},
		{"if, local", `let scoped x = if(c): { let d = dir(); d.owner_of() } else: r.owner; say(x)`, "\"d\" is gone at the end of its block, so \"x\" can't borrow it"},
		{"if, temporary", `let scoped x = if(c): dir().owner_of() else: r.owner; say(x)`, "belongs to a temporary value"},
		{"if as, temporary", `let scoped x = if(dir().first() as v): v else: r.owner; say(x)`, "\"v\" is gone at the end of its block, so \"x\" can't borrow it"},
		{"match, temporary", `let scoped x = match(dir().shape): when person(p): p.name default: "z"; println(x)`, "\"p\" is gone at the end of its block, so \"x\" can't borrow it"},
		{"if, new", `let scoped x = if(c): u("k") else: r.owner; say(x)`, "needs a value that belongs to something else, but this one is new"},
		{"if, literals", `let scoped x = if(c): 1 else: 2; println("${x}")`, "needs a value that belongs to something else, but this one is new"},
		{"label, local", `let scoped x = out: { let d = dir(); if(c): out <- d.owner; r.other }; say(x)`, "\"d\" is gone at the end of its block, so \"x\" can't borrow it"},
		{"if, change an owner", `let d = dir(); let scoped x = if(c): d.owner else: r.owner; d.touch(); say(x)`, "\"d.owner\" is borrowed by \"x\" until the end of the block"},
		{"if as, change the owner", `let d = dir(); let scoped x = if(d.first() as v): v else: r.owner; d.touch(); say(x)`, "it is borrowed by \"x\" until the end of the block"},
		{"match, change the owner", `let d = dir(); let scoped x = match(d.shape): when person(p): p.name default: "z"; d.shape = What.nobody; println(x)`, "\"d.shape\" is borrowed by \"x\" until the end of the block"},
		{"block, change the owner", `let d = dir(); let scoped x = { let scoped y = d.owner; y.name }; d.owner = u("n"); println(x)`, "\"d.owner\" is borrowed by \"x\" until the end of the block"},
		{"if, move an owner", `let d = dir(); let scoped x = if(c): d.owner else: r.owner; let e = own d; say(x); say(e.owner)`, "cannot move \"d\" here: \"d.owner\" is borrowed by \"x\""},
		{"match, own", `let d = dir(); let scoped x = match(d.shape): when person(own p): p default: r.owner; say(x)`, "cannot move Resource field \"shape\""},
		{"if as &", `let d = dir(); let scoped x = if(&d.spare? as &v): v else: r.owner; d.spare? = none; say(x)`, "\"d.spare?\" is borrowed by \"x\" until the end of the block"},
		{"if, kept", `let scoped x = if(c): r.owner else: r.other; let k = [x]; say(k[0])`, "cannot move \"x\", which is lent by \"r\", into an owned value"},
		{"place", `let scoped x = r.owner; s.touch(); say(x)`, "this call changes `Dir.owner` while \"x\" reads `Dir.owner`"},
		{"list", `let scoped x = r.users; s.users.clear(); say(x[0])`, "this call changes `Dir.users` while \"x\" reads `Dir.users`"},
		{"slice", `let scoped x = r.users[0..1]; s.users.clear(); say(x[0])`, "this call changes `Dir.users` while \"x\" reads `Dir.users`"},
		{"all of it", `let scoped x = *r; s.touch(); say(x.owner)`, "while \"x\" reads `Dir`"},
		{"?? right", `let d = dir(); let scoped x = d.first() ?? r.owner; s.touch(); say(x)`, "this call changes `Dir.owner` while \"x\" reads `Dir.owner`"},
		{"other field", `let scoped x = r.owner; s.users.clear(); s.hits += 1; say(x)`, ""},
	} {
		runPropCase(t, c.name, branchDecls+"bind f = fn(r: Ref[Dir], s: Ref[Dir], c: bool): { "+c.body+" }\n",
			"let a = Arena.new(); let r = a.alloc(dir()); f(r, r, true); f(r, r, false)", c.want)
	}
}

// What the compiler writes out itself keeps the sources of a result.
func TestExpandResultSources(t *testing.T) {
	src := `bind pick[T] = fn(a: T, b: T, l: bool) scoped(a, b) T: if(l): a else: b
define Box[T] struct [ v: T, ]
bind Box[T].get = fn(self) scoped T: self.v
bind Box[T].alt = fn(self, o: T, l: bool) scoped(self, o) T: if(l): self.v else: o
@derivable(name_of: derive_name, by: derive_by)
define Named interface [ name_of: fn(self) scoped string, by: fn(self, f: cl(a: string, b?: ?string) scoped(b?) ?string) int, ]
const derive_name[T] = fn(v: T) scoped(v) string: v.name
@derive(Named)
define User struct [ name: string, ]
const derive_by[T] = fn(v: T, f: cl(a: string, b?: ?string) scoped(b?) ?string) int: 1
bind longest = fn(a: string, b: string) scoped(a, b) string: if(a.len() > b.len()): a else: b
bind id[T] = fn(x: T) T: x
bind main = fn(): {
	let b = Box[v: "x".copy()]
	println(pick(b.get(), b.alt("k", false), false))
	println(User[name: "u".copy()].name_of())
	let f = id(longest)
	println(f("a", "b"))
}
`
	root := filepath.Join("..", "..")
	rep := diag.NewReporter()
	prog := sema.CheckWithOptions(sema.CheckOptions{EntryPath: filepath.Join(t.TempDir(), "exp.ll"), SrcOverride: src, ProjectRoot: root}, rep)
	if rep.HasErrors() {
		t.Fatalf("unexpected errors: %v", rep.Diagnostics())
	}
	out := format.FormatAST(src, sema.ExpandModuleAST(prog, prog.EntryMod), nil, format.DefaultOptions())
	for _, want := range []string{
		"bind pick__ll_string = fn(a: string, b: string, l: bool) scoped(a, b) string:",
		"bind Box.get__ll_string = fn(self) scoped string:",
		"bind Box.alt__ll_string = fn(self, o: string, l: bool) scoped(self, o) string:",
		"= fn(v: User) scoped(v) string:",
		"const User.name_of = fn(self) scoped string:",
		"const User.by = fn(self, f: cl(a: string, b?: ?string) scoped(b?) ?string) int:",
		"x: fn(a: string, b: string) scoped(a, b) string\n) fn(a: string, b: string) scoped(a, b) string: x",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}
