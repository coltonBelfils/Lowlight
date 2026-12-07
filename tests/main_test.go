package tests

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// TestMain points every compile in this package at one build cache. It persists between runs,
// so they start warm, and it is separate from ~/.lowlight/cache, so test objects don't push a
// developer's own builds out of it. Set LOWLIGHT_CACHE to use another directory. Tests about
// caching itself, and lowlight.toml projects, still use their own.
func TestMain(m *testing.M) {
	if os.Getenv("LOWLIGHT_CACHE") == "" {
		base, err := os.UserCacheDir()
		if err != nil {
			base = os.TempDir()
		}
		if err := os.Setenv("LOWLIGHT_CACHE", filepath.Join(base, "lowlight-tests")); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	os.Exit(m.Run())
}
