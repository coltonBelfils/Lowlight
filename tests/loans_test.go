package tests

import "testing"

// Loans (sections 5 and 6 of design/references.md): a function whose result is `scoped T` lends a value
// that its source keeps. The caller reads it, and it is destroyed once, by its owner.
func TestLoans(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, src, want string }{
		{"example", loanExampleSrc, loanExampleWant},
		{"forms", loanFormsSrc, loanFormsWant},
		{"fallback", loanFallbackSrc, loanFallbackWant},
		{"sources", loanSourcesSrc, loanSourcesWant},
		{"branches", loanBranchesSrc, loanBranchesWant},
		{"ends", loanEndsSrc, loanEndsWant},
		{"comptime", loanComptimeSrc, loanComptimeWant},
		{"derived", loanDerivedSrc, loanDerivedWant},
		{"discarded", loanDiscardedSrc, loanDiscardedWant},
		{"converted", loanConvertedSrc, loanConvertedWant},
		{"plain", loanPlainSrc, loanPlainWant},
	} {
		for _, release := range []bool{false, true} {
			name := c.name
			if release {
				name += "_release"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				if out := runInlineStrict(t, "loan_"+name, c.src, release); out != c.want {
					t.Fatalf("got:\n%s\nwant:\n%s", out, c.want)
				}
			})
		}
	}
}

// The example in section 6.
const loanExampleSrc = `define User struct [ name: string, age: int, ]
define Directory struct [ owner: User, users: [User], ]

bind User.drop = fn(&self): println("drop ${self.name}")
bind User.copy = fn(self) User: User[name: self.name.copy() + "'", age: self.age]

bind Directory.get_owner = fn(self) scoped User: self.owner
bind Directory.find = fn(self, id: string) scoped ?User: {
	for(u in self.users): if(u.name == id): func <- u
	none
}

bind greet = fn(u: User): println("hi ${u.name}")

bind main = fn(): {
	let dir = Directory[owner: User[name: "bo".copy(), age: 3], users: [User[name: "ada".copy(), age: 9]]]

	greet(dir.get_owner())                   // loan ends with the statement
	if(dir.find("ada") as u): greet(u)       // loan ends with the if
	dir.users.push(User[name: "cy".copy(), age: 1])   // fine

	let scoped boss = dir.get_owner()        // loan lasts until the block ends
	greet(boss)
	let mine = boss.copy()                   // an ordinary User
	greet(mine)
	println("${dir.find("zed") == none} ${dir.get_owner().age}")
}
`

const loanExampleWant = "hi bo\n" +
	"hi ada\n" +
	"hi bo\n" +
	"hi bo'\n" +
	"true 3\n" +
	"drop bo'\n" +
	"drop cy\n" +
	"drop ada\n" +
	"drop bo\n"

