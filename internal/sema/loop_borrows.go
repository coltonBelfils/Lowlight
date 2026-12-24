package sema

import (
	"fmt"
	"slices"
	"strings"

	"lowlight/internal/ast"
	"lowlight/internal/diag"
)

// A loop body is checked once, so a lend it makes late would never meet a use earlier in the body, though
// the next iteration runs that use with the lend still held. Each open loop therefore records the uses that
// could conflict, and checkLoopCarried compares them with the lends the body leaves behind.

type lendConflict int

const (
	lendsNone      lendConflict = iota
	lendsExclusive              // a read: only exclusive lends conflict
	lendsAny                    // a change or move
)

// varUse is one use of the place `path` under sym, and the lends it conflicts with.
type varUse struct {
	sym    *Symbol
	path   []string
	span   diag.Span
	action string
	lends  lendConflict
}

// moves reports whether u takes the value away, rather than changing it.
func (u *varUse) moves() bool {
	return u.action == "move" || u.action == "capture and move" || u.action == "move a part of"
}

type loopFrame struct {
	index int  // position in fc.loops
	once  bool // the body never runs a second time
	uses  []varUse
	lent  map[*Symbol][]lendState // held before the loop; their conflicts are reported at the use
	moves map[*Symbol]MoveState   // before the header, if the header runs again for every iteration
}

func (fc *funcChecker) openLoop() *loopFrame {
	lf := &loopFrame{
		index: len(fc.loops),
		lent:  fc.cloneLends(),
		moves: fc.cloneMoves(),
	}
	fc.loops = append(fc.loops, lf)
	return lf
}

func (fc *funcChecker) cloneLends() map[*Symbol][]lendState {
	out := make(map[*Symbol][]lendState, len(fc.lent))
	for sym, ls := range fc.lent {
		out[sym] = slices.Clone(ls)
	}
	return out
}

// closeLoop stops recording uses for lf.
func (fc *funcChecker) closeLoop(lf *loopFrame) {
	fc.lastLoop = lf
	if len(fc.loops) > lf.index {
		fc.loops = fc.loops[:lf.index]
	}
}

// headerDone drops the uses in a loop header that runs only once. A condition runs before every
// iteration, and a `&` loop variable keeps changing the collection.
func (fc *funcChecker) headerDone(lf *loopFrame, h *loopHeaderInfo) {
	once := h.kind == ast.ForRange || h.kind == ast.ForIter
	if once {
		lf.moves = nil
		lf.lent = fc.cloneLends() // what the header borrows, no iteration does
	}
	if once && !h.var1Mut && !h.var2Mut || h.part != nil {
		lf.uses = nil
	}
}

// noteUse records a use for the checks that come later: at the end of each open loop, and for changes also
// once the program is checked (link_holds.go).
func (fc *funcChecker) noteUse(u varUse) {
	if u.sym == nil {
		return
	}
	if u.lends == lendsAny && fc.probing == 0 {
		fc.a.curBM.Changes = append(fc.a.curBM.Changes, u)
	}
	for _, lf := range fc.loops {
		lf.uses = append(lf.uses, u)
	}
	for _, uses := range fc.watching {
		*uses = append(*uses, u)
	}
}

// checkLoopCarried closes lf and, when its body can run again, reports uses in the body that conflict
// with a lend the body made and that outlives it.
func (fc *funcChecker) checkLoopCarried(lf *loopFrame, repeats bool) {
	fc.closeLoop(lf)
	if !repeats {
		lf.once = true
		return
	}
	// One error per variable: later uses usually conflict for the same reason.
	reported := map[*Symbol]bool{}
	for _, u := range lf.uses {
		if reported[u.sym] {
			continue
		}
		if l, ok := fc.carriedLend(lf, u); ok {
			reported[u.sym] = true
			how, held := "exclusively ", fmt.Sprintf("borrowed by the `scoped` result of `%s`", l.method)
			if l.task {
				how, held = "mutably ", fmt.Sprintf("borrowed by a closure passed to `%s`", l.method)
			}
			if l.ref != nil {
				held = "borrowed by a reference"
			} else if l.exclusive {
				held = how + held
			}
			fc.a.Rep.ErrorWithHint(u.span,
				fmt.Sprintf("cannot %s %q in this loop: an earlier iteration may have left it %s", u.action, placeName(u.sym, u.path), held),
				"declare the value that holds the borrow inside the loop body, so the borrow ends with each iteration")
		}
	}
}

func (fc *funcChecker) carriedLend(lf *loopFrame, u varUse) (lendState, bool) {
	return fc.newLend(lf.lent, u)
}

// newLend returns a lend that u conflicts with and that is not in before.
func (fc *funcChecker) newLend(before map[*Symbol][]lendState, u varUse) (lendState, bool) {
	if u.lends == lendsNone {
		return lendState{}, false
	}
next:
	for _, l := range fc.lent[u.sym] {
		if (u.lends == lendsExclusive && !l.exclusive) || !pathsOverlap(l.path, u.path) {
			continue
		}
		for _, old := range before[u.sym] {
			if old.exclusive == l.exclusive && samePath(old.path, l.path) {
				continue next
			}
		}
		return l, true
	}
	return lendState{}, false
}

func samePath(a, b []string) bool {
	return strings.Join(a, ".") == strings.Join(b, ".")
}
