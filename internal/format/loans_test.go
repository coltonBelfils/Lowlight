package format_test

import (
	"testing"

	"lowlight/internal/format"
)

func TestLoanFormatting(t *testing.T) {
	src := `bind Dir.get=fn(self) scoped User:self.owner
bind f = fn(d: Dir): {
	let   scoped u=d.get()
	let scoped v?=d.find("a")
	let scoped w: User = d.find( "b" )??func <-
	let scoped = 1
}
`
	want := `bind Dir.get = fn(self) scoped User: self.owner

bind f = fn(d: Dir): {
	let scoped u = d.get()
	let scoped v? = d.find("a")
	let scoped w: User = d.find("b") ?? func <-
	let scoped = 1
}
`
	got := mustFormat(t, src, format.DefaultOptions())
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	if again := mustFormat(t, got, format.DefaultOptions()); again != got {
		t.Fatalf("not idempotent:\n%s", again)
	}
}
