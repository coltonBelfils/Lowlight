package sema_test

import (
	"strings"
	"testing"
)

// TestSetLiteralCarriesAnchorTether checks that a set literal holding a scoped value keeps the
// value's anchor depth, so it can't be yielded out of the anchor's block (LOW-373).
func TestSetLiteralCarriesAnchorTether(t *testing.T) {
	prelude := `
@derive(Equatable, Hashable)
define Tag scoped struct [
	id: int,
]

define Rack struct [
	next: int,
]

bind Rack.new = fn() Rack: Rack[next: 0]
bind Rack.tag = fn(pin &self) scoped Tag: Tag[id: self.next]
`
	for name, body := range map[string]string{
		"set":  "let keep = { let r = Rack.new(); #[r.tag()] }\n\tprintln(keep.len())",
		"list": "let keep = { let r = Rack.new(); [r.tag()] }\n\tprintln(keep.len())",
	} {
		t.Run(name, func(t *testing.T) {
			rep := checkSrc(prelude + "bind main = fn(): {\n\t" + body + "\n}\n")
			if !strings.Contains(rep.Format(), "cannot escape") {
				t.Fatalf("expected an escape error, got:\n%s", rep.Format())
			}
		})
	}
}
