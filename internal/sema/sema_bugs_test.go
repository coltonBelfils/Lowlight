package sema_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"lowlight/internal/diag"
	"lowlight/internal/sema"
)

func checkSrcInTempDir(t *testing.T, files map[string]string, entry string) *diag.Reporter {
	t.Helper()
	dir := t.TempDir()
	for rel, content := range files {
		full := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	entryPath := filepath.Join(dir, entry)
	rep := diag.NewReporter()
	_ = sema.Check(entryPath, files[entry], dir, rep)
	return rep
}

// LOW-92
func TestMustUseError(t *testing.T) {
	rep := checkSrc(`
@must_use
bind compute = fn() int: 7
bind main = fn() void: {
	compute()
}
`)
	if !rep.HasErrors() {
		t.Fatalf("expected compile error for discarded @must_use call, got warnings/none:\n%s", rep.Format())
	}
	if !strings.Contains(rep.Format(), "@must_use") {
		t.Fatalf("expected @must_use error message, got:\n%s", rep.Format())
	}
}

// LOW-131
func TestOptionalIdentTypeParam(t *testing.T) {
	okRep := checkSrc(`
define Box[T] struct [val: T]
bind wrap[T] = fn(x: T, opt?: ?T) Box[T]: Box[val: own x]
bind main = fn(): {
	let b = wrap[int](1, none)
	println("${b.val}")
}
`)
	if okRep.HasErrors() {
		t.Fatalf("expected valid generic params, got:\n%s", okRep.Format())
	}

	badRep := checkSrc(`
bind bad_fn[T] = fn(x?: T) int: 1
bind main = fn(): {
	let _ = bad_fn[int](1)
}
`)
	if !badRep.HasErrors() || !strings.Contains(badRep.Format(), "non-optional type") {
		t.Fatalf("expected error for `?`-suffixed parameter of non-optional type param T, got:\n%s", badRep.Format())
	}
}

// LOW-132
func TestDuplicateLangItemGenericInterface(t *testing.T) {
	rep := checkSrc(`
@lang("collectable")
define MyColl[T] interface [
	push: fn(&self, item: own T),
]
bind main = fn(): {}
`)
	if !rep.HasErrors() || !strings.Contains(rep.Format(), `duplicate lang item @lang("collectable")`) {
		t.Fatalf("expected duplicate @lang(\"collectable\") error, got:\n%s", rep.Format())
	}
}

// LOW-145
func TestMissingImportedAssocFunc(t *testing.T) {
	rep := checkSrcInTempDir(t, map[string]string{
		"lowlight.toml": "[package]\nname = \"app\"\nversion = \"0.1.0\"\n",
		"main.ll": `
import "std/time"
bind main = fn(): {
	let d = time.Duration.seconds(9)
	let _ = d
}
`,
	}, "main.ll")
	if !rep.HasErrors() {
		t.Fatalf("expected error for missing associated function on imported type")
	}
	formatted := rep.Format()
	if strings.Contains(formatted, `undeclared identifier "time"`) {
		t.Fatalf("misleading diagnostic reported undeclared identifier \"time\":\n%s", formatted)
	}
	if !strings.Contains(formatted, "Duration") && !strings.Contains(formatted, "seconds") {
		t.Fatalf("expected diagnostic mentioning Duration / seconds, got:\n%s", formatted)
	}
}

// LOW-149
func TestOptionalSliceMeta(t *testing.T) {
	rep := checkSrc(`
bind main = fn(): {
	let xs?: ?[int] = [1, 2, 3]
	let n? = xs?.len
	let c? = xs?.cap
	let p? = xs?.data
	let arr?: ?[2: int] = [2: 10, 20]
	let al? = arr?.len
	let ap? = arr?.data
	assert(n? == 3 and (c? ?? 0) >= 3 and p? != none and al? == 2 and ap? != none, "ok")
}
`)
	if rep.HasErrors() {
		t.Fatalf("expected ?[T] / ?[N: T] optional metadata checks to pass, got:\n%s", rep.Format())
	}
}

// LOW-150
func TestOptionalMixedEqCheck(t *testing.T) {
	rep := checkSrc(`
define NoEq struct [x: int]
bind main = fn(): {
	let a?: ?NoEq = NoEq[x: 1]
	let b = NoEq[x: 1]
	let _ = a? == b
	let _ = b == a?
}
`)
	if !rep.HasErrors() || !strings.Contains(rep.Format(), "equality") {
		t.Fatalf("expected equality rejection for ?NoEq == NoEq / NoEq == ?NoEq, got:\n%s", rep.Format())
	}
}

// LOW-151
func TestTopLevelConstAnnotation(t *testing.T) {
	badRep := checkSrc(`
bind S: string = 1
bind main = fn(): {}
`)
	if !badRep.HasErrors() {
		t.Fatalf("expected type mismatch error for `bind S: string = 1`")
	}

	okRep := checkSrc(`
define Port int
bind P: Port = 8080
bind check_port = fn(p: Port) int: int(p)
bind main = fn(): {
	println("${check_port(P)}")
}
`)
	if okRep.HasErrors() {
		t.Fatalf("expected `bind P: Port = 8080` to preserve distinct type Port, got:\n%s", okRep.Format())
	}
}

// LOW-155
func TestQualifiedTopLevelConsume(t *testing.T) {
	rep := checkSrcInTempDir(t, map[string]string{
		"lowlight.toml": "[package]\nname = \"app\"\nversion = \"0.1.0\"\n",
		"sub/mod.ll": `
bind MY_STR: string = "hello"
bind my_fn = fn(x: int) int: x + 1
`,
		"main.ll": `
import "app/sub"
bind apply = fn(f: fn(int) int, x: int) int: f(x)
bind take_str = fn(s: own string): { println(s) }
bind main = fn(): {
	println("${apply(sub.my_fn, 41)}")
	take_str(sub.MY_STR.copy())
}
`,
	}, "main.ll")
	if rep.HasErrors() {
		t.Fatalf("expected qualified module symbols to work without struct-field move error, got:\n%s", rep.Format())
	}

	errRep := checkSrcInTempDir(t, map[string]string{
		"lowlight.toml": "[package]\nname = \"app\"\nversion = \"0.1.0\"\n",
		"sub/mod.ll":    "bind MY_STR: string = \"hello\"\n",
		"main.ll": `
import "app/sub"
bind take_str = fn(s: own string): { println(s) }
bind main = fn(): {
	take_str(own sub.MY_STR)
}
`,
	}, "main.ll")
	if !errRep.HasErrors() || strings.Contains(errRep.Format(), "struct") {
		t.Fatalf("expected top-level constant diagnostic (not struct field), got:\n%s", errRep.Format())
	}
}

// LOW-158
func TestRepeatArrayCoercion(t *testing.T) {
	rep := checkSrc(`
bind main = fn(): {
	let a: [3: ?int] = [3: 1]
	let b: [1: ?int] = [1: 2]
	assert(a[0] == 1 and b[0] == 2, "coerced")
}
`)
	if rep.HasErrors() {
		t.Fatalf("expected [3: ?int] = [3: 1] coercion to succeed, got:\n%s", rep.Format())
	}
}

// LOW-160
func TestSpeculativeImplementsNoSpuriousError(t *testing.T) {
	rep := checkSrc(`
define Mapper struct [base: int]
bind Mapper.apply[U] = fn(self, x: U) int: self.base
define HasApply interface [
	apply: fn(self, x: int) int,
]
bind main = fn(): {
	let m = Mapper[base: 5]
	println("${m.apply[int](1)}")
}
`)
	if rep.HasErrors() {
		t.Fatalf("expected no spurious generic method arity error, got:\n%s", rep.Format())
	}
}

// LOW-507
func TestOptionalLUB(t *testing.T) {
	rep := checkSrc(`
bind pick_if_none_first = fn(flag: bool) ?int: {
	let res? = if(flag): none else: 42
	res?
}
bind pick_match_none_first = fn(n: int) ?string: {
	let res? = match(n):
		when 0: none
		default: "ok".copy()
	res?
}
bind pick_mixed = fn(flag: bool, x?: ?int) ?int: {
	let res? = if(flag): x? else: 99
	res?
}
bind main = fn(): {
	assert(pick_if_none_first(true) == none, "if none")
	assert(pick_if_none_first(false) == 42, "if value")
	assert(pick_match_none_first(0) == none, "match none")
	assert(pick_match_none_first(1) == "ok", "match value")
	assert(pick_mixed(false, none) == 99, "mixed")
}
`)
	if rep.HasErrors() {
		t.Fatalf("expected ?T LUB branch inference to succeed, got:\n%s", rep.Format())
	}

	noneOnly := checkSrc(`
bind main = fn(): {
	let x? = if(true): none else: none
	let _ = x?
}
`)
	if !noneOnly.HasErrors() || !strings.Contains(noneOnly.Format(), "bare `none`") {
		t.Fatalf("expected bare none error when both branches are none without context, got:\n%s", noneOnly.Format())
	}
}

// LOW-508
func TestConsumePlainInterface(t *testing.T) {
	rep := checkSrc(`
define Greeter interface [
	greet: fn(self) string,
]
define Tag struct [code: int]
bind Tag.greet = fn(self) string: "tag:${self.code}"
bind take_greeter = fn(g: own Greeter): {
	println(g.greet())
}
bind main = fn(): {
	let t = Tag[code: 7]
	let g1: Greeter = t
	take_greeter(t)
	println("${g1.greet()} ${t.code}")
}
`)
	if rep.HasErrors() {
		t.Fatalf("expected plain struct coercion to interface without move error, got:\n%s", rep.Format())
	}
}

// LOW-514
func TestResultChainOptionalPayload(t *testing.T) {
	rep := checkSrc(`
define OptRes result [
	value: ?int,
	Err: string,
]
bind get_opt = fn(flag: bool) OptRes:
	if(flag): OptRes.value(42) else: OptRes.Err("bad")
bind main = fn(): {
	let v? = get_opt(true): default Err(e): none
	assert(v? == 42, "chain yields ?int")
}
`)
	if rep.HasErrors() {
		t.Fatalf("expected result chain on ?T payload to pass, got:\n%s", rep.Format())
	}
}

// LOW-515
func TestResultChainTailInfer(t *testing.T) {
	rep := checkSrc(`
define IntRes result [
	value: int,
	Err: string,
]
bind make_res = fn(ok: bool) IntRes:
	if(ok): IntRes.value(10) else: IntRes.Err("nope")
bind inferred_tail = fn(ok: bool): {
	let r! = make_res(ok)
	r!: default Err(_): -1
}
bind main = fn(): {
	let x: int = inferred_tail(true)
	assert(x == 10, "tail inferred as int")
}
`)
	if rep.HasErrors() {
		t.Fatalf("expected tail result chain in inferred-return function to infer int, got:\n%s", rep.Format())
	}
}

// LOW-503
func TestExternFnAsValue(t *testing.T) {
	badCases := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "inferred_let_outside_unsafe",
			src: `
extern my_c_fn: fn(x: i32) i32
bind main = fn(): {
	let f = my_c_fn
	let _ = f
}
`,
			want: "outside `unsafe`",
		},
		{
			name: "annotated_safe_fn_outside_unsafe",
			src: `
extern my_c_fn: fn(x: i32) i32
bind main = fn(): {
	let f: fn(i32) i32 = my_c_fn
	let _ = f
}
`,
			want: "type mismatch",
		},
		{
			name: "annotated_safe_fn_inside_unsafe",
			src: `
extern my_c_fn: fn(x: i32) i32
bind main = fn(): {
	let f: fn(i32) i32 = unsafe my_c_fn
	let _ = f
}
`,
			want: "type mismatch",
		},
		{
			name: "annotated_closure_inside_unsafe",
			src: `
extern my_c_fn: fn(x: i32) i32
bind main = fn(): {
	let f: cl(i32) i32 = unsafe my_c_fn
	let _ = f
}
`,
			want: "type mismatch",
		},
		{
			name: "call_extern_fn_value_outside_unsafe",
			src: `
extern my_c_fn: fn(x: i32) i32
bind main = fn(): {
	let f = unsafe my_c_fn
	let _ = f(i32(1))
}
`,
			want: "requires `unsafe`",
		},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			rep := checkSrc(tc.src)
			if !rep.HasErrors() {
				t.Fatalf("%s: expected error containing %q, got none", tc.name, tc.want)
			}
			if !strings.Contains(rep.Format(), tc.want) {
				t.Fatalf("%s: expected error containing %q, got:\n%s", tc.name, tc.want, rep.Format())
			}
		})
	}

	// Module-qualified extern value outside unsafe
	modRep := checkSrcInTempDir(t, map[string]string{
		"lowlight.toml": "[package]\nname = \"app\"\nversion = \"0.1.0\"\n",
		"ffi/ffi.ll":    "extern my_c_fn: fn(x: i32) i32\n",
		"main.ll": `
import "app/ffi"
bind main = fn(): {
	let f = ffi.my_c_fn
	let _ = f
}
`,
	}, "main.ll")
	if !modRep.HasErrors() || !strings.Contains(modRep.Format(), "outside `unsafe`") {
		t.Fatalf("expected module-qualified extern value outside unsafe to fail, got:\n%s", modRep.Format())
	}

	// Valid unsafe usage: explicit `extern fn` type taken and called inside `unsafe`
	okRep := checkSrc(`
extern my_c_fn: fn(x: i32) i32
bind main = fn(): {
	let f: extern fn(i32) i32 = unsafe my_c_fn
	let _ = unsafe f(i32(1))
}
`)
	if okRep.HasErrors() {
		t.Fatalf("expected valid unsafe extern fn value usage to pass, got:\n%s", okRep.Format())
	}
}

