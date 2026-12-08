package format_test

import (
	"testing"

	"lowlight/internal/format"
	"lowlight/internal/fuzzseed"
)

// FuzzFormat checks that formatting never panics and is idempotent on input
// that parses: format(format(src)) == format(src).
func FuzzFormat(f *testing.F) {
	fuzzseed.AddCorpus(f, []string{""}, "std", "examples")
	opts := format.DefaultOptions()
	f.Fuzz(func(t *testing.T, src string) {
		once, err := format.Format("fuzz.ll", src, opts)
		if err != nil {
			return
		}
		twice, err := format.Format("fuzz.ll", once, opts)
		if err != nil {
			t.Fatalf("formatted output no longer parses: %v\n--- input ---\n%s\n--- formatted ---\n%s", err, src, once)
		}
		if twice != once {
			t.Fatalf("format is not idempotent\n--- input ---\n%s\n--- once ---\n%s\n--- twice ---\n%s", src, once, twice)
		}
	})
}
