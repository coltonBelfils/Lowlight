package sema

import (
	"fmt"
	"sort"

	"lowlight/internal/ast"
	"lowlight/internal/diag"
	"lowlight/internal/token"
	"lowlight/internal/types"
)

// Re-entry of scoped closures (§7.7).
//
// A scoped closure can be called again while it is still running, but only through one of its own
// parameters: `f(cl(): f(...))` hands it a closure that leads back to it. The inner call may change
// every variable the closure changes, so none of those may be borrowed while code that could lead
// back runs. Any use of a local that may hold a closure counts as such code.
//
// Which captures a closure changes is only known at the end of its body, so uses are collected in
// lambdaFrame.reentries and reported by reportReentries.

// reentry is a use of a closure-holding local while captured variable sym was borrowed.
type reentry struct {
	sym    *Symbol
	via    string // the local that may lead back to the closure
	span   diag.Span
	pinned bool // sym is only pinned: `pin` methods are still allowed
}

// mayHoldChangingClosure reports whether a value of type t may hold a closure that changes its
// captures. A `+ Shareable` closure or interface value can't.
func mayHoldChangingClosure(t types.Type) bool {
	return mayHoldChangingClosureVisited(t, make(map[types.Type]bool))
}

func mayHoldChangingClosureVisited(t types.Type, seen map[types.Type]bool) bool {
	if t == nil || seen[t] {
		return false
	}
	any := func(ts ...types.Type) bool {
		for _, el := range ts {
			if mayHoldChangingClosureVisited(el, seen) {
				return true
			}
		}
		return false
	}
	switch v := types.CollView(t).(type) {
	case *types.Func:
		return v.Closure && v.Props&types.PropShareable == 0
	case *types.Interface:
		return v.Props&types.PropShareable == 0
	case *types.Optional:
		return any(v.Elem)
	case *types.Vector:
		return any(v.Elem)
	case *types.StackArray:
		return any(v.Elem)
	case *types.View:
		return any(v.Elem)
	case *types.Ptr:
		return any(v.Elem)
	case *types.Tuple:
		return any(v.Elems...)
	case *types.Set:
		return any(v.Elem)
	case *types.Map:
		return any(v.Key, v.Value)
	case *types.Distinct:
		return any(v.Base)
	case *types.Enum:
		seen[v] = true
		for _, vr := range v.Variants {
			if any(vr.Payload) {
				return true
			}
		}
	case *types.Struct:
		if types.IsArena(v) {
			return true // resetting it runs the destructors of whatever it holds
		}
		seen[v] = true
		for _, f := range v.Fields {
			if any(f.Type) {
				return true
			}
		}
		return any(v.TypeArgs...)
	}
	return false
}

// changesInPlace reports whether changing a t can never free or reinterpret memory a borrow points
// to: numbers, bools, chars, and structs, arrays and tuples of them.
func changesInPlace(t types.Type) bool {
	switch v := t.(type) {
	case *types.Primitive:
		return v.Kind != types.PrimString
	case *types.Distinct:
		return changesInPlace(v.Base)
	case *types.StackArray:
		return changesInPlace(v.Elem)
	case *types.Tuple:
		for _, el := range v.Elems {
			if !changesInPlace(el) {
				return false
			}
		}
		return true
	case *types.Struct:
		if !v.IsPlain() {
			return false
		}
		for _, f := range v.Fields {
			if !changesInPlace(f.Type) {
				return false
			}
		}
		return true
	}
	return false
}

// paramMayLeadBack reports whether a closure could be handed a way back to itself through p. A
// `pin` arena can only be allocated from, which runs no destructors.
func paramMayLeadBack(p types.FuncParam) bool {
	return !(p.Pin && types.IsArena(p.Type)) && mayHoldChangingClosure(p.Type)
}

// mayLeadBackTo reports whether local sym may hold a way back to lf's closure. Captured variables
// can't: they existed before the closure, and a scoped closure can't be stored in them.
func (lf *lambdaFrame) mayLeadBackTo(sym *Symbol) bool {
	return lf.reenter && !sym.IsTopLevel && sym.DeclFuncDepth >= lf.funcDepth &&
		!(sym.IsPinParam && types.IsArena(sym.Type)) && mayHoldChangingClosure(sym.Type)
}

