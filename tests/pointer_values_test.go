package tests

import (
	"strings"
	"testing"
)

// The places where a pointer goes through to the value it points at (§7.6), at run time and at compile time.
const pointerValuesSrc = `
define V2 struct [x: int, y: int]
const V2.add = fn(self, o: V2) V2: V2[x: self.x + o.x, y: self.y + o.y]
const V2.cmp = fn(self, o: V2) int: self.x - o.x
define Box struct [n: int, o?: ?int, f: float]
@derive(Equatable)
define Color enum [red, green]
define Meters int
define All struct [a: int, b: int, flag: bool, f: float, v: V2, small: u8, ch: char, color: Color, s: string]
const new_all = fn() All: All[a: 5, b: 3, flag: true, f: 1.5, v: V2[x: 1, y: 2], small: 250, ch: 'c', color: Color.green, s: "ab".copy()]

const ret = fn(n: Ref[int]) int: n
const ret2 = fn(n: Ref[int], c: bool) int: { if(c): { func <- n }; n }
const infer = fn(n: Ref[int], c: bool): { if(c): { func <- 0 }; n }
const own_arg = fn(n: own int) int: { n += 1; n }
const opt_arg = fn(n?: own ?int) int: n? ?? -1
const first = fn(xs: [Ref[int]]) scoped(xs) ?Ref[int]: if(xs.len() > 0): xs[0] else: none

const operators = fn(n: Ref[int], k: Ref[int], fl: Ref[bool], fr: Ref[float], vr: Ref[V2], sm: Ref[u8], c: Ref[char], cr: Ref[Color], sr: Ref[string]) [string]: {
	let xs = [10, 20, 30, 40, 50, 60]
	let out = ["arith ${n + 1} ${1 + n} ${n + k} ${n - k} ${n * k} ${n / k} ${n % k} ${n & k} ${n | k} ${n ^ k} ${n << k} ${1 << k} ${n >> 1}"]
	out.push("unary ${-n} ${~n} ${not fl} ${-fr} ${fr * 2.0}")
	out.push("cmp ${n < k} ${n > 4} ${4 >= n} ${n == 5} ${5 == n} ${n != 5} ${n == k} ${n == n.copy()} ${*n == *k} ${sm == 250} ${sm + 5} ${c == 'c'} ${c < 'd'} ${cr == Color.green} ${Color.red == cr}")
	out.push("logic ${fl and n > 1} ${not fl or fl}")
	let w = vr + vr
	let w2 = vr + V2[x: 10, y: 10]
	out.push("add ${w.x} ${w.y} ${w2.x} ${w2.y} ${sr + "c"} ${"c" + sr} ${sr + sr} ${sr == "ab"} ${"ab" != sr} ${sr < "b"}")
	out.push("index ${xs[k]} ${xs[k..n]} ${xs[..k]} ${xs[k..]} ${xs.must_get(k)}")
	let sum = 0
	for(i in k..n): sum += i
	for(i in 0..=k): { sum += i }
	out.push("range $sum ${min(n, k)} ${max(n, 9)}")
	out.push("convert ${float(n)} ${u8(n)} ${int(sm)} ${int(c)} ${int(Meters(n))} ${char(97 + k)} ${string(c)}")
	if(fl): out.push("if")
	let m = match:
		when fl: "match"
		default: "no"
	out.push(m.copy())
	while(fl): { *fl = false }
	out.push("while $fl")
	out
}

const stores = fn(n: Ref[int], k: Ref[int], fr: Ref[float], sm: Ref[u8], vr: Ref[V2], sr: Ref[string]) [string]: {
	let q: int = n
	let o?: ?int = n
	let box = Box[n: n, o?: k, f: fr]
	box.n = k
	box.o? = n
	let xs = [10, 20, 30, 40, 50, 60]
	xs[0] = k
	xs[k] = n
	xs.push(n)
	let ys: [int] = [n, k, 1]
	let zs = [1, n, k]
	let t: +[int, float] = +[n, fr]
	let mp: #[int: int] = #[n: k]
	mp[k] = n
	mp.insert(9, n)
	let out = ["store $q ${o? ?? 0} ${box.n} ${box.o? ?? 0} ${box.f} $xs $ys $zs ${t.0} ${t.1} ${mp[n]} ${mp[k]} ${mp[9]}"]
	out.push("ret ${ret(n)} ${ret2(n, true)} ${ret2(n, false)} ${infer(n, true)} ${infer(n, false)} ${own_arg(n)} ${opt_arg(n)}")
	n += 1; n -= k; n *= 4; n /= 2; n <<= 1; n |= 1; n &= 7; n ^= k; n += n; n %= 100
	fr += 0.5; sm += 5; vr += vr; vr += V2[x: 1, y: 1]; sr += "z"; q += n; q <<= k
	n += k
	out.push("assign $n $fr $sm ${vr.x} ${vr.y} $sr $q")
	*n = 5
	let j = if(n > 1): n else: 0
	let j2 = if(n > 1): 0 else: n
	let j3 = match(k):
		when 3: n
		default: 1
	let blk: int = { let z = 8; let zr = (&z); zr }
	let cl2 = cl() int: n
	let cl3 = cl(x: int) int: x + n
	n += 1
	out.push("join $j $j2 $j3 $blk ${cl2()} ${cl3(1)}")
	let rs = [n, k]
	let none_yet: [Ref[int]] = []
	let g: int = first(rs) ?? func <- out
	let h = first(rs) ?? 0
	let h2 = first(none_yet) ?? 7
	let s1 = first(none_yet) ?? first(rs) ?? 9
	*n = 50
	out.push("opt $g $h $h2 $s1")
	g = first(rs) ?? func <- out
	out.push("$g")
	g = first(none_yet) ?? func <- out
	out.push("unreachable")
	out
}

const nested = fn(n: Ref[int], k: Ref[int], xs: Ref[[int]]) [string]: {
	xs += [k]
	xs[0] += k
	xs[k] = n
	xs[1..k].len()
	let lists = "$xs"
	let n2 = n
	let rr = (&n2)
	let out = [own lists, "nested ${rr + 1} ${rr == n} ${n == rr} ${rr == 5} ${rr < k} ${-rr} ${xs[k]} ${xs[rr]} ${ret(rr)} ${rr + rr}"]
	let q: int = rr
	let same: Ref[int] = rr
	rr += 1
	*same += 1
	out.push("$q $n ${same == n}")
	*rr = k
	*rr += 10
	out.push("$n $k ${rr == k}")
	out
}

const all = fn() string: {
	let a = 5; let b = 3; let flag = true; let f = 1.5; let v = V2[x: 1, y: 2]; let small: u8 = 250
	let ch = 'c'; let color = Color.green; let s = "ab".copy()
	let out = operators((&a), (&b), (&flag), (&f), (&v), (&small), (&ch), (&color), (&s))
	a = 5; b = 3; f = 1.5
	out += stores((&a), (&b), (&f), (&small), (&v), (&s))
	a = 5; b = 3
	let xs = [1, 2, 3, 4, 5, 6, 7]
	out += nested((&a), (&b), (&xs))
	out.join("\n")
}

bind main = fn(): {
	let at_runtime = all()
	println(at_runtime)
	const at_compile_time = comptime all()
	println(at_runtime == at_compile_time)
}
`