// LOW-504
func TestTestOnlyExternGuard(t *testing.T) {
	badDirect := checkSrc(`
@test_only
extern test_hook: fn(x: i32) i32
bind main = fn(): {
	let _ = unsafe test_hook(i32(1))
}
`)
	if !badDirect.HasErrors() || !strings.Contains(badDirect.Format(), "@test_only") {
		t.Fatalf("expected @test_only extern call in non-test main to fail, got:\n%s", badDirect.Format())
	}

	badMod := checkSrcInTempDir(t, map[string]string{
		"lowlight.toml": "[package]\nname = \"app\"\nversion = \"0.1.0\"\n",
		"ffi/ffi.ll":    "@test_only\nextern mod_hook: fn(x: i32) i32\n",
		"main.ll": `
import "app/ffi"
bind main = fn(): {
	let _ = unsafe ffi.mod_hook(i32(1))
}
`,
	}, "main.ll")
	if !badMod.HasErrors() || !strings.Contains(badMod.Format(), "@test_only") {
		t.Fatalf("expected module-qualified @test_only extern call in non-test main to fail, got:\n%s", badMod.Format())
	}

	okRep := checkSrc(`
@test_only
extern test_hook: fn(x: i32) i32
@test("can call test_only extern inside test")
bind test_it = fn(): {
	let _ = unsafe test_hook(i32(1))
}
`)
	if okRep.HasErrors() {
		t.Fatalf("expected @test_only extern call inside @test to pass, got:\n%s", okRep.Format())
	}
}

// LOW-505
func TestExternFnLiteralCSig(t *testing.T) {
	badCases := []struct {
		name string
		src  string
	}{
		{
			name: "top_level_inferred_string",
			src: `
bind cb = extern fn(x: i32): "not_c_abi"
bind main = fn(): {}
`,
		},
		{
			name: "top_level_inferred_list",
			src: `
bind cb = extern fn(x: i32): [1, 2, 3]
bind main = fn(): {}
`,
		},
		{
			name: "top_level_inferred_optional",
			src: `
bind cb = extern fn(x: i32): { let v?: ?i32 = i32(1); v? }
bind main = fn(): {}
`,
		},
		{
			name: "inline_inferred_string",
			src: `
bind main = fn(): {
	let cb = extern fn(x: i32): "not_c_abi"
	let _ = cb
}
`,
		},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			rep := checkSrc(tc.src)
			if !rep.HasErrors() || !strings.Contains(rep.Format(), "can't return") {
				t.Fatalf("%s: expected C ABI return error, got:\n%s", tc.name, rep.Format())
			}
		})
	}

	okRep := checkSrc(`
bind cb_add = extern fn(x: i32): x + i32(1)
bind cb_void = extern fn(x: i32): {}
bind main = fn(): {
	let cb_local = extern fn(x: i32): x * i32(2)
	let _ = cb_local
}
`)
	if okRep.HasErrors() {
		t.Fatalf("expected valid inferred C-ABI extern fn literals to pass, got:\n%s", okRep.Format())
	}
}

// LOW-119
func TestOperatorMethodParamMode(t *testing.T) {
	badCases := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "add_own_rhs",
			src: `
define Box struct [v: int]
bind Box.add = fn(self, other: own Box) Box: Box[v: self.v + other.v]
bind main = fn(): {
	let a = Box[v: 1]
	let b = Box[v: 2]
	let c = a + b
	let _ = c
}
`,
			want: "not defined on",
		},
		{
			name: "add_mut_rhs",
			src: `
define Box struct [v: int]
bind Box.add = fn(self, other: &Box) Box: Box[v: self.v + other.v]
bind main = fn(): {
	let a = Box[v: 1]
	let b = Box[v: 2]
	let c = a + b
	let _ = c
}
`,
			want: "not defined on",
		},
		{
			name: "add_assign_own_rhs",
			src: `
define Box struct [v: int]
bind Box.add_assign = fn(&self, other: own Box): { self.v += other.v }
bind main = fn(): {
	let a = Box[v: 1]
	let b = Box[v: 2]
	a += b
}
`,
			want: "not defined on",
		},
		{
			name: "add_assign_mut_rhs",
			src: `
define Box struct [v: int]
bind Box.add_assign = fn(&self, other: &Box): { self.v += other.v }
bind main = fn(): {
	let a = Box[v: 1]
	let b = Box[v: 2]
	a += b
}
`,
			want: "not defined on",
		},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			rep := checkSrc(tc.src)
			if !rep.HasErrors() || !strings.Contains(rep.Format(), tc.want) {
				t.Fatalf("%s: expected error containing %q, got:\n%s", tc.name, tc.want, rep.Format())
			}
		})
	}

	okRep := checkSrc(`
define Box struct [v: int]
bind Box.add = fn(self, other: Box) Box: Box[v: self.v + other.v]
bind Box.add_assign = fn(&self, other: Box): { self.v += other.v }
bind main = fn(): {
	let a = Box[v: 1]
	let b = Box[v: 2]
	let c = a + b
	c += a
}
`)
	if okRep.HasErrors() {
		t.Fatalf("expected read-only RHS add/add_assign to pass, got:\n%s", okRep.Format())
	}
}

// LOW-118
func TestArenaDepthAddable(t *testing.T) {
	badReturn := checkSrc(`
define Node struct [v: int]
define AnyBox interface []
define RefBox struct [r: ref[Node]]
define Bag struct [items: [AnyBox]]
bind Bag.add = fn(self, other: Bag) Bag: Bag[items: []]
bind leak_via_add = fn(outer_r: ref[Node]) Bag: {
	let b1 = Bag[items: [AnyBox(RefBox[r: outer_r])]]
	let inner = Arena.new()
	let b2 = Bag[items: [AnyBox(RefBox[r: inner.alloc(Node[v: 1])])]]
	b1 + b2
}
bind main = fn(): {}
`)
	if !badReturn.HasErrors() || !strings.Contains(badReturn.Format(), "cannot escape") {
		t.Fatalf("expected inner-arena Bag + outer_r return to fail escape check, got:\n%s", badReturn.Format())
	}

	badBlock := checkSrc(`
define Node struct [v: int]
define AnyBox interface []
define RefBox struct [r: ref[Node]]
define Bag struct [items: [AnyBox]]
bind Bag.add = fn(self, other: Bag) Bag: Bag[items: []]
bind main = fn(): {
	let a1 = Arena.new()
	let b1 = Bag[items: [AnyBox(RefBox[r: a1.alloc(Node[v: 1])])]]
	let escaped = {
		let a2 = Arena.new()
		let b2 = Bag[items: [AnyBox(RefBox[r: a2.alloc(Node[v: 2])])]]
		b1 + b2
	}
	let _ = escaped
}
`)
	if !badBlock.HasErrors() || !strings.Contains(badBlock.Format(), "cannot escape") {
		t.Fatalf("expected inner-arena Bag + Bag escaping block to fail escape check, got:\n%s", badBlock.Format())
	}

	badPlusEq := checkSrc(`
define Node struct [v: int]
define AnyBox interface []
define RefBox struct [r: ref[Node]]
define Bag struct [items: [AnyBox]]
bind Bag.add_assign = fn(&self, other: Bag): {}
bind main = fn(): {
	let a1 = Arena.new()
	let outer_bag = Bag[items: [AnyBox(RefBox[r: a1.alloc(Node[v: 1])])]]
	{
		let a2 = Arena.new()
		let inner_bag = Bag[items: [AnyBox(RefBox[r: a2.alloc(Node[v: 2])])]]
		outer_bag += inner_bag
	}
	let _ = outer_bag
}
`)
	if !badPlusEq.HasErrors() || !strings.Contains(badPlusEq.Format(), "cannot escape") {
		t.Fatalf("expected outer_bag += inner_bag to fail escape check, got:\n%s", badPlusEq.Format())
	}

	okRep := checkSrc(`
define Node struct [v: int]
define AnyBox interface []
define RefBox struct [r: ref[Node]]
define Bag struct [items: [AnyBox]]
bind Bag.add = fn(self, other: Bag) Bag: Bag[items: []]
bind main = fn(): {
	let a = Arena.new()
	let b1 = Bag[items: [AnyBox(RefBox[r: a.alloc(Node[v: 1])])]]
	let b2 = Bag[items: [AnyBox(RefBox[r: a.alloc(Node[v: 2])])]]
	let b3 = b1 + b2
	let _ = b3
}
`)
	if okRep.HasErrors() {
		t.Fatalf("expected same-arena Bag + Bag to pass, got:\n%s", okRep.Format())
	}
}

// LOW-120
func TestOwnedSliceNonCopyable(t *testing.T) {
	badCases := []struct {
		name string
		src  string
	}{
		{
			name: "let_bind_list_slice",
			src: `
define NonCopy struct [s: string]
bind main = fn(): {
	let xs = [NonCopy[s: "a".copy()], NonCopy[s: "b".copy()]]
	let sub = xs[0..1]
	let _ = sub
}
`,
		},
		{
			name: "return_list_slice",
			src: `
define NonCopy struct [s: string]
bind make_sub = fn() [NonCopy]: {
	let xs = [NonCopy[s: "a".copy()]]
	xs[0..1]
}
bind main = fn(): {}
`,
		},
		{
			name: "own_param_array_slice",
			src: `
define NonCopy struct [s: string]
bind take_list = fn(xs: own [NonCopy]): {}
bind main = fn(): {
	let arr: [2: NonCopy] = [NonCopy[s: "a".copy()], NonCopy[s: "b".copy()]]
	take_list(arr[0..1])
}
`,
		},
		{
			name: "optional_wrap_slice",
			src: `
define NonCopy struct [s: string]
bind main = fn(): {
	let xs = [NonCopy[s: "a".copy()]]
	let o?: ?[NonCopy] = xs[0..1]
	let _ = o?
}
`,
		},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			rep := checkSrc(tc.src)
			if !rep.HasErrors() || !strings.Contains(rep.Format(), "does not implement `Copyable`") {
				t.Fatalf("%s: expected non-copyable slice error, got:\n%s", tc.name, rep.Format())
			}
		})
	}

	okRep := checkSrc(`
define NonCopy struct [s: string]
bind read_all = fn(xs: [NonCopy]) int: xs.len()
bind main = fn(): {
	let xs = [NonCopy[s: "a".copy()], NonCopy[s: "b".copy()]]
	let _ = read_all(xs[0..1])
	for(x in xs[0..1]): {
		let _ = x.s.len()
	}
	let n = xs[0..1].len()
	let first_len = xs[0..1][0].s.len()
	xs[0..1]
	let _ = n + first_len
}
`)
	if okRep.HasErrors() {
		t.Fatalf("expected borrowed views of non-copyable slice to pass, got:\n%s", okRep.Format())
	}
}

