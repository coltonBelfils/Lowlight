// Package debugger finds and sets up lldb for Lowlight programs.
package debugger

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
)

//go:embed lowlight_lldb.py
var formatters []byte

// Formatters writes the lldb module that shows Lowlight values to the cache and returns its path.
func Formatters(cacheRoot string) (string, error) {
	sum := sha256.Sum256(formatters)
	dir := filepath.Join(cacheRoot, "lldb", hex.EncodeToString(sum[:8]))
	path := filepath.Join(dir, "lowlight_lldb.py")
	if got, err := os.ReadFile(path); err == nil && string(got) == string(formatters) {
		return path, nil
	}
	if err := writeFormatters(dir, path); err != nil {
		return "", fmt.Errorf("lldb formatters: %w", err)
	}
	return path, nil
}

// writeFormatters replaces path in one step, so another process never reads half a file.
func writeFormatters(dir, path string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".extract-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op once renamed
	_, err = tmp.Write(formatters)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
