package tests

import (
	"strings"
	"testing"

	"lowlight/internal/driver"
)

func runAtomicProgram(t *testing.T, name, src, want string) {
	t.Helper()
	for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
		for _, release := range releaseModes() {
			if got := strings.TrimSpace(runInlineStrictBackend(t, name, src, release, backend)); got != want {
				t.Errorf("backend=%s release=%v:\ngot:\n%s\nwant:\n%s", backend, release, got, want)
			}
		}
	}
}

func TestAtomicOperations(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "atomic_ops", `
import "std/raw"

bind bump[T] = fn(p: raw.Ptr[T], by: T) T: unsafe raw.atomic_add(p, by, Ordering.relaxed)

define Counter struct [pad: u8, hits: u32]

bind main = fn(): unsafe {
	let n = 10
	let p = raw.addr_of(n)
	println("${raw.atomic_add(p, 5, Ordering.seq_cst)} ${raw.atomic_sub(p, 1, Ordering.acq_rel)} ${raw.atomic_load(p, Ordering.acquire)}")
	println("${raw.atomic_and(p, 12, Ordering.relaxed)} ${raw.atomic_or(p, 3, Ordering.relaxed)} ${raw.atomic_xor(p, 1, Ordering.relaxed)} ${n}")
	raw.atomic_store(p, -7, Ordering.release)
	println("${raw.atomic_min(p, 4, Ordering.seq_cst)} ${raw.atomic_max(p, 4, Ordering.seq_cst)} ${raw.atomic_swap(p, 1, Ordering.acquire)} ${n}")
	println("${raw.atomic_compare_exchange(p, 1, 2, Ordering.acq_rel, Ordering.acquire)} ${n}")
	println("${raw.atomic_compare_exchange(p, 1, 3, Ordering.seq_cst, Ordering.relaxed)} ${n}")

	// Arithmetic wraps, and unsigned min/max compare as unsigned.
	let b = u8(250)
	let i = i8(127)
	println("${raw.atomic_add(raw.addr_of(b), 10, Ordering.seq_cst)} ${b} ${raw.atomic_add(raw.addr_of(i), 1, Ordering.seq_cst)} ${i}")
	let big = u64(18446744073709551615)
	println("${raw.atomic_min(raw.addr_of(big), 5, Ordering.seq_cst)} ${big} ${raw.atomic_min(raw.addr_of(i), 1, Ordering.seq_cst)} ${i}")

	let flag = false
	let f = raw.addr_of(flag)
	println("${raw.atomic_or(f, true, Ordering.seq_cst)} ${raw.atomic_xor(f, true, Ordering.seq_cst)} ${raw.atomic_swap(f, true, Ordering.seq_cst)} ${flag}")
	println("${raw.atomic_compare_exchange(f, true, false, Ordering.seq_cst, Ordering.seq_cst)} ${raw.atomic_load(f, Ordering.relaxed)}")

	let slot = raw.null[int]()
	let seen = raw.atomic_compare_exchange(raw.addr_of(slot), raw.null[int](), p, Ordering.release, Ordering.relaxed)
	println("${seen.is_null()} ${*raw.atomic_load(raw.addr_of(slot), Ordering.acquire)}")

	let c = Counter[pad: 1, hits: 2]
	println("${bump(raw.addr_of(c.hits), u32(3))} ${c.hits} ${bump(p, 1)} ${n}")

	// Operands are read in order, before the operation.
	let k = 1
	let old = raw.atomic_compare_exchange(raw.addr_of(k), k, { k = 5; 9 }, Ordering.seq_cst, Ordering.seq_cst)
	println("${old} ${k}")
	raw.atomic_fence(Ordering.seq_cst)
}
`, strings.TrimSpace(`
10 15 14
14 12 15 14
-7 -7 4 1
1 2
2 2
250 4 127 -128
18446744073709551615 5 -128 -128
false true false true
true false
true 2
2 5 2 3
5 5`))
}

// Four threads add to one counter, and to a plain one guarded by a spin lock whose acquire and
// release orderings are all that protects it. Lost updates would show in either total.
func TestAtomicContention(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "atomic_contention", `
import "std/raw"

extern pthread_create: fn(thread: raw.Ptr[u64], attr: raw.Ptr[u8], start: extern fn(raw.Ptr[u8]) raw.Ptr[u8], arg: raw.Ptr[u8]) i32
extern pthread_join: fn(thread: u64, out: raw.Ptr[u8]) i32

define Shared struct [hits: int, locked: bool, guarded: int]

bind worker = extern fn(arg: raw.Ptr[u8]) raw.Ptr[u8]: unsafe {
	let s = arg.cast[Shared]()
	for(_ in 0..20000): {
		let _ = raw.atomic_add(raw.addr_of((*s).hits), 1, Ordering.relaxed)
		while(raw.atomic_swap(raw.addr_of((*s).locked), true, Ordering.acquire)): {}
		(*s).guarded += 1
		raw.atomic_store(raw.addr_of((*s).locked), false, Ordering.release)
	}
	raw.null[u8]()
}

bind main = fn(): unsafe {
	let s = raw.alloc[Shared](1)
	let threads = raw.alloc[u64](4)
	for(i in 0..4): assert(pthread_create(threads.add(i), raw.null[u8](), worker, s.cast[u8]()) == 0, "create")
	for(i in 0..4): assert(pthread_join(*threads.add(i), raw.null[u8]()) == 0, "join")
	println("${(*s).hits} ${(*s).guarded}")
	raw.free(threads)
	raw.free(s)
}
`, "80000 80000")
}

// Threads can share an atomic pointer, also through a top-level value (§21.3).
func TestAtomicPointerShared(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "atomic_pointer", `
import "std/raw"
import "std/sync"
import "std/thread"

bind LATEST = sync.Atomic[raw.Ptr[int]].new(unsafe raw.null[int]())

bind main = fn(): {
	let n = 41
	LATEST.store(unsafe raw.addr_of(n))
	let copy = sync.Atomic[raw.Ptr[int]].new(unsafe raw.null[int]())
	{
		let s = thread.Scope.new()
		s.spawn(cl(_: sync.CancelToken): {
			let at = LATEST.load()
			unsafe at.write(at.read() + 1)
			copy.store(at)
		})
	}
	println("${n} ${unsafe copy.load().read()}")
}
`, "42 42")
}

func TestAtomicOrderingPanicsNameTheOrdering(t *testing.T) {
	t.Parallel()
	for call, want := range map[string]string{
		"let _ = a.load_with(Ordering.release)":                                     "Atomic.load_with: can't use `Ordering.release`",
		"a.store_with(1, Ordering.acquire)":                                         "Atomic.store_with: can't use `Ordering.acquire`",
		"let _ = a.compare_exchange_with(0, 1, Ordering.seq_cst, Ordering.release)": "Atomic.compare_exchange_with: failure can't use `Ordering.release`",
		"sync.fence(Ordering.relaxed)":                                              "sync.fence can't use `Ordering.relaxed`",
	} {
		src := "import \"std/sync\"\nbind main = fn(): {\n\tlet a = sync.Atomic[int].new(0)\n\t" + call + "\n\tprintln(a.load())\n}\n"
		if code, _, stderr := runPanicking(t, "ordering", src, driver.BackendLLVM); code == 0 || !strings.Contains(stderr, want) {
			t.Errorf("%s: exit code %d:\n%s", call, code, stderr)
		}
	}
}
