package sema_test

import (
	"strings"
	"testing"
)

func checkRaw(t *testing.T, name, src, want string) {
	t.Run(name, func(t *testing.T) {
		got := checkSrc(src).Format()
		if want == "" && got != "" {
			t.Fatalf("unexpected messages:\n%s", got)
		} else if !strings.Contains(got, want) {
			t.Fatalf("expected a message containing %q, got:\n%s", want, got)
		}
	})
}

// The names of std/raw are visible after `import "std/raw"` and not before, although std/core uses
// them without one.
func TestRawNeedsImport(t *testing.T) {
	const hint = "add `import \"std/raw\"`"
	for _, c := range []struct{ name, src, want string }{
		{"function", "bind main = fn(): { let p = unsafe raw.alloc[int](1); println(unsafe p.is_null()) }", hint},
		{"type", "bind f = fn(p: raw.Ptr[int]): {}\nbind main = fn(): {}", "unknown type `raw.Ptr`"},
		{"type hint", "bind f = fn(p: raw.Ptr[int]): {}\nbind main = fn(): {}", hint},
		{"bare function", "bind main = fn(): { let p = unsafe alloc[int](1) }", "undeclared function \"alloc\""},
		{"bare function with import", "import \"std/raw\"\nbind main = fn(): { let p = unsafe alloc[int](1) }", "undeclared function \"alloc\""},
		{"bare type", "bind f = fn(p: Ptr[int]): {}\nbind main = fn(): {}", "unknown type \"Ptr\""},
		{"other package", "bind main = fn(): println(time.now())", "add `import \"std/time\"`"},
		{"no such package", "bind main = fn(): println(rawr.now())", "undeclared identifier \"rawr\""},
		{"alias", "import \"std/raw\" as mem\nbind main = fn(): unsafe { let p: mem.Ptr[int] = mem.alloc(1); mem.free(p) }", ""},
		{"method that exists", "import \"std/raw\"\nbind raw.Ptr[T].add = fn(self, n: int) raw.Ptr[T]: self\nbind main = fn(): {}", "duplicate method `raw.Ptr.add`"},
		{"used by an unused generic", "import \"std/raw\"\nbind f[T] = fn(p: raw.Ptr[T]) T: unsafe p.read()\nbind main = fn(): {}", ""},
	} {
		checkRaw(t, c.name, c.src, c.want)
	}
}

// A program may use the names itself.
func TestRawNamesAreFree(t *testing.T) {
	const decls = `
define Ptr[T] struct [here: T]
bind Ptr[T].add = fn(self, n: int) int: n
define Lock struct [n: int]
define Cell[T] struct [n: T]
bind alloc = fn(n: int) int: n
bind free = fn(n: int) int: n
bind null[T] = fn(x: T) T: x
`
	const main = "bind main = fn(): { let p = Ptr[int][here: 1]; println(p.add(1) + Lock[n: 1].n + Cell[int][n: 1].n + alloc(1) + free(1) + null(1)) }\n"
	checkRaw(t, "alone", decls+main, "")
	checkRaw(t, "with the import", "import \"std/raw\"\n"+decls+
		"bind size = fn(p: raw.Ptr[int]) int: unsafe *p.add(1)\n"+main, "")
}

func TestRawOldNamesAreGone(t *testing.T) {
	for _, call := range []string{
		"alloc_raw[int](1)", "alloc_uninit[int](1)", "realloc_raw(p, 1)", "free_raw(p)", "null_ptr[int]()", "is_null(p)",
		"addr_of(x)", "ptr_add(p, 1)", "ptr_read(p)", "ptr_write(p, 1)", "ptr_cast[u8](p)", "ptr_addr(p)", "copy_bytes(b, b, 1)",
		"zero_bytes(b, 1)", "fill_bytes(b, u8(0), 1)", "ref_from_ptr(p)", "view_from_ptr(p)", "fn_from_ptr[extern fn()](p)",
		"str_from_raw(b, 1)", "str_from_cstr(b)", "raw_strlen(b)", "raw_memcmp(b, b, 1)", "syscall(1)",
		"atomic_load(p, Ordering.seq_cst)", "atomic_fence(Ordering.seq_cst)",
	} {
		checkRaw(t, call, "import \"std/raw\"\nbind f = fn(p: raw.Ptr[int], b: raw.Ptr[u8], x: int): unsafe { let _ = "+call+" }\nbind main = fn(): {}",
			"undeclared function")
	}
	checkRaw(t, "c_str", "bind main = fn(): unsafe { let _ = \"a\".c_str() }", "has no method \"c_str\"")
	checkRaw(t, "ptr", "bind f = fn(p: ptr[int]): {}\nbind main = fn(): {}", "unknown type \"ptr\"")
}