// LOW-111
func TestBorrowedResourceListIndex(t *testing.T) {
	badCases := []struct {
		name string
		src  string
	}{
		{
			name: "let_from_read_param_string_list",
			src: `
bind f = fn(xs: [string]) int: {
	let r = xs[0]
	r.len()
}
bind main = fn(): {}
`,
		},
		{
			name: "let_from_local_resource_list",
			src: `
define Res struct [name: string]
bind main = fn(): {
	let xs = [Res[name: "a".copy()]]
	let r = xs[0]
	let _ = r
}
`,
		},
		{
			name: "return_from_borrowed_list",
			src: `
bind first = fn(xs: [string]) string: xs[0]
bind main = fn(): {}
`,
		},
		{
			name: "let_from_array",
			src: `
bind f = fn(arr: [2: string]) int: {
	let r = arr[0]
	r.len()
}
bind main = fn(): {}
`,
		},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			rep := checkSrc(tc.src)
			if !rep.HasErrors() || !strings.Contains(rep.Format(), ".copy()") {
				t.Fatalf("%s: expected error with .copy() hint, got:\n%s", tc.name, rep.Format())
			}
		})
	}

	okRep := checkSrc(`
bind f = fn(xs: [string], ints: [int]) int: {
	let r = xs[0].copy()
	let n = ints[0]
	r.len() + xs[0].len() + n
}
bind main = fn(): {
	let m = #["k": "v"]
	let v = m["k"]
	let _ = v
}
`)
	if okRep.HasErrors() {
		t.Fatalf("expected .copy(), plain indexing, and map indexing to pass, got:\n%s", okRep.Format())
	}
}

// LOW-502
func TestCompoundAssignBorrowExclusivity(t *testing.T) {
	badCases := []struct {
		name string
		src  string
	}{
		{
			name: "string_self_plus_eq",
			src: `
bind main = fn(): {
	let s = "hi".copy()
	s += s
}
`,
		},
		{
			name: "add_assign_self",
			src: `
define Bag struct [xs: [int]]
bind Bag.add_assign = fn(&self, other: Bag): {
	for(x in other.xs): self.xs.push(x)
}
bind main = fn(): {
	let b = Bag[xs: [1, 2]]
	b += b
}
`,
		},
		{
			name: "addable_self_plus_eq",
			src: `
define Bag struct [xs: [int]]
bind Bag.add = fn(self, other: Bag) Bag: Bag[xs: [1]]
bind main = fn(): {
	let b = Bag[xs: [1, 2]]
	b += b
}
`,
		},
		{
			name: "plus_eq_consume_rhs",
			src: `
bind consume_s = fn(s: own string) string: s
bind main = fn(): {
	let s = "hi".copy()
	s += consume_s(own s)
}
`,
		},
		{
			name: "plus_eq_mutate_rhs",
			src: `
define Bag struct [xs: [int]]
bind Bag.add_assign = fn(&self, other: Bag): {}
bind mutate_b = fn(b: &Bag) Bag: Bag[xs: []]
bind main = fn(): {
	let b = Bag[xs: [1]]
	b += mutate_b(&b)
}
`,
		},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			rep := checkSrc(tc.src)
			if !rep.HasErrors() {
				t.Fatalf("%s: expected compound assign borrow exclusivity error, got none", tc.name)
			}
		})
	}

	okRep := checkSrc(`
@derive(Copyable)
define PlainVec struct [x: int]
bind PlainVec.add = fn(self, other: PlainVec) PlainVec: PlainVec[x: self.x + other.x]
bind main = fn(): {
	let s = "hi".copy()
	s += s.copy()
	let n = 5
	n += n
	let v = PlainVec[x: 3]
	v += v
}
`)
	if okRep.HasErrors() {
		t.Fatalf("expected .copy() and plain += self to pass, got:\n%s", okRep.Format())
	}
}

// LOW-112
func TestRefPlaceMutability(t *testing.T) {
	badCases := []struct {
		name string
		src  string
	}{
		{
			name: "bind_ref_field_assign",
			src: `
define Node struct [v: int]
bind main = fn(): {
	let a = Arena.new()
	bind r = a.alloc(Node[v: 1])
	r.v = 2
}
`,
		},
		{
			name: "readonly_param_ref_field_assign",
			src: `
define Node struct [v: int]
bind mutate = fn(r: ref[Node]): { r.v = 2 }
bind main = fn(): {}
`,
		},
		{
			name: "readonly_param_ref_subfield_mut_method",
			src: `
define Node struct [edges: [int]]
bind push_edge = fn(r: ref[Node]): { r.edges.push(1) }
bind main = fn(): {}
`,
		},
		{
			name: "readonly_param_ref_direct_mut_method",
			src: `
define Counter struct [n: int]
bind Counter.inc = fn(&self): { self.n += 1 }
bind bump = fn(c: ref[Counter]): { c.inc() }
bind main = fn(): {}
`,
		},
		{
			name: "closure_captured_ref_field_assign",
			src: `
define Node struct [v: int]
bind main = fn(): {
	let a = Arena.new()
	let r = a.alloc(Node[v: 1])
	let c = cl(): { r.v = 2 }
	c()
}
`,
		},
		{
			name: "mutate_actively_borrowed_ref",
			src: `
define Node struct [edges: [int]]
bind main = fn(): {
	let a = Arena.new()
	let r = a.alloc(Node[edges: [1, 2]])
	for(_ in r.edges): {
		r.edges.push(3)
	}
}
`,
		},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			rep := checkSrc(tc.src)
			if !rep.HasErrors() {
				t.Fatalf("%s: expected error mutating through immutable/borrowed ref[T], got none", tc.name)
			}
		})
	}

	okRep := checkSrc(`
define Node struct [v: int, edges: [int]]
bind Node.inc = fn(&self): { self.v += 1 }
bind mutate_ref = fn(r: &ref[Node]): {
	r.v = 2
	r.edges.push(3)
	r.inc()
}
bind main = fn(): {
	let a = Arena.new()
	let r = a.alloc(Node[v: 1, edges: []])
	r.v = 5
	r.edges.push(7)
	r.inc()
	mutate_ref(&r)
}
`)
	if okRep.HasErrors() {
		t.Fatalf("expected mutable `let r = a.alloc(...)` and `r: &ref[T]` to pass, got:\n%s", okRep.Format())
	}
}

// LOW-113
func TestArenaRecvEscape(t *testing.T) {
	badCases := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "alloc_inner_ref_into_outer_arena",
			src: `
define Node struct [v: int]
define Holder struct [r: ref[Node]]
bind main = fn(): {
	let outer = Arena.new()
	{
		let inner = Arena.new()
		let r = inner.alloc(Node[v: 1])
		let _ = outer.alloc(Holder[r: r])
	}
}
`,
			want: "cannot escape",
		},
		{
			name: "alloc_local_ref_into_borrowed_arena_param",
			src: `
define Node struct [v: int]
define Holder struct [r: ref[Node]]
bind leak = fn(outer_a: &Arena): {
	let local = Arena.new()
	let r = local.alloc(Node[v: 1])
	let _ = outer_a.alloc(Holder[r: r])
}
bind main = fn(): {}
`,
			want: "cannot escape",
		},
		{
			name: "helper_mut_arena_arg_with_inner_ref",
			src: `
define Node struct [v: int]
bind store_node = fn(a: &Arena, r: ref[Node]): {}
bind main = fn(): {
	let outer = Arena.new()
	{
		let inner = Arena.new()
		let r = inner.alloc(Node[v: 1])
		store_node(&outer, r)
	}
}
`,
			want: "cannot escape",
		},
		{
			name: "same_depth_arena_reset_after_storing_ref_in_sibling_arena",
			src: `
define Node struct [v: int]
define Holder struct [r: ref[Node]]
bind main = fn(): {
	let a1 = Arena.new()
	let a2 = Arena.new()
	{
		let r2 = a2.alloc(Node[v: 1])
		let _ = a1.alloc(Holder[r: r2])
	}
	a2.reset()
}
`,
			want: "cannot call `.reset()`",
		},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			rep := checkSrc(tc.src)
			if !rep.HasErrors() || !strings.Contains(rep.Format(), tc.want) {
				t.Fatalf("%s: expected error containing %q, got:\n%s", tc.name, tc.want, rep.Format())
			}
		})
	}

	okRep := checkSrc(`
define Node struct [v: int]
define Holder struct [r: ref[Node]]
bind main = fn(): {
	let outer = Arena.new()
	{
		let outer_r = outer.alloc(Node[v: 1])
		let inner = Arena.new()
		let _ = inner.alloc(Holder[r: outer_r])
	}
	outer.reset()
	{
		let r_same = outer.alloc(Node[v: 2])
		let _ = outer.alloc(Holder[r: r_same])
	}
	outer.reset()
}
`)
	if okRep.HasErrors() {
		t.Fatalf("expected outer-ref-in-inner-arena and same-arena alloc + scoped reset to pass, got:\n%s", okRep.Format())
	}
}

// LOW-116
func TestBuiltinMethodArenaEscape(t *testing.T) {
	badCases := []struct {
		name string
		src  string
	}{
		{
			name: "push_inner_ref_to_outer_list",
			src: `
define Node struct [v: int]
bind main = fn(): {
	let outer: [ref[Node]] = []
	{
		let inner = Arena.new()
		let r = inner.alloc(Node[v: 1])
		outer.push(r)
	}
}
`,
		},
		{
			name: "push_inner_ref_through_outer_arena_ref_list",
			src: `
define Node struct [v: int]
bind main = fn(): {
	let a_out = Arena.new()
	let seed: [ref[Node]] = []
	let outer_ref = a_out.alloc(own seed)
	{
		let a_in = Arena.new()
		let r = a_in.alloc(Node[v: 1])
		outer_ref.push(r)
	}
}
`,
		},
		{
			name: "alias_to_outer_ref_in_inner_scope_push_method",
			src: `
define Node struct [v: int]
define Box struct [items: [ref[Node]]]
bind main = fn(): {
	let a_out = Arena.new()
	let outer_box = a_out.alloc(Box[items: []])
	{
		let alias = outer_box
		let a_in = Arena.new()
		let r = a_in.alloc(Node[v: 1])
		alias.items.push(r)
	}
}
`,
		},
		{
			name: "alias_to_outer_ref_in_inner_scope_mut_helper",
			src: `
define Node struct [v: int]
define Box struct [items: [ref[Node]]]
bind add_item = fn(xs: &[ref[Node]], r: ref[Node]): { xs.push(r) }
bind main = fn(): {
	let a_out = Arena.new()
	let outer_box = a_out.alloc(Box[items: []])
	{
		let alias = outer_box
		let a_in = Arena.new()
		let r = a_in.alloc(Node[v: 1])
		add_item(&alias.items, r)
	}
}
`,
		},
		{
			name: "interface_mutating_method_outer_container",
			src: `
define Node struct [v: int]
define Sink interface [
	add: fn(&self, r: ref[Node]),
]
define ListSink struct [items: [ref[Node]]]
bind ListSink.add = fn(&self, r: ref[Node]): { self.items.push(r) }
bind main = fn(): {
	let outer_ifc: Sink = ListSink[items: []]
	{
		let inner = Arena.new()
		let r = inner.alloc(Node[v: 1])
		outer_ifc.add(r)
	}
}
`,
		},
		{
			name: "insert_inner_ref_to_outer_list",
			src: `
define Node struct [v: int]
bind main = fn(): {
	let outer: [ref[Node]] = []
	{
		let inner = Arena.new()
		let r = inner.alloc(Node[v: 1])
		outer.insert(0, r)
	}
}
`,
		},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			rep := checkSrc(tc.src)
			if !rep.HasErrors() || !strings.Contains(rep.Format(), "cannot escape") {
				t.Fatalf("%s: expected arena escape error, got:\n%s", tc.name, rep.Format())
			}
		})
	}
}

