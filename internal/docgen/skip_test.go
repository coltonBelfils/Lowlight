package docgen

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestDocSkipGitignoredAndBuildDirs(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	dir := t.TempDir()
	write := func(rel, body string) {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	src := "pub bind f = fn(): {}\n"
	write("keep.ll", src)
	write("sub/keep2.ll", src)
	write("gen/ignored.ll", src)
	write("sub/ignored_file.ll", src)
	write("tools/build/out.ll", src)
	write(".gitignore", "gen/\nsub/ignored_file.ll\n")
	if out, err := exec.Command("git", "-C", dir, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}

	files, _, err := collectInputFiles([]string{dir}, dir)
	if err != nil {
		t.Fatal(err)
	}
	var rels []string
	for _, f := range files {
		r, _ := filepath.Rel(dir, f)
		rels = append(rels, r)
	}
	want := []string{"keep.ll", filepath.Join("sub", "keep2.ll")}
	if len(rels) != len(want) || rels[0] != want[0] || rels[1] != want[1] {
		t.Fatalf("collectInputFiles = %v, want %v", rels, want)
	}

	// An explicitly named build directory is still documented.
	files, _, err = collectInputFiles([]string{filepath.Join(dir, "tools", "build")}, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 {
		t.Fatalf("explicit build dir: got %v, want out.ll", files)
	}
}
