package tests

import (
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"lowlight/internal/codegen"
	"lowlight/internal/diag"
	"lowlight/internal/driver"
	"lowlight/internal/sema"
)

// LOW-78: what clang compiles for a small program leaves out the runtime and protocol helpers it
// doesn't use.
func TestSplitPrunesUnusedHelpers(t *testing.T) {
	t.Parallel()
	ir, _, err := driver.EmitLLVM(driver.Options{
		EntryPath:   filepath.Join(t.TempDir(), "main.ll"),
		SrcOverride: "bind main = fn(): println(\"hi\")\n",
		ProjectRoot: projectRoot(t),
	})
	if err != nil {
		t.Fatal(err)
	}
	pruned := codegen.PruneLLVM(ir)
	if n := strings.Count(pruned, "\ndefine "); n == 0 || n > 60 {
		t.Errorf("hello world compiles %d functions (of %d emitted)", n, strings.Count(ir, "\ndefine "))
	}
	for _, helper := range []string{"define internal void @ll_tls_", "@ll_cmp__", "@ll_hash__"} {
		if strings.Contains(pruned, helper) {
			t.Errorf("hello world still contains %q", helper)
		}
	}
}

// LOW-62: `x.f[i](...)` indexes a collection of functions, unless `f` is a generic function or
// method, when `[...]` holds its type arguments. Checking must not rewrite the shared AST.
func TestMemberIndexVsGenericCall(t *testing.T) {
	t.Parallel()
	src := `
define Ops struct [
	fns: [fn(int) int],
	byname: #[string: fn() int],
	pair: +[[fn() int], int],
	fixed: [2: fn() int],
]
define Outer struct [ops: Ops]
bind Ops.conv[T] = fn(self, x: own T) T: own x
bind dbl = fn(x: int) int: x * 2
bind inc = fn(x: int) int: x + 1
bind one = fn() int: 1
bind two = fn() int: 2
bind main = fn(): {
	let o = Outer[ops: Ops[
		fns: [dbl, inc],
		byname: #["a": one, "b": two],
		pair: +[[one, two], 0],
		fixed: [one, two],
	]]
	let i = 1
	println("${o.ops.fns[0](5)} ${o.ops.fns[i](5)} ${o.ops.fns[i - 1](5)}")
	println("${o.ops.byname["b"]()} ${o.ops.pair.0[i]()} ${o.ops.fixed[i]()}")
	println("${o.ops.conv[int](7)} ${o.ops.conv[string]("s" + "")}")
}
`
	if out := runInlineStrict(t, "member_index_call", src, false); out != "10 6 10\n2 2 2\n7 s\n" {
		t.Fatalf("got %q", out)
	}
	// Under -race this catches writes to the cached std ASTs the checks share.
	root, entry := projectRoot(t), filepath.Join(t.TempDir(), "main.ll")
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rep := diag.NewReporter()
			sema.Check(entry, src, root, rep)
			if rep.HasErrors() {
				t.Error(rep.Format())
			}
		}()
	}
	wg.Wait()
}
