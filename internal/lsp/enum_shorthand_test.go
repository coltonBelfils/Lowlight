package lsp_test

import (
	"strings"
	"testing"

	"lowlight/internal/lsp"
)

const enumShorthandSrc = `define Color enum [
	// Like a tree.
	green,
	red,
]

define Shape enum [empty, circle: int]

bind paint = fn(c: Color): {}
bind draw = fn(s: Shape): {}

bind main = fn(): {
	paint(_.green)
	draw(_.circle(2))
	paint(Color.red)
}
`

func TestLSPEnumShorthandNavigation(t *testing.T) {
	rh := newResultHarness(t, enumShorthandSrc)
	if diags := rh.h.waitDiagnostics(rh.uri); len(diags) != 0 {
		t.Fatalf("unexpected diagnostics: %+v", diags)
	}
	if md := rh.hover(rh.at("_.green", 0, 3)); !strings.Contains(md, "Color.green") || !strings.Contains(md, "Like a tree") {
		t.Errorf("hover on variant: %q", md)
	}
	if md := rh.hover(rh.at("_.circle", 0, 3)); !strings.Contains(md, "circle") || !strings.Contains(md, "Shape") {
		t.Errorf("hover on payload variant: %q", md)
	}
	if md := rh.hover(rh.at("_.green", 0, 0)); !strings.Contains(md, "Color") {
		t.Errorf("hover on `_`: %q", md)
	}
	if got := rh.definitionLine(rh.at("_.green", 0, 3)); got != 2 {
		t.Errorf("definition of variant = line %d, want 2", got)
	}
	if got := rh.definitionLine(rh.at("_.circle", 0, 3)); got != 6 {
		t.Errorf("definition of payload variant = line %d, want 6", got)
	}

	rename := func(pos lsp.Position, to string) []lsp.TextEdit {
		var edit lsp.WorkspaceEdit
		rh.h.request("textDocument/rename", lsp.RenameParams{
			TextDocument: lsp.TextDocumentIdentifier{URI: rh.uri}, Position: pos, NewName: to,
		}, &edit)
		return edit.Changes[rh.uri]
	}
	has := func(edits []lsp.TextEdit, start lsp.Position) bool {
		for _, e := range edits {
			if e.Range.Start == start {
				return true
			}
		}
		return false
	}
	if edits := rename(rh.at("green,", 0, 1), "lime"); len(edits) != 2 || !has(edits, rh.at("_.green", 0, 2)) {
		t.Errorf("renaming the variant: %+v", edits)
	}
	if edits := rename(rh.at("Color enum", 0, 1), "Paint"); len(edits) != 3 || has(edits, rh.at("_.green", 0, 0)) {
		t.Errorf("renaming the enum must leave `_` alone: %+v", edits)
	}
}

func TestLSPEnumShorthandInlayHints(t *testing.T) {
	rh := newResultHarness(t, enumShorthandSrc)
	rh.h.waitDiagnostics(rh.uri)
	var hints []lsp.InlayHint
	rh.h.request("textDocument/inlayHint", lsp.InlayHintParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: rh.uri},
		Range:        lsp.Range{End: lsp.Position{Line: 40}},
	}, &hints)
	got := map[lsp.Position]string{}
	for _, h := range hints {
		if h.Kind == lsp.InlayHintType {
			got[h.Position] = h.Label
		}
	}
	if len(got) != 2 || got[rh.at("_.green", 0, 1)] != "Color" || got[rh.at("_.circle", 0, 1)] != "Shape" {
		t.Errorf("hints: %+v", hints)
	}
}

func TestLSPEnumShorthandCompletion(t *testing.T) {
	for _, tc := range []struct{ stmt, want, not string }{
		{"paint(_.)", "green", "empty"},
		{"paint(_.gr)", "green", "red"},
		{"draw(_.)", "circle", "green"},
		{"let c: ?Color = _.", "red", "empty"},
		{"let b = Color.red == _.", "green", "empty"},
		{"show(1, _.)", "green", "empty"},
		{"look(!.)", "missing", "green"},
		{"look(!.mi)", "missing", "value"},
		{"look(_.)", "", "missing"},
		{"paint(!.)", "", "green"},
		{"let n: int = _.", "", "green"},
		{"let n = _.", "", "green"},
	} {
		src := strings.Replace(enumShorthandSrc, "paint(_.green)\n", tc.stmt+"\n", 1) +
			"\nbind show[T] = fn(v: T, c: Color): {}\ndefine Lookup result [value: int, missing]\nbind look = fn(r!: Lookup): {}\n"
		rh := newResultHarness(t, src)
		got := rh.complete(rh.at(tc.stmt, 0, len(strings.TrimSuffix(tc.stmt, ")"))))
		if tc.want != "" && len(containsAll(got, tc.want)) > 0 || len(containsAll(got, tc.not)) == 0 {
			t.Errorf("%s: got %v", tc.stmt, got)
		}
	}
}
