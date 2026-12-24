package sema_test

import "testing"

const pointerDecls = `
@unsafe_guarantee(Pointer)
define P[T] scoped struct [_at: raw.Ptr[T]]
bind P[T].target = fn(self) raw.Ptr[T]: self._at
bind P[T].id = fn(self) string: "pointer"

define Node struct [name: string, id: int, kids: [int], next?: ?P[Node]]
bind Node.eat = fn(own self) string: self.name.copy()
bind Node.id_of = fn(self) int: self.id
bind Node.bump = fn(&self): { self.id += 1 }

bind take = fn(n: own Node): {}
bind take_int = fn(n: own int): {}
bind on_node = fn(n: Node) int: n.id
bind on_str = fn(n: string) int: n.len()
bind change = fn(n: &Node): { n.id += 1 }
bind swap_ptr = fn(p: &P[Node], q: P[Node]): {}
bind elem[T: Copyable] = fn(xs: [T]) T: xs[0].copy()
bind on_ptr = fn(p: P[Node]) int: p.id
bind node = fn() Node: Node[name: "a", id: 1, kids: [1], next?: none]
`

// The uses of a pointer type (section 3.1 of design/references.md).
func TestPointerTypes(t *testing.T) {
	const r = `let a = node(); let r = unsafe P[Node][_at: raw.addr_of(a)]; let i = unsafe P[int][_at: raw.addr_of(a.id)]; `
	for _, c := range []struct{ name, body, want string }{
		{"fields and methods", r + `r.id = 2; r.kids.push(3); r.bump(); let n: int = r.id_of(); println("$n ${r.name} ${r.kids[0]}")`, ""},
		{"through a bind", r + `bind b = r; b.id = 2; b.bump()`, ""},
		{"own method first", r + `let s: string = r.id(); let n: int = (*r).id; println("$s $n")`, ""},
		{"star", r + `*i = 3; *i += 1; let n: int = *i; println("$n $i")`, ""},
		{"arguments", r + `let _ = on_node(r); change(&r); let _ = on_ptr(r); swap_ptr(&r, r)`, ""},
		{"inferred element", `let xs = [1, 2]; let p = unsafe P[[int]][_at: raw.addr_of(xs)]; let n: int = elem(p); println("$n")`, ""},
		{"printed", r + `println(i); println("$i")`, ""},
		{"optional chain", r + `r.next? = r; let n = r.next?.id ?? 0; r.next?.bump(); let m = r.next?.id_of() ?? 0; println("$n $m")`, ""},

		{"own argument", r + `take(own r)`, "a P[Node] doesn't own what it points at"},
		{"own self method", r + `let _ = r.eat()`, "cannot call consuming `own self` method \"eat\" through P[Node]"},
		{"move out by star", r + `let whole = *r; println(whole.name)`, "cannot move a value of type Node out of a P[Node], which doesn't own it"},
		{"move out a field", r + `let s = own r.name; println(s)`, "cannot move Resource field \"name\""},
		{"wrong type", r + `let _ = on_str(r)`, "argument 1 expects `string`, but this is `P[Node]`"},
		{"unknown field", r + `let _ = r.nothing`, "struct Node has no field \"nothing\""},
		{"raw pointers stay unsafe", `let n = 1; let p = unsafe raw.addr_of(n); let _ = *p`, "requires `unsafe`"},
		{"outlives its value", r + `let keep = r; { let b = node(); keep = unsafe P[Node][_at: raw.addr_of(b)] }; println(keep.name)`, ""}, // made in unsafe code
		{"by-field rule", r + `for(k in r.kids): { r.kids.push(k) }`, "r"},
		{"by-field rule on a copy", r + `let q = r; for(k in r.kids): { q.kids.push(k) }`, "Node.kids"},
		{"by-field rule on another field", r + `let q = r; for(k in r.kids): { q.id = k }`, ""},
	} {
		runPropCase(t, c.name, pointerDecls, c.body, c.want)
	}
}

func TestPointerDeclarations(t *testing.T) {
	const claim = "@unsafe_guarantee(Pointer)\n"
	const st = "define Q[T] scoped struct [_at: raw.Ptr[T]]\n"
	for _, c := range []struct{ name, decls, want string }{
		{"no guarantee", st + "bind Q[T].target = fn(self) raw.Ptr[T]: self._at\nbind use = fn(q: Q[Node]) int: q.kids.len()\n", "has no field \"kids\""},
		{"no target", claim + st, "`target: fn(self) raw.Ptr[T]`"},
		{"wrong target", claim + st + "bind Q[T].target = fn(self) int: 1\n", "`target: fn(self) raw.Ptr[T]`"},
		{"changing target", claim + st + "bind Q[T].target = fn(&self) raw.Ptr[T]: self._at\n", "`target: fn(self) raw.Ptr[T]`"},
		{"not generic", claim + "define Q struct [_at: raw.Ptr[int]]\nbind Q.target = fn(self) raw.Ptr[int]: self._at\nbind use = fn(q: Q) int: *q + 1\n", ""},
		{"not generic, no target", claim + "define Q struct [_at: raw.Ptr[int]]\n", "`target: fn(self) raw.Ptr[T]`"},
		{"condition", "@unsafe_guarantee(Pointer when T: Plain)\n" + st, "`Pointer` can't have a `when` condition"},
	} {
		runPropCase(t, c.name, pointerDecls+c.decls, "", c.want)
	}
}

