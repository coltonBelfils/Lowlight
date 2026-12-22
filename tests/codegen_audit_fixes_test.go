package tests

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"lowlight/internal/driver"
)

// runUBSan runs src on backend with ASan/UBSan and returns stdout, failing on any sanitizer
// report: UBSan prints and continues by default, so its reports only show up on stderr.
func runUBSan(t *testing.T, name, src string, backend driver.BackendKind) string {
	t.Helper()
	var stdout, stderr bytes.Buffer
	rc, err := driver.Run(driver.Options{
		EntryPath:   filepath.Join(t.TempDir(), name+".ll"),
		SrcOverride: src,
		ProjectRoot: projectRoot(t),
		Backend:     backend,
		ExtraCFlags: strictCFlags,
		Env:         []string{"LOWLIGHT_CHECK_LEAKS=1", "ASAN_OPTIONS=detect_leaks=0"},
	}, nil, &stdout, &stderr)
	if err != nil || rc != 0 {
		t.Fatalf("[%s %s] rc=%d err=%v\nstderr:\n%s", name, backend, rc, err, stderr.String())
	}
	if strings.Contains(stderr.String(), "runtime error") {
		t.Fatalf("[%s %s] sanitizer report:\n%s", name, backend, stderr.String())
	}
	return stdout.String()
}

// runBothBackends runs src strictly (ASan/UBSan, leak checks) on both backends and returns the
// LLVM output after checking the two agree.
func runBothBackends(t *testing.T, name, src string) string {
	t.Helper()
	llvm := runInlineStrictBackend(t, name+"_llvm", src, false, driver.BackendLLVM)
	c11 := runInlineStrictBackend(t, name+"_c11", src, false, driver.BackendC11)
	if llvm != c11 {
		t.Fatalf("[%s] backends disagree\nllvm:\n%s\nc11:\n%s", name, llvm, c11)
	}
	return llvm
}

// LOW-382: 16-bit wrapping multiplication must not overflow C's int after promotion.
func TestNarrowIntMultiplyWrapsWithoutUB(t *testing.T) {
	t.Parallel()
	src := `
bind main = fn(): {
	let a = u16(50000)
	let b = i16(300)
	let c = i16(-32768)
	let d = u8(200)
	println("${a * a} ${b * b} ${c * i16(-1)} ${d * d} ${-c}")
}
`
	for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
		got := strings.TrimSpace(runUBSan(t, "narrow_mul", src, backend))
		if got != "63744 24464 -32768 64 -32768" {
			t.Fatalf("[%s] got %q", backend, got)
		}
	}
}

// LOW-383: an enum backed by an unsigned integer type orders and widens as unsigned
// (u8 200 > 1, int(200) == 200) on both backends, directly and through derived Comparable.
func TestUnsignedEnumOrderingAndWidening(t *testing.T) {
	t.Parallel()
	src := `
@derive(Equatable, Comparable)
define Level enum u8 [
	low = 1,
	high = 200,
]

@derive(Equatable, Comparable)
define Lv struct [
	l: Level,
]

bind main = fn(): {
	let lo = Lv[l: Level.low]
	let hi = Lv[l: Level.high]
	println("${Level.low < Level.high} ${Level.high < Level.low} ${lo < hi} ${hi < lo} ${lo.cmp(hi)} ${int(Level.high)}")
}
`
	got := strings.TrimSpace(runBothBackends(t, "unsigned_enum_cmp", src))
	if got != "true false true false -1 200" {
		t.Fatalf("got %q", got)
	}
}

// LOW-384: the LLVM runtime's ll_eq__f32/f64 (used by element-wise equality helpers) follow IEEE
// equality like a direct `==` and the C11 backend's `((a) == (b))`: NaN is never equal to NaN.
func TestLLVMFloatEqHelpersAreIEEE(t *testing.T) {
	t.Parallel()
	src := "bind main = fn(): {\n\tlet n = 0.0 / 0.0\n\tprintln(\"${n == n}\")\n}\n"
	ir, _, err := driver.EmitLLVM(driver.Options{
		EntryPath:   filepath.Join(t.TempDir(), "float_eq.ll"),
		SrcOverride: src,
		ProjectRoot: projectRoot(t),
	})
	if err != nil {
		t.Fatal(err)
	}
	text := string(ir)
	for _, fn := range []string{"@ll_eq__f32(", "@ll_eq__f64("} {
		i := strings.Index(text, "define internal i1 "+fn)
		if i < 0 {
			t.Fatalf("%s not emitted", fn)
		}
		body := text[i:]
		body = body[:strings.Index(body, "\n}")]
		if strings.Contains(body, "fcmp uno") || !strings.Contains(body, "fcmp oeq") {
			t.Errorf("%s is not plain IEEE equality:\n%s", fn, body)
		}
	}
	if got := strings.TrimSpace(runBothBackends(t, "float_eq_nan", src)); got != "false" {
		t.Fatalf("NaN == NaN printed %q", got)
	}
}

