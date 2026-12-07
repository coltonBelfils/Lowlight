package docgen_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"lowlight/internal/ast"
	"lowlight/internal/diag"
	"lowlight/internal/docgen"
	"lowlight/internal/parser"
)

// LOW-426: without checked decls, the panics lint still looks inside top-level `comptime if`.
func TestLintPanicsWalksTopComptimeIfFallback(t *testing.T) {
	src := "comptime if(true): {\n\t// Explodes.\n\tbind boom = fn() int: panic(\"no\")\n} else: {\n\t// Also explodes.\n\tbind boom2 = fn() int: panic(\"no\")\n}\n"
	f := parser.ParseFile("/x/m.ll", src, diag.NewReporter())
	idx := &docgen.SymbolIndex{ModFiles: map[string]*ast.File{"/x/m.ll": f}, ActiveDecls: map[string][]ast.Decl{}}
	got := idx.LintPanics(nil)
	names := map[string]bool{}
	for _, m := range got {
		names[m.ItemName] = true
	}
	if !names["boom"] || !names["boom2"] {
		t.Fatalf("expected boom and boom2 flagged, got %+v", got)
	}
}

// LOW-425: summaries are cut on a UTF-8 character boundary.
func TestTruncateSummaryKeepsUTF8Valid(t *testing.T) {
	s := strings.Repeat("a", 156) + "€€€€€€€€"
	got := docgen.TruncateSummary(s, 160)
	if !utf8.ValidString(got) || len(got) > 160 || !strings.HasSuffix(got, "...") {
		t.Fatalf("bad truncation %q (len %d)", got, len(got))
	}
	if docgen.TruncateSummary("short", 160) != "short" {
		t.Fatal("short string changed")
	}
}
