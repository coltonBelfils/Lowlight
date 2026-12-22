package codegen_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"lowlight/internal/codegen"
	"lowlight/internal/ir"
	"lowlight/internal/sema"
	"lowlight/internal/token"
	"lowlight/internal/types"
)

// threadLocalProgram has two thread-local globals, one starting at 40 and one zeroed, and
// `ll_fn_bump_`, which adds 1 to both and returns their sum.
func threadLocalProgram() *ir.Program {
	start40 := &ir.Global{
		Name: "start40", CName: "ll_g_start40", Type: types.TypeInt, ThreadLocal: true,
		StaticInit: &ir.StaticVal{Kind: sema.StaticInt, Type: types.TypeInt, Uint: 40, SignedVal: 40, IsSigned: true},
	}
	zeroed := &ir.Global{Name: "zeroed", CName: "ll_g_zeroed", Type: types.TypeInt, ThreadLocal: true}
	inc := func(gl *ir.Global) ir.Instr {
		sum := &ir.ExprBinary{Op: token.Plus, Left: ir.NewGlobalExpr(gl), Right: ir.NewLitInt64(1), Typ: types.TypeInt}
		return ir.NewAssign(ir.NewGlobalExpr(gl), sum)
	}
	bump := &ir.Function{
		Name: "bump", CName: "ll_fn_bump_", PkgID: "dep", RetType: types.TypeInt,
		Body: []ir.Instr{
			inc(start40),
			inc(zeroed),
			ir.NewInstrReturn(&ir.ExprBinary{Op: token.Plus, Left: ir.NewGlobalExpr(start40), Right: ir.NewGlobalExpr(zeroed), Typ: types.TypeInt}),
		},
	}
	return &ir.Program{
		Checked: &sema.CheckedProgram{},
		Funcs:   []*ir.Function{bump},
		Globals: []*ir.Global{start40, zeroed},
	}
}

func TestThreadLocalGlobalsPerThread(t *testing.T) {
	if _, err := exec.LookPath("clang"); err != nil || runtime.GOOS == "windows" {
		t.Skip("needs clang and pthreads")
	}
	// The main thread bumps twice; a second thread must still start from 40 and 0.
	const harness = `
#include <pthread.h>
#include <stdint.h>
#include <stdio.h>
int64_t t_bump(void);
static void* worker(void* out) { *(int64_t*)out = t_bump(); return NULL; }
int main(void) {
    int64_t other = 0;
    t_bump();
    int64_t second = t_bump();
    pthread_t th;
    if (pthread_create(&th, NULL, worker, &other) != 0) return 1;
    pthread_join(th, NULL);
    printf("%lld %lld %lld\n", (long long)second, (long long)other, (long long)t_bump());
    return 0;
}
`
	prog := threadLocalProgram()
	for name, src := range map[string]string{
		"unit.ll": codegen.EmitLLVM(prog) + "\ndefine i64 @t_bump() {\n  %r = call i64 @ll_fn_bump_()\n  ret i64 %r\n}\n",
		"unit.c":  codegen.EmitC(prog) + "\nint64_t t_bump(void);\nint64_t t_bump(void) { return ll_fn_bump_(); }\n",
	} {
		dir := t.TempDir()
		unit, drv, bin := filepath.Join(dir, name), filepath.Join(dir, "harness.c"), filepath.Join(dir, "app")
		for path, text := range map[string]string{unit: src, drv: harness} {
			if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if out, err := exec.Command("clang", "-Wno-override-module", "-o", bin, unit, drv, "-lm", "-lpthread").CombinedOutput(); err != nil {
			t.Fatalf("%s: clang failed: %v\n%s", name, err, out)
		}
		out, err := exec.Command(bin).CombinedOutput()
		if got := strings.TrimSpace(string(out)); err != nil || got != "44 42 46" {
			t.Errorf("%s: got %q (%v), want %q", name, got, err, "44 42 46")
		}
	}
}

// A runtime initializer would run on the main thread only, and a drop at exit would see only the
// main thread's copy, so `main` must leave thread-locals alone.
func TestThreadLocalGlobalsSkippedByMain(t *testing.T) {
	prog := threadLocalProgram()
	prog.Globals = append(prog.Globals, &ir.Global{Name: "s", CName: "ll_g_s", Type: types.TypeString, ThreadLocal: true})
	prog.MainFunc = &ir.Function{Name: "main", CName: "ll_fn_main", RetType: types.TypeVoid}
	prog.Funcs = append(prog.Funcs, prog.MainFunc)
	for _, testMode := range []bool{false, true} {
		prog.TestMode = testMode
		for name, body := range map[string]string{
			"LLVM": definition(t, codegen.EmitLLVM(prog), "define i32 @main("),
			"C11":  definition(t, codegen.EmitC(prog), "int main("),
		} {
			if strings.Contains(body, "ll_g_") {
				t.Errorf("%s test=%v: main touches a thread-local:\n%s", name, testMode, body)
			}
		}
	}
}

// Split builds define globals in the link unit and refer to them from package units; both sides
// must agree that they are thread-local.
func TestThreadLocalGlobalsSplitUnits(t *testing.T) {
	prog := threadLocalProgram()
	prog.Checked.Packages = []*sema.Package{{ID: "dep", Tag: "dep"}, {ID: "app", IsEntry: true}}
	prog.MainFunc = &ir.Function{Name: "main", CName: "ll_fn_main", RetType: types.TypeVoid}
	prog.Funcs = append(prog.Funcs, prog.MainFunc)
	for _, tc := range []struct {
		name        string
		units       codegen.SplitUnits
		decl, start string
	}{
		{"LLVM", codegen.EmitLLVMSplit(prog), "@ll_g_start40 = external thread_local global i64", "@ll_g_start40 = thread_local global i64 40"},
		{"C11", codegen.EmitCSplit(prog), "extern _Thread_local int64_t ll_g_start40;", "\n_Thread_local int64_t ll_g_start40 = "},
	} {
		if len(tc.units.PackageUnits) != 1 {
			t.Fatalf("%s: got %d package units, want 1", tc.name, len(tc.units.PackageUnits))
		}
		if !strings.Contains(tc.units.PackageUnits[0].Source, tc.decl) {
			t.Errorf("%s package unit is missing %q", tc.name, tc.decl)
		}
		if !strings.Contains(tc.units.LinkUnit, tc.start) {
			t.Errorf("%s link unit is missing %q", tc.name, tc.start)
		}
	}
}
