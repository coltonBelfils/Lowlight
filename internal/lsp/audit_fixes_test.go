package lsp_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lowlight/internal/lsp"
	"lowlight/internal/sema"
)

func openAuditDoc(t *testing.T, name, src string) (*rpcHarness, string) {
	t.Helper()
	h := newHarness(t)
	root := repoRoot(t)
	os.Setenv("LOWLIGHT_ROOT", root)
	t.Cleanup(func() { os.Unsetenv("LOWLIGHT_ROOT") })
	wsDir := t.TempDir()
	var initRes lsp.InitializeResult
	h.request("initialize", lsp.InitializeParams{RootURI: lsp.PathToURI(wsDir)}, &initRes)
	h.notify("initialized", map[string]any{})
	uri := lsp.PathToURI(filepath.Join(wsDir, name))
	h.notify("textDocument/didOpen", lsp.DidOpenTextDocumentParams{
		TextDocument: lsp.TextDocumentItem{URI: uri, LanguageID: "lowlight", Version: 1, Text: src},
	})
	h.waitDiagnostics(uri)
	return h, uri
}

func codeActionsAt(h *rpcHarness, uri, src string, start, end int, diags []lsp.Diagnostic) map[string]lsp.CodeAction {
	var actions []lsp.CodeAction
	h.request("textDocument/codeAction", lsp.CodeActionParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: uri},
		Range:        lsp.Range{Start: lsp.OffsetToLSP(src, start), End: lsp.OffsetToLSP(src, end)},
		Context:      lsp.CodeActionContext{Diagnostics: diags},
	}, &actions)
	out := make(map[string]lsp.CodeAction)
	for _, a := range actions {
		out[a.Title] = a
	}
	return out
}

// LOW-421: the missing-field quick fix inserts into the field list, not the type-argument list.
func TestMissingFieldQuickFixGenericLiteral(t *testing.T) {
	src := "define Box[T] struct [\n\tval: T,\n]\n\nbind main = fn() int: {\n\tlet b = Box[int][]\n\t0\n}\n"
	h, uri := openAuditDoc(t, "box.ll", src)
	diags := h.diags[uri]
	off := strings.Index(src, "Box[int][]")
	acts := codeActionsAt(h, uri, src, off, off+len("Box[int][]"), diags)
	act, ok := acts["Populate missing fields for 'Box'"]
	if !ok || act.Edit == nil {
		t.Fatalf("missing-field quick fix not offered; diags=%+v actions=%v", diags, acts)
	}
	edits := act.Edit.Changes[uri]
	if len(edits) != 1 {
		t.Fatalf("expected one edit, got %+v", edits)
	}
	got := applyEdit(src, edits[0])
	if !strings.Contains(got, `Box[int][val: panic("todo")]`) {
		t.Fatalf("bad quick fix result:\n%s", got)
	}
}

// LOW-422: inverting `(a == 1) and (b == 2)` negates the whole condition.
func TestInvertIfKeepsConditionPrecedence(t *testing.T) {
	src := "bind f = fn(a: int, b: int) int: {\n\tif((a == 1) and (b == 2)): {\n\t\t10\n\t} else: {\n\t\t20\n\t}\n}\n"
	h, uri := openAuditDoc(t, "invert.ll", src)
	off := strings.Index(src, "10\n")
	acts := codeActionsAt(h, uri, src, off, off, nil)
	act, ok := acts["Invert 'if' / 'else' branches"]
	if !ok || act.Edit == nil {
		t.Fatalf("invert action not offered: %v", acts)
	}
	var all string
	for _, e := range act.Edit.Changes[uri] {
		all += e.NewText + "\n"
	}
	if !strings.Contains(all, "not ((a == 1) and (b == 2))") {
		t.Fatalf("expected the whole condition negated, got edits:\n%s", all)
	}
}

func applyEdit(src string, e lsp.TextEdit) string {
	start := lsp.LSPToOffset(src, e.Range.Start)
	end := lsp.LSPToOffset(src, e.Range.End)
	return src[:start] + e.NewText + src[end:]
}

