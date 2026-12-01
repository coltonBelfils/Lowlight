package tests

import (
	"path/filepath"
	"strings"
	"testing"

	"lowlight/internal/driver"
)

// Optional chaining through a self-referential (boxed) optional field used to emit
// `getelementptr inbounds ptr, ...` in the LLVM backend, which clang rejects.
func TestOptionalChainThroughBoxedSelfReferentialField(t *testing.T) {
	t.Parallel()
	src := `
define Node struct [ val: int, name: string, next?: ?Node ]
bind Node.label = fn(self) string: "${self.name}#${self.val}"
bind main = fn(): {
	let list = Node[val: 1, name: "a", next?: Node[val: 2, name: "b", next?: Node[val: 3, name: "c", next?: none]]]
	println("${list.next?.val ?? -1}")
	println("${list.next?.next?.val ?? -1}")
	println("${list.next?.next?.name ?? "-"}")
	println("${list.next?.next?.next?.val ?? -1}")
	println("${list.next?.next?.next?.name ?? "-"}")
	println("${list.next?.label() ?? "-"}")
	let n? = list.next?.next?.name.len()
	println("${n? ?? -1}")
}
`
	want := "2\n3\nc\n-1\n-\nb#2\n1"
	for _, release := range []bool{false, true} {
		out := runInlineStrict(t, "optchain_boxed_self_ref", src, release)
		if got := strings.TrimSpace(out); got != want {
			t.Fatalf("release=%v: unexpected output:\n%s\nwant:\n%s", release, got, want)
		}
	}
}

// Emitted LLVM IR and C must be byte-identical across runs (reproducible builds, stable
// object-cache keys, and Stage 2/3 self-hosting parity). Type collection used to walk a
// pointer-keyed Go map, which reordered function-type helpers from run to run.
func TestCodegenOutputIsDeterministic(t *testing.T) {
	t.Parallel()
	root := projectRoot(t)
	cases := []struct {
		path     string
		testMode bool
	}{
		{"examples/mini_lexer_eval.ll", false},
		{"examples/generics_and_pool.ll", false},
		{"examples/interfaces_shapes.ll", false},
		{"tests/core_test.ll", true},
		{"std/http/http.ll", true},
	}
	const runs = 5
	for _, tc := range cases {
		for _, backend := range []string{"llvm", "c11"} {
			var first string
			for i := 0; i < runs; i++ {
				opts := driver.Options{
					EntryPath:   filepath.Join(root, tc.path),
					ProjectRoot: root,
					TestMode:    tc.testMode,
				}
				var out string
				var err error
				if backend == "llvm" {
					out, _, err = driver.EmitLLVM(opts)
				} else {
					out, _, err = driver.EmitC(opts)
				}
				if err != nil {
					t.Fatalf("%s [%s]: emit failed: %v", tc.path, backend, err)
				}
				if i == 0 {
					first = out
				} else if out != first {
					t.Fatalf("%s [%s]: emitted code differs between run 1 and run %d", tc.path, backend, i+1)
				}
			}
		}
	}
}

// Several top-level list constants used to emit duplicate `alloca` names in `main` with the
// LLVM backend, because each global's temporaries are numbered separately.
func TestMultipleListConstantsInOneProgram(t *testing.T) {
	t.Parallel()
	src := `
bind A: [int] = [1, 2]
bind B: [int] = [3]
bind C: [string] = ["x", "y"]

bind main = fn(): println(A.len() + B.len() + C.len())
`
	if out := strings.TrimSpace(runInlineStrict(t, "multi_list_consts", src, false)); out != "5" {
		t.Fatalf("unexpected output %q", out)
	}
}