// Every way to use a loan.
const loanFormsSrc = `define Tag struct [ text: string, ]
define User struct [ name: string, nick?: ?string, tags: [Tag], boss?: ?User, ]
define Dir struct [ owner: User, users: [User], by_id: #[int: User], count: int, ]
define Box[T] struct [ item: T, extra?: ?T, ]
define Owned interface [ owner_of: fn(self) scoped User, first: fn(self) scoped ?User, ]

bind Tag.drop = fn(&self): println("-${self.text}")
bind Tag.copy = fn(self) Tag: Tag[text: self.text.copy() + "'"]
bind tag = fn(s: string) Tag: Tag[text: s.copy()]
bind user = fn(n: string) User: User[name: n.copy(), nick?: none, tags: [tag(n)], boss?: none]

bind Dir.owner_of = fn(self) scoped User: self.owner
bind Dir.first = fn(self) scoped ?User: if(self.users.len() > 0): self.users[0]
bind Dir.boss_of = fn(self, n: string) scoped ?User: {
	for(u in self.users): {
		if(u.name != n): next <-
		if(u.boss? as b): func <- b
	}
	none
}
bind Dir.pick = fn(self, i: int) scoped User: match(i):
	when 0: self.owner
	default: self.users[i - 1]
bind Dir.nick = fn(self) scoped string: if(self.owner.nick? as n): n else: "nobody"
bind Dir.owner_name = fn(self) scoped string: self.owner_of().name
bind Dir.first_tag = fn(self) scoped ?Tag: {
	let scoped u = self.first() ?? func <- none
	let scoped t = u.tags[0]
	t
}
bind Dir.total = fn(self) scoped int: self.count
bind Dir.tail = fn(self) scoped [User]: self.users[1..]
bind Dir.all = fn(self) scoped [User]: self.users
bind Box[T].get = fn(self) scoped T: self.item
bind Box[T].opt = fn(self) scoped ?T: self.extra?
bind Box[T].some = fn(self) scoped ?T: self.item

bind show = fn(u: User) string: "<${u.name}>"
bind via = fn(o: Owned) string: "${show(o.owner_of())} ${o.first() == none}"
bind len_of = fn(ts: [Tag]) int: ts.len()

bind main = fn(): {
	let d = Dir[owner: user("o"), users: [user("a"), user("b")], by_id: #[], count: 7]
	d.users[0].boss? = user("ab")
	// read, call, pass, compare, print, copy
	println("field ${d.owner_of().name} ${d.owner_of().name.len()} ${d.owner_of().tags[0].text}")
	println("pass ${show(d.owner_of())} ${len_of(d.owner_of().tags)}")
	println("cmp ${d.nick() == "nobody"} ${d.total() + 1} ${d.total() == 7}")
	println("chain ${d.owner_name()} ${d.owner_name().len()}")
	let c = d.owner_of().tags[0].copy()
	println("copy ${c.text}")
	// optionals
	if(d.first() as u): println("if ${u.name}") else: println("none")
	if(d.boss_of("a") as b): println("boss ${b.name} ${b.tags.len()}")
	if(d.boss_of("b") as b): println("boss ${b.name}") else: println("no boss")
	println("none ${d.boss_of("zz") == none} ${d.boss_of("a") != none}")
	println("chain? ${d.first()?.name ?? "x"} ${d.boss_of("b")?.name ?? "x"}")
	if(d.first_tag() as t): println("tag ${t.text}")
	// match, for
	match(d.boss_of("a")):
		when none: println("m none")
		default: println("m some")
	for(u in d.all()): println("for ${u.name}")
	for(u in d.tail()): println("tail ${u.name}")
	for(t in d.pick(1).tags): println("pick ${t.text}")
	println("pick0 ${d.pick(0).name}")
	// let scoped
	{
		let scoped o = d.owner_of()
		let scoped n = o.name
		let scoped x = d.users[1]
		let scoped f? = d.first()
		let scoped part = d.users[0..1]
		println("let ${o.name} ${n} ${x.name} ${part.len()} ${part[0].name}")
		if(f?): println("f ${f.name}")
		let scoped cnt = d.total()
		println("cnt ${cnt}")
	}
	d.users.push(user("z"))
	d.count += 1
	// generic and interface
	let bi = Box[int][item: 4, extra?: 5]
	let bs = Box[string][item: "s".copy(), extra?: none]
	println("box ${bi.get()} ${bi.opt() ?? 0} ${bs.get()} ${bs.opt() == none} ${bs.some() != none}")
	let bu = Box[User][item: user("bu"), extra?: none]
	if(bu.some() as u): println("bu ${u.name}")
	println(via(d))
	println("end")
}
`

const loanFormsWant = "field o 1 o\n" +
	"pass <o> 1\n" +
	"cmp true 8 true\n" +
	"chain o 1\n" +
	"copy o'\n" +
	"if a\n" +
	"boss ab 1\n" +
	"no boss\n" +
	"none true true\n" +
	"chain? a x\n" +
	"tag a\n" +
	"m some\n" +
	"for a\n" +
	"for b\n" +
	"tail b\n" +
	"pick a\n" +
	"pick0 o\n" +
	"let o o b 1 a\n" +
	"f a\n" +
	"cnt 7\n" +
	"box 4 5 s true true\n" +
	"bu bu\n" +
	"<o> false\n" +
	"end\n" +
	"-bu\n" +
	"-o'\n" +
	"-z\n" +
	"-b\n" +
	"-ab\n" +
	"-a\n" +
	"-o\n"

