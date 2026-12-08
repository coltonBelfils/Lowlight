package tests

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"lowlight/internal/driver"
)

func TestIndexExprTrackCaller(t *testing.T) {
	t.Parallel()

	t.Run("ok_and_wrapper_forwarding", func(t *testing.T) {
		src := `define SeqBox struct [
	items: [int],
	last_line: int,
]

bind SeqBox.len = fn(self) int: self.items.len()
bind SeqBox.get = fn(self, i: int) ?int: self.items.get(i)

@track_caller
bind SeqBox.must_get = fn(self, i: int) int: {
	if(i < 0 or i >= self.items.len()): panic("SeqBox out of bounds")
	self.items[i] + caller_line() * 1000
}

define KvBox struct [
	pairs: #[string: int],
]

bind KvBox.len = fn(self) int: self.pairs.len()
bind KvBox.get = fn(self, k: string) ?int: self.pairs.get(k)

@track_caller
bind KvBox.must_get = fn(self, k: string) int: {
	if(self.pairs.get(k) as v): v + caller_line() * 1000
	else: panic("KvBox missing key")
}

@track_caller
bind read_seq = fn(b: SeqBox, i: int) int: b[i]

@track_caller
bind read_kv = fn(b: KvBox, k: string) int: b[k]

bind main = fn(): {
	let sb = SeqBox[items: [10, 20, 30], last_line: 0]
	let kb = KvBox[pairs: #["a": 5, "b": 9]]
	assert(sb[1] == 37020)
	assert(kb["b"] == 38009)
	assert(read_seq(sb, 2) == 39030)
	assert(read_kv(kb, "a") == 40005)
}
`
		runInlineStrict(t, "index_expr_track_caller_ok", src, false)
	})

	t.Run("trapping_must_get_reports_caller_site", func(t *testing.T) {
		root := projectRoot(t)
		src := `define SeqBox struct [
	items: [int],
]

bind SeqBox.len = fn(self) int: self.items.len()
bind SeqBox.get = fn(self, i: int) ?int: self.items.get(i)

@track_caller
bind SeqBox.must_get = fn(self, i: int) int: {
	if(i < 0 or i >= self.items.len()): panic("SeqBox out of bounds")
	self.items[i]
}

@track_caller
bind read_seq = fn(b: SeqBox, i: int) int: b[i]

bind main = fn(): {
	let sb = SeqBox[items: [10]]
	println(read_seq(sb, 5))
}
`
		for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
			t.Run(string(backend), func(t *testing.T) {
				var stdout, stderr bytes.Buffer
				rc, err := driver.Run(driver.Options{
					EntryPath:   filepath.Join(t.TempDir(), "index_panic.ll"),
					SrcOverride: src,
					ProjectRoot: root,
					Backend:     backend,
					Release:     false,
					ExtraCFlags: strictCFlags,
				}, nil, &stdout, &stderr)
				if err != nil {
					t.Fatalf("[%s] unexpected build error: %v", backend, err)
				}
				if rc == 0 {
					t.Fatalf("[%s] expected non-zero exit code on out-of-bounds must_get", backend)
				}
				errOut := stderr.String()
				if !strings.Contains(errOut, "index_panic.ll:19:") {
					t.Fatalf("[%s] expected panic to report index_panic.ll:19:, got:\n%s", backend, errOut)
				}
			})
		}
	})
}
