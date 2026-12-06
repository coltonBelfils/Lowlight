package sema_test

import (
	"path/filepath"
	"testing"

	"lowlight/internal/diag"
	"lowlight/internal/fuzzseed"
	"lowlight/internal/sema"
)

var semaFuzzExtra = []string{
	"",
	"fn main() {}",
	"fn main() { let x = 1\n x = 2 }",
	"define P struct [ x: int ]\nfn main() { let p = P[x: 1] }",
	"define E enum [ a, b(int) ]\nfn main() { match E.a { when a: {} } }",
}

// FuzzCheck checks that strict semantic analysis never panics.
func FuzzCheck(f *testing.F) {
	fuzzseed.AddCorpus(f, semaFuzzExtra, "examples")
	dir := f.TempDir()
	path := filepath.Join(dir, "fuzz.ll")
	f.Fuzz(func(t *testing.T, src string) {
		rep := diag.NewReporter()
		_ = sema.Check(path, src, dir, rep)
	})
}

// FuzzCheckForIDE checks that tolerant IDE analysis never panics.
func FuzzCheckForIDE(f *testing.F) {
	fuzzseed.AddCorpus(f, semaFuzzExtra, "examples")
	dir := f.TempDir()
	path := filepath.Join(dir, "fuzz.ll")
	f.Fuzz(func(t *testing.T, src string) {
		rep := diag.NewReporter()
		_ = sema.CheckForIDE(path, map[string]string{path: src}, dir, rep)
	})
}
