package tests

import "testing"

// Everything in std/raw's pointers and memory, imported under another name and next to types and
// functions of the program that have the same names.
func TestRawPointers(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "raw_pointers", `
import "std/raw" as mem

define Pair struct [a: int, b: string]
// A program's own types and functions may have the names std/raw uses.
define Ptr[T] struct [here: T]
define Lock struct [n: int]
bind alloc = fn(n: int) int: n * 2
bind free = fn(x: int) int: x + 1
bind Ptr[T].add = fn(self, n: int) int: n + 1

bind first[T] = fn(p: mem.Ptr[T]) T: unsafe p.read()

bind main = fn(): unsafe {
	let p = mem.alloc[Pair](2)
	p.write(Pair[a: 1, b: "one".copy()])
	p.add(1).write(Pair[a: 2, b: "two".copy()])
	println("${(*p).b} ${p[1].b} ${p.add(1).cast[int]().read()}")
	let one = p.read()
	let two = first(p.add(1))
	println("${one.b} ${two.a}")
	let q = mem.from_addr[Pair](p.addr())
	println("${q == p} ${p.is_null()} ${mem.null[int]().is_null()}")
	mem.free(p)
	let n: mem.Ptr[int] = mem.alloc(3)
	for(i in 0..3): n.add(i).write(i * i)
	n = mem.realloc(n, 5)
	println(n[2])
	mem.free(n)
	let maybe?: ?mem.Ptr[int] = none
	println((maybe?.addr()) ?? u64(7))
	let k = 5
	maybe? = mem.addr_of(k)
	println(maybe?.read() ?? 0)
	println(maybe?.add(1).add(-1).read() ?? 0)
	println(mem.string_at(mem.c_str("hello")) + mem.string_from(mem.c_str("abc"), 2))
	println(mem.strlen(mem.c_str("four")))
	println(mem.compare_bytes(mem.c_str("abc"), mem.c_str("abd"), 3))
	println("${alloc(4)} ${free(1)} ${Ptr[int][here: 1].add(4)} ${Lock[n: 3].n}")
	let f = mem.zero_bytes
	f(mem.addr_of(k).cast[u8](), 8)
	println(k)
}
`, `one two 2
one 2
true false true
4
7
5
5
helloab
4
-1
8 2 5 3
0`)
}

// Values are neither copied nor destroyed on their way through memory.
func TestRawMovesValues(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "raw_moves", `
import "std/raw"

define Loud struct [name: string]
bind Loud.drop = fn(&self): println("drop ${self.name}")

bind main = fn(): unsafe {
	let p = raw.alloc_uninit[Loud](2)
	p.write(Loud[name: "a"])
	p.add(1).write(Loud[name: "b"])
	p = raw.realloc(p, 40)
	{
		let first = p.read()
		println("read ${first.name}")
	}
	p.write(Loud[name: "c"])
	raw.free(p)
	println("freed")
	raw.free(raw.null[Loud]())
}
`, "read a\ndrop a\nfreed")
}

// LOW-747: a program can give pointers methods of its own.
func TestRawPointerMethods(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "raw_methods", `
import "std/raw"
bind raw.Ptr[T].at = fn(self, n: int) raw.Ptr[T]: unsafe self.add(n)
bind raw.Ptr[T].swap_with = fn(self, other: raw.Ptr[T]): unsafe {
	let a = self.read()
	self.write(other.read())
	other.write(own a)
}
bind main = fn(): unsafe {
	let p = raw.alloc[string](2)
	p.write("a".copy())
	p.at(1).write("b".copy())
	p.swap_with(p.at(1))
	println("${p[0]} ${p[1]}")
	let _ = p.read()
	let _ = p.at(1).read()
	raw.free(p)
}
`, "b a")
}

// LOW-746: `*p = v` and `p[i] = v` destroy the value they replace, once, like any other assignment;
// only `p.write(v)` doesn't.
func TestRawAssignmentDestroysOldValue(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "raw_assign", `
import "std/raw"
define Loud struct [name: string]
bind Loud.drop = fn(&self): println("drop ${self.name}")
bind loud = fn(name: string) Loud: Loud[name: name.copy()]
define Two struct [a: Loud, b: Loud]
bind set[T] = fn(p: raw.Ptr[T], v: own T): unsafe { *p = own v }
bind next = fn(n: &int) int: { n += 1; n - 1 }
bind main = fn(): {
	unsafe {
		let p = raw.alloc[Loud](2)
		p.write(loud("a"))
		p.add(1).write(loud("b"))
		println("star")
		*p = loud("c")
		println("index")
		p[1] = loud("d")
		println("generic")
		set(p, loud("e"))
		println("once")
		let n = 0
		*p.add(next(&n)) = loud("f")
		println(n)
		println("free")
		let _ = p.read()
		let _ = p.add(1).read()
		raw.free(p)
		let q = raw.alloc[Two](1)
		q.write(Two[a: loud("x"), b: loud("y")])
		(*q).a = loud("z")
		println("two")
		*q = Two[a: loud("1"), b: loud("2")]
		println("end")
		let _ = q.read()
		raw.free(q)
	}
}
`, `star
drop a
index
drop b
generic
drop c
once
drop e
1
free
drop x
two
drop y
drop z
end
drop 2
drop 1
drop d
drop f`)
}

// The example from raw.Buffer's documentation, with values that need destroying.
func TestRawBuffer(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "raw_buffer", `
import "std/raw"

define Stack[T] struct [_items: raw.Buffer[T], _len: int]

bind Stack[T].new = fn() Stack[T]: Stack[T][_items: raw.Buffer[T].new(0), _len: 0]

bind Stack[T].push = fn(&self, value: own T): {
	if(self._len == self._items.cap()): self._items.resize(self._len * 2 + 4)
	unsafe self._items.ptr().add(self._len).write(own value)
	self._len += 1
}

bind Stack[T].pop = fn(&self) ?T: {
	if(self._len == 0): func <- none
	self._len -= 1
	unsafe self._items.ptr().add(self._len).read()
}

bind Stack[T].drop = fn(&self): { while(self._len > 0): { let _ = self.pop() } }

define Loud struct [n: int]
bind Loud.drop = fn(&self): println("drop ${self.n}")

bind main = fn(): {
	let s = Stack[Loud].new()
	for(i in 0..5): s.push(Loud[n: i])
	if(s.pop() as top): println("top ${top.n}")
	let names = Stack[string].new()
	for(i in 0..100): names.push("name $i")
	println("${names.pop() ?? "none"} ${names._len}")
	bind words = Stack[string].new()
	println(words._len)
}
`, "top 4\ndrop 4\nname 99 99\n0\ndrop 3\ndrop 2\ndrop 1\ndrop 0")
}
