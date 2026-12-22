package codegen_test

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"lowlight/internal/codegen"
	"lowlight/internal/ir"
	"lowlight/internal/sema"
	"lowlight/internal/token"
	"lowlight/internal/types"
)

func TestEmitLLVMExternHeaders(t *testing.T) {
	prog := &ir.Program{
		Checked:       &sema.CheckedProgram{},
		ExternHeaders: []string{"math.h", `./local"quoted\hdr.h`},
	}
	ll := codegen.EmitLLVM(prog)

	for _, want := range []string{
		"; User Extern Headers",
		"; extern <math.h>",
		`; extern "./local\"quoted\\hdr.h"`,
		"!lowlight.extern_headers = !{!0, !1}",
		`!0 = !{!"math.h"}`,
		`!1 = !{!"./local\22quoted\5Chdr.h"}`,
	} {
		if !strings.Contains(ll, want) {
			t.Fatalf("expected EmitLLVM output to contain %q\nOutput head/tail checked.", want)
		}
	}

	if _, err := exec.LookPath("clang"); err == nil {
		llMain := ll + "\ndefine i32 @main() {\n  ret i32 0\n}\n"
		cmd := exec.Command("clang", "-x", "ir", "-", "-Wno-override-module", "-S", "-emit-llvm", "-o", os.DevNull)
		cmd.Stdin = strings.NewReader(llMain)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("clang rejected emitted LLVM IR with extern header metadata: %v\n%s", err, string(out))
		}
	}
}

func TestLLVMRuntimeSignatureConsistency(t *testing.T) {
	ll := codegen.EmitLLVM(&ir.Program{Checked: &sema.CheckedProgram{}})

	for _, want := range []string{
		"define internal i64 @ll_syscall6(i64 %n, i64 %a1, i64 %a2, i64 %a3, i64 %a4, i64 %a5, i64 %a6)",
		"define internal i32 @ll_tls_poll(i32 %fd, i16 %events, i64 %timeout_ms)",
		"call i32 @ll_tls_poll(i32 %fd32, i16 1, i64 %timeout_ms)",
		"define internal void @ll_tls_set_nosigpipe(i32 %fd)",
		"call void @ll_tls_set_nosigpipe(i32 %fd32)",
		"call i64 @ll_test_monotonic_nanos()",
	} {
		if !strings.Contains(ll, want) {
			t.Fatalf("expected emitted LLVM runtime to contain %q", want)
		}
	}

	for _, forbidden := range []string{
		"@ll_sys_fopen",
		"@ll_os_mkdir",
		"@ll_time_local_offset",
		"@ll_net_shutdown",
	} {
		if strings.Contains(ll, forbidden) {
			t.Fatalf("emitted LLVM runtime still contains migrated helper %q", forbidden)
		}
	}
}

// LOW-160: the LLVM bounds check is one unsigned compare marked unlikely, with the failure
// path in a shared cold noreturn function instead of inline (or outlined per caller).
func TestLLVMBoundsCheckShape(t *testing.T) {
	ll := codegen.EmitLLVM(&ir.Program{Checked: &sema.CheckedProgram{}})
	start := strings.Index(ll, "define internal i64 @ll_check_bounds(")
	if start < 0 {
		t.Fatal("ll_check_bounds not emitted")
	}
	end := strings.Index(ll[start:], "\n}\n")
	fast := ll[start : start+end]
	for _, want := range []string{
		") alwaysinline {",
		"icmp uge i64 %idx, %len",
		"call i1 @llvm.expect.i1(i1 %oob, i1 false)",
		"call void @ll_bounds_fail(",
	} {
		if !strings.Contains(fast, want) {
			t.Fatalf("ll_check_bounds fast path missing %q:\n%s", want, fast)
		}
	}
	for _, forbidden := range []string{"icmp slt", "@fprintf", "@longjmp"} {
		if strings.Contains(fast, forbidden) {
			t.Fatalf("ll_check_bounds fast path still contains %q:\n%s", forbidden, fast)
		}
	}
	if !strings.Contains(ll, "define internal void @ll_bounds_fail(i64 %idx, i64 %len, ptr %file, i64 %line) cold noinline noreturn nounwind uwtable {") {
		t.Fatal("expected a cold noinline noreturn ll_bounds_fail")
	}
	if strings.Count(ll, "declare i1 @llvm.expect.i1(i1, i1)") != 1 {
		t.Fatal("expected exactly one llvm.expect.i1 declaration")
	}
}

