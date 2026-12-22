package lsp_test

import (
	"strings"
	"testing"

	"lowlight/internal/lsp"
)

func TestLSPConcurrencyLock(t *testing.T) {
	src := `import "std/raw"
import "std/time"

@unsafe_guarantee(Lockable)
define Mutex struct [p: raw.Ptr[int]]
bind Mutex.acquire = fn(self) raw.Ptr[int]: self.p
bind Mutex.release = fn(self): {}
bind Mutex.wait = fn(self, timeout_ns: int) bool: timeout_ns < 0

bind bump = fn(m: Mutex): {
	bind limit = time.Duration.from_secs(1.0)
	lock(&val in m) when(val > 0) timeout(limit): {
		val += 1
	}
}

bind main = fn(): bump(Mutex[p: unsafe raw.null[int]()])
`
	rh := newResultHarness(t, src)
	if diags := rh.h.waitDiagnostics(rh.uri); len(diags) != 0 {
		t.Fatalf("unexpected diagnostics: %+v", diags)
	}
	for _, at := range []lsp.Position{rh.at("&val in", 0, 2), rh.at("val > 0", 0, 1), rh.at("val += 1", 0, 1)} {
		if md := rh.hover(at); !strings.Contains(md, "val") || !strings.Contains(md, "int") {
			t.Errorf("hover on the locked variable: %q", md)
		}
		var edit lsp.WorkspaceEdit
		rh.h.request("textDocument/rename", lsp.RenameParams{
			TextDocument: lsp.TextDocumentIdentifier{URI: rh.uri}, Position: at, NewName: "n",
		}, &edit)
		if got := applyTextEdits(src, edit.Changes[rh.uri]); got != strings.NewReplacer("&val", "&n", "val > 0", "n > 0", "val +=", "n +=").Replace(src) {
			t.Errorf("rename:\n%s", got)
		}
	}
	if md := rh.hover(rh.at("(limit)", 0, 2)); !strings.Contains(md, "Duration") {
		t.Errorf("hover on the timeout: %q", md)
	}
}
