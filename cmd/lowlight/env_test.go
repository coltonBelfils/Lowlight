package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lowlight/internal/manifest"
)

func fakeStd(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "core"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "core", "core.ll"), []byte("// fake std\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func envJSON(t *testing.T, args ...string) (envInfo, int) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := runEnv(append([]string{"--json"}, args...), &out, &errOut)
	var info envInfo
	if err := json.Unmarshal(out.Bytes(), &info); err != nil {
		t.Fatalf("bad json (%v): %s %s", err, out.String(), errOut.String())
	}
	return info, code
}

func realPath(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// LOW-271: `lowlight env` reports which std a build uses and why, for every lookup step;
// a std/ on disk always wins over the embedded one.
func TestEnvStdPrecedence(t *testing.T) {
	repoStd, err := filepath.Abs(filepath.Join("..", "..", "std"))
	if err != nil {
		t.Fatal(err)
	}
	cache := t.TempDir()
	t.Setenv("LOWLIGHT_CACHE", cache)
	t.Setenv("LOWLIGHT_STD", "")
	t.Setenv("LOWLIGHT_ROOT", "")
	wd, _ := os.Getwd()
	t.Cleanup(func() { _ = os.Chdir(wd) })

	bare := t.TempDir()
	proj := t.TempDir()
	fakeStd(t, filepath.Join(proj, "std"))
	src := filepath.Join(proj, "app", "src")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. Nothing on disk: the embedded std, extracted into the cache.
	if err := os.Chdir(bare); err != nil {
		t.Fatal(err)
	}
	info, code := envJSON(t, bare)
	if code != 0 || info.StdSource != string(manifest.StdFromEmbedded) || !strings.HasPrefix(info.StdDir, filepath.Join(cache, "std")) {
		t.Fatalf("no std on disk: code=%d %+v", code, info)
	}
	if info.StdMatchesEmbedded != nil || len(info.EmbeddedHash) != 64 || info.EmbeddedFiles == 0 {
		t.Fatalf("embedded std info: %+v", info)
	}

	// 2. Searching up from the source finds the project's std (which is not the embedded one).
	info, _ = envJSON(t, src)
	if info.StdSource != string(manifest.StdFromSearch) || realPath(t, info.StdDir) != realPath(t, filepath.Join(proj, "std")) {
		t.Fatalf("search from source: %+v", info)
	}
	if info.StdMatchesEmbedded == nil || *info.StdMatchesEmbedded {
		t.Fatalf("a fake std must be reported as differing from the embedded std: %+v", info)
	}

	// 3. Searching up from the working directory, when the source has no std above it.
	if err := os.Chdir(src); err != nil {
		t.Fatal(err)
	}
	info, _ = envJSON(t, bare)
	if info.StdSource != string(manifest.StdFromCwd) || realPath(t, info.StdDir) != realPath(t, filepath.Join(proj, "std")) {
		t.Fatalf("search from cwd: %+v", info)
	}

	// 4. The repo checkout's std is identical to the embedded one.
	info, _ = envJSON(t, wd)
	if realPath(t, info.StdDir) != realPath(t, repoStd) || info.StdMatchesEmbedded == nil || !*info.StdMatchesEmbedded {
		t.Fatalf("repo checkout: %+v", info)
	}

	// 5. LOWLIGHT_ROOT beats searching; LOWLIGHT_STD beats LOWLIGHT_ROOT.
	root := t.TempDir()
	fakeStd(t, filepath.Join(root, "std"))
	t.Setenv("LOWLIGHT_ROOT", root)
	info, _ = envJSON(t, src)
	if info.StdSource != string(manifest.StdFromEnvRoot) || info.StdDir != filepath.Join(root, "std") {
		t.Fatalf("LOWLIGHT_ROOT: %+v", info)
	}
	envStd := fakeStd(t, filepath.Join(t.TempDir(), "mystd"))
	t.Setenv("LOWLIGHT_STD", envStd)
	info, _ = envJSON(t, src)
	if info.StdSource != string(manifest.StdFromEnvStd) || info.StdDir != envStd || len(info.Warnings) != 0 {
		t.Fatalf("LOWLIGHT_STD: %+v", info)
	}

	// 6. Unusable variables are skipped by the lookup and called out by env.
	t.Setenv("LOWLIGHT_STD", filepath.Join(bare, "nope"))
	t.Setenv("LOWLIGHT_ROOT", bare)
	info, _ = envJSON(t, src)
	if info.StdSource != string(manifest.StdFromSearch) || len(info.Warnings) != 2 {
		t.Fatalf("bad env vars should warn and fall through: %+v", info)
	}

	// Plain-text output names the source.
	var out bytes.Buffer
	if code := runEnv([]string{src}, &out, &out); code != 0 || !strings.Contains(out.String(), "std source:        search up from the source") {
		t.Fatalf("text output (code %d):\n%s", code, out.String())
	}
}