// LOW-115
func TestSignatureArgAliasMove(t *testing.T) {
	badCases := []struct {
		name string
		src  string
	}{
		{
			name: "readonly_method_recv_consume_own_arg",
			src: `
define Box struct [s: string]
bind Box.show = fn(self, other: Box): {}
bind consume = fn(b: own Box) Box: b
bind main = fn(): {
	let b = Box[s: "x".copy()]
	b.show(consume(own b))
}
`,
		},
		{
			name: "mut_method_recv_consume_own_arg",
			src: `
define Box struct [s: string]
bind Box.show = fn(&self, other: Box): {}
bind consume = fn(b: own Box) Box: b
bind main = fn(): {
	let b = Box[s: "x".copy()]
	b.show(consume(own b))
}
`,
		},
		{
			name: "foo_mut_ref_then_consume_own",
			src: `
define Box struct [s: string]
bind foo = fn(a: &Box, b: Box): {}
bind consume = fn(b: own Box) Box: b
bind main = fn(): {
	let b = Box[s: "x".copy()]
	foo(&b, consume(own b))
}
`,
		},
		{
			name: "foo_read_then_consume_own",
			src: `
define Box struct [s: string]
bind foo = fn(a: Box, b: Box): {}
bind consume = fn(b: own Box) Box: b
bind main = fn(): {
	let b = Box[s: "x".copy()]
	foo(b, consume(own b))
}
`,
		},
		{
			name: "xs_push_xs_remove",
			src: `
bind main = fn(): {
	let xs = ["a".copy(), "b".copy()]
	xs.push(xs.remove(0) ?? "".copy())
}
`,
		},
		{
			name: "foo_mut_ref_then_block_move",
			src: `
define Box struct [s: string]
bind foo = fn(a: &Box, n: int): {}
bind consume = fn(b: own Box): {}
bind main = fn(): {
	let b = Box[s: "x".copy()]
	foo(&b, { consume(own b); 1 })
}
`,
		},
		{
			name: "readonly_method_recv_mut_arg",
			src: `
define Box struct [s: string]
bind Box.show = fn(self, n: int): {}
bind mutate = fn(b: &Box) int: 1
bind main = fn(): {
	let b = Box[s: "x".copy()]
	b.show(mutate(&b))
}
`,
		},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			rep := checkSrc(tc.src)
			if !rep.HasErrors() {
				t.Fatalf("%s: expected borrow/move aliasing error, got none", tc.name)
			}
		})
	}

	okRep := checkSrc(`
define Box struct [s: string]
bind Box.show = fn(self, other: Box): {}
bind foo = fn(a: Box, b: Box): {}
bind main = fn(): {
	let ints = [1, 2, 3]
	ints.push(ints.len())
	ints.push(ints[0])
	let xs = ["a".copy(), "b".copy()]
	xs.push(xs[0].copy())
	let b = Box[s: "x".copy()]
	b.show(b)
	foo(b, b)
}
`)
	if okRep.HasErrors() {
		t.Fatalf("expected valid aliasing reads / plain copies to pass, got:\n%s", okRep.Format())
	}
}

// LOW-114
func TestNestedClosureArenaBorrow(t *testing.T) {
	badCases := []struct {
		name string
		src  string
	}{
		{
			name: "nested_closure_capturing_fn_mut_arena",
			src: `
bind outer = fn(a: &Arena) int: {
	let c1 = cl() int: {
		let c2 = cl() int: a.bytes_used()
		c2()
	}
	c1()
}
bind main = fn(): {}
`,
		},
		{
			name: "nested_closure_capturing_enclosing_closure_mut_arena",
			src: `
bind main = fn(): {
	let c1 = cl(a: &Arena) int: {
		let c2 = cl() int: a.bytes_used()
		c2()
	}
	let _ = c1
}
`,
		},
		{
			name: "nested_closure_capturing_actively_borrowed_arena",
			src: `
bind use_both = fn(a: &Arena, f: cl() int) int: f()
bind main = fn(): {
	let a = Arena.new()
	let _ = use_both(&a, cl() int: {
		let c2 = cl() int: a.bytes_used()
		c2()
	})
}
`,
		},
		{
			name: "nested_closure_capturing_pinned_arena",
			src: `
bind main = fn(): {
	let a = Arena.new()
	let r = a.alloc(1)
	let c1 = cl() int: {
		let c2 = cl() int: a.bytes_used()
		c2()
	}
	let _ = c1
	let _ = r
}
`,
		},
		{
			name: "nested_closure_moving_outer_arena_from_enclosing_closure",
			src: `
bind main = fn(): {
	let a = Arena.new()
	let c1 = cl() int: {
		let c2 = cl() int: a.bytes_used()
		c2()
	}
	let _ = c1
}
`,
		},
		{
			name: "non_capturing_fn_inside_mut_arena_fn_returning_ref",
			src: `
define Node struct [v: int]
bind bad = fn(a: &Arena, n: ref[Node]) fn() ref[Node]:
	fn() ref[Node]: {
		let local = Arena.new()
		local.alloc(Node[v: 1])
	}
bind main = fn(): {}
`,
		},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			rep := checkSrc(tc.src)
			if !rep.HasErrors() {
				t.Fatalf("%s: expected nested closure arena/borrow error, got none", tc.name)
			}
		})
	}
}

func TestInstantiateStruct(t *testing.T) {
	src := `
define Inner[T] struct [
	val: T,
]
define Outer[T] struct [
	items: [Inner[T]],
	pair: Inner[[T]],
]
bind make_outer[T] = fn(x: own T) Outer[T]:
	Outer[T][items: [Inner[T][val: x]], pair: Inner[[T]][val: []]]
bind main = fn(): {
	let o = make_outer[int](42)
	let _ = o.items.len()
}
`
	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan string, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rep := checkSrc(src)
			if rep.HasErrors() {
				errs <- rep.Format()
			}
		}()
	}
	wg.Wait()
	close(errs)
	for msg := range errs {
		t.Fatalf("unexpected sema error in concurrent instantiateStruct: %s", msg)
	}
}

func TestMutRefInvariance(t *testing.T) {
	badCases := []struct {
		name string
		src  string
	}{
		{
			name: "mut_int_to_mut_opt_int",
			src: `
bind set_none = fn(p: &?int): { p = none }
bind main = fn(): {
	let x = 5
	set_none(&x)
}
`,
		},
		{
			name: "mut_list_concrete_to_mut_list_interface",
			src: `
define Show interface [show: fn(self) int]
define Box struct [v: int]
bind Box.show = fn(self) int: self.v
bind push_other = fn(xs: &[Show]): { let _ = xs.len() }
bind main = fn(): {
	let xs: [Box] = [Box[v: 1]]
	push_other(&xs)
}
`,
		},
		{
			name: "mut_fn_to_mut_cl",
			src: `
bind zero = fn() int: 0
bind swap = fn(f: &cl() int): {
	let _ = f()
}
bind main = fn(): {
	let g = zero
	swap(&g)
}
`,
		},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			rep := checkSrc(tc.src)
			if !rep.HasErrors() {
				t.Fatalf("%s: expected mutable borrow invariance error, got none", tc.name)
			}
		})
	}

	goodSrc := `
define Show interface [show: fn(self) int]
define Box struct [v: int]
bind Box.show = fn(self) int: self.v
bind poke = fn(s: &Show): { let _ = s.show() }
bind inc = fn(x: &int): { x += 1 }
bind main = fn(): {
	let v = 1
	inc(&v)
	let b = Box[v: 1]
	poke(&b)
}
`
	if rep := checkSrc(goodSrc); rep.HasErrors() {
		t.Fatalf("expected exact &int -> &int and &Concrete -> &Interface to succeed, got:\n%s", rep.Format())
	}
}

func TestCheckIfExprMoves(t *testing.T) {
	badCases := []struct {
		name string
		src  string
	}{
		{
			name: "else_tail_move_marks_var_moved",
			src: `
bind check = fn(c: bool): {
	let a = "hello".copy()
	let b = "world".copy()
	let x = if(c): a else: b
	let _ = x
	let _ = b.len()
}
bind main = fn(): {}
`,
		},
		{
			name: "if_unwind_move_rejects_after_use",
			src: `
bind take = fn(s: own string): {}
bind check = fn(c: bool): {
	let s = "hello".copy()
	let _ = if(c): {
		take(own s)
		if <- 1
	}
	let _ = s.len()
}
bind main = fn(): {}
`,
		},
		{
			name: "mut_unwrap_as_variant_on_readonly_ref",
			src: `
define E enum [A: int, B]
bind bad = fn(r: ref[E]): {
	comptime for(vr in comp.variants_of[E]()): {
		comptime if(vr.name == "A"): {
			if(&r.as_variant(vr) as v): {
				v += 1
			}
		}
	}
}
bind main = fn(): {}
`,
		},
		{
			name: "mut_unwrap_already_borrowed_opt",
			src: `
bind use_two = fn(a: string, b: &int): {}
bind main = fn(): {
	let o?: ?string = "hi".copy()
	if(o?): {
		if(&o?): {
			let _ = o.len()
		}
	}
}
`,
		},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			rep := checkSrc(tc.src)
			if !rep.HasErrors() {
				t.Fatalf("%s: expected error, got none", tc.name)
			}
		})
	}

	goodCases := []struct {
		name string
		src  string
	}{
		{
			name: "diverging_cond",
			src: `
bind f = fn() int: {
	let x = if({ func <- 0 }): 1 else: 2
	x
}
bind main = fn(): {}
`,
		},
		{
			name: "then_moves_b_else_returns_b",
			src: `
bind take = fn(s: own string): {}
bind check = fn(c: bool): {
	let a = "a".copy()
	let b = "b".copy()
	let x = if(c): {
		take(own b)
		a
	} else: b
	let _ = x
}
bind main = fn(): {}
`,
		},
	}

	for _, tc := range goodCases {
		t.Run(tc.name, func(t *testing.T) {
			rep := checkSrc(tc.src)
			if rep.HasErrors() {
				t.Fatalf("%s: unexpected errors:\n%s", tc.name, rep.Format())
			}
		})
	}
}

