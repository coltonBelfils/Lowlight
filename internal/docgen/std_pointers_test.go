package docgen_test

import (
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	"lowlight/internal/docgen"
)

// Only std/raw has raw pointers in its public API. The rest of std takes and returns values, slices
// and references, except for the hooks the compiler calls through a pointer.
func TestStdHasNoPublicPointers(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	allowed := []string{
		// The hooks of a lock block.
		"Lockable.acquire", "SharedLockable.acquire_shared", "Mutex.acquire", "RwLock.acquire", "RwLock.acquire_shared",
		"Pointer.target", "Ref.target", // how `*r` finds its value
		// Fields that should be private (LOW-770).
		"List.data", "Array.data", "Map.buckets", "Map.entries", "Set.buckets", "Set.entries",
	}
	ptr := regexp.MustCompile(`\bPtr\[|\braw\.(Cell|Buffer|Lock|Condvar|WaitList)\b`)
	raw := filepath.Join(root, "std", "raw")
	ld, err := docgen.Load([]string{filepath.Join(root, "std")}, root)
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, e := range ld.Index.SortedEntries() {
		if filepath.Dir(e.FilePath) == raw || e.Signature == "" {
			continue
		}
		seen++
		if ptr.MatchString(e.Signature) && !slices.Contains(allowed, e.FullName) {
			t.Errorf("%s:%d: %s has a raw pointer in its public signature: %s", e.FilePath, e.Line, e.FullName, e.Signature)
		}
	}
	if seen < 1000 {
		t.Fatalf("only %d signatures found in std", seen)
	}
}