func TestVectorUsesStdCoreListE2E(t *testing.T) {
	t.Parallel()
	src := `
define Box struct [ id: int ]

const CT_JOIN = ["alpha", "beta", "gamma"].join("-")

bind has_item = fn(c: Containable[int], x: int) bool: c.contains(x)
bind view_str = fn(xs: [int]) string: xs.to_string()

bind main = fn(): {
	// [?T].get(i) with both primitive and boxed-optional elements
	let opt_ints: [?int] = [10, none, 30]
	let g0? = opt_ints.get(0)
	let g1? = opt_ints.get(1)
	let g2? = opt_ints.get(2)
	let g9? = opt_ints.get(9)
	println("${g0? ?? -1}:${g1? ?? -1}:${g2? ?? -1}:${g9? ?? -1}")

	let opt_boxes: [?Box] = [Box[id: 7], none]
	let b0? = opt_boxes.get(0)
	let b1? = opt_boxes.get(1)
	println("${b0?.id ?? -1}:${b1?.id ?? -1}")

	// [string].join at comptime and runtime
	let rt_parts = ["one", "two" + "!"]
	println("$CT_JOIN|${rt_parts.join(",")}")

	// Owned and borrowed slicing on [T] and [N: T]
	let xs = [1, 2, 3, 4]
	let xs_owned = xs[1..3]
	println("${xs_owned.cap() >= 2}:${xs_owned.to_string()}:${view_str(xs[2..=3])}")

	let arr: [4: int] = [5, 6, 7, 8]
	let arr_owned = arr[0..2]
	println("${arr_owned.cap() >= 2}:${arr_owned.to_string()}:${view_str(arr[1..=2])}")

	// when x in xs and Containable[T] boxing of [T]
	let in_hit = match(3):
		when in xs: true
		default: false
	println("$in_hit:${has_item(xs, 4)}:${has_item(xs, 99)}")

	// CoW mutation on static/borrowed [T] views
	let cow = comptime [10, 20, 30]
	cow[1] = 99
	let nested = comptime [[1, 2], [3, 4]]
	nested[0][1] = 88
	println("${cow.to_string()}|${nested.to_string()}")
}
`
	want := "10:-1:30:-1\n7:-1\nalpha-beta-gamma|one,two!\ntrue:[2, 3]:[3, 4]\ntrue:[5, 6]:[6, 7]\ntrue:true:false\n[10, 99, 30]|[[1, 88], [3, 4]]"
	for _, release := range []bool{false, true} {
		out := runInlineStrict(t, "vec_std_core_list", src, release)
		if got := strings.TrimSpace(out); got != want {
			t.Fatalf("release=%v: unexpected output:\n%s\nwant:\n%s", release, got, want)
		}
	}
}

func TestOwnSelfFieldMove(t *testing.T) {
	t.Parallel()
	src := `
define Handle struct [
	fd: int,
	drops: ptr[int],
]

bind Handle.drop = fn(&self): {
	if(self.fd == 0): panic("dropped zeroed Handle (fd == 0)")
	unsafe { *self.drops += 1 }
	self.fd = 0
}

define Wrapper struct [
	h: Handle,
	label: string,
]

bind Wrapper.into_handle = fn(own self) Handle: self.h

define Inner struct [
	h: Handle,
	note: string,
]

define Outer struct [
	inner: Inner,
	extra: string,
	h2: Handle,
]

bind Outer.into_inner = fn(own self) Inner: self.inner

bind take_generic_field[T, F] = fn(v: own T) F: {
	own v.field(comp.fields_of[T]()[0])
}

bind main = fn(): {
	let drops = 0
	{
		let w = Wrapper[h: Handle[fd: 11, drops: unsafe addr_of(drops)], label: "wrap" + "!"]
		let moved_h = w.into_handle()
		assert(moved_h.fd == 11)
		assert(drops == 0)
	}
	assert(drops == 1, "expected 1 drop after direct self.h move, got $drops")

	drops = 0
	{
		let o = Outer[
			inner: Inner[h: Handle[fd: 22, drops: unsafe addr_of(drops)], note: "in" + "!"],
			extra: "out" + "!",
			h2: Handle[fd: 33, drops: unsafe addr_of(drops)],
		]
		let inner = o.into_inner()
		// Sibling h2 on Outer must have been dropped when o was partially moved; inner.h stays alive.
		assert(inner.h.fd == 22)
		assert(drops == 1, "expected sibling h2 to drop once, got $drops")
	}
	assert(drops == 2, "expected both handles to drop once total, got $drops")

	drops = 0
	{
		let w2 = Wrapper[h: Handle[fd: 44, drops: unsafe addr_of(drops)], label: "gen" + "!"]
		let h_gen = take_generic_field[Wrapper, Handle](own w2)
		assert(h_gen.fd == 44)
		assert(drops == 0)
	}
	assert(drops == 1, "expected 1 drop after generic field move, got $drops")

	println("own_self_field_move_ok")
}
`
	for _, release := range []bool{false, true} {
		out := runInlineStrict(t, "own_self_field_move", src, release)
		if got := strings.TrimSpace(out); got != "own_self_field_move_ok" {
			t.Fatalf("release=%v: got %q, want own_self_field_move_ok", release, got)
		}
	}
}

