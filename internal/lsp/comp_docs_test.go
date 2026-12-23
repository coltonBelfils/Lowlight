package lsp_test

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	"lowlight/internal/ast"
	"lowlight/internal/diag"
	"lowlight/internal/lsp"
	"lowlight/internal/parser"
)

var (
	docField   = regexp.MustCompile("`([a-z_]+\\??): ")
	docVariant = regexp.MustCompile("`([a-z0-9_]+)`")
)

// What the editor says about the types of `comp` lists the members that std/core/comp.ll declares.
func TestCompDocsMatchStd(t *testing.T) {
	path := filepath.Join(repoRoot(t), "std", "core", "comp.ll")
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	rep := diag.NewReporter()
	file := parser.ParseFile(path, string(src), rep)
	if rep.HasErrors() {
		t.Fatal(rep.Format())
	}
	for _, d := range file.Decls {
		var name string
		var want []string
		found := docField
		switch v := d.(type) {
		case *ast.StructDecl:
			name = v.Name
			for _, f := range v.Fields {
				want = append(want, f.Name)
			}
		case *ast.EnumDecl:
			name, found = v.Name, docVariant
			for _, ev := range v.Variants {
				want = append(want, ev.Name)
			}
		default:
			continue
		}
		doc := lsp.LookupBuiltinTypeDoc("comp." + name)
		if doc == nil {
			t.Errorf("comp.%s has no description", name)
			continue
		}
		var got []string
		for _, m := range found.FindAllStringSubmatch(doc.Summary, -1) {
			got = append(got, m[1])
		}
		if !slices.Equal(got, want) {
			t.Errorf("comp.%s lists\n%q, but std/core/comp.ll declares\n%q", name, got, want)
		}
	}
}