func TestCrossTargetCodegenEmission(t *testing.T) {
	opendirExt := &sema.ExternFunc{
		Name: "opendir$INODE64",
		Sig: &types.Func{
			Params: []types.FuncParam{{Name: "path", Mode: types.ModeRead, Type: &types.Ptr{Elem: types.TypeU8}}},
			Ret:    &types.Ptr{Elem: types.TypeU8},
			Extern: true,
		},
	}

	cases := []struct {
		triple        string
		llvmWant      []string
		llvmForbidden []string
		cWant         []string
		cForbidden    []string
	}{
		{
			triple: "aarch64-unknown-linux-gnu",
			llvmWant: []string{
				`target triple = "aarch64-unknown-linux-gnu"`,
				`@stdout = external global ptr`,
				`@"opendir$INODE64"`,
				`"svc #0"`,
				`"={x0},{x8},{x0},{x1},{x2},{x3},{x4},{x5}`,
			},
			llvmForbidden: []string{
				`@__stdoutp`,
				`svc #0x80`,
			},
			cWant: []string{
				`extern uint8_t* ll_cext_opendir_24_INODE64(uint8_t*) __asm__("opendir$INODE64");`,
			},
			cForbidden: []string{
				`__asm__("_opendir$INODE64")`,
			},
		},
		{
			triple: "x86_64-unknown-linux-gnu",
			llvmWant: []string{
				`target triple = "x86_64-unknown-linux-gnu"`,
				`@stdout = external global ptr`,
				`"syscall"`,
				`"={rax},{rax},{rdi},{rsi},{rdx},{r10},{r8},{r9}`,
			},
			llvmForbidden: []string{
				`33554432`,
				`@__stdoutp`,
			},
			cWant: []string{
				`__asm__("opendir$INODE64")`,
			},
			cForbidden: []string{
				`__asm__("_opendir$INODE64")`,
			},
		},
		{
			triple: "arm64-apple-darwin",
			llvmWant: []string{
				`target triple = "arm64-apple-darwin"`,
				`@__stdoutp = external global ptr`,
				`"svc #0x80\0Ab.cc 1f\0Aneg x0, x0\0A1:"`,
			},
			llvmForbidden: []string{
				`@stdout = external global ptr`,
				`"={x0},{x8},`,
			},
			cWant: []string{
				`extern uint8_t* ll_cext_opendir_24_INODE64(uint8_t*) __asm__("_opendir$INODE64");`,
			},
		},
		{
			triple: "x86_64-apple-darwin",
			llvmWant: []string{
				`target triple = "x86_64-apple-darwin"`,
				`@__stdoutp = external global ptr`,
				`declare ptr @"opendir$INODE64"(ptr)`,
				`add i64 %n, 33554432`,
			},
			llvmForbidden: []string{
				`@stdout = external global ptr`,
			},
			cWant: []string{
				`__asm__("_opendir$INODE64")`,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.triple, func(t *testing.T) {
			prog := &ir.Program{
				Checked:      &sema.CheckedProgram{},
				ExternFuncs:  []*sema.ExternFunc{opendirExt},
				TargetTriple: tc.triple,
			}
			ll := codegen.EmitLLVM(prog)
			for _, w := range tc.llvmWant {
				if !strings.Contains(ll, w) {
					t.Fatalf("[%s] EmitLLVM missing %q", tc.triple, w)
				}
			}
			for _, f := range tc.llvmForbidden {
				if strings.Contains(ll, f) {
					t.Fatalf("[%s] EmitLLVM unexpectedly contained host/wrong-target %q", tc.triple, f)
				}
			}
			if _, err := exec.LookPath("clang"); err == nil {
				llMain := ll + "\ndefine i32 @main() {\n  ret i32 0\n}\n"
				cmd := exec.Command("clang", "-x", "ir", "-", "-Wno-override-module", "-S", "-emit-llvm", "-o", os.DevNull)
				cmd.Stdin = strings.NewReader(llMain)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("[%s] clang rejected LLVM IR: %v\n%s", tc.triple, err, string(out))
				}
			}

			csrc := codegen.EmitC(prog)
			for _, w := range tc.cWant {
				if !strings.Contains(csrc, w) {
					t.Fatalf("[%s] EmitC missing %q", tc.triple, w)
				}
			}
			for _, f := range tc.cForbidden {
				if strings.Contains(csrc, f) {
					t.Fatalf("[%s] EmitC unexpectedly contained %q", tc.triple, f)
				}
			}
		})
	}
}