// A pointer goes through to its value wherever a value is needed, and `*` says so where the pointer itself is
// possible too.
func TestPointerAsValue(t *testing.T) {
	const decls = pointerDecls + `
define V struct [x: int]
bind V.add = fn(self, o: V) V: V[x: self.x + o.x]
bind least[T: Comparable + Copyable] = fn(a: T, b: T) T: if(a < b): a.copy() else: b.copy()
bind first = fn(rs: [Ref[int]]) scoped(rs) ?Ref[int]: if(rs.len() > 0): rs[0] else: none
bind show = fn(p: Printable): println(p.to_string())
bind part = fn(n: Ref[int]) int: n
define Name string
define Meters int
`
	const r = `let a = 1; let b = 2; let n = &a; let k = &b; let s = "x".copy(); let str = &s; let node_ = node(); let nd = &node_; `
	for _, c := range []struct{ name, body, want string }{
		{"operands", r + `let x: int = n + 1; let y: int = 1 + n * k; let z = n < k and n == 1 and 1 == n; println("$x $y $z")`, ""},
		{"inferred bound", r + `let x: int = least(n, 3); let y: int = least(n, k); println("$x $y")`, ""},
		{"identity", r + `let same: bool = n == k; println("$same")`, ""},
		{"interface", r + `let p: Printable = n; show(p); show(n)`, ""},
		{"replace", r + `n = 5`, "write `*n = ...` to replace the value that `n` points at"},
		{"replace a smaller one", `let u: u8 = 1; let m = &u; m = 5`, "write `*m = ...` to replace"},
		{"replace an owner", r + `str = "y"`, "write `*str = ...` to replace"},
		{"replace in a list", r + `let ns = [n]; ns[0] = 5`, "write `*` before the target to replace the value it points at"},
		{"replace with a wrong type", r + `n = "y"`, "cannot assign `string` to a place of type `Ref[int]`"},
		{"own a string", r + `let t: string = str; println(t)`, "a Ref[string] doesn't own what it points at; write `r.copy()` for a copy"},
		{"assign a string", r + `let t = ""; t = str; println(t)`, "a Ref[string] doesn't own what it points at; write `r.copy()` for a copy"},
		{"return a string", r + `let f = fn(r: Ref[string]) string: r; println(f(str))`, "write `r.copy()` for a copy"},
		{"convert", r + `let m = Meters(n); let mr = &m; println("${float(n)} ${int(mr)} ${u8(mr)}")`, ""},
		{"convert an owner", r + `let m = Name(s.copy()); let mr = &m; println(string(mr))`, "cannot move a value of type string out of a Ref[Name], which doesn't own it"},
		{"no operator", r + `let _ = nd + nd`, "operator `+` is not defined on Node"},
		{"mixed operands", r + `let _ = str + n`, "mismatched operand types string and int"},
		{"mixed equality", r + `let _ = str == n`, "cannot compare mismatched types Ref[string] and Ref[int]"},
		{"condition", r + `if(n): {}`, "must have type `bool`, got `int`"},
		{"wrong type", r + `let t: string = n; println(t)`, "this is `Ref[int]`"},
		{"branches", r + `let x: int = if(n > 0): n else: 0; let y: int = if(n > 0): 0 else: n; println("$x $y")`, ""},
		{"optional", r + `let ns = [n]; let x: int = first(ns) ?? 0; let y: int = first(ns) ?? func <-; y = first(ns) ?? func <-; println("$x $y")`, ""},

		{"lent", r + `let f = fn(r: Ref[string]) scoped(r) string: r; let scoped w: string = str; println("${f(str)} $w")`, ""},
		{"lent by another", r + `let f = fn(r: Ref[string], q: Ref[string]) scoped(r) string: q; println("${f(str, str)}")`, "the result is borrowed from \"r\", but this value belongs to \"q\""},

		{"copies outlive the pointer", `let x = 0; { let a = 1; let n = &a; x = n; x += n; x = if(true): n else: 0 }; println("$x")`, ""},
		{"copies don't borrow", r + `let ns = [n]; let x: int = first(ns) ?? 0; ns.push(k); println("$x")`, ""},
		{"a copied pointer borrows", `let b = 1; let x = &b; { let a = 1; let n = &a; let rr = &n; x = rr }; println("$x")`, "a"},
		{"a pointer as a value borrows", `let b = 1; let x = &b; { let a = 1; let n = &a; let rr = &n; let q: Ref[int] = rr; x = q }; println("$x")`, "a"},
		{"nested", r + `let rr = &n; let x: int = rr; let same = rr == k; rr += 1; *rr = k; println("$x $same ${rr + 1}")`, ""},

		{"by-field rule", `let a = node(); let r = unsafe P[[int]][_at: raw.addr_of(a.kids)]; let q = r; for(k in r): { q += [k] }`, "while"},
		{"by-field rule on what is read", `let a = node(); let r = unsafe P[string][_at: raw.addr_of(a.name)]; let q = r; r += q`, "while"},
		{"by-field rule on a number", `let a = node(); let r = unsafe P[int][_at: raw.addr_of(a.id)]; for(k in a.kids): { r += k }`, ""},
	} {
		runPropCase(t, c.name, decls, c.body, c.want)
	}
}

