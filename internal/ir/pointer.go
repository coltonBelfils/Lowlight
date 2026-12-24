package ir

import (
	"lowlight/internal/ast"
	"lowlight/internal/sema"
	"lowlight/internal/types"
)

// Pointers used for the values they point at (sema.PointerUse). Such an expression is a place: its
// address is what the pointer type's `target` method returns.

// follows reports whether e stands for a value that a pointer points at.
func (fl *funcLowerer) follows(e ast.Expr) bool {
	p := fl.info(e).Pointer
	return p != nil && !p.Opt && !p.Raw
}

// followedAddr lowers e, a pointer, to the address of the value it is used for.
func (fl *funcLowerer) followedAddr(e ast.Expr) Expr {
	return fl.followSteps(e, fl.info(e).Pointer.Steps, fl.ownValue(e))
}

// followedOpt lowers e, an optional pointer, to an optional copy of the value it is used for.
func (fl *funcLowerer) followedOpt(e ast.Expr) Expr {
	use := fl.info(e).Pointer
	from, to := use.Own.(*types.Optional), types.NewOptional(use.Elem())
	fl.tc.visit(from)
	fl.tc.visit(to)
	ptr := fl.allocSlot("_ll_optref", from)
	fl.assignLocal(ptr, fl.ownValue(e))
	val := fl.allocSlot("_ll_optval", to)
	fl.assignLocal(val, NewLitNone(to))
	fl.pushInstrBuf()
	at := fl.followSteps(e, use.Steps, optUnwrapValExpr(ptr, from))
	fl.assignLocal(val, fl.wrapInOptionalExpr(&ExprDeref{Ptr: at, Typ: use.Elem()}, to))
	fl.emit(&InstrIf{Cond: optHasValueExpr(ptr, from), Then: fl.popInstrBuf()})
	return NewLocalExpr(val)
}

// ownValue lowers e, a pointer, to its own value.
func (fl *funcLowerer) ownValue(e ast.Expr) Expr {
	use := fl.info(e).Pointer
	own := *fl.info(e)
	own.Type, own.Pointer = use.Own, nil
	own.WrapOptional, own.BoxInterface, own.BorrowAsView, own.ToClosure = false, nil, false, nil // of the value
	if fl.ownInfos == nil {
		fl.ownInfos = map[ast.Expr]*sema.ExprInfo{}
	}
	fl.ownInfos[e] = &own
	val := fl.lowerExprRead(e)
	delete(fl.ownInfos, e)
	return EnsureExpr(val, use.Own)
}

// followSteps returns the address that val, the value of e of type steps[0].Type, leads to.
func (fl *funcLowerer) followSteps(e ast.Expr, steps []*sema.PointerType, val Expr) Expr {
	var at Expr
	for i, s := range steps {
		if i > 0 {
			val = &ExprDeref{Ptr: at, Typ: s.Type}
		}
		at = fl.targetOf(e, s, val)
	}
	return at
}

// targetOf returns what p's `target` method returns for val, the value of e.
func (fl *funcLowerer) targetOf(e ast.Expr, p *sema.PointerType, val Expr) Expr {
	fl.tc.visit(p.Type)
	ptrTy := &types.Ptr{Elem: p.Elem}
	if p.Field != "" {
		if st, ok := types.UnwrapDistinct(p.Type).(*types.Struct); ok {
			if f, i := st.FieldByName(p.Field); f != nil {
				at := &ExprField{Base: val, FieldName: f.CName, FieldIdx: i, Typ: f.Type}
				if irPlaceAddr(val, p.Type) != nil {
					return at
				}
				slot := fl.allocSlot("_ll_at", ptrTy)
				fl.assignLocal(slot, at)
				return NewLocalExpr(slot)
			}
		}
	}
	args := []Expr{val}
	if p.Target.TrackCaller {
		args = fl.appendTrackCallerArgs(args, e)
	}
	slot := fl.allocSlot("_ll_at", ptrTy)
	fl.assignLocal(slot, &ExprCall{
		Callee: &ExprFuncRef{Name: p.Target.CName, TargetFunc: p.Target, FuncType: p.Target.Sig},
		Args:   args,
		Typ:    ptrTy,
	})
	return NewLocalExpr(slot)
}

// followPayload is followedAddr for what is in e, an optional pointer used through `?.`: at is the
// address of a value of type t, and the result that of the value it is used for. If t is not a pointer,
// that is the value itself.
func (fl *funcLowerer) followPayload(e ast.Expr, at Expr, t types.Type) (Expr, types.Type) {
	use := fl.info(fl.unwrapASTWrappers(e)).Pointer
	if use == nil || use.Raw || !use.Steps[0].Type.Equals(t) {
		return at, t
	}
	return fl.followSteps(e, use.Steps, &ExprDeref{Ptr: at, Typ: t}), use.Elem()
}

// payloadVal returns the value that opt, a local holding the optional e, is used for.
func (fl *funcLowerer) payloadVal(e ast.Expr, local *Local, opt *types.Optional) (Expr, types.Type) {
	val := optUnwrapValExpr(local, opt)
	use := fl.info(fl.unwrapASTWrappers(e)).Pointer
	if use == nil {
		return val, opt.Elem
	}
	return &ExprDeref{Ptr: fl.followSteps(e, use.Steps, val), Typ: use.Elem()}, use.Elem()
}

// goesThroughPointer reports whether the place e is reached through a pointer, which may be, or come
// from, a temporary that owns what it points at (`make_box().items`). A construct that keeps using the
// place must keep the statement's temporaries alive.
func (fl *funcLowerer) goesThroughPointer(e ast.Expr) bool {
	for e != nil {
		e = fl.unwrapASTWrappers(e)
		if fl.follows(e) || fl.lends(e) {
			return true
		}
		switch v := e.(type) {
		case *ast.MemberExpr:
			e = fl.resolvedMemberBase(v)
		case *ast.IndexExpr:
			if fl.info(v).IndexPlace {
				return true
			}
			e = v.Base
		case *ast.UnaryExpr:
			p := fl.info(fl.unwrapASTWrappers(v.Operand)).Pointer
			return p != nil && p.Raw
		case *ast.CallExpr:
			e = fl.info(v).MethodRecv
		default:
			return false
		}
	}
	return false
}
