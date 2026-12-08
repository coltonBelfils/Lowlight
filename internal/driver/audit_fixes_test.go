package driver

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// LOW-406: a child killed by a signal must not crash the driver when stderr is nil.
func TestSignalExitWithNilStderr(t *testing.T) {
	tmpDir := t.TempDir()
	src := "extern \"stdlib.h\"\nextern abort: fn()\n\nbind main = fn(): {\n\tunsafe { abort() }\n}\n"
	mainFile := filepath.Join(tmpDir, "sig.ll")
	if err := os.WriteFile(mainFile, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, err := Run(Options{EntryPath: mainFile}, nil, nil, nil); err != nil || code <= 128 {
		t.Fatalf("Run: code=%d err=%v, want a signal exit code", code, err)
	}

	testDir := filepath.Join(tmpDir, "pkg")
	if err := os.MkdirAll(testDir, 0o755); err != nil {
		t.Fatal(err)
	}
	testSrc := "extern \"stdlib.h\"\nextern abort: fn()\n\n@test(\"aborts\")\nbind test_aborts = fn(): {\n\tunsafe { abort() }\n}\n"
	testFile := filepath.Join(testDir, "sig_test.ll")
	if err := os.WriteFile(testFile, []byte(testSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, err := runSingleTest(Options{EntryPath: testFile}, nil, nil); err != nil || code <= 128 {
		t.Fatalf("runSingleTest: code=%d err=%v, want a signal exit code", code, err)
	}
}

func writeManifest(t *testing.T, dir, src string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lowlight.toml"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.ll"), []byte("bind main = fn(): println(\"hi\")\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// LOW-410: a member's `[build].release = false` beats the workspace root's `release = true`.
// LOW-411: --native is rejected when the manifest sets a cross target.
func TestManifestBuildDefaultsPrecedence(t *testing.T) {
	ws := t.TempDir()
	writeManifest(t, ws, "[workspace]\nmembers = [\"app\", \"cross\"]\n\n[build]\nrelease = true\n")
	app := filepath.Join(ws, "app")
	writeManifest(t, app, "[package]\nname = \"app\"\nversion = \"0.1.0\"\n\n[build]\nrelease = false\n")
	cross := filepath.Join(ws, "cross")
	writeManifest(t, cross, "[package]\nname = \"cross\"\nversion = \"0.1.0\"\n\n[build]\ntarget = \"x86_64-unknown-linux-gnu\"\n")
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("LOWLIGHT_ROOT", repoRoot)

	opts, _, err := ResolveOptions(Options{EntryPath: filepath.Join(app, "main.ll")})
	if err != nil {
		t.Fatalf("ResolveOptions app: %v", err)
	}
	if opts.Release {
		t.Fatal("member release = false was overridden by the workspace's release = true")
	}

	if _, _, err := ResolveOptions(Options{EntryPath: filepath.Join(cross, "main.ll"), Native: true}); err == nil || !strings.Contains(err.Error(), "--native") {
		t.Fatalf("expected --native to be rejected with a manifest target, got %v", err)
	}
	if _, _, err := ResolveOptions(Options{EntryPath: filepath.Join(cross, "main.ll")}); err != nil {
		t.Fatalf("ResolveOptions cross without --native: %v", err)
	}
}