// LOW-388: copying an interface box whose concrete type can't be copied panics with the full
// message on the LLVM backend too (it used to pass null and print "<unknown>:0: ").
func TestNonCopyableBoxCopyPanicMessage(t *testing.T) {
	t.Parallel()
	src := `
define Named interface [
	name: fn(self) string,
]

define Dog struct [
	n: string,
]

const Dog.name = fn(self) string: self.n.copy()

bind main = fn(): {
	let a: Named = Dog[n: "rex"]
	let b = a.copy()
	println(b.name())
}
`
	for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
		rc, _, stderr := runPanicking(t, "box_copy_"+string(backend), src, backend)
		if rc == 0 || !strings.Contains(stderr, "<vtable>:0: boxed interface concrete value does not support .copy()") {
			t.Errorf("[%s] rc=%d stderr:\n%s", backend, rc, stderr)
		}
	}
}

// LOW-389: the runtimes' string push helpers panic when len + suffix + 1 would overflow int64
// instead of wrapping past ll_str_ensure_owned_cap and writing out of bounds. Generated code
// can't build a string that long, so this pins the guard in the emitted runtimes.
func TestStringPushLengthOverflowGuard(t *testing.T) {
	t.Parallel()
	src := "bind main = fn(): {\n\tlet xs = [1, 2]\n\tprintln(\"${xs}\")\n}\n"
	opts := driver.Options{
		EntryPath:   filepath.Join(t.TempDir(), "str_push.ll"),
		SrcOverride: src,
		ProjectRoot: projectRoot(t),
	}
	ir, _, err := driver.EmitLLVM(opts)
	if err != nil {
		t.Fatal(err)
	}
	text := string(ir)
	for _, fn := range []string{"@ll_str_push_p(", "@ll_str_push_bytes("} {
		i := strings.Index(text, "define internal void "+fn)
		if i < 0 {
			t.Fatalf("%s not emitted", fn)
		}
		body := text[i:]
		body = body[:strings.Index(body, "\n}")]
		if !strings.Contains(body, "%too_long = icmp sgt i64") || !strings.Contains(body, "call void @ll_panic_cstr(") {
			t.Errorf("%s has no length overflow guard:\n%s", fn, body)
		}
	}
	c, _, err := driver.EmitC(opts)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c, `if (slen > INT64_MAX - 1 - s->len) ll_panic_cstr("out of memory: string length overflow"`) {
		t.Error("C ll_str_push has no length overflow guard")
	}
	if got := strings.TrimSpace(runBothBackends(t, "str_push_ok", src)); got != "[1, 2]" {
		t.Fatalf("got %q", got)
	}
}

