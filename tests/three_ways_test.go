package tests

import (
	"fmt"
	"strings"
	"testing"

	"lowlight/internal/driver"
)

// runThreeWays calls each function, which takes nothing, with both backends and at compile time, and returns
// what each gave, printed. It must be the same every time.
func runThreeWays(t *testing.T, name, decls string, funcs []string) map[string]string {
	t.Helper()
	var main strings.Builder
	for _, f := range funcs {
		fmt.Fprintf(&main, "\tprintln(\"run %s ${%s()}\")\n\tprintln(\"comptime %s ${comptime %s()}\")\n", f, f, f, f)
	}
	src := decls + "\nbind main = fn(): {\n" + main.String() + "}\n"
	got := map[string]string{} // by backend, "run" or "comptime", and function
	for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
		out := runInlineStrictBackend(t, name+"_"+string(backend), src, false, backend)
		for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
			if f := strings.SplitN(line, " ", 3); len(f) == 3 {
				got[string(backend)+" "+f[0]+" "+f[1]] = strings.TrimSpace(f[2])
			}
		}
	}
	res := map[string]string{}
	for _, f := range funcs {
		llvm, ok := got["llvm run "+f]
		c11, comptime := got["c11 run "+f], got["llvm comptime "+f]
		if !ok || c11 != llvm || comptime != llvm {
			t.Errorf("%s:\n  LLVM         %q\n  C11          %q\n  compile time %q", f, llvm, c11, comptime)
		}
		res[f] = llvm
	}
	return res
}

// checkThreeWays does that and compares what the function called name returned with want[name].
func checkThreeWays(t *testing.T, name, decls string, want map[string]string) {
	t.Helper()
	var funcs []string
	for f := range want {
		funcs = append(funcs, f)
	}
	got := runThreeWays(t, name, decls, funcs)
	for f, w := range want {
		if got[f] != w {
			t.Errorf("%s: got %q, want %q", f, got[f], w)
		}
	}
}

// A plain operand is read when it is its turn, so a later one that changes the original doesn't change it.
func TestEarlierOperandKeepsItsValue(t *testing.T) {
	t.Parallel()
	checkThreeWays(t, "earlier_operand", `
define V struct [x: int, y: int]
define N struct [v: V, k: int]
const V.eq = fn(self, o: V) bool: self.x == o.x and self.y == o.y
const V.with = fn(self, n: int) int: self.x * 100 + n
const bump = fn(r: Ref[int]) int: { *r = *r + 10; 1 }
const bumpv = fn(r: Ref[V]) int: { r.x = r.x + 10; 1 }
const change = fn(r: Ref[V]) V: { r.x = 99; V[x: 1, y: 2] }
const two = fn(a: int, b: int) int: a * 100 + b
const take = fn(v: V, n: int) int: v.x * 100 + n
const scalar = fn() int: { let x = 1; let r = &x; two(*r, bump(r)) }
const argument = fn() int: { let v = V[x: 1, y: 2]; let r = &v; take(*r, bumpv(r)) }
const field = fn() int: { let n = N[v: V[x: 1, y: 2], k: 1]; let r = &n; take(r.v, bump(&r.v.x)) }
const receiver = fn() int: { let v = V[x: 1, y: 2]; let r = &v; r.with(bumpv(r)) }
const closure = fn() int: { let f = cl(v: V, n: int) int: v.x * 100 + n; let v = V[x: 1, y: 2]; let r = &v; f(*r, bumpv(r)) }
const operator = fn() bool: { let v = V[x: 1, y: 2]; let r = &v; *r == change(r) }
const tuple = fn() int: { let v = V[x: 1, y: 2]; let r = &v; let t = +[*r, bumpv(r)]; t.0.x * 100 + t.1 }
const block = fn() int: { let y = 1; two(y, { y += 10; y }) }
const branch = fn() int: { let y = 1; let r = &y; two(*r, if (bump(r) == 1): *r else: 0) }
const minus = fn() int: { let y = 5; y - { y = 1; y } }
`, map[string]string{
		"scalar": "101", "argument": "101", "field": "101", "receiver": "101", "closure": "101",
		"operator": "true", "tuple": "101", "block": "111", "branch": "111", "minus": "4",
	})
}

