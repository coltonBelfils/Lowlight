package tests

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

const operandTableDecls = `
@derive(Printable, Equatable)
define V struct [x: int, y: int]
define N struct [n: int, v: V]
@derive(Printable)
define Two[T] struct [a: T, b: int]
define E[T] enum [both: +[T, int], empty]
const two[T] = fn(a: T, b: int) string: "$a $b"
const three[T] = fn(n: int, a: T, b: int) string: "$n $a $b"
const back[T] = fn(b: int, a: T) string: "$b $a"
const V.with = fn(self, n: int) string: "$self $n"
const int.with = fn(self, n: int) string: "$self $n"
const int.then[T] = fn(self, a: T) string: "$self $a"
const bump = fn(r: Ref[int]) int: { *r = *r + 10; 1 }
const bumpv = fn(r: Ref[V]) int: { r.x = r.x + 10; 1 }
`

// Places with a plain value: how to make it, the place, an expression that changes it and gives 1, and what
// the place holds before and after that.
var operandTablePlaces = []struct{ name, before, place, change, want, after string }{
	{"variable", `let x = 1`, `x`, `{ x += 10; 1 }`, "1", "11"},
	{"reference", `let x = 1; let r = &x`, `*r`, `bump(r)`, "1", "11"},
	{"struct", `let v = V[x: 1, y: 2]`, `v`, `{ v.x += 10; 1 }`, "V[x: 1, y: 2]", "V[x: 11, y: 2]"},
	{"struct_reference", `let v = V[x: 1, y: 2]; let r = &v`, `*r`, `bumpv(r)`, "V[x: 1, y: 2]", "V[x: 11, y: 2]"},
	{"field", `let n = N[n: 0, v: V[x: 1, y: 2]]`, `n.v.x`, `{ n.v.x += 10; 1 }`, "1", "11"},
	{"struct_field", `let n = N[n: 0, v: V[x: 1, y: 2]]; let r = &n`, `r.v`, `bump(&r.v.x)`, "V[x: 1, y: 2]", "V[x: 11, y: 2]"},
	{"element", `let xs = [1, 2]`, `xs[0]`, `{ xs[0] += 10; 1 }`, "1", "11"},
	{"struct_element", `let xs = [V[x: 1, y: 2]]`, `xs[0]`, `{ xs[0].x += 10; 1 }`, "V[x: 1, y: 2]", "V[x: 11, y: 2]"},
	{"array_element", `let xs: [2: int] = [1, 2]`, `xs[0]`, `{ xs[0] += 10; 1 }`, "1", "11"},
	{"tuple_element", `let t = +[1, 2]`, `t.0`, `{ t.0 += 10; 1 }`, "1", "11"},
	{"block", `let x = 1`, `{ x }`, `{ x += 10; 1 }`, "1", "11"},
	{"branch", `let v = V[x: 1, y: 2]`, `(if (v.y == 2): v else: V[x: 0, y: 0])`, `{ v.x += 10; 1 }`, "V[x: 1, y: 2]", "V[x: 11, y: 2]"},
	{"replaced", `let v = V[x: 1, y: 2]`, `v`, `{ v = V[x: 9, y: 9]; 1 }`, "V[x: 1, y: 2]", "V[x: 9, y: 9]"},
}

// Uses of a place A and an expression B that changes it. They give a text; what it must be has A for what
// the place held before and Z for what it holds after.
var operandTableUses = []struct{ name, use, want string }{
	{"call", `two(A, B)`, "A 1"},
	{"call_later", `three(7, A, B)`, "7 A 1"},
	{"call_closure", `{ let f = cl(a: TYPE, b: int) string: "$a $b"; f(A, B) }`, "A 1"},
	{"method", `(A).with(B)`, "A 1"},
	{"call_after", `back(B, A)`, "1 Z"},
	{"method_after", `(B).then(A)`, "1 Z"},
	{"tuple_after", `{ let got = +[B, A]; "${got.0} ${got.1}" }`, "1 Z"},
	{"struct_after", `{ let got = Two[TYPE][b: B, a: A]; "${got.a} ${got.b}" }`, "Z 1"},
	{"interpolation_after", `"${B} ${A}"`, "1 Z"},
	{"tuple", `{ let got = +[A, B]; "${got.0} ${got.1}" }`, "A 1"},
	{"struct", `{ let got = Two[TYPE][a: A, b: B]; "${got.a} ${got.b}" }`, "A 1"},
	{"enum", `{ let e = E[TYPE].both(+[A, B]); match (e): when E.both(got): "${got.0} ${got.1}" default: "" }`, "A 1"},
	{"interpolation", `"${A} ${B}"`, "A 1"},
	{"list", `{ let l = [A, { let _n = B; A }]; "${l[0]}" }`, "A"},
	{"array", `{ let l: [2: TYPE] = [A, { let _n = B; A }]; "${l[0]}" }`, "A"},
	{"map", `{ let m = #["k": A, "l": { let _n = B; A }]; "${m["k"]}" }`, "A"},
	{"pushed", `{ let l: [TYPE] = []; l.push(A); l.push({ let _n = B; A }); "${l[0]}" }`, "A"},
	{"compared", `"${A == { let _n = B; A }}"`, "false"},
	{"fallback", `{ let o?: ?TYPE = none; two(o? ?? A, B) }`, "A 1"},
}

