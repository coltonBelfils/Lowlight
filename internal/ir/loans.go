package ir

import (
	"lowlight/internal/ast"
	"lowlight/internal/token"
	"lowlight/internal/types"
)

// Loans (sema/loans.go). A lending function returns the bits of a value that its source owns, so
// neither side destroys the result. In the caller, the call counts as a place: a slot that holds
// those bits and that nothing owns.

// lends reports whether e is a call that lends its result.
func (fl *funcLowerer) lends(e ast.Expr) bool {
	call, ok := e.(*ast.CallExpr)
	return ok && fl.info(call).Loan
}

// lentAddr evaluates e, a lending call, and returns the address of its result.
func (fl *funcLowerer) lentAddr(e ast.Expr) Expr {
	ty := fl.info(e).Type
	slot := fl.allocSlot("_ll_lent", ty)
	fl.assignLocal(slot, fl.lowerRawExpr(e, nil, false))
	return &ExprAddrOf{Place: NewLocalExpr(slot), Typ: &types.Ptr{Elem: ty}}
}

// lowerLoanVar lowers `let scoped x = v` and `let scoped x = v ?? <unwind>` into loc, which owns nothing.
func (fl *funcLowerer) lowerLoanVar(s *ast.VarStmt, loc *Local) {
	val := fl.lowerExprRead(s.Value)
	if s.FallbackUnwind == nil {
		fl.assignLocal(loc, EnsureExpr(val, loc.Type))
		fl.flushStmtTemps()
		return
	}
	opt, ok := fl.info(s.Value).Type.(*types.Optional)
	if !ok {
		return // reported by the checker
	}
	tmp := fl.allocSlot("_ll_lent", opt)
	fl.assignLocal(tmp, EnsureExpr(val, opt))
	fl.flushStmtTemps()
	fl.pushInstrBuf()
	fl.lowerUnwindStmt(s.FallbackUnwind)
	none := fl.popInstrBuf()
	fl.emit(&InstrIf{
		Cond: &ExprUnary{Op: token.KwNot, Operand: optHasValueExpr(tmp, opt), Typ: types.TypeBool},
		Then: none,
	})
	val = optUnwrapValExpr(NewLocalExpr(tmp), opt)
	if !types.Rep(opt.Elem).Equals(types.Rep(loc.Type)) {
		switch to := loc.Type.(type) {
		case *types.Interface:
			val = fl.viewLent(val, opt.Elem, to)
		case *types.Optional:
			val = fl.wrapLent(val, to)
		}
	}
	fl.assignLocal(loc, val)
}

// The `?T` of a recursive type is a pointer to a box. A lent T is not in one, and its address may be
// in the frame of the function that lends it, so such a result is passed back as a `+[bool, T]`.

// callResult returns the value of call, which is typed with the callee's declared result type. loan says
// that the callee lends it.
func (fl *funcLowerer) callResult(call *ExprCall, loan bool) Expr {
	opt, ok := call.Typ.(*types.Optional)
	if !loan || !ok || !opt.IsBoxed() {
		return call
	}
	call.Typ = types.LentResult(opt)
	fl.tc.visit(call.Typ)
	pair := fl.allocSlot("_ll_lentp", call.Typ)
	fl.assignLocal(pair, call)
	res := fl.allocSlot("_ll_lent", opt)
	fl.assignLocal(res, optNoneExpr(opt))
	fl.pushInstrBuf()
	val := &ExprField{Base: NewLocalExpr(pair), FieldName: "_1", FieldIdx: 1, Typ: opt.Elem}
	fl.assignLocal(res, &ExprWrapOptional{OptType: opt, Value: val, Borrowed: true})
	some := fl.popInstrBuf()
	fl.emit(&InstrIf{Cond: &ExprField{Base: NewLocalExpr(pair), FieldName: "_0", Typ: types.TypeBool}, Then: some})
	return NewLocalExpr(res)
}

// optChainResult returns the value of call, a call through `?.` of a function that returns ret, as the
// optional opt.
func (fl *funcLowerer) optChainResult(call *ExprCall, ret types.Type, loan bool, opt *types.Optional) Expr {
	val := fl.callResult(call, loan)
	return fl.optChainValue(val, ret, loan, opt)
}

// optChainValue wraps val, what a call through `?.` returned, into opt if it isn't an optional already.
func (fl *funcLowerer) optChainValue(val Expr, ret types.Type, loan bool, opt *types.Optional) Expr {
	if _, already := ret.(*types.Optional); already {
		return val
	}
	if loan {
		return fl.wrapLent(val, opt)
	}
	return fl.wrapInOptionalExpr(val, opt)
}

// wrapLent wraps val, a value that something else owns, into opt.
func (fl *funcLowerer) wrapLent(val Expr, opt *types.Optional) Expr {
	if !opt.IsBoxed() {
		return fl.wrapInOptionalExpr(val, opt)
	}
	slot := fl.allocSlot("_ll_lent", opt.Elem)
	fl.assignLocal(slot, EnsureExpr(val, opt.Elem))
	return &ExprWrapOptional{OptType: opt, Value: NewLocalExpr(slot), Borrowed: true}
}

// viewLent makes an ifc of val, a value of type t that something else owns.
func (fl *funcLowerer) viewLent(val Expr, t types.Type, ifc *types.Interface) Expr {
	fl.tc.visit(ifc)
	slot := fl.allocSlot("_ll_lent", t)
	fl.assignLocal(slot, EnsureExpr(val, t))
	at := &ExprAddrOf{Place: NewLocalExpr(slot), Typ: &types.Ptr{Elem: t}}
	return &ExprBoxInterface{IfcType: ifc, ConcreteType: t, Value: at, Owned: false}
}

// returnSlot returns slot, the function's result.
func (fl *funcLowerer) returnSlot(slot *Local) {
	opt, ok := slot.Type.(*types.Optional)
	if !fl.lendsResult || !ok || !opt.IsBoxed() {
		fl.emit(&InstrReturn{Expr: NewLocalExpr(slot)})
		return
	}
	abi := types.LentResult(opt)
	fl.tc.visit(abi)
	pair := fl.allocSlot("_ll_lentp", abi)
	fl.assignLocal(pair, NewLitZero(abi))
	fl.pushInstrBuf()
	set := func(name string, i int, t types.Type, v Expr) {
		fl.emit(&InstrAssign{Dst: &ExprField{Base: NewLocalExpr(pair), FieldName: name, FieldIdx: i, Typ: t}, Expr: v})
	}
	set("_0", 0, types.TypeBool, NewLitBool(true))
	set("_1", 1, opt.Elem, optUnwrapValExpr(NewLocalExpr(slot), opt))
	some := fl.popInstrBuf()
	fl.emit(&InstrIf{Cond: optHasValueExpr(NewLocalExpr(slot), opt), Then: some})
	fl.emit(&InstrReturn{Expr: NewLocalExpr(pair)})
}

// hasResults reports whether e's value comes from the results inside it, which are lent one by one.
func hasResults(e ast.Expr) bool {
	switch v := e.(type) {
	case *ast.BlockExpr, *ast.IfExpr, *ast.MatchExpr:
		return true
	case *ast.BinaryExpr:
		return v.Op == token.QuestQuest
	}
	return false
}
