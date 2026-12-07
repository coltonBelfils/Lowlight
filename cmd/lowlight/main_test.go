package main

import (
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"lowlight/internal/driver"
)

func TestNoIncrementalFlag(t *testing.T) {
	opts, _, err := parseCommonFlags([]string{"--no-incremental", "a.ll"}, false, false, false)
	if err != nil {
		t.Fatalf("parseCommonFlags --no-incremental: %v", err)
	}
	if !opts.NoIncremental {
		t.Fatalf("expected parseCommonFlags --no-incremental to set NoIncremental=true")
	}

	optsDef, _, err := parseCommonFlags([]string{"a.ll"}, false, false, false)
	if err != nil {
		t.Fatalf("parseCommonFlags default: %v", err)
	}
	if optsDef.NoIncremental {
		t.Fatalf("expected default NoIncremental=false")
	}

	testOpts, err := parseTestFlags([]string{"--no-incremental", "a.ll"})
	if err != nil {
		t.Fatalf("parseTestFlags --no-incremental: %v", err)
	}
	if !testOpts.NoIncremental {
		t.Fatalf("expected parseTestFlags --no-incremental to set NoIncremental=true")
	}
}

func TestRunForwardFlags(t *testing.T) {
	cases := []struct {
		name     string
		args     []string
		wantPath string
		wantPkg  string
		wantRel  bool
		wantArgs []string
	}{
		{
			name:     "flags after path without --",
			args:     []string{"app.ll", "-flag", "--opt=1", "pos"},
			wantPath: "app.ll",
			wantArgs: []string{"-flag", "--opt=1", "pos"},
		},
		{
			name:     "compiler flag before path then program flag",
			args:     []string{"--release", "app.ll", "-v"},
			wantPath: "app.ll",
			wantRel:  true,
			wantArgs: []string{"-v"},
		},
		{
			name:     "explicit -- separator after path",
			args:     []string{"app.ll", "--", "-v"},
			wantPath: "app.ll",
			wantArgs: []string{"-v"},
		},
		{
			name:     "package flag with explicit --",
			args:     []string{"-p", "app", "--", "-v"},
			wantPkg:  "app",
			wantArgs: []string{"-v"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts, progArgs, err := parseCommonFlags(tc.args, false, true, false)
			if err != nil {
				t.Fatalf("parseCommonFlags(%v): %v", tc.args, err)
			}
			if opts.EntryPath != tc.wantPath || opts.Package != tc.wantPkg || opts.Release != tc.wantRel {
				t.Fatalf("got EntryPath=%q Package=%q Release=%v, want %q/%q/%v",
					opts.EntryPath, opts.Package, opts.Release, tc.wantPath, tc.wantPkg, tc.wantRel)
			}
			if !reflect.DeepEqual(progArgs, tc.wantArgs) {
				t.Fatalf("progArgs = %#v, want %#v", progArgs, tc.wantArgs)
			}
		})
	}
}

func TestFmtDotDir(t *testing.T) {
	tmp := t.TempDir()
	hiddenDir := filepath.Join(tmp, ".hidden")
	subDir := filepath.Join(tmp, "sub")
	if err := os.MkdirAll(hiddenDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}

	unformatted := "bind main = fn(): {\n    println(\"hi\")\n}\n"
	hiddenFile := filepath.Join(hiddenDir, "a.ll")
	parentFile := filepath.Join(tmp, "b.ll")
	if err := os.WriteFile(hiddenFile, []byte(unformatted), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(parentFile, []byte(unformatted), 0o644); err != nil {
		t.Fatal(err)
	}

	if code := runFmt([]string{"--check", hiddenDir}); code != 1 {
		t.Fatalf("expected --check .hidden to exit 1 when unformatted, got %d", code)
	}
	if code := runFmt([]string{"-w", hiddenDir}); code != 0 {
		t.Fatalf("expected -w .hidden to exit 0, got %d", code)
	}
	if code := runFmt([]string{"--check", hiddenDir}); code != 0 {
		t.Fatalf("expected --check .hidden to exit 0 after format, got %d", code)
	}

	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })
	if err := os.Chdir(subDir); err != nil {
		t.Fatal(err)
	}

	if code := runFmt([]string{"--check", ".."}); code != 1 {
		t.Fatalf("expected --check .. to exit 1 when unformatted, got %d", code)
	}
	if code := runFmt([]string{"-w", ".."}); code != 0 {
		t.Fatalf("expected -w .. to exit 0, got %d", code)
	}
	if code := runFmt([]string{"--check", ".."}); code != 0 {
		t.Fatalf("expected --check .. to exit 0 after format, got %d", code)
	}
}