func TestWindowsAndWasmCodegenClang(t *testing.T) {
	_, clangErr := exec.LookPath("clang")
	cases := []struct {
		triple        string
		llvmWant      []string
		llvmForbidden []string
		cWant         []string
	}{
		{
			triple: "x86_64-pc-windows-msvc",
			llvmWant: []string{
				`target triple = "x86_64-pc-windows-msvc"`,
				"declare ptr @__acrt_iob_func(i32)",
				"define internal void @ll_tls_set_nosigpipe(",
			},
			llvmForbidden: []string{"@dlopen(", "@clock_gettime(", "@setsockopt("},
			cWant:         []string{"#if !defined(_WIN32) && !defined(__wasm__)"},
		},
		{
			triple: "wasm32-unknown-unknown",
			llvmWant: []string{
				`target triple = "wasm32-unknown-unknown"`,
				"declare ptr @malloc(i32)",
				"declare ptr @calloc(i32, i32)",
				"declare ptr @memmove(ptr, ptr, i32)",
				"declare i32 @snprintf(ptr, i32, ptr, ...)",
				"@ll_drop__vec_u8",
				// LOW-386: string eq/cmp pass memcmp a size_t-width length.
				"call i32 @memcmp(ptr %da, ptr %db, i32 %la_sz)",
				"call i32 @memcmp(ptr %da, ptr %db, i32 %min_sz)",
			},
			llvmForbidden: []string{
				"@dlopen(", "@clock_gettime(", "@setsockopt(", "declare ptr @malloc(i64)", "declare i32 @snprintf(ptr, i64", "@memcmp(ptr %da, ptr %db, i64",
				"@ll_vec_reserve__vec_u8", "@ll_vec_push__vec_u8", "@ll_vec_pop__vec_u8",
				"@ll_vec_get__vec_u8", "@ll_vec_clear__vec_u8", "@ll_vec_contains__vec_u8",
				"@ll_vec_remove__vec_u8", "@ll_vec_swap_remove__vec_u8",
			},
			cWant:         []string{"#if !defined(_WIN32) && !defined(__wasm__)"},
		},
	}

	for _, tc := range cases {
		vecU8 := &types.Vector{Elem: types.TypeU8}
		prog := &ir.Program{
			TargetTriple: tc.triple,
			Checked:      &sema.CheckedProgram{},
			Vectors:      []*types.Vector{vecU8},
			OrderedTypes: []types.Type{vecU8},
		}
		ll := codegen.EmitLLVM(prog)
		for _, want := range tc.llvmWant {
			if !strings.Contains(ll, want) {
				t.Fatalf("[%s] EmitLLVM missing %q", tc.triple, want)
			}
		}
		for _, bad := range tc.llvmForbidden {
			if strings.Contains(ll, bad) {
				t.Fatalf("[%s] EmitLLVM unexpectedly contained %q", tc.triple, bad)
			}
		}
		cSrc := codegen.EmitC(prog)
		for _, want := range tc.cWant {
			if !strings.Contains(cSrc, want) {
				t.Fatalf("[%s] EmitC missing %q", tc.triple, want)
			}
		}
		if clangErr == nil {
			llMain := ll + "\ndefine i32 @main() {\n  ret i32 0\n}\n"
			cmd := exec.Command("clang", "-x", "ir", "-", "-Wno-override-module", "-S", "-emit-llvm", "-o", os.DevNull)
			cmd.Stdin = strings.NewReader(llMain)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("[%s] clang rejected emitted LLVM IR: %v\n%s", tc.triple, err, string(out))
			}
		}
	}
}

