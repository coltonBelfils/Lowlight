package sema_test

import "testing"

const loanDecls = `
define Tag struct [ text: string, ]
define User struct [ name: string, tags: [Tag], age: int, ]
define Dir struct [ owner: User, users: [User], count: int, ]
define Keep struct [ u?: ?User, us: [User], ]
bind Tag.drop = fn(&self): println("-")
bind Tag.copy = fn(self) Tag: Tag[text: self.text.copy()]
bind User.copy = fn(self) User: User[name: self.name.copy(), tags: self.tags.copy(), age: 1]
bind User.rename = fn(&self, n: string): { self.name = n.copy() }
bind mk = fn() Dir: Dir[owner: User[name: "a".copy(), tags: [], age: 1], users: [], count: 0]
bind Dir.owner_of = fn(self) scoped User: self.owner
bind Dir.first = fn(self) scoped ?User: if(self.users.len() > 0): self.users[0]
bind Dir.total = fn(self) scoped int: self.count
bind Dir.opt = fn(self) scoped ?int: self.count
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
bind User.vtags = fn(pin self) scoped view[[Tag]]: unsafe raw.view_at(raw.addr_of(self.tags))
bind User.scan = fn(self) scoped W: W[u: self.tags.len()]
bind h = fn(u: pin User) scoped view[[Tag]]: u.vtags()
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
		{`scoped struct from a loan`, `let v = d.owner_of().scan(); d.touch(); println(v.u)`, "it is lent to the `scoped` result"},
		{`struct of loan arg`, `println(d.owner_of().scan().u); d.count = 1`, "it is lent to the `scoped` result"},
		{`pin method on a field`, `let v = d.owner.vtags(); println(v.len())`, ``},
		{`pin argument`, `let v = h(d.owner_of()); println(v.len())`, "cannot pass `d.owner_of()` to `pin` parameter \"u\": it is only lent"},
		{`let with a slice copies`, `let v = d.owner_of().tags[0..]; d.touch(); println(v.len())`, ``},
		{`slice of a temporary copies`, `let v = mk().owner_of().tags[0..]; println(v.len())`, ``},
		{`inside a scoped closure`, `srun(cl(): println(d.owner_of().name)); d.touch()`, ``},
		{`addr_of`, `let p = unsafe raw.addr_of(d.owner_of()); println(1)`, "cannot take the address of `d.owner_of()`, which is only lent"},
		{`result of a closure`, `let f = cl(x: Dir) User: x.owner_of()`, "`x.owner_of()` is lent, not given"},
		{`inferred result of a closure`, `let f = cl(x: Dir): x.total(); println(f(d))`, "`x.total()` is lent, not given"},
		{`two loans`, `show(d.owner_of(), d.owner_of().age)`, ``},
		{`two exclusive loans`, `show(d.fresh(), d.fresh().age)`, `while it is borrowed`},
		{`copy pushed into the source`, `d.users.push(d.owner_of().copy())`, ``},
		{`loan assigned to the source`, `d.owner = d.owner_of().copy(); d.count = d.total()`, "`d.total()` is lent, not given"},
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
		{`pass own int`, `takei(d.total())`, "`d.total()` is lent, not given"},
		{`let`, `let u = d.owner_of()`, "`d.owner_of()` is lent, not given"},
		{`let int`, `let n = d.total()`, "`d.total()` is lent, not given"},
		{`let ?? int`, `let n = d.opt() ?? 0; println(n)`, ``},
		{`let ?? unwind`, `let n = d.opt() ?? func <-; println(n)`, "`d.opt()` is lent, not given"},
		{`let opt`, `let u? = d.first()`, "`d.first()` is lent, not given"},
		{`bind`, `bind u = d.owner_of()`, "`d.owner_of()` is lent, not given"},
		{`let part`, `let s = d.owner_of().name`, "or `let scoped s = ...` to borrow it"},
		{`assign`, `let k = d.owner.copy(); k = d.owner_of()`, "`d.owner_of()` is lent, not given"},
		{`assign int`, `let k = 1; k = d.total()`, "`d.total()` is lent, not given"},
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
		{`pin method on a loan variable`, `let scoped u = d.owner_of(); let v = u.vtags(); println(v.len())`, "cannot pass borrowed \"u\" to `pin` method `vtags`: it must be a `pin` parameter"},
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
		{`return int`, `bind Dir.f = fn(self) int: self.total()`, "`self.total()` is lent, not given"},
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
		{`no source`, `bind f = fn(d: Dir) scoped User: d.owner`, "a `scoped` result needs an anchor: a `pin` parameter or a method receiver"},
		{`own self`, `bind Dir.f = fn(own self) scoped User: self.owner`, "a `scoped` result is borrowed from `self`, but this method takes `self` away with `own`"},
	} {
		runPropCase(t, c.name, loanDecls+c.decls, "", c.want)
	}
}
