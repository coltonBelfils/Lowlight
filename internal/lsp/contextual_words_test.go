package lsp_test

import (
	"strings"
	"testing"

	"lowlight/internal/lsp"
)

const contextualSrc = `import "std/sync"

define User struct [name: string]
define Item struct [value: int, next: int]
define View scoped struct [first: int]
define Dir struct [owner: User]
bind Dir.get_owner = fn(self) scoped User: self.owner
bind pick = fn(a: User, b: User) scoped(a, b) User: if(a.name > b.name): a else: b
bind run = fn(f: scoped cl(int)): f(1)

bind main = fn(): {
	let scoped = 1
	println(scoped + 1)
	let it = Item[value: scoped, next: 2]
	println(it.next)
	let next = [1, 2]
	for(n in next): {
		if(n == 1): next <-
		println(n)
	}
	outer: for(n in next): {
		if(n == 1): next outer <-
	}
	run(cl(i: int): println(i))
}

bind named = fn(dir: Dir): {
	let scoped scoped = dir.get_owner()
	println(scoped.name)
}

define Load result [value: int, missing]
bind load = fn(n: int) Load: if(n > 0): !.value(n) else: !.missing
bind words = fn(): {
	let default = 1
	let result = match(default):
		when 1: "one"
		default: "more"
	println(result)
	let n = load(1): default missing: 0
	println(n)
	let lock = 5
	let timeout = 7
	let m = sync.Mutex[int].new(1)
	lock(&v in m): v = lock + timeout
}
`

func (rh *resultHarness) rename(pos lsp.Position, to string) (string, error) {
	var prep lsp.Range
	params := lsp.TextDocumentPositionParams{TextDocument: lsp.TextDocumentIdentifier{URI: rh.uri}, Position: pos}
	if err := rh.h.tryRequest("textDocument/prepareRename", params, &prep); err != nil {
		return "", err
	}
	var edit lsp.WorkspaceEdit
	if err := rh.h.tryRequest("textDocument/rename", lsp.RenameParams{
		TextDocument: params.TextDocument, Position: pos, NewName: to,
	}, &edit); err != nil {
		return "", err
	}
	return applyTextEdits(rh.src, edit.Changes[rh.uri]), nil
}

// `scoped` and `next` are keywords only where a type, a name or `<-` follows. Anywhere else they are names
// like any other, which can be renamed, and which other names can be renamed to.
func TestRenameContextualWords(t *testing.T) {
	rh := newResultHarness(t, contextualSrc)
	if diags := rh.h.waitDiagnostics(rh.uri); len(diags) != 0 {
		t.Fatalf("unexpected diagnostics: %+v", diags)
	}
	for _, tc := range []struct {
		at       string
		n, delta int
		to       string
		edits    [][2]string // what changes in the source, each once
	}{
		{"let scoped = 1", 0, 4, "count", [][2]string{{"let scoped = 1", "let count = 1"}, {"scoped + 1", "count + 1"}, {"value: scoped", "value: count"}}},
		{"it.next", 0, 3, "after", [][2]string{{"value: int, next: int", "value: int, after: int"}, {"value: scoped, next: 2", "value: scoped, after: 2"}, {"it.next", "it.after"}}},
		{"let scoped scoped", 0, 11, "who", [][2]string{{"let scoped scoped", "let scoped who"}, {"scoped.name", "who.name"}}},
		{"scoped.name", 0, 0, "who", [][2]string{{"let scoped scoped", "let scoped who"}, {"scoped.name", "who.name"}}},
		{"let next = [", 0, 4, "xs", [][2]string{{"let next = [", "let xs = ["}, {"for(n in next): {\n\t\tif(n == 1): next <-", "for(n in xs): {\n\t\tif(n == 1): next <-"}, {"outer: for(n in next)", "outer: for(n in xs)"}}},
		{"let default", 0, 4, "d", [][2]string{{"let default = 1", "let d = 1"}, {"match(default)", "match(d)"}}},
		{"let result", 0, 4, "text", [][2]string{{"let result", "let text"}, {"println(result)", "println(text)"}}},
		{"let lock", 0, 4, "a", [][2]string{{"let lock", "let a"}, {"v = lock +", "v = a +"}}},
		{"let timeout", 0, 4, "a", [][2]string{{"let timeout", "let a"}, {"+ timeout", "+ a"}}},
		{"value: int", 0, 0, "scoped", [][2]string{{"Item struct [value: int", "Item struct [scoped: int"}, {"Item[value:", "Item[scoped:"}}},
		{"it = Item", 0, 0, "next", [][2]string{{"let it = Item", "let next = Item"}, {"it.next", "next.next"}}},
	} {
		want := contextualSrc
		for _, e := range tc.edits {
			if strings.Count(want, e[0]) != 1 {
				t.Fatalf("%q occurs %d times", e[0], strings.Count(want, e[0]))
			}
			want = strings.Replace(want, e[0], e[1], 1)
		}
		got, err := rh.rename(rh.at(tc.at, tc.n, tc.delta), tc.to)
		if err != nil {
			t.Errorf("rename %q to %q: %v", tc.at, tc.to, err)
		} else if got != want {
			t.Errorf("rename %q to %q: %s", tc.at, tc.to, firstDifference(got, want))
		}
	}
	for _, at := range []struct {
		at       string
		n, delta int
	}{
		{"View scoped", 0, 5}, {"scoped User", 0, 0}, {"scoped(a, b)", 0, 0}, {"scoped cl", 0, 0},
		{"let scoped scoped", 0, 4}, {"next <-", 0, 0}, {"next outer <-", 0, 0},
		{"Load result", 0, 5}, {"default: \"more", 0, 0}, {"default missing", 0, 0}, {"lock(&v", 0, 0},
	} {
		if got, err := rh.rename(rh.at(at.at, at.n, at.delta), "other"); err == nil {
			t.Errorf("the keyword in %q can be renamed: %s", at.at, firstDifference(got, contextualSrc))
		}
	}
	if _, err := rh.rename(rh.at("value: int", 0, 0), "own"); err == nil {
		t.Errorf("a field can be renamed to `own`")
	}
}

