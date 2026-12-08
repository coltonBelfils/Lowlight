package docgen

import (
	"strings"
	"testing"
)

func TestRenderModuleSrcLink(t *testing.T) {
	pg := modulePageData{
		ModName: "std/http",
		Slug:    "std_http",
		Funcs: []*SymbolEntry{
			{
				FullName:  "get",
				Signature: "bind get = fn(url: string) RequestResult",
				Line:      42,
			},
		},
	}
	idx := &SymbolIndex{}
	md := renderModuleMarkdown(pg, idx)
	if !strings.Contains(md, "([src](std/http/http.ll#L42))") {
		t.Fatalf("expected fallback [src] link std/http/http.ll#L42, got:\n%s", md)
	}
}
