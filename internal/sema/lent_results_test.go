package sema_test

import "testing"

// A lent result can't be unwrapped with `??`: that takes the success value out and throws a failure away.
func TestLentResultFallback(t *testing.T) {
	const decls = `
define Res result [ value: string, err: string, ]
define Num result [ value: int, err: int, ]
define Box struct [ r!: Res, n!: Num, note?: ?string, fallback: string, ]
bind Box.res = fn(self) scoped Res: self.r!
bind Box.opt = fn(self) scoped ?string: self.note?
bind mk = fn() Res: Res.value("new" + "")
bind box = fn() Box: Box[r!: Res.err("boom" + ""), n!: Num.err(1), note?: none, fallback: "f" + ""]
`
	const no = "is lent, so it can't be unwrapped with `??`"
	for _, c := range []struct{ name, fn, body, want string }{
		{"field", ``, `let b = box(); let scoped s = b.r! ?? b.fallback; println(s)`, no},
		{"lending call", ``, `let b = box(); let scoped s = b.res() ?? b.fallback; println(s)`, no},
		{"part of a branch", ``, `let b = box(); let scoped s = if(true): b.r! ?? b.fallback else: b.fallback; println(s)`, no},
		{"branches", ``, `let b = box(); let scoped s = (if(true): b.r! else: b.res()) ?? b.fallback; println(s)`, no},
		{"unwind", ``, `let b = box(); let scoped s = b.r! ?? func <-; println(s)`, no},
		{"unwind from a call", ``, `let b = box(); let scoped s = b.res() ?? func <-; println(s)`, no},
		{"lending function", `bind Box.get = fn(self) scoped string: self.r! ?? self.fallback`, `println(box().get())`, no},
		{"early return", `bind Box.get = fn(self) scoped string: { func <- self.r! ?? self.fallback }`, `println(box().get())`, no},

		{"new result", ``, `let b = box(); let scoped s = mk() ?? b.fallback; println(s)`, "but this one is new"},
		{"optional", ``, `let b = box(); let scoped s = b.note? ?? b.fallback; println(s)`, ""},
		{"lent optional", ``, `let b = box(); let scoped s = b.opt() ?? b.fallback; println(s)`, ""},
		{"plain result", ``, `let b = box(); let scoped n = b.n! ?? 3; println(n)`, ""},
		{"match", ``, `let b = box(); let scoped s = match(b.r!): when value(v): v default: b.fallback; println(s)`, ""},
		{"owned", ``, `let r! = mk(); let s = r! ?? "x".copy(); println(s)`, ""},
	} {
		runPropCase(t, c.name, decls+c.fn+"\n", c.body, c.want)
	}
}