// `??` on a loan, and optional chains, which copy.
const loanFallbackSrc = `define Tag struct [ text: string, ]
define User struct [ name: string, tags: [Tag], age: int, ]
define Dir struct [ owner: User, users: [User], count: int, ]
define Keep struct [ u?: ?User, us: [User], ]
bind Tag.drop = fn(&self): println("-")
bind Tag.copy = fn(self) Tag: Tag[text: self.text.copy()]
bind User.copy = fn(self) User: User[name: self.name.copy(), tags: self.tags.copy(), age: 1]
bind User.rename = fn(&self, n: string): { self.name = n.copy() }
bind mk = fn() Dir: Dir[owner: User[name: "a".copy(), tags: [], age: 1], users: [User[name: "bob".copy(), tags: [Tag[text: "t1".copy()]], age: 7]], count: 4]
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
bind run = fn(f: cl()): f()
bind srun = fn(f: scoped cl()): f()

bind Dir.all = fn(self) scoped [User]: self.users
bind Dir.find = fn(self, n: string) scoped ?User: { for(u in self.users): { if(u.name == n): func <- u }; none }
bind Dir.must = fn(self, n: string) scoped User: self.find(n) ?? panic("no")
bind Dir.find_or_owner = fn(self, n: string) scoped User: self.find(n) ?? self.owner
bind Dir.word = fn(self, n: string) scoped ?string: { for(u in self.users): { for(t in u.tags): { if(t.text == n): func <- t.text } }; none }
bind Dir.word_or = fn(self, n: string) scoped string: self.word(n) ?? "dflt"
bind main = fn(): {
	let d = mk()
	let n? = d.first()?.name
	println(n? ?? "none")
	let m? = d.first()?.age
	println(m? ?? 0)
	let c = d.opt() ?? 0
	println(c)
	println(d.owner_of().name)
	let scoped p = d.first() ?? panic("none")
	println(p.name)
	println(d.must("bob").name)
	println(d.find_or_owner("zed").name)
	let scoped q = d.find("zed") ?? d.find("bob") ?? d.owner_of()
	println(q.name)
	let scoped z = d.opt() ?? 0
	println(z)
	let scoped w = d.word("x") ?? "nothing"
	println(w)
	println(d.word_or("x"))
	println(d.word_or("t1"))
}
`

const loanFallbackWant = "bob\n" +
	"7\n" +
	"4\n" +
	"a\n" +
	"bob\n" +
	"bob\n" +
	"a\n" +
	"bob\n" +
	"4\n" +
	"nothing\n" +
	"dflt\n" +
	"t1\n" +
	"-\n"

// `scoped(a, b)` results, borrowed from parameters, temporaries, other loans, `self` and through a closure,
// a function value and an interface.
const loanSourcesSrc = `define User struct [ name: string, age: int, ]
define Dir struct [ owner: User, users: [User], ]
define Tree struct [ name: string, kid?: ?Tree, ]
define Chooser interface [ choose: fn(self, other: User) scoped(self, other) User, ]

bind User.drop = fn(&self): println("-${self.name}")
bind user = fn(name: string, age: int) User: User[name: name + "", age: age]
bind older = fn(a: User, b: User) scoped(a, b) User: if(a.age >= b.age): a else: b
bind longest = fn(a: string, b: string) scoped(a, b) string: if(a.len() >= b.len()): a else: b
bind first = fn(us: [User]) scoped(us) ?User: if(us.len() > 0): us[0]
bind pick[T] = fn(a: T, b: T, left: bool) scoped(a, b) T: if(left): a else: b
bind oldest = fn(us: [User]) scoped(us) ?User: {
	let best? = first(us)?.age
	for(u in us): { if(u.age >= (best? ?? 0)): { best? = u.age } }
	for(u in us): { if(u.age == (best? ?? 0)): { func <- u } }
	none
}
bind kid_of = fn(t: Tree, other: Tree) scoped(t, other) ?Tree: if(t.kid? as k): k else: other.kid?
bind aged = fn(d: &Dir) scoped(d) User: { d.owner.age += 1; d.owner }
bind Dir.choose = fn(self, other: User) scoped(self, other) User: older(self.owner, other)
bind via = fn(c: Chooser, u: User) string: c.choose(u).name.copy()
bind key_of = fn(u: User, key: cl(u: User) scoped(u) string) int: key(u).len()
bind apply = fn(f: fn(a: User, b: User) scoped(a, b) User, a: User, b: User) string: f(a, b).name.copy()

bind main = fn(): {
	let d = Dir[owner: user("owner", 5), users: [user("a", 1), user("bb", 9), user("c", 3)]]
	let x = user("xx", 7)
	println(older(d.owner, x).name)
	println(older(user("t1", 1), user("t2", 2)).name)
	println(longest("abc", longest(x.name, "z")))
	if(oldest(d.users) as u): println("oldest ${u.name}")
	if(oldest([user("only", 4)]) as u): println("oldest ${u.name}")
	println("${first([]) == none} ${pick(1, 2, false)} ${pick("p", "q", true)}")
	for(u in pick(d.users, [user("t3", 0)], false)): println("in ${u.name}")
	for(u in pick(d.users, [user("t4", 0)], true)): println("in ${u.name}")
	{
		let t = Tree[name: "t".copy(), kid?: Tree[name: "k".copy(), kid?: none]]
		if(kid_of(Tree[name: "n".copy(), kid?: none], t) as k): println("kid ${k.name}")
		let scoped k = kid_of(t, t) ?? t
		println("kid ${k.name} ${kid_of(k, k) == none}")
	}
	println("aged ${aged(&d).age} ${aged(&d).name}")
	println("${via(d, x)} ${key_of(x, cl(u: User): u.name)} ${apply(older, d.owner, x)}")
	let n = 0
	let f = cl(a: User, b: User) scoped(a, b) User: { if(n > 9): func <- b; if(a.name.len() > b.name.len()): a else: b }
	{
		let scoped o = f(x, d.users[0])
		let scoped p = d.choose(o)
		println("${o.name} ${p.name}")
	}
	d.users.clear()
	x.age = 1
	println(older(d.owner, x).name)
}
`

