package markdown

import (
	"strings"
	"testing"
)

// render renders trusted markdown: raw HTML passes through, as on authored site pages.
func render(src string) string { return Render(src, Options{AllowRawHTML: true}).HTML }

func TestBlocks(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"heading", "## 3.1 Plain values", `<h2 id="31-plain-values">`},
		{"para", "a *b* **c** `d`", "<p>a <em>b</em> <strong>c</strong> <code>d</code></p>"},
		{"snake", "must_use and is_ok", "<p>must_use and is_ok</p>"},
		{"fence", "```lowlight\nbind x = 1\n```", `<pre class="lang-lowlight" data-lang="lowlight"><code>bind x = 1</code></pre>`},
		{"table", "| a | b |\n|---|---|\n| `x \\| y` | 2 |", "<td><code>x | y</code></td><td>2</td>"},
		{"tight list", "- one\n- two", "<ul>\n<li>one\n</li>\n<li>two\n</li>\n</ul>"},
		{"ordered", "3. x\n4. y", `<ol start="3">`},
		{"nested", "1. a\n   - b\n2. c", "<li>a\n<ul>\n<li>b\n</li>\n</ul>\n</li>"},
		{"loose", "1. a\n\n   more\n2. b", "<li><p>a</p>\n<p>more</p>\n</li>"},
		{"quote", "> **At a glance**\n> - x", `<blockquote class="glance">`},
		{"link", "[§3](#3-types) and <https://x.dev>", `<a href="#3-types">§3</a> and <a href="https://x.dev">https://x.dev</a>`},
		{"escape", "a < b && `<-`", "<p>a &lt; b &amp;&amp; <code>&lt;-</code></p>"},
		{"hr", "a\n\n---\n\nb", "<hr />"},
		{"double backtick", "`` `x` ``", "<code>`x`</code>"},
		{"html", "<div class=\"x\">\nhi\n</div>", "<div class=\"x\">\nhi\n</div>"},
	}
	for _, c := range cases {
		got := render(c.src)
		if !strings.Contains(got, c.want) {
			t.Errorf("%s: want substring\n%s\ngot\n%s", c.name, c.want, got)
		}
	}
}

func TestFrontMatterAndHeadings(t *testing.T) {
	d := Render("---\ntitle: Hello\norder: 2\n---\n# A\n## A\n", Options{})
	if d.Meta["title"] != "Hello" || d.Meta["order"] != "2" {
		t.Fatalf("meta: %v", d.Meta)
	}
	if len(d.Headings) != 2 || d.Headings[1].ID != "a-1" {
		t.Fatalf("headings: %+v", d.Headings)
	}
}

func TestResolveRef(t *testing.T) {
	opts := Options{ResolveRef: func(t string) (string, string, bool) {
		if t == "List.push" {
			return "core.html#List.push", "", true
		}
		return "", "", false
	}}
	got := Render("See [`List.push`] and [`Nope`].", opts).HTML
	if !strings.Contains(got, `<a class="ref" href="core.html#List.push"><code>List.push</code></a>`) {
		t.Fatalf("got %s", got)
	}
	if !strings.Contains(got, "[<code>Nope</code>]") {
		t.Fatalf("unresolved ref should stay literal: %s", got)
	}
}

func TestNegativeShiftHeadings(t *testing.T) {
	got := Render("# Title\n## Sub\n###### Six\n", Options{ShiftHeadings: -2}).HTML
	if strings.Contains(got, "<h0") || strings.Contains(got, "<h-1") {
		t.Fatalf("heading level was not clamped to >= 1: %s", got)
	}
	if !strings.Contains(got, `<h1 id="title">`) || !strings.Contains(got, `<h1 id="sub">`) {
		t.Fatalf("expected shifted headings to clamp to <h1>, got:\n%s", got)
	}
	if !strings.Contains(got, `<h4 id="six">`) {
		t.Fatalf("expected h6 shifted by -2 to be h4, got:\n%s", got)
	}
}

func TestDelimiterRun(t *testing.T) {
	got := Render("*a ***b*** c*", Options{}).HTML
	want := "<p><em>a <strong><em>b</em></strong> c</em></p>\n"
	if got != want {
		t.Fatalf("TestDelimiterRun mismatch:\ngot:  %q\nwant: %q", got, want)
	}
}

func TestTripleEmphasisFallback(t *testing.T) {
	got := Render("***foo** bar*", Options{}).HTML
	want := "<p><em><strong>foo</strong> bar</em></p>\n"
	if got != want {
		t.Fatalf("TestTripleEmphasisFallback mismatch:\ngot:  %q\nwant: %q", got, want)
	}
}

// LOW-424: a closing `---` on the last line, with no newline after it, is not left in the body.
func TestSplitFrontMatterClosingAtEOF(t *testing.T) {
	meta, body := SplitFrontMatter("---\ntitle: Hi\n---")
	if meta["title"] != "Hi" || body != "" {
		t.Fatalf("meta=%v body=%q", meta, body)
	}
}

// LOW-417: without AllowRawHTML, tags are escaped, and script URLs never become links.
func TestUntrustedMarkdownIsInert(t *testing.T) {
	untrusted := func(src string) string { return Render(src, Options{}).HTML }
	for _, src := range []string{
		"<script>alert(1)</script>",
		"hi <img src=x onerror=alert(1)> there",
		"<div onclick=\"alert(1)\">\nx\n</div>",
	} {
		if got := untrusted(src); strings.Contains(got, "<script") || strings.Contains(got, "<img") || strings.Contains(got, "<div") {
			t.Errorf("raw HTML passed through for %q: %s", src, got)
		}
	}
	for _, src := range []string{
		"[x](javascript:alert(1))",
		"[x](JaVaScRiPt:alert(1))",
		"[x](java\tscript:alert(1))",
		"[x](data:text/html,<script>alert(1)</script>)",
		"![x](javascript:alert(1))",
		"![x](data:image/svg+xml;base64,PHN2Zz4=)",
	} {
		for _, opts := range []Options{{}, {AllowRawHTML: true}} {
			got := Render(src, opts).HTML
			if strings.Contains(strings.ToLower(got), "javascript:") || strings.Contains(got, "data:text") || strings.Contains(got, "data:image/svg") {
				t.Errorf("unsafe URL kept for %q: %s", src, got)
			}
		}
	}
	if got := untrusted("![dot](data:image/png;base64,AAAA) [ok](https://x.test/a)"); !strings.Contains(got, `src="data:image/png;base64,AAAA"`) || !strings.Contains(got, `href="https://x.test/a"`) {
		t.Errorf("safe URLs changed: %s", got)
	}
}
