package lsp_test

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"lowlight/internal/lsp"
	"lowlight/internal/sema"
)

const (
	debounceValidSrc  = "bind main = fn(): {\n\tprintln(\"ok\")\n}\n"
	debounceBrokenSrc = "bind main = fn(): {\n\tprintln(missing_name)\n}\n"
)

func openHarness(t *testing.T) (*rpcHarness, string) {
	t.Helper()
	dir := t.TempDir()
	h := newHarness(t)
	h.request("initialize", lsp.InitializeParams{RootURI: lsp.PathToURI(repoRoot(t))}, nil)
	return h, dir
}

func (h *rpcHarness) open(uri, text string) {
	h.notify("textDocument/didOpen", lsp.DidOpenTextDocumentParams{
		TextDocument: lsp.TextDocumentItem{URI: uri, LanguageID: "lowlight", Version: 1, Text: text},
	})
}

func (h *rpcHarness) change(uri, text string) {
	h.notify("textDocument/didChange", map[string]any{
		"textDocument":   map[string]any{"uri": uri, "version": 2},
		"contentChanges": []map[string]any{{"text": text}},
	})
}

// blockNextAnalysis makes the next semantic check wait until release is called.
// started is closed once that check has begun.
func blockNextAnalysis(t *testing.T) (started <-chan struct{}, release func()) {
	t.Helper()
	startedCh, gate := make(chan struct{}), make(chan struct{})
	var first, once sync.Once
	restore := sema.SetTestIDEPanicHookForTest(func() {
		first.Do(func() {
			close(startedCh)
			<-gate
		})
	})
	release = func() { once.Do(func() { close(gate) }) }
	t.Cleanup(func() {
		release()
		restore()
	})
	return startedCh, release
}

func waitStarted(t *testing.T, started <-chan struct{}) {
	t.Helper()
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("background analysis never started")
	}
}

// within fails the test when fn doesn't finish in time, instead of hanging.
func within(t *testing.T, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out: %s", what)
	}
}

func TestDebounceBackgroundCoalescesEdits(t *testing.T) {
	t.Cleanup(lsp.SetAnalysisDebounceForTest(500 * time.Millisecond))
	h, dir := openHarness(t)
	uri := lsp.PathToURI(filepath.Join(dir, "a.ll"))
	h.open(uri, debounceValidSrc)
	h.waitDiagnostics(uri)

	var checks atomic.Int64
	t.Cleanup(sema.SetTestIDEPanicHookForTest(func() { checks.Add(1) }))
	within(t, "sending edits without reading replies", func() {
		for i := 0; i < 5; i++ {
			h.change(uri, fmt.Sprintf("bind main = fn(): println(missing_%d)\n", i))
			time.Sleep(30 * time.Millisecond) // long enough for a check that doesn't wait to start
		}
		h.change(uri, debounceValidSrc)
	})
	if got := h.waitDiagnostics(uri); len(got) != 0 {
		t.Fatalf("a burst of edits should publish only the last one's diagnostics, got %+v", got)
	}
	if n := checks.Load(); n != 1 {
		t.Fatalf("a burst of edits ran %d checks, want 1", n)
	}
}

func TestDebounceBackgroundDoesNotBlockRequests(t *testing.T) {
	h, dir := openHarness(t)
	uriA := lsp.PathToURI(filepath.Join(dir, "a", "a.ll"))
	uriB := lsp.PathToURI(filepath.Join(dir, "b", "b.ll"))
	h.open(uriA, debounceValidSrc)
	h.waitDiagnostics(uriA)

	started, release := blockNextAnalysis(t)
	h.open(uriB, debounceBrokenSrc)
	waitStarted(t, started)
	within(t, "hover while another document is being analyzed", func() {
		h.request("textDocument/hover", lsp.TextDocumentPositionParams{
			TextDocument: lsp.TextDocumentIdentifier{URI: uriA},
			Position:     lsp.Position{Line: 1, Character: 3},
		}, nil)
	})
	release()
	if got := h.waitDiagnostics(uriB); len(got) == 0 {
		t.Fatal("expected diagnostics for the broken document once its analysis finished")
	}
}

func TestDebounceBackgroundDropsStaleResults(t *testing.T) {
	h, dir := openHarness(t)
	uri := lsp.PathToURI(filepath.Join(dir, "a.ll"))
	started, release := blockNextAnalysis(t)
	h.open(uri, debounceBrokenSrc)
	waitStarted(t, started)
	h.change(uri, debounceValidSrc)
	// The reply proves the server has applied the edit.
	within(t, "unknown-command round trip", func() { h.requestAllowError("workspace/noSuchMethod") })
	release()
	if got := h.waitDiagnostics(uri); len(got) != 0 {
		t.Fatalf("diagnostics for replaced text were published: %+v", got)
	}
}

func TestDebounceBackgroundCloseWins(t *testing.T) {
	h, dir := openHarness(t)
	uri := lsp.PathToURI(filepath.Join(dir, "a", "a.ll"))
	other := lsp.PathToURI(filepath.Join(dir, "b", "b.ll"))
	started, release := blockNextAnalysis(t)
	h.open(uri, debounceBrokenSrc)
	waitStarted(t, started)
	h.notify("textDocument/didClose", map[string]any{"textDocument": map[string]any{"uri": uri}})
	if got := h.waitDiagnostics(uri); len(got) != 0 {
		t.Fatalf("closing should clear diagnostics, got %+v", got)
	}
	release()
	h.open(other, debounceValidSrc)
	h.waitDiagnostics(other)
	if got := h.diags[uri]; len(got) != 0 {
		t.Fatalf("diagnostics published after the document was closed: %+v", got)
	}
}

// Code actions read the server's own diagnostics, so a request right after an edit must
// not see those of the previous text.
func TestDebounceBackgroundCodeActionSeesLatestEdit(t *testing.T) {
	t.Cleanup(lsp.SetAnalysisDebounceForTest(time.Hour))
	h, dir := openHarness(t)
	uri := lsp.PathToURI(filepath.Join(dir, "a.ll"))
	h.open(uri, debounceValidSrc)
	h.waitDiagnostics(uri)
	h.change(uri, debounceBrokenSrc)
	within(t, "code action", func() {
		h.request("textDocument/codeAction", map[string]any{
			"textDocument": map[string]any{"uri": uri},
			"range":        lsp.Range{Start: lsp.Position{Line: 1}, End: lsp.Position{Line: 1, Character: 20}},
			"context":      map[string]any{"diagnostics": []any{}},
		}, nil)
	})
	if len(h.diags[uri]) == 0 {
		t.Fatal("expected the pending edit to be analyzed before the code action ran")
	}
}

func (h *rpcHarness) requestAllowError(method string) {
	h.t.Helper()
	h.nextID++
	id := h.nextID
	h.sendRaw(map[string]any{"jsonrpc": "2.0", "id": id, "method": method})
	for {
		var env struct {
			ID *int `json:"id"`
		}
		if err := json.Unmarshal(h.readFrame(), &env); err != nil {
			h.t.Fatal(err)
		}
		if env.ID != nil && *env.ID == id {
			return
		}
	}
}
