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
// *scoped to* or *borrowed from* something, and its source is *borrowed by* it, not lent to it. The types are
// `Ref[T]`, `SliceRef[T]` and `raw.Ptr[T]`, and what `unsafe` code needs is in std/raw.
var oldReferenceWords = regexp.MustCompile("(?i:\\banchor|\\bpinned\\b|\\bpinning\\b|\\btether)|\\b(view|ref|ptr)\\[|`(view|pin|addr_of)\\b|\\bis (exclusively )?lent to\\b|" +
	"\\b(MutView|RawCell|RawLock|view_from_ptr|ref_from_ptr|str_from_cstr|str_from_raw|raw_strlen|raw_memcmp|fn_from_ptr|alloc_raw|free_raw|realloc_raw|null_ptr|ptr_(add|addr|cast|read|write))\\b|[^w]\\.c_str\\(")

// Uses of these words that are about packages, links, files or C, or that help with older code.
var otherWords = regexp.MustCompile(`pinned by content|(?i)(link|missing|heading|line) (or )?anchor|"anchor"|FD-anchored|inode anchor|only anchor remains|insert anchor|anchor (value )?survived|` +
	"^Lowlight has no `pin`|^leave out `pin`")

// TestReferenceWordsInMessages looks at every string in the compiler and its tools.
func TestReferenceWordsInMessages(t *testing.T) {
	seen := 0
	for _, root := range []string{"../internal", "../cmd"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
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
				if w := oldReferenceWords.FindString(text); w != "" && !otherWords.MatchString(text) {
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

// TestReferenceWordsInDocs looks at the documents, the guides, the examples, the editor plugins and std's comments.
func TestReferenceWordsInDocs(t *testing.T) {
	files := []string{"../SPECIFICATION.md", "../IMPLEMENTATION.md", "../CONVENTIONS.md", "../README.md"}
	for _, root := range []string{"../std", "../website", "../examples", "../editors"} {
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
	for _, path := range files {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(b), "\n") {
			if filepath.Ext(path) == ".ll" && !strings.Contains(line, "//") {
				continue // code that uses an old word doesn't compile
			}
			if w := oldReferenceWords.FindString(line); w != "" && !otherWords.MatchString(line) {
				t.Errorf("%s:%d uses the old word %q: %s", path, i+1, w, strings.TrimSpace(line))
			}
		}
	}
}