// Uses that need a whole number, which is 1.
var operandTableIntUses = []struct{ name, use, want string }{
	{"range", `{ let sum = 0; for (i in A..B + 3): sum += i; "$sum" }`, "6"},
	{"slice", `"abcdefghijklmnop"[A..B + 2].copy()`, "bc"},
	{"list_slice", `{ let l = [1, 2, 3, 4]; let k = l[A..B + 2].copy(); "${k.len()} ${k[0]}" }`, "2 2"},
	{"method_argument", `{ let l = [5]; let ok = l.insert(A - 1, B).is_ok(); "$ok ${l[0]}" }`, "true 1"},
	{"arithmetic", `"${A * 100 + B}"`, "101"},
	{"range_after", `{ let sum = 0; for (i in B..A + 1): sum += i; "$sum" }`, "66"},
	{"slice_after", `"abcdefghijklmnop"[B..=A].copy()`, "bcdefghijkl"},
	{"smaller_after", `back(B, min(A, 20))`, "1 Z"},
	{"larger", `"${max(A, { let _n = B; 0 })}"`, "1"},
	{"arithmetic_after", `"${B * 100 + A}"`, "111"},
	{"range_value", `{ let got = A..B + 3; let sum = 0; for (i in got): sum += i; "$sum" }`, "6"},
	{"array_get", `{ let got: [3: int] = [5, 6, 7]; "${got.get(B) ?? 0} ${got.get(A) ?? 0}" }`, "6 0"},
	{"array_contains", `{ let got: [2: int] = [A, 0]; "${got.contains({ let _n = B; 1 })}" }`, "true"},
	{"nested_index", `{ let got = [[1, 2, 3], [4, 5, 6]]; "${got[A][{ let _n = B; 2 }]}" }`, "6"},
	{"byte", `"${"abc".byte_at(A) + { let _n = B; u8(1) }}"`, "99"},
	{"ordered", `"${A < { let _n = B; A }}"`, "true"},
}

// A call that is given a value runs before a later operand copies something it changes, so it doesn't use memory
// that the call freed.
func TestPendingCallRunsBeforeLaterCopy(t *testing.T) {
	t.Parallel()
	checkThreeWays(t, "pending_call", `
const put = fn(p: Ref[string]) int: { *p = "xyz" + "w"; 1 }
const back = fn(a: int, b: u8) string: "$a $b"
const argument = fn() string: { let s = "a" + "bc"; let p = &s; back(put(p), p.byte_at(0)) }
const operator = fn() int: { let s = "a" + "bc"; let p = &s; put(p) + int(p.byte_at(0)) }
const tuple = fn() string: { let s = "a" + "bc"; let p = &s; let t = +[put(p), p.byte_at(0)]; "${t.0} ${t.1}" }
const bounds = fn() string: { let s = "a" + "bc"; let p = &s; "abcdef"[put(p)..int(p.byte_at(0)) - 117].copy() }
`, map[string]string{"argument": "1 120", "operator": "121", "tuple": "1 120", "bounds": "bc"})
}

// The same for raw pointers, which can't be used at compile time.
func TestPointerOperandsKeepTheirValue(t *testing.T) {
	t.Parallel()
	got := runBothBackends(t, "pointer_operands", `
import "std/raw"
bind main = fn(): unsafe {
	let xs: [4: u8] = [1, 2, 3, 4]
	let p = raw.addr_of(xs[0])
	let q = p
	let n = 1
	println("${*q.add(n).add({ n += 10; 1 })}")
	n = 1
	q.add(n).write({ n += 1; 9 })
	q.write({ q = q.add(3); 8 })
	println("$xs $n")
	q = p
	raw.copy_bytes(q, q.add(2), { q = q.add(1); 1 })
	raw.fill_bytes(q, { q = q.add(1); 7 }, { q = q.add(1); 1 })
	println("$xs ${q.addr() - p.addr()}")
}
`)
	if want := "3\n[8, 9, 3, 4] 2\n[3, 7, 3, 4] 3"; strings.TrimSpace(got) != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// A plain operand is read when it is its turn, wherever it is and whatever it is used for.
func TestOperandsAgreeThreeWays(t *testing.T) {
	t.Parallel()
	for _, pl := range operandTablePlaces {
		t.Run(pl.name, func(t *testing.T) {
			t.Parallel()
			typ, _, _ := strings.Cut(pl.want, "[")
			if typ == "1" {
				typ = "int"
			}
			decls, want := operandTableDecls, map[string]string{}
			uses := operandTableUses
			if typ == "int" {
				uses = append(slices.Clone(uses), operandTableIntUses...)
			}
			for _, u := range uses {
				use := strings.NewReplacer("A", pl.place, "B", pl.change, "TYPE", typ).Replace(u.use)
				decls += fmt.Sprintf("const in_%s = fn() string: { %s\n%s }\n", u.name, pl.before, use)
				want["in_"+u.name] = strings.NewReplacer("A", pl.want, "Z", pl.after).Replace(u.want)
			}
			checkThreeWays(t, pl.name, decls, want)
		})
	}
}