// Ref[T] is an ordinary std type; only the compiler may call its `target`.
func TestRefTargetIsPrivate(t *testing.T) {
	runPropCase(t, "target of Ref", "bind f = fn(r: Ref[int]) raw.Ptr[int]: r.target()\n", "", "`target` can only be called by the compiler")
	runPropCase(t, "raw field of Ref", "bind f = fn(r: Ref[int]) raw.Ptr[int]: r._at\n", "", "_at")
	runPropCase(t, "not Sendable", "bind f = fn(r: Ref[int]): send(r)\n", "", "is not Sendable")
	runPropCase(t, "map key and set", "bind f = fn(r: Ref[int]) int: { let s = #[r]; let m = #[r: 1]; s.len() + m.len() }\n", "", "")
}

// A pointer type declared with `define X Y` or as an enum gets the same checks as a struct, also when
// the program has no other pointer type.
func TestPointerTypeKinds(t *testing.T) {
	const node = `
import "std/raw"
define Node struct [kids: [string]]
define Box struct [p: raw.Ptr[Node]]
`
	kinds := map[string]string{
		"struct":   "@unsafe_guarantee(Pointer)\ndefine P struct [p: raw.Ptr[Node]]\nbind P.target = fn(self) raw.Ptr[Node]: self.p\nbind point = fn(n: Node) P: P[p: unsafe raw.addr_of(n)]\n",
		"distinct": "@unsafe_guarantee(Pointer)\ndefine P Box\nbind P.target = fn(self) raw.Ptr[Node]: Box(self).p\nbind point = fn(n: Node) P: P(Box[p: unsafe raw.addr_of(n)])\n",
		"enum":     "@unsafe_guarantee(Pointer)\ndefine P enum [at: raw.Ptr[Node], other: raw.Ptr[Node]]\nbind P.target = fn(self) raw.Ptr[Node]: match(self):\n\twhen P.at(p): p\n\tdefault P.other(p): p\nbind point = fn(n: Node) P: P.at(unsafe raw.addr_of(n))\n",
	}
	for kind, decls := range kinds {
		checkRaw(t, kind+", by-field rule", node+decls+
			"bind main = fn(): { let n = Node[kids: [\"a\"]]; let p = point(n); let q = p; for(k in p.kids): { q.kids.clear(); println(k) } }\n",
			"Node.kids")
	}
}

// The hooks of a pointer or a lock can't be reached through an interface either.
func TestHooksThroughInterfaces(t *testing.T) {
	const own = "define Has interface [target: fn(self) raw.Ptr[int]]\n"
	const guard = "define Has interface [acquire: fn(self) raw.Ptr[int], release: fn(self)]\n"
	const private = "`target` can only be called by the compiler"
	for _, c := range []struct{ name, decls, want string }{
		{"Pointer", "bind f = fn(p: Pointer[int]) raw.Ptr[int]: p.target()\n", private},
		{"optional Pointer", "bind f = fn(p?: ?Pointer[int]) ?raw.Ptr[int]: p?.target()\n", private},
		{"holding a Pointer", "bind f = fn(p: Pointer[int]): {}\nbind g = fn(r: Ref[int], p: raw.Ptr[int]): f(r)\n", ""},
		{"own interface", own + "bind f = fn(h: Has): {}\nbind g = fn(r: Ref[int]): f(r)\n", "`Has`"},
		{"bound", own + "bind f[T: Has] = fn(h: T): {}\nbind g = fn(r: Ref[int]): f(r)\n", "does not satisfy interface Has"},
		{"own interface for a lock", guard + "bind f = fn(h: Has): {}\nbind g = fn(m: sync.Mutex[int]): f(m)\n", "`Has`"},
		{"an ordinary target", own + "define A struct [at: raw.Ptr[int]]\nbind A.target = fn(self) raw.Ptr[int]: self.at\n" +
			"bind f = fn(h: Has): {}\nbind g = fn(a: A): f(a)\n", ""},
	} {
		src := "import \"std/raw\"\n" + c.decls + "bind main = fn(): {}\n"
		if c.name == "own interface for a lock" {
			src = "import \"std/sync\"\n" + src
		}
		checkRaw(t, c.name, src, c.want)
	}
}

