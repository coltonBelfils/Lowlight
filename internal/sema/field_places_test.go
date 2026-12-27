package sema

import (
	"testing"

	"lowlight/internal/types"
)

// Two parameters can have the same name, one of a function and one of a closure in it.
func TestPlaceKeyTellsParametersApart(t *testing.T) {
	at := func(offset int) fieldPlace {
		s := &Symbol{Name: "x", Type: types.TypeInt}
		s.Span.Start.Offset = offset
		p := newPlace(baseParam, s.Type)
		p.param = s
		return p
	}
	if at(1).key() == at(2).key() {
		t.Error("two parameters called x have the same key")
	}
	if at(1).key() != at(1).key() {
		t.Error("one parameter has two keys")
	}
}