func TestBorrowedInterfaceCopyLLVM(t *testing.T) {
	t.Parallel()
	src := `
define Greeter interface [
	greet: fn(self) string,
]

@derive(Copyable)
define Person struct [
	name: string,
]

bind Person.greet = fn(self) string: "hello " + self.name

bind clone_greeter = fn(g: Greeter) Greeter: g.copy()

bind main = fn(): {
	let copied: Greeter = {
		let p = Person[name: "world" + "!"]
		let g: Greeter = p
		clone_greeter(g)
	}
	println(copied.greet())
}
`
	for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
		for _, release := range []bool{false, true} {
			out := runInlineStrictBackend(t, "borrowed_iface_copy", src, release, backend)
			if got := strings.TrimSpace(out); got != "hello world!" {
				t.Fatalf("backend=%s release=%v: got %q, want %q", backend, release, got, "hello world!")
			}
		}
	}
}

func TestAssignOrGuardToOptional(t *testing.T) {
	t.Parallel()
	src := `
bind parse_int_opt = fn(ok: bool, v: int) ?int:
	if(ok): v else: none

bind assign_case = fn(ok: bool, v: int) int: {
	let p?: ?int = none
	p? = parse_int_opt(ok, v) ?? func <- -1
	p? ?? -99
}

bind decl_case = fn(ok: bool, v: int) int: {
	let q?: ?int = parse_int_opt(ok, v) ?? func <- -2
	q? ?? -99
}

bind main = fn(): {
	println("${assign_case(true, 17)}:${assign_case(false, 17)}:${decl_case(true, 23)}:${decl_case(false, 23)}")
}
`
	for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
		for _, release := range []bool{false, true} {
			out := runInlineStrictBackend(t, "assign_or_guard_opt", src, release, backend)
			if got := strings.TrimSpace(out); got != "17:-1:23:-2" {
				t.Fatalf("backend=%s release=%v: got %q, want %q", backend, release, got, "17:-1:23:-2")
			}
		}
	}
}

func TestPrimitiveToStringLLVM(t *testing.T) {
	t.Parallel()
	src := `
bind format_to_string_val = fn(x: &int) string: {
	x += 1
	x.to_string()
}

bind main = fn(): {
	let n = 41
	let s = format_to_string_val(&n)
	let f = 3.5
	let b = true
	let u = u64(99)
	let ch = 'A'
	println("${s}:${b.to_string()}:${u.to_string()}:${f.to_string()}:${ch.to_string()}")
}
`
	for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
		for _, release := range []bool{false, true} {
			out := runInlineStrictBackend(t, "prim_to_string", src, release, backend)
			if got := strings.TrimSpace(out); got != "42:true:99:3.5:A" {
				t.Fatalf("backend=%s release=%v: got %q, want %q", backend, release, got, "42:true:99:3.5:A")
			}
		}
	}
}

func TestBoolI1CastLLVM(t *testing.T) {
	t.Parallel()
	src := `
bind G_FLAG: bool = (10 > 3)

define Flags struct [
	a: bool,
	b: bool,
]

bind take_bool = fn(flag: bool) int:
	if(flag): int(flag) + int(i32(flag)) + int(u8(flag)) + int(i8(flag)) + int(u64(flag)) else: 0

bind flip = fn(b: &bool): { b = not b }

bind main = fn(): {
	let f = Flags[a: true, b: false]
	let local_b = false
	local_b = (5 == 5)
	flip(&f.b)
	let sum = int(G_FLAG) + int(f.a) + int(f.b) + int(local_b) + take_bool(f.a)
	println("${sum}:${f.b}")
}
`
	for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
		for _, release := range []bool{false, true} {
			out := runInlineStrictBackend(t, "bool_i1_cast", src, release, backend)
			if got := strings.TrimSpace(out); got != "9:true" {
				t.Fatalf("backend=%s release=%v: got %q, want %q", backend, release, got, "9:true")
			}
		}
	}
}