func TestCheckForExprMoves(t *testing.T) {
	badCases := []struct {
		name string
		src  string
	}{
		{
			name: "collecting_loop_moves_outer_var",
			src: `
bind main = fn(): {
	let s = "hello".copy()
	let xs = for(i in 0..3): s
	let _ = xs.len()
}
`,
		},
		{
			name: "move_before_for_break_rejects_after_use",
			src: `
bind take = fn(s: own string): {}
bind main = fn(): {
	let s = "hello".copy()
	for(i in 0..3): {
		if(i == 1): {
			take(own s)
			for <-
		}
	}
	let _ = s.len()
}
`,
		},
		{
			name: "move_before_next_continue_rejected",
			src: `
bind take = fn(s: own string): {}
bind main = fn(): {
	let s = "hello".copy()
	for(i in 0..3): {
		if(i == 0): {
			take(own s)
			next <-
		}
		if(i == 1): {
			take(own s)
		}
		s = "reset".copy()
	}
}
`,
		},
		{
			name: "move_in_for_else_marks_moved_after",
			src: `
bind take = fn(s: own string): {}
bind main = fn(): {
	let s = "hello".copy()
	for(i in 0..3): {} else: take(own s)
	let _ = s.len()
}
`,
		},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			rep := checkSrc(tc.src)
			if !rep.HasErrors() {
				t.Fatalf("%s: expected error, got none", tc.name)
			}
		})
	}

	goodSrc := `
bind collect_elems[T] = fn(xs: [T]) [T]:
	for(x in xs): x
bind main = fn(): {
	let nums = collect_elems[int]([1, 2, 3])
	let _ = nums.len()
}
`
	if rep := checkSrc(goodSrc); rep.HasErrors() {
		t.Fatalf("expected generic for loop to succeed, got:\n%s", rep.Format())
	}
}

func TestAssignOrGuardToOptional(t *testing.T) {
	src := `
bind parse_opt = fn(flag: bool) ?int:
	if(flag): 42 else: none

bind f = fn(flag: bool) int: {
	let p?: ?int = none
	p? = parse_opt(flag) ?? func <- -1
	let q?: ?int = parse_opt(flag) ?? func <- -2
	(p? ?? 0) + (q? ?? 0)
}

bind main = fn(): {
	let _ = f(true)
}
`
	if rep := checkSrc(src); rep.HasErrors() {
		t.Fatalf("expected ?? unwind guard to optional assignment to pass sema, got:\n%s", rep.Format())
	}
}

func TestLocalDefineScoping(t *testing.T) {
	goodSrc := `
bind helper_a = fn() int: {
	define Local struct [x: int]
	let v = Local[x: 11]
	v.x
}

bind helper_b = fn() string: {
	{
		define Local struct [label: string]
		let v = Local[label: "first".copy()]
		let _ = v.label.len()
	}
	{
		define Local enum [Alpha, Beta: int]
		let v = Local.Beta(7)
		match(v):
			when Alpha: "a".copy()
			default Beta(n): "b".copy()
	}
}

bind main = fn(): {
	let _ = helper_a()
	let _ = helper_b()
}
`
	if rep := checkSrc(goodSrc); rep.HasErrors() {
		t.Fatalf("expected sibling/distinct function local defines to succeed, got:\n%s", rep.Format())
	}

	badCases := []struct {
		name string
		src  string
	}{
		{
			name: "leak_outside_block",
			src: `
bind main = fn(): {
	{
		define Inner struct [x: int]
		let _ = Inner[x: 1]
	}
	let _ = Inner[x: 2]
}
`,
		},
		{
			name: "leak_across_functions",
			src: `
bind first = fn(): {
	define Secret struct [x: int]
	let _ = Secret[x: 1]
}
bind second = fn(): {
	let _ = Secret[x: 2]
}
bind main = fn(): {}
`,
		},
		{
			name: "duplicate_in_same_block",
			src: `
bind main = fn(): {
	define Dup struct [x: int]
	define Dup struct [y: int]
	let _ = Dup[x: 1]
}
`,
		},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			rep := checkSrc(tc.src)
			if !rep.HasErrors() {
				t.Fatalf("%s: expected local define scoping error, got none", tc.name)
			}
		})
	}
}

func TestMatchDuplicate(t *testing.T) {
	badCases := []struct {
		name string
		src  string
	}{
		{
			name: "duplicate_float_literal",
			src: `
bind check = fn(f: float) int:
	match(f):
		when 1.5: 1
		when 1.5: 2
		default: 0
bind main = fn(): {}
`,
		},
		{
			name: "duplicate_neg_float_literal",
			src: `
bind check = fn(f: float) int:
	match(f):
		when -2.5: 1
		when -2.5: 2
		default: 0
bind main = fn(): {}
`,
		},
		{
			name: "duplicate_wildcard_arms",
			src: `
bind check = fn(x: int) int:
	match(x):
		when _: 1
		default _: 2
bind main = fn(): {}
`,
		},
		{
			name: "duplicate_multi_arg_literal_arm",
			src: `
bind check = fn(x: int, b: bool) int:
	match(x, b):
		when 1, true: 10
		when 1, true: 20
		default: 0
bind main = fn(): {}
`,
		},
		{
			name: "duplicate_multi_arg_variant_arm",
			src: `
define Opt enum [Some: int, None]
bind check = fn(o: Opt, b: bool) int:
	match(o, b):
		when Some(x), true: x
		when Some(y), true: y
		default: 0
bind main = fn(): {}
`,
		},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			rep := checkSrc(tc.src)
			if !rep.HasErrors() {
				t.Fatalf("%s: expected duplicate match arm error, got none", tc.name)
			}
		})
	}

	goodSrc := `
define Opt enum [Some: int, None]
bind f = fn(o: Opt, b: bool, x: float) int: {
	let r1 = match(o, b):
		when Some(v), true: v
		when Some(v), false: v + 1
		when None, _: 0
		default: -1
	let r2 = match(x):
		when 1.5: 1
		when -1.5: 2
		default _: 3
	r1 + r2
}
bind main = fn(): {}
`
	if rep := checkSrc(goodSrc); rep.HasErrors() {
		t.Fatalf("expected distinct match arms to succeed, got:\n%s", rep.Format())
	}
}

func TestMatchNegZero(t *testing.T) {
	badCases := []struct {
		name string
		src  string
	}{
		{
			name: "zero_and_neg_zero_int",
			src: `
bind check = fn(x: int) int:
	match(x):
		when 0: 1
		when -0: 2
		default: 3
bind main = fn(): {}
`,
		},
		{
			name: "neg_zero_and_zero_int",
			src: `
bind check = fn(x: int) int:
	match(x):
		when -0: 1
		when 0: 2
		default: 3
bind main = fn(): {}
`,
		},
		{
			name: "zero_and_neg_zero_float",
			src: `
bind check = fn(f: float) int:
	match(f):
		when 0.0: 1
		when -0.0: 2
		default: 3
bind main = fn(): {}
`,
		},
		{
			name: "multi_arg_zero_and_neg_zero",
			src: `
bind check = fn(x: int, b: bool) int:
	match(x, b):
		when 0, true: 1
		when -0, true: 2
		default: 3
bind main = fn(): {}
`,
		},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			rep := checkSrc(tc.src)
			if !rep.HasErrors() {
				t.Fatalf("%s: expected duplicate zero/-0 error, got none", tc.name)
			}
		})
	}

	goodSrc := `
bind check_i = fn(x: int) int:
	match(x):
		when -0: 10
		default: 20

bind check_f = fn(f: float) int:
	match(f):
		when -0.0: 30
		default: 40

bind main = fn(): {
	let _ = check_i(0) + check_f(0.0)
}
`
	if rep := checkSrc(goodSrc); rep.HasErrors() {
		t.Fatalf("expected standalone -0 / -0.0 arms to succeed, got:\n%s", rep.Format())
	}
}

func TestMultiMatchOwnership(t *testing.T) {
	badCases := []struct {
		name string
		src  string
	}{
		{
			name: "scrutinee_read_then_own_same_var",
			src: `
define Box enum [Val: string, Empty]
bind main = fn(): {
	let a = Box.Val("hi".copy())
	match(a, own a):
		when Val(x), Val(own y): {
			let _ = x.len() + y.len()
		}
		default: {}
}
`,
		},
		{
			name: "multi_arm_own_same_var_both_slots",
			src: `
define Box enum [Val: string, Empty]
bind main = fn(): {
	let a = Box.Val("hi".copy())
	match(a, a):
		when Val(own x), Val(own y): {
			let _ = x.len() + y.len()
		}
		default: {}
}
`,
		},
		{
			name: "mut_destructure_readonly_enum",
			src: `
define Box enum [Val: int, Empty]
bind bad = fn(b: Box): {
	match(b):
		when Val(&x): { x += 1 }
		default: {}
}
bind main = fn(): {}
`,
		},
		{
			name: "post_match_use_after_arm_own_move",
			src: `
define Box enum [Val: string, Empty]
bind main = fn(): {
	let a = Box.Val("hi".copy())
	let b = Box.Empty
	match(a, b):
		when Val(own s), Empty: {
			let _ = s.len()
		}
		default: {}
	match(a):
		when Val(s): { let _ = s.len() }
		default: {}
}
`,
		},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			rep := checkSrc(tc.src)
			if !rep.HasErrors() {
				t.Fatalf("%s: expected multi-match ownership error, got none", tc.name)
			}
		})
	}
}

func TestConsumeSelfField(t *testing.T) {
	badCases := []struct {
		name string
		src  string
	}{
		{
			name: "use_other_field_after_own_self_field_move",
			src: `
define Pair struct [a: string, b: string]
bind Pair.take_a = fn(own self) string: {
	let out = self.a
	let _ = self.b.len()
	out
}
bind main = fn(): {}
`,
		},
		{
			name: "move_field_out_of_custom_drop_own_self",
			src: `
define Res struct [s: string]
bind Res.drop = fn(&self): {}
bind Res.take_s = fn(own self) string: self.s
bind main = fn(): {}
`,
		},
		{
			name: "move_field_out_of_readonly_self",
			src: `
define Pair struct [a: string, b: string]
bind Pair.bad = fn(self) string: self.a
bind main = fn(): {}
`,
		},
		{
			name: "move_field_out_of_mut_self",
			src: `
define Pair struct [a: string, b: string]
bind Pair.bad = fn(&self) string: self.a
bind main = fn(): {}
`,
		},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			rep := checkSrc(tc.src)
			if !rep.HasErrors() {
				t.Fatalf("%s: expected self field move error, got none", tc.name)
			}
		})
	}

	goodSrc := `
define Pair struct [a: string, b: string]
bind make_pair = fn() Pair: Pair[a: "x".copy(), b: "y".copy()]
bind Pair.take_a = fn(own self) string: self.a
bind main = fn(): {
	let p = Pair[a: "hello".copy(), b: "world".copy()]
	let s1 = p.take_a()
	let s2 = make_pair().a
	let _ = s1.len() + s2.len()
}
`
	if rep := checkSrc(goodSrc); rep.HasErrors() {
		t.Fatalf("expected valid own-self and rvalue field moves to succeed, got:\n%s", rep.Format())
	}
}

func TestClosureFieldNoDoubleCheck(t *testing.T) {
	src := `
define Box struct [
	label: string,
	cb: cl(int) int,
]

bind make_box = fn(s: own string) Box:
	Box[label: s, cb: cl(x: int) int: x + 1]

bind make_tup = fn(s: own string) +[cl(int) int, string]:
	+[cl(x: int) int: x + 2, s]

bind main = fn(): {
	let s1 = "first".copy()
	let a = make_box(own s1).cb(10)
	let s2 = "second".copy()
	let b = make_tup(own s2).0(20)
	let _ = a + b
}
`
	if rep := checkSrc(src); rep.HasErrors() {
		t.Fatalf("expected fn/cl field call without double-checking mem.Base to succeed, got:\n%s", rep.Format())
	}
}

func TestOptionalChainCallableField(t *testing.T) {
	src := `
define Handler struct [
	on_click: cl(int) int,
	notify: fn(int),
	opt_cb?: ?cl(int) int,
]

bind main = fn(): {
	let h?: ?Handler = Handler[
		on_click: cl(x: int) int: x * 2,
		notify: fn(x: int): {},
		opt_cb?: cl(x: int) int: x + 1,
	]
	let r1? = h?.on_click(5)
	h?.notify(3)
	let r2? = h?.opt_cb?(4)
	let t?: ?+[fn(int) int, int] = +[fn(x: int) int: x + 10, 1]
	let r3? = t?.0(5)
	let _ = (r1? ?? 0) + (r2? ?? 0) + (r3? ?? 0)
}
`
	if rep := checkSrc(src); rep.HasErrors() {
		t.Fatalf("expected optional-chained fn/cl field calls to pass sema, got:\n%s", rep.Format())
	}
}