const loanSourcesWant = `xx
t2
-t2
-t1
abc
oldest bb
oldest only
-only
true 2 p
in t3
-t3
in a
in bb
in c
-t4
kid k
kid k true
aged 6 owner
owner 2 owner
xx owner
-c
-bb
-a
owner
-xx
-owner
`

// Loans that `if`, `match`, a labelled block or `??` choose between, of plain, nested and recursive types.
const loanBranchesSrc = `define User struct [ name: string, age: int, ]
define Item enum [ one: User, many: [User], count: int, empty, ]
define Tree struct [ user: User, item: Item, kid?: ?Tree, ]

bind User.drop = fn(&self): println("-${self.name}")
bind user = fn(name: string) User: User[name: name + "", age: name.len()]
bind tree = fn(tag: string, item: own Item, kid?: own ?Tree) Tree: Tree[user: user("u" + tag), item: item, kid?: kid?]
bind Tree.below = fn(self) scoped ?Tree: self.kid?
bind Tree.first = fn(self) scoped ?User: match(self.item):
	when one(u): u
	when many(us): if(us.len() > 0): us[0]
	default: none
bind Tree.count = fn(self) scoped ?int: match(self.item): when count(n): n default: none
bind Tree.deepest = fn(self) scoped User: if(self.kid? as k): k.deepest() else: self.user
bind say = fn(what: string, u: User): println("${what} ${u.name}")

bind look = fn(t: Tree, how: int): {
	let scoped a = if(how == 0): t.user else: t.first() ?? t.deepest()
	say("if", a)
	let scoped b = match(t.item):
		when one(u): u
		when many(us): { if(us.len() == 0): match <- t.user; us[us.len() - 1] }
		default: a
	say("match", b)
	let scoped c? = if(how != 1): t.below()
	if(c? as k): say("below", k.user) else: println("below none")
	let scoped d = pick: {
		for(i in 0..3): { if(i == how): pick <- (if(t.kid? as k): k.user else: a) }
		b
	}
	say("label", d)
	let scoped e = { let scoped n = t.below() ?? t; n.user.name }
	println("block ${e}")
	let scoped n = if(how == 2): t.count() ?? 7 else: d.age
	println("plain ${n}")
	let scoped s = if(how == 0): "literal" else: d.name
	println("text ${s}")
}

bind main = fn(): {
	let leaf = tree("leaf", Item.many([user("x"), user("yy")]), none)
	let root = tree("root", Item.one(user("solo")), own leaf)
	for(how in 0..3): look(root, how)
	let numbers = tree("num", Item.count(5), none)
	look(numbers, 2)
	{
		let scoped u = if(root.kid? as k): k.first() ?? root.user else: root.user
		say("kept", u)
	}
	root.kid? = none
	say("after", root.deepest())
}
`

const loanBranchesWant = `if uroot
match solo
below uleaf
label uleaf
block uleaf
plain 5
text literal
if solo
match solo
below none
label uleaf
block uleaf
plain 5
text uleaf
if solo
match solo
below uleaf
label uleaf
block uleaf
plain 7
text uleaf
if unum
match unum
below none
label unum
block unum
plain 5
text unum
kept x
-yy
-x
-uleaf
after uroot
-unum
-solo
-uroot
`

