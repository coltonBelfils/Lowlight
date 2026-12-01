package ir

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lowlight/internal/ast"
	"lowlight/internal/diag"
	"lowlight/internal/sema"
)

func TestFormatSpanPosRelativeAndFallback(t *testing.T) {
	origWd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	defer func() { _ = os.Chdir(origWd) }()

	wsDir := t.TempDir()
	subDir := filepath.Join(wsDir, "pkg", "sub")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	insideFile := filepath.Join(subDir, "json.ll")
	if err := os.WriteFile(insideFile, []byte(""), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	if err := os.Chdir(wsDir); err != nil {
		t.Fatalf("chdir: %v", err)
	}

	exprInside := &ast.IdentExpr{
		Name: "x",
		Span: diag.Span{Start: diag.Pos{File: insideFile, Line: 541, Col: 2}},
	}
	file, line, col := formatSpanPos(exprInside)
	if file != "pkg/sub/json.ll" || line != 541 || col != 2 {
		t.Fatalf("inside workspace: got (%q, %d, %d), want (%q, 541, 2)", file, line, col, "pkg/sub/json.ll")
	}

	outsideFile := filepath.Join(t.TempDir(), "external.ll")
	exprOutside := &ast.IdentExpr{
		Name: "y",
		Span: diag.Span{Start: diag.Pos{File: outsideFile, Line: 12, Col: 7}},
	}
	fileOut, lineOut, colOut := formatSpanPos(exprOutside)
	if fileOut != "external.ll" || lineOut != 12 || colOut != 7 {
		t.Fatalf("outside workspace: got (%q, %d, %d), want (%q, 12, 7)", fileOut, lineOut, colOut, "external.ll")
	}

	exprRel := &ast.IdentExpr{
		Name: "z",
		Span: diag.Span{Start: diag.Pos{File: "a\\b\\c.ll", Line: 3, Col: 4}},
	}
	if runtimeFile, _, _ := formatSpanPos(exprRel); runtimeFile == "" {
		t.Fatalf("expected non-empty path for relative input")
	}
}

func TestAsVariantOptional(t *testing.T) {
	checkSrc := func(src string) (*sema.CheckedProgram, *diag.Reporter) {
		rep := diag.NewReporter()
		prog := sema.Check("as_variant_opt.ll", src, "", rep)
		return prog, rep
	}

	// 1. Standalone as_variant on an optional payload variant must be rejected by sema
	// because ?(?T) flattens to ?T.
	_, badRep := checkSrc(`
define Box enum [Empty, Maybe: ?int]
bind f = fn(b: Box) ?int: b.as_variant(comp.variants_of[Box]()[1])
`)
	if !badRep.HasErrors() {
		t.Fatalf("expected standalone as_variant on optional payload to fail sema")
	}
	foundErr := false
	for _, d := range badRep.Diagnostics() {
		if d.Severity == diag.Error && strings.Contains(d.Message, "optional payload") {
			foundErr = true
			break
		}
	}
	if !foundErr {
		t.Fatalf("expected optional payload error, got: %+v", badRep.Diagnostics())
	}

	// 2. Conditional unwrap `if (b.as_variant(vr) as p):` lowers cleanly via tag equality without flattening.
	prog, rep := checkSrc(`
define Box enum [Empty, Maybe: ?int]
bind inspect = fn(b: Box) int: {
	if (b.as_variant(comp.variants_of[Box]()[1]) as p?): p? ?? -1
	else: -999
}
`)
	if rep.HasErrors() {
		t.Fatalf("unexpected sema errors: %+v", rep.Diagnostics())
	}
	irp := Lower(prog, false, false)
	if irp == nil || len(irp.Funcs) == 0 {
		t.Fatalf("expected lowered IR functions")
	}
}
