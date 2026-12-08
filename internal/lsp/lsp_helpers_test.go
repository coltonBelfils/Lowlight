package lsp

import (
	"strings"
	"testing"
)

func TestFindWordRangeInSpan(t *testing.T) {
	src := "bind main = fn(): {\n\tlet x = foo.x + 1\n\tfor(k in [x]): {}\n}\n"

	// Must skip `x` in `foo.x` on line 1? Wait: `let` has no `x`, verify standalone `x` vs qualified `foo.x`
	srcQual := "bind main = fn(): {\n\tfoo.x + x\n}\n"
	rngLine := Range{Start: Position{Line: 1, Character: 0}, End: Position{Line: 1, Character: 12}}
	got, ok := findWordRangeInSpan(srcQual, rngLine, "x")
	if !ok {
		t.Fatalf("expected standalone `x` match")
	}
	if got.Start.Character != 9 || got.End.Character != 10 {
		t.Fatalf("expected standalone `x` at col 9..10 (not foo.x), got %+v", got)
	}

	// Must skip substring inside `let` / `for` keywords (`et` inside `let`, `or` inside `for`).
	srcKw := "bind main = fn(): {\n\tlet et = 1\n\tfor(or_v in [1]): {}\n}\n"
	etLine := Range{Start: Position{Line: 1, Character: 0}, End: Position{Line: 1, Character: 14}}
	gotEt, ok := findWordRangeInSpan(srcKw, etLine, "et")
	if !ok {
		t.Fatalf("expected standalone `et` match")
	}
	if gotEt.Start.Character != 5 || gotEt.End.Character != 7 {
		t.Fatalf("expected `et` at col 5..7 (not inside `let`), got %+v", gotEt)
	}
	_ = src
}

func TestAppendDeclsTrailingBlanks(t *testing.T) {
	src := "bind main = fn(): {\n\tprintln(\"hi\")\n}\n\n\n"
	endPos := OffsetToLSP(src, len(src))
	appended := "bind helper = fn(): {\n\tprintln(\"helper\")\n}\n"
	act := &CodeAction{
		Title: "append helper",
		Edit: &WorkspaceEdit{
			Changes: map[string][]TextEdit{
				"file:///tmp/t.ll": {{
					Range:   Range{Start: endPos, End: endPos},
					NewText: appended,
				}},
			},
		},
	}
	formatActionEdits("file:///tmp/t.ll", src, "\t", act)
	got := applyEditsToSource(src, act.Edit.Changes["file:///tmp/t.ll"])
	if !strings.Contains(got, "bind helper = fn():") || !strings.Contains(got, "println(\"helper\")") {
		t.Fatalf("expected appended declaration not to be truncated, got:\n%q", got)
	}
}
