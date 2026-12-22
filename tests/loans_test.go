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
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if out := runInlineStrict(t, "loan_"+c.name, c.src, false); out != c.want {
				t.Fatalf("got:\n%s\nwant:\n%s", out, c.want)
			}
		})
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
