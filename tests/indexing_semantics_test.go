package tests

import (
	"path/filepath"
	"strings"
	"testing"

	"lowlight/internal/driver"
)

// `[]` means one thing everywhere (SPECIFICATION.md §5.7): the element itself, trapping when it
// is absent. On lists, arrays, and strings it is the element in place; on maps and `Indexable` /
// `KeyIndexable` types it is `c.must_get(k)`. `c.get(k)` is the optional form.

const indexingSemanticsTypes = `
define Seq struct [
    xs: [string],
]

bind Seq.len = fn(self) int: self.xs.len()
bind Seq.get = fn(self, i: int) ?string: self.xs.get(i)
bind Seq.must_get = fn(self, i: int) string: self.xs.must_get(i)
bind Seq.set = fn(&self, i: int, v: own string) Status: self.xs.set(i, own v)
bind Seq.must_set = fn(&self, i: int, v: own string): self.xs.must_set(i, own v)

define Registry struct [
    ids: #[string: int],
]

bind Registry.len = fn(self) int: self.ids.len()
bind Registry.has = fn(self, k: string) bool: self.ids.has(k)
bind Registry.get = fn(self, k: string) ?int: self.ids.get(k)
bind Registry.must_get = fn(self, k: string) int: self.ids.must_get(k)
bind Registry.insert = fn(&self, k: own string, v: own int): self.ids.insert(own k, own v)
`

func TestIndexingSemanticsReads(t *testing.T) {
	t.Parallel()
	src := indexingSemanticsTypes + `
bind second[T: Copyable] = fn(c: Indexable[T]) T: c[1]
bind lookup = fn(m: KeyIndexable[string, int], k: string) int: m[k]

bind main = fn(): {
    let xs = [10, 20, 30]
    let arr = [3: 4, 5, 6]
    let s = "abc"
    let m = #["a": 1, "b": 2]
    let words = #["w": "word"]
    let seq = Seq[xs: ["x", "y"]]
    let reg = Registry[ids: #["r": 7]]

    // The element itself, not an optional.
    let a: int = xs[1]
    let b: int = arr[2]
    let c: u8 = s[0]
    let d: int = m["b"]
    let e: string = words["w"]
    let f: string = seq[0]
    let g: int = reg["r"]
    assert(a == 20 and b == 6 and c == u8(97) and d == 2 and e == "word" and f == "x" and g == 7)

    // Through interfaces and generic bounds.
    assert(second[int](xs) == 20 and second[string](seq) == "y" and second[u8](s) == u8(98))
    assert(lookup(m, "a") == 1 and lookup(reg, "r") == 7)

    // ` + "`get`" + ` is the optional form everywhere.
    assert(xs.get(9) == none and m.get("zz") == none and seq.get(5) == none and reg.get("q") == none)
    assert((m.get("zz") ?? -1) == -1)
}
`
	runInlineStrict(t, "indexing_semantics_reads", src, false)
}

func TestIndexingSemanticsWrites(t *testing.T) {
	t.Parallel()
	src := indexingSemanticsTypes + `
bind put_first = fn(c: &IndexAssignable[string], v: string): { c[0] = v.copy() }
bind put_key = fn(c: &KeyIndexAssignable[string, int], k: string, v: int): { c[k.copy()] = v }

bind main = fn(): {
    let seq = Seq[xs: ["x", "y"]]
    let word = "moved"
    seq[1] = word
    assert(seq[1] == "moved")
    put_first(&seq, "first")
    assert(seq[0] == "first")

    let reg = Registry[ids: #[]]
    reg["a"] = 1
    let key = "b"
    reg[key] = 2
    reg["a"] = 10
    put_key(&reg, "c", 3)
    assert(reg.len() == 3 and reg["a"] == 10 and reg["b"] == 2 and reg["c"] == 3)

    let names = ["p", "q"]
    put_first(&names, "list")
    assert(names[0] == "list")

    let m = #["k": 1]
    put_key(&m, "k", 5)
    m["n"] = 6
    assert(m["k"] == 5 and m["n"] == 6)
}
`
	runInlineStrict(t, "indexing_semantics_writes", src, false)
}

// `[]` traps when the element is absent, attributed to the indexing expression.
func TestIndexingSemanticsTraps(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		body string
		want string
	}{
		{"idx_trap_map", `let x = #["a": 1]["b"]`, "idx_trap_map.ll:"},
		{"idx_trap_seq", `let x = Seq[xs: ["only"]][3]`, "List.must_get: index 3 out of bounds for length 1"},
		{"idx_trap_registry", `let x = Registry[ids: #[]]["missing"]`, "Map.must_get: key not found"},
		{"idx_trap_seq_set", "let s = Seq[xs: []]\n\ts[0] = \"v\"", "List.must_set: index 0 out of bounds for length 0"},
	}
	for _, tc := range cases {
		src := indexingSemanticsTypes + "bind main = fn(): {\n\t" + tc.body + "\n\tprintln(\"unreachable\")\n}\n"
		for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
			rc, stdout, stderr := runPanicking(t, tc.name, src, backend)
			if rc != 1 || !strings.Contains(stderr, tc.want) || strings.Contains(stdout, "unreachable") {
				t.Fatalf("[%s %s] rc=%d, want 1 and stderr containing %q\nstdout:\n%s\nstderr:\n%s", tc.name, backend, rc, tc.want, stdout, stderr)
			}
		}
	}
	// The map trap names the user's line, not std/core.
	rc, _, stderr := runPanicking(t, "idx_trap_map_loc", "bind main = fn(): {\n\tlet m = #[\"a\": 1]\n\tlet x = m[\"b\"]\n}\n", driver.BackendLLVM)
	if rc != 1 || !strings.Contains(stderr, "idx_trap_map_loc.ll:3:10: Map.must_get: key not found") {
		t.Fatalf("map trap location: rc=%d stderr:\n%s", rc, stderr)
	}
}

