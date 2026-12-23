package tests

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The words that the reference types used to have (design/references.md, section 2). Now a value is
// *scoped to* or *borrowed from* something, and the types are `Ref[T]`, `SliceRef[T]` and `raw.Ptr[T]`.
var oldReferenceWords = regexp.MustCompile("(?i:\\banchor|\\bpinned\\b|\\bpinning\\b|\\btether)|\\b(view|ref|ptr|MutView)\\[|`(view|pin|MutView|addr_of)\\b")

// TestReferenceWordsInMessages looks at every string in the compiler and the language server.
func TestReferenceWordsInMessages(t *testing.T) {
	seen := 0
	for _, dir := range []string{"codegen", "debugger", "diag", "driver", "format", "ir", "lexer", "lsp", "parser", "sema", "types"} {
		err := filepath.WalkDir(filepath.Join("..", "internal", dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}
			ast.Inspect(file, func(n ast.Node) bool {
				lit, ok := n.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				seen++
				text, _ := strconv.Unquote(lit.Value)
				// Older code gets a hint about `pin`.
				if w := oldReferenceWords.FindString(text); w != "" && !strings.HasPrefix(text, "Lowlight has no `pin`") && !strings.HasPrefix(text, "leave out `pin`") {
					t.Errorf("%s: %q uses the old word %q", fset.Position(lit.Pos()), text, w)
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if seen < 1000 {
		t.Fatalf("looked at only %d strings", seen)
	}
}

// TestReferenceWordsInDocs looks at the specification, the guides, the examples and std's comments.
func TestReferenceWordsInDocs(t *testing.T) {
	files := []string{"../SPECIFICATION.md", "../README.md"}
	for _, root := range []string{"../std", "../website", "../examples"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if ext := filepath.Ext(path); err == nil && (ext == ".ll" || ext == ".md") {
				files = append(files, path)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	// About packages, links and files rather than references.
	allowed := regexp.MustCompile(`pinned by content|link or anchor|"anchor"|FD-anchored|inode anchor|only anchor remains|insert anchor|anchor (value )?survived`)
	for _, path := range files {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(b), "\n") {
			if filepath.Ext(path) == ".ll" && !strings.Contains(line, "//") {
				continue // code that uses an old word doesn't compile
			}
			if w := oldReferenceWords.FindString(line); w != "" && !allowed.MatchString(line) {
				t.Errorf("%s:%d uses the old word %q: %s", path, i+1, w, strings.TrimSpace(line))
			}
		}
	}
}
