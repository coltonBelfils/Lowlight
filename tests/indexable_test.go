package tests

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"lowlight/internal/driver"
)

// =============================================================================
// Comprehensive Test Suite for Indexable and KeyIndexable Interfaces
// =============================================================================

func TestIndexableList(t *testing.T) {
	t.Parallel()
	src := `
bind sum_indexable = fn(col: Indexable[int]) int: {
    let total = 0
    let n = col.len()
    let i = 0
    for (i < n): {
        if (col.get(i) as val): {
            total += val
        }
        i += 1
    }
    total
}

bind sum_via_indexing = fn(col: Indexable[int]) int: {
    let total = 0
    let n = col.len()
    let i = 0
    for (i < n): {
        let val = col.get(i) ?? 0
        total += val
        i += 1
    }
    total
}

bind main = fn(): {
    let lst = [10, 20, 30, 40]

    assert(sum_indexable(lst) == 100)
    assert(sum_via_indexing(lst) == 100)

    let empty: [int] = []
    assert(sum_indexable(empty) == 0)
    assert(sum_via_indexing(empty) == 0)
}
`
	runInlineStrict(t, "indexable_list", src, false)
}

func TestIndexableArray(t *testing.T) {
	t.Parallel()
	src := `
bind first_and_last = fn(col: Indexable[int]) int: {
    let n = col.len()
    let first = col.get(0) ?? 0
    let last = col.get(n - 1) ?? 0
    first + last
}

bind main = fn(): {
    let arr = [4: 100, 200, 300, 400]

    assert(first_and_last(arr) == 500)
}
`
	runInlineStrict(t, "indexable_array", src, false)
}

func TestIndexableString(t *testing.T) {
	t.Parallel()
	src := `
bind count_matching_bytes = fn(s: Indexable[u8], target: u8) int: {
    let count = 0
    let n = s.len()
    let i = 0
    for (i < n): {
        if (s.get(i) as b): {
            if (b == target): count += 1
        }
        i += 1
    }
    count
}

bind main = fn(): {
    let text = "hello world"
    assert(count_matching_bytes(text, u8('l')) == 3)
    assert(count_matching_bytes(text, u8('o')) == 2)
    assert(count_matching_bytes(text, u8('z')) == 0)
}
`
	runInlineStrict(t, "indexable_string", src, false)
}

func TestIndexableCustomStruct(t *testing.T) {
	t.Parallel()
	src := `
define CustomSeq struct [
    first: int,
    second: int,
    third: int,
]

bind CustomSeq.len = fn(self) int: { 3 }

bind CustomSeq.get = fn(self, idx: int) ?int: {
    match (idx):
        when 0: self.first
        when 1: self.second
        when 2: self.third
        default: none
}

bind CustomSeq.must_get = fn(self, idx: int) int: {
    let got? = self.get(idx)
    if(got? as v): func <- v
    panic("CustomSeq.must_get: index $idx out of bounds")
}

bind get_second = fn(col: Indexable[int]) ?int: {
    col.get(1)
}

bind must_third = fn(col: Indexable[int]) int: col.must_get(2)

bind main = fn(): {
    let seq = CustomSeq[first: 7, second: 14, third: 21]

    assert(seq.len() == 3)
    assert(seq.get(0) == 7)
    assert(seq.get(1) == 14)
    assert(seq.get(2) == 21)
    assert(seq.get(3) == none)

    assert(get_second(seq) == 14)
    assert(must_third(seq) == 21)
}
`
	runInlineStrict(t, "indexable_custom_struct", src, false)
}

func TestIndexableGenericBounds(t *testing.T) {
	t.Parallel()
	src := `
bind first_element[T: Copyable] = fn(col: Indexable[T]) ?T: {
    col.get(0)
}

bind element_at[T: Copyable] = fn(col: Indexable[T], idx: int) ?T: {
    col.get(idx)
}

bind main = fn(): {
    let lst = ["apple", "banana", "cherry"]
    assert(first_element(lst) == "apple")
    assert(element_at(lst, 1) == "banana")
    assert(element_at(lst, 5) == none)

    let nums = [3: 42, 43, 44]
    assert(first_element(nums) == 42)
    assert(element_at(nums, 2) == 44)
}
`
	runInlineStrict(t, "indexable_generic_bounds", src, false)
}