func TestRawChecks(t *testing.T) {
	for _, c := range []struct{ name, body, want string }{
		{"alloc", "let _ = raw.alloc[int](1)", "`raw.alloc` requires `unsafe`"},
		{"free", "raw.free(p)", "`raw.free` requires `unsafe`"},
		{"string_at", "let _ = raw.string_at(b)", "`raw.string_at` requires `unsafe`"},
		{"strlen in unsafe", "let _ = unsafe raw.strlen(b)", ""},
		{"strlen as a value", "let f = raw.strlen", "using `raw.strlen` as a value requires `unsafe`"},
		{"push_bytes", "let s = \"a\"; raw.push_bytes(&s, b, 1)", "`raw.push_bytes` requires `unsafe`"},
		{"null", "let _ = raw.null[int]()", "`raw.null` requires `unsafe`"},
		{"add", "let _ = p.add(1)", "`.add()` requires `unsafe`"},
		{"is_null", "let _ = p.is_null()", "`.is_null()` requires `unsafe`"},
		{"read", "let _ = p.read()", "`.read()` requires `unsafe`"},
		{"write", "p.write(1)", "`.write()` requires `unsafe`"},
		{"cast", "let _ = p.cast[u8]()", "`.cast()` requires `unsafe`"},
		{"optional chain", "let _ = maybe?.add(1)", "`.add()` requires `unsafe`"},
		{"function value", "let f = raw.copy_bytes; let _ = f", "using `raw.copy_bytes` as a value requires `unsafe`"},
		{"generic function value", "let f = unsafe raw.free; let _ = f", "generic function `raw.free` can't be used as a value"},

		{"type from the result", "let q: raw.Ptr[u8] = unsafe raw.alloc(1); let _ = q", ""},
		{"no type", "let q = unsafe raw.alloc(1); let _ = q", "`raw.alloc[T](...)`"},
		{"type argument", "unsafe raw.free[int](p)", ""},
		{"wrong type argument", "unsafe raw.free[u8](p)", "expected `raw.Ptr[u8]`, got raw.Ptr[int]"},
		{"write type", "unsafe p.write(\"a\")", "expects `int`"},
		{"write nothing", "unsafe p.write()", "expects 1 argument, got 0"},
		{"write through a chain", "unsafe maybe?.write(1)", "cannot write through an optional pointer"},
		{"cast without a type", "let _ = unsafe p.cast()", "`.cast[U]()`"},
		{"free a number", "unsafe raw.free(1)", "`raw.free` takes a `raw.Ptr[T]`, got int"},
		{"address of a temporary", "let _ = unsafe raw.addr_of(1 + 2)", "takes a variable, field, or element"},
		{"number", "let q: raw.Ptr[int] = unsafe raw.from_addr(p.addr()); let _ = q", ""},
		{"fn_at", "let _ = unsafe raw.fn_at[int](p)", "needs an `extern fn(...)` type"},
		{"fn_addr", "let _ = unsafe raw.fn_addr(1)", "takes an `extern fn`"},
		{"unknown function", "let _ = unsafe raw.aloc[int](1)", "did you mean `raw.alloc`?"},
		{"unknown method", "let _ = unsafe p.reed()", "did you mean `.read()`?"},
		{"moves the value", "let xs = [1]; unsafe raw.alloc[[int]](1).write(own xs); println(xs.len())", "xs"},
	} {
		checkRaw(t, c.name, "import \"std/raw\"\nbind f = fn(p: raw.Ptr[int], b: raw.Ptr[u8], maybe?: ?raw.Ptr[int]): {\n\t"+c.body+"\n}\nbind main = fn(): {}", c.want)
	}
}

// Only std/raw may name an operation of the compiler.
func TestRawLangItems(t *testing.T) {
	checkRaw(t, "outside", "@lang(\"raw.alloc\")\nbind f[T] = fn(n: int) T: panic(\"no\")\nbind main = fn(): {}", "unknown function lang item")
}

// What trusts its caller needs `unsafe`, also without a pointer among its arguments, and however it is
// called.
func TestRawTrustsCaller(t *testing.T) {
	const lock = "let l = raw.Lock.new(); let cv = raw.Condvar.new(); "
	const has = "define Has interface [lock: fn(self), unlock: fn(self)]\nbind f = fn(h: Has): {}\nbind g[T: Has] = fn(h: T): {}\n"
	const reads = "define Reads interface [read: fn(self) int]\nbind f = fn(r: Reads) int: r.read()\n"
	for _, c := range []struct{ name, decls, body, want string }{
		{"thread locals", "", "raw.drop_thread_locals()", "`raw.drop_thread_locals` requires `unsafe`"},
		{"thread locals as a value", "", "let f = raw.drop_thread_locals; f()", "`raw.drop_thread_locals` as a value requires `unsafe`"},
		{"lock", "", lock + "l.lock()", "`raw.Lock.lock` requires `unsafe`"},
		{"unlock", "", lock + "l.unlock()", "`raw.Lock.unlock` requires `unsafe`"},
		{"by the type's name", "", lock + "raw.Lock.unlock(l)", "`raw.Lock.unlock` requires `unsafe`"},
		{"wait", "", lock + "cv.wait(l)", "`raw.Condvar.wait` requires `unsafe`"},
		{"wait_timeout", "", lock + "let _ = cv.wait_timeout(l, 1)", "`raw.Condvar.wait_timeout` requires `unsafe`"},
		{"in unsafe", "", lock + "unsafe { l.lock(); let _ = cv.wait_timeout(l, 1); l.unlock(); raw.drop_thread_locals() }", ""},
		{"harmless", "", lock + "cv.notify_one(); cv.notify_all(); let p = raw.Parker.new(); p.unpark(); p.park()", ""},
		{"interface", has, lock + "f(l)", "`Has`"},
		{"bound", has, lock + "g(l)", "does not satisfy interface Has"},
		{"pointer in an interface", reads, "println(f(unsafe raw.null[int]()))", "`Reads`"},
		{"own type of the same name", "define Lock struct [n: int]\nbind Lock.lock = fn(self): {}\nbind Lock.unlock = fn(self): {}\n" + has, "let l = Lock[n: 1]; l.lock(); f(l); g(l); raw.Parker.new().unpark()", ""},
	} {
		checkRaw(t, c.name, "import \"std/raw\"\n"+c.decls+"bind main = fn(): { "+c.body+" }\n", c.want)
	}
}