// The base of an index runs first, also if the index is read through a reference.
func TestIndexRunsAfterItsBase(t *testing.T) {
	t.Parallel()
	checkThreeWays(t, "index_order", `
define A struct [d: [3: int], s: string, l: [int]]
const list = fn(a: &A, log: &string) scoped(a) Ref[[int]]: { log.push("b"); &a.l }
const array = fn(a: &A, log: &string) scoped(a) Ref[[3: int]]: { log.push("b"); &a.d }
const str = fn(a: &A, log: &string) scoped(a) Ref[string]: { log.push("b"); &a.s }
const at = fn(n: &int, log: &string) scoped(n) Ref[int]: { log.push("i"); &n }
const make = fn() A: A[d: [1, 2, 3], s: "abc", l: [4, 5, 6]]
const grow = fn(a: Ref[A]) int: { a.l = [7, 8, 9, 10]; 3 }
const in_list = fn() string: { let a = make(); let i = 1; let log = ""; let x = list(&a, &log)[at(&i, &log)]; log + "$x" }
const in_array = fn() string: { let a = make(); let i = 1; let log = ""; let x = array(&a, &log)[at(&i, &log)]; log + "$x" }
const in_string = fn() string: { let a = make(); let i = 1; let log = ""; let x = str(&a, &log)[at(&i, &log)]; log + "$x" }
const add = fn() string: { let a = make(); let i = 1; let log = ""; list(&a, &log)[at(&i, &log)] += 9; log + "${a.l[1]}" }
const set = fn() string: { let a = make(); let i = 1; let log = ""; array(&a, &log)[at(&i, &log)] = 9; log + "${a.d[1]}" }
const refer = fn() string: { let a = make(); let i = 1; let log = ""; { let r = &list(&a, &log)[at(&i, &log)]; *r += 1 } log + "${a.l[1]}" }
const changed = fn() int: { let a = make(); let r = &a; r.l[grow(r)] }
`, map[string]string{
		"in_list": "bi5", "in_array": "bi2", "in_string": "bi98", "add": "bi14", "set": "bi9", "refer": "bi6", "changed": "10",
	})
}

// A distinct type's own `+"`drop`"+` runs before its base's, wherever the value is, and a copy shares nothing.
func TestDistinctDropAndCopy(t *testing.T) {
	t.Parallel()
	checkThreeWays(t, "distinct_drop_copy", `
define Log struct [n: Ref[int]]
const Log.drop = fn(&self): { *self.n = *self.n * 10 + 1 }
define Outer Log
const Outer.drop = fn(&self): { *self.underlying().n = *self.underlying().n * 10 + 2 }
define Twice Outer
const Twice.drop = fn(&self): { *self.underlying().underlying().n = *self.underlying().underlying().n * 10 + 3 }
define Holder struct [o: Outer]
define Names [string]
const Names.copy = fn(self) Names: Names(["copied"])
define Plain [string]
@derive(Copyable)
define Pair struct [a: Plain, b: Names]
const variable = fn() int: { let n = 0; { let _x = Outer(Log[n: &n]) } n }
const nested = fn() int: { let n = 0; { let _x = Twice(Outer(Log[n: &n])) } n }
const field = fn() int: { let n = 0; { let _x = Holder[o: Outer(Log[n: &n])] } n }
const list = fn() int: { let n = 0; { let r = &n; let _xs = [Outer(Log[n: r]), Outer(Log[n: r])] } n }
const optional = fn() int: { let n = 0; { let _x?: ?Outer = Outer(Log[n: &n]) } n }
const replaced = fn() int: { let n = 0; { let r = &n; let x = Outer(Log[n: r]); x = Outer(Log[n: r]) } n }
const copied = fn() string: { let a = Plain(["x", "y"]); let b = a.copy(); b.underlying()[1] + a.underlying()[0] }
const own_copy = fn() string: { let a = Names(["x", "y"]); let b = a.copy(); b.underlying()[0] + "${a.underlying().len()}" }
const in_struct = fn() string: { let p = Pair[a: Plain(["p"]), b: Names(["q"])]; let q = p.copy(); q.a.underlying()[0] + q.b.underlying()[0] }
const in_list = fn() string: { let a = [Plain(["1"]), Plain(["2"])]; let b = a.copy(); b[0].underlying()[0] + a[1].underlying()[0] }
`, map[string]string{
		"variable": "21", "nested": "321", "field": "21", "list": "2121", "optional": "21", "replaced": "2121",
		"copied": "yx", "own_copy": "copied2", "in_struct": "pcopied", "in_list": "12",
	})
}

