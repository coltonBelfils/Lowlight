package tests

import (
	"bytes"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"lowlight/internal/driver"
)

const fpContractSrc = `
bind fma_like = fn(a: float, b: float, c: float) float: a * b + c

bind main = fn(): {
	let x = fma_like(1.5, 2.25, 0.125)
	println("${x}")
}
`

// TestFPContractLLVM checks that --release LLVM builds mark float add/sub/mul `contract`
// (allowing fused multiply-add like C11's -ffp-contract=on), and that debug builds and
// --strict-fp do not.
func TestFPContractLLVM(t *testing.T) {
	t.Parallel()
	root := projectRoot(t)
	entry := filepath.Join(t.TempDir(), "fp.ll")
	emit := func(release, strict bool) string {
		ir, _, err := driver.EmitLLVM(driver.Options{EntryPath: entry, SrcOverride: fpContractSrc, ProjectRoot: root, Release: release, StrictFP: strict})
		if err != nil {
			t.Fatalf("EmitLLVM release=%v strict=%v: %v", release, strict, err)
		}
		return ir
	}
	contract := regexp.MustCompile(`= f(mul|add|sub) contract double`)
	if got := emit(true, false); !contract.MatchString(got) {
		t.Fatalf("--release LLVM IR has no `contract` float ops")
	}
	for _, c := range []struct{ release, strict bool }{{false, false}, {true, true}} {
		if got := emit(c.release, c.strict); strings.Contains(got, " contract ") {
			t.Fatalf("release=%v strict=%v: unexpected `contract` flag in LLVM IR", c.release, c.strict)
		}
	}

	// The program prints the same value in every mode on both backends.
	for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
		for _, c := range []struct{ release, strict bool }{{false, false}, {true, false}, {true, true}} {
			var stdout, stderr bytes.Buffer
			rc, err := driver.Run(driver.Options{EntryPath: entry, SrcOverride: fpContractSrc, ProjectRoot: root, Backend: backend, Release: c.release, StrictFP: c.strict}, nil, &stdout, &stderr)
			if err != nil || rc != 0 {
				t.Fatalf("%s release=%v strict=%v: rc=%d err=%v\n%s", backend, c.release, c.strict, rc, err, stderr.String())
			}
			if strings.TrimSpace(stdout.String()) != "3.5" {
				t.Fatalf("%s release=%v strict=%v: got %q", backend, c.release, c.strict, stdout.String())
			}
		}
	}
}
