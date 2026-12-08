// Package fuzzseed loads Lowlight sources from the repository's std/ and
// examples/ trees to seed Go fuzz targets.
package fuzzseed

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// MaxSeedBytes caps the size of a single seed file so fuzz iterations stay fast.
const MaxSeedBytes = 64 << 10

// RepoRoot returns the repository root, derived from this file's location.
func RepoRoot() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return "."
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
}

// Sources returns the contents of every .ll file under the given repo-relative
// directories, skipping files larger than MaxSeedBytes. Missing directories
// are ignored.
func Sources(dirs ...string) []string {
	root := RepoRoot()
	var out []string
	for _, d := range dirs {
		_ = filepath.WalkDir(filepath.Join(root, d), func(path string, e fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if e.IsDir() {
				if name := e.Name(); name == "build" || strings.HasPrefix(name, ".") && path != filepath.Join(root, d) {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".ll") {
				return nil
			}
			if info, err := e.Info(); err != nil || info.Size() > MaxSeedBytes {
				return nil
			}
			if b, err := os.ReadFile(path); err == nil {
				out = append(out, string(b))
			}
			return nil
		})
	}
	return out
}

// AddCorpus adds every source under dirs (plus extra) to f's seed corpus.
func AddCorpus(f *testing.F, extra []string, dirs ...string) {
	for _, s := range extra {
		f.Add(s)
	}
	for _, s := range Sources(dirs...) {
		f.Add(s)
	}
}