const pointerValuesWant = `arith 6 6 8 2 15 1 2 1 7 6 40 8 2
unary -5 -6 false -1.5 3
cmp false true false true true false false true false true 255 true true true false
logic true true
add 2 4 11 12 abc cab abab true false true
index 40 [40, 50] [10, 20, 30] [40, 50, 60] 40
range 13 3 9
convert 5 5 250 99 5 d c
if
match
while false
store 5 5 3 5 1.5 [3, 20, 30, 5, 50, 60, 5] [5, 3, 1] [1, 5, 3] 5 1.5 3 5 5
ret 5 5 5 0 5 6 5
assign 15 2 255 3 5 abz 136
join 5 0 5 8 6 7
opt 6 6 7 6
50
[4, 2, 3, 5, 5, 6, 7, 3]
nested 6 true true true false -5 5 6 5 10
5 7 true
7 13 true
true
`

// A pointer type of the program's own instead of Ref.
const ownPointerDecls = `
import "std/raw"

@unsafe_guarantee(Pointer)
define P[T] scoped struct [_at: raw.Ptr[T]]
bind P[T].target = fn(self) raw.Ptr[T]: self._at
bind P[T].eq = fn(self, other: P[T]) bool: self._at == other._at
bind p_of[T] = fn(v: &T) scoped(v) P[T]: unsafe P[T][_at: raw.addr_of(v)]
`

