package lsp_test

import (
	"slices"
	"strings"
	"testing"

	"lowlight/internal/lsp"
)

// The names of std/raw behave like those of any other package, although the compiler builds most of
// them in: hover shows their documentation, and go to definition finds it.
func TestLSPRawNames(t *testing.T) {
	src := `import "std/raw"

bind main = fn(): unsafe {
	let p = raw.alloc[int](2)
	p.write(1)
	let q = p.add(1).cast[u8]()
	println(raw.strlen(q))
	raw.free(p)
	let cell: raw.Cell[int] = raw.Cell[int].new(1)
	println(raw.atomic_load(cell.get(), Ordering.seq_cst))
}
`
	rh := newResultHarness(t, src)
	if diags := rh.h.waitDiagnostics(rh.uri); len(diags) != 0 {
		t.Fatalf("unexpected diagnostics: %+v", diags)
	}
	for _, c := range []struct{ at, want, file string }{
		{"alloc[int]", "with every byte zero", "memory.ll"},
		{"write(1)", "holds no value yet", "ptr.ll"},
		{"add(1)", "further on", "ptr.ll"},
		{"cast[u8]", "pointer to a U", "ptr.ll"},
		{"strlen(q)", "before the zero", "c.ll"},
		{"free(p)", "Freeing a null pointer", "memory.ll"},
		{"Cell[int] =", "through a read-only borrow", "cell.ll"},
		{"atomic_load(", "Reads the integer", "atomic.ll"},
	} {
		at := rh.at(c.at, 0, 1)
		if md := rh.hover(at); !strings.Contains(md, c.want) {
			t.Errorf("hover on %s: want %q, got %q", c.at, c.want, md)
		}
		var loc lsp.Location
		rh.h.request("textDocument/definition", lsp.TextDocumentPositionParams{
			TextDocument: lsp.TextDocumentIdentifier{URI: rh.uri}, Position: at,
		}, &loc)
		if !strings.HasSuffix(loc.URI, "std/raw/"+c.file) {
			t.Errorf("definition of %s: want %s, got %+v", c.at, c.file, loc)
		}
	}
}

func TestLSPRawCompletion(t *testing.T) {
	src := `import "std/raw"

bind main = fn(): unsafe {
	let p = raw.alloc[int](2)
	p.write(1)
	raw.free(p)
}
`
	rh := newResultHarness(t, src)
	for _, c := range []struct {
		at   string
		want []string
	}{
		{"raw.free", []string{"alloc", "free", "null", "addr_of", "copy_bytes", "c_str", "atomic_add", "Ptr", "Cell", "Buffer"}},
		{"p.write", []string{"add", "cast", "addr", "is_null", "read", "write"}},
	} {
		got := rh.complete(rh.at(c.at, 0, strings.Index(c.at, ".")+1))
		if missing := containsAll(got, c.want...); len(missing) > 0 {
			t.Errorf("completion at %s misses %v; got %v", c.at, missing, got)
		}
		if slices.ContainsFunc(got, func(n string) bool { return strings.HasPrefix(n, "_") }) {
			t.Errorf("completion at %s offers private names: %v", c.at, got)
		}
	}
}
