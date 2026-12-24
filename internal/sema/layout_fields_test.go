package sema_test

import (
	"strings"
	"testing"
)

// The fields of lists, arrays, sets and maps say where their elements are and how many there are. Changing
// one from outside std would let safe code read past the end, and reading `data` would hand out a pointer.
func TestCollectionFieldsArePrivate(t *testing.T) {
	const decls = `
define Doc struct [ len: int, data: string, items: [int] ]
bind last[T] = fn(xs: [T]) int: xs.len
bind set_len = fn(n: &int): { n = 100 }
`
	const (
		xs = `let xs = [1, 2, 3]; `
		m  = `let m = #["a": 1]; `
		s  = `let s = #["a"]; `
	)
	for _, c := range []struct{ name, body, want string }{
		{"change len", xs + `xs.len = 100000; println(xs[99999])`, "cannot use field `len` of [int] here"},
		{"grow len", xs + `xs.len += 1`, "cannot use field `len`"},
		{"change cap", xs + `xs.cap = 9`, "cannot use field `cap`"},
		{"read len", xs + `println(xs.len)`, "call the method: `len()`"},
		{"read data", xs + `let p = xs.data; println(unsafe p.is_null())`, "cannot use field `data`"},
		{"in unsafe", xs + `unsafe { println(xs.data[0]) }`, "cannot use field `data`"},
		{"reference", xs + `set_len(&xs.len)`, "cannot use field `len`"},
		{"field of a struct", `let d = Doc[len: 1, data: "a", items: [1]]; d.items.len = 5`, "cannot use field `len` of [int]"},
		{"optional", `let xs?: ?[int] = [1]; println(xs?.len ?? 0)`, "cannot use field `len`"},
		{"through a reference", `let a = Arena.new(); let r = a.alloc([1, 2]); r.len = 9`, "cannot use field `len`"},
		{"generic function", `println(last([1, 2]))`, "cannot use field `len`"},
		{"list literal", `let xs = List[int][data: unsafe raw.null[int](), len: 9, cap: 9]; println(xs[3])`, "cannot use field `data`"},
		{"fixed array", `let a: [3: int] = [1, 2, 3]; a.len = 9`, "cannot use field `len`"},
		{"fixed array data", `let a: [3: int] = [1, 2, 3]; let p = a.data; println(unsafe p.is_null())`, "cannot use field `data`"},
		{"map len", m + `m.len = 9`, "cannot use field `len` of #[string: int] here"},
		{"map entries", m + `println(m.ent_len)`, "cannot use field `ent_len`"},
		{"map buckets", m + `let p = m.buckets; println(unsafe p.is_null())`, "cannot use field `buckets`"},
		{"set len", s + `s.len = 9`, "cannot use field `len` of #[string] here"},
		{"set capacity", s + `s.ent_cap = 9`, "cannot use field `ent_cap`"},

		{"field called as a method", xs + `let p = xs.data()`, "has no method"},
		{"misspelled method", xs + `println(xs.lenn)`, "did you mean `.len()`?"},

		{"methods", xs + m + s + `println(xs.len() + xs.cap() + m.len() + s.len())`, ""},
		{"own fields", `let d = Doc[len: 1, data: "a", items: []]; d.len = 2; d.data = "b"; println("${d.len}${d.data}")`, ""},
		{"range", `let r = 1..3; println(r.start + r.end)`, ""},
	} {
		runPropCase(t, c.name, decls, c.body, c.want)
	}
}

// A field that can't be used isn't suggested either.
func TestHintsLeaveOutPrivateFields(t *testing.T) {
	for _, body := range []string{
		`let xs = [1]; let p = xs.data()`,
		`let xs = [1]; println(xs.dat)`,
		`let m = #["a": 1]; println(m.bucket)`,
		`let m = #["a": 1]; println(m.ent_len())`,
	} {
		out := checkSrc("bind main = fn(): { " + body + " }\n").Format()
		if !strings.Contains(out, "error") || strings.Contains(out, "drop the `()`") || strings.Contains(out, "did you mean `.data`") || strings.Contains(out, "did you mean `.buckets`") {
			t.Errorf("%s:\n%s", body, out)
		}
	}
}
