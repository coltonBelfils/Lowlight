package sema_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lowlight/internal/diag"
	"lowlight/internal/format"
	"lowlight/internal/sema"
)

func TestPhase8IDECacheStaticEnumAndTransitiveEmbed(t *testing.T) {
	sema.ResetIDECaches()
	root := filepath.Join("..", "..")
	ws := t.TempDir()

	// H7: Non-tagged StaticEnum preserves explicit discriminant across IDE cache hits.
	// H8: Transitive comp.embed_str invalidation across const A -> const B.
	projDir := filepath.Join(ws, "proj")
	depDir := filepath.Join(projDir, "dep")
	appDir := filepath.Join(projDir, "app")
	for _, d := range []string{depDir, appDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(projDir, "lowlight.toml"), []byte("[workspace]\nmembers = [\"dep\", \"app\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(depDir, "lowlight.toml"), []byte("[package]\nname = \"dep\"\nversion = \"0.1.0\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appDir, "lowlight.toml"), []byte("[package]\nname = \"app\"\nversion = \"0.1.0\"\n\n[dependencies]\ndep = { path = \"../dep\" }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	embedPath := filepath.Join(depDir, "msg.txt")
	if err := os.WriteFile(embedPath, []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	depSrc := `define Status enum [
	Ok = 200,
	NotFound = 404,
]

const CODE = Status.NotFound
const RAW = comp.embed_str("msg.txt")
const RAW_LEN = RAW.len()
`
	if err := os.WriteFile(filepath.Join(depDir, "dep.ll"), []byte(depSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	mainPath := filepath.Join(appDir, "main.ll")
	mainSrc1 := `import "dep"

const CODE_INT = int(dep.CODE)
const LEN_NOW = dep.RAW_LEN

bind main = fn(): println(CODE_INT + LEN_NOW)
`
	if err := os.WriteFile(mainPath, []byte(mainSrc1), 0o644); err != nil {
		t.Fatal(err)
	}

	// Pass 1: populates pkgConstCache.
	rep1 := diag.NewReporter()
	p1 := sema.CheckForIDEWithOptions(sema.CheckIDEOptions{
		EntryPath:   mainPath,
		ProjectRoot: root,
	}, rep1)
	if rep1.HasErrors() {
		t.Fatalf("pass 1 errors: %v", rep1.Diagnostics())
	}
	if sym := p1.EntryMod.Symbols["CODE_INT"]; sym == nil || !sym.IsConstInt || sym.ConstIntVal != 404 {
		t.Fatalf("pass 1 expected CODE_INT == 404, got %+v", sym)
	}
	if sym := p1.EntryMod.Symbols["LEN_NOW"]; sym == nil || !sym.IsConstInt || sym.ConstIntVal != 3 {
		t.Fatalf("pass 1 expected LEN_NOW == 3, got %+v", sym)
	}

	// Pass 2: modify main.ll slightly so entry misses ideProgCache while dep hits pkgConstCache.
	mainSrc2 := mainSrc1 + "\n// touch\n"
	rep2 := diag.NewReporter()
	p2 := sema.CheckForIDEWithOptions(sema.CheckIDEOptions{
		EntryPath:   mainPath,
		Overlays:    map[string]string{mainPath: mainSrc2},
		ProjectRoot: root,
	}, rep2)
	if rep2.HasErrors() {
		t.Fatalf("pass 2 errors: %v", rep2.Diagnostics())
	}
	if sym := p2.EntryMod.Symbols["CODE_INT"]; sym == nil || !sym.IsConstInt || sym.ConstIntVal != 404 {
		t.Fatalf("H7: pass 2 (cached dep) expected CODE_INT == 404, got %+v", sym)
	}
	if sym := p2.EntryMod.Symbols["LEN_NOW"]; sym == nil || !sym.IsConstInt || sym.ConstIntVal != 3 {
		t.Fatalf("pass 2 expected LEN_NOW == 3, got %+v", sym)
	}

	// Pass 3 (H8): update msg.txt on disk; transitive RAW_LEN -> LEN_NOW must invalidate & re-evaluate to 7.
	if err := os.WriteFile(embedPath, []byte("abcdefg"), 0o644); err != nil {
		t.Fatal(err)
	}
	rep3 := diag.NewReporter()
	p3 := sema.CheckForIDEWithOptions(sema.CheckIDEOptions{
		EntryPath:   mainPath,
		Overlays:    map[string]string{mainPath: mainSrc2},
		ProjectRoot: root,
	}, rep3)
	if rep3.HasErrors() {
		t.Fatalf("pass 3 errors: %v", rep3.Diagnostics())
	}
	if sym := p3.EntryMod.Symbols["LEN_NOW"]; sym == nil || !sym.IsConstInt || sym.ConstIntVal != 7 {
		t.Fatalf("H8: pass 3 expected invalidated LEN_NOW == 7, got %+v", sym)
	}
}

func TestPhase8SemaSoundnessAndExpandFixes(t *testing.T) {
	root := filepath.Join("..", "..")

	// H9: User-defined interface named `Equatable` must not satisfy core Equatable bound.
	t.Run("H9_shadow_equatable", func(t *testing.T) {
		ws := t.TempDir()
		p := filepath.Join(ws, "shadow_eq.ll")
		src := `define Equatable interface [
	fake: fn(self) bool
]
const same[T: Equatable] = fn(a: T, b: T) bool: a == b
bind main = fn(): {}
`
		rep := diag.NewReporter()
		sema.CheckWithOptions(sema.CheckOptions{
			EntryPath:   p,
			SrcOverride: src,
			ProjectRoot: root,
		}, rep)
		if !rep.HasErrors() {
			t.Fatalf("H9: expected error when using == on T constrained by user-defined Equatable")
		}
	})

	// H10: Cross-package @derive on generic struct with Self-returning method.
	t.Run("H10_cross_pkg_derive_generic_self", func(t *testing.T) {
		ws := t.TempDir()
		libDir := filepath.Join(ws, "lib")
		if err := os.MkdirAll(libDir, 0o755); err != nil {
			t.Fatal(err)
		}
		libSrc := `@derive(Copyable, Equatable)
define Wrap[T] struct [
	val: T,
]
`
		if err := os.WriteFile(filepath.Join(libDir, "lib.ll"), []byte(libSrc), 0o644); err != nil {
			t.Fatal(err)
		}
		mainPath := filepath.Join(ws, "main.ll")
		mainSrc := `import "./lib"

bind main = fn(): {
	let a = lib.Wrap[int][val: 1]
	let b = a.copy()
	assert(a == b)
}
`
		rep := diag.NewReporter()
		sema.CheckWithOptions(sema.CheckOptions{
			EntryPath:   mainPath,
			SrcOverride: mainSrc,
			ProjectRoot: root,
		}, rep)
		if rep.HasErrors() {
			t.Fatalf("H10: unexpected errors: %v", rep.Diagnostics())
		}
	})

	// H11 & M10: expand.go substitutes generic type params in body and expands collecting comptime for + multi-case comptime match.
	t.Run("H11_M10_expand_generics_and_comptime_for_match", func(t *testing.T) {
		ws := t.TempDir()
		p := filepath.Join(ws, "exp.ll")
		src := `const ITEMS = [1, 2, 3]
const SEL = 2

const make_pair[T] = fn(x: T) [T]: {
	let out: [T] = []
	out.push(x)
	out
}

bind main = fn(): {
	let xs = make_pair[int](9)
	let ys = comptime for(n in ITEMS) [int]: n * 10
	let tag = comptime match(SEL):
		when 1, 2: "one_or_two"
		default: "other"
	println("${xs.len()}:${ys.len()}:$tag")
}
`
		rep := diag.NewReporter()
		prog := sema.CheckWithOptions(sema.CheckOptions{
			EntryPath:   p,
			SrcOverride: src,
			ProjectRoot: root,
		}, rep)
		if rep.HasErrors() {
			t.Fatalf("unexpected sema errors: %v", rep.Diagnostics())
		}
		expAST := sema.ExpandModuleAST(prog, prog.EntryMod)
		expanded := format.FormatAST(src, expAST, nil, format.DefaultOptions())
		// H11: Specialized make_pair__ll_int must have [int] instead of [T].
		specIdx := strings.Index(expanded, "const make_pair__")
		if specIdx < 0 {
			t.Fatalf("H11: missing specialized make_pair in expanded output:\n%s", expanded)
		}
		specBody := expanded[specIdx:]
		if !strings.Contains(specBody, "let out: [int]") || strings.Contains(specBody, "let out: [T]") {
			t.Fatalf("H11: ExpandFile left un-substituted [T] in specialized body:\n%s", specBody)
		}
		// M10: Collecting comptime for & multi-case comptime match must be expanded.
		if strings.Contains(expanded, "comptime for") {
			t.Fatalf("M10: ExpandFile left unexpanded `comptime for`:\n%s", expanded)
		}
		if strings.Contains(expanded, "comptime match") {
			t.Fatalf("M10: ExpandFile left unexpanded multi-case `comptime match`:\n%s", expanded)
		}
		if !strings.Contains(expanded, `"one_or_two"`) {
			t.Fatalf("M10: expected expanded multi-case match value \"one_or_two\":\n%s", expanded)
		}
	})

	// M6: validateCrossVal must reject empty List[CustomDrop] crossing comptime -> runtime.
	t.Run("M6_validate_cross_empty_list_custom_drop", func(t *testing.T) {
		ws := t.TempDir()
		p := filepath.Join(ws, "m6.ll")
		src := `define Res struct [ id: int ]
const Res.drop = fn(&self): {}
const BAD: [Res] = comptime { let v: [Res] = []; v }
bind main = fn(): { let _ = BAD.len() }
`
		rep := diag.NewReporter()
		sema.CheckWithOptions(sema.CheckOptions{
			EntryPath:   p,
			SrcOverride: src,
			ProjectRoot: root,
		}, rep)
		if !rep.HasErrors() {
			t.Fatalf("M6: expected error when empty [Res] with custom Drop crosses comptime->runtime")
		}
	})

	// M9: Distinct with custom Drop runs Distinct.drop then underlying Inner.drop cleanly at comptime.
	t.Run("M9_distinct_custom_drop", func(t *testing.T) {
		ws := t.TempDir()
		p := filepath.Join(ws, "m9.ll")
		src := `define Inner struct [ x: int ]
const Inner.drop = fn(&self): {
	assert(self.x == 7, "Inner.drop receives underlying value")
}
define Outer Inner
const Outer.drop = fn(&self): {
	assert(self.underlying().x == 7, "Outer.drop runs before Inner.drop")
}
const CHECK = comptime {
	{
		let o = Outer(Inner[x: 7])
		let _ = o.underlying().x
	}
	true
}
bind main = fn(): assert(CHECK)
`
		rep := diag.NewReporter()
		prog := sema.CheckWithOptions(sema.CheckOptions{
			EntryPath:   p,
			SrcOverride: src,
			ProjectRoot: root,
		}, rep)
		if rep.HasErrors() {
			t.Fatalf("M9: unexpected errors: %v", rep.Diagnostics())
		}
		if sym := prog.EntryMod.Symbols["CHECK"]; sym == nil || sym.ConstVal == nil {
			t.Fatalf("M9: expected CHECK to evaluate cleanly")
		}
	})
}
