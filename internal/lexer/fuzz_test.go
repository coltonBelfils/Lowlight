package lexer_test

import (
	"testing"

	"lowlight/internal/diag"
	"lowlight/internal/fuzzseed"
	"lowlight/internal/lexer"
)

// FuzzLexer checks that lexing arbitrary input never panics.
func FuzzLexer(f *testing.F) {
	fuzzseed.AddCorpus(f, []string{"", "\"", "'", "/*", "0x", "1e", "\"\\u{", "[(", ")]"}, "std", "examples")
	f.Fuzz(func(t *testing.T, src string) {
		rep := diag.NewReporter()
		_ = lexer.Lex("fuzz.ll", src, rep)
		rep2 := diag.NewReporter()
		_, _ = lexer.LexWithComments("fuzz.ll", src, rep2)
	})
}