func TestInterfaceNestedSelf(t *testing.T) {
	badCases := []struct {
		name string
		src  string
	}{
		{
			name: "opt_self_as_value_type",
			src: `
define Nextable interface [next: fn(self) ?Self]
bind bad = fn(n: Nextable): {}
bind main = fn(): {}
`,
		},
		{
			name: "list_self_as_value_type",
			src: `
define Chain interface [children: fn(self) [Self]]
bind bad = fn(c: Chain): {}
bind main = fn(): {}
`,
		},
		{
			name: "fn_self_as_value_type",
			src: `
define Pred interface [check: fn(self, f: fn(Self) bool) bool]
bind bad = fn(p: Pred): {}
bind main = fn(): {}
`,
		},
		{
			name: "generic_interface_nested_self_as_value_type",
			src: `
define Combiner[T] interface [combine: fn(self, x: T) ?Self]
bind bad = fn(c: Combiner[int]): {}
bind main = fn(): {}
`,
		},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			rep := checkSrc(tc.src)
			if !rep.HasErrors() || !strings.Contains(rep.Format(), "Self") {
				t.Fatalf("%s: expected UsesSelf error mentioning Self, got:\n%s", tc.name, rep.Format())
			}
		})
	}

	goodSrc := `
define Getter[T] interface [get: fn(self) T]
define Node struct [val: int]
bind Node.get = fn(self) int: self.val

bind main = fn(): {
	let n = Node[val: 1]
	let g: Getter[int] = n
	let _ = g.get()
}
`
	if rep := checkSrc(goodSrc); rep.HasErrors() {
		t.Fatalf("expected non-Self generic interface as value type to succeed, got:\n%s", rep.Format())
	}
}

func TestInterfaceOrderDistinct(t *testing.T) {
	badCases := []struct {
		name string
		src  string
	}{
		{
			name: "distinct_wrapping_uses_self_interface",
			src: `
define MyClone interface [dup: fn(self) Self]
define BadDist MyClone
bind main = fn(): {}
`,
		},
		{
			name: "enum_payload_using_self_interface",
			src: `
define MyEq interface [eq_val: fn(self, other: Self) bool]
define BadEnum enum [Item: MyEq, Empty]
bind main = fn(): {}
`,
		},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			rep := checkSrc(tc.src)
			if !rep.HasErrors() || !strings.Contains(rep.Format(), "Self") {
				t.Fatalf("%s: expected UsesSelf error when resolving distinct/enum, got:\n%s", tc.name, rep.Format())
			}
		})
	}
}

func TestImplementsNestedSelf(t *testing.T) {
	goodSrc := `
define Nextable interface [
	next: fn(self) ?Self,
	same_in: fn(self, others: [Self]) bool,
]

@derive(Copyable)
define Step struct [
	val: int,
]

bind Step.next = fn(self) ?Step:
	if(self.val > 0): Step[val: self.val - 1] else: none

bind Step.same_in = fn(self, others: [Step]) bool:
	others.len() > 0

bind advance[T: Nextable] = fn(x: T) ?T: x.next()

bind main = fn(): {
	let s = Step[val: 2]
	let n? = advance[Step](s)
	let _ = n? ?? Step[val: 0]
}
`
	if rep := checkSrc(goodSrc); rep.HasErrors() {
		t.Fatalf("expected nested Self interface implementation to pass, got:\n%s", rep.Format())
	}

	badSrc := `
define Nextable interface [
	next: fn(self) ?Self,
]

define Wrong struct [val: int]
bind Wrong.next = fn(self) ?int: self.val

bind advance[T: Nextable] = fn(x: T) ?T: x.next()

bind main = fn(): {
	let w = Wrong[val: 1]
	let _ = advance[Wrong](w)
}
`
	if rep := checkSrc(badSrc); !rep.HasErrors() {
		t.Fatalf("expected mismatched nested Self return type (?int vs ?Wrong) to fail, got none")
	}
}

// LOW-523
func TestResultMemberVisibility(t *testing.T) {
	subSrc := `
define Res result [
	value: int,
	PublicErr: string,
	_secret_err: string,
	_secret_unit,
]

bind make_res = fn(flag: int) Res: {
	if(flag == 1): !._secret_err("hidden")
	else if(flag == 2): !._secret_unit
	else: !.value(flag)
}

bind handle_same_pkg = fn(flag: int) int: {
	make_res(flag): when _secret_err(s): -1 when _secret_unit: -2 default: -3
}
`
	goodRep := checkSrcInTempDir(t, map[string]string{
		"lowlight.toml": "[package]\nname = \"app\"\nversion = \"0.1.0\"\n",
		"sub/sub.ll":    subSrc,
		"main.ll": `
import "app/sub"

bind make_pub = fn() sub.Res: !.PublicErr("ok")

bind handle_pub = fn(r!: sub.Res) int: {
	r!: when PublicErr(s): 1 default: 2
}

bind main = fn(): {
	let _ = sub.handle_same_pkg(1)
	let r! = make_pub()
	let _ = handle_pub(r!)
}
`,
	}, "main.ll")
	if goodRep.HasErrors() {
		t.Fatalf("expected same-pkg unexported and cross-pkg exported result members to pass, got:\n%s", goodRep.Format())
	}

	// Cross-package construction of unexported payload & unit members must fail.
	badConstructCall := checkSrcInTempDir(t, map[string]string{
		"lowlight.toml": "[package]\nname = \"app\"\nversion = \"0.1.0\"\n",
		"sub/sub.ll":    subSrc,
		"main.ll": `
import "app/sub"

bind f = fn() sub.Res: !._secret_err("x")
`,
	}, "main.ll")
	if !badConstructCall.HasErrors() || !strings.Contains(badConstructCall.Format(), "unexported") {
		t.Fatalf("expected unexported error for cross-pkg `!._secret_err(...)`, got:\n%s", badConstructCall.Format())
	}

	badConstructUnit := checkSrcInTempDir(t, map[string]string{
		"lowlight.toml": "[package]\nname = \"app\"\nversion = \"0.1.0\"\n",
		"sub/sub.ll":    subSrc,
		"main.ll": `
import "app/sub"

bind f = fn() sub.Res: !._secret_unit
`,
	}, "main.ll")
	if !badConstructUnit.HasErrors() || !strings.Contains(badConstructUnit.Format(), "unexported") {
		t.Fatalf("expected unexported error for cross-pkg `!._secret_unit`, got:\n%s", badConstructUnit.Format())
	}

	// Cross-package contextual failure patterns for unexported members must fail.
	badPattern := checkSrcInTempDir(t, map[string]string{
		"lowlight.toml": "[package]\nname = \"app\"\nversion = \"0.1.0\"\n",
		"sub/sub.ll":    subSrc,
		"main.ll": `
import "app/sub"

bind main = fn(): {
	let _ = sub.make_res(1): when _secret_err(s): 1 when _secret_unit: 2 default: 0
}
`,
	}, "main.ll")
	if !badPattern.HasErrors() || !strings.Contains(badPattern.Format(), "unexported") {
		t.Fatalf("expected unexported error for cross-pkg contextual failure pattern, got:\n%s", badPattern.Format())
	}
}

// LOW-524
func TestIfCondBindIdentRule(t *testing.T) {
	// 1. `if (opt? as v?)` where `opt?` is `?int` -> error (non-optional unwrapped value with `?`)
	if rep := checkSrc(`
bind main = fn(): {
	let opt?: ?int = 1
	if(opt? as v?): println(v?)
}
`); !rep.HasErrors() {
		t.Fatalf("expected error for `if (opt? as v?)` when unwrapped type is `int`")
	}

	// 2. `if (res! as v)` where `res!` is `result [value: ?int, err: string]` -> error (missing `?`)
	if rep := checkSrc(`
define OptValRes result [
	value: ?int,
	err: string,
]
bind main = fn(): {
	let r!: OptValRes = !.value(1)
	if(r! as v): println(v)
}
`); !rep.HasErrors() {
		t.Fatalf("expected error for `if (res! as v)` when unwrapped value is `?int`")
	}

	// 3. `if (res! as v?)` where `res!` is `result [value: ?int, err: string]` -> OK
	if rep := checkSrc(`
define OptValRes result [
	value: ?int,
	err: string,
]
bind main = fn(): {
	let r!: OptValRes = !.value(1)
	if(r! as v?): {
		if(v?): println(v)
	}
}
`); rep.HasErrors() {
		t.Fatalf("expected `if (res! as v?)` with `value: ?int` to pass, got:\n%s", rep.Format())
	}

	// 4. `if (opt? as r)` where `opt?` is `?MyRes` -> error (result unwrapped value missing `!`)
	if rep := checkSrc(`
define MyRes result [
	value: int,
	err: string,
]
bind main = fn(): {
	let o?: ?MyRes = MyRes.value(1)
	if(o? as r): { let _ = r }
}
`); !rep.HasErrors() {
		t.Fatalf("expected error for `if (opt? as r)` when unwrapped value is result `MyRes`")
	}

	// 5. `if (opt? as r!)` where `opt?` is `?MyRes` -> OK
	if rep := checkSrc(`
define MyRes result [
	value: int,
	err: string,
]
bind main = fn(): {
	let o?: ?MyRes = MyRes.value(1)
	if(o? as r!): {
		let _ = r!: when err(_): -1 default: 0
	}
}
`); rep.HasErrors() {
		t.Fatalf("expected `if (opt? as r!)` with `?MyRes` to pass, got:\n%s", rep.Format())
	}

	// 6. `if (res! as v!)` where `res!` is `result [value: int, err: string]` -> error (`!` on non-result)
	if rep := checkSrc(`
define PlainRes result [
	value: int,
	err: string,
]
bind main = fn(): {
	let r!: PlainRes = !.value(1)
	if(r! as v!): println(v!)
}
`); !rep.HasErrors() {
		t.Fatalf("expected error for `if (res! as v!)` when unwrapped value is `int`")
	}

	// 7. `if (res! as v)` where `res!` is `result [value: int, err: string]` -> OK
	if rep := checkSrc(`
define PlainRes result [
	value: int,
	err: string,
]
bind main = fn(): {
	let r!: PlainRes = !.value(1)
	if(r! as v): println(v)
}
`); rep.HasErrors() {
		t.Fatalf("expected `if (res! as v)` with `value: int` to pass, got:\n%s", rep.Format())
	}
}