func TestDocFlags(t *testing.T) {
	optsSpace, err := parseDocFlags([]string{"-o", "out1", "--format", "md", "--project-root", "/repo", "--check-links", "std/core"})
	if err != nil {
		t.Fatalf("parseDocFlags space form: %v", err)
	}
	optsEq, err := parseDocFlags([]string{"--out=out1", "--format=md", "--project-root=/repo", "--check-links", "std/core"})
	if err != nil {
		t.Fatalf("parseDocFlags equals form: %v", err)
	}
	if !reflect.DeepEqual(optsSpace, optsEq) {
		t.Fatalf("doc flags mismatch: space=%+v eq=%+v", optsSpace, optsEq)
	}
	if optsEq.OutputDir != "out1" || optsEq.Format != "md" || optsEq.ProjectRoot != "/repo" || !optsEq.CheckLinks {
		t.Fatalf("unexpected doc opts: %+v", optsEq)
	}

	optsShortEq, err := parseDocFlags([]string{"-o=out2", "--check-links"})
	if err != nil {
		t.Fatalf("parseDocFlags -o=out2: %v", err)
	}
	if optsShortEq.OutputDir != "out2" {
		t.Fatalf("expected -o=out2 to preserve OutputDir, got %q", optsShortEq.OutputDir)
	}
}

func TestFmtFlags(t *testing.T) {
	fSpace, err := parseFmtFlags([]string{"-w", "--indent", "spaces", "--tab-width", "2", "--line-width", "80", "a.ll"})
	if err != nil {
		t.Fatalf("parseFmtFlags space form: %v", err)
	}
	fEq, err := parseFmtFlags([]string{"-w", "--indent=spaces", "--tab-width=2", "--line-width=80", "a.ll"})
	if err != nil {
		t.Fatalf("parseFmtFlags equals form: %v", err)
	}
	if !reflect.DeepEqual(fSpace, fEq) {
		t.Fatalf("fmt flags mismatch: space=%+v eq=%+v", fSpace, fEq)
	}
	if fEq.indent != "spaces" || fEq.tabWidth != 2 || fEq.lineWidth != 80 || !fEq.writeBack {
		t.Fatalf("unexpected fmt flags: %+v", fEq)
	}

	fZero, err := parseFmtFlags([]string{"--line-width=0", "a.ll"})
	if err != nil || fZero.lineWidth != 0 {
		t.Fatalf("expected --line-width=0 to set 0, got %+v err=%v", fZero, err)
	}
}

