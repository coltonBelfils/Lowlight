package sema

import (
	"fmt"
	"strings"

	"lowlight/internal/ast"
	"lowlight/internal/diag"
	"lowlight/internal/types"
)

// Closures that something keeps past a call (§7.7).
//
// `scoped(x) own cl()` says that the parameter x keeps the closure, and `scoped own cl()` in a method that
// the receiver does, as `thread.Scope.spawn` does with a task. The closure may run until x is destroyed. So
// what it borrows has to be declared before x, and stays borrowed until the block of x ends. Nor can x move
// out of its block then.

// keepClosures checks the closures that call gives away to one of its arguments.
func (fc *funcChecker) keepClosures(call *ast.CallExpr) {
	if fc.probing > 0 {
		return
	}
	inf := fc.a.infoFor(call)
	_, ps := calledSources(inf, func() types.Type { return fc.a.infoFor(fc.a.resolvedCallee(call)).OwnType() })
	keepers := call.Args
	if inf.MethodRecv != nil {
		keepers = append([]ast.Expr{inf.MethodRecv}, call.Args...)
	}
	for i, p := range ps {
		if p.KeptBy == 0 || i >= len(call.Args) {
			continue
		}
		for k, keeper := range keepers {
			if p.KeptBy.Has(k) {
				fc.keepClosure(call, fc.a.stripArg(keeper), stripOwn(call.Args[i]))
			}
		}
	}
}

// closureKeeper is a variable, or a part of one, that keeps a closure.
type closureKeeper struct {
	at      rootPlace
	outside bool // it isn't known when it ends, except that it is after this function
	depth   int  // of its block
	call    string
}

func (fc *funcChecker) keepClosure(call *ast.CallExpr, keeper, closure ast.Expr) {
	name := fc.callName(call)
	places := fc.places(keeper)
	if len(places) == 0 && fc.isNew(keeper) {
		fc.a.Rep.ErrorWithHint(keeper.GetSpan(),
			fmt.Sprintf("`%s` can't keep a closure in a temporary value, which is destroyed at the end of the statement", name),
			"bind it to a variable first, for example `let s = ...`, so it lives until the end of the block")
		return
	}
	for _, at := range places {
		if o := at.root.origin(); o != at.root {
			at = rootPlace{root: o}
		}
		k := closureKeeper{at: at, call: name, depth: at.root.ScopeDepth}
		k.outside = at.root.BindKind != BindOwned || at.root.IsTopLevel || fc.isThroughRef(keeper)
		if k.outside {
			k.depth = 0
		}
		borrows := false
		if lit, ok := closure.(*ast.FuncLit); ok {
			if li := fc.a.infoFor(lit).Lambda; li != nil {
				for _, c := range li.Captures {
					borrows = fc.keepCapture(k, c, lit.Span) || borrows
				}
			}
		} else if sym := fc.rootSymbolOfExpr(closure); sym != nil {
			borrows = fc.keepValue(k, sym, closure.GetSpan())
		} else if ad := fc.arenaDepthOfExpr(closure); ad > 0 {
			borrows = true
			fc.noteLeaving(k.depth, ad)
			if ad > k.depth {
				fc.reportKeptTooLong(k, closure.GetSpan(), "this closure", "")
			}
		}
		if borrows && !k.outside {
			fc.addLend(at.root, lendState{path: at.path, depth: k.depth, method: name, keeps: true})
		}
	}
}

// endsBefore reports whether what keeps the closure is destroyed before sym.
func (k closureKeeper) endsBefore(sym *Symbol) bool {
	switch {
	case sym.IsTopLevel:
		return true
	case k.outside || sym == k.at.root:
		return false
	case sym.ScopeDepth != k.depth:
		return sym.ScopeDepth < k.depth
	}
	a, b := sym.Span.Start, k.at.root.Span.Start
	return a.File == b.File && a.Offset < b.Offset
}