// LOW-619
func TestIDECacheManifest(t *testing.T) {
	dir := t.TempDir()
	subDir := filepath.Join(dir, "sub")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mainPath := filepath.Join(dir, "main.ll")
	subPath := filepath.Join(subDir, "mod.ll")
	mainSrc := "import \"app/sub\"\nbind main = fn(): { println(\"${sub.val()}\") }\n"
	subSrc := "bind val = fn() int: 42\n"
	if err := os.WriteFile(mainPath, []byte(mainSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(subPath, []byte(subSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	overlays := map[string]string{mainPath: mainSrc}

	// First check without lowlight.toml: with ProjectRoot set, "app/sub" fails to resolve because
	// there is no manifest yet naming package "app".
	rep1 := diag.NewReporter()
	_ = sema.CheckForIDE(mainPath, overlays, dir, rep1)
	if !rep1.HasErrors() {
		t.Fatalf("expected import error for \"app/sub\" before lowlight.toml is created")
	}

	// Create lowlight.toml under startDir; CheckForIDE with same ProjectRoot must invalidate cache.
	manifestPath := filepath.Join(dir, "lowlight.toml")
	if err := os.WriteFile(manifestPath, []byte("[package]\nname = \"app\"\nversion = \"0.1.0\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	rep2 := diag.NewReporter()
	_ = sema.CheckForIDE(mainPath, overlays, dir, rep2)
	if rep2.HasErrors() {
		t.Fatalf("expected IDE cache invalidation after creating lowlight.toml, got errors:\n%s", rep2.Format())
	}
}

// LOW-620
func TestCollectingComptimeForFieldMismatch(t *testing.T) {
	// Negative: iterating comp.fields_of[Src]() while collecting into Dst must reject mismatched TargetType.
	badSrc := `
define Src struct [a: int, b: int]
define Dst struct [x: int, y: int]

bind build = fn() Dst: {
	comptime for(f in comp.fields_of[Src]()) Dst: {
		if(f.name == "a"): 1 else: 2
	}
}
`
	badRep := checkSrc(badSrc)
	if !badRep.HasErrors() || !strings.Contains(badRep.Format(), "does not match target struct") {
		t.Fatalf("expected TargetType mismatch error in struct-collecting comptime for, got:\n%s", badRep.Format())
	}

	// Negative with swapped heterogeneous fields (same count, different order).
	badSwapped := `
define Src struct [a: int, b: string]
define Dst struct [b: string, a: int]

bind build = fn() Dst: {
	comptime for(f in comp.fields_of[Src]()) Dst: {
		comptime if(f.type_name == "string"): "ok" else: 42
	}
}
`
	badSwappedRep := checkSrc(badSwapped)
	if !badSwappedRep.HasErrors() || !strings.Contains(badSwappedRep.Format(), "does not match target struct") {
		t.Fatalf("expected TargetType mismatch error on swapped fields, got:\n%s", badSwappedRep.Format())
	}

	// Positive: iterating comp.fields_of[Dst]() while collecting into Dst passes.
	goodSrc := `
define Dst struct [b: string, a: int]

bind build = fn() Dst: {
	comptime for(f in comp.fields_of[Dst]()) Dst: {
		comptime if(f.type_name == "string"): "ok" else: 42
	}
}
`
	if goodRep := checkSrc(goodSrc); goodRep.HasErrors() {
		t.Fatalf("expected matching comp.fields_of[Dst]() collecting comptime for to pass, got:\n%s", goodRep.Format())
	}
}

// LOW-623
func TestDeriveDiagnostics(t *testing.T) {
	badSrc := `
const shared_tag[T] = fn(v: T) string: v.to_string()

@derivable(tag_a: shared_tag)
define TagA interface [
	tag_a: fn(self) string,
]

@derivable(tag_b: shared_tag)
define TagB interface [
	tag_b: fn(self) string,
]

define Inner struct [ n: int ]

@derive(TagA)
@derive(TagB)
define Bad struct [ inner: Inner ]

bind main = fn(): {
	let b = Bad[inner: Inner[n: 1]]
	let _ = b.tag_a()
	let _ = b.tag_b()
}
`
	rep := checkSrc(badSrc)
	if !rep.HasErrors() {
		t.Fatalf("expected derive errors for Bad deriving TagA and TagB")
	}
	var lineA, lineB int
	for _, d := range rep.Diagnostics() {
		if d.Severity != diag.Error {
			continue
		}
		if strings.Contains(d.Message, "TagA") {
			lineA = d.Span.Start.Line
		}
		if strings.Contains(d.Message, "TagB") {
			lineB = d.Span.Start.Line
		}
	}
	if lineA == 0 || lineB == 0 {
		t.Fatalf("expected separate diagnostics mentioning TagA and TagB, got:\n%s", rep.Format())
	}
	if lineA == lineB {
		t.Fatalf("expected distinct @derive lines for TagA (%d) and TagB (%d), got:\n%s", lineA, lineB, rep.Format())
	}
}

// LOW-43: distinct types that contain themselves by value are rejected instead of sending
// later passes into unbounded recursion.
func TestCyclicDistinctRejected(t *testing.T) {
	cases := []struct {
		name, decls, want string
	}{
		{"self", "define A A", `"A" contains itself by value (infinite size): A -> A`},
		{"mutual", "define A B\ndefine B A", `"A" contains itself by value (infinite size): A -> B -> A`},
		{"optional", "define A ?A", `"A" contains itself by value (infinite size): A -> A`},
		{"array_tuple", "define A [3: B]\ndefine B +[int, A]", `"A" contains itself by value (infinite size): A -> B -> A`},
		// LOW-266: a define type may not contain itself even through indirection.
		{"list", "define Tree [Tree]", `recursive type "Tree" refers to itself (Tree -> Tree)`},
		{"ptr", "import \"std/raw\"\ndefine P raw.Ptr[P]", `recursive type "P" refers to itself (P -> P)`},
		{"ptr_list_mutual", "import \"std/raw\"\ndefine G raw.Ptr[H]\ndefine H [G]", `recursive type "G" refers to itself (G -> H -> G)`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			done := make(chan *diag.Reporter, 1)
			go func() {
				done <- checkSrc(tc.decls + "\n\nbind main = fn(): {\n\tprintln(\"x\")\n}\n")
			}()
			var rep *diag.Reporter
			select {
			case rep = <-done:
			case <-time.After(30 * time.Second):
				t.Fatal("check did not finish (cycle not cut)")
			}
			if !rep.HasErrors() || !strings.Contains(rep.Format(), tc.want) {
				t.Fatalf("expected error containing %q, got:\n%s", tc.want, rep.Format())
			}
			if n := strings.Count(rep.Format(), "recursive type"); n != 1 {
				t.Fatalf("expected exactly one cycle error, got %d:\n%s", n, rep.Format())
			}
		})
	}
	ok := checkSrc("define Meters int\ndefine Pair +[Meters, ?Meters]\n\nbind main = fn(): {\n\tlet m = Meters(3)\n\tprintln(\"${int(m)}\")\n}\n")
	if ok.HasErrors() {
		t.Fatalf("non-cyclic distincts should check cleanly, got:\n%s", ok.Format())
	}
	// Recursion through a struct that also holds data is the supported shape.
	ok = checkSrc("define Tree struct [value: int, kids: [Tree]]\ndefine Forest [Tree]\n\nbind main = fn(): {\n\tlet f = Forest([Tree[value: 1, kids: []]])\n\tprintln(\"ok\")\n}\n")
	if ok.HasErrors() {
		t.Fatalf("struct-wrapped recursion should check cleanly, got:\n%s", ok.Format())
	}
}

// LOW-36: bare `for <-` is allowed in a collecting loop (it keeps what was collected); it is
// still rejected in struct/tuple/array-collecting `comptime for`.
func TestCollectingForBreakBareAllowed(t *testing.T) {
	ok := checkSrc(`
bind main = fn(): {
	let xs = for(n in 0..10) [int]: {
		if(n == 3): for <-
		n
	}
	let s = for(n in 0..10) #[int]: {
		if(n == 3): for <-
		n
	} else: #[0]
	println("${xs.len()} ${s.len()}")
}
`)
	if ok.HasErrors() {
		t.Fatalf("bare for <- in a collecting loop should check cleanly, got:\n%s", ok.Format())
	}
}

// LOW-267: a missing std/ is one clear error, not a cascade of "no method len" errors.
func TestMissingStdDirReported(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.ll")
	src := "bind main = fn(): {\n\tlet xs = [1]\n\tprintln(\"${xs.len()}\")\n}\n"
	if err := os.WriteFile(entry, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	rep := diag.NewReporter()
	_ = sema.CheckWithOptions(sema.CheckOptions{EntryPath: entry, ProjectRoot: dir, StdDir: filepath.Join(dir, "std")}, rep)
	out := rep.Format()
	if !strings.Contains(out, "cannot find the Lowlight standard library") {
		t.Fatalf("expected missing-std error, got:\n%s", out)
	}
	if strings.Contains(out, "has no method") || strings.Count(out, "error:") != 1 {
		t.Fatalf("expected exactly the one missing-std error, got:\n%s", out)
	}
}

// LOW-51: bare unwinds may not leave value-producing constructs, and `<- val` may not leave a
// block/if/match whose value is discarded.
func TestUnwindTargetCompatibility(t *testing.T) {
	bad := []struct{ name, src, want string }{
		{"bare_block", "bind f = fn(c: bool) int: {\n\tlet x = {\n\t\tif(c): <-\n\t\t5\n\t}\n\tx\n}\n", "bare `<-` leaves a block that produces a value of type int"},
		{"bare_if", "bind f = fn(c: bool) int: {\n\tlet x = if(c): {\n\t\tif <-\n\t} else: 3\n\tx\n}\n", "bare `if <-` leaves an `if` that produces a value of type int"},
		{"bare_match", "bind f = fn(c: int) int: {\n\tlet x = match(c):\n\t\twhen 1: match <-\n\t\tdefault: 4\n\tx\n}\n", "bare `match <-` leaves a `match` that produces a value of type int"},
		{"bare_while_else", "bind f = fn() int: {\n\tlet i = 0\n\tlet x = while(i < 3): {\n\t\ti += 1\n\t\tif(i == 2): while <-\n\t\tif(i == 1): while <- 4\n\t} else: 1\n\tx\n}\n", "bare `while <-` leaves a `while` loop that produces a value of type int"},
		{"value_stmt_block", "bind f = fn(c: bool): {\n\t{\n\t\tif(c): <- 5\n\t\tprintln(\"x\")\n\t}\n\tprintln(\"y\")\n}\n", "`<- value` carries a value, but the block it leaves is used as a statement"},
		{"value_stmt_if", "bind f = fn(c: bool): {\n\tif(c): {\n\t\tif <- 5\n\t}\n\tprintln(\"y\")\n}\n", "`if <- value` carries a value, but the `if` it leaves is used as a statement"},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			rep := checkSrc(tc.src + "\nbind main = fn(): {\n\tprintln(\"m\")\n}\n")
			if !strings.Contains(rep.Format(), tc.want) {
				t.Fatalf("expected %q, got:\n%s", tc.want, rep.Format())
			}
		})
	}
	ok := checkSrc(`
bind loopy = fn(k: int) ?int: {
	let i = 0
	let y? = while(i < 5): {
		i += 1
		if(i == k): while <-
		if(i == 4): while <- 40
	}
	y?
}
bind pick = fn(c: bool, d: bool) ?int: {
	let x? = if(c): {
		if(d): if <-
		7
	}
	x?
}
bind val = fn(c: bool) int: {
	let x = {
		if(c): <- 1
		2
	}
	x
}
bind stmt = fn(c: bool): {
	{
		if(c): <-
		println("x")
	}
	println("y")
}
bind main = fn(): {
	let a? = loopy(2)
	let b? = pick(true, false)
	println("${val(true)}")
	stmt(false)
}
`)
	if ok.HasErrors() {
		t.Fatalf("valid unwinds should check cleanly, got:\n%s", ok.Format())
	}
}

// LOW-52: moves along paths that leave a match/block/while through `<-` count after it, and
// such an exit keeps the code after the construct reachable.
func TestMatchLiveBranchMoves(t *testing.T) {
	const take = "bind take = fn(s: own string) int: s.len()\n"
	bad := map[string]string{
		"match": `bind f = fn(k: int) int: {
	let s = "a" + "b"
	let n = match(k):
		when 1: match <- take(own s)
		default: 0
	println(s)
	n
}`,
		"block": `bind f = fn(c: bool) int: {
	let s = "a" + "b"
	let n = {
		if(c): <- take(own s)
		0
	}
	println(s)
	n
}`,
		"labeled": `bind f = fn(c: bool) int: {
	let s = "a" + "b"
	let n = outer: {
		if(c): outer <- take(own s)
		0
	}
	println(s)
	n
}`,
		"while": `bind f = fn(c: bool) int: {
	let s = "a" + "b"
	let i = 0
	let n = while(i < 3) int: {
		i += 1
		if(c): while <- take(own s)
	} else: 0
	println(s)
	n
}`,
	}
	for name, body := range bad {
		t.Run(name, func(t *testing.T) {
			rep := checkSrc(take + body + "\nbind main = fn(): println(\"${f(true)}\")\n")
			if !strings.Contains(rep.Format(), `use of variable "s" which may have been moved`) {
				t.Fatalf("expected a use-after-move error, got:\n%s", rep.Format())
			}
		})
	}

	ok := checkSrc(take + `
bind reassigned = fn(k: int) int: {
	let s = "a" + "b"
	let n = match(k):
		when 1: match <- take(own s)
		default: 0
	s = "c" + "d"
	println(s)
	n
}
bind unused = fn(c: bool) int: {
	let s = "a" + "b"
	let n = {
		if(c): <- take(own s)
		0
	}
	n
}
bind all_exit = fn(k: int): {
	match(k):
		when 1: match <-
		default: match <-
	println("after")
}
bind bare_then_panic = fn(c: bool): {
	{
		if(c): <-
		panic("boom")
	}
	println("after")
}
bind main = fn(): {
	println("${reassigned(1)} ${unused(true)}")
	all_exit(1)
	bare_then_panic(true)
}
`)
	if ok.HasErrors() || strings.Contains(ok.Format(), "unreachable") {
		t.Fatalf("valid exits should check cleanly with no unreachable warning, got:\n%s", ok.Format())
	}
}

// LOW-69: statements after a let/assignment whose value always diverges, and call arguments
// after an argument that always diverges, are reported unreachable; conditional exits are not.
func TestUnreachableCodeWarning(t *testing.T) {
	unreachableLines := func(src string) []int {
		t.Helper()
		rep := checkSrc(src)
		if rep.HasErrors() {
			t.Fatalf("unexpected errors:\n%s", rep.Format())
		}
		var lines []int
		for _, d := range rep.Diagnostics() {
			if d.Severity == diag.Warning && strings.Contains(d.Message, "unreachable code") {
				lines = append(lines, d.Span.Start.Line)
			}
		}
		return lines
	}
	got := unreachableLines(`bind add = fn(a: int, b: int) int: a + b
bind arg = fn() int: add(panic("x"), 2)
bind let_never = fn(): {
	let v = panic("x")
	println("after")
}
bind let_block = fn() int: {
	let v = { func <- 3 }
	println("after")
	4
}
bind stmt_exit = fn(): {
	func <-
	println("after")
}
bind conditional = fn(c: bool): {
	if(c): {
		func <-
	}
	let v = add(1, 2)
	println("reachable $v")
}
bind main = fn(): println("${arg()}")
`)
	want := []int{2, 5, 9, 14}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("unreachable warnings on lines %v, want %v", got, want)
	}
}

// TestRecursiveStructThroughUnboxedOptional checks that only `?S` (S a struct) gets heap-boxed:
// a struct that reaches itself through any other optional has infinite size (LOW-374).
func TestRecursiveStructThroughUnboxedOptional(t *testing.T) {
	bad := map[string]string{
		"tuple":  "define A struct [ x?: ?+[A, i64] ]\nbind main = fn() int: { 0 }\n",
		"array":  "define A struct [ x?: ?[2: A] ]\nbind main = fn() int: { 0 }\n",
		"mutual": "define A struct [ b: B ]\ndefine B struct [ x?: ?+[i64, A] ]\nbind main = fn() int: { 0 }\n",
	}
	for name, src := range bad {
		t.Run(name, func(t *testing.T) {
			rep := checkSrc(src)
			if !strings.Contains(rep.Format(), "contains itself by value (infinite size)") {
				t.Fatalf("expected infinite-size error, got:\n%s", rep.Format())
			}
		})
	}
	ok := "define A struct [ next?: ?A, v: i64 ]\ndefine B struct [ c?: ?C ]\ndefine C struct [ b: B ]\nbind main = fn() int: { 0 }\n"
	if rep := checkSrc(ok); rep.HasErrors() {
		t.Fatalf("boxed `?S` recursion should be accepted:\n%s", rep.Format())
	}
}

// TestClosureCallCarriesDeepestArgTether checks that calling a closure that captures an outer
// arena ref still folds in the arguments' tethers: an inner-arena ref passed through it can't
// escape the inner block (LOW-370).
func TestClosureCallCarriesDeepestArgTether(t *testing.T) {
	rep := checkSrc(`
define Node struct [v: int]
bind main = fn(): {
	let a1 = Arena.new()
	let outer = a1.alloc(Node[v: 1])
	let pick = cl(x: pin ref[Node]) scoped ref[Node]: { let _ = outer; x }
	let escaped = {
		let a2 = Arena.new()
		let inner = a2.alloc(Node[v: 2])
		pick(inner)
	}
	let _ = escaped
}
`)
	if !rep.HasErrors() || !strings.Contains(rep.Format(), "cannot escape") {
		t.Fatalf("expected inner-arena ref through a capturing closure to fail escape check, got:\n%s", rep.Format())
	}
}

// TestWhileLoopMovesSeeContinuePaths covers LOW-371. A move before a `next <-` inside a `while`
// body still counts as a loop move. Values a value-producing `while` body or `else` yields are
// consumed before the scopes merge.
func TestWhileLoopMovesSeeContinuePaths(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"move_before_next", `
bind take = fn(s: own string): println(s)
bind main = fn(): {
	let s = "x"
	let i = 0
	while(i < 3): {
		i += 1
		if(i == 1): {
			take(own s)
			next <-
		}
	}
}
`, `variable "s" is moved inside a loop body`},
		{"body_value_moves", `
bind main = fn(): {
	let s = "x"
	let i = 0
	let r = while(i < 1) string: {
		i += 1
		s
	} else: "none"
	println(r)
	println(s)
}
`, `"s"`},
		{"else_value_moves", `
bind main = fn(): {
	let s = "x"
	let i = 0
	let r = while(i < 1): {
		i += 1
		while <- "f"
	} else: s
	println(r)
	println(s)
}
`, `use of variable "s" which may have been moved`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rep := checkSrc(tc.src)
			if !strings.Contains(rep.Format(), tc.want) {
				t.Fatalf("expected error containing %q, got:\n%s", tc.want, rep.Format())
			}
		})
	}
}

