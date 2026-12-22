package sema_test

import (
	"strings"
	"testing"
)

func TestAtomicIntrinsicsRejected(t *testing.T) {
	cases := []struct{ name, body, want string }{
		{"needs unsafe", "let x = 0\n\tlet p = unsafe addr_of(x)\n\tlet _ = atomic_load(p, Ordering.seq_cst)", "`atomic_load` requires `unsafe`"},
		{"fence needs unsafe", "atomic_fence(Ordering.seq_cst)", "`atomic_fence` requires `unsafe`"},
		{"not a pointer", "let x = 0\n\tlet _ = unsafe atomic_load(x, Ordering.seq_cst)", "`atomic_load` requires `ptr[T]`, got int"},
		{"float", "let x = 1.5\n\tlet _ = unsafe atomic_load(addr_of(x), Ordering.seq_cst)", "`atomic_load` works on integers, `bool` and `ptr[T]`, not float"},
		{"string", "let x = \"a\"\n\tlet _ = unsafe atomic_load(addr_of(x), Ordering.seq_cst)", "not string"},
		{"add on bool", "let x = true\n\tlet _ = unsafe atomic_add(addr_of(x), true, Ordering.seq_cst)", "`atomic_add` works on integers, not bool"},
		{"max on bool", "let x = true\n\tlet _ = unsafe atomic_max(addr_of(x), true, Ordering.seq_cst)", "`atomic_max` works on integers, not bool"},
		{"or on pointer", "let x = unsafe null_ptr[u8]()\n\tlet _ = unsafe atomic_or(addr_of(x), x, Ordering.seq_cst)", "`atomic_or` works on integers and `bool`, not ptr[u8]"},
		{"value type", "let x = 0\n\tunsafe atomic_store(addr_of(x), \"a\", Ordering.seq_cst)", "atomic_store value"},
		{"argument count", "let x = 0\n\tunsafe atomic_store(addr_of(x), 1)", "`atomic_store(p, val, order)` expects 3 arguments, got 2"},
		{"type arguments", "let x = 0\n\tlet _ = unsafe atomic_load[int](addr_of(x), Ordering.seq_cst)", "`atomic_load` takes no type arguments"},
		{"runtime ordering", "let x = 0\n\tlet ord = Ordering.acquire\n\tlet _ = unsafe atomic_load(addr_of(x), ord)", "must be written as an `Ordering` variant"},
		{"not an ordering", "let x = 0\n\tlet _ = unsafe atomic_load(addr_of(x), 3)", "Ordering"},
		{"load release", "let x = 0\n\tlet _ = unsafe atomic_load(addr_of(x), Ordering.release)", "`atomic_load` can't use `Ordering.release`"},
		{"load acq_rel", "let x = 0\n\tlet _ = unsafe atomic_load(addr_of(x), Ordering.acq_rel)", "`atomic_load` can't use `Ordering.acq_rel`"},
		{"store acquire", "let x = 0\n\tunsafe atomic_store(addr_of(x), 1, Ordering.acquire)", "`atomic_store` can't use `Ordering.acquire`"},
		{"store acq_rel", "let x = 0\n\tunsafe atomic_store(addr_of(x), 1, Ordering.acq_rel)", "`atomic_store` can't use `Ordering.acq_rel`"},
		{"fence relaxed", "unsafe atomic_fence(Ordering.relaxed)", "`atomic_fence` can't use `Ordering.relaxed`"},
		{"failure release", "let x = 0\n\tlet _ = unsafe atomic_compare_exchange(addr_of(x), 0, 1, Ordering.seq_cst, Ordering.release)", "`atomic_compare_exchange` failure can't use `Ordering.release`"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rep := checkSrc("bind main = fn(): {\n\t" + tc.body + "\n}\n")
			if !strings.Contains(rep.Format(), tc.want) {
				t.Fatalf("expected error containing %q, got:\n%s", tc.want, rep.Format())
			}
		})
	}
}

// The prelude's `Ordering` must not break a package that already has its own.
func TestAtomicOrderingCanBeShadowed(t *testing.T) {
	rep := checkSrc(`
define Ordering enum [less, equal, greater]

bind main = fn(): {
	let o = Ordering.less
	match(o):
		when less: println("less")
		default: println("other")
}`)
	if rep.HasErrors() {
		t.Fatalf("unexpected errors:\n%s", rep.Format())
	}
}
