package tests

import "testing"

// A method that has the name of one that printing, copying, comparing or hashing uses, but another
// signature, is called only by name. Both backends used to call it anyway.
func TestMethodsNamedLikeStandardOnes(t *testing.T) {
	t.Parallel()
	const want = "abcd/7\nabcd*2\ntrue 3 4\n1\nxy -> z\nfile xy\nxy\nname\nname\n4\n5 true 0x5/3 true true\nshape 2 true\n2\n"
	if out := runInlineStrict(t, "named_like_standard", namedLikeStandardSrc, false); out != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out, want)
	}
}

const namedLikeStandardSrc = `define Text struct [name: string]
bind Text.to_string = fn(self, width: int) string: "${self.name}/$width"
bind Text.copy = fn(self, times: int) Text: Text[name: "${self.name}*$times"]
bind Text.eq = fn(self, n: int) bool: self.name.len() == n
bind Text.cmp = fn(self, n: int) int: self.name.len() - n
bind Text.hash = fn(self) int: self.name.len()

define File struct [path: string]
bind File.copy = fn(from: string, to: string) string: "$from -> $to"
bind File.to_string = fn(path: string) string: "file $path"

define Name struct [text: string]
bind Name.to_string = fn(self) scoped string: self.text
bind Name.copy = fn(self) scoped Name: self

define Hex int
bind Hex.to_string = fn(self, digits: int) string: "0x${int(self)}/$digits"
bind Hex.eq = fn(self, o: string) bool: o.len() == int(self)

define Shape enum [dot, line: int]
bind Shape.to_string = fn(self, n: int) string: "shape $n"
bind Shape.eq = fn(self, n: int) bool: n == 1

bind main = fn(): {
	let t = Text[name: "ab" + "cd"]
	println(t.to_string(7))
	println(t.copy(2).name)
	println("${t.eq(4)} ${t.cmp(1)} ${t.hash()}")
	let ts = [own t]
	println(ts.len())
	let f = File[path: "x" + "y"]
	println(File.copy(f.path, "z"))
	println(File.to_string(f.path))
	let fs = [own f]
	println(fs[0].path)
	let n = Name[text: "na" + "me"]
	println(n.to_string())
	println(n.copy().text)
	let ns = [own n]
	println(ns[0].to_string().len())
	let h = Hex(5)
	println("$h ${h == Hex(5)} ${h.to_string(3)} ${h.eq("abcde")} ${[h].contains(Hex(5))}")
	let s = Shape.line(3)
	println("${s.to_string(2)} ${s.eq(1)}")
	let ss = [own s, Shape.dot]
	println(ss.len())
}
`
