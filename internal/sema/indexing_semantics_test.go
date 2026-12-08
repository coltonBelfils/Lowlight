package sema

import (
	"strings"
	"testing"
)

// Compile-time evaluation follows the same `[]` rules as run time: `c[k]` is `c.must_get(k)` on
// maps and `Indexable` types, and `c[k] = v` is `insert` / `must_set`.
func TestIndexingSemanticsComptime(t *testing.T) {
	_, rep := checkComptimeSrc(t, `
define Box struct [ items: [int] ]
const Box.len = fn(self) int: self.items.len()
const Box.get = fn(self, i: int) ?int: self.items.get(i)
const Box.must_get = fn(self, i: int) int: self.items.must_get(i)
const Box.set = fn(&self, i: int, v: own int) Status: self.items.set(i, own v)
const Box.must_set = fn(&self, i: int, v: own int): self.items.must_set(i, own v)

const map_sum = fn() int: {
	let m = #["a": 3]
	m["b"] = 4
	m["a"] + m["b"] + (m.get("zz") ?? 100)
}
const box_sum = fn() int: {
	let b = Box[items: [1, 2]]
	b[1] = 40
	b[0] + b[1]
}
const check = fn() bool: {
	assert(map_sum() == 107, "map_sum")
	assert(box_sum() == 41, "box_sum")
	true
}
const OK = check()
`)
	if rep.HasErrors() {
		t.Fatalf("unexpected errors:\n%s", rep.Format())
	}

	_, missRep := checkComptimeSrc(t, `
const missing = fn() int: {
	let m = #["a": 3]
	m["zz"]
}
const C = missing()
`)
	if !missRep.HasErrors() || !strings.Contains(missRep.Format(), "Map.must_get: key not found") {
		t.Fatalf("expected a compile-time `Map.must_get` trap, got:\n%s", missRep.Format())
	}
}

// LOW-56: `c[k]` follows the same receiver and argument rules as calling `c.must_get(k)`.
func TestCustomGetIndexModes(t *testing.T) {
	cases := []struct{ name, method, body, want string }{
		{"static", "fn(i: int) int: i", "let c = C[s: \"x\"]\n\tprintln(c[0])", "must_get"},
		{"own self moves the container", "fn(own self, i: int) int: i", "let c = C[s: \"x\"]\n\tprintln(c[0])\n\tprintln(c[0])", "moved"},
		{"&self on a const", "fn(&self, i: int) int: i", "const c = C[s: \"x\"]\n\tprintln(c[0])", "`&self`"},
		{"own key", "fn(self, k: own string) int: k.len()", "let c = C[s: \"x\"]\n\tlet k = \"key\"\n\tprintln(c[k])", "own"},
		{"& key", "fn(self, k: &int) int: k", "let c = C[s: \"x\"]\n\tprintln(c[3])", "&"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := "define C struct [s: string]\n\nbind C.must_get = " + tc.method + "\n\nbind main = fn(): {\n\t" + tc.body + "\n}\n"
			_, rep := checkComptimeSrc(t, src)
			if !rep.HasErrors() {
				t.Fatal("expected an error")
			}
			if out := rep.Format(); !strings.Contains(out, tc.want) {
				t.Fatalf("error should mention %q:\n%s", tc.want, out)
			}
		})
	}
}