// Uses that would only ever change a copy, or that have no method to call, are compile errors.
func TestIndexingSemanticsRejects(t *testing.T) {
	t.Parallel()
	root := projectRoot(t)
	cases := []struct {
		name string
		body string
		want string
	}{
		{"mut_method_on_map_element", "let m = #[\"a\": [1]]\n\tm[\"a\"].push(2)", "cannot call `&self` method `push` on an element of #[string: [int]] in place"},
		{"compound_on_map_element", "let m = #[\"a\": 1]\n\tm[\"a\"] += 1", "cannot mutate an element of #[string: int] in place"},
		{"field_of_map_element", "let m = #[\"p\": Pt[x: 1]]\n\tm[\"p\"].x = 5", "cannot mutate an element of #[string: Pt] in place"},
		{"compound_on_user_element", "let s = Seq[xs: [\"a\"]]\n\ts[0] += \"b\"", "cannot mutate an element of Seq in place"},
		{"assign_without_setter", "let r = ReadOnly[xs: [1]]\n\tr[0] = 3", "cannot assign to `c[k]` on ReadOnly: it defines neither `must_set` nor `insert`"},
		{"read_without_must_get", "let h = GetOnly[xs: [1]]\n\tlet v = h[0]", "cannot index value of type GetOnly: `c[k]` calls `must_get`"},
		{"map_index_is_not_optional", "let m = #[\"a\": 1]\n\tlet v = m[\"a\"] ?? 0", "left-hand side of `??` must be an optional"},
	}
	extra := `
define Pt struct [ x: int ]
define ReadOnly struct [ xs: [int] ]
bind ReadOnly.len = fn(self) int: self.xs.len()
bind ReadOnly.get = fn(self, i: int) ?int: self.xs.get(i)
bind ReadOnly.must_get = fn(self, i: int) int: self.xs.must_get(i)
define GetOnly struct [ xs: [int] ]
bind GetOnly.len = fn(self) int: self.xs.len()
bind GetOnly.get = fn(self, i: int) ?int: self.xs.get(i)
`
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := indexingSemanticsTypes + extra + "bind main = fn(): {\n\t" + tc.body + "\n}\n"
			_, _, err := driver.Check(driver.Options{
				EntryPath:   filepath.Join(t.TempDir(), tc.name+".ll"),
				SrcOverride: src,
				ProjectRoot: root,
			})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected error containing %q, got: %v", tc.want, err)
			}
		})
	}
}

// LOW-50: read-only indexing into user types (Indexable / KeyIndexable with Resource
// elements, directly and through the interfaces) must free the fresh `.get()` /
// `.must_get()` results.
func TestCustomIndexableResourceReadsDontLeak(t *testing.T) {
	t.Parallel()
	src := `
define Seq struct [
    xs: [string],
]

bind Seq.len = fn(self) int: self.xs.len()
bind Seq.get = fn(self, i: int) ?string: self.xs.get(i)
bind Seq.must_get = fn(self, i: int) string: self.xs.must_get(i)

define Names struct [
    m: #[string: string],
]

bind Names.len = fn(self) int: self.m.len()
bind Names.has = fn(self, k: string) bool: self.m.has(k)
bind Names.get = fn(self, k: string) ?string: self.m.get(k)
bind Names.must_get = fn(self, k: string) string: self.m.must_get(k)

bind via_iface = fn(c: Indexable[string]) int: c[0].len() + (c.get(1) ?? "").len()
bind via_key_iface = fn(c: KeyIndexable[string, string]) int: c["a"].len() + (c.get("b") ?? "").len()

bind takes = fn(s: string) int: s.len()

bind main = fn(): {
    let seq = Seq[xs: ["hello", "world"]]
    let n1 = seq[0].len()
    let n2 = (seq.get(1) ?? "").len()
    println(seq[1])
    let names = Names[m: #["a": "alpha", "b": "beta"]]
    let n3 = names["a"].len()
    let n4 = (names.get("b") ?? "").len()
    println(names["b"])
    let n5 = via_iface(seq)
    let n6 = via_key_iface(names)
    if(seq.get(0) as s): println(s)
    let _ = seq[0]
    let _ = names["a"]
    let first = seq[0]
    let up = first.to_upper()
    let total = takes(seq[1]) + takes(names["b"])
    let pick = match(seq[0]):
        when "hello": 1
        default: 0
    println("${up} ${total} ${pick}")
    println("${n1} ${n2} ${n3} ${n4} ${n5} ${n6}")
}
`
	out := runInlineStrict(t, "custom_indexable_no_leak", src, false)
	want := "world\nbeta\nhello\nHELLO 9 1\n5 5 5 4 10 9\n"
	if out != want {
		t.Fatalf("got %q, want %q", out, want)
	}
}
