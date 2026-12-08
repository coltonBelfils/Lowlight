package lsp_test

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"lowlight/internal/lsp"
)

// send sends a request without waiting for its response.
func (h *rpcHarness) send(method string, params any) int {
	h.t.Helper()
	h.nextID++
	h.sendRaw(map[string]any{"jsonrpc": "2.0", "id": h.nextID, "method": method, "params": params})
	return h.nextID
}

// responseCode reads up to the response for id and returns its error code, or 0 for a result.
func (h *rpcHarness) responseCode(id int) int {
	h.t.Helper()
	for {
		var env struct {
			ID     *int               `json:"id"`
			Method string             `json:"method"`
			Error  *lsp.ResponseError `json:"error"`
		}
		if err := json.Unmarshal(h.readFrame(), &env); err != nil {
			h.t.Fatal(err)
		}
		if env.Method != "" || env.ID == nil {
			continue
		}
		if *env.ID != id {
			h.t.Fatalf("got the response for request %d, want %d", *env.ID, id)
		}
		if env.Error != nil {
			return env.Error.Code
		}
		return 0
	}
}

// A request waiting behind a slow one is cancelled without being run, and so is the slow one
// once its check ends; a request nobody cancelled still gets its result.
func TestCancelRequest(t *testing.T) {
	h, dir := openHarness(t)
	uri := lsp.PathToURI(filepath.Join(dir, "a.ll"))
	started, release := blockNextAnalysis(t)
	h.open(uri, debounceValidSrc)
	waitStarted(t, started)

	hover := lsp.TextDocumentPositionParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: uri},
		Position:     lsp.Position{Line: 1, Character: 3},
	}
	within(t, "sending requests and cancellations during a check", func() {
		running := h.send("textDocument/hover", hover)
		queued := h.send("textDocument/hover", hover)
		kept := h.send("textDocument/hover", hover)
		h.notify("$/cancelRequest", map[string]any{"id": running})
		h.notify("$/cancelRequest", map[string]any{"id": queued})
		h.notify("$/cancelRequest", map[string]any{"id": 9999}) // unknown ids are ignored
		h.notify("$/cancelRequest", map[string]any{"id": "no-such-request"})
		// The server reads messages in order, but the last cancellation may still be on its way.
		h.notify("$/setTrace", map[string]any{"value": "off"})
		release()
		for _, want := range []struct{ id, code int }{{running, lsp.ErrCodeRequestCancelled}, {queued, lsp.ErrCodeRequestCancelled}, {kept, 0}} {
			if got := h.responseCode(want.id); got != want.code {
				t.Errorf("request %d answered with code %d, want %d", want.id, got, want.code)
			}
		}
	})
}

// A cancellation that arrives after the response has no effect on a later request.
func TestCancelRequestAfterResponse(t *testing.T) {
	h, dir := openHarness(t)
	uri := lsp.PathToURI(filepath.Join(dir, "a.ll"))
	h.open(uri, debounceValidSrc)
	h.waitDiagnostics(uri)
	symbols := map[string]any{"textDocument": map[string]any{"uri": uri}}
	first := h.send("textDocument/documentSymbol", symbols)
	h.responseCode(first)
	h.notify("$/cancelRequest", map[string]any{"id": first})
	if code := h.responseCode(h.send("textDocument/documentSymbol", symbols)); code != 0 {
		t.Fatalf("got error code %d", code)
	}
}