func TestGlobalMutPtrMainLLVM(t *testing.T) {
	mutLoc := &ir.Local{
		CName:    "p",
		Type:     types.TypeBool,
		IsMutPtr: true,
	}
	mainFn := &ir.Function{
		Name:    "main",
		CName:   "ll_fn_main",
		RetType: types.TypeVoid,
	}
	prog := &ir.Program{
		Checked:  &sema.CheckedProgram{},
		MainFunc: mainFn,
		Funcs:    []*ir.Function{mainFn},
		Globals: []*ir.Global{
			{
				Name:   "G",
				CName:  "ll_g_G",
				Type:   types.TypeBool,
				Locals: []*ir.Local{mutLoc},
			},
		},
	}
	ll := codegen.EmitLLVM(prog)
	if !strings.Contains(ll, "%g0.p.slot = alloca ptr, align 8") {
		t.Fatalf("expected IsMutPtr global local to allocate ptr, got:\n%s", ll)
	}
	if strings.Contains(ll, "%g0.p.slot = alloca i8") {
		t.Fatalf("unexpected non-ptr alloca for IsMutPtr global local:\n%s", ll)
	}
	if !strings.Contains(ll, "store ptr zeroinitializer, ptr %g0.p.slot, align 8") {
		t.Fatalf("expected store ptr zeroinitializer for IsMutPtr global local:\n%s", ll)
	}
}

func TestNaNNotEqualLLVM(t *testing.T) {
	a := &ir.Local{CName: "a", Type: types.TypeFloat, IsParam: true}
	b := &ir.Local{CName: "b", Type: types.TypeFloat, IsParam: true}
	prog := &ir.Program{
		Checked: &sema.CheckedProgram{},
		Funcs: []*ir.Function{
			{
				Name:    "neq_f64",
				CName:   "ll_fn_neq_f64",
				Params:  []*ir.Local{a, b},
				RetType: types.TypeBool,
				Body: []ir.Instr{
					&ir.InstrReturn{
						Expr: &ir.ExprBinary{
							Op:    token.Neq,
							Left:  &ir.ExprLocal{Local: a},
							Right: &ir.ExprLocal{Local: b},
							Typ:   types.TypeBool,
						},
					},
				},
			},
		},
	}
	ll := codegen.EmitLLVM(prog)
	if !strings.Contains(ll, "fcmp une double") {
		t.Fatalf("expected float != to emit fcmp une double, got:\n%s", ll)
	}
}