func TestKeyIndexableMap(t *testing.T) {
	t.Parallel()
	src := `
bind lookup_or_zero = fn(m: KeyIndexable[string, int], key: string) int: {
    m.get(key) ?? 0
}

bind lookup_via_bracket = fn(m: KeyIndexable[string, int], key: string) int: {
    m.get(key) ?? 0
}

bind main = fn(): {
    let ages: #[string: int] = #["Alice": 30, "Bob": 25]

    assert(lookup_or_zero(ages, "Alice") == 30)
    assert(lookup_or_zero(ages, "Bob") == 25)
    assert(lookup_or_zero(ages, "Charlie") == 0)

    assert(lookup_via_bracket(ages, "Alice") == 30)
    assert(lookup_via_bracket(ages, "Bob") == 25)
    assert(lookup_via_bracket(ages, "Charlie") == 0)
}
`
	runInlineStrict(t, "key_indexable_map", src, false)
}

func TestIndexableNegativeTypeChecks(t *testing.T) {
	t.Parallel()
	root := projectRoot(t)
	tests := []struct {
		name        string
		src         string
		expectedErr string
	}{
		{
			name: "unindexable_int_as_argument",
			src: `
bind takes_indexable = fn(col: Indexable[int]): {}
bind main = fn(): {
    takes_indexable(123)
}
`,
			expectedErr: "argument 1 expects `Indexable[int]`, but this is `int`",
		},
		{
			name: "unindexable_struct_as_argument",
			src: `
define NotIndexable struct [
    value: int,
]
bind find_first = fn(col: Indexable[int]) ?int: {
    col.get(0)
}
bind main = fn(): {
    let item = NotIndexable[value: 42]
    find_first(item)
}
`,
			expectedErr: "argument 1 expects `Indexable[int]`, but this is `NotIndexable`",
		},
		{
			name: "struct_missing_must_get",
			src: `
define HalfSeq struct [
    value: int,
]
bind HalfSeq.len = fn(self) int: 1
bind HalfSeq.get = fn(self, idx: int) ?int: {
    if(idx == 0): func <- self.value
    none
}
bind first = fn(col: Indexable[int]) ?int: col.get(0)
bind main = fn(): {
    let _ = first(HalfSeq[value: 1])
}
`,
			expectedErr: "argument 1 expects `Indexable[int]`, but this is `HalfSeq`",
		},
		{
			name: "map_missing_must_get",
			src: `
define HalfMap struct [
    value: int,
]
bind HalfMap.len = fn(self) int: 1
bind HalfMap.has = fn(self, key: string) bool: key == "k"
bind HalfMap.get = fn(self, key: string) ?int: {
    if(key == "k"): func <- self.value
    none
}
bind lookup = fn(m: KeyIndexable[string, int]) ?int: m.get("k")
bind main = fn(): {
    let _ = lookup(HalfMap[value: 1])
}
`,
			expectedErr: "argument 1 expects `KeyIndexable[string, int]`, but this is `HalfMap`",
		},
		{
			name: "struct_missing_must_set",
			src: `
define Cell struct [
    value: int,
]
bind Cell.set = fn(&self, idx: int, val: own int) Status: {
    self.value = val
    !.value
}
bind put = fn(c: &IndexAssignable[int]): {
    let _ = c.set(0, 1)
}
bind main = fn(): {
    let c = Cell[value: 0]
    put(&c)
}
`,
			expectedErr: "mutable argument 1 expects `IndexAssignable[int]`, but this is `Cell`",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			rc, err := driver.Run(driver.Options{
				EntryPath:   filepath.Join(t.TempDir(), tc.name+".ll"),
				SrcOverride: tc.src,
				ProjectRoot: root,
			}, nil, &stdout, &stderr)
			if err == nil && rc == 0 {
				t.Fatalf("expected compile error containing %q, got success", tc.expectedErr)
			}
			combined := stderr.String()
			if err != nil {
				combined += err.Error()
			}
			if !strings.Contains(combined, tc.expectedErr) {
				t.Fatalf("expected error containing %q, got: %s", tc.expectedErr, combined)
			}
		})
	}
}

// `must_get` returns the element directly through each built-in implementer and through the
// `Indexable` / `KeyIndexable` interfaces.
func TestMustGetBuiltins(t *testing.T) {
	t.Parallel()
	src := `
bind third = fn(col: Indexable[int]) int: col.must_get(2)
bind age_of = fn(m: KeyIndexable[string, int], key: string) int: m.must_get(key)

bind main = fn(): {
    let xs = [10, 20, 30]
    assert(xs.must_get(0) == 10)
    assert(third(xs) == 30)

    let arr = [3: 4, 5, 6]
    assert(arr.must_get(1) == 5)
    assert(third(arr) == 6)

    let s = "abc"
    assert(s.must_get(1) == u8(98))

    let ages = #["alice": 30, "bob": 41]
    assert(ages.must_get("bob") == 41)
    assert(age_of(ages, "alice") == 30)
}
`
	runInlineStrict(t, "must_get_builtins", src, false)
}