// LOW-416: the @derive quick fix for a type in another open file edits that file's unsaved buffer,
// not the (shorter) copy on disk.
func TestDeriveQuickFixUsesOpenBuffer(t *testing.T) {
	h := newHarness(t)
	os.Setenv("LOWLIGHT_ROOT", repoRoot(t))
	t.Cleanup(func() { os.Unsetenv("LOWLIGHT_ROOT") })
	wsDir := t.TempDir()
	var initRes lsp.InitializeResult
	h.request("initialize", lsp.InitializeParams{RootURI: lsp.PathToURI(wsDir)}, &initRes)
	h.notify("initialized", map[string]any{})

	libDir := filepath.Join(wsDir, "geo")
	if err := os.MkdirAll(libDir, 0o755); err != nil {
		t.Fatal(err)
	}
	libPath := filepath.Join(libDir, "geo.ll")
	diskSrc := "define P struct [\n\tx: int,\n]\n"
	if err := os.WriteFile(libPath, []byte(diskSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	// The open buffer has more text above the type than the file on disk.
	bufSrc := "// Points.\n// A second comment line that is not on disk yet.\n\ndefine P struct [\n\tx: int,\n]\n"
	libURI := lsp.PathToURI(libPath)
	h.notify("textDocument/didOpen", lsp.DidOpenTextDocumentParams{
		TextDocument: lsp.TextDocumentItem{URI: libURI, LanguageID: "lowlight", Version: 1, Text: bufSrc},
	})
	h.waitDiagnostics(libURI)

	mainSrc := "import \"./geo\"\n\nbind main = fn(): println(geo.P[x: 1] == geo.P[x: 1])\n"
	mainURI := lsp.PathToURI(filepath.Join(wsDir, "main.ll"))
	h.notify("textDocument/didOpen", lsp.DidOpenTextDocumentParams{
		TextDocument: lsp.TextDocumentItem{URI: mainURI, LanguageID: "lowlight", Version: 1, Text: mainSrc},
	})
	diags := h.waitDiagnostics(mainURI)
	acts := codeActionsAt(h, mainURI, mainSrc, 0, len(mainSrc), diags)
	act, ok := acts["Add `@derive(Equatable)` to `P`"]
	if !ok || act.Edit == nil {
		t.Fatalf("derive quick fix not offered; diags=%+v actions=%v", diags, acts)
	}
	edits := act.Edit.Changes[libURI]
	if len(edits) != 1 {
		t.Fatalf("expected one edit to geo.ll, got %+v", act.Edit.Changes)
	}
	got := applyEdit(bufSrc, edits[0])
	if !strings.Contains(got, "\n\n@derive(Equatable)\ndefine P struct [") {
		t.Fatalf("edit landed in the wrong place:\n%s", got)
	}
}

func TestCheckForIDERecoverLogsWindowMessage(t *testing.T) {
	restore := sema.SetTestIDEPanicHookForTest(func() {
		panic("forced lsp ide panic")
	})
	defer restore()

	h := newHarness(t)
	root := repoRoot(t)
	os.Setenv("LOWLIGHT_ROOT", root)
	t.Cleanup(func() { os.Unsetenv("LOWLIGHT_ROOT") })
	wsDir := t.TempDir()
	var initRes lsp.InitializeResult
	h.request("initialize", lsp.InitializeParams{RootURI: lsp.PathToURI(wsDir)}, &initRes)
	h.notify("initialized", map[string]any{})

	uri := lsp.PathToURI(filepath.Join(wsDir, "main.ll"))
	h.notify("textDocument/didOpen", lsp.DidOpenTextDocumentParams{
		TextDocument: lsp.TextDocumentItem{URI: uri, LanguageID: "lowlight", Version: 1, Text: "bind main = fn(): {}\n"},
	})

	var sawLog bool
	var sawDiags bool
	for !(sawLog && sawDiags) {
		raw := h.readFrame()
		var env struct {
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(raw, &env); err != nil {
			t.Fatalf("unmarshal frame: %v", err)
		}
		switch env.Method {
		case "window/logMessage":
			var lp lsp.LogMessageParams
			if err := json.Unmarshal(env.Params, &lp); err != nil {
				t.Fatalf("unmarshal logMessage: %v", err)
			}
			if lp.Type != 1 || !strings.Contains(lp.Message, "forced lsp ide panic") || !strings.Contains(lp.Message, "CheckForIDEWithOptions") {
				t.Fatalf("unexpected logMessage: %+v", lp)
			}
			sawLog = true
		case "textDocument/publishDiagnostics":
			sawDiags = true
		}
	}
}
