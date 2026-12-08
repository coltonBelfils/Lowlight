package stdembed

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestEmbeddedStdHasCore(t *testing.T) {
	have := map[string]bool{}
	for _, f := range Files() {
		have[f] = true
		if filepath.Ext(f) != ".ll" {
			t.Fatalf("non-.ll file embedded: %s", f)
		}
	}
	for _, want := range []string{"core/core.ll", "core/list.ll", "core/set.ll", "core/map.ll"} {
		if !have[want] {
			t.Fatalf("embedded std is missing %s", want)
		}
	}
}

// The embedded tree must match the std/ checkout this binary was built from.
func TestEmbeddedStdMatchesCheckout(t *testing.T) {
	for _, f := range Files() {
		want, err := os.ReadFile(filepath.Join("..", "..", "std", filepath.FromSlash(f)))
		if err != nil {
			t.Fatal(err)
		}
		dir, err := Dir(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(f)))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != string(want) {
			t.Fatalf("%s differs from the checkout", f)
		}
		return // one extraction is enough; the hash test covers the rest
	}
}

func TestExtractReuseAndRepair(t *testing.T) {
	root := t.TempDir()
	hash, err := Hash()
	if err != nil || len(hash) != 64 {
		t.Fatalf("Hash() = %q, %v", hash, err)
	}
	dir, err := Dir(root)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(dir) != hash[:16] || filepath.Dir(dir) != filepath.Join(root, "std") {
		t.Fatalf("unexpected extraction dir %s", dir)
	}
	if _, err := os.Stat(filepath.Join(dir, "core", "core.ll")); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(dir); err != nil || st.Mode().Perm() != 0o755 {
		t.Fatalf("extraction dir mode = %v, %v", st.Mode().Perm(), err)
	}

	// Reuse: a complete tree is returned as is.
	sentinel := filepath.Join(dir, "sentinel")
	if err := os.WriteFile(sentinel, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if again, err := Dir(root); err != nil || again != dir {
		t.Fatalf("second Dir() = %q, %v", again, err)
	}
	if _, err := os.Stat(sentinel); err != nil {
		t.Fatal("complete tree was re-extracted")
	}

	// Repair: a tree without a valid marker (interrupted or older) is replaced.
	if err := os.Chmod(filepath.Join(dir, markerName), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, markerName), []byte("bogus\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if again, err := Dir(root); err != nil || again != dir {
		t.Fatalf("repair Dir() = %q, %v", again, err)
	}
	if _, err := os.Stat(sentinel); !os.IsNotExist(err) {
		t.Fatal("incomplete tree was not replaced")
	}
	if !complete(dir, hash) {
		t.Fatal("repaired tree has no valid marker")
	}
}

func TestExtractConcurrent(t *testing.T) {
	root := t.TempDir()
	var wg sync.WaitGroup
	dirs := make([]string, 8)
	errs := make([]error, 8)
	for i := range dirs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			dirs[i], errs[i] = Dir(root)
		}(i)
	}
	wg.Wait()
	for i := range dirs {
		if errs[i] != nil || dirs[i] != dirs[0] {
			t.Fatalf("worker %d: %q, %v", i, dirs[i], errs[i])
		}
	}
	entries, err := os.ReadDir(filepath.Join(root, "std"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected one tree and no leftover temp dirs, got %d entries", len(entries))
	}
}