// LOW-390: @inline/@noinline reach the LLVM function header, and dereferencing a raw.Ptr[bool]
// loads a byte and tests it against 0 (like every other bool load), so a C-written bool
// holding 2 reads as true rather than an out-of-range i1.
func TestLLVMInlineAttrsAndBoolDeref(t *testing.T) {
	t.Parallel()
	src := `
import "std/raw"

@inline
const add1 = fn(x: int) int: x + 1

@noinline
const add2 = fn(x: int) int: x + 2

bind main = fn(): {
	let x = u8(2)
	let p = unsafe raw.addr_of(x).cast[bool]()
	let c = unsafe *p
	println("${add1(1)} ${add2(1)} ${c}")
}
`
	ir, _, err := driver.EmitLLVM(driver.Options{
		EntryPath:   filepath.Join(t.TempDir(), "inline_attrs.ll"),
		SrcOverride: src,
		ProjectRoot: projectRoot(t),
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"@ll_fn_add1(i64 %ll_x_1.param) alwaysinline {", "@ll_fn_add2(i64 %ll_x_1.param) noinline {"} {
		if !strings.Contains(string(ir), want) {
			t.Errorf("LLVM IR missing %q", want)
		}
	}
	got := strings.TrimSpace(runInlineStrict(t, "bool_deref", src, false))
	if got != "2 3 true" {
		t.Fatalf("got %q", got)
	}
}

// LOW-379: raw.alloc, raw.alloc_uninit and raw.realloc with a negative count or an overflowing
// count * sizeof(T) panic instead of allocating a 1-byte or wrapped buffer.
func TestRawAllocRejectsNegativeAndOverflowingSizes(t *testing.T) {
	t.Parallel()
	cases := []struct{ name, body, want string }{
		{"alloc_negative", "let p = unsafe raw.alloc[int](-1)\n\tunsafe raw.free(p)", "allocation count is negative"},
		{"alloc_overflow", "let p = unsafe raw.alloc[int](2305843009213693952)\n\tunsafe raw.free(p)", "allocation size overflow"},
		{"uninit_overflow", "let p = unsafe raw.alloc_uninit[i32](4611686018427387904)\n\tunsafe raw.free(p)", "allocation size overflow"},
		{"realloc_negative", "let p = unsafe raw.alloc[int](2)\n\tlet q = unsafe raw.realloc(p, -3)\n\tunsafe raw.free(q)", "allocation count is negative"},
	}
	for _, tc := range cases {
		src := "import \"std/raw\"\n\nbind main = fn(): {\n\t" + tc.body + "\n}\n"
		for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
			rc, _, stderr := runPanicking(t, tc.name, src, backend)
			if rc != 1 || !strings.Contains(stderr, tc.want) {
				t.Errorf("[%s %s] exit %d, want a panic containing %q; stderr:\n%s", tc.name, backend, rc, tc.want, stderr)
			}
		}
	}
	got := strings.TrimSpace(runBothBackends(t, "alloc_ok", "import \"std/raw\"\n\nbind main = fn(): {\n\tlet p = unsafe raw.alloc[int](0)\n\tlet q = unsafe raw.realloc(p, 4)\n\tunsafe raw.free(q)\n\tprintln(\"ok\")\n}\n"))
	if got != "ok" {
		t.Fatalf("got %q", got)
	}
}

// LOW-378: for(&x in xs) over a comptime-baked (.rodata, cap 0) list promotes it to its own
// buffer before writing through the element pointers, instead of faulting on .rodata.
func TestMutableForPromotesRodataList(t *testing.T) {
	t.Parallel()
	src := `
bind main = fn(): {
	let xs = comptime [1, 2, 3]
	for(&x in xs): x += 10
	println("${xs}")
	let ys = comptime ["a", "b"]
	for(i, &y in ys): y.push("!")
	println("${ys}")
}
`
	if got := strings.TrimSpace(runBothBackends(t, "for_mut_rodata", src)); got != "[11, 12, 13]\n[a!, b!]" {
		t.Fatalf("got %q", got)
	}
}

// LOW-380: a value-producing while that stored an owned value in an earlier iteration frees
// it when a later iteration leaves early (func <-), on both backends with leak checking.
func TestWhileResultFreedOnEarlyExit(t *testing.T) {
	t.Parallel()
	src := `
bind f = fn(n: int) string: {
	let i = 0
	let s = while(i < 3) string: {
		i += 1
		if(i == 2 and n == 1): func <- "early"
		"v${i}"
	} else: "none"
	s
}

bind main0 = fn(): {
	println(f(0))
	println(f(1))
}
@derive(Equatable)
define Tok struct [
	s: string,
]

bind Tok.drop = fn(&self): println("drop ${self.s}")

bind g = fn(n: int) ?Tok: {
	let i = 0
	let t? = while(i < 3) ?Tok: {
		i += 1
		if(i == 2 and n == 1): func <- none
		Tok[s: "t${i}"]
	}
	t?
}

bind main = fn(): {
	main0()
	for(k in 0..2): {
		let w = while(k < 5) string: {
			while <- "x${k}"
		} else: "none"
		println(w)
	}
	println("${g(0) == none}")
	println("${g(1) == none}")
}
`
	want := "v3\nearly\nx0\nx1\ndrop t1\ndrop t2\nfalse\ndrop t3\ndrop t1\ntrue"
	if got := strings.TrimSpace(runBothBackends(t, "while_early_exit", src)); got != want {
		t.Fatalf("got %q", got)
	}
}

