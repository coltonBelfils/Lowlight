package tests

import (
	"strings"
	"testing"
)

const sendableScopedDecls = `
define R struct [f: cl() + Sendable]
bind twice = fn(f: scoped cl() + Sendable): { let r = R[f: f.copy()]; r.f(); f() }
bind twice_plain = fn(f: scoped cl()): { let g = f.copy(); g(); f() }
`

// A `+ Sendable` closure that changes the caller's variables can't be copied; others can (§7.7).
func TestCopyScopedSendable(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "copy_scoped_sendable", sendableScopedDecls+`
bind main = fn(): {
	let n = 0
	let name = "a".copy()
	twice(cl(): println(name))
	twice(cl(): { (own name).push("b"); println(name) })
	twice_plain(cl(): { &n += 1 })
	println(n)
}
`, "a\na\nab\nab\n2")
	runSync(t, sendableScopedDecls+`
bind main = fn(): { let n = 0; twice(cl(): { &n += 1 }); println(n) }
`, 1, func(t *testing.T, stdout, stderr string) {
		if !strings.Contains(stderr, "cannot copy a `+ Sendable` closure that changes the caller's variables") {
			t.Fatalf("unexpected stderr:\n%s", stderr)
		}
	})
}
