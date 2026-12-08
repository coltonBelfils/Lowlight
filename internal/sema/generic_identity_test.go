package sema_test

import (
	"strings"
	"testing"
)

func TestGenericExpectedTypeIdentity(t *testing.T) {
	filesBase := map[string]string{
		"a/a.ll": `
define Box[T] struct [
	items: [T],
]

bind Box[T].make = fn() Box[T]: Box[items: []]

define Choice[T] enum [
	Empty,
	Val: T,
]
`,
		"b/b.ll": `
define Box[T] struct [
	items: [T],
]

bind Box[T].make = fn() Box[T]: Box[items: []]

define Choice[T] enum [
	Empty,
	Val: T,
]
`,
	}

	t.Run("same_module_inference_succeeds", func(t *testing.T) {
		files := make(map[string]string, len(filesBase)+1)
		for k, v := range filesBase {
			files[k] = v
		}
		files["main.ll"] = `
import "./a"

bind main = fn(): {
	let x: a.Box[int] = a.Box[items: []]
	let y: a.Box[int] = a.Box.make()
	let z: a.Choice[int] = a.Choice.Empty
	let _ = x
	let _ = y
	let _ = z
}
`
		rep := checkSrcInTempDir(t, files, "main.ll")
		if rep.HasErrors() {
			t.Fatalf("expected same-module expected-type inference to succeed, got:\n%s", rep.Format())
		}
	})

	t.Run("cross_module_struct_lit_mismatch", func(t *testing.T) {
		files := make(map[string]string, len(filesBase)+1)
		for k, v := range filesBase {
			files[k] = v
		}
		files["main.ll"] = `
import "./a"
import "./b"

bind main = fn(): {
	let x: a.Box[int] = b.Box[items: []]
	let _ = x
}
`
		rep := checkSrcInTempDir(t, files, "main.ll")
		if !rep.HasErrors() {
			t.Fatalf("expected error assigning b.Box[...] to a.Box[int], got none")
		}
	})

	t.Run("cross_module_assoc_call_mismatch", func(t *testing.T) {
		files := make(map[string]string, len(filesBase)+1)
		for k, v := range filesBase {
			files[k] = v
		}
		files["main.ll"] = `
import "./a"
import "./b"

bind main = fn(): {
	let x: a.Box[int] = b.Box.make()
	let _ = x
}
`
		rep := checkSrcInTempDir(t, files, "main.ll")
		if !rep.HasErrors() || !strings.Contains(rep.Format(), "generic type Box expects 1 type argument") {
			t.Fatalf("expected generic type Box expects 1 type argument error (not cross-module inference), got:\n%s", rep.Format())
		}
	})

	t.Run("cross_module_enum_member_mismatch", func(t *testing.T) {
		files := make(map[string]string, len(filesBase)+1)
		for k, v := range filesBase {
			files[k] = v
		}
		files["main.ll"] = `
import "./a"
import "./b"

bind main = fn(): {
	let x: a.Choice[int] = b.Choice.Empty
	let _ = x
}
`
		rep := checkSrcInTempDir(t, files, "main.ll")
		if !rep.HasErrors() {
			t.Fatalf("expected error assigning b.Choice.Empty to a.Choice[int], got none")
		}
	})
}

func TestGenericMethodTableCollision(t *testing.T) {
	files := map[string]string{
		"a/a.ll": `
define Box[T] struct [
	v: T,
]

bind Box[T].tag = fn(self) int: 100

bind Box[T].drop = fn(&self): {}
`,
		"b/b.ll": `
define Box[T] struct [
	v: T,
]

bind Box[T].tag = fn(self) int: 200
`,
		"main.ll": `
import "./a"
import "./b"

bind main = fn() int: {
	let ba = a.Box[v: 1]
	let bb = b.Box[v: 2]
	ba.tag() + bb.tag()
}
`,
	}
	rep := checkSrcInTempDir(t, files, "main.ll")
	if rep.HasErrors() {
		t.Fatalf("expected no method table collision between a.Box[T] and b.Box[T], got:\n%s", rep.Format())
	}
}