// LOW-377: assigning a non-plain value evaluates the target's address once (drop old + store
// new share it), and the right-hand value is freed if evaluating the target unwinds.
func TestAssignTargetEvaluatedOnceAndRhsHeld(t *testing.T) {
	t.Parallel()
	src := `
bind next = fn(n: &int) int: {
	n += 1
	n - 1
}

bind main0 = fn(): {
	let c = 0
	let xs = ["a".copy(), "b".copy(), "c".copy()]
	xs[next(&c)] = "X".copy()
	let arr = [3: "p".copy(), "q".copy(), "r".copy()]
	arr[next(&c)] = "Y".copy()
	println("${c} ${xs} ${arr}")
}
bind put = fn(xs: &[string], i: int): {
	xs[if(i > 5): func <- else: i] = "X${i}"
}

bind main = fn(): {
	main0()
	let xs = ["a".copy(), "b".copy()]
	put(&xs, 1)
	put(&xs, 9)
	println("${xs}")
}
`
	if got := strings.TrimSpace(runBothBackends(t, "assign_target_once", src)); got != "2 [X, b, c] [p, Y, r]\n[a, X1]" {
		t.Fatalf("got %q", got)
	}
}

// LOW-381: an unwind in a later piece of an interpolated string, list/set/map/tuple/struct
// literal, or owned call argument frees the pieces already built (leak-checked, both backends).
func TestPartialTemporariesFreedOnUnwind(t *testing.T) {
	t.Parallel()
	src := `
define Pair struct [
	a: string,
	b: string,
]

bind take2 = fn(a: own string, b: own string) int: a.len() + b.len()

bind interp = fn(c: bool) string: "${"x".copy()}-${if(c): func <- "early" else: "y"}"

bind list = fn(c: bool) int: {
	let xs = ["x".copy(), if(c): func <- 0 else: "y".copy()]
	xs.len()
}

bind st = fn(c: bool) int: {
	let p = Pair[a: "x".copy(), b: if(c): func <- 0 else: "y".copy()]
	p.a.len()
}

bind call = fn(c: bool) int: take2("x".copy(), if(c): func <- 0 else: "y".copy())

bind tup = fn(c: bool) int: {
	let t = +["x".copy(), if(c): func <- 0 else: "y".copy()]
	t.0.len()
}

bind setl = fn(c: bool) int: {
	let s = #["x".copy(), if(c): func <- 0 else: "y".copy()]
	s.len()
}

bind mapl = fn(c: bool) int: {
	let m = #["x".copy(): 1, "z".copy(): if(c): func <- 0 else: 2]
	m.len()
}

bind main = fn(): {
	println("${tup(false)} ${tup(true)} ${setl(false)} ${setl(true)} ${mapl(false)} ${mapl(true)}")
	println("${interp(false)} ${interp(true)}")
	println("${list(false)} ${list(true)}")
	println("${st(false)} ${st(true)}")
	println("${call(false)} ${call(true)}")
}
`
	want := "1 0 2 0 2 0\nx-y early\n2 0\n1 0\n2 0"
	if got := strings.TrimSpace(runBothBackends(t, "partial_temps", src)); got != want {
		t.Fatalf("got %q", got)
	}
}

// LOW-376: if/for/match on a field of a temporary (make_holder().xs) borrow it in place and
// keep the temporary alive for the construct (freed on early exit too), instead of reading
// freed memory or double-freeing the field (ASan, leak checks, both backends).
func TestTemporaryFieldProjectionsInIfForMatch(t *testing.T) {
	t.Parallel()
	src := `
define Holder struct [
	opt_str?: ?string,
	xs: [string],
	name: string,
]

bind make_holder = fn() Holder: Holder[opt_str?: "hello".copy(), xs: ["a".copy(), "b".copy()], name: "n".copy()]

bind first_b = fn() string: {
	for(x in make_holder().xs): if(x == "b"): func <- "found ${x}"
	"none"
}

bind main = fn(): {
	println(first_b())
	if(make_holder().opt_str? as s): println("if ${s}")
	for(x in make_holder().xs): println("for ${x}")
	match(make_holder().name):
		when "n": println("match n")
		default: println("other")
}
`
	want := "found b\nif hello\nfor a\nfor b\nmatch n"
	if got := strings.TrimSpace(runBothBackends(t, "temp_projection", src)); got != want {
		t.Fatalf("got %q", got)
	}
}

