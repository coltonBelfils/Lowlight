package lsp_test

import (
	"strings"
	"testing"

	"lowlight/internal/lsp"
)

// The names in `scoped(a, b)` are uses of the parameters: hover, go-to-definition, references and rename
// treat them so.
func TestLSPResultSources(t *testing.T) {
	const src = `bind longest = fn(
	first: string,
	second: string,
) scoped(first, second) string: if(first.len() >= second.len()): first else: second

define Dir struct [ owner: string, ]

bind Dir.either = fn(self, other: string) scoped(self, other) string:
	longest(self.owner, other)

bind call = fn(f: cl(t: string) scoped(t) string) string: f("d").copy()

bind main = fn(): {
	let d = Dir[owner: "ab".copy()]
	println(longest("a", "b"))
	println(d.either("c"))
	println(call(cl(
		text: string,
	) scoped(text) string: text))
}

define Picks interface [
	choose: fn(self, left: string, right: string) scoped(self, left, right) string,
	keep: fn(self, crew: Arena, job: scoped(crew) own cl()),
]

bind via = fn(
	g: fn(one: string, two: string) scoped(one, two) string,
): println(g("a", "b"))

define Maker[T] interface [
	make: fn(self, near: string) scoped(near) string,
]
`
	rh := newResultHarness(t, src)
	if diags := rh.h.waitDiagnostics(rh.uri); len(diags) != 0 {
		t.Fatalf("unexpected diagnostics: %+v", diags)
	}
	for _, c := range []struct {
		at, name string
		line     int
	}{
		{"scoped(first", "first", 1},
		{"scoped(first, second", "second", 2},
		{"scoped(self, other", "other", 7},
		{") scoped(text", "text", 17},
		{"scoped(self, left", "left", 22},
		{"scoped(self, left, right", "right", 22},
		{"scoped(one", "one", 27},
		{"scoped(one, two", "two", 27},
		{"scoped(near", "near", 31},
	} {
		pos := rh.at(c.at, 0, len(c.at)-len(c.name)+1)
		if md := rh.hover(pos); !strings.Contains(md, c.name+": string") {
			t.Errorf("hover on %q: %q", c.name, md)
		}
		if got := rh.definitionLine(pos); got != c.line {
			t.Errorf("definition of %q = line %d, want %d", c.name, got, c.line)
		}
		for _, at := range []string{c.at, c.name + ": string"} {
			from := rh.at(at, 0, strings.LastIndex(at, c.name)+1)
			var edit lsp.WorkspaceEdit
			rh.h.request("textDocument/rename", lsp.RenameParams{
				TextDocument: lsp.TextDocumentIdentifier{URI: rh.uri},
				Position:     from,
				NewName:      "renamed",
			}, &edit)
			got := applyTextEdits(src, edit.Changes[rh.uri])
			want := strings.ReplaceAll(src, c.name, "renamed")
			if got != want {
				t.Errorf("rename of %q from %q:\n%s", c.name, at, got)
			}
		}
	}
}

// The name in a field's `scoped(arena)` is a use of that field.
func TestLSPFieldScopedToSibling(t *testing.T) {
	const src = `define Node struct [ value: int, ]

define Stack struct [
	arena: Arena,
	head?: scoped(arena) ?Ref[Node],
	all: scoped(arena) [Ref[Node]],
]

bind Stack.push = fn(&self): { self.head? = self.arena.alloc(Node[value: 1]) }

bind main = fn(): {
	let s = Stack[arena: Arena.new(), head?: none, all: []]
	s.push()
}
`
	rh := newResultHarness(t, src)
	if diags := rh.h.waitDiagnostics(rh.uri); len(diags) != 0 {
		t.Fatalf("unexpected diagnostics: %+v", diags)
	}
	pos := rh.at("head?: scoped(arena", 0, len("head?: scoped(")+1)
	if md := rh.hover(pos); !strings.Contains(md, "arena: Arena") {
		t.Errorf("hover: %q", md)
	}
	if got := rh.definitionLine(pos); got != 3 {
		t.Errorf("definition = line %d, want 3", got)
	}
	want := strings.NewReplacer("arena", "mem").Replace(src)
	for _, from := range []lsp.Position{pos, rh.at("arena: Arena,", 0, 1), rh.at("self.arena", 0, len("self.")+1)} {
		var edit lsp.WorkspaceEdit
		rh.h.request("textDocument/rename", lsp.RenameParams{
			TextDocument: lsp.TextDocumentIdentifier{URI: rh.uri},
			Position:     from,
			NewName:      "mem",
		}, &edit)
		if got := applyTextEdits(src, edit.Changes[rh.uri]); got != want {
			t.Errorf("rename from %v:\n%s", from, got)
		}
	}
}