// In a generic function `v.copy()` on a T is a T, also when T is a pointer. On a value whose type is written
// out as a pointer it is a copy of what that points at, also when T happens to be the same type.
func TestGenericCopy(t *testing.T) {
	const decls = `
@derive(Copyable)
define Item struct [n: int]
define Holder struct [r: Ref[Item]]
define Pair[A] struct [first: A, second: Ref[Item], third: Ref[A]]

`
	const start = "let i = Item[n: 1]; let r = &i; let q = r; "
	for _, c := range []struct{ name, fn, call string }{
		{"parameter", `bind g[T] = fn(v: T, r: Ref[Item]) Item: { let _ = v; r.copy() }`, "g(r, r)"},
		{"variable", `bind g[T] = fn(v: T, r: Ref[Item]) Item: { let _ = v; let q = r; q.copy() }`, "g(r, r)"},
		{"annotated variable", `bind g[T] = fn(v: T, r: Ref[Item]) Item: { let _ = v; let q: Ref[Item] = r; q.copy() }`, "g(r, r)"},
		{"field", `bind g[T] = fn(v: T, h: Holder) Item: { let _ = v; h.r.copy() }`, "g(r, Holder[r: r])"},
		{"field of a generic type", `bind g[T] = fn(v: T, p: Pair[T]) Item: { let _ = v; p.second.copy() }`, "g(r, Pair[Ref[Item]][first: r, second: r, third: &q])"},
		{"call", `bind same = fn(r: Ref[Item]) Ref[Item]: r
bind g[T] = fn(v: T, r: Ref[Item]) Item: { let _ = v; same(r).copy() }`, "g(r, r)"},
		{"T", `bind g[T: Copyable] = fn(v: T) T: v.copy()`, "g(r).copy()"},
		{"variable of T", `bind g[T: Copyable] = fn(v: T) T: { let w = v; w.copy() }`, "g(r).copy()"},
		{"field of T", `bind g[T: Copyable] = fn(p: Pair[T]) T: p.first.copy()`, "g(Pair[Ref[Item]][first: r, second: r, third: &q]).copy()"},
		{"element of T", `bind g[T: Copyable] = fn(xs: [T]) T: xs[0].copy()`, "g([r]).copy()"},
		{"reference to T", `bind g[T: Copyable] = fn(v: Ref[T]) T: v.copy()`, "g[Ref[Item]](&q).copy()"},
		{"field with a reference to T", `bind g[T: Copyable] = fn(p: Pair[T]) T: p.third.copy()`, "g(Pair[Ref[Item]][first: r, second: r, third: &q]).copy()"},
	} {
		runPropCase(t, c.name, decls+c.fn+"\n", start+"let out: Item = "+c.call+"; println(out.n)", "")
	}
}

// Inferring type arguments looks at an argument before it is checked, which must not borrow anything.
func TestInferenceBorrowsNothing(t *testing.T) {
	const decls = `
define Item struct [n: int, m: int]
define Pair[A] struct [first: A, second: Ref[Item]]
define Box struct [n: int]
bind one[T] = fn(_v: T) int: 1
bind first[T] = fn(p: Pair[T]) int: p.second.n
bind two[T, U] = fn(_a: T, _b: U) int: 2
bind Box.with[T] = fn(self, _v: T) int: self.n
`
	const taken = "cannot take a reference to \"i\" here"
	for _, c := range []struct{ name, body, want string }{
		{"struct", "println(first(Pair[int][first: 1, second: &i]))", ""},
		{"tuple", "println(one(+[1, &i]))", ""},
		{"list", "println(one([Pair[int][first: 1, second: &i]]))", ""},
		{"method", "let b = Box[n: 1]; println(b.with(+[1, &i]))", ""},
		{"twice", "println(two(+[1, &i], +[2, &i]))", taken},
		{"twice in one", "println(one(+[&i, &i]))", taken},
		{"held", "let r = &i; println(one(+[1, &i])); println(r.n)", taken},
	} {
		runPropCase(t, c.name, decls, "let i = Item[n: 1, m: 2]; "+c.body, c.want)
	}
}