func TestWorkspaceBuild(t *testing.T) {
	ws := t.TempDir()
	libDir := filepath.Join(ws, "mylib")
	appDir := filepath.Join(ws, "myapp")
	cmdDir := filepath.Join(appDir, "cmd", "tool")
	for _, d := range []string{libDir, cmdDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(ws, "lowlight.toml"), []byte("[workspace]\nmembers = [\"mylib\", \"myapp\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(libDir, "lowlight.toml"), []byte("[package]\nname = \"mylib\"\nversion = \"0.1.0\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(libDir, "mylib.ll"), []byte("bind add = fn(a: int, b: int) int: a + b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appDir, "lowlight.toml"), []byte("[package]\nname = \"myapp\"\nversion = \"0.1.0\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Include a `@deprecated` call to produce 1 compiler warning.
	// The workspace lives in a temp dir with no std/ above it: point at the repo's std.
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("LOWLIGHT_ROOT", repoRoot)
	appSrc := "@deprecated(\"use compute2\")\nbind compute = fn() int: 7\nbind main = fn(): {\n\tlet _ = compute()\n\tprintln(\"done\")\n}\n"
	if err := os.WriteFile(filepath.Join(cmdDir, "main.ll"), []byte(appSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })
	if err := os.Chdir(ws); err != nil {
		t.Fatal(err)
	}

	origStderr := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = w
	t.Cleanup(func() { os.Stderr = origStderr })

	code := runWorkspaceBuild(driver.Options{Workspace: true})
	_ = w.Close()
	os.Stderr = origStderr
	var buf [8192]byte
	n, _ := r.Read(buf[:])
	_ = r.Close()
	stderrOut := string(buf[:n])

	if code != 0 {
		t.Fatalf("expected runWorkspaceBuild exit 0 (mylib lib skipped cleanly, myapp cmd/tool built), got %d stderr=%q", code, stderrOut)
	}
	if cnt := strings.Count(stderrOut, "deprecated"); cnt != 1 {
		t.Fatalf("expected deprecated warning emitted once (not duplicated by double Check), got count=%d:\n%s", cnt, stderrOut)
	}
}

func TestDocSkipGitignoredMarkdown(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	dir := t.TempDir()
	for rel, body := range map[string]string{
		"lib.ll":       "/// Kept.\npub bind kept_fn = fn(): {}\n",
		"gen/gen.ll":   "/// Ignored.\npub bind ignored_fn = fn(): {}\n",
		"build/out.ll": "/// Build output.\npub bind build_fn = fn(): {}\n",
		".gitignore":   "gen/\n",
	} {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := exec.Command("git", "-C", dir, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	out := filepath.Join(t.TempDir(), "md")
	if code := runDoc([]string{"--format", "md", "-o", out, "--project-root", dir, dir}); code != 0 {
		t.Fatalf("runDoc exit %d", code)
	}
	var all strings.Builder
	_ = filepath.WalkDir(out, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			b, _ := os.ReadFile(p)
			all.Write(b)
		}
		return nil
	})
	got := all.String()
	if !strings.Contains(got, "Module `lib`") {
		t.Fatalf("expected module lib in generated docs:\n%s", got)
	}
	if strings.Contains(got, "Module `gen`") || strings.Contains(got, "Module `out`") {
		t.Fatalf("gitignored or build/ sources leaked into docs:\n%s", got)
	}
}

func TestNativeFlagParsing(t *testing.T) {
	opts, _, err := parseCommonFlags([]string{"--native", "a.ll"}, false, false, false)
	if err != nil || !opts.Native {
		t.Fatalf("--native: opts=%+v err=%v", opts, err)
	}
	if _, _, err := parseCommonFlags([]string{"--native", "--target", "x86_64-unknown-linux-gnu", "a.ll"}, false, false, false); err == nil {
		t.Fatalf("expected --native with --target to be rejected")
	}
	if topts, err := parseTestFlags([]string{"--native", "."}); err != nil || !topts.Native {
		t.Fatalf("test --native: opts=%+v err=%v", topts, err)
	}
}

// LOW-413: `std` is reserved, so scaffolding must refuse it instead of writing a manifest that
// fails to parse; a directory named std gets a usable default name.
func TestScaffoldRejectsReservedStd(t *testing.T) {
	var stdout, stderr bytes.Buffer
	dir := filepath.Join(t.TempDir(), "std")
	if code := scaffoldProject(dir, "std", false, true, &stdout, &stderr); code == 0 || !strings.Contains(stderr.String(), "reserved") {
		t.Fatalf("scaffoldProject std: code=%d stderr=%q", code, stderr.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "lowlight.toml")); err == nil {
		t.Fatal("scaffoldProject wrote lowlight.toml for the reserved name")
	}
	if got := sanitizeStarterName("std"); got == "std" {
		t.Fatalf("sanitizeStarterName(std) = %q", got)
	}
}
