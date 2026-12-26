package sema_test

import (
	"strings"
	"testing"
)

// The iterators of std/core read their elements without a check that the index isn't negative, so only std can
// make one.
func TestCoreIteratorsAreMadeByStd(t *testing.T) {
	for _, typ := range []string{"ListIterator[int]", "ArrayIterator[int]", "MapIterator[int, int]", "SetIterator[int]"} {
		for _, fields := range []string{"items: [], idx: -1", "_items: [], _idx: -1"} {
			rep := checkSrc("bind main = fn(): { let it = " + typ + "[" + fields + "]; let _ = it.next() }\n")
			if !strings.Contains(rep.Format(), "cannot construct struct "+typ+" outside its package") {
				t.Errorf("%s[%s] was accepted:\n%s", typ, fields, rep.Format())
			}
		}
	}
	rep := checkSrc("bind f = fn(it: &ListIterator[int]): { it._idx = -1 }\nbind main = fn(): {}\n")
	if !rep.HasErrors() {
		t.Error("the index can be changed")
	}
}