// LOW-385: tagged enums have the C11 union layout on LLVM too (size_of/align_of agree), and
// extern C calls mark narrow integer/bool parameters and returns zeroext/signext.
func TestTaggedEnumLayoutAndExternExtAttrs(t *testing.T) {
	t.Parallel()
	layout := `
define Small enum [
	a: u8,
	b,
]

define Mid enum [
	x: i32,
	y: u16,
]

define Big enum [
	s: string,
	n: int,
]


bind main = fn(): {
	println("${type.size_of[Small]()} ${type.align_of[Small]()} ${type.size_of[Mid]()} ${type.align_of[Mid]()} ${type.size_of[Big]()}")
}
`
	if got := strings.TrimSpace(runBothBackends(t, "enum_layout", layout)); got != "8 4 8 4 32" {
		t.Fatalf("layout: got %q", got)
	}
	ext := `
extern "toupper" as c_toupper: fn(c: u8) i16
extern "abs" as c_abs: fn(v: i8) i32

bind main = fn(): {
	let r = unsafe c_toupper(u8(97))
	let a = unsafe c_abs(i8(-5))
	println("${r} ${a}")
}
`
	ir, _, err := driver.EmitLLVM(driver.Options{
		EntryPath:   filepath.Join(t.TempDir(), "ext_attrs.ll"),
		SrcOverride: ext,
		ProjectRoot: projectRoot(t),
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"declare signext i16 @toupper(i8 zeroext)",
		"declare i32 @abs(i8 signext)",
		"call signext i16 @toupper(i8 zeroext %",
		"call i32 @abs(i8 signext %",
	} {
		if !strings.Contains(string(ir), want) {
			t.Errorf("LLVM IR missing %q", want)
		}
	}
	if got := strings.TrimSpace(runBothBackends(t, "ext_attrs", ext)); got != "65 5" {
		t.Fatalf("ext: got %q", got)
	}
}

// LOW-387: TLS runtime structure on both backends: C11 keeps probing libssl candidates past
// one missing a symbol and waits through ll_tls_wait (EINTR, errors, blocking timeouts,
// 2^31-1 byte chunks); LLVM checks SSL_set_fd in both handshakes, fails a stalled send instead of
// spinning, and polls for WANT_WRITE in recv. TestLLVMTlsInitClosesHandleOnDlsymFailure
// covers LLVM's probing with a stub dlopen.
func TestTLSRuntimeHardening(t *testing.T) {
	t.Parallel()
	opts := driver.Options{
		EntryPath:   filepath.Join(t.TempDir(), "tls_rt.ll"),
		SrcOverride: "bind main = fn(): println(\"x\")\n",
		ProjectRoot: projectRoot(t),
	}
	c, _, err := driver.EmitC(opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"goto ll_tls_next_path", "static inline int ll_tls_wait(", "int chunk = left > 0x7fffffff ? 0x7fffffff : (int)left;", "err == LL_SSL_ERROR_WANT_READ || err == LL_SSL_ERROR_WANT_WRITE"} {
		if !strings.Contains(c, want) {
			t.Errorf("C runtime missing %q", want)
		}
	}
	ir, _, err := driver.EmitLLVM(opts)
	if err != nil {
		t.Fatal(err)
	}
	text := string(ir)
	if n := strings.Count(text, "%sfd_ok = icmp eq i32 %sfd_rc, 1"); n != 2 {
		t.Errorf("SSL_set_fd checked %d times, want 2", n)
	}
	for _, want := range []string{"%pr_ok = icmp sgt i32 %pr, 0", "%is_ww = icmp eq i32 %err, 3", "/usr/lib/libssl.so"} {
		if !strings.Contains(text, want) {
			t.Errorf("LLVM runtime missing %q", want)
		}
	}
}
