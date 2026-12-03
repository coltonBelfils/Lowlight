package tests

import (
	"fmt"
	"strings"
	"testing"

	"lowlight/internal/driver"
)

// TestArrayBoundsCheckEdges exercises ll_check_bounds (fixed arrays) at the edges on both
// backends: the single unsigned compare must still reject negative indices and idx == len,
// and accept the last element.
func TestArrayBoundsCheckEdges(t *testing.T) {
	t.Parallel()
	const prog = `
bind pick = fn(i: int) int: {
	let arr = [4: 10, 20, 30, 40]
	arr[i]
}

bind main = fn(): {
	println("got=${pick(%d)}")
}
`
	cases := []struct {
		idx     int
		wantOut string
		wantErr string
	}{
		{3, "got=40\n", ""},
		{0, "got=10\n", ""},
		{-1, "", "index -1 out of bounds for length 4"},
		{4, "", "index 4 out of bounds for length 4"},
		{-5000000000, "", "index -5000000000 out of bounds for length 4"},
	}
	for _, tc := range cases {
		src := fmt.Sprintf(prog, tc.idx)
		for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
			rc, stdout, stderr := runPanicking(t, "bounds_edges", src, backend)
			if tc.wantErr == "" {
				if rc != 0 || stdout != tc.wantOut {
					t.Fatalf("[%s idx=%d] rc=%d stdout=%q stderr=%q, want %q", backend, tc.idx, rc, stdout, stderr, tc.wantOut)
				}
				continue
			}
			if rc != 1 || !strings.Contains(stderr, tc.wantErr) || strings.Contains(stdout, "got=") {
				t.Fatalf("[%s idx=%d] rc=%d stdout=%q stderr=%q, want rc=1 and %q", backend, tc.idx, rc, stdout, stderr, tc.wantErr)
			}
		}
	}
}
