package lsp_test

import (
	"strings"
	"testing"

	"lowlight/internal/lsp"
)

const refSrc = `// A tree node.
define Node struct [
	// What it is called.
	name: string,
	parent?: ?Ref[Node],
	depth: int,
]

// Makes the name longer.
bind Node.grow = fn(&self): {
	self.name.push("!")
}

bind Node.into_depth = fn(own self) int: self.depth

bind climb = fn(n: Ref[Node]) int:
	if(n.parent? as p): p.depth else: n.depth

bind main = fn(): {
	let arena = Arena.new()
	let root = arena.alloc(Node[name: "root", parent?: none, depth: 0])
	root.grow()
	println(root.name)
	println(climb(root))
	println(root.parent?.name ?? "")
}
`

// A reference has the members of what it points at.
func TestLSPRefMembers(t *testing.T) {
	rh := newResultHarness(t, refSrc)
	if diags := rh.h.waitDiagnostics(rh.uri); len(diags) != 0 {
		t.Fatalf("unexpected diagnostics: %+v", diags)
	}
	for _, c := range []struct{ at, find, want, def string }{
		{"root.name)", "name", "What it is called", "name: string,"},
		{"root.grow()", "grow", "Makes the name longer", "Node.grow"},
		{"p.depth", "depth", "depth: int", "depth: int,"},
		{"root = arena", "root", "Ref[Node]", ""},
		{"Ref[Node],", "Ref", "A reference to a T", ""},
	} {
		at := rh.at(c.at, 0, strings.Index(c.at, c.find)+1)
		if md := rh.hover(at); !strings.Contains(md, c.want) {
			t.Errorf("hover on %s: want %q, got %q", c.at, c.want, md)
		}
		if c.def == "" {
			continue
		}
		var loc lsp.Location
		rh.h.request("textDocument/definition", lsp.TextDocumentPositionParams{
			TextDocument: lsp.TextDocumentIdentifier{URI: rh.uri}, Position: at,
		}, &loc)
		if want := rh.at(c.def, 0, 0).Line; loc.URI != rh.uri || loc.Range.Start.Line != want {
			t.Errorf("definition of %s: want line %d, got %+v", c.at, want, loc)
		}
	}
	for _, c := range []struct {
		at   string
		find string
		want []string
		not  []string
	}{
		{"root.name)", ".", []string{"name", "parent?", "depth", "grow", "copy", "eq", "hash"}, []string{"target", "_at", "into_depth"}},
		{"parent?.name", ".", []string{"name", "parent?", "depth", "copy", "eq", "hash"}, []string{"target", "_at", "into_depth", "grow"}},
	} {
		got := rh.complete(rh.at(c.at, 0, strings.Index(c.at, c.find)+1))
		if missing := containsAll(got, c.want...); len(missing) > 0 {
			t.Errorf("completion at %s misses %v; got %v", c.at, missing, got)
		}
		for _, n := range c.not {
			if len(containsAll(got, n)) == 0 {
				t.Errorf("completion at %s offers %s", c.at, n)
			}
		}
	}
	var loc lsp.Location
	rh.h.request("textDocument/typeDefinition", lsp.TextDocumentPositionParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: rh.uri}, Position: rh.at("root.grow()", 0, 1),
	}, &loc)
	if want := rh.at("define Node", 0, 0).Line; loc.URI != rh.uri || loc.Range.Start.Line != want {
		t.Errorf("type definition of root: want line %d, got %+v", want, loc)
	}
}
