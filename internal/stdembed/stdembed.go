// Package stdembed extracts the standard library embedded in the lowlight binary into a
// content-addressed cache directory, so a binary works without a std/ checkout and always
// uses exactly the std it was built with.
package stdembed

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	lowlight "lowlight"
)

// markerName is written last into an extracted tree; a directory without it (or with a
// different hash in it) is incomplete and is never used.
const markerName = ".lowlight-std-hash"

var (
	once     sync.Once
	srcFS    fs.FS    = lowlight.StdFS
	files    []string // slash paths relative to std/, sorted
	treeHash string
	initErr  error
)

func load() {
	sub, err := fs.Sub(srcFS, "std")
	if err != nil {
		initErr = err
		return
	}
	srcFS = sub
	treeHash, files, initErr = hashTree(srcFS)
}

// hashTree is the content hash both of the embedded tree and of a std/ on disk: SHA-256 over
// the sorted .ll paths (slash-separated, relative to the std root) and their contents.
func hashTree(fsys fs.FS) (string, []string, error) {
	var paths []string
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && p != "." && strings.HasPrefix(d.Name(), ".") {
			return fs.SkipDir
		}
		if !d.IsDir() && strings.HasSuffix(p, ".ll") && !strings.HasPrefix(d.Name(), ".") {
			paths = append(paths, p)
		}
		return nil
	})
	if err != nil {
		return "", nil, err
	}
	sort.Strings(paths)
	h := sha256.New()
	for _, p := range paths {
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			return "", nil, err
		}
		fmt.Fprintf(h, "%s\x00%d\x00", p, len(data))
		h.Write(data)
	}
	return hex.EncodeToString(h.Sum(nil)), paths, nil
}

// HashDir hashes a std/ directory on disk the same way as Hash, so a checkout can be
// compared with the embedded std.
func HashDir(dir string) (string, error) {
	h, _, err := hashTree(os.DirFS(dir))
	return h, err
}

// Hash returns the SHA-256 of the embedded std tree (paths and contents of its .ll files).
func Hash() (string, error) {
	once.Do(load)
	return treeHash, initErr
}

// Dir returns `<cacheRoot>/std/<hash prefix>`, extracting the embedded std there first if
// needed. It is safe to call from concurrent processes: each extracts into its own temp
// directory and renames it into place; a loser of the race uses the winner's tree.
func Dir(cacheRoot string) (string, error) {
	hash, err := Hash()
	if err != nil {
		return "", fmt.Errorf("embedded std: %w", err)
	}
	if len(files) == 0 {
		return "", fmt.Errorf("embedded std is empty")
	}
	parent := filepath.Join(cacheRoot, "std")
	dir := filepath.Join(parent, hash[:16])
	if complete(dir, hash) {
		return dir, nil
	}
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return "", fmt.Errorf("embedded std: %w", err)
	}
	tmp, err := os.MkdirTemp(parent, ".extract-")
	if err != nil {
		return "", fmt.Errorf("embedded std: %w", err)
	}
	defer os.RemoveAll(tmp) // no-op once renamed
	for _, p := range files {
		data, err := fs.ReadFile(srcFS, p)
		if err != nil {
			return "", fmt.Errorf("embedded std: %w", err)
		}
		dst := filepath.Join(tmp, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return "", fmt.Errorf("embedded std: %w", err)
		}
		// Read-only: this is a cache of the toolchain's std, not a place to edit it.
		if err := os.WriteFile(dst, data, 0o444); err != nil {
			return "", fmt.Errorf("embedded std: %w", err)
		}
	}
	if err := os.WriteFile(filepath.Join(tmp, markerName), []byte(hash+"\n"), 0o444); err != nil {
		return "", fmt.Errorf("embedded std: %w", err)
	}
	if err := os.Chmod(tmp, 0o755); err != nil { // MkdirTemp creates 0700
		return "", fmt.Errorf("embedded std: %w", err)
	}
	if err := os.Rename(tmp, dir); err != nil {
		if complete(dir, hash) {
			return dir, nil // another process won the race
		}
		// A stale or partial directory (e.g. from an interrupted older layout): replace it.
		if rmErr := os.RemoveAll(dir); rmErr != nil {
			return "", fmt.Errorf("embedded std: %w", err)
		}
		if err := os.Rename(tmp, dir); err != nil {
			if complete(dir, hash) {
				return dir, nil
			}
			return "", fmt.Errorf("embedded std: %w", err)
		}
	}
	return dir, nil
}

func complete(dir, hash string) bool {
	data, err := os.ReadFile(filepath.Join(dir, markerName))
	return err == nil && strings.TrimSpace(string(data)) == hash
}

// Files lists the embedded std files (slash paths relative to std/), for tests and tooling.
func Files() []string {
	once.Do(load)
	return append([]string(nil), files...)
}
