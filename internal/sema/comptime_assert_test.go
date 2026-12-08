package sema_test

import (
	"strings"
	"testing"
)

func TestComptimeAssertErrors(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{`comptime assert(1 + 1 == 3, "math is ${1 + 1}")`, "compile-time assertion failed: math is 2"},
		{`comptime assert(5)`, "expects `bool`"},
		{"bind n = args().len()\ncomptime assert(n == 1)", "cannot read runtime `bind` global"},
		{`comptime println("x")`, "expected `if` or `assert` after top-level `comptime`"},
		{`comptime assert(true) and true`, "expected `assert(cond)`"},
		{"@inline\ncomptime assert(true)", "attributes cannot be attached"},
	} {
		rep := checkSrcWithStd(t, tc.src+"\nbind main = fn(): println(\"ok\")\n")
		if out := rep.Format(); !strings.Contains(out, tc.want) {
			t.Errorf("%s\nwant error containing %q, got:\n%s", tc.src, tc.want, out)
		}
	}
}