func TestUnifiedTargetAliasParity(t *testing.T) {
	opendirExt := &sema.ExternFunc{
		Name: "opendir",
		Sig: &types.Func{
			Params: []types.FuncParam{{Name: "path", Mode: types.ModeRead, Type: &types.Ptr{Elem: types.TypeU8}}},
			Ret:    &types.Ptr{Elem: types.TypeU8},
			Extern: true,
		},
	}

	aliasPairs := []struct {
		alias     string
		canonical string
		llvmWant  []string
		cWant     string
	}{
		{
			alias:     "macos-arm64",
			canonical: "aarch64-apple-darwin",
			llvmWant: []string{
				`target datalayout = "e-m:o-i64:64-i128:128-n32:64-S128"`,
				`target triple = "aarch64-apple-darwin"`,
				`@__stdoutp = external global ptr`,
				`"svc #0x80\0Ab.cc 1f\0Aneg x0, x0\0A1:"`,
			},
			cWant: `__asm__("_opendir")`,
		},
		{
			alias:     "linux-amd64",
			canonical: "x86_64-unknown-linux-gnu",
			llvmWant: []string{
				`target datalayout = "e-m:e-p270:32:32-p271:32:32-p272:64:64-i64:64-f80:128-n8:16:32:64-S128"`,
				`target triple = "x86_64-unknown-linux-gnu"`,
				`@stdout = external global ptr`,
				`"syscall"`,
			},
			cWant: `__asm__("opendir")`,
		},
		{
			alias:     "windows-arm64",
			canonical: "aarch64-pc-windows-msvc",
			llvmWant: []string{
				`target datalayout = "e-m:w-p:64:64-i32:32-i64:64-i128:128-n32:64-S128"`,
				`target triple = "aarch64-pc-windows-msvc"`,
				`declare ptr @__acrt_iob_func(i32)`,
			},
			cWant: `__asm__("opendir")`,
		},
	}

	for _, tc := range aliasPairs {
		t.Run(tc.alias, func(t *testing.T) {
			progAlias := &ir.Program{
				Checked:      &sema.CheckedProgram{},
				ExternFuncs:  []*sema.ExternFunc{opendirExt},
				TargetTriple: tc.alias,
			}
			progCanon := &ir.Program{
				Checked:      &sema.CheckedProgram{},
				ExternFuncs:  []*sema.ExternFunc{opendirExt},
				TargetTriple: tc.canonical,
			}
			llAlias := codegen.EmitLLVM(progAlias)
			llCanon := codegen.EmitLLVM(progCanon)
			if llAlias != llCanon {
				t.Fatalf("EmitLLVM(%q) differed from EmitLLVM(%q)", tc.alias, tc.canonical)
			}
			cAlias := codegen.EmitC(progAlias)
			cCanon := codegen.EmitC(progCanon)
			if cAlias != cCanon {
				t.Fatalf("EmitC(%q) differed from EmitC(%q)", tc.alias, tc.canonical)
			}
			for _, w := range tc.llvmWant {
				if !strings.Contains(llAlias, w) {
					t.Fatalf("[%s] EmitLLVM missing %q", tc.alias, w)
				}
			}
			if !strings.Contains(cAlias, tc.cWant) {
				t.Fatalf("[%s] EmitC missing %q", tc.alias, tc.cWant)
			}
		})
	}

	extraTriples := []struct {
		triple   string
		llvmWant []string
	}{
		{
			triple: "riscv64-unknown-linux-gnu",
			llvmWant: []string{
				`target datalayout = "e-m:e-p:64:64-i64:64-i128:128-n32:64-S128"`,
				`target triple = "riscv64-unknown-linux-gnu"`,
			},
		},
		{
			triple: "i686-pc-windows-msvc",
			llvmWant: []string{
				`target datalayout = "e-m:x-p:32:32-p270:32:32-p271:32:32-p272:64:64-i64:64-f80:32-n8:16:32-a:0:32-S32"`,
				`target triple = "i686-pc-windows-msvc"`,
			},
		},
	}
	_, clangErr := exec.LookPath("clang")
	for _, tc := range extraTriples {
		t.Run(tc.triple, func(t *testing.T) {
			ll := codegen.EmitLLVM(&ir.Program{
				Checked:      &sema.CheckedProgram{},
				TargetTriple: tc.triple,
			})
			for _, w := range tc.llvmWant {
				if !strings.Contains(ll, w) {
					t.Fatalf("[%s] EmitLLVM missing %q", tc.triple, w)
				}
			}
			if clangErr == nil {
				llMain := ll + "\ndefine i32 @main() {\n  ret i32 0\n}\n"
				cmd := exec.Command("clang", "-x", "ir", "-", "-Wno-override-module", "-S", "-emit-llvm", "-o", os.DevNull)
				cmd.Stdin = strings.NewReader(llMain)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("[%s] clang rejected LLVM IR: %v\n%s", tc.triple, err, string(out))
				}
			}
		})
	}
}

