package docgen_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lowlight/internal/docgen"
)

func TestGenerateMarkdownAndCheckLinks(t *testing.T) {
	tmp := t.TempDir()
	alphaDir := filepath.Join(tmp, "alpha")
	if err := os.MkdirAll(alphaDir, 0o755); err != nil {
		t.Fatal(err)
	}
	aPath := filepath.Join(alphaDir, "alpha.ll")
	aTestPath := filepath.Join(alphaDir, "alpha_test.ll")
	bPath := filepath.Join(tmp, "beta.ll")

	alphaSrc := `// Alpha module documentation.
// Exposes [` + "`Point`" + `] and [` + "`make_point`" + `].

// Represents a 2D point.
define Point struct [
	// X coordinate.
	x: int,
	y: int, // Y coordinate.
]

// Returns origin distance squared.
// See [` + "`make_point`" + `] for construction.
bind Point.mag2 = fn(self) int: self.x * self.x + self.y * self.y

// Constructs a [` + "`Point`" + `] with given coordinates.
//
// # Example
// ` + "```lowlight" + `
// let p = make_point(3, 4)
// ` + "```" + `
bind make_point = fn(x: int, y: int) Point: Point[x: x, y: y]

// Internal helper should not appear in public docs.
bind _secret = fn() int: 1

@test("smoke")
bind test_alpha = fn(): {
	assert(make_point(1, 2).mag2() == 5)
}
`
	betaSrc := `// Beta module linking to [` + "`alpha.Point`" + `] and [` + "`Point.mag2`" + `] and [` + "`int`" + `].

import "./alpha"

// Converts a [` + "`Point`" + `] via [` + "`Point.mag2`" + `].
bind use_point = fn(p: alpha.Point) int: p.mag2()
`
	if err := os.WriteFile(aPath, []byte(alphaSrc), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(aTestPath, []byte("@test(\"hidden\")\nbind test_hidden = fn(): {}\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bPath, []byte(betaSrc), 0644); err != nil {
		t.Fatal(err)
	}

	res, err := docgen.Generate(docgen.Options{
		Paths:       []string{aPath, bPath},
		CheckLinks:  true,
		ProjectRoot: tmp,
	})
	if err != nil {
		t.Fatalf("link check failed: %v (broken: %v)", err, res.BrokenLinks)
	}
	if res.ModulesCount != 2 || len(res.BrokenLinks) != 0 {
		t.Fatalf("unexpected result: %+v", res)
	}

	// Markdown generation
	mdOut := filepath.Join(tmp, "md_docs")
	if _, err := docgen.Generate(docgen.Options{
		Paths:       []string{tmp},
		OutputDir:   mdOut,
		Format:      "md",
		CheckLinks:  true,
		ProjectRoot: tmp,
	}); err != nil {
		t.Fatalf("Generate Markdown failed: %v", err)
	}
	alphaMD, _ := os.ReadFile(filepath.Join(mdOut, "alpha.md"))
	if !strings.Contains(string(alphaMD), "[`Point`](alpha.md#Point)") {
		t.Fatalf("expected markdown link in alpha.md:\n%s", string(alphaMD))
	}

	// Broken link verification
	brokenPath := filepath.Join(tmp, "broken.ll")
	brokenSrc := `// References [` + "`NonExistentType`" + `].
bind broken_fn = fn() int: 0
`
	if err := os.WriteFile(brokenPath, []byte(brokenSrc), 0644); err != nil {
		t.Fatal(err)
	}
	brokenRes, err := docgen.Generate(docgen.Options{
		Paths:       []string{brokenPath},
		CheckLinks:  true,
		ProjectRoot: tmp,
	})
	if err == nil || len(brokenRes.BrokenLinks) != 1 {
		t.Fatalf("expected 1 broken link error, got err=%v links=%+v", err, brokenRes.BrokenLinks)
	}
	if brokenRes.BrokenLinks[0].Target != "NonExistentType" {
		t.Fatalf("unexpected broken link target: %+v", brokenRes.BrokenLinks[0])
	}
}

func TestDocgenConstTopComptimeDistinctAndUniverseLinks(t *testing.T) {
	tmp := t.TempDir()
	docPath := filepath.Join(tmp, "mod_const.ll")
	src := `// Module demonstrating const, distinct, top-level comptime if, and universe doc links.

// Constant integer value linking [` + "`Equatable`" + `].
const MAX_ITEMS: int = 42

// Distinct measurement wrapping float, referencing [` + "`MAX_ITEMS`" + `].
define Meters float

// Constant function referencing [` + "`comp.embed_str`" + `] and [` + "`type.size_of`" + `].
const measure = fn(x: int) int: x + 1

comptime if(true): {
	// Conditionally compiled public helper referencing [` + "`Meters`" + `].
	bind cond_helper = fn(m: Meters) Meters: m
}
`
	if err := os.WriteFile(docPath, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	mdOut := filepath.Join(tmp, "md")
	res, err := docgen.Generate(docgen.Options{
		Paths:       []string{docPath},
		OutputDir:   mdOut,
		Format:      "md",
		CheckLinks:  true,
		ProjectRoot: tmp,
	})
	if err != nil {
		t.Fatalf("expected docgen to resolve const/distinct/universe links, got err=%v broken=%+v", err, res.BrokenLinks)
	}
	mdBytes, err := os.ReadFile(filepath.Join(mdOut, "mod_const.md"))
	if err != nil {
		t.Fatalf("failed reading generated markdown: %v", err)
	}
	md := string(mdBytes)
	for _, want := range []string{"const MAX_ITEMS: int = 42", "define Meters float", "const measure = fn(x: int) int"} {
		if !strings.Contains(md, want) {
			t.Fatalf("expected generated markdown to contain %q:\n%s", want, md)
		}
	}
}

func TestPhase7DocgenConstnessMethodsAndComptimeOnly(t *testing.T) {
	tmp := t.TempDir()
	modPath := filepath.Join(tmp, "constness.ll")
	src := `// Tests docgen const/bind/@comptime_only clarity.

// Compile-time constant.
const CT_VAL: int = 10

// Runtime immutable binding.
bind RT_VAL: int = 20

// Sample struct.
define Box struct [
	n: int,
]

// Const method.
const Box.get_const = fn(self) int: self.n

// Runtime method.
bind Box.get_bind = fn(self) int: self.n

// Comptime-only helper.
@comptime_only
const ct_only_helper = fn() int: 99
`
	if err := os.WriteFile(modPath, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	ld, err := docgen.Load([]string{modPath}, tmp)
	if err != nil {
		t.Fatalf("docgen.Load failed: %v", err)
	}
	if e, _ := ld.Index.ResolveLink("Box.get_const", modPath, ""); e == nil || !e.IsConst || !strings.Contains(e.Signature, "const Box.get_const") {
		t.Fatalf("expected Box.get_const to preserve const in signature and metadata, got: %+v", e)
	}
	if e, _ := ld.Index.ResolveLink("Box.get_bind", modPath, ""); e == nil || e.IsConst || !strings.Contains(e.Signature, "bind Box.get_bind") {
		t.Fatalf("expected Box.get_bind to preserve bind, got: %+v", e)
	}
	if e, _ := ld.Index.ResolveLink("ct_only_helper", modPath, ""); e == nil || !e.ComptimeOnly || !e.IsConst || !strings.Contains(e.Signature, "@comptime_only const ct_only_helper") {
		t.Fatalf("expected ct_only_helper metadata + signature, got: %+v", e)
	}
	mdOut := filepath.Join(tmp, "md")
	_, err = docgen.Generate(docgen.Options{
		Paths:       []string{modPath},
		OutputDir:   mdOut,
		Format:      "md",
		CheckLinks:  true,
		ProjectRoot: tmp,
	})
	if err != nil {
		t.Fatalf("docgen failed: %v", err)
	}

	mdBytes, err := os.ReadFile(filepath.Join(mdOut, "constness.md"))
	if err != nil {
		t.Fatal(err)
	}
	md := string(mdBytes)
	for _, want := range []string{
		"const CT_VAL: int = 10",
		"bind RT_VAL: int = 20",
		"const Box.get_const = fn(self) int",
		"bind Box.get_bind = fn(self) int",
		"`@comptime_only`",
		"`const fn`",
	} {
		if !strings.Contains(md, want) {
			t.Fatalf("expected markdown doc to contain %q:\n%s", want, md)
		}
	}
}

func TestDocgenPhase7ConstGenericsTopComptimeAndRelSrc(t *testing.T) {
	tmp := t.TempDir()
	subDir := filepath.Join(tmp, "pkg")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	modA := filepath.Join(subDir, "vec_n.ll")
	srcA := `// Fixed-size numeric buffer referencing [` + "`never`" + `].
define Buf[T, N: const int] struct [
	data: [N: T],
]

// Constructs zeroed buffer.
const Buf[T, N].zero = fn() Buf[T, N + 0]:
	Buf[T, N][data: [N: 0]]

comptime if(true): {
	// Active platform constant.
	const PLATFORM_CAP: int = 8
} else: {
	// Inactive fallback constant with same name.
	const PLATFORM_CAP: int = 99
}
`
	modB := filepath.Join(subDir, "other.ll")
	srcB := `// Independent module not imported by vec_n.
bind solo = fn() int: 7
`
	if err := os.WriteFile(modA, []byte(srcA), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(modB, []byte(srcB), 0o644); err != nil {
		t.Fatal(err)
	}

	ld, err := docgen.Load([]string{modA, modB}, tmp)
	if err != nil {
		t.Fatalf("docgen.Load: %v", err)
	}
	e, _ := ld.Index.ResolveLink("PLATFORM_CAP", modA, "")
	if e == nil || !strings.Contains(e.Signature, "8") {
		t.Fatalf("expected active PLATFORM_CAP = 8 to win active-first dedup, got %+v", e)
	}
	count := 0
	for _, entry := range ld.Index.ByName["PLATFORM_CAP"] {
		if entry.FilePath == modA {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("expected 1 deduplicated PLATFORM_CAP entry for %s, got %d", modA, count)
	}
	if soloEntry, _ := ld.Index.ResolveLink("solo", modB, ""); soloEntry == nil {
		t.Fatalf("expected disconnected module symbol `solo` to be indexed")
	}

	mdOut := filepath.Join(tmp, "out_md")
	_, err = docgen.Generate(docgen.Options{
		Paths:       []string{modA, modB},
		OutputDir:   mdOut,
		Format:      "md",
		CheckLinks:  true,
		ProjectRoot: tmp,
	})
	if err != nil {
		t.Fatalf("docgen.Generate: %v", err)
	}
	slugA := ld.Index.Modules[modA].ModuleSlug
	mdBytes, err := os.ReadFile(filepath.Join(mdOut, slugA+".md"))
	if err != nil {
		t.Fatal(err)
	}
	md := string(mdBytes)
	for _, want := range []string{
		"define Buf[T, N: const int] struct",
		"[N: T]",
		"pkg/vec_n.ll",
	} {
		if !strings.Contains(md, want) {
			t.Fatalf("expected markdown doc to contain %q:\n%s", want, md)
		}
	}
}

func TestPhase8DocgenConstValDowngradeAndInactiveBranch(t *testing.T) {
	tmp := t.TempDir()
	modPath := filepath.Join(tmp, "p8doc.ll")
	src := `// Evaluated constant.
const ANSWER = 20 + 22

// Downgraded generic const fn that calls a runtime-only helper.
const loud_id[T: Printable] = fn(x: T) T: {
	println(x)
	x
}

bind use_loud = fn() int: loud_id[int](1)

comptime if(false): {
	// Inactive doc referencing [` + "`DoesNotExist`" + `].
	const DEAD_CONST = 1
}
`
	if err := os.WriteFile(modPath, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	ld, err := docgen.Load([]string{modPath}, tmp)
	if err != nil {
		t.Fatalf("docgen.Load: %v", err)
	}
	if e, _ := ld.Index.ResolveLink("ANSWER", modPath, ""); e == nil || e.ConstVal != "42" {
		t.Fatalf("H15: expected ANSWER ConstVal == \"42\", got %+v", e)
	}
	if e, _ := ld.Index.ResolveLink("loud_id", modPath, ""); e == nil || !e.ConstFail || e.ConstDowngrade == "" {
		t.Fatalf("H15: expected loud_id to record ConstFail and ConstDowngrade, got %+v", e)
	}
	if e, _ := ld.Index.ResolveLink("DEAD_CONST", modPath, ""); e != nil {
		t.Fatalf("H15: inactive branch DEAD_CONST should not be indexed, got %+v", e)
	}
	mdOut := filepath.Join(tmp, "out")
	res, err := docgen.Generate(docgen.Options{
		Paths:       []string{modPath},
		OutputDir:   mdOut,
		Format:      "md",
		CheckLinks:  true,
		ProjectRoot: tmp,
	})
	if err != nil || len(res.BrokenLinks) != 0 {
		t.Fatalf("H15: inactive branch link should not fail CheckLinks: err=%v broken=%+v", err, res.BrokenLinks)
	}
	mdBytes, err := os.ReadFile(filepath.Join(mdOut, "p8doc.md"))
	if err != nil {
		t.Fatal(err)
	}
	md := string(mdBytes)
	if !strings.Contains(md, "**Value:** `42`") || !strings.Contains(md, "downgraded to runtime") {
		t.Fatalf("H15: expected evaluated ConstVal and downgrade badge in markdown:\n%s", md)
	}
}

func TestMultiFilePackageModAliases(t *testing.T) {
	root := filepath.Join("..", "..")
	stdDir := filepath.Join(root, "std")
	if _, err := os.Stat(stdDir); err != nil {
		t.Skipf("std dir not found: %v", err)
	}
	ld, err := docgen.Load([]string{
		filepath.Join(stdDir, "core", "list.ll"),
		filepath.Join(stdDir, "collections", "deque.ll"),
	}, root)
	if err != nil {
		t.Fatalf("docgen.Load: %v", err)
	}
	if e, _ := ld.Index.ResolveLink("collections", "", ""); e == nil || e.ModuleName != "std/collections" {
		t.Fatalf("expected [`collections`] to resolve to std/collections, got %+v", e)
	}
	if e, _ := ld.Index.ResolveLink("core.List", "", ""); e == nil || e.FullName != "List" {
		t.Fatalf("expected [`core.List`] to resolve to List, got %+v", e)
	}
}

func TestPanicsLint(t *testing.T) {
	tmp := t.TempDir()
	path := filepath.Join(tmp, "lintme.ll")
	src := `// Module for the panics lint.

define Box struct [v: int]

// Calls panic directly, undocumented.
bind explode = fn(x: int) int: {
	if(x < 0): panic("negative")
	x
}

// Calls panic directly, documented.
//
// # Panics
// If ` + "`x`" + ` is negative.
bind documented = fn(x: int) int: {
	if(x < 0): panic("negative")
	x
}

// Indexes through a must_ method, undocumented.
bind first = fn(xs: [int]) int: xs.must_get(0)

// Unwraps a result, undocumented.
bind parsed = fn(s: string) int: Result[int].value(1).unwrap()

// Ends a result chain with default panic, undocumented.
bind chained = fn() int: Result[int].value(1): default panic

// Only builds a closure that panics; calling this function does not panic.
bind make_bomb = fn() cl() int: cl() int: panic("later")

// Plain indexing traps, but the lint ignores it.
bind at = fn(xs: [int], i: int) int: xs[i]

// Method that panics, undocumented.
bind Box.must_positive = fn(self) int: {
	if(self.v <= 0): panic("not positive")
	self.v
}

bind _private_panics = fn(): panic("hidden")

@test_only
bind helper_panics = fn(): panic("test helper")
`
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := docgen.Generate(docgen.Options{Paths: []string{path}, Format: "md", CheckPanics: true})
	if err == nil || !strings.Contains(err.Error(), "# Panics") {
		t.Fatalf("expected a missing # Panics error, got %v", err)
	}
	got := map[string]string{}
	for _, m := range res.MissingPanics {
		got[m.ItemName] = m.Reason
		if !strings.Contains(m.String(), "lintme.ll:") || m.Line <= 0 {
			t.Errorf("finding lacks a file:line location: %s", m.String())
		}
	}
	want := map[string]string{
		"explode":           "calls panic",
		"first":             "calls must_get",
		"parsed":            "calls unwrap",
		"chained":           "uses `default panic`",
		"Box.must_positive": "calls panic",
	}
	for name, reason := range want {
		if got[name] != reason {
			t.Errorf("%s: got reason %q, want %q", name, got[name], reason)
		}
	}
	for _, name := range []string{"documented", "make_bomb", "at", "_private_panics", "helper_panics"} {
		if r, ok := got[name]; ok {
			t.Errorf("%s should not be reported (got %q)", name, r)
		}
	}
	if len(got) != len(want) {
		t.Errorf("got %d findings %v, want %d", len(got), got, len(want))
	}

	// Without the flag the lint does not run.
	res2, err2 := docgen.Generate(docgen.Options{Paths: []string{path}, Format: "md"})
	if err2 != nil || len(res2.MissingPanics) != 0 {
		t.Fatalf("lint ran without CheckPanics: err=%v findings=%v", err2, res2.MissingPanics)
	}
}