// When a loan ends: with the statement on every turn of a loop, when its construct is left early, with
// the temporary value it comes from, and with the block.
const loanEndsSrc = `import "std/sync"

define User struct [ name: string, age: int, ]
define Dir struct [ owner: User, users: [User], hits: int, ]

bind User.drop = fn(&self): println("-${self.name}")
bind User.copy = fn(self) User: user(self.name + "'")
bind user = fn(name: string) User: User[name: name.copy(), age: 1]
bind dir = fn(tag: string) Dir: Dir[owner: user("o" + tag), users: [user("a" + tag), user("b" + tag)], hits: 0]
bind Dir.owner_of = fn(self) scoped User: self.owner
bind Dir.first = fn(self) scoped ?User: if(self.users.len() > 0): self.users[0]
bind Dir.all = fn(self) scoped [User]: self.users
bind Dir.touch = fn(&self): { self.hits += 1; self.owner = user("o${self.hits}") }
bind Dir.pop = fn(&self) bool: { if(self.users.len() == 0): func <- false; let _ = self.users.remove(0); true }
bind say = fn(u: User): println(u.name)

// The loan ends with the statement, on every turn.
bind each_turn = fn(d: &Dir): {
	for(i in 0..2): { println("${i} ${d.owner_of().name}"); d.touch() }
	while(d.owner_of().age + d.hits < 5): d.touch()
	let n = 0
	while(d.all().len() > 0): { n += 1; if(not d.pop()): panic("empty") }
	println("popped ${n}")
}

// Leaving from inside a loan.
bind leave = fn(d: Dir, how: int) string: {
	let mine = user("mine${how}")
	for(u in d.all()): {
		if(how == 0): next <-
		if(d.first() as f): { if(how == 1): func <- f.name + "/" + mine.name }
		let scoped o = d.owner_of()
		match(d.first()):
			when none: println("none")
			default: { if(how == 2): for <- }
		if(how == 3): func <- o.name + "/" + u.name
	}
	let scoped o = if(how == 4): d.owner_of() else: d.first() ?? { func <- "nobody" }
	"end " + o.name
}

// A temporary source lives as long as what is lent from it.
bind temps = fn(): {
	println("t " + dir("1").owner_of().name)
	if(dir("2").first() as u): { say(u); println("in if") }
	println("after if")
	for(u in dir("3").all()): say(u)
	println("after for")
	match(dir("4").first()):
		when none: println("none")
		default: println("in match")
	println("after match")
	if(dir("5").owner_of().age == 1): println("plain condition")
	while(dir("6").all().len() == 0): println("never")
}

bind main = fn(): {
	{
		let d = dir("")
		each_turn(&d)
	}
	{
		let d = dir("")
		for(how in 0..6): println(leave(d, how))
	}
	temps()
	let m = sync.Mutex[Dir].new(dir("m"))
	lock(&v in m): { say(v.owner_of()); v.touch(); let scoped o = v.owner_of(); say(o) }
	let d = dir("x")
	{ let scoped o = d.owner_of(); say(o) }
	d.touch()
	let scoped o = d.owner_of()
	say(o)
}
`

const loanEndsWant = `0 o
-o
1 o1
-o1
-o2
-o3
-a
-b
popped 2
-o4
-mine0
end a
-mine1
a/mine1
-mine2
end a
-mine3
o/a
-mine4
end o
-mine5
end a
-b
-a
-o
t o1
-b1
-a1
-o1
a2
in if
-b2
-a2
-o2
after if
a3
b3
-b3
-a3
-o3
after for
in match
-b4
-a4
-o4
after match
-b5
-a5
-o5
plain condition
-b6
-a6
-o6
om
-om
o1
ox
-ox
o1
-bx
-ax
-o1
-bm
-am
-o1
`

// Loans while a constant is worked out give the same result as when the program runs.
const loanComptimeSrc = `define User struct [ name: string, age: int, ]
define Dir struct [ owner: User, users: [User], ]
const user = fn(name: string, age: int) User: User[name: name.copy(), age: age]
const older = fn(a: User, b: User) scoped(a, b) User: if(a.age >= b.age): a else: b
const first = fn(us: [User]) scoped(us) ?User: if(us.len() > 0): us[0]
const bump = fn(d: &Dir) scoped(d) User: { d.owner.age += 1; d.owner }
const Dir.owner_of = fn(self) scoped User: self.owner
const pick[T] = fn(a: T, b: T, l: bool) scoped(a, b) T: if(l): a else: b
const names = fn(c: bool) string: {
	let d = Dir[owner: user("o", 3), users: [user("a", 1), user("b", 9)]]
	let x = user("x", 5)
	let out = older(d.owner, x).name.copy()
	{
		let scoped l = if(c): older(d.users[1], x) else: first(d.users) ?? x
		out = out + l.name
	}
	if(first(d.users) as u): { out = out + u.name }
	for(u in pick(d.users, d.users, true)): { out = out + u.name }
	{ let scoped b = bump(&d); out = out + "${b.age}" }
	let f = older
	let keep = { let scoped z = f(d.owner_of(), user2(x)); z.copy2() }
	d.owner.age = 100
	out + keep + "${older(x, d.owner).age}"
}
const user2 = fn(u: User) scoped(u) User: u
const User.copy2 = fn(self) string: self.name + "!"
const A = names(true)
const B = names(false)
const N = comptime { let scoped p = pick(1, 2, false); p + 1 }
bind main = fn(): {
	println("$A $B ${N}")
	println("${names(true)} ${names(false)}")
}
`

