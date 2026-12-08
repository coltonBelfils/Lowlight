package tests

import (
	"sync"
	"testing"
)

// releaseModes lists the build modes an e2e test runs in. `go test -short` drops the
// release-mode variants: they repeat the debug run at -O2 and rarely catch anything the
// debug run (with sanitizers and leak checking) misses, but they cost a full rebuild.
func releaseModes() []bool {
	if testing.Short() {
		return []bool{false}
	}
	return []bool{false, true}
}

// cliBackendFlags lists the --backend spellings the CLI tests exercise. Under -short the
// explicit "--backend=llvm" run, a duplicate of the default, is dropped.
func cliBackendFlags() []string {
	if testing.Short() {
		return []string{"", "--backend=c11"}
	}
	return []string{"", "--backend=c11", "--backend=llvm"}
}

// shortDebugOutputs remembers debug-mode runInlineStrict output per (test, source) so a
// following release-mode call can be skipped under -short.
var shortDebugOutputs sync.Map

func shortKey(t *testing.T, src string) string {
	return t.Name() + "\x00" + src
}
