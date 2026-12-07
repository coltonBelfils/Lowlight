package tests

import "testing"

// A generic instantiated with a `@test_only` type from a @test body must not break an
// ordinary build of the same package.
func TestTestOnlyTypeInGenericBuildsOutsideTests(t *testing.T) {
	t.Parallel()
	src := `
define Source interface [
	read: fn(&self) int
]

bind twice[S: Source] = fn(s: &S) int: s.read() + s.read()

@test_only
define FakeSource struct [n: int]

@test_only
bind FakeSource.read = fn(&self) int: {
	self.n += 1
	self.n
}

@test("twice reads two values")
bind test_twice = fn(): {
	let f = FakeSource[n: 0]
	assert(twice(&f) == 3)
}

bind main = fn(): println("ok")
`
	if out := runInlineStrict(t, "test_only_generic", src, false); out != "ok\n" {
		t.Fatalf("got %q", out)
	}
}
