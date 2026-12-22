package sema

import (
	"fmt"
	"strings"

	"lowlight/internal/ast"
	"lowlight/internal/diag"
)

// A loop body is checked once, so a pin or lend it makes late would never meet a use earlier in the
// body, though the next iteration runs that use with the pin or lend still held. Each open loop
// therefore records the uses that could conflict, and checkLoopCarried compares them with the pins and
// lends the body leaves behind.

type lendConflict int

const (
	lendsNone      lendConflict = iota
	lendsExclusive              // a read: only exclusive lends conflict
	lendsAny                    // a change or move
)

// loopUse is one use of the place `path` under sym, and the pins and lends it conflicts with.
type loopUse struct {
	sym    *Symbol
	path   []string
	span   diag.Span
	action string
	lends  lendConflict
	pins   bool
}

type loopFrame struct {
	index int  // position in fc.loops
	once  bool // the body never runs a second time
	uses  []loopUse
	pins  map[*Symbol][]pinEntry // held before the loop; their conflicts are reported at the use
	lent  map[*Symbol][]lendState
	moves map[*Symbol]MoveState // before the header, if the header runs again for every iteration
}

func (fc *funcChecker) openLoop() *loopFrame {
	lf := &loopFrame{
		index: len(fc.loops),
		pins:  make(map[*Symbol][]pinEntry, len(fc.pins)),
		lent:  make(map[*Symbol][]lendState, len(fc.lent)),
		moves: fc.cloneMoves(),
	}
	for sym, es := range fc.pins {
		lf.pins[sym] = append([]pinEntry(nil), es...)
	}
	for sym, ls := range fc.lent {
		lf.lent[sym] = append([]lendState(nil), ls...)
	}
	fc.loops = append(fc.loops, lf)
	return lf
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
func (lf *loopFrame) headerDone(h loopHeaderInfo) {
	once := h.kind == ast.ForRange || h.kind == ast.ForIter
	if once {
		lf.moves = nil
	}
	if once && !h.var1Mut && !h.var2Mut {
		lf.uses = nil
	}
}

func (fc *funcChecker) noteLoopUse(u loopUse) {
	if len(fc.loops) == 0 || u.sym == nil {
		return
	}
	for _, lf := range fc.loops {
		lf.uses = append(lf.uses, u)
	}
}

// checkLoopCarried closes lf and, when its body can run again, reports uses in the body that conflict
// with a pin or lend the body made and that outlives it.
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
			how, held := "exclusively ", fmt.Sprintf("lent to the `scoped` result of `.%s()`", l.method)
			if l.task {
				how, held = "mutably ", fmt.Sprintf("borrowed by a closure passed to `.%s()`", l.method)
			}
			if l.exclusive {
				held = how + held
			}
			fc.reportCarried(u, held, "declare the value that holds the borrow inside the loop body, so the borrow ends with each iteration")
		} else if e, ok := fc.carriedPin(lf, u); ok {
			reported[u.sym] = true
			held := "pinned"
			if len(e.path) > 0 {
				held = fmt.Sprintf("pinned (%q)", placeName(u.sym, e.path))
			}
			fc.reportCarried(u, held, "values from its `pin` methods may still be live; keep them inside the loop body so they end with each iteration")
		}
	}
}

func (fc *funcChecker) reportCarried(u loopUse, held, hint string) {
	fc.a.Rep.ErrorWithHint(u.span,
		fmt.Sprintf("cannot %s %q in this loop: an earlier iteration may have left it %s", u.action, placeName(u.sym, u.path), held), hint)
}

func (fc *funcChecker) carriedLend(lf *loopFrame, u loopUse) (lendState, bool) {
	if u.lends == lendsNone {
		return lendState{}, false
	}
next:
	for _, l := range fc.lent[u.sym] {
		if (u.lends == lendsExclusive && !l.exclusive) || !pinPathsOverlap(l.path, u.path) {
			continue
		}
		for _, old := range lf.lent[u.sym] {
			if old.exclusive == l.exclusive && samePath(old.path, l.path) {
				continue next
			}
		}
		return l, true
	}
	return lendState{}, false
}

func (fc *funcChecker) carriedPin(lf *loopFrame, u loopUse) (pinEntry, bool) {
	if !u.pins {
		return pinEntry{}, false
	}
next:
	for _, e := range fc.pins[u.sym] {
		if !pinPathsOverlap(e.path, u.path) {
			continue
		}
		for _, old := range lf.pins[u.sym] {
			if samePath(old.path, e.path) {
				continue next
			}
		}
		return e, true
	}
	return pinEntry{}, false
}

func samePath(a, b []string) bool {
	return strings.Join(a, ".") == strings.Join(b, ".")
}