// `scoped` is highlighted as a keyword after `let` and before a result type, and its variable hovers like
// any other.
func TestLSPLetScoped(t *testing.T) {
	const src = `define Dir struct [ owner: string, ]
bind Dir.get = fn(self) scoped string: self.owner

bind main = fn(): {
	let d = Dir[owner: "ab".copy()]
	let scoped who = d.get()
	println(who)
}
`
	rh := newResultHarness(t, src)
	if diags := rh.h.waitDiagnostics(rh.uri); len(diags) != 0 {
		t.Fatalf("unexpected diagnostics: %+v", diags)
	}
	if md := rh.hover(rh.at("println(who", 0, len("println(")+1)); !strings.Contains(md, "who: string") {
		t.Errorf("hover on the variable: %q", md)
	}
	if md := rh.hover(rh.at("let scoped", 0, len("let ")+1)); !strings.Contains(md, "borrowed") {
		t.Errorf("hover on `scoped`: %q", md)
	}
	var toks lsp.SemanticTokens
	rh.h.request("textDocument/semanticTokens/full", lsp.SemanticTokensParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: rh.uri},
	}, &toks)
	const keyword = 12 // index of "keyword" in the legend
	for _, at := range []lsp.Position{rh.at("scoped string", 0, 0), rh.at("scoped who", 0, 0)} {
		line, col, got := 0, 0, -1
		for i := 0; i+4 < len(toks.Data); i += 5 {
			if toks.Data[i] > 0 {
				line, col = line+int(toks.Data[i]), 0
			}
			col += int(toks.Data[i+1])
			if line == at.Line && col == at.Character {
				got = int(toks.Data[i+3])
			}
		}
		if got != keyword {
			t.Errorf("token at %d:%d has type %d, want keyword (%d)", at.Line, at.Character, got, keyword)
		}
	}
}

// The types written in a function type can be hovered and followed like any other.
func TestLSPTypesInFunctionTypes(t *testing.T) {
	const src = `define Node struct [ value: int, ]
define Tree struct [ value: int, ]

bind use = fn(f: fn(a: Node) Tree, g: cl(Node) scoped(g2) Tree): {}
define Ops interface [ visit: fn(self, n: Node, f: fn(Tree)) Tree, ]
bind main = fn(): { let h: fn(a: Node) int = fn(a: Node) int: a.value; println(h(Node[value: 1])) }
`
	rh := newResultHarness(t, src)
	for _, c := range []struct {
		at, name string
		line     int
	}{
		{"fn(a: Node", "Node", 0}, {"fn(a: Node) Tree", "Tree", 1}, {"cl(Node", "Node", 0},
		{"n: Node", "Node", 0}, {"f: fn(Tree", "Tree", 1}, {"fn(Tree)) Tree", "Tree", 1}, {"let h: fn(a: Node", "Node", 0},
	} {
		pos := rh.at(c.at, 0, len(c.at)-len(c.name)+1)
		if md := rh.hover(pos); !strings.Contains(md, "define "+c.name+" struct") {
			t.Errorf("hover on %q: %q", c.at, md)
		}
		if got := rh.definitionLine(pos); got != c.line {
			t.Errorf("definition of %q = line %d, want %d", c.at, got, c.line)
		}
	}
}
