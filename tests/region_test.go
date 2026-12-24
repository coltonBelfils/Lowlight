package tests

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"lowlight/internal/driver"
)

// regionSource is an arena that a user could write: the compiler knows nothing about either this one or
// std's (SPECIFICATION §7.6). It gives each value its own allocation.
const regionSource = `import "std/raw"

define Slot struct [ at: raw.Ptr[u8], destroy: fn(raw.Ptr[u8]), size: int, ]
define Region struct [ _slots: raw.Cell[[Slot]], ]

bind Region.new = fn() Region: Region[_slots: raw.Cell[[Slot]].new([])]
bind Region.with_capacity = fn(_: int) Region: Region.new()

bind Region.alloc[T] = fn(self, value: own T) scoped Ref[T]: unsafe {
	let p = raw.alloc[T](1)
	p.write(own value)
	(*self._slots.get()).push(Slot[at: p.cast[u8](), size: type.size_of[T](), destroy: fn(q: raw.Ptr[u8]): unsafe {
		let _ = q.cast[T]().read()
		raw.free(q)
	}])
	raw.ref_at(p)
}

bind Region.bytes_used = fn(self) int: unsafe {
	let total = 0
	for(s in *self._slots.get()): total += s.size
	total
}

bind Region.reset = fn(&self): unsafe {
	for(s in *self._slots.get()): { let destroy = s.destroy; destroy(s.at) }
	(*self._slots.get()).clear()
}

bind Region.drop = fn(&self): self.reset()
`

// asRegion turns a program that uses Arena into one that uses Region.
func asRegion(src string) string {
	return regionSource + strings.ReplaceAll(src, "Arena", "Region")
}

// TestUserArena runs Arena's tests on Region.
func TestUserArena(t *testing.T) {
	t.Parallel()
	root := projectRoot(t)
	read := func(path ...string) string {
		b, err := os.ReadFile(filepath.Join(append([]string{root}, path...)...))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	for _, release := range releaseModes() {
		runInlineStrict(t, "region_references_ok", asRegion(arenaAccepted), release)

		src := read("std", "core", "arena.ll")
		src = strings.ReplaceAll(src[strings.Index(src, "bind test_arena"):], "@test_only", "") + "\nbind main = fn(): test_arena()\n"
		runInlineStrict(t, "region_std_test", asRegion(src), release)

		graph := read("examples", "arena_graph.ll")
		bytes := regexp.MustCompile(`[0-9]+ bytes`)
		got := bytes.ReplaceAllString(runInlineStrict(t, "region_graph", asRegion(graph), release), "N bytes")
		want := bytes.ReplaceAllString(runInlineStrictBackend(t, "arena_graph", graph, release, driver.BackendLLVM), "N bytes")
		if got != want {
			t.Errorf("release=%v: Region gives\n%s\nArena gives\n%s", release, got, want)
		}
	}
	for _, tc := range arenaRejected {
		tc.src = asRegion(tc.src)
		t.Run(tc.name, func(t *testing.T) { runRejected(t, tc) })
	}
}

// A destructor that runs with the arena may put another value in it. That one is destroyed as well.
func TestArenaValuesMadeWhileDropping(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "arena_late_drops", `import "std/raw"
define Late struct [at: raw.Ptr[Arena], n: int, tag: string]
bind Late.drop = fn(&self): {
	println("drop ${self.tag}${self.n}")
	if(self.n == 0): func <-
	unsafe { let _ = (*self.at).alloc(Late[at: self.at, n: self.n - 1, tag: "late " + self.tag]) }
}
bind main = fn(): unsafe {
	let a = Arena.new()
	{ let _ = a.alloc(Late[at: raw.addr_of(a), n: 1, tag: "a".copy()]) }
	{ let _ = a.alloc(Late[at: raw.addr_of(a), n: 2, tag: "b".copy()]) }
	a.reset()
	println("used ${a.bytes_used()}")
	{ let _ = a.alloc(Late[at: raw.addr_of(a), n: 1, tag: "c".copy()]) }
}
`, `drop b2
drop late b1
drop late late b0
drop a1
drop late a0
used 0
drop c1
drop late c0`)
}
