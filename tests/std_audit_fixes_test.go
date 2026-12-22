package tests

import (
	"strings"
	"testing"

	"lowlight/internal/driver"
)

// LOW-396: capacity requests too large for an int panic cleanly instead of wrapping negative,
// looping forever, or writing past the buffer.
func TestStdCapacityOverflowPanics(t *testing.T) {
	t.Parallel()
	cases := []struct{ name, body, want string }{
		{"map_with_capacity", "let m = Map[int, int].with_capacity(3458764513820540928)\n\tprintln(m.len())", "capacity 3458764513820540928 is too large"},
		{"set_with_capacity", "let s = Set[int].with_capacity(3458764513820540928)\n\tprintln(s.len())", "capacity 3458764513820540928 is too large"},
		{"string_reserve", "let s = \"ab\".copy()\n\ts.reserve(9223372036854775807)", "string capacity overflow"},
		{"raw_push_bytes", "let s = \"ab\".copy()\n\tlet t = \"cd\".copy()\n\traw.push_bytes(&s, unsafe raw.c_str(t), 9223372036854775807)", "string length overflow"},
	}
	for _, tc := range cases {
		src := "import \"std/raw\"\nbind main = fn(): {\n\t" + tc.body + "\n}\n"
		for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
			rc, _, stderr := runPanicking(t, tc.name, src, backend)
			if rc != 1 || !strings.Contains(stderr, tc.want) {
				t.Fatalf("[%s %s] exit %d, want a panic containing %q; stderr:\n%s", tc.name, backend, rc, tc.want, stderr)
			}
		}
	}
}

// LOW-392: Map, Set, and Array iterators stay valid after the source is dropped or reallocated.
func TestStdIteratorsOutliveTheirSource(t *testing.T) {
	t.Parallel()
	src := `
bind map_iter = fn() Iterator[MapEntry[string, string]]: {
	let m: #[string: string] = #[]
	m.insert("a".copy(), "one".copy())
	m.insert("b".copy(), "two".copy())
	m.iter()
}

bind set_iter = fn() Iterator[string]: {
	let s: #[string] = #[]
	s.insert("x".copy())
	s.insert("y".copy())
	s.iter()
}

bind array_iter = fn() Iterator[string]: {
	let a = [3: "p".copy(), "q".copy(), "r".copy()]
	a.iter()
}

bind main = fn(): {
	let mi = map_iter()
	let out = ""
	for(true): {
		if(mi.next() as e): out += "${e.key}=${e.value};" else: for <-
	}
	let si = set_iter()
	for(true): {
		if(si.next() as x): out += x else: for <-
	}
	let ai = array_iter()
	for(true): {
		if(ai.next() as x): out += x else: for <-
	}

	// Growing the map while an iterator is live must not disturb it.
	let m: #[int: int] = #[1: 10]
	let it = m.iter()
	for(i in 2..200): m.insert(i, i * 10)
	let seen = 0
	for(true): {
		if(it.next() as e): seen += e.value else: for <-
	}
	println("$out|$seen")
}
`
	for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
		got := runInlineStrictBackend(t, "iter_outlives_source_"+string(backend), src, false, backend)
		if !strings.Contains(got, "a=one;b=two;") || !strings.Contains(got, "pqr|10") {
			t.Fatalf("[%s] unexpected output %q", backend, got)
		}
	}
}