// The plain result of a function, block or branch is a copy of what it was read from.
func TestPlainResultIsACopy(t *testing.T) {
	t.Parallel()
	checkThreeWays(t, "plain_result", `
define V struct [x: int, y: int]
const V.eq = fn(self, o: V) bool: self.x == o.x and self.y == o.y
const change = fn(r: Ref[V]) V: { r.x = 99; V[x: 1, y: 2] }
const read = fn(r: Ref[V]) V: r
const maybe = fn(r: Ref[V]) ?V: *r
const function = fn() bool: { let v = V[x: 1, y: 2]; let r = &v; read(r) == change(r) }
const lambda = fn() bool: { let v = V[x: 1, y: 2]; let r = &v; let f = fn(p: Ref[V]) V: p; f(r) == change(r) }
const block = fn() bool: { let v = V[x: 1, y: 2]; let r = &v; { *r } == change(r) }
const branch = fn() bool: { let v = V[x: 1, y: 2]; let r = &v; (if (r.y == 2): *r else: V[x: 0, y: 0]) == change(r) }
const optional = fn() bool: { let v = V[x: 1, y: 2]; let r = &v; (maybe(r) ?? V[x: 0, y: 0]) == change(r) }
`, map[string]string{"function": "true", "lambda": "true", "block": "true", "branch": "true", "optional": "true"})
}

// `+"`??`"+` drops the temporaries of its left side, then the failure, and then runs the right side.
func TestFallbackDropsFailureFirst(t *testing.T) {
	t.Parallel()
	checkThreeWays(t, "fallback_drops", `
define T struct [log: Ref[string], c: string]
const T.drop = fn(&self): { self.log.push(self.c) }
define R result [value: int, fail: T]
define RT result [value: T, fail: T]
const fails = fn(l: Ref[string], t: T) R: R.fail(T[log: l, c: "f"])
const note = fn(l: Ref[string]) int: { l.push("r"); 7 }
const temp = fn(l: Ref[string]) T: T[log: l, c: "t"]
const value = fn() string: { let l = ""; { let r = &l; let x = fails(r, temp(r)) ?? note(r); r.push("$x") } l }
const let_or = fn(l: Ref[string]) int: { let x = fails(l, temp(l)) ?? <- note(l); x }
const set_or = fn(l: Ref[string]) int: { let x = 0; x = fails(l, temp(l)) ?? <- note(l); x }
const declared = fn() string: { let l = ""; let_or(&l); l }
const assigned = fn() string: { let l = ""; set_or(&l); l }
const variable = fn() string: { let l = ""; { let p = &l; let r! = R.fail(T[log: p, c: "v"]); let _x = r! ?? note(p) } l }
const success = fn() string: { let l = ""; { let p = &l; let r! = RT.value(T[log: p, c: "v"]); let x = r! ?? T[log: p, c: "z"]; p.push(x.c) } l }
`, map[string]string{"value": "tfr7", "declared": "tfr", "assigned": "tfr", "variable": "vr", "success": "vv"})
}
