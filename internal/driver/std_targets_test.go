package driver

import (
	"os"
	"path/filepath"
	"testing"
)

// TestStdChecksOnEveryTarget checks each std package, with and without its tests, for all of
// CanonicalTargets. A build only checks the branches of `comptime if(comp.TARGET...)` for its own
// target, so without this a change made on a Mac can break Linux and Windows unseen.
func TestStdChecksOnEveryTarget(t *testing.T) {
	std, err := filepath.Abs(filepath.Join("..", "..", "std"))
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(std)
	if err != nil {
		t.Fatal(err)
	}
	packages := 0
	for _, e := range entries {
		// std/json is being rewritten by hand; see the note in the Makefile.
		if !e.IsDir() || e.Name() == "json" {
			continue
		}
		packages++
		for _, tests := range []bool{false, true} {
			name := e.Name()
			if tests {
				name += " with tests"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				if _, err := CheckAllTargets(Options{EntryPath: filepath.Join(std, e.Name()), TestMode: tests}); err != nil {
					t.Error(err)
				}
			})
		}
	}
	if packages < 20 {
		t.Errorf("found only %d packages in %s", packages, std)
	}
}
