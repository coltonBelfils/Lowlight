package parser_test

import (
	"testing"

	"lowlight/internal/diag"
	"lowlight/internal/fuzzseed"
	"lowlight/internal/parser"
)

// FuzzParser checks that parsing arbitrary input never panics.
func FuzzParser(f *testing.F) {
	fuzzseed.AddCorpus(f, []string{"", "fn", "define", "define X struct [", "fn main() {", "match x {"}, "std", "examples")
	f.Fuzz(func(t *testing.T, src string) {
		rep := diag.NewReporter()
		_ = parser.ParseFile("fuzz.ll", src, rep)
		rep2 := diag.NewReporter()
		_, _ = parser.ParseFileWithComments("fuzz.ll", src, rep2)
	})
}
