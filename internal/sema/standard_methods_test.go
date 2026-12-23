package sema_test

import "testing"

// Printing, copying, comparing, hashing and `+` use a type's method only if it has the signature of
// the interface in std/core. Any other method with that name is an ordinary one.
func TestStandardMethodSignatures(t *testing.T) {
	const s = "define S struct [name: string]\n"
	const from = "let s = S[name: \"a\"]; "
	const eq, ord = "bind S.eq = fn(self, o: S) bool: true\n", "bind S.cmp = fn(self, o: S) int: 0\n"
	for _, c := range []struct{ name, method, body, want string }{
		{"to_string", "to_string = fn(self) string: self.name.copy()", `println(s); println("$s")`, ""},
		{"to_string, inferred", "to_string = fn(self): self.name.copy()", `println(s); println("$s")`, ""},
		{"to_string lends", "to_string = fn(self) scoped string: self.name", `println(s)`, "Printable"},
		{"to_string lends, hint", "to_string = fn(self) scoped string: self.name", `println(s)`, "its `to_string` lends the result; it has to give a new one: `fn(self) string`"},
		{"to_string lends, in a string", "to_string = fn(self) scoped string: self.name", `let x = "a $s"; println(x)`, "Printable"},
		{"to_string gives a number", "to_string = fn(self) int: 3", `println(s)`, "Printable"},
		{"to_string takes a number", "to_string = fn(self, n: int) string: \"$n\"", `println(s)`, "Printable"},
		{"to_string changes", "to_string = fn(&self) string: \"\"", `println(s)`, "Printable"},
		{"to_string without self", "to_string = fn(s: S) string: s.name.copy()", `println(s); println(s.to_string())`, ""},
		{"static to_string", "to_string = fn() string: \"\"", `println(s)`, "Printable"},
		{"in a bound", "to_string = fn(self) scoped string: self.name\nbind p[T: Printable] = fn(x: T): println(x)", `p(s)`, "does not satisfy interface Printable"},
		{"called by name", "to_string = fn(self, n: int) string: \"$n\"", `println(s.to_string(1))`, ""},
		{"lent by name", "to_string = fn(self) scoped string: self.name", `println(s.to_string())`, ""},

		{"copy lends", "copy = fn(self) scoped S: self", `let xs = [own s]; let ys = xs.copy(); println(ys.len())`, "Copyable"},
		{"copy takes a number", "copy = fn(self, n: int) S: S[name: \"$n\"]", `let xs = [s.copy(1)]; println(xs.len())`, ""},
		{"copy takes a number, in a list", "copy = fn(self, n: int) S: S[name: \"$n\"]", `let xs = [own s]; let ys = xs.copy(); println(ys.len())`, "Copyable"},
		{"copy keeps a reference", "len = fn(self) int: 1\ndefine V scoped struct [r: Ref[S], xs: [int]]\nbind V.copy = fn(self) scoped V: V[r: self.r, xs: self.xs.copy()]",
			`let xs = [V[r: &s, xs: [1]]]; let ys = xs.copy(); println(ys.len())`, ""},

		{"eq gives a number", "eq = fn(self, o: S) int: 3", `let b = S[name: "b"]; println(s == b)`, "`==`"},
		{"eq with another type", "eq = fn(self, o: int) bool: true", `let b = S[name: "b"]; println(s == b)`, "`==`"},
		{"cmp gives a bool", "cmp = fn(self, o: S) bool: true", `let b = S[name: "b"]; println(s < b)`, "`<`"},
		{"cmp gives a bool, hint", "cmp = fn(self, o: S) bool: true", `let b = S[name: "b"]; println(s < b)`, "another signature than `fn(self, other: S) int`"},
		{"hash gives a number", "hash = fn(self) int: 3\n" + eq, `let m = #[own s]; println(m.len())`, "Hashable"},
		{"all", "hash = fn(self) u64: 3\n" + eq + ord, `let b = S[name: "b"]; println(s < b or s == b); let m = #[own s]; println(m.len())`, ""},

		{"add lends", "add = fn(self, o: S) scoped(self) S: self", `let t = s + s; println(t.name)`, "operator `+` is not defined on S"},
		{"add_assign with add that lends", "add = fn(self, o: S) scoped(self) S: self", `s += S[name: "b"]; println(s.name)`, "operator `+=` is not defined on S"},
	} {
		runPropCase(t, c.name, s+"bind S."+c.method+"\n", from+c.body, c.want)
	}

	// With such a method, a `define X Y` is still used like Y.
	runPropCase(t, "define X Y", "define D string\nbind D.to_string = fn(self) int: 3\nbind D.eq = fn(self, o: int) bool: true\n",
		`let d = D("a"); println(d); println(d == D("b")); println(d.to_string() + 1); println(d.eq(1))`, "")
}
