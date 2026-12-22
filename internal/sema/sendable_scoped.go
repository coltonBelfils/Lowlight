package sema

import (
	"fmt"

	"lowlight/internal/ast"
	"lowlight/internal/diag"
	"lowlight/internal/types"
)

// Scoped closures that another thread may run (§7.7, §21.4).
//
// A `scoped cl() + Sendable` closure may change what it captures, so it must never run on two
// threads at once. Safe code can only name one through the parameter itself or a local it was moved
// to: it can't be stored inside another value or passed to a parameter that isn't `scoped`. So no
// two parameters are ever the same closure, and it is enough to check that no call gets one twice.
// Copies are checked at run time: copying a closure that changes the caller's variables panics
// (LambdaInfo.CopyPanics).

// sendsOnce reports whether t is a closure type that is Sendable but not Shareable.
func sendsOnce(t types.Type) bool {
	f, ok := t.(*types.Func)
	return ok && f.Closure && f.Props&types.PropSendable != 0 && f.Props&types.PropShareable == 0
}

// CopyChangingClosureMsg is the panic for copying a closure whose CopyPanics is true.
const CopyChangingClosureMsg = "cannot copy a `+ Sendable` closure that changes the caller's variables"

// closureCopyPanics is CopyPanics for a compile-time value, or a closure it took over.
func closureCopyPanics(v *ctVal) bool {
	if v == nil || v.lambda == nil {
		return false
	}
	if v.lambda.CopyPanics() {
		return true
	}
	for _, c := range v.lambda.Captures {
		if sl := v.captures[c.OuterSym]; !c.Borrowed && sl != nil && closureCopyPanics(sl.val) {
			return true
		}
	}
	return false
}

// CopyPanics reports whether copying the closure must panic: both copies would change the same
// variables, and each could be sent to its own thread.
func (li *LambdaInfo) CopyPanics() bool {
	if !sendsOnce(li.Sig) {
		return false
	}
	for _, c := range li.Captures {
		if c.Borrowed && c.Mut {
			return true
		}
	}
	return false
}

// scopedOnce returns the variable when e names a scoped closure that only one thread may run.
func (fc *funcChecker) scopedOnce(e ast.Expr) *Symbol {
	id, ok := stripOwn(e).(*ast.IdentExpr)
	if !ok {
		return nil
	}
	sym := fc.a.infoFor(id).Sym
	if sym == nil {
		sym = fc.lookupVar(id.Name)
	}
	if sym == nil || !(sym.IsScopedParam || sym.HoldsScoped) || !sendsOnce(sym.Type) {
		return nil
	}
	return sym
}

// givesScopedOnce reports whether e's value is, or took over, a scoped closure that only one thread
// may run: `own f`, `cl(): f()` outside a scoped argument, or a block or `if` that ends in one.
func (fc *funcChecker) givesScopedOnce(e ast.Expr) bool {
	if fc.scopedOnce(e) != nil {
		return true
	}
	e = stripOwn(e)
	if _, isCall := e.(*ast.CallExpr); isCall {
		return false // a function can't return a scoped closure it was given, and `f.copy()` is a new one
	}
	t := fc.a.infoFor(e).Type
	if opt, ok := t.(*types.Optional); ok {
		t = opt.Elem
	}
	if !sendsOnce(t) || fc.arenaDepthOfExpr(e) == 0 {
		return false
	}
	sp := e.GetSpan()
	for _, m := range fc.scopedMoves {
		if m.Start.File == sp.Start.File && m.Start.Offset >= sp.Start.Offset && m.Start.Offset < sp.End.Offset {
			return true
		}
	}
	return false
}

// checkKeepScoped reports an error if e is a scoped closure that only one thread may run and it goes
// into a value of type dst that could be used twice. A plain `cl()` can't be sent, so that is fine.
func (fc *funcChecker) checkKeepScoped(e ast.Expr, dst types.Type, what string) {
	if f, ok := dst.(*types.Func); fc.unsafeDepth > 0 || fc.probing > 0 || ok && !sendsOnce(f) || !fc.givesScopedOnce(e) {
		return
	}
	name := "this closure"
	if sym := fc.scopedOnce(e); sym != nil {
		name = fmt.Sprintf("scoped closure %q", sym.Name)
	}
	hint := "add `+ Shareable` to its type if it doesn't change what it captures, or drop `+ Sendable` if it isn't sent to another thread"
	if what == "" {
		what = "stored in another value"
	} else {
		hint = "only a `scoped` parameter can take it; or " + hint
	}
	fc.a.Rep.ErrorWithHint(e.GetSpan(), fmt.Sprintf("%s can't be %s: two threads could then run it at once", name, what), hint)
}

// storeValue is consumeValue for a value that becomes part of another one.
func (fc *funcChecker) storeValue(e ast.Expr, ty types.Type, requireExplicitOwnOnVar bool) {
	if e != nil {
		fc.checkKeepScoped(e, ty, "")
	}
	fc.consumeValue(e, ty, requireExplicitOwnOnVar)
}

// checkSentOnce reports a call that gets the same scoped closure twice, directly or through a
// closure literal that calls it, when it may send one of them to another thread.
func (fc *funcChecker) checkSentOnce(params []types.FuncParam, args []ast.Expr) {
	type use struct {
		span diag.Span
		sent bool
	}
	uses := make(map[*Symbol]use)
	add := func(sym *Symbol, u use) {
		prev, twice := uses[sym]
		if twice && (prev.sent || u.sent) {
			fc.a.Rep.ErrorWithHint(u.span,
				fmt.Sprintf("this call gets scoped closure %q twice, so two threads could run it at once", sym.Name),
				fmt.Sprintf("add `+ Shareable` to the type of %q if it doesn't change what it captures", sym.Name))
		}
		u.sent = u.sent || prev.sent
		uses[sym] = u
	}
	for i, arg := range args {
		if sym := fc.scopedOnce(arg); sym != nil {
			add(sym, use{span: arg.GetSpan(), sent: sendsOnce(params[i].Type)})
			continue
		}
		lit, ok := arg.(*ast.FuncLit)
		if !ok || !params[i].Scoped || fc.a.infoFor(lit).Lambda == nil {
			continue
		}
		for _, c := range fc.a.infoFor(lit).Lambda.Captures {
			if s := c.OuterSym; c.Borrowed && s != nil && (s.IsScopedParam || s.HoldsScoped) && sendsOnce(s.Type) {
				add(s, use{span: lit.Span})
			}
		}
	}
}
