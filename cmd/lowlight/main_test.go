package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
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