func TestIterableBoxingElementTypeMatch_LOW429(t *testing.T) {
	t.Run("string_as_Iterable_u8_fails", func(t *testing.T) {
		rep := checkSrc(`
bind main = fn(): {
	let v: Iterable[u8] = "hi"
	let _ = v
}
`)
		if !rep.HasErrors() {
			t.Fatalf("expected type error boxing string as Iterable[u8], got none")
		}
	})
	t.Run("string_as_Iterable_char_succeeds", func(t *testing.T) {
		rep := checkSrc(`
bind main = fn(): {
	let v: Iterable[char] = "hi"
	let _ = v
}
`)
		if rep.HasErrors() {
			t.Fatalf("unexpected errors boxing string as Iterable[char]:\n%s", rep.Format())
		}
	})
	t.Run("list_int_as_Iterable_string_fails", func(t *testing.T) {
		rep := checkSrc(`
bind main = fn(): {
	let v: Iterable[string] = [1, 2]
	let _ = v
}
`)
		if !rep.HasErrors() {
			t.Fatalf("expected type error boxing [int] as Iterable[string], got none")
		}
	})
	t.Run("list_int_as_Iterable_int_succeeds", func(t *testing.T) {
		rep := checkSrc(`
bind main = fn(): {
	let v: Iterable[int] = [1, 2]
	let _ = v
}
`)
		if rep.HasErrors() {
			t.Fatalf("unexpected errors boxing [int] as Iterable[int]:\n%s", rep.Format())
		}
	})
}

func TestGenericWithTestOnlyTypeArgCallsTestOnlyMethod_LOW274(t *testing.T) {
	t.Run("generic_instantiated_from_test_succeeds", func(t *testing.T) {
		rep := diag.NewReporter()
		_ = sema.CheckWithOptions(sema.CheckOptions{
			EntryPath: "test.ll",
			SrcOverride: `
@test_only
define _Fake struct [v: int]

@test_only
bind _Fake.ping = fn(self) int: self.v

define _Pinger interface [
	ping: fn(self) int,
]

bind run_ping[T: _Pinger] = fn(x: T) int: x.ping()

@test("generic calls test_only method on test_only type arg")
bind t1 = fn(): {
	let f = _Fake[v: 42]
	let _ = run_ping(f)
}
`,
			TestMode: true,
		}, rep)
		if rep.HasErrors() {
			t.Fatalf("unexpected errors:\n%s", rep.Format())
		}
	})
	t.Run("non_test_still_cannot_call_test_only", func(t *testing.T) {
		rep := checkSrc(`
@test_only
bind helper = fn() int: 1

bind main = fn(): {
	let _ = helper()
}
`)
		if !rep.HasErrors() {
			t.Fatalf("expected error calling @test_only from non-test context")
		}
	})
}

func TestCheckForIDERecover(t *testing.T) {
	restore := sema.SetTestIDEPanicHookForTest(func() {
		panic("forced ide panic")
	})
	defer restore()

	var gotRecovered any
	var gotStack string
	rep := diag.NewReporter()
	prog := sema.CheckForIDEWithOptions(sema.CheckIDEOptions{
		EntryPath: "test.ll",
		Overlays:  map[string]string{"test.ll": "bind main = fn(): {}\n"},
		OnPanic: func(recovered any, stack []byte) {
			gotRecovered = recovered
			gotStack = string(stack)
		},
	}, rep)
	if prog == nil {
		t.Fatalf("expected non-nil CheckedProgram on recovered panic")
	}
	if gotRecovered != "forced ide panic" {
		t.Fatalf("expected recovered value %q, got %v", "forced ide panic", gotRecovered)
	}
	if !strings.Contains(gotStack, "CheckForIDEWithOptions") {
		t.Fatalf("expected stack trace containing CheckForIDEWithOptions, got:\n%s", gotStack)
	}
}

func TestPlainBound_LOW321(t *testing.T) {
	t.Run("accepts_plain_types_and_copies_implicitly", func(t *testing.T) {
		rep := checkSrc(`
define Pt struct [x: int, y: int]

define Pair[T: Plain] struct [a: T, b: T]

bind dup[T: Plain] = fn(v: T) Pair[T]: Pair[T][a: v, b: v]

bind main = fn(): {
	let p1 = dup(42)
	let p2 = dup(3.14)
	let p3 = dup(true)
	let p4 = dup(Pt[x: 1, y: 2])
	let arr: [2: int] = [10, 20]
	let p5 = dup(arr)
	let _ = +[p1, p2, p3, p4, p5]
}
`)
		if rep.HasErrors() {
			t.Fatalf("unexpected errors:\n%s", rep.Format())
		}
	})

	for _, tc := range []struct {
		name string
		src  string
	}{
		{
			name: "rejects_string",
			src: `
bind dup[T: Plain] = fn(v: T) int: 0
bind main = fn(): { let _ = dup("hi") }
`,
		},
		{
			name: "rejects_list",
			src: `
bind dup[T: Plain] = fn(v: T) int: 0
bind main = fn(): { let _ = dup([1, 2]) }
`,
		},
		{
			name: "rejects_resource_struct",
			src: `
define Named struct [name: string]
define Box[T: Plain] struct [v: T]
bind main = fn(): {
	let b = Box[Named][v: Named[name: "a"]]
	let _ = b
}
`,
		},
		{
			name: "rejects_custom_drop",
			src: `
define Guard struct [id: int]
bind Guard.drop = fn(&self): {}
bind dup[T: Plain] = fn(v: T) int: 0
bind main = fn(): {
	let g = Guard[id: 1]
	let _ = dup(own g)
}
`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rep := checkSrc(tc.src)
			if !strings.Contains(rep.Format(), "is not Plain") {
				t.Fatalf("expected 'is not Plain' error, got:\n%s", rep.Format())
			}
		})
	}
}