const loanComptimeWant = `xbaab4x!100 xaaab4x!100 3
xbaab4x!100 xaaab4x!100
`

// A method that `@derive` attaches lends what the function behind it lends.
const loanDerivedSrc = `@derivable(name_of: derive_name)
define Named interface [ name_of: fn(self) scoped string, ]

const derive_name[T] = fn(v: T) scoped(v) string: v.name

@derivable(pick: derive_pick)
define Picks interface [ pick: fn(self, by: cl(a: string, b: string) scoped(a, b) string) string, ]

const derive_pick[T] = fn(v: T, by: cl(a: string, b: string) scoped(a, b) string) string: by(v.name, "zz").copy()

@derive(Named, Picks)
define User struct [ name: string, ]

bind show = fn(n: Named): println(n.name_of())

bind main = fn(): {
	let u = User[name: "ada".copy()]
	println(u.name_of())
	let scoped n = u.name_of()
	println(n)
	println(u.pick(cl(a: string, b: string): if(a.len() > b.len()): a else: b))
	show(u)
}
`

const loanDerivedWant = `ada
ada
ada
ada
`

// A call whose lent result nobody uses still runs, and so do the operands of an unused place.
const loanDiscardedSrc = `define Tag struct [ text: string, ]
define Dir struct [ name: string, age: int, tags: [Tag], owner?: ?Dir, ]
define Named interface [ label: fn(self) scoped string, ]

bind Tag.drop = fn(&self): println("-${self.text}")
bind Dir.label = fn(self) scoped string: { println("label"); self.name }
bind Dir.size = fn(self) scoped int: { println("size"); self.age }
bind Dir.first = fn(self) scoped Tag: { println("first"); self.tags[0] }
bind Dir.find = fn(self, found: bool) scoped ?Tag: { println("find ${found}"); if(found): self.tags[0] else: none }
bind Dir.up = fn(self) scoped ?Dir: { println("up"); self.owner? }
bind next = fn(n: &int) int: { println("next ${n}"); n = n + 1; n - 1 }
bind via = fn(n: Named): { n.label(); println("via") }

bind main = fn(): {
	let d = Dir[name: "d".copy(), age: 1, tags: [Tag[text: "t".copy()]], owner?: Dir[name: "o".copy(), age: 2, tags: [], owner?: none]]
	d.label()
	d.size()
	d.first()
	d.find(true)
	d.find(false)
	d.up()
	d.first().text
	if(d.name.len() > 0): d.label() else: d.name
	match(d.tags.len()): when 1: d.first() default: d.first()
	for(i in 0..2): d.label()
	{ d.first() }
	via(d)
	let n = 0
	d.tags[next(&n)]
	d.tags[next(&n) - 1].text
	println("end ${n}")
}
`

const loanDiscardedWant = "label\nsize\nfirst\nfind true\nfind false\nup\nfirst\nlabel\nfirst\nlabel\nlabel\nfirst\nlabel\nvia\n" +
	"next 0\nnext 1\nend 2\n-t\n"

