package sema

import (
	"maps"
	"slices"
	"strings"

	"lowlight/internal/ast"
	"lowlight/internal/diag"
	"lowlight/internal/types"
)

// Symbol.ArenaDepth follows source order, so a first check of a loop body or closure doesn't see the
// tethers an earlier run of the same code left in outer variables: in `for(...): { o = l; l = v }` the
// second iteration stores `v` in `o`. When a check tethers an outer variable, the code is therefore
// checked again with the tethers it left, until they stop changing. Those checks fill throwaway side
// tables and only their errors and tethers are kept.

// repeatState is the part of a funcChecker that checking an expression changes.
type repeatState struct {
	moves             map[*Symbol]MoveState
	borrows, whole    map[*Symbol]int
	pins              map[*Symbol][]pinEntry
	lent              map[*Symbol][]lendState
	scopedMoves       []diag.Span
	pendingScopedLits []scopedLitUse
	inferVoidOrValue  bool
	unrolledStmts     int
	targets           []cfTarget
}

func (fc *funcChecker) repeatState() repeatState {
	s := repeatState{
		moves: fc.moves, borrows: fc.activeBorrows, whole: fc.wholeBorrows, pins: fc.pins, lent: fc.lent,
		scopedMoves: fc.scopedMoves, pendingScopedLits: fc.pendingScopedLits,
		inferVoidOrValue: fc.inferVoidOrValue, unrolledStmts: fc.unrolledStmts,
	}
	for _, t := range fc.cfStack {
		s.targets = append(s.targets, *t)
	}
	return s
}

// clone copies what checking changes in place.
func (s repeatState) clone() repeatState {
	s.moves, s.borrows, s.whole = maps.Clone(s.moves), maps.Clone(s.borrows), maps.Clone(s.whole)
	s.pins, s.lent = maps.Clone(s.pins), maps.Clone(s.lent)
	for sym, es := range s.pins {
		s.pins[sym] = slices.Clone(es)
	}
	for sym, ls := range s.lent {
		s.lent[sym] = slices.Clone(ls)
	}
	s.scopedMoves, s.pendingScopedLits = slices.Clone(s.scopedMoves), slices.Clone(s.pendingScopedLits)
	return s
}

// setRepeatState restores s, except that a value leaving an open construct keeps its highest tether.
func (fc *funcChecker) setRepeatState(s repeatState) {
	fc.moves, fc.activeBorrows, fc.wholeBorrows, fc.pins, fc.lent = s.moves, s.borrows, s.whole, s.pins, s.lent
	fc.scopedMoves, fc.pendingScopedLits = s.scopedMoves, s.pendingScopedLits
	fc.inferVoidOrValue, fc.unrolledStmts = s.inferVoidOrValue, s.unrolledStmts
	for i, t := range fc.cfStack {
		depth := max(t.maxYieldArenaDepth, s.targets[i].maxYieldArenaDepth)
		*t = s.targets[i]
		t.maxYieldArenaDepth = depth
	}
}

// checkRepeated checks e, a loop or closure (`what`), with check, and again as long as a run can leave
// tethers that the next one meets.
func (fc *funcChecker) checkRepeated(e ast.Expr, what string, check func() types.Type) types.Type {
	a := fc.a
	before := fc.repeatState().clone()
	raised, errs := len(fc.raised), a.Rep.Len()
	ty := check()
	if _, isLit := e.(*ast.FuncLit); !isLit && fc.lastLoop.once || a.Rep.HasErrorSince(errs) {
		return ty
	}
	for fc.raisedOuter(raised) {
		raised = len(fc.raised)
		after, rep, bm, lambdas := fc.repeatState(), a.Rep, a.curBM, len(a.Prog.Lambdas)
		again := NewBodyMaps()
		again.ConstVarVals = maps.Clone(bm.ConstVarVals)
		trial := diag.NewReporter()
		a.Rep, a.curBM = trial, again
		fc.setRepeatState(before.clone())
		check()
		a.Rep, a.curBM = rep, bm
		fc.setRepeatState(after)
		added := slices.DeleteFunc(slices.Clone(a.Prog.Lambdas[lambdas:]), func(li *LambdaInfo) bool { return li.BodyMaps == again })
		a.Prog.Lambdas = append(a.Prog.Lambdas[:lambdas], added...)

		if inf := again.ExprInfos[e]; inf != nil {
			old := a.infoFor(e)
			old.YieldArenaDepth = max(old.YieldArenaDepth, inf.YieldArenaDepth)
		}
		if trial.HasErrors() {
			for _, d := range trial.Diagnostics() {
				if d.Severity != diag.Error {
					continue
				}
				if !strings.HasSuffix(d.Message, " is run again)") {
					d.Message += " (when this " + what + " is run again)"
				}
				a.Rep.Report(d)
			}
			break
		}
	}
	return ty
}

// raisedOuter reports whether a variable that is still in scope was tethered since fc.raised had
// `from` entries.
func (fc *funcChecker) raisedOuter(from int) bool {
	return slices.ContainsFunc(fc.raised[from:], func(sym *Symbol) bool {
		return slices.ContainsFunc(fc.scopes, func(s *scopeFrame) bool { return s.vars[sym.Name] == sym })
	})
}
