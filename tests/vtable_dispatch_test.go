package tests

import (
	"strings"
	"testing"

	"lowlight/internal/driver"
)

// Built-in receiver kinds boxed into interfaces dispatch to real implementations on both
// backends (LOW-45). Codegen now raises an ICE for any method it cannot dispatch.
func TestVTableDispatchBuiltinReceivers(t *testing.T) {
	t.Parallel()
	src := `
bind count = fn(xs: Iterable[char]) int: {
	let it = xs.iter()
	let n = 0
	for(it.next() != none): n += 1
	n
}

bind sum = fn(xs: Iterable[int]) int: {
	let it = xs.iter()
	let n = 0
	for(true): {
		let x = it.next() ?? for <- 0
		n += x
	}
	n
}

bind show = fn(p: Printable) string: p.to_string()

bind main = fn(): {
	let s: Iterable[char] = "héllo"
	println("string iter: ${count(s)}")
	let si: Indexable[u8] = "hi"
	println("string index: ${si.len()} ${si.must_get(1)}")
	let sh: Hashable = "hi"
	println("string hash: ${sh.hash() != 0}")

	let arr: [3: int] = [1, 2, 3]
	let ai: Indexable[int] = arr
	println("array index: ${ai.len()} ${ai.must_get(2)} ${ai.get(9) ?? -1}")
	let ac: Containable[int] = arr
	println("array contains: ${ac.contains(2)}")
	let ait: Iterable[int] = arr
	println("array iter: ${sum(ait)}")
	let direct = arr.iter()
	println("array direct iter: ${direct.next() ?? -1} ${direct.next() ?? -1} ${direct.next() ?? -1} ${direct.next() ?? -1}")

	let l: Iterable[int] = [4, 5]
	println("list iter: ${sum(l)}")
	let st: Iterable[int] = #[6]
	println("set iter: ${sum(st)}")
	let m: KeyIndexable[string, int] = #["a": 1]
	println("map index: ${m.must_get("a")}")

	println("print: ${show(5)} ${show(1.5)} ${show(true)} ${show([1, 2])}")
}
`
	want := strings.Join([]string{
		"string iter: 5",
		"string index: 2 105",
		"string hash: true",
		"array index: 3 3 -1",
		"array contains: true",
		"array iter: 6",
		"array direct iter: 1 2 3 -1",
		"list iter: 9",
		"set iter: 6",
		"map index: 1",
		"print: 5 1.5 true [1, 2]",
	}, "\n")
	for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
		for _, release := range releaseModes() {
			out := runInlineStrictBackend(t, "vtable_dispatch_builtins", src, release, backend)
			if got := strings.TrimSpace(out); got != want {
				t.Fatalf("backend=%s release=%v:\ngot:\n%s\nwant:\n%s", backend, release, got, want)
			}
		}
	}
}