func TestDivergingAssignLLVM(t *testing.T) {
	t.Parallel()
	src := `
bind assign_diverge = fn(early: bool) int: {
	let x = 10
	x = if(early): { func <- 42 } else: 5
	x
}

bind compound_diverge = fn(early: bool) int: {
	let x = 10
	x += if(early): { func <- 77 } else: 3
	x
}

bind main = fn(): {
	let a = assign_diverge(true)
	let b = assign_diverge(false)
	let c = compound_diverge(true)
	let d = compound_diverge(false)
	println("${a}:${b}:${c}:${d}")
}
`
	for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
		for _, release := range []bool{false, true} {
			out := runInlineStrictBackend(t, "diverging_assign", src, release, backend)
			if got := strings.TrimSpace(out); got != "42:5:77:13" {
				t.Fatalf("backend=%s release=%v: got %q, want %q", backend, release, got, "42:5:77:13")
			}
		}
	}
}

func TestAlignmentLLVM(t *testing.T) {
	t.Parallel()
	src := `
bind G_BYTE: u8 = u8(7)
bind G_SHORT: i16 = i16(-123)

@packed
define PackedBytes struct [
	tag: u8,
	num: u64,
	tail: i16,
]

define SmallEnum enum [
	Byte: u8,
	Empty,
]

bind sum_pair = fn(p: +[u8, u8]) u8: p.0 + p.1

bind main = fn(): {
	let pb = PackedBytes[tag: u8(3), num: u64(9001), tail: i16(44)]
	let tup = +[u8(10), u8(20)]
	let opt?: ?u16 = u16(55)
	let e = SmallEnum.Byte(u8(9))
	let ev = match(e):
		when Byte(x): int(x)
		default: 0
	let ov = opt? ?? u16(0)
	println("${int(G_BYTE)}:${int(G_SHORT)}:${int(pb.tag)}:${pb.num}:${int(pb.tail)}:${int(sum_pair(tup))}:${int(ov)}:${ev}")
}
`
	for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
		for _, release := range []bool{false, true} {
			out := runInlineStrictBackend(t, "alignment_llvm", src, release, backend)
			if got := strings.TrimSpace(out); got != "7:-123:3:9001:44:30:55:9" {
				t.Fatalf("backend=%s release=%v: got %q, want %q", backend, release, got, "7:-123:3:9001:44:30:55:9")
			}
		}
	}
}

func TestFloatModuloLLVM(t *testing.T) {
	t.Parallel()
	src := `
bind main = fn(): {
	let a = 7.5 % 2.0
	let b = -7.5 % 2.0
	let c = 5.25
	c %= 2.0
	let d = f32(7.5) % f32(2.0)
	let e = f32(-7.5)
	e %= f32(2.0)
	println("${a}:${b}:${c}:${d}:${e}")
}
`
	var expected string
	for _, backend := range []driver.BackendKind{driver.BackendC11, driver.BackendLLVM} {
		for _, release := range []bool{false, true} {
			out := strings.TrimSpace(runInlineStrictBackend(t, "float_modulo", src, release, backend))
			if expected == "" {
				expected = out
				if expected != "1.5:-1.5:1.25:1.5:-1.5" {
					t.Fatalf("backend=%s release=%v: unexpected output %q", backend, release, out)
				}
			} else if out != expected {
				t.Fatalf("parity mismatch backend=%s release=%v: got %q, want %q", backend, release, out, expected)
			}
		}
	}
}

func TestMatchNegZero(t *testing.T) {
	t.Parallel()
	src := `
bind match_int_neg0 = fn(x: int) int:
	match(x):
		when -0: 111
		when -1: 222
		default: 333

bind match_float_neg0 = fn(f: float) int:
	match(f):
		when -0.0: 444
		default: 555

bind main = fn(): {
	let a = match_int_neg0(0)
	let b = match_int_neg0(-0)
	let c = match_int_neg0(1)
	let d = match_float_neg0(0.0)
	let e = match_float_neg0(-0.0)
	let f = match_float_neg0(1.25)
	println("${a}:${b}:${c}:${d}:${e}:${f}")
}
`
	for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
		for _, release := range []bool{false, true} {
			out := runInlineStrictBackend(t, "match_neg_zero", src, release, backend)
			if got := strings.TrimSpace(out); got != "111:111:333:444:444:555" {
				t.Fatalf("backend=%s release=%v: got %q, want %q", backend, release, got, "111:111:333:444:444:555")
			}
		}
	}
}

