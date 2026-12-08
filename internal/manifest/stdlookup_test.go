package manifest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFakeStd(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "core"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "core", "core.ll"), []byte("// fake\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// LOW-270: a std/ on disk always wins; the embedded std is used only when none is found.
func TestFindStdDirPrecedence(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("LOWLIGHT_CACHE", cache)
	t.Setenv("LOWLIGHT_ROOT", "")
	t.Setenv("LOWLIGHT_STD", "")
	// Search from somewhere with no std/ above it (the test binary lives in a temp dir too).
	wd, _ := os.Getwd()
	t.Cleanup(func() { _ = os.Chdir(wd) })
	bare := t.TempDir()
	if err := os.Chdir(bare); err != nil {
		t.Fatal(err)
	}

	got := FindStdDir("", bare)
	if !strings.HasPrefix(got, filepath.Join(cache, "std")+string(filepath.Separator)) || !IsStdDir(got) {
		t.Fatalf("no std on disk: want the embedded std under %s, got %s", cache, got)
	}
	if local := FindLocalStdDir("", bare); IsStdDir(local) {
		t.Fatalf("FindLocalStdDir should not use the embedded std, got %s", local)
	}

	proj := t.TempDir()
	writeFakeStd(t, filepath.Join(proj, "std"))
	if got := FindStdDir(proj, bare); got != filepath.Join(proj, "std") {
		t.Fatalf("explicit root std should win over embedded, got %s", got)
	}
	nested := filepath.Join(proj, "app", "src")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := FindStdDir("", nested); got != filepath.Join(proj, "std") {
		t.Fatalf("std found searching up should win over embedded, got %s", got)
	}

	envStd := filepath.Join(t.TempDir(), "mystd")
	writeFakeStd(t, envStd)
	t.Setenv("LOWLIGHT_STD", envStd)
	if got := FindStdDir(proj, nested); got != envStd {
		t.Fatalf("LOWLIGHT_STD should win over everything, got %s", got)
	}
}
