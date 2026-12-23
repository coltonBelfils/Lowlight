package lsp_test

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"lowlight/internal/lsp"
)

const bindActionPre = `@derive(Copyable)
define In struct [m: int, xs: [int]]
bind In.set = fn(&self, v: int): { self.m = v }
define E enum [one: int, none_]
define Dir struct [owner: string, inn: In]
bind Dir.name_of = fn(self) scoped string: self.owner
bind touch = fn(xs: &[int]): { xs.push(1) }
bind once = fn(f: scoped cl()): { f() }
bind keep = fn(xs: own [int]) int: xs.len()

`

// "Convert `let` to `bind`" is offered for the variables that nothing changes, and only for those.
func TestLSPLetToBindOnlyWhenNothingChanges(t *testing.T) {
	rh, version := newResultHarness(t, "bind main = fn(): {}\n"), 1
	rh.h.waitDiagnostics(rh.uri)
	edit := func(text string) {
		version++
		rh.h.notify("textDocument/didChange", lsp.DidChangeTextDocumentParams{
			TextDocument:   lsp.VersionedTextDocumentIdentifier{URI: rh.uri, Version: version},
			ContentChanges: []lsp.TextDocumentContentChangeEvent{{Text: text}},
		})
	}
	title := regexp.MustCompile("^Convert `let` to `bind` on `(\\S+)` ")
	for _, c := range []struct {
		body  string
		offer string // the variables, in order
	}{
		{"let n = 1; println(n)", "n"},
		{"let n = 1; n = 2; println(n)", ""},
		{"let n = 1; n += 2; println(n)", ""},
		{"let xs = [1, 2, 3]; { let r = &xs[1..3]; r[0] = 5 }; println(xs.len())", ""},
		{"let xs = [1, 2, 3]; { let r = &xs; r.push(4) }; println(xs.len())", "r"},
		{"let xs = [1, 2, 3]; println(xs[1..3].len())", "xs"},
		{"let xs = [1, 2, 3]; xs[0] = 4; println(xs.len())", ""},
		{"let xs = [1]; println(\"${xs.pop() ?? 0}\")", ""},
		{"let xs = [1]; let ys = #[xs.pop() ?? 0]; println(ys.len())", "ys"},
		{"let xs = [1]; touch(&xs); println(xs.len())", ""},
		{"let xs = [1]; for(&x in xs): { x += 1 }; println(xs.len())", ""},
		{"let xs = [1]; for(x in xs): println(x)", "xs"},
		{"let n = 1; once(cl(): { &n += 1 }); println(n)", ""},
		{"let xs = [1]; once(cl(): (&xs).push(2)); println(xs.len())", ""},
		{"let n = 1; once(cl(): println(n))", "n"},
		{"let d = Dir[owner: \"a\", inn: In[m: 1, xs: []]]; let scoped o = d.name_of(); println(o)", "d"},
		{"let d = Dir[owner: \"a\", inn: In[m: 1, xs: []]]; d.inn.set(3); println(d.inn.m)", ""},
		{"let d = Dir[owner: \"a\", inn: In[m: 1, xs: []]]; d.inn.xs.push(3); println(d.inn.m)", ""},
		{"let o?: ?int = 1; if(&o?): { o += 1 }; println(o? ?? 0)", ""},
		{"let e = E.one(1); match(&e):\n\t\twhen one(&n): { n = 3 }\n\t\tdefault: {}\n\tprintln(1)", ""},
		{"let a = 1; let b = 2; a, b = unpack +[b, a]; println(a + b)", ""},
		{"let m = #[\"a\": 1]; m[\"b\"] = 2; println(m.len())", ""},
		{"let xs = [1]; println(keep(own xs))", "xs"},
		{"let xs = [1]; let ys = own xs; ys.push(1); println(ys.len())", "xs"},
	} {
		src := bindActionPre + "bind main = fn(): {\n\t" + c.body + "\n}\n"
		edit(src)
		if diags := rh.h.waitDiagnostics(rh.uri); len(diags) != 0 {
			t.Errorf("%s: unexpected diagnostics: %+v", c.body, diags)
			continue
		}
		var offered []string
		text := src
		start := strings.Index(src, "bind main")
		for i := start; ; i++ {
			j := strings.Index(src[i:], "let ")
			if j < 0 {
				break
			}
			i += j
			pos := lsp.OffsetToLSP(src, i+1)
			var actions []lsp.CodeAction
			rh.h.request("textDocument/codeAction", lsp.CodeActionParams{
				TextDocument: lsp.TextDocumentIdentifier{URI: rh.uri}, Range: lsp.Range{Start: pos, End: pos},
			}, &actions)
			for _, a := range actions {
				if m := title.FindStringSubmatch(a.Title); m != nil && !slices.Contains(offered, m[1]) {
					offered = append(offered, m[1])
					text = strings.Replace(text, "let "+m[1], "bind "+m[1], 1)
				}
			}
		}
		if got := strings.Join(offered, " "); got != c.offer {
			t.Errorf("%s: offered for %q, want %q", c.body, got, c.offer)
		}
		edit(text)
		if diags := rh.h.waitDiagnostics(rh.uri); len(diags) != 0 {
			t.Errorf("%s: after the changes: %+v", c.body, diags)
		}
	}
}