// `must_get` panics on a bad index or missing key, attributed to the caller for direct calls.
func TestMustGetPanics(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		body string
		want string
	}{
		{"must_get_list", `let x = [1, 2].must_get(5)`, "must_get_list.ll:3:10: List.must_get: index 5 out of bounds for length 2"},
		{"must_get_array", `let x = [2: 1, 2].must_get(-1)`, "must_get_array.ll:3:10: Array.must_get: index -1 out of bounds for length 2"},
		{"must_get_string", `let x = "hi".must_get(2)`, "must_get_string.ll:3:10: string.must_get: index 2 out of bounds for length 2"},
		{"must_get_map", `let x = #["a": 1].must_get("b")`, "must_get_map.ll:3:10: Map.must_get: key not found"},
		{"must_get_iface", `let x = third([1])`, "List.must_get: index 2 out of bounds for length 1"},
	}
	for _, tc := range cases {
		src := "bind third = fn(col: Indexable[int]) int: col.must_get(2)\nbind main = fn(): {\n\t" + tc.body + "\n\tprintln(\"unreachable $x\")\n}\n"
		for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
			rc, stdout, stderr := runPanicking(t, tc.name, src, backend)
			if rc != 1 {
				t.Fatalf("[%s %s] exit code = %d, want 1\nstdout:\n%s\nstderr:\n%s", tc.name, backend, rc, stdout, stderr)
			}
			if !strings.Contains(stderr, tc.want) {
				t.Fatalf("[%s %s] stderr missing %q:\n%s", tc.name, backend, tc.want, stderr)
			}
		}
	}
}

// `IndexAssignable[T]` is satisfied by `List[T]` and by user types defining `set` and `must_set`,
// and a `&IndexAssignable[T]` parameter mutates the caller's value through the vtable.
func TestIndexAssignable(t *testing.T) {
	t.Parallel()
	src := `
define Pair struct [
    a: int,
    b: int,
]

bind Pair.set = fn(&self, idx: int, val: own int) Status: {
    match (idx):
        when 0: self.a = val
        when 1: self.b = val
        default: func <- !.err(Error.new("Pair.set: bad index $idx"))
    !.value
}

bind Pair.must_set = fn(&self, idx: int, val: own int): {
    self.set(idx, val): default panic
}

bind fill = fn(c: &IndexAssignable[int], v: int): {
    c.must_set(0, v)
    assert(c.set(1, v + 1).is_ok())
    assert(c.set(99, v).is_err())
}

bind rename = fn(c: &IndexAssignable[string]): c.must_set(0, "renamed")

bind main = fn(): {
    let xs = [1, 2, 3]
    xs.must_set(2, 30)
    fill(&xs, 10)
    assert(xs[0] == 10 and xs[1] == 11 and xs[2] == 30)

    let p = Pair[a: 0, b: 0]
    fill(&p, 5)
    assert(p.a == 5 and p.b == 6)

    let names = ["a", "b"]
    rename(&names)
    assert(names[0] == "renamed" and names[1] == "b")
}
`
	runInlineStrict(t, "index_assignable", src, false)
}

// A concrete value passed to any `&Interface` parameter is mutated in place through the vtable.
func TestMutableInterfaceParam(t *testing.T) {
	t.Parallel()
	src := `
define Box struct [
    items: [int],
]

define Pusher[T] interface [
    push_it: fn(&self, v: own T),
]

bind Box.push_it = fn(&self, v: own int): self.items.push(v)

bind put = fn(c: &Pusher[int]): {
    c.push_it(7)
    c.push_it(8)
}

bind main = fn(): {
    let b = Box[items: []]
    put(&b)
    assert(b.items.len() == 2 and b.items[1] == 8)
}
`
	runInlineStrict(t, "mutable_interface_param", src, false)
}

// `must_set` panics on a bad index, attributed to the caller.
func TestMustSetPanics(t *testing.T) {
	t.Parallel()
	src := "bind main = fn(): {\n\tlet xs = [1, 2]\n\txs.must_set(2, 9)\n\tprintln(\"unreachable\")\n}\n"
	for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
		rc, stdout, stderr := runPanicking(t, "must_set_list", src, backend)
		want := "must_set_list.ll:3:2: List.must_set: index 2 out of bounds for length 2"
		if rc != 1 || !strings.Contains(stderr, want) {
			t.Fatalf("[%s] rc=%d, want 1 and stderr containing %q\nstdout:\n%s\nstderr:\n%s", backend, rc, want, stdout, stderr)
		}
	}
}