func TestMultiMatchOwnership(t *testing.T) {
	t.Parallel()
	src := `
define Item enum [
	Text: string,
	NoneVal,
]

bind combine = fn(take_first: bool) string: {
	let a = Item.Text("alpha".copy())
	let b = Item.Text("beta".copy())
	if(take_first): {
		match(a, b):
			when Text(own s), Text(r): s + ":" + r
			default: "other".copy()
	} else: {
		match(a, b):
			when Text(l), Text(own s): l + ":" + s
			default: "other".copy()
	}
}

bind main = fn(): {
	let x = combine(true)
	let y = combine(false)
	println("${x}|${y}")
}
`
	for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
		for _, release := range []bool{false, true} {
			out := runInlineStrictBackend(t, "multi_match_ownership", src, release, backend)
			if got := strings.TrimSpace(out); got != "alpha:beta|alpha:beta" {
				t.Fatalf("backend=%s release=%v: got %q, want %q", backend, release, got, "alpha:beta|alpha:beta")
			}
		}
	}
}

func TestOptionalChainCallableField(t *testing.T) {
	t.Parallel()
	src := `
define Handler struct [
	name: string,
	on_click: cl(int) int,
	opt_cb?: ?fn(int) int,
]

bind run_handler = fn(h?: ?Handler, tup?: ?+[fn(int) int, string]) string: {
	let a = h?.on_click(7) ?? -1
	let b = h?.opt_cb?(7) ?? -2
	let c = tup?.0(7) ?? -3
	"${a}:${b}:${c}"
}

bind main = fn(): {
	let bias = 10
	let h?: ?Handler = Handler[
		name: "btn".copy(),
		on_click: cl(ev: int) int: ev + bias,
		opt_cb?: fn(ev: int) int: ev * 2,
	]
	let t?: ?+[fn(int) int, string] = +[fn(ev: int) int: ev + 100, "tag".copy()]
	let empty_h?: ?Handler = none
	let empty_t?: ?+[fn(int) int, string] = none
	let some_out = run_handler(h?, t?)
	let none_out = run_handler(empty_h?, empty_t?)
	println("${some_out}|${none_out}")
}
`
	for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
		for _, release := range []bool{false, true} {
			out := runInlineStrictBackend(t, "opt_chain_callable_field", src, release, backend)
			if got := strings.TrimSpace(out); got != "17:14:107|-1:-2:-3" {
				t.Fatalf("backend=%s release=%v: got %q, want %q", backend, release, got, "17:14:107|-1:-2:-3")
			}
		}
	}
}

func TestImplementsNestedSelf(t *testing.T) {
	t.Parallel()
	src := `
define Chainable interface [
	step: fn(self) ?Self,
	any_match: fn(self, candidates: [Self], pred: fn(Self) bool) bool,
]

@derive(Copyable)
define Counter struct [
	n: int,
]

bind Counter.step = fn(self) ?Counter:
	if(self.n > 0): Counter[n: self.n - 1] else: none

bind Counter.any_match = fn(self, candidates: [Counter], pred: fn(Counter) bool) bool: {
	for(c in candidates): {
		if(pred(c)): func <- true
	}
	false
}

bind run_chain[T: Chainable] = fn(x: T, xs: [T], p: fn(T) bool) bool:
	if(x.step() as next_x): next_x.any_match(xs, p) else: false

bind main = fn(): {
	let c = Counter[n: 3]
	let xs = [Counter[n: 1], Counter[n: 2]]
	let ok = run_chain[Counter](c, xs, fn(item: Counter) bool: item.n == 2)
	let empty_ok = run_chain[Counter](Counter[n: 0], xs, fn(item: Counter) bool: true)
	println("${ok}:${empty_ok}")
}
`
	for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
		for _, release := range []bool{false, true} {
			out := runInlineStrictBackend(t, "implements_nested_self", src, release, backend)
			if got := strings.TrimSpace(out); got != "true:false" {
				t.Fatalf("backend=%s release=%v: got %q, want %q", backend, release, got, "true:false")
			}
		}
	}
}

// LOW-525
func TestBoxedOptionalTempLeak(t *testing.T) {
	src := `
define Node struct [
	val: int,
	next?: ?Node,
]

bind read_opt = fn(n?: ?Node) int:
	if(n?): n.val else: 0

bind main = fn(): {
	let sum = 0
	let local = Node[val: 7, next?: none]
	for(i in 0..20): {
		sum += read_opt(Node[val: 42, next?: none])
		sum += read_opt(local)
	}
	println(sum)
}
`
	for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
		for _, release := range []bool{false, true} {
			out := runInlineStrictBackend(t, "boxed_optional_temp_leak", src, release, backend)
			if got := strings.TrimSpace(out); got != "980" {
				t.Fatalf("backend=%s release=%v: got %q, want %q", backend, release, got, "980")
			}
		}
	}
}