// noteReentry records that sym is used here, for every enclosing closure it may lead back to.
func (fc *funcChecker) noteReentry(sym *Symbol, span diag.Span) {
	for _, lf := range fc.lambdaStack {
		if !lf.mayLeadBackTo(sym) {
			continue
		}
		lf.leadsBack = append(lf.leadsBack, span)
		note := func(s *Symbol, pinned bool) {
			if !s.IsTopLevel && s.DeclFuncDepth < lf.funcDepth {
				lf.reentries = append(lf.reentries, reentry{sym: s, via: sym.Name, span: span, pinned: pinned})
			}
		}
		for s, n := range fc.activeBorrows {
			if n > fc.wholeBorrows[s] {
				note(s, false)
			}
		}
		for s, ls := range fc.lent {
			if len(ls) > 0 {
				note(s, false)
			}
		}
		for s, ps := range fc.pins {
			if len(ps) > 0 {
				note(s, true)
			}
		}
	}
}

// holdWhole marks the lock a call puts on place as a pointer to a whole variable, which stays valid
// when an argument's evaluation changes the variable: `(&out).push(g())` is fine. It returns the undo.
func (fc *funcChecker) holdWhole(place ast.Expr, sym *Symbol) func() {
	if _, whole := stripOwn(place).(*ast.IdentExpr); !whole || sym == nil {
		return func() {}
	}
	if fc.wholeBorrows == nil {
		fc.wholeBorrows = make(map[*Symbol]int)
	}
	fc.wholeBorrows[sym]++
	return func() { fc.wholeBorrows[sym]-- }
}

func stripOwn(e ast.Expr) ast.Expr {
	e = unwrapExprWrappers(e)
	if u, ok := e.(*ast.UnaryExpr); ok && u.Op == token.KwOwn {
		return unwrapExprWrappers(u.Operand)
	}
	return e
}

// noteReentrantCall records a call that borrows a captured variable while it holds something that
// may lead back to the closure: `g(xs)`, `apply(g, xs)`, or `(&xs).sort_by(cl(a, b): g(a, b))`.
func (fc *funcChecker) noteReentrantCall(call *ast.CallExpr) {
	for _, lf := range fc.lambdaStack {
		if len(lf.leadsBack) == 0 {
			continue
		}
		holds := func(e ast.Expr) bool {
			if u, ok := e.(*ast.UnaryExpr); ok {
				e = u.Operand
			}
			if !mayHoldChangingClosure(fc.a.infoFor(e).Type) {
				return false
			}
			sp := e.GetSpan()
			for _, m := range lf.leadsBack {
				if m.Start.File == sp.Start.File && m.Start.Offset >= sp.Start.Offset && m.Start.Offset < sp.End.Offset {
					return true
				}
			}
			return false
		}
		parts := append([]ast.Expr(nil), call.Args...)
		if mem, ok := fc.a.resolvedCallee(call).(*ast.MemberExpr); ok {
			parts = append(parts, fc.a.resolvedMemberBase(mem))
		} else {
			parts = append(parts, call.Callee)
		}
		for _, p := range parts {
			if !holds(p) {
				continue
			}
			for _, q := range parts {
				u, isUnary := q.(*ast.UnaryExpr)
				byRef := isUnary && u.Op == token.Amp
				s := fc.rootSymbolOfExpr(q)
				if q == p || s == nil || s.IsTopLevel || s.DeclFuncDepth >= lf.funcDepth {
					continue
				}
				if ty := fc.a.infoFor(q).Type; !byRef && ty != nil && ty.IsPlain() {
					continue // passed by value
				}
				via := "this closure"
				if r := fc.rootSymbolOfExpr(p); r != nil {
					via = r.Name
				}
				lf.reentries = append(lf.reentries, reentry{sym: s, via: via, span: call.Span})
			}
			break
		}
	}
}

// reportReentries reports the uses that could change a variable while it is borrowed.
func (fc *funcChecker) reportReentries(lf *lambdaFrame) {
	// Uses were collected from maps; report them in source order.
	sort.SliceStable(lf.reentries, func(i, j int) bool {
		a, b := lf.reentries[i], lf.reentries[j]
		if a.span.Start.Offset != b.span.Start.Offset {
			return a.span.Start.Offset < b.span.Start.Offset
		}
		return a.sym.Name < b.sym.Name
	})
	seen := make(map[*Symbol]bool)
	for _, r := range lf.reentries {
		changed := lf.mutSyms[r.sym] || lf.ownChanged[r.sym]
		if r.pinned {
			changed = lf.unpinned[r.sym]
		}
		if !changed || seen[r.sym] || changesInPlace(r.sym.Type) {
			continue
		}
		seen[r.sym] = true
		fc.a.Rep.ErrorWithHint(r.span,
			fmt.Sprintf("%q is borrowed here, but `%s` could call this closure again and change it", r.sym.Name, r.via),
			fmt.Sprintf("use `%s` while %q isn't borrowed: before or after the loop or call, keeping its result in a variable, or working on a copy", r.via, r.sym.Name))
	}
}