func TestPointersAsValues(t *testing.T) {
	t.Parallel()
	if got := runBothBackends(t, "ref_values", pointerValuesSrc); got != pointerValuesWant {
		t.Errorf("Ref: got:\n%s\nwant:\n%s", got, pointerValuesWant)
	}
	src, _, _ := strings.Cut(pointerValuesSrc, "bind main")
	src = strings.NewReplacer("Ref[", "P[", "(&", "p_of(&", "\nconst ", "\nbind ").Replace(src)
	want := strings.TrimSuffix(pointerValuesWant, "true\n")
	if got := runBothBackends(t, "own_pointer_values", ownPointerDecls+src+"\nbind main = fn(): println(all())\n"); got != want {
		t.Errorf("own pointer type: got:\n%s\nwant:\n%s", got, want)
	}
}

// Values that own memory, values read out of a block that destroys what they are in, and lent results.
const pointerOwnersSrc = `
define Node struct [name: string, id: int]
bind node = fn(id: int) Node: Node[name: "n$id", id: id]
bind same = fn(r: Ref[Node]) scoped(r) Node: r
bind pick = fn(r: Ref[Node], other: Ref[Ref[Node]], c: bool) scoped(r, other) Node: { if(c): { func <- r }; if(r.id > 9): r else: other }
bind maybe = fn(r: Ref[Node], c: bool) scoped(r) ?Node: if(c): r else: none
bind from_arena = fn() int: { let a = Arena.new(); a.alloc(9) }
bind early = fn(b: bool) int: { let a = Arena.new(); if(b): { func <- a.alloc(3) }; a.alloc(4) + a.alloc(5) }
define Drops struct [n: int]
bind Drops.drop = fn(&self): println("drop ${self.n}")
bind Drops.ref_n = fn(&self) scoped Ref[int]: &self.n
bind Drops.maybe_n = fn(&self) scoped ?Ref[int]: &self.n
define Printed struct [v: Printable]

bind main = fn(): {
	let a = Arena.new()
	let s = a.alloc("hello".copy())
	s += " world"
	let up = s + "!"
	println("$up ${s.len()} ${s == "hello world"} ${s < "i"}")
	*s = "new".copy()
	println(s)

	let total: int = { let ar = Arena.new(); let xs = ar.alloc([1, 2, 3]); xs += [4]; xs.len() + { let z = ar.alloc(1); z } }
	println("$total ${from_arena()} ${early(true)} ${early(false)}")

	let n = a.alloc(node(1))
	let m = a.alloc(node(2))
	let mm = a.alloc(m)
	{
		let scoped one: Node = n
		let scoped two = pick(n, mm, false)
		println("${one.name} ${two.name} ${same(n).name} ${pick(n, mm, true).id}")
	}
	if(maybe(n, true) as v): println(v.name)
	println((maybe(n, false)?.id ?? 0) + n.id)

	let d = Drops[n: 5]
	let k: int = d.ref_n()
	let g: int = d.maybe_n() ?? func <-
	let h = d.maybe_n() ?? 0
	println("$k $g $h ${d.ref_n() + 1}")
	let p = Printed[v: a.alloc(7)]
	println(p.v.to_string())

	let refs = [a.alloc(3), a.alloc(1), a.alloc(2)]
	let sum = 0
	for(r in refs): { r *= 10; sum += r }
	let tens: [int] = for(r in refs): r
	println("$sum $tens ${max(refs[0], refs[1])}")

	let small: u8 = 200
	let q = &small
	q += 55
	println(q)
}
`

const pointerOwnersWant = `hello world! 11 true true
new
5 9 3 9
n1 n2 n1 1
n1
1
5 5 5 6
7
60 [30, 10, 20] 30
255
drop 5
`

func TestPointersToOwners(t *testing.T) {
	t.Parallel()
	if got := runBothBackends(t, "pointer_owners", pointerOwnersSrc); got != pointerOwnersWant {
		t.Errorf("got:\n%s\nwant:\n%s", got, pointerOwnersWant)
	}
}
