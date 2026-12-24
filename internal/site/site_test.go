package site

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lowlight/internal/docgen"
)

func TestRelURL(t *testing.T) {
	cases := []struct{ from, to, want string }{
		{"index.html", "spec/a.html", "spec/a.html"},
		{"spec/a.html", "spec/b.html#x", "b.html#x"},
		{"spec/a.html", "index.html", "../index.html"},
		{"std/src/f.html", "std/fs.html", "../fs.html"},
		{"std/fs.html", "guides/x.html", "../guides/x.html"},
	}
	for _, c := range cases {
		if got := relURL(c.from, c.to); got != c.want {
			t.Errorf("relURL(%q, %q) = %q, want %q", c.from, c.to, got, c.want)
		}
	}
}

func TestSplitAndCrossPageLinks(t *testing.T) {
	src := "# Title\n\nSee [types](#2-types).\n\n## 1. Intro\n\nText [back](#title).\n\n## 2. Types\n\nMore.\n"
	chunks := SplitMarkdown(src, func(level int, title string) bool { return level == 2 })
	if len(chunks) != 3 {
		t.Fatalf("want 3 chunks, got %d", len(chunks))
	}
	s := &Site{Title: "T", Sections: []Section{{ID: "d", Title: "Doc", Index: "d/index.html"}}}
	paths := []string{"d/index.html", "d/intro.html", "d/types.html"}
	for i, c := range chunks {
		s.AddPage(&Page{Section: "d", Path: paths[i], Markdown: c.Markdown, DocKey: "DOC.md", Order: float64(i)})
	}
	s.AddPage(&Page{Path: "index.html", Title: "Home", Layout: "home", Body: "<p>home</p>"})
	out := t.TempDir()
	probs, err := s.Build(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(probs) != 0 {
		t.Fatalf("unexpected problems: %v", probs)
	}
	b, _ := os.ReadFile(filepath.Join(out, "d", "index.html"))
	if !strings.Contains(string(b), `href="types.html#2-types"`) {
		t.Fatalf("cross-page anchor not rewritten:\n%s", b)
	}
}

func TestBuildAPIDocs(t *testing.T) {
	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, "geo"), 0o755); err != nil {
		t.Fatal(err)
	}
	src := "// Package geo has points.\n\n// A point. See [`Point.mag2`].\ndefine Point struct [\n\t// X coordinate.\n\tx: int,\n\ty: int,\n]\n\n// Squared length.\nbind Point.mag2 = fn(self) int: self.x * self.x + self.y * self.y\n\n// Makes a [`Point`].\nbind make = fn(x: int, y: int) Point: Point[x: x, y: y]\n\nbind _hidden = fn() int: 1\n"
	if err := os.WriteFile(filepath.Join(tmp, "geo", "geo.ll"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "lowlight.toml"), []byte("[package]\nname = \"demo\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ld, err := docgen.Load([]string{tmp}, tmp)
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(tmp, "out")
	_, probs, err := BuildAPIDocs(APIDocsConfig{Loaded: ld, OutDir: out})
	if err != nil {
		t.Fatal(err)
	}
	if len(probs) != 0 {
		t.Fatalf("broken links: %v", probs)
	}
	page, err := os.ReadFile(filepath.Join(out, "pkg", "geo.html"))
	if err != nil {
		t.Fatal(err)
	}
	html := string(page)
	for _, want := range []string{`id="Point"`, `id="Point.mag2"`, `href="#Point.mag2"`, `"demo/geo"`, `Package geo has points`, `../src/geo_geo.html#L`} {
		if !strings.Contains(html, want) {
			t.Errorf("geo.html missing %q", want)
		}
	}
	if strings.Contains(html, "_hidden") {
		t.Error("private declarations must not be documented")
	}
	for _, f := range []string{"index.html", "search-index.js", "assets/style.css", "assets/site.js"} {
		if _, err := os.Stat(filepath.Join(out, f)); err != nil {
			t.Errorf("missing %s", f)
		}
	}
}

func TestPhase7SiteConstBadges(t *testing.T) {
	tmp := t.TempDir()
	pkgDir := filepath.Join(tmp, "badges")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	src := `// Const global.
const PI: float = 3.14

// Runtime global.
bind LIMIT: int = 5

// Comptime-only helper.
@comptime_only
const ct_meta = fn() int: 1

// Pure const fn.
const pure_add = fn(a: int, b: int) int: a + b

// Runtime fn.
bind runtime_id = fn(a: int) int: a
`
	if err := os.WriteFile(filepath.Join(pkgDir, "badges.ll"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "lowlight.toml"), []byte("[package]\nname = \"demo\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ld, err := docgen.Load([]string{tmp}, tmp)
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(tmp, "out")
	if _, probs, err := BuildAPIDocs(APIDocsConfig{Loaded: ld, OutDir: out}); err != nil || len(probs) != 0 {
		t.Fatalf("BuildAPIDocs failed: err=%v probs=%v", err, probs)
	}
	page, err := os.ReadFile(filepath.Join(out, "pkg", "badges.html"))
	if err != nil {
		t.Fatal(err)
	}
	html := string(page)
	for _, want := range []string{
		`<span class="api-badge">const</span>`,
		`<span class="api-badge">bind</span>`,
		`<span class="api-badge">const fn</span>`,
		`<span class="api-badge">func</span>`,
		`<span class="api-badge">@comptime_only</span>`,
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("expected API HTML to render badge %q:\n%s", want, html)
		}
	}
}

func TestPhase8SiteRelativeLinksUTF8AndExampleCategories(t *testing.T) {
	// C6: Relative .html links inside subdirectory pages with s.Root != "" must render as <a href=...>.
	root := t.TempDir()
	out := filepath.Join(root, "out")
	s := &Site{
		Title:    "T",
		Root:     root,
		Sections: []Section{{ID: "tour", Title: "Tour", Index: "tour/index.html"}},
	}
	s.AddPage(&Page{Path: "index.html", Title: "Home", Layout: "home", Body: "<p>home</p>"})
	s.AddPage(&Page{Section: "tour", Path: "tour/index.html", Title: "Tour", Markdown: "# Tour\n\nNext: [Comptime](comptime.html).\n", Order: 1})
	s.AddPage(&Page{Section: "tour", Path: "tour/comptime.html", Title: "Comptime", Markdown: "# Comptime\n\nSee [Guide](../guides/c.html) and [Intro](index.html).\n", Order: 2})
	s.AddPage(&Page{Section: "tour", Path: "guides/c.html", Title: "Guide", Markdown: "# Guide\n", Order: 3})
	probs, err := s.Build(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(probs) != 0 {
		t.Fatalf("C6: unexpected broken link problems: %v", probs)
	}
	tourBytes, err := os.ReadFile(filepath.Join(out, "tour", "comptime.html"))
	if err != nil {
		t.Fatal(err)
	}
	tourHTML := string(tourBytes)
	if strings.Contains(tourHTML, "repo-link") {
		t.Fatalf("C6: relative .html links were downgraded to repo-link spans:\n%s", tourHTML)
	}
	if !strings.Contains(tourHTML, `href="../guides/c.html"`) || !strings.Contains(tourHTML, `href="index.html"`) {
		t.Fatalf("C6: expected rewritten <a href> links in tour/comptime.html:\n%s", tourHTML)
	}

	// M20: highlightRegex preserves multi-byte UTF-8 runes without corrupting bytes.
	gotRe := highlightRegex("café🚀+", nil)
	if !strings.Contains(gotRe, "café🚀") {
		t.Fatalf("M20: highlightRegex corrupted UTF-8: %q", gotRe)
	}

	// L14: Non-contiguous example categories are grouped without duplicate <h2 id=...>.
	exs := []*Example{
		{Order: 1, Slug: "01-a", Title: "A", Category: "Basics", Summary: "First"},
		{Order: 2, Slug: "02-b", Title: "B", Category: "Advanced", Summary: "Second"},
		{Order: 3, Slug: "03-c", Title: "C", Category: "Basics", Summary: "Third"},
	}
	body := examplesIndexBody(exs)
	if strings.Count(body, `id="basics"`) != 1 {
		t.Fatalf("L14: expected exactly one Basics heading, got:\n%s", body)
	}
	if !strings.Contains(body, "First") || !strings.Contains(body, "Third") {
		t.Fatalf("L14: expected example summaries rendered in index:\n%s", body)
	}
}

func TestPreludeLinksInUserProject(t *testing.T) {
	tmp := t.TempDir()
	modPath := filepath.Join(tmp, "main.ll")
	src := `// User module referencing prelude [` + "`List`" + `] and [` + "`Error`" + `].

// Returns an [` + "`Error`" + `] or [` + "`List`" + `].
bind make_it = fn() int: 1
`
	if err := os.WriteFile(modPath, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	ld, err := docgen.Load([]string{modPath}, tmp)
	if err != nil {
		t.Fatalf("docgen.Load: %v", err)
	}
	outDir := filepath.Join(tmp, "site")
	_, probs, err := BuildAPIDocs(APIDocsConfig{Loaded: ld, OutDir: outDir, Title: "userproj"})
	if err != nil {
		t.Fatalf("BuildAPIDocs: %v", err)
	}
	if len(probs) != 0 {
		t.Fatalf("expected 0 broken links/problems, got %+v", probs)
	}
	pageBytes, err := os.ReadFile(filepath.Join(outDir, "pkg", "userproj.html"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(pageBytes), "std_core_") {
		t.Fatalf("user project HTML must not emit broken std_core_*.html prelude link:\n%s", string(pageBytes))
	}
}

// Words that are keywords only where they stand are highlighted there, and only there.
func TestHighlightContextualKeywords(t *testing.T) {
	word := func(code, cls, word string) bool {
		return strings.Contains(HighlightLowlight(code), `<span class="`+cls+`">`+word+`</span>`)
	}
	for code, keyword := range map[string]string{
		"bind f = fn(): { let scoped u = users.at(0) }":                   "scoped",
		"bind B.user = fn(self) scoped User: self.owner":                  "scoped",
		"bind pick = fn(a: Ref[int], b?: ?int) scoped(a, b?) Ref[int]: a": "scoped",
		"define Node struct [next?: scoped(arena) ?Ref[Node]]":            "scoped",
		"define View scoped struct [r: Ref[int]]":                         "scoped",
		"define Load result [value: int, missing]":                        "result",
		"define packed Header struct [n: u32]":                            "packed",
		"bind f = fn(): for(x in xs): next <-":                            "next",
		"bind f = fn(): lock(&n in count): n += 1":                        "lock",
		"bind n = match(x):\n\twhen 1: 2\n\tdefault: 3":                   "default",
		"define AcceptResult result":                                      "result",
		"match(t):\n\twhen a: ...\n\tdefault b: ...":                      "default",
		"load(): default err(e): println(e)":                              "default",
	} {
		if !word(code, "k", keyword) {
			t.Errorf("%q is no keyword in %q:\n%s", keyword, code, HighlightLowlight(code))
		}
	}
	for code, name := range map[string]string{
		"bind x = scoped(1)":           "scoped",
		"bind x = lock(1)":             "lock",
		"bind x = result(1)":           "result",
		"bind x = it.next()":           "next",
		"bind x = settings.default(1)": "default",
	} {
		if !word(code, "f", name) {
			t.Errorf("%q is no function in %q:\n%s", name, code, HighlightLowlight(code))
		}
	}
}