// LOW-526
func TestBoxedOptionalResource(t *testing.T) {
	src := `
define ResNode struct [
	label: string,
	next?: ?ResNode,
]

bind inspect = fn(x?: ?ResNode) string:
	if(x?): x.label.copy() else: "none"

bind main = fn(): {
	let n = ResNode[label: "hello".copy(), next?: none]
	let a = inspect(n)
	let b = inspect(n)
	assert(a == "hello" and b == "hello" and n.label == "hello", "borrowed boxed ?ResNode intact")

	let acc = ""
	for(i in 0..10): {
		acc = inspect(ResNode[label: "temp_${i}", next?: none])
	}
	assert(acc == "temp_9", "fresh boxed ?ResNode rvalues freed cleanly")

	let child = ResNode[label: "b".copy(), next?: none]
	let parent = ResNode[label: "a".copy(), next?: own child]
	let p_lbl = inspect(parent)
	let c_lbl = inspect(parent.next?)
	println("${p_lbl}->${c_lbl}:${n.label}:${acc}")
}
`
	for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
		for _, release := range []bool{false, true} {
			out := runInlineStrictBackend(t, "boxed_optional_resource", src, release, backend)
			if got := strings.TrimSpace(out); got != "a->b:hello:temp_9" {
				t.Fatalf("backend=%s release=%v: got %q, want %q", backend, release, got, "a->b:hello:temp_9")
			}
		}
	}
}

// LOW-529
func TestExternMutParam(t *testing.T) {
	src := `
extern modf: fn(x: f64, iptr: &f64) f64

bind main = fn(): {
	let whole = 0.0
	let frac = unsafe modf(3.75, &whole)
	println("${int(whole)}:${int(frac * 100.0)}")
}
`
	for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
		for _, release := range []bool{false, true} {
			out := runInlineStrictBackend(t, "extern_mut_param", src, release, backend)
			if got := strings.TrimSpace(out); got != "3:75" {
				t.Fatalf("backend=%s release=%v: got %q, want %q", backend, release, got, "3:75")
			}
		}
	}
}

// LOW-530
func TestExternLibcCollision(t *testing.T) {
	src := `
extern strlen: fn(s: ptr[u8]) i32
extern exit: fn(code: i32)
extern close: fn(fd: i32) i32
extern close as close64: fn(fd: int) int

bind main = fn(): {
	let msg = "hello"
	let n = unsafe strlen(msg.c_str())
	let c = unsafe close(i32(-1))
	let c64 = unsafe close64(-1)
	if(false): unsafe exit(i32(1))
	println("${int(n)}:${c == i32(-1)}:${c64 == -1}")
}
`
	for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
		for _, release := range []bool{false, true} {
			out := runInlineStrictBackend(t, "extern_libc_collision", src, release, backend)
			if got := strings.TrimSpace(out); got != "5:true:true" {
				t.Fatalf("backend=%s release=%v: got %q, want %q", backend, release, got, "5:true:true")
			}
		}
	}
}

// LOW-623
func TestDeriveDiagnostics(t *testing.T) {
	src := `
const shared_tag[T] = fn(v: T) string: {
	let n = comptime comp.type_name[T]()
	"${n}:${v.label}"
}

@derivable(tag_a: shared_tag)
define TagA interface [
	tag_a: fn(self) string,
]

@derivable(tag_b: shared_tag)
define TagB interface [
	tag_b: fn(self) string,
]

@derive(TagA)
@derive(TagB)
define Good struct [
	label: string,
]

bind main = fn(): {
	let g = Good[label: "ok"]
	println("${g.tag_a()}|${g.tag_b()}")
}
`
	for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
		for _, release := range []bool{false, true} {
			out := runInlineStrictBackend(t, "derive_diagnostics", src, release, backend)
			if got := strings.TrimSpace(out); got != "Good:ok|Good:ok" {
				t.Fatalf("backend=%s release=%v: got %q, want %q", backend, release, got, "Good:ok|Good:ok")
			}
		}
	}
}
