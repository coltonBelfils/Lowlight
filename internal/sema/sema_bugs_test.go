package sema_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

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
