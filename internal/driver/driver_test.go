package driver

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"lowlight/internal/codegen"
	"lowlight/internal/ir"
	"lowlight/internal/manifest"
)

func TestMultiFileTestFailureReturnsNonZero(t *testing.T) {
	tmpDir := t.TempDir()
	badTest := filepath.Join(tmpDir, "bad_test.ll")
	err := os.WriteFile(badTest, []byte("@test(\"broken\")\nbind test_bad = fn(): {\n\tlet x: int = \"not_an_int\"\n}\n"), 0o644)
	if err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code, err := Test(Options{Targets: []string{tmpDir}}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if code == 0 {
		t.Fatalf("expected non-zero exit code for failing multi-file test, got 0 (stdout=%q, stderr=%q)", stdout.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "error testing") {
		t.Fatalf("expected compile error message on stderr, got %q", stderr.String())
	}
}

func TestTestFilterRunsMatchingTestOnly(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "filter_test.ll")
	src := `@test("alpha test")
bind test_alpha = fn(): {
	assert(true, "alpha")
}

@test("beta test")
bind test_beta = fn(): {
	assert(false, "beta should be filtered out")
}
`
	if err := os.WriteFile(testFile, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code, err := Test(Options{
		Targets:    []string{testFile},
		TestFilter: "alpha",
	}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("unexpected error: %v (stderr=%q)", err, stderr.String())
	}
	if code != 0 {
		t.Fatalf("expected exit code 0 when beta is filtered out, got %d (stdout=%q, stderr=%q)", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "alpha test") || strings.Contains(stdout.String(), "beta test") {
		t.Fatalf("unexpected filtered output:\n%s", stdout.String())
	}
}

func TestEmitAndBuildForwardWarnings(t *testing.T) {
	tmpDir := t.TempDir()
	srcFile := filepath.Join(tmpDir, "warn.ll")
	src := `@deprecated("use get_new")
bind get_val = fn() int: { 42 }

bind main = fn() void: {
	let _ = get_val()
}
`
	if err := os.WriteFile(srcFile, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}

	var warnC bytes.Buffer
	if _, _, err := EmitC(Options{EntryPath: srcFile, WarnWriter: &warnC}); err != nil {
		t.Fatalf("EmitC failed: %v", err)
	}
	if !strings.Contains(warnC.String(), "warning:") {
		t.Fatalf("expected warning from EmitC, got %q", warnC.String())
	}

	var warnLLVM bytes.Buffer
	if _, _, err := EmitLLVM(Options{EntryPath: srcFile, WarnWriter: &warnLLVM}); err != nil {
		t.Fatalf("EmitLLVM failed: %v", err)
	}
	if !strings.Contains(warnLLVM.String(), "warning:") {
		t.Fatalf("expected warning from EmitLLVM, got %q", warnLLVM.String())
	}

	var warnBuildLLVM bytes.Buffer
	if _, err := Build(Options{
		EntryPath:  srcFile,
		Backend:    BackendLLVM,
		OutPath:    filepath.Join(tmpDir, "warn_llvm"),
		WarnWriter: &warnBuildLLVM,
	}); err != nil {
		t.Fatalf("Build LLVM failed: %v", err)
	}
	if !strings.Contains(warnBuildLLVM.String(), "warning:") {
		t.Fatalf("expected warning from Build LLVM, got %q", warnBuildLLVM.String())
	}

	var warnBuildC bytes.Buffer
	if _, err := Build(Options{
		EntryPath:  srcFile,
		Backend:    BackendC11,
		OutPath:    filepath.Join(tmpDir, "warn_c"),
		WarnWriter: &warnBuildC,
	}); err != nil {
		t.Fatalf("Build C11 failed: %v", err)
	}
	if !strings.Contains(warnBuildC.String(), "warning:") {
		t.Fatalf("expected warning from Build C11, got %q", warnBuildC.String())
	}
}

func TestDiscoverTestablePackageDirsSkipsExcludedDirsRecursively(t *testing.T) {
	tmpDir := t.TempDir()
	keep := filepath.Join(tmpDir, "src", "main_test.ll")
	skipEditors := filepath.Join(tmpDir, "sub", "editors", "bundled_test.ll")
	skipNode := filepath.Join(tmpDir, "node_modules", "pkg_test.ll")
	skipVendor := filepath.Join(tmpDir, "sub", "vendor", "dep_test.ll")
	for _, p := range []string{keep, skipEditors, skipNode, skipVendor} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("@test(\"ok\")\nbind t = fn(): {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	dirs, err := discoverTestablePackageDirs(tmpDir, manifest.ParseTarget(""))
	if err != nil {
		t.Fatalf("discoverTestablePackageDirs failed: %v", err)
	}
	wantDir := filepath.Dir(keep)
	if len(dirs) != 1 || dirs[0] != wantDir {
		t.Fatalf("expected only [%q], got %v", wantDir, dirs)
	}
}

func TestExpandAndCheckAllTargets(t *testing.T) {
	tmpDir := t.TempDir()

	// 1. Expand prunes top-level/local comptime if, unrolls comptime for, folds const, and formats cleanly.
	expandFile := filepath.Join(tmpDir, "expand.ll")
	expandSrc := `comptime if(comp.TARGET.os == comp.TargetOs.linux): {
	const PLAT_CODE = 10
} else: {
	const PLAT_CODE = 20
}

const FOLDED = 6 * 7
const CT_SUM = {
	let s = 0
	comptime for(i in 1..=3): {
		s += i
	}
	s
}

define Box[T] struct [ val: T ]

const pick[T] = fn() int: {
	comptime if(type.size_of[T]() == 8): 88 else: 11
}

bind main = fn(): {
	comptime if(false): {
		missing_fn()
	}
	let total = 0
	comptime for(k in 0..3): {
		total += k
	}
	let x = pick[int]()
	let y = pick[bool]()
	let z = comptime { FOLDED + CT_SUM }
	println("$PLAT_CODE:$FOLDED:$CT_SUM:$total:$x:$y:$z")
}
`
	if err := os.WriteFile(expandFile, []byte(expandSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	expanded, _, err := Expand(Options{
		EntryPath:    expandFile,
		TargetTriple: "x86_64-unknown-linux-gnu",
	})
	if err != nil {
		t.Fatalf("Expand failed: %v", err)
	}
	for _, want := range []string{
		"const PLAT_CODE = 10",
		"const FOLDED = 42",
		"const CT_SUM = 6",
		"const pick__ll_int = fn() int: 88",
		"const pick__ll_bool = fn() int: 11",
		"const k = 0",
		"const k = 1",
		"const k = 2",
		"48",
	} {
		if !strings.Contains(expanded, want) {
			t.Fatalf("expanded output missing %q:\n%s", want, expanded)
		}
	}
	for _, unwanted := range []string{
		"const PLAT_CODE = 20",
		"missing_fn()",
		"comptime for",
	} {
		if strings.Contains(expanded, unwanted) {
			t.Fatalf("expanded output should not contain %q:\n%s", unwanted, expanded)
		}
	}

	// Verify expanded output parses cleanly via Check on expanded non-generic snippet.
	if _, _, checkErr := Check(Options{
		EntryPath:    expandFile,
		SrcOverride:  expanded,
		TargetTriple: "x86_64-unknown-linux-gnu",
	}); checkErr != nil {
		t.Fatalf("expanded source should remain valid Lowlight:\n%s\nerr: %v", expanded, checkErr)
	}

	// 2. CheckAllTargets succeeds across all 5 canonical targets when every platform branch is valid.
	okMultiFile := filepath.Join(tmpDir, "multi_ok.ll")
	okMultiSrc := `comptime if(comp.TARGET.os == comp.TargetOs.windows): {
	const OS_TAG = "win"
} else comptime if(comp.TARGET.os == comp.TargetOs.wasm): {
	const OS_TAG = "wasm"
} else: {
	const OS_TAG = "unix"
}

bind main = fn(): {
	let n = comptime match(comp.TARGET.endian):
		when comp.Endian.little: 1
		when comp.Endian.big: 2
		default: 0
	assert(OS_TAG.len() > 0 and n > 0)
}
`
	if err := os.WriteFile(okMultiFile, []byte(okMultiSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := CheckAllTargets(Options{EntryPath: okMultiFile}); err != nil {
		t.Fatalf("CheckAllTargets failed on valid multi-platform code: %v", err)
	}

	// 3. CheckAllTargets catches target-specific errors in untaken host branches and labels only failing target(s).
	badWinFile := filepath.Join(tmpDir, "multi_bad_win.ll")
	badWinSrc := `comptime if(comp.TARGET.os == comp.TargetOs.windows): {
	const BAD_WIN: int = "wrong_type_only_on_windows"
} else: {
	const OK = 1
}

bind main = fn(): {}
`
	if err := os.WriteFile(badWinFile, []byte(badWinSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Check(Options{EntryPath: badWinFile, TargetTriple: "aarch64-apple-darwin"}); err != nil {
		t.Fatalf("single host darwin check unexpectedly failed: %v", err)
	}
	_, allErr := CheckAllTargets(Options{EntryPath: badWinFile})
	if allErr == nil {
		t.Fatal("expected CheckAllTargets to catch Windows-only type error")
	}
	msg := allErr.Error()
	if !strings.Contains(msg, "[targets: x86_64-pc-windows-msvc]") || !strings.Contains(msg, "BAD_WIN") {
		t.Fatalf("expected target-labeled diagnostic for x86_64-pc-windows-msvc, got:\n%s", msg)
	}
	if strings.Contains(msg, "darwin") || strings.Contains(msg, "linux") || strings.Contains(msg, "wasm") {
		t.Fatalf("unrelated clean targets should not appear in failure label:\n%s", msg)
	}
}

func TestExpandPreservesTypesAndReChecks(t *testing.T) {
	tmpDir := t.TempDir()
	entryPath := filepath.Join(tmpDir, "expand_types.ll")
	src := `define Port u16
define PairBox[T] struct [ item: T ]
define Res[T, E] enum [ Ok: T, Err: E ]

const C_U8 = u8(42)
const C_I32 = i32(-7)
const C_U64 = u64(18446744073709551615)
const C_F32 = f32(1.5)
const C_PORT = Port(8080)
const C_EMPTY = List[u16].new()
const C_BYTES = [u8(1), u8(2), u8(3)]
const C_ARR: [2: u16] = [u16(10), u16(20)]
const C_NONE? = { let x?: ?int = none; x? }
const C_SOME? = { let x?: ?int = 99; x? }
const C_BOX = PairBox[u8][item: u8(7)]
const C_RES = Res[u16, string].Ok(u16(123))

bind check_res = fn(r: Res[u16, string]) u16: {
	match(r):
		when Res.Ok(v): v
		default: u16(0)
}

bind main = fn(): {
	let a: u8 = C_U8
	let b: i32 = C_I32
	let c: u64 = C_U64
	let d: f32 = C_F32
	let e: Port = C_PORT
	let f: [u16] = C_EMPTY.copy()
	let g: [u8] = C_BYTES.copy()
	let h: [2: u16] = C_ARR
	let i?: ?int = C_NONE?
	let j?: ?int = C_SOME?
	let k: PairBox[u8] = C_BOX
	assert(check_res(C_RES) == u16(123))

	let lx = comptime { u8(5) }
	let lu = comptime { u64(18446744073709551615) }
	let lf = comptime { f32(2.25) }
	let le = comptime { List[u16].new() }
	let lo? = comptime { let x?: ?int = none; x? }
	let tx: u8 = lx
	let tu: u64 = lu
	let tf: f32 = lf
	let te: [u16] = le
	let to?: ?int = lo?
	assert(a == u8(42) and b == i32(-7) and c == u64(18446744073709551615))
	assert(d == f32(1.5) and int(e) == 8080 and f.len() == 0 and g.len() == 3)
	assert(h[1] == u16(20) and i? == none and (j? ?? 0) == 99 and k.item == u8(7))
	let _ = +[tx, tu, tf, te.len(), to? ?? 0]
}
`
	if err := os.WriteFile(entryPath, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	expanded, _, err := Expand(Options{
		EntryPath:    entryPath,
		TargetTriple: "aarch64-apple-darwin",
	})
	if err != nil {
		t.Fatalf("Expand failed: %v", err)
	}
	for _, want := range []string{
		"const C_U8 = u8(42)",
		"const C_I32 = i32(-7)",
		"const C_U64 = u64(18446744073709551615)",
		"const C_F32 = f32(1.5)",
		"const C_PORT = Port(8080)",
		"const C_EMPTY = List[u16].new()",
		"const C_BYTES = [u8(1), u8(2), u8(3)]",
		"const C_ARR: [2: u16] = [2: u16(10), u16(20)]",
		"const C_NONE?: ?int = none",
		"const C_SOME?: ?int = 99",
		"const C_BOX = PairBox[u8][item: u8(7)]",
		"const C_RES = Res[u16, string].Ok(u16(123))",
	} {
		if !strings.Contains(expanded, want) {
			t.Fatalf("expanded output missing %q:\n%s", want, expanded)
		}
	}
	if _, _, checkErr := Check(Options{
		EntryPath:    entryPath,
		SrcOverride:  expanded,
		TargetTriple: "aarch64-apple-darwin",
	}); checkErr != nil {
		t.Fatalf("expanded source failed Check:\n%s\nerr: %v", expanded, checkErr)
	}
}

func TestTargetSystemLibsDuplicateExternAndSplitIsolation(t *testing.T) {
	if libs := targetSystemLibs(manifest.ParseTarget("aarch64-apple-darwin")); len(libs) != 2 || libs[0] != "-lm" || libs[1] != "-ldl" {
		t.Fatalf("expected darwin system libs [-lm -ldl], got %v", libs)
	}
	if libs := targetSystemLibs(manifest.ParseTarget("x86_64-unknown-linux-gnu")); strings.Join(libs, " ") != "-lm -ldl -lpthread" {
		t.Fatalf("expected linux system libs [-lm -ldl -lpthread], got %v", libs)
	}
	if libs := targetSystemLibs(manifest.ParseTarget("x86_64-pc-windows-msvc")); len(libs) != 0 {
		t.Fatalf("expected no POSIX system libs on windows, got %v", libs)
	}
	if libs := targetSystemLibs(manifest.ParseTarget("wasm32-unknown-unknown")); len(libs) != 0 {
		t.Fatalf("expected no POSIX system libs on wasm, got %v", libs)
	}

	tmpDir := t.TempDir()
	writePkg := func(dir, tomlSrc, llName, llSrc string) {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, manifest.ManifestFilename), []byte(tomlSrc), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, llName), []byte(llSrc), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	writePkg(filepath.Join(tmpDir, "dep_a"),
		"[package]\nname = \"dep_a\"\nversion = \"0.1.0\"\n",
		"dep_a.ll",
		"extern \"limits.h\"\nextern \"test_dup_sym\" as dup_i32: fn(x: i32) i32\nbind call_a = fn() i32: unsafe { dup_i32(i32(7)) }\n",
	)
	writePkg(filepath.Join(tmpDir, "dep_b"),
		"[package]\nname = \"dep_b\"\nversion = \"0.1.0\"\n",
		"dep_b.ll",
		"import \"std/raw\"\nextern \"float.h\"\nextern \"test_dup_sym\" as dup_ptr: fn(p: raw.Ptr[u8]) raw.Ptr[u8]\nbind call_b = fn() raw.Ptr[u8]: unsafe {\n\tlet p = raw.null[u8]()\n\tdup_ptr(p)\n}\n",
	)
	writePkg(filepath.Join(tmpDir, "dep_c"),
		"[package]\nname = \"dep_c\"\nversion = \"0.1.0\"\n",
		"dep_c.ll",
		"bind add_c = fn(x: int) int: x + 1\n",
	)

	appDir := filepath.Join(tmpDir, "app")
	writePkg(appDir,
		"[package]\nname = \"app\"\nversion = \"0.1.0\"\n\n[dependencies]\ndep_a = { path = \"../dep_a\" }\ndep_b = { path = \"../dep_b\" }\ndep_c = { path = \"../dep_c\" }\n",
		"main.ll",
		"import \"dep_a\" as a\nimport \"dep_b\" as b\nimport \"dep_c\" as c\n\nbind main = fn(): {\n\tlet _ = a.call_a()\n\tlet _ = b.call_b()\n\tlet _ = c.add_c(41)\n}\n",
	)

	entryPath := filepath.Join(appDir, "main.ll")
	cSrc, checked, err := EmitC(Options{EntryPath: entryPath})
	if err != nil {
		t.Fatalf("EmitC failed: %v", err)
	}
	llvmSrc, _, err := EmitLLVM(Options{EntryPath: entryPath})
	if err != nil {
		t.Fatalf("EmitLLVM failed: %v", err)
	}
	if strings.Count(llvmSrc, "test_dup_sym(") == 0 && !strings.Contains(llvmSrc, "@test_dup_sym") {
		t.Fatalf("expected test_dup_sym in LLVM output")
	}
	// Only one declare line for @test_dup_sym should be emitted in LLVM IR.
	declareCount := 0
	for _, line := range strings.Split(llvmSrc, "\n") {
		if strings.HasPrefix(line, "declare ") && strings.Contains(line, "@test_dup_sym(") {
			declareCount++
		}
	}
	if declareCount != 1 {
		t.Fatalf("expected exactly 1 declare for @test_dup_sym, got %d", declareCount)
	}

	mirProg := ir.Lower(checked, false, false)
	cSplit := codegen.EmitCSplit(mirProg)
	llvmSplit := codegen.EmitLLVMSplit(mirProg)
	if len(cSplit.PackageUnits) != 3 || len(llvmSplit.PackageUnits) != 3 {
		t.Fatalf("expected 3 package units in split output, got c=%d llvm=%d", len(cSplit.PackageUnits), len(llvmSplit.PackageUnits))
	}

	unitByTag := func(units []codegen.PackageUnit, name string) string {
		for _, u := range units {
			if strings.Contains(u.PkgID, name) || strings.Contains(u.PkgTag, name) {
				return u.Source
			}
		}
		t.Fatalf("missing split unit %q", name)
		return ""
	}
	cA, cB, cC := unitByTag(cSplit.PackageUnits, "dep_a"), unitByTag(cSplit.PackageUnits, "dep_b"), unitByTag(cSplit.PackageUnits, "dep_c")
	if !strings.Contains(cA, "#include <limits.h>") || strings.Contains(cA, "<float.h>") {
		t.Fatalf("dep_a C unit header isolation failed:\n%s", cA)
	}
	if !strings.Contains(cB, "#include <float.h>") || strings.Contains(cB, "<limits.h>") {
		t.Fatalf("dep_b C unit header isolation failed:\n%s", cB)
	}
	if strings.Contains(cC, "<limits.h>") || strings.Contains(cC, "<float.h>") || strings.Contains(cC, "test_dup_sym") {
		t.Fatalf("dep_c C unit leaked foreign extern headers/symbols:\n%s", cC)
	}

	lA, lB, lC := unitByTag(llvmSplit.PackageUnits, "dep_a"), unitByTag(llvmSplit.PackageUnits, "dep_b"), unitByTag(llvmSplit.PackageUnits, "dep_c")
	if !strings.Contains(lA, "!{!\"limits.h\"}") || strings.Contains(lA, "!\"float.h\"") {
		t.Fatalf("dep_a LLVM unit header isolation failed:\n%s", lA)
	}
	if !strings.Contains(lB, "!{!\"float.h\"}") || strings.Contains(lB, "!\"limits.h\"") {
		t.Fatalf("dep_b LLVM unit header isolation failed:\n%s", lB)
	}
	if strings.Contains(lC, "limits.h") || strings.Contains(lC, "float.h") || strings.Contains(lC, "test_dup_sym") {
		t.Fatalf("dep_c LLVM unit leaked foreign extern headers/symbols:\n%s", lC)
	}

	if _, err := exec.LookPath("clang"); err == nil {
		checkClang := func(lang string, extra []string, src string, label string) {
			args := append([]string{"-x", lang}, extra...)
			args = append(args, "-")
			if lang == "ir" {
				// Newer clangs refuse -fsyntax-only for LLVM IR.
				args = append(args, "-S", "-emit-llvm", "-o", os.DevNull)
			} else {
				args = append(args, "-fsyntax-only")
			}
			cmd := exec.Command("clang", args...)
			cmd.Stdin = strings.NewReader(src)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("clang rejected %s: %v\n%s", label, err, string(out))
			}
		}
		checkClang("c", []string{"-std=c11", "-Wall", "-Werror"}, cSrc, "standalone C11")
		checkClang("ir", []string{"-Wno-override-module"}, llvmSrc, "standalone LLVM")
		for _, u := range cSplit.PackageUnits {
			checkClang("c", []string{"-std=c11"}, u.Source, "split C "+u.PkgID)
		}
		checkClang("c", []string{"-std=c11"}, cSplit.LinkUnit, "split C link")
		for _, u := range llvmSplit.PackageUnits {
			checkClang("ir", []string{"-Wno-override-module"}, u.Source, "split LLVM "+u.PkgID)
		}
		checkClang("ir", []string{"-Wno-override-module"}, llvmSplit.LinkUnit, "split LLVM link")
	}
}

func TestPhase7ExpandDerivesAndMultiFilePackage(t *testing.T) {
	tmpDir := t.TempDir()
	pkgDir := filepath.Join(tmpDir, "demo_pkg")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, "lowlight.toml"), []byte("[package]\nname = \"demo_pkg\"\nversion = \"0.1.0\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	typesSrc := `@derive(Equatable, Printable)
define Pt struct [
	x: int,
	y: int,
]

@derive(Equatable)
define Wrap[T: Equatable] struct [
	val: T,
]
`
	mainSrc := `bind main = fn(): {
	let a = Pt[x: 1, y: 2]
	let b = Pt[x: 1, y: 2]
	assert(a == b)
	println(a.to_string())
	let w1 = Wrap[val: a]
	let w2 = Wrap[val: b]
	assert(w1 == w2)
}
`
	if err := os.WriteFile(filepath.Join(pkgDir, "types.ll"), []byte(typesSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, "main.ll"), []byte(mainSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	expanded, _, err := Expand(Options{
		EntryPath:    pkgDir,
		TargetTriple: "x86_64-unknown-linux-gnu",
	})
	if err != nil {
		t.Fatalf("Expand on multi-file derive package failed: %v", err)
	}
	for _, want := range []string{
		"// === main.ll ===",
		"// === types.ll ===",
		"const Pt.eq",
		"const Pt.to_string",
		"ll_ll_gs_Wrap__ll_s_Pt_eq",
	} {
		if !strings.Contains(expanded, want) {
			t.Fatalf("expected %q in expanded multi-file output:\n%s", want, expanded)
		}
	}
	// Derived @derive should have been materialized & stripped from concrete `Pt`.
	typesSectionIdx := strings.Index(expanded, "// === types.ll ===")
	if typesSectionIdx < 0 {
		t.Fatalf("missing types.ll section header")
	}
	ptIdx := strings.Index(expanded[typesSectionIdx:], "define Pt struct")
	if ptIdx < 0 {
		t.Fatalf("missing `define Pt struct` in expanded types.ll:\n%s", expanded)
	}
	beforePt := expanded[typesSectionIdx : typesSectionIdx+ptIdx]
	if strings.Contains(beforePt, "@derive") {
		t.Fatalf("expected concrete `Pt` @derive attribute to be stripped after expansion:\n%s", expanded)
	}
}

func TestPhase7ManifestTargetForExplicitTestTargetsAndComptimeIfDiscovery(t *testing.T) {
	tmpDir := t.TempDir()
	manifestSrc := `[package]
name = "tgt_test_pkg"
version = "0.1.0"

[build]
target = "x86_64-unknown-linux-gnu"
`
	if err := os.WriteFile(filepath.Join(tmpDir, "lowlight.toml"), []byte(manifestSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "a_linux_test.ll"), []byte("@test(\"lin\")\nbind test_lin = fn(): {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "b_darwin_test.ll"), []byte("@test(\"dar\")\nbind test_dar = fn(): {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	shared := `comptime if(comp.TARGET.os == comp.TargetOs.linux): {
	@test("ct linux")
	bind test_ct_lin = fn(): {}
} else: {
	@test("ct other")
	bind test_ct_other = fn(): {}
}
`
	if err := os.WriteFile(filepath.Join(tmpDir, "shared_test.ll"), []byte(shared), 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code, err := Test(Options{Targets: []string{tmpDir}, TestList: true}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("Test(--list) returned error: %v", err)
	}
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%q)", code, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "test_lin") || !strings.Contains(out, "test_ct_lin") {
		t.Fatalf("expected Linux target tests in --list output:\n%s", out)
	}
	if strings.Contains(out, "test_dar") || strings.Contains(out, "test_ct_other") {
		t.Fatalf("did not expect Darwin/else tests when [build].target is Linux:\n%s", out)
	}
}

func TestPhase7ObjCacheKeyAndCheckAllTargets(t *testing.T) {
	tmpDir := t.TempDir()
	pu := codegen.PackageUnit{PkgID: "pkg", Source: "src"}
	k1 := computeObjCacheKey(BackendLLVM, "cc", "clang-16", "aarch64-apple-darwin", false, "0", false, nil, []string{"embed:data.txt=111"}, pu)
	k2 := computeObjCacheKey(BackendLLVM, "cc", "clang-16", "aarch64-apple-darwin", false, "0", false, nil, []string{"embed:data.txt=222"}, pu)
	k3 := computeObjCacheKey(BackendLLVM, "cc", "clang-17", "aarch64-apple-darwin", false, "0", false, nil, []string{"embed:data.txt=111"}, pu)
	if k1 == k2 {
		t.Fatalf("expected computeObjCacheKey to change when extraInputs (embed hash) changes")
	}
	if k1 == k3 {
		t.Fatalf("expected computeObjCacheKey to change when cc version fingerprint changes")
	}

	// Verify CheckAllTargets tags target-specific errors without dropping `[targets: ...]`.
	tgtSrc := `comptime if(comp.TARGET.os == comp.TargetOs.darwin): {
	bind bad = fn(): {
		let x: int = "bad"
	}
}
bind main = fn(): {}
`
	srcFile := filepath.Join(tmpDir, "all_targets.ll")
	if err := os.WriteFile(srcFile, []byte(tgtSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := CheckAllTargets(Options{EntryPath: srcFile})
	if err == nil {
		t.Fatalf("expected CheckAllTargets to fail for Darwin-only error")
	}
	if !strings.Contains(err.Error(), "[targets:") || !strings.Contains(err.Error(), "apple-darwin") {
		t.Fatalf("expected [targets: ...apple-darwin...] header in CheckAllTargets output:\n%v", err)
	}
}

func TestRunSignalExit(t *testing.T) {
	tmpDir := t.TempDir()
	srcFile := filepath.Join(tmpDir, "sig.ll")
	// Trigger SIGABRT (6) cleanly via C abort().
	src := `extern "stdlib.h"
extern abort: fn()

bind main = fn(): {
	unsafe { abort() }
}
`
	if err := os.WriteFile(srcFile, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code, err := Run(Options{EntryPath: srcFile}, nil, &stdout, &stderr)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if code <= 128 {
		t.Fatalf("expected signal exit code > 128, got %d (stderr=%q)", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "program terminated by signal") {
		t.Fatalf("expected signal termination message on stderr, got %q", stderr.String())
	}
}

func TestWorkspaceEntryDir(t *testing.T) {
	ws := t.TempDir()
	appDir := filepath.Join(ws, "app")
	cmdDir := filepath.Join(appDir, "cmd", "mycli")
	if err := os.MkdirAll(cmdDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "lowlight.toml"), []byte("[workspace]\nmembers = [\"app\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appDir, "lowlight.toml"), []byte("[package]\nname = \"app\"\nversion = \"0.1.0\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// The workspace lives in a temp dir with no std/ above it: point at the repo's std.
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("LOWLIGHT_ROOT", repoRoot)
	if err := os.WriteFile(filepath.Join(cmdDir, "main.ll"), []byte("bind main = fn(): println(\"hello cmd\")\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })
	if err := os.Chdir(ws); err != nil {
		t.Fatal(err)
	}

	opts, _, err := ResolveOptions(Options{Package: "app"})
	if err != nil {
		t.Fatalf("ResolveOptions -p app: %v", err)
	}
	if !strings.HasSuffix(opts.EntryPath, filepath.Join("cmd", "mycli")) {
		t.Fatalf("expected EntryPath resolved to cmd/mycli, got %q", opts.EntryPath)
	}
	if _, _, err := Check(Options{Package: "app"}); err != nil {
		t.Fatalf("Check -p app on cmd/<app> layout failed: %v", err)
	}
}

func TestJSONCrashEvent(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "crash_test.ll")
	src := `@test("crashes mid-test")
bind test_crash = fn(): {
	println("before crash")
	exit(1)
}
`
	if err := os.WriteFile(testFile, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code, err := Test(Options{Targets: []string{testFile}, TestJSON: true}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("unexpected Test error: %v (stderr=%q)", err, stderr.String())
	}
	if code == 0 {
		t.Fatalf("expected non-zero exit code for crashed test, got 0 (stdout=%s)", stdout.String())
	}

	sawFail := false
	sawSummary := false
	for _, line := range strings.Split(strings.TrimSpace(stdout.String()), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var ev TestEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("invalid JSON event line %q: %v", line, err)
		}
		if ev.Event == "fail" && ev.Desc == "crashes mid-test" {
			sawFail = true
			if !strings.Contains(ev.Output, "before crash") {
				t.Fatalf("expected captured stdout in fail event output, got %q", ev.Output)
			}
		}
		if ev.Event == "summary" {
			sawSummary = true
			if ev.Failed < 1 {
				t.Fatalf("expected summary failed >= 1, got %+v", ev)
			}
		}
	}
	if !sawFail {
		t.Fatalf("expected fail JSON event for mid-test crash, got stdout:\n%s", stdout.String())
	}
	if !sawSummary {
		t.Fatalf("expected summary JSON event, got stdout:\n%s", stdout.String())
	}
}

func TestTargetLinkFlags(t *testing.T) {
	cases := []struct {
		triple string
		libs   []string
		suffix string
	}{
		{"aarch64-apple-darwin", []string{"-lm", "-ldl"}, ""},
		{"x86_64-unknown-linux-gnu", []string{"-lm", "-ldl", "-lpthread"}, ""},
		{"x86_64-pc-windows-msvc", nil, ".exe"},
		{"x86_64-w64-windows-gnu", nil, ".exe"},
	}
	for _, tc := range cases {
		tgt := manifest.ParseTarget(tc.triple)
		if got := targetSystemLibs(tgt); strings.Join(got, " ") != strings.Join(tc.libs, " ") {
			t.Errorf("[%s] targetSystemLibs = %v, want %v", tc.triple, got, tc.libs)
		}
		if got := targetExeSuffix(tgt); got != tc.suffix {
			t.Errorf("[%s] targetExeSuffix = %q, want %q", tc.triple, got, tc.suffix)
		}
		out := filepath.Join("build", "app")
		if got, want := withTargetExeSuffix(out, tgt), out+tc.suffix; got != want {
			t.Errorf("[%s] withTargetExeSuffix(%q) = %q, want %q", tc.triple, out, got, want)
		}
		for _, keep := range []string{filepath.Join("build", "app.exe"), filepath.Join("my.dir", "app.bin")} {
			if got := withTargetExeSuffix(keep, tgt); got != keep {
				t.Errorf("[%s] withTargetExeSuffix(%q) = %q, want it unchanged", tc.triple, keep, got)
			}
		}
	}
	if got := withTargetExeSuffix(filepath.Join("my.dir", "app"), manifest.ParseTarget("x86_64-pc-windows-msvc")); got != filepath.Join("my.dir", "app.exe") {
		t.Errorf("a dot in the directory name must not count as an extension, got %q", got)
	}
}

// TestFunctionLinkage checks that functions no other unit can reach get internal (LLVM) / static
// (C11) linkage, while symbols another split unit calls stay external.
func TestFunctionLinkage(t *testing.T) {
	tmpDir := t.TempDir()
	writePkg := func(dir, tomlSrc, llName, llSrc string) {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, manifest.ManifestFilename), []byte(tomlSrc), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, llName), []byte(llSrc), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writePkg(filepath.Join(tmpDir, "dep_c"),
		"[package]\nname = \"dep_c\"\nversion = \"0.1.0\"\n",
		"dep_c.ll",
		"bind add_c = fn(x: int) int: x + 1\nbind apply_c = fn(f: cl(x: int) int, x: int) int: f(x)\n",
	)
	appDir := filepath.Join(tmpDir, "app")
	writePkg(appDir,
		"[package]\nname = \"app\"\nversion = \"0.1.0\"\n\n[dependencies]\ndep_c = { path = \"../dep_c\" }\n",
		"main.ll",
		"import \"dep_c\" as c\n\nbind helper_main = fn(x: int) int: x * 2\n\nbind main = fn(): {\n\tlet k = 3\n\tlet _ = c.add_c(helper_main(41))\n\tlet _ = c.apply_c(cl(x: int) int: x + k, 1)\n}\n",
	)
	entryPath := filepath.Join(appDir, "main.ll")

	llvmSrc, checked, err := EmitLLVM(Options{EntryPath: entryPath})
	if err != nil {
		t.Fatalf("EmitLLVM failed: %v", err)
	}
	cSrc, _, err := EmitC(Options{EntryPath: entryPath})
	if err != nil {
		t.Fatalf("EmitC failed: %v", err)
	}
	mirProg := ir.Lower(checked, false, false)
	cSplit := codegen.EmitCSplit(mirProg)
	llvmSplit := codegen.EmitLLVMSplit(mirProg)
	if len(cSplit.PackageUnits) != 1 || len(llvmSplit.PackageUnits) != 1 {
		t.Fatalf("expected 1 package unit, got c=%d llvm=%d", len(cSplit.PackageUnits), len(llvmSplit.PackageUnits))
	}
	cDep, llDep := cSplit.PackageUnits[0].Source, llvmSplit.PackageUnits[0].Source

	// want asserts that src contains a line starting with prefix.
	want := func(label, src, prefix string) {
		t.Helper()
		for _, line := range strings.Split(src, "\n") {
			if strings.HasPrefix(line, prefix) {
				return
			}
		}
		t.Errorf("%s: no line starts with %q", label, prefix)
	}

	// Standalone: one unit, so every Lowlight function but the C entry point is local.
	want("standalone LLVM", llvmSrc, "define internal i64 @ll_fn_dep_dep_c_add_c(")
	want("standalone LLVM", llvmSrc, "define internal i64 @ll_fn_helper_main(")
	want("standalone LLVM", llvmSrc, "define internal i64 @ll_lambda_")
	want("standalone LLVM", llvmSrc, "define i32 @main(")
	want("standalone C", cSrc, "static int64_t ll_fn_dep_dep_c_add_c(")
	want("standalone C", cSrc, "static int64_t ll_fn_helper_main(")
	want("standalone C", cSrc, "int main(")

	// Package units export everything: the link unit and other packages call into them.
	want("split LLVM dep_c", llDep, "define i64 @ll_fn_dep_dep_c_add_c(")
	want("split LLVM dep_c", llDep, "define i64 @ll_fn_dep_dep_c_apply_c(")
	want("split C dep_c", cDep, "int64_t ll_fn_dep_dep_c_add_c(")

	// The link unit keeps external only what a package unit references; dep_c hashes through
	// _hash_mix_u64, which lives in the link unit. Everything else is local to it.
	if !strings.Contains(llDep, "declare i64 @ll_fn__hash_mix_u64(") {
		t.Fatalf("test premise changed: dep_c unit no longer references ll_fn__hash_mix_u64")
	}
	want("split LLVM link", llvmSplit.LinkUnit, "define i64 @ll_fn__hash_mix_u64(")
	want("split LLVM link", llvmSplit.LinkUnit, "define internal i64 @ll_fn_helper_main(")
	want("split LLVM link", llvmSplit.LinkUnit, "define internal void @ll_user_main(")
	want("split LLVM link", llvmSplit.LinkUnit, "define internal i64 @ll_lambda_")
	want("split C link", cSplit.LinkUnit, "uint64_t ll_fn__hash_mix_u64(")
	want("split C link", cSplit.LinkUnit, "static int64_t ll_fn_helper_main(")
	want("split C link", cSplit.LinkUnit, "static int64_t ll_lambda_")

	if _, err := exec.LookPath("clang"); err == nil {
		check := func(lang string, extra []string, src, label string) {
			args := append([]string{"-x", lang}, extra...)
			args = append(args, "-")
			if lang == "ir" {
				// Newer clangs refuse -fsyntax-only for LLVM IR.
				args = append(args, "-S", "-emit-llvm", "-o", os.DevNull)
			} else {
				args = append(args, "-fsyntax-only")
			}
			cmd := exec.Command("clang", args...)
			cmd.Stdin = strings.NewReader(src)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("clang rejected %s: %v\n%s", label, err, string(out))
			}
		}
		check("c", []string{"-std=c11", "-Wall", "-Werror"}, cSrc, "standalone C11")
		check("ir", []string{"-Wno-override-module"}, llvmSrc, "standalone LLVM")
		check("c", []string{"-std=c11"}, cDep, "split C dep_c")
		check("c", []string{"-std=c11"}, cSplit.LinkUnit, "split C link")
		check("ir", []string{"-Wno-override-module"}, llDep, "split LLVM dep_c")
		check("ir", []string{"-Wno-override-module"}, llvmSplit.LinkUnit, "split LLVM link")
	}
}

func TestOptFlagArgsAndCacheKey(t *testing.T) {
	cases := []struct {
		opts Options
		want string
	}{
		{Options{}, "-O0"},
		{Options{DebugInfo: true}, "-g -O0"},
		{Options{Release: true, DebugInfo: true}, "-g -O2"},
		{Options{Release: true}, "-O2"},
		{Options{OptLevel: "3"}, "-O3"},
		{Options{Release: true, OptLevel: "s"}, "-Os"},
		{Options{Release: true, OptLevel: "z"}, "-Oz"},
	}
	for _, c := range cases {
		if got := strings.Join(c.opts.optArgs(), " "); got != c.want {
			t.Errorf("optArgs(%+v) = %q, want %q", c.opts, got, c.want)
		}
	}
	for _, l := range []string{"0", "1", "2", "3", "s", "z"} {
		if !ValidOptLevel(l) {
			t.Errorf("ValidOptLevel(%q) = false", l)
		}
	}
	for _, l := range []string{"", "4", "fast", "-O2"} {
		if ValidOptLevel(l) {
			t.Errorf("ValidOptLevel(%q) = true", l)
		}
	}
	pu := codegen.PackageUnit{PkgID: "pkg", Source: "src"}
	k2 := computeObjCacheKey(BackendLLVM, "cc", "v", "", true, "2", false, nil, nil, pu)
	k3 := computeObjCacheKey(BackendLLVM, "cc", "v", "", true, "3", false, nil, nil, pu)
	if k2 == k3 {
		t.Fatalf("expected computeObjCacheKey to change with the optimization level")
	}
}

func TestDebugInfoDefaults(t *testing.T) {
	plain, withManifest := t.TempDir(), t.TempDir()
	for _, dir := range []string{plain, withManifest} {
		if err := os.WriteFile(filepath.Join(dir, "main.ll"), []byte("bind main = fn(): {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	toml := "[package]\nname = \"app\"\nversion = \"0.1.0\"\n\n[build]\ndebug_info = %s\n"
	cases := []struct {
		name     string
		opts     Options
		manifest string
		want     bool
	}{
		{"run", Options{}, "", false},
		{"run -g", Options{DebugInfo: true}, "", true},
		{"build", Options{DebugDefault: true}, "", true},
		{"build --release", Options{DebugDefault: true, Release: true, ReleaseSet: true}, "", false},
		{"build --release -g", Options{DebugDefault: true, Release: true, ReleaseSet: true, DebugInfo: true}, "", true},
		{"manifest off", Options{DebugDefault: true}, "false", false},
		{"manifest off, -g", Options{DebugDefault: true, DebugInfo: true}, "false", true},
		{"manifest on, --release", Options{DebugDefault: true, Release: true, ReleaseSet: true}, "true", true},
	}
	for _, c := range cases {
		dir := plain
		if c.manifest != "" {
			dir = withManifest
			if err := os.WriteFile(filepath.Join(dir, "lowlight.toml"), []byte(fmt.Sprintf(toml, c.manifest)), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		c.opts.EntryPath = filepath.Join(dir, "main.ll")
		got, _, err := ResolveOptions(c.opts)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got.DebugInfo != c.want {
			t.Errorf("%s: DebugInfo = %t, want %t", c.name, got.DebugInfo, c.want)
		}
	}
	if (Options{}).objCacheOptKey() == (Options{DebugInfo: true}).objCacheOptKey() {
		t.Error("debug info does not change the object cache key")
	}
}

func TestOptFlagBuildRuns(t *testing.T) {
	tmpDir := t.TempDir()
	src := filepath.Join(tmpDir, "main.ll")
	if err := os.WriteFile(src, []byte("bind main = fn(): {\n\tprintln(\"opt ok\")\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, backend := range []BackendKind{BackendLLVM, BackendC11} {
		for _, level := range []string{"3", "s"} {
			out := filepath.Join(tmpDir, "bin_"+string(backend)+"_"+level)
			if _, err := Build(Options{EntryPath: src, Backend: backend, OutPath: out, OptLevel: level, CacheRoot: filepath.Join(tmpDir, "cache")}); err != nil {
				t.Fatalf("Build %s --opt=%s failed: %v", backend, level, err)
			}
			got, err := exec.Command(out).CombinedOutput()
			if err != nil || strings.TrimSpace(string(got)) != "opt ok" {
				t.Fatalf("%s --opt=%s binary: err=%v output=%q", backend, level, err, got)
			}
		}
	}
}

func TestNativeFlagArgsAndCacheKey(t *testing.T) {
	if got := nativeCPUFlag("arm64"); got != "-mcpu=native" {
		t.Fatalf("arm64: %q", got)
	}
	if got := nativeCPUFlag("amd64"); got != "-march=native" {
		t.Fatalf("amd64: %q", got)
	}
	args := strings.Join(Options{Release: true, Native: true}.optArgs(), " ")
	if !strings.Contains(args, "-O2") || !strings.Contains(args, "native") {
		t.Fatalf("optArgs with Native = %q", args)
	}
	if (Options{Release: true}).objCacheOptKey() == (Options{Release: true, Native: true}).objCacheOptKey() {
		t.Fatalf("--native must change the object cache key")
	}
}

func TestNativeFlagBuildRuns(t *testing.T) {
	tmpDir := t.TempDir()
	src := filepath.Join(tmpDir, "main.ll")
	if err := os.WriteFile(src, []byte("bind main = fn(): {\n\tprintln(\"native ok\")\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, backend := range []BackendKind{BackendLLVM, BackendC11} {
		out := filepath.Join(tmpDir, "bin_"+string(backend))
		if _, err := Build(Options{EntryPath: src, Backend: backend, OutPath: out, Release: true, Native: true, CacheRoot: filepath.Join(tmpDir, "cache")}); err != nil {
			t.Fatalf("Build %s --native failed: %v", backend, err)
		}
		got, err := exec.Command(out).CombinedOutput()
		if err != nil || strings.TrimSpace(string(got)) != "native ok" {
			t.Fatalf("%s --native binary: err=%v output=%q", backend, err, got)
		}
	}
}

func TestIncrementalCacheEvictLRU(t *testing.T) {
	dir := t.TempDir()
	old := objCacheEvictGrace
	objCacheEvictGrace = time.Minute
	defer func() { objCacheEvictGrace = old }()
	now := time.Now()
	mk := func(name string, size int, age time.Duration) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
		ts := now.Add(-age)
		if err := os.Chtimes(p, ts, ts); err != nil {
			t.Fatal(err)
		}
		return p
	}
	oldest := mk("a-1.o", 100, 5*time.Hour)
	older := mk("b-2.o", 100, 4*time.Hour)
	kept := mk("c-3.o", 100, 6*time.Hour) // oldest, but used by this build
	recent := mk("d-4.o", 100, 10*time.Second)
	staleTmp := mk(".tmp-obj-1.o", 10, 2*time.Hour)
	freshTmp := mk(".tmp-obj-2.o", 10, time.Second)
	other := mk("notes.txt", 1000, 9*time.Hour)

	evictObjCache(dir, 250, []string{kept})

	exists := func(p string) bool { _, err := os.Stat(p); return err == nil }
	if exists(oldest) || exists(older) {
		t.Fatalf("expected the two LRU entries to be evicted")
	}
	for _, p := range []string{kept, recent, freshTmp, other} {
		if !exists(p) {
			t.Fatalf("%s should survive eviction", filepath.Base(p))
		}
	}
	if exists(staleTmp) {
		t.Fatalf("abandoned temp object should be removed")
	}

	// Under budget: nothing more goes.
	evictObjCache(dir, 1<<20, nil)
	if !exists(kept) || !exists(recent) {
		t.Fatalf("entries under budget must not be evicted")
	}
	if objCacheBudget(Options{ObjCacheMaxBytes: -1}) > 0 {
		t.Fatalf("negative ObjCacheMaxBytes must disable eviction")
	}
	t.Setenv("LOWLIGHT_OBJ_CACHE_MAX_MB", "3")
	if got := objCacheBudget(Options{}); got != 3<<20 {
		t.Fatalf("LOWLIGHT_OBJ_CACHE_MAX_MB budget = %d", got)
	}
}

func TestIncrementalCacheEvictDuringBuild(t *testing.T) {
	tmpDir := t.TempDir()
	src := filepath.Join(tmpDir, "main.ll")
	if err := os.WriteFile(src, []byte("import \"std/math\"\n\nbind main = fn(): {\n\tprintln(\"evict ok ${math.sqrt(4.0)}\")\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cacheRoot := filepath.Join(tmpDir, "cache")
	objDir := filepath.Join(cacheRoot, "obj")
	if err := os.MkdirAll(objDir, 0o755); err != nil {
		t.Fatal(err)
	}
	junk := filepath.Join(objDir, "junk-0123.o")
	if err := os.WriteFile(junk, make([]byte, 4096), 0o644); err != nil {
		t.Fatal(err)
	}
	ts := time.Now().Add(-48 * time.Hour)
	_ = os.Chtimes(junk, ts, ts)
	out := filepath.Join(tmpDir, "bin")
	if _, err := Build(Options{EntryPath: src, Backend: BackendLLVM, OutPath: out, CacheRoot: cacheRoot, ObjCacheMaxBytes: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(junk); err == nil {
		t.Fatalf("expected stale cache entry to be evicted over budget")
	}
	if got, err := exec.Command(out).CombinedOutput(); err != nil || !strings.HasPrefix(string(got), "evict ok") {
		t.Fatalf("binary: err=%v out=%q", err, got)
	}
}

func TestParallelPhase1MatchesSerial(t *testing.T) {
	tmpDir := t.TempDir()
	src := filepath.Join(tmpDir, "main.ll")
	prog := "import \"std/math\"\n\nbind main = fn(): {\n\tprintln(\"x\".to_upper())\n\tprintln(\"${math.sqrt(4.0)}\")\n}\n"
	if err := os.WriteFile(src, []byte(prog), 0o644); err != nil {
		t.Fatal(err)
	}
	objs := func(jobs string) map[string][]byte {
		t.Setenv("LOWLIGHT_JOBS", jobs)
		cache := filepath.Join(tmpDir, "cache-"+jobs)
		_, stats, err := BuildWithStats(Options{EntryPath: src, Backend: BackendLLVM, Release: true, OutPath: filepath.Join(tmpDir, "bin-"+jobs), CacheRoot: cache})
		if err != nil {
			t.Fatalf("jobs=%s: %v", jobs, err)
		}
		if stats.PackageUnits < 1 {
			t.Fatalf("expected package units, got %d", stats.PackageUnits)
		}
		m := map[string][]byte{}
		ents, _ := os.ReadDir(filepath.Join(cache, "obj"))
		for _, e := range ents {
			b, _ := os.ReadFile(filepath.Join(cache, "obj", e.Name()))
			m[e.Name()] = b
		}
		return m
	}
	serial, parallel := objs("1"), objs("8")
	if len(serial) == 0 || len(serial) != len(parallel) {
		t.Fatalf("object counts differ: serial=%d parallel=%d", len(serial), len(parallel))
	}
	for name, b := range serial {
		if !bytes.Equal(b, parallel[name]) {
			t.Fatalf("object %s differs between serial and parallel builds", name)
		}
	}
}

func TestParallelPackageTestsOutputMatchesSerial(t *testing.T) {
	root := t.TempDir()
	for i, name := range []string{"alpha", "beta", "gamma", "delta"} {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		body := fmt.Sprintf("@test(\"%s works\")\nbind test_%s = fn(): {\n\tassert(%d + 1 == %d, \"math\")\n}\n", name, name, i, i+1)
		if name == "gamma" {
			body += "@test(\"gamma fails\")\nbind test_gamma_bad = fn(): {\n\tassert(false, \"nope\")\n}\n"
		}
		if err := os.WriteFile(filepath.Join(dir, name+"_test.ll"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	timing := regexp.MustCompile(`\(\d+µs`)
	run := func(jobs string, jsonMode bool) (int, string, string) {
		t.Setenv("LOWLIGHT_JOBS", jobs)
		var out, errb bytes.Buffer
		code, err := Test(Options{Targets: []string{root}, TestJSON: jsonMode, CacheRoot: filepath.Join(root, ".cache-"+jobs)}, &out, &errb)
		if err != nil {
			t.Fatalf("jobs=%s json=%v: %v", jobs, jsonMode, err)
		}
		norm := timing.ReplaceAllString(out.String(), "(Nµs")
		// A duration of 0 is left out of the JSON, so drop the field rather than zeroing it.
		norm = regexp.MustCompile(`,"(durationUs|elapsed[A-Za-z]*)":\d+`).ReplaceAllString(norm, "")
		return code, norm, errb.String()
	}
	for _, jsonMode := range []bool{false, true} {
		c1, o1, e1 := run("1", jsonMode)
		c8, o8, e8 := run("8", jsonMode)
		if c1 != 1 || c8 != 1 {
			t.Fatalf("json=%v: expected exit 1 from failing gamma, got serial=%d parallel=%d", jsonMode, c1, c8)
		}
		if o1 != o8 || e1 != e8 {
			t.Fatalf("json=%v: parallel output differs from serial\n--- serial ---\n%s%s\n--- parallel ---\n%s%s", jsonMode, o1, e1, o8, e8)
		}
		if !jsonMode && !strings.Contains(o8, "across 4 package(s)") {
			t.Fatalf("missing total line:\n%s", o8)
		}
	}
}