// The same words are highlighted as keywords, and as names, by where they stand.
func TestHighlightContextualWords(t *testing.T) {
	rh := newResultHarness(t, contextualSrc)
	var toks lsp.SemanticTokens
	rh.h.request("textDocument/semanticTokens/full", lsp.SemanticTokensParams{TextDocument: lsp.TextDocumentIdentifier{URI: rh.uri}}, &toks)
	kinds := map[lsp.Position]string{}
	line, col := 0, 0
	for i := 0; i+4 < len(toks.Data); i += 5 {
		if toks.Data[i] > 0 {
			line, col = line+int(toks.Data[i]), 0
		}
		col += int(toks.Data[i+1])
		kinds[lsp.Position{Line: line, Character: col}] = map[uint32]string{7: "variable", 8: "property", 12: "keyword"}[toks.Data[i+3]]
	}
	for _, tc := range []struct {
		at       string
		n, delta int
		want     string
	}{
		{"View scoped", 0, 5, "keyword"}, {"scoped User", 0, 0, "keyword"}, {"scoped(a, b)", 0, 0, "keyword"},
		{"scoped cl", 0, 0, "keyword"}, {"let scoped = 1", 0, 4, "variable"}, {"scoped + 1", 0, 0, "variable"},
		{"let scoped scoped", 0, 4, "keyword"}, {"let scoped scoped", 0, 11, "variable"}, {"scoped.name", 0, 0, "variable"},
		{"it.next", 0, 3, "property"}, {"next <-", 0, 0, "keyword"}, {"next outer <-", 0, 0, "keyword"},
		{"let next = [", 0, 4, "variable"}, {"Load result", 0, 5, "keyword"}, {"let result", 0, 4, "variable"},
		{"default: \"more", 0, 0, "keyword"}, {"let default", 0, 4, "variable"}, {"lock(&v", 0, 0, "keyword"},
		{"v = lock", 0, 4, "variable"},
	} {
		if got := kinds[rh.at(tc.at, tc.n, tc.delta)]; got != tc.want {
			t.Errorf("%q+%d is a %q, want %q", tc.at, tc.delta, got, tc.want)
		}
	}
}

func firstDifference(got, want string) string {
	g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
	for i := range w {
		if i >= len(g) || g[i] != w[i] {
			if i < len(g) {
				return "got " + g[i] + "\nwant " + w[i]
			}
			break
		}
	}
	return "the same lines"
}
