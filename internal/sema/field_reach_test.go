package sema

import (
	"os"
	"path/filepath"
	"testing"

	"lowlight/internal/diag"
)

// The by-field rule only spends time on the part of std that a program can call.
func TestFieldRuleSkipsUnusedStd(t *testing.T) {
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(t.TempDir(), "main.ll")
	if err := os.WriteFile(entry, []byte(`
define N struct [ tags: [string], ]
define P struct [ r: Ref[N], ]
bind P.to_string = fn(self) string: self.r.tags[0].copy()
bind P.drop = fn(&self): println("drop")
bind main = fn(): { let a = Arena.new(); let r = a.alloc(N[tags: ["t"]]); r.tags.push("u"); let p = P[r: r]; println(p) }
`), 0o644); err != nil {
		t.Fatal(err)
	}
	rep := diag.NewReporter()
	_, a := runCheckWithOptionsAndAnalyzer(CheckOptions{EntryPath: entry, StdDir: std}, rep)
	if rep.HasErrors() {
		t.Fatal(rep.Format())
	}
	walked := map[string]bool{}
	for fi := range a.facts.of {
		walked[fi.Name] = true
	}
	for _, name := range []string{"main", "P.to_string", "P.drop", "[string].push", "Arena.alloc[N]"} {
		if !walked[name] {
			t.Errorf("%s was not looked at", name)
		}
	}
	n, all := len(walked), len(a.bodies())
	t.Logf("%d of %d", n, all)
	if n*4 > all {
		t.Errorf("looked at %d of %d functions", n, all)
	}
}
