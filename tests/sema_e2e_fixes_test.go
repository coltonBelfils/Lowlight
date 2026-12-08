package tests

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"lowlight/internal/driver"
)

func TestOptionalSliceMeta(t *testing.T) {
	t.Parallel()
	src := `
bind main = fn(): {
	let xs?: ?[int] = [10, 20, 30]
	let empty_xs?: ?[int] = none
	assert(xs?.len == 3, "xs len")
	assert((xs?.cap ?? 0) >= 3, "xs cap")
	assert(xs?.data != none, "xs data")
	assert(empty_xs?.len == none, "empty xs len")
	assert(empty_xs?.cap == none, "empty xs cap")
	assert(empty_xs?.data == none, "empty xs data")

	let arr?: ?[2: int] = [2: 7, 8]
	let empty_arr?: ?[2: int] = none
	assert(arr?.len == 2, "arr len")
	assert(arr?.data != none, "arr data")
	assert(empty_arr?.len == none, "empty arr len")
	assert(empty_arr?.data == none, "empty arr data")
	println("ok")
}
`
	runInlineStrict(t, "opt_slice_meta_debug", src, false)
	runInlineStrict(t, "opt_slice_meta_release", src, true)
}

func TestQualifiedTopLevelConsume(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "lowlight.toml"), []byte("[package]\nname = \"app\"\nversion = \"0.1.0\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	subDir := filepath.Join(dir, "helper")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "helper.ll"), []byte("bind GREETING: string = \"hi\"\nbind inc = fn(x: int) int: x + 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mainSrc := `
import "app/helper"
bind apply = fn(f: fn(int) int, x: int) int: f(x)
bind consume_str = fn(s: own string): {
	assert(s == "hi", "greeting")
}
bind main = fn(): {
	assert(apply(helper.inc, 41) == 42, "qualified fn value")
	consume_str(helper.GREETING.copy())
	println("ok")
}
`
	entry := filepath.Join(dir, "main.ll")
	if err := os.WriteFile(entry, []byte(mainSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
		var stdout, stderr bytes.Buffer
		code, err := driver.Run(driver.Options{
			EntryPath:   entry,
			ProjectRoot: dir,
			Backend:     backend,
			ExtraCFlags: strictCFlags,
			Env:         []string{"LOWLIGHT_CHECK_LEAKS=1", "ASAN_OPTIONS=detect_leaks=0"},
		}, nil, &stdout, &stderr)
		if err != nil {
			t.Fatalf("%s build/run failed: %v (stderr=%q)", backend, err, stderr.String())
		}
		if code != 0 || stdout.String() != "ok\n" {
			t.Fatalf("%s failed (code=%d stdout=%q stderr=%q)", backend, code, stdout.String(), stderr.String())
		}
	}
}

func TestRepeatArrayCoercion(t *testing.T) {
	t.Parallel()
	src := `
bind main = fn(): {
	let a: [3: ?int] = [3: 1]
	let b: [1: ?int] = [1: 2]
	assert(a[0] == 1 and a[1] == 1 and a[2] == 1, "repeat ?int elements")
	assert(b[0] == 2, "single ?int element")
	println("ok")
}
`
	runInlineStrict(t, "repeat_arr_coercion_debug", src, false)
	runInlineStrict(t, "repeat_arr_coercion_release", src, true)
}

func TestResultChainOptionalPayload(t *testing.T) {
	t.Parallel()
	src := `
define OptRes result [
	value: ?int,
	Err: string,
]
bind fetch = fn(ok: bool, some_val: bool) OptRes:
	if(not ok): OptRes.Err("fail")
	else if(some_val): OptRes.value(99)
	else: OptRes.value(none)
bind main = fn(): {
	let a? = fetch(true, true): default Err(e): none
	let b? = fetch(true, false): default Err(e): 0
	let c? = fetch(false, true): default Err(e): -1
	assert(a? == 99 and b? == none and c? == -1, "opt payload chain")
	println("ok")
}
`
	runInlineStrict(t, "result_chain_opt_payload_debug", src, false)
	runInlineStrict(t, "result_chain_opt_payload_release", src, true)
}

func TestResultChainTailInfer(t *testing.T) {
	t.Parallel()
	src := `
define NumRes result [
	value: int,
	Err: string,
]
bind make_num = fn(ok: bool) NumRes:
	if(ok): NumRes.value(77) else: NumRes.Err("bad")
bind tail_val = fn(ok: bool): {
	let r! = make_num(ok)
	r!: default Err(_): -5
}
bind main = fn(): {
	assert(tail_val(true) == 77, "tail value")
	assert(tail_val(false) == -5, "tail fallback")
	println("ok")
}
`
	runInlineStrict(t, "result_chain_tail_infer_debug", src, false)
	runInlineStrict(t, "result_chain_tail_infer_release", src, true)
}
