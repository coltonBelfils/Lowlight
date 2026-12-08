package tests

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"lowlight/internal/driver"
)

func TestComprehensionTrackCaller(t *testing.T) {
	t.Parallel()

	t.Run("bitset_and_custom_collectable", func(t *testing.T) {
		src := `import "std/collections"

define LogBox struct [
	lines: [int],
]

@track_caller
bind LogBox.push = fn(&self, item: own int): {
	self.lines.push(item + caller_line() * 1000)
}

bind main = fn(): {
	let bs = for(i in [1, 2, 3]) collections.BitSet: i
	assert(bs.len() == 3 and bs.contains(1) and bs.contains(2) and bs.contains(3))

	let log1 = for(i in 0..2) LogBox: i
	let log2 = for(i in 0..2) LogBox: {
		if(i == 0): next <- 10
		20
	}
	assert(log1.lines[0] == 16000 and log1.lines[1] == 16001)
	assert(log2.lines[0] == 18010 and log2.lines[1] == 17020)
}
`
		runInlineStrict(t, "comp_track_caller_ok", src, false)
	})

	t.Run("bitset_panic_reports_comprehension_site", func(t *testing.T) {
		root := projectRoot(t)
		src := `import "std/collections"

bind main = fn(): {
	let bs = for(i in [1, -1]) collections.BitSet: i
	println(bs.len())
}
`
		for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
			t.Run(string(backend), func(t *testing.T) {
				var stdout, stderr bytes.Buffer
				rc, err := driver.Run(driver.Options{
					EntryPath:   filepath.Join(t.TempDir(), "comp_panic.ll"),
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
					t.Fatalf("[%s] expected non-zero exit code on negative BitSet item", backend)
				}
				errOut := stderr.String()
				if !strings.Contains(errOut, "comp_panic.ll:4:") {
					t.Fatalf("[%s] expected panic to report comp_panic.ll:4:, got:\n%s", backend, errOut)
				}
				if strings.Contains(errOut, "bitset.ll") {
					t.Fatalf("[%s] panic should not point into bitset.ll, got:\n%s", backend, errOut)
				}
			})
		}
	})
}