// keepCapture checks that a kept closure at span may capture c, and reports whether it borrows by that.
func (fc *funcChecker) keepCapture(k closureKeeper, c Capture, span diag.Span) bool {
	sym := c.OuterSym
	if sym == nil {
		return false
	}
	if !c.Borrowed {
		return fc.keepValue(k, sym, span)
	}
	if k.endsBefore(sym) {
		fc.addLend(sym, lendState{depth: k.depth, exclusive: c.Mut, method: k.call, task: true})
		return true
	}
	hint := fmt.Sprintf("move it into the closure by marking a use `own %s`", sym.Name)
	if !k.outside && sym != k.at.root {
		hint = fmt.Sprintf("declare %q before %q, or %s", sym.Name, k.at.root.Name, hint)
	}
	fc.reportKeptTooLong(k, span, fmt.Sprintf("the closure passed to `%s` borrows %q, so it", k.call, sym.Name), hint)
	return true
}

func (fc *funcChecker) reportKeptTooLong(k closureKeeper, span diag.Span, what, hint string) {
	fc.a.Rep.ErrorWithHint(span, fmt.Sprintf("%s can't be kept by %q, which lives longer than what it borrows", what, k.at.root.Name), hint)
}

// keepValue checks that a kept closure may own the value of sym, or is that value. It reports whether that
// makes the closure borrow.
func (fc *funcChecker) keepValue(k closureKeeper, sym *Symbol, span diag.Span) bool {
	if sym.IsScopedParam {
		fc.keepScopedParam(k, sym, span)
		return true
	}
	d := sym.ArenaDepth
	fc.noteLeaving(k.depth, d)
	if d == 0 || fc.a.onlyRefs(sym.Type) {
		return d > 0 // the links check references
	}
	if d == 1 {
		if k.outside {
			// Whoever calls this function doesn't know that the closure keeps it.
			fc.escapeKept(&ast.IdentExpr{Name: sym.Name, Span: span}, d, keptParam{span: span, call: -1}, func() {})
		}
		return true
	}
	if d < k.depth {
		return true
	}
	// It borrows from variables that are lent until a block inside k's ends. Lend them for longer.
	found := false
	for from, ls := range fc.lent {
		for i, l := range ls {
			if from == k.at.root || l.binding != "" || l.keeps || l.depth < k.depth || l.depth > d {
				continue
			}
			found = true
			if l.through {
				fc.reportKeptTooLong(k, span, fmt.Sprintf("the closure passed to `%s` takes %q, so it", k.call, sym.Name),
					"nothing keeps what a reference leads to from changing after this block; make the keeper in the same block")
				continue
			}
			if !k.endsBefore(from) {
				fc.a.Rep.ErrorWithHint(span,
					fmt.Sprintf("the closure passed to `%s` takes %q, which borrows from %q; %q is destroyed before %q, while the closure may still run", k.call, sym.Name, from.Name, from.Name, k.at.root.Name),
					fmt.Sprintf("declare %q before %q", from.Name, k.at.root.Name))
				continue
			}
			ls = append([]lendState(nil), ls...)
			ls[i].depth = k.depth
			fc.lent[from] = ls
		}
	}
	if !found && d > k.depth {
		fc.reportKeptTooLong(k, span, fmt.Sprintf("the closure passed to `%s` takes %q, so it", k.call, sym.Name), "")
	}
	return true
}

// keepScopedParam checks passing the `scoped` closure parameter sym on to something that keeps it: only
// what this function's signature says may do so beyond the call.
func (fc *funcChecker) keepScopedParam(k closureKeeper, sym *Symbol, span diag.Span) {
	if !k.outside || fc.unsafeDepth > 0 {
		return
	}
	var ps []*Symbol
	if len(fc.lambdaStack) > 0 {
		ps = fc.lambdaStack[len(fc.lambdaStack)-1].params
	} else if fc.base != nil {
		ps = fc.base.params
	}
	for i, p := range ps {
		if p == k.at.root {
			if !sym.KeptBy.Has(i) {
				var names []string
				for j, q := range ps {
					if j == i || sym.KeptBy.Has(j) {
						names = append(names, q.Name)
					}
				}
				fc.a.Rep.ErrorWithHint(span, fmt.Sprintf("%q keeps the closure %q past this call, but the signature doesn't say so", p.Name, sym.Name),
					fmt.Sprintf("write `%s: scoped(%s) own cl(...)`, so that callers know how long the closure needs what it borrows", sym.Name, strings.Join(names, ", ")))
			}
			return
		}
	}
	fc.reportKeptTooLong(k, span, fmt.Sprintf("the `scoped` closure %q", sym.Name), "")
}