// A lent value that is read as an interface or as an optional is still its owner's to destroy.
const loanConvertedSrc = `define User struct [ name: string, ]
define Node struct [ s: string, kid?: ?Node, ]
define Dir struct [ a: Node, b: Node, u: User, v: User, ]
define Fns struct [
	node: cl(x: Node) scoped(x) Node,
	maybe: cl(x: Node) scoped(x) ?Node,
	user: cl(x: User) scoped(x) User,
]

bind User.to_string = fn(self) string: "<" + self.name + ">"
bind User.drop = fn(&self): println("drop ${self.name}")
bind Node.drop = fn(&self): println("drop ${self.s}")

bind Dir.user = fn(self) scoped User: self.u
bind Dir.find = fn(self, found: bool) scoped ?User: if(found): self.u
bind Dir.node = fn(self, found: bool) scoped ?Node: if(found): self.a
bind Dir.pick = fn(self, i: int) scoped ?Node: match(i): when 0: { self.a } when 1: { self.b } default: none

bind node = fn(s: string) Node: Node[s: s.copy(), kid?: none]
bind dir = fn() Dir: Dir[a: node("a"), b: node("b"), u: User[name: "ada".copy()], v: User[name: "bob".copy()]]
bind show = fn(p: Printable): println(p.to_string())

bind interfaces = fn(d: Dir): {
	let scoped place: Printable = d.u
	show(place)
	let scoped called: Printable = d.user()
	show(called)
	println("${called}")
	for(i in 0..3): {
		let scoped p: Printable = match(i): when 0: d.v when 1: { d.user() } default: "text"
		show(p)
		let scoped q: Printable = if(i == 0): d.user() else: d.v
		show(q)
	}
	let scoped raw: Printable = unsafe d.v
	show(raw)
	let scoped inner: Printable = { let scoped v = d.v; v }
	show(inner)
}

bind unwound = fn(d: Dir, found: bool): {
	let scoped p: Printable = d.find(found) ?? func <-
	show(p)
	let scoped n?: ?Node = d.node(found) ?? func <-
	if(n? as x): println(x.s)
}

bind optionals = fn(d: Dir): {
	let scoped n?: ?Node = { println("block"); d.a }
	if(n? as x): println(x.s)
	let scoped m?: ?Node = { let scoped q = d.b; q }
	if(m? as x): println(x.s)
	for(i in 0..3): if(d.pick(i) as x): println(x.s) else: println("no")
}

bind chained = fn(d: Dir, some: bool): {
	let c?: ?Fns = if(some): Fns[
		node: cl(x: Node) scoped(x) Node: x,
		maybe: cl(x: Node) scoped(x) ?Node: x,
		user: cl(x: User) scoped(x) User: x,
	] else: none
	if(c?.node(d.a) as y): println(y.s) else: println("no")
	if(c?.maybe(d.b) as y): println(y.s) else: println("no")
	if(c?.user(d.u) as y): println(y.name) else: println("no")
}

bind text = fn(found: bool) string: {
	let d = Dir[a: Node[s: "a".copy(), kid?: none], b: Node[s: "b".copy(), kid?: none], u: User[name: "cy".copy()], v: User[name: "di".copy()]]
	let scoped p: Printable = if(found): d.u else: d.v
	let scoped q: Printable = d.find(found) ?? func <- "none".copy()
	p.to_string() + q.to_string()
}

bind main = fn(): {
	let d = dir()
	interfaces(d)
	unwound(d, true)
	unwound(d, false)
	optionals(d)
	chained(d, true)
	chained(d, false)
	println(text(true))
	println(text(false))
}
`

const loanConvertedWant = "<ada>\n<ada>\n<ada>\n<bob>\n<ada>\n<ada>\n<bob>\ntext\n<bob>\n<bob>\n<bob>\n" +
	"<ada>\na\n" + "block\na\nb\na\nb\nno\n" + "a\nb\nada\nno\nno\nno\n" +
	"drop di\ndrop cy\ndrop b\ndrop a\n<cy><cy>\ndrop di\ndrop cy\ndrop b\ndrop a\nnone\n" +
	"drop bob\ndrop ada\ndrop b\ndrop a\n"

