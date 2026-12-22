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
bind bump[T] = fn(p: ptr[T], by: T) T: unsafe atomic_add(p, by, Ordering.relaxed)

define Counter struct [pad: u8, hits: u32]

bind main = fn(): unsafe {
	let n = 10
	let p = addr_of(n)
	println("${atomic_add(p, 5, Ordering.seq_cst)} ${atomic_sub(p, 1, Ordering.acq_rel)} ${atomic_load(p, Ordering.acquire)}")
	println("${atomic_and(p, 12, Ordering.relaxed)} ${atomic_or(p, 3, Ordering.relaxed)} ${atomic_xor(p, 1, Ordering.relaxed)} ${n}")
	atomic_store(p, -7, Ordering.release)
	println("${atomic_min(p, 4, Ordering.seq_cst)} ${atomic_max(p, 4, Ordering.seq_cst)} ${atomic_swap(p, 1, Ordering.acquire)} ${n}")
	println("${atomic_compare_exchange(p, 1, 2, Ordering.acq_rel, Ordering.acquire)} ${n}")
	println("${atomic_compare_exchange(p, 1, 3, Ordering.seq_cst, Ordering.relaxed)} ${n}")

	// Arithmetic wraps, and unsigned min/max compare as unsigned.
	let b = u8(250)
	let i = i8(127)
	println("${atomic_add(addr_of(b), 10, Ordering.seq_cst)} ${b} ${atomic_add(addr_of(i), 1, Ordering.seq_cst)} ${i}")
	let big = u64(18446744073709551615)
	println("${atomic_min(addr_of(big), 5, Ordering.seq_cst)} ${big} ${atomic_min(addr_of(i), 1, Ordering.seq_cst)} ${i}")

	let flag = false
	let f = addr_of(flag)
	println("${atomic_or(f, true, Ordering.seq_cst)} ${atomic_xor(f, true, Ordering.seq_cst)} ${atomic_swap(f, true, Ordering.seq_cst)} ${flag}")
	println("${atomic_compare_exchange(f, true, false, Ordering.seq_cst, Ordering.seq_cst)} ${atomic_load(f, Ordering.relaxed)}")

	let slot = null_ptr[int]()
	let seen = atomic_compare_exchange(addr_of(slot), null_ptr[int](), p, Ordering.release, Ordering.relaxed)
	println("${is_null(seen)} ${*atomic_load(addr_of(slot), Ordering.acquire)}")

	let c = Counter[pad: 1, hits: 2]
	println("${bump(addr_of(c.hits), u32(3))} ${c.hits} ${bump(p, 1)} ${n}")

	// Operands are read in order, before the operation.
	let k = 1
	let old = atomic_compare_exchange(addr_of(k), k, { k = 5; 9 }, Ordering.seq_cst, Ordering.seq_cst)
	println("${old} ${k}")
	atomic_fence(Ordering.seq_cst)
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
extern pthread_create: fn(thread: ptr[u64], attr: ptr[u8], start: extern fn(ptr[u8]) ptr[u8], arg: ptr[u8]) i32
extern pthread_join: fn(thread: u64, out: ptr[u8]) i32

define Shared struct [hits: int, locked: bool, guarded: int]

bind worker = extern fn(arg: ptr[u8]) ptr[u8]: unsafe {
	let s = ptr_cast[Shared](arg)
	for(_ in 0..20000): {
		let _ = atomic_add(addr_of((*s).hits), 1, Ordering.relaxed)
		while(atomic_swap(addr_of((*s).locked), true, Ordering.acquire)): {}
		(*s).guarded += 1
		atomic_store(addr_of((*s).locked), false, Ordering.release)
	}
	null_ptr[u8]()
}

bind main = fn(): unsafe {
	let s = alloc_raw[Shared](1)
	let threads = alloc_raw[u64](4)
	for(i in 0..4): assert(pthread_create(ptr_add(threads, i), null_ptr[u8](), worker, ptr_cast[u8](s)) == 0, "create")
	for(i in 0..4): assert(pthread_join(*ptr_add(threads, i), null_ptr[u8]()) == 0, "join")
	println("${(*s).hits} ${(*s).guarded}")
	free_raw(threads)
	free_raw(s)
}
`, "80000 80000")
}