func TestPrimitiveToStringLLVM(t *testing.T) {
	ll := codegen.EmitLLVM(&ir.Program{
		Checked: &sema.CheckedProgram{},
		Funcs: []*ir.Function{
			{
				Name:    "my_to_string_helper",
				CName:   "my_to_string_helper",
				Params:  []*ir.Local{{CName: "x", Type: types.TypeInt, IsMutPtr: true}},
				RetType: types.TypeString,
			},
		},
	})
	if strings.Contains(ll, "@my_to_string_helper_p(") {
		t.Fatalf("unexpected bogus _p wrapper emitted for non-method function my_to_string_helper:\n%s", ll)
	}
	if _, err := exec.LookPath("clang"); err == nil {
		llMain := ll + "\ndefine i32 @main() {\n  ret i32 0\n}\n"
		cmd := exec.Command("clang", "-x", "ir", "-", "-Wno-override-module", "-S", "-emit-llvm", "-o", os.DevNull)
		cmd.Stdin = strings.NewReader(llMain)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("clang rejected LLVM IR: %v\n%s", err, string(out))
		}
	}
}

// TestCrossTargetTriple checks that the LLVM backend's header and runtime follow Program.TargetTriple
// rather than the host: the same program emitted for Linux, Darwin and Windows must give three
// different modules, each with its own triple, datalayout and stdio declarations, on any host.
func TestCrossTargetTriple(t *testing.T) {
	targets := []struct {
		triple    string
		want      []string
		forbidden []string
	}{
		{
			triple:    "x86_64-unknown-linux-gnu",
			want:      []string{`target triple = "x86_64-unknown-linux-gnu"`, `target datalayout = "e-m:e-`, "@stdout = external global ptr"},
			forbidden: []string{"@__stdoutp", "@__acrt_iob_func", `target datalayout = "e-m:o-`, `target datalayout = "e-m:w-`},
		},
		{
			triple:    "arm64-apple-darwin",
			want:      []string{`target triple = "arm64-apple-darwin"`, `target datalayout = "e-m:o-`, "@__stdoutp = external global ptr"},
			forbidden: []string{"@stdout = external global ptr", "@__acrt_iob_func", `target datalayout = "e-m:e-`},
		},
		{
			triple:    "x86_64-pc-windows-msvc",
			want:      []string{`target triple = "x86_64-pc-windows-msvc"`, `target datalayout = "e-m:w-`, "declare ptr @__acrt_iob_func(i32)"},
			forbidden: []string{"@stdout = external global ptr", "@__stdoutp", `target datalayout = "e-m:e-`, `target datalayout = "e-m:o-`},
		},
	}
	outputs := map[string]string{}
	for _, tc := range targets {
		ll := codegen.EmitLLVM(&ir.Program{Checked: &sema.CheckedProgram{}, TargetTriple: tc.triple})
		for _, w := range tc.want {
			if !strings.Contains(ll, w) {
				t.Errorf("[%s] EmitLLVM missing %q", tc.triple, w)
			}
		}
		for _, f := range tc.forbidden {
			if strings.Contains(ll, f) {
				t.Errorf("[%s] EmitLLVM unexpectedly contained %q", tc.triple, f)
			}
		}
		for other, prev := range outputs {
			if prev == ll {
				t.Errorf("EmitLLVM gave identical output for %s and %s", other, tc.triple)
			}
		}
		outputs[tc.triple] = ll
	}
}