// A lent value of a plain type is copied where a value is needed, so its source can change right after.
const loanPlainSrc = `
import "std/sync"

define Size struct [ w: int, h: int, ]
define Box struct [ size: Size, n: int, o?: ?int, name: string, sizes: #[string: Size], ]
define Report struct [ size: Size, n: int, last?: ?int, ]
bind Box.get_size = fn(self) scoped Size: self.size
const Box.get_n = fn(self) scoped int: self.n
bind Box.get_o = fn(self) scoped ?int: self.o?
bind Box.grown = fn(&self) scoped int: { self.n += 1; self.n }
bind Box.twice = fn(self) int: { if(self.n < 0): { func <- self.get_n() }; self.get_n() * 2 }
bind Box.plain_n = fn(self) int: self.get_n()
define Sized interface [ get_size: fn(self) scoped Size, ]
bind size_of = fn(s: Sized) Size: s.get_size()
bind add_one = fn(x: own int) int: { x += 1; x }
bind pick[T] = fn(a: T, b: T, l: bool) scoped(a, b) T: if(l): a else: b
const at_compile_time = fn() int: {
	let b = Box[size: Size[w: 1, h: 2], n: 4, o?: none, name: "c".copy(), sizes: #[]]
	let n = b.get_n()
	b.n = 9
	let xs = [b.get_n()]
	n * 100 + xs[0]
}

bind main = fn(): {
	let b = Box[size: Size[w: 1, h: 2], n: 1, o?: 7, name: "b".copy(), sizes: #["a": Size[w: 5, h: 6]]]
	let size = b.get_size()
	b.size.w = 10
	size.h += 20                                   // a copy, so this changes only it
	println("${size.w} ${size.h} ${b.size.w} ${b.size.h}")

	let n = b.get_n()
	b.n = 5
	let r = Report[size: b.get_size(), n: b.get_n(), last?: b.get_o()]
	let list = [b.get_n(), b.grown(), b.grown()]
	list.push(b.get_n())
	b.n = b.get_n() + 1
	n = b.get_n()
	b.o? = none
	println("$n ${r.size.w} ${r.n} ${r.last? ?? 0} $list ${b.twice()} ${b.plain_n()} ${add_one(b.get_n())}")

	let o = b.get_o() ?? -1
	b.o? = 3
	let p? = b.get_o()
	b.o? = none
	let from_if = if(b.n > 1): b.get_n() else: 0
	let from_block = { b.get_n() }
	let all = for(i in 0..2): b.grown()
	b.n = 0
	println("$o ${p? ?? 0} $from_if $from_block $all ${size_of(b).w}")

	let s = b.sizes.must_at("a")
	b.sizes.insert("b", s)
	s.w = 1
	let t = b.sizes.at("b") ?? func <-
	b.sizes.clear()
	println("${s.w} ${t.w} ${b.sizes.len()}")

	let x = 1
	let y = pick(x, 2, true)
	x = 3
	let read = cl() int: b.get_n()
	let cell = sync.OnceCell[int].new()
	let stored = cell.get_or_init(cl() int: 8)
	println("$y ${read()} $stored ${comptime at_compile_time()}")
}
`

const loanPlainWant = `1 22 10 2
8 10 5 7 [5, 6, 7, 7] 16 8 9
-1 3 8 8 [9, 10] 10
1 5 0
1 0 8 409
`

// Two function types can differ only in whether they lend: `scoped ?V` lends for every V, and a
// `scoped ?Node[Ref[int]]` is a new value. They pass the result back in different ways.
func TestLendingFunctionTypes(t *testing.T) {
	t.Parallel()
	got := runInlineStrict(t, "lending_function_types", `define Node[T] struct [name: string, next?: ?Node[T], v: T]
define Dir[V] struct [a?: ?V, n: int]
bind first_of[V] = fn(d: Dir[V]) scoped(d) ?V: d.a?
bind lent[V] = fn(d: Dir[V], f: fn(d: Dir[V]) scoped(d) ?V) bool: if(f(d) as v): true else: false
bind use[V] = fn(d: Dir[V]) bool: lent(d, fn(e: Dir[V]) scoped(e) ?V: first_of(e))
bind given = fn(d: Dir[Node[Ref[int]]], f: fn(d: Dir[Node[Ref[int]]]) scoped(d) ?Node[Ref[int]]) string: { let v? = f(d); if(v?): v.name.copy() else: "none" }
bind make = fn(d: Dir[Node[Ref[int]]]) scoped(d) ?Node[Ref[int]]: if(d.a? as a): Node[Ref[int]][name: "new" + a.name, next?: none, v: a.v] else: none
bind main = fn(): {
	let i = 1
	{
		let xs = Dir[Node[Ref[int]]][a?: Node[Ref[int]][name: "a" + "b", next?: none, v: &i], n: 1]
		println("${use(xs)}")
		println(given(xs, make))
	}
}
`, false)
	if want := "true\nnewab\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// A lending function that never returns and isn't called still has its result type.
func TestLendingFunctionNotCalled(t *testing.T) {
	t.Parallel()
	if got := runInlineStrict(t, "lending_function_not_called", `define Node struct [name: string, next?: ?Node]
define Dir struct [n: int]
bind Dir.first = fn(self) scoped ?Node: panic("no")
bind main = fn(): println(1)
`, false); got != "1\n" {
		t.Errorf("got %q", got)
	}
}
