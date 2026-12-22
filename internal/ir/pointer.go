package ir

import (
	"fmt"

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
	return fl.followSteps(use.Steps, EnsureExpr(val, use.Own))
}

// followSteps returns the address that val, a value of type steps[0].Type, leads to.
func (fl *funcLowerer) followSteps(steps []*sema.PointerType, val Expr) Expr {
	var at Expr
	for i, s := range steps {
		if i > 0 {
			val = &ExprDeref{Ptr: at, Typ: s.Type}
		}
		at = fl.targetOf(s, val)
	}
	return at
}

// targetOf returns what p's `target` method returns for val.
func (fl *funcLowerer) targetOf(p *sema.PointerType, val Expr) Expr {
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
		panic(fmt.Sprintf("ir: `target` of %s tracks its caller", p.Type))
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
	if rf, ok := t.(*types.View); ok {
		slot := fl.allocSlot("_ll_at", &types.Ptr{Elem: rf.Elem})
		fl.assignLocal(slot, &ExprCast{Val: &ExprDeref{Ptr: at, Typ: rf}, From: rf, To: &types.Ptr{Elem: rf.Elem}})
		return NewLocalExpr(slot), rf.Elem
	}
	use := fl.info(e).Pointer
	if use == nil || use.Raw || !use.Steps[0].Type.Equals(t) {
		return at, t
	}
	return fl.followSteps(use.Steps, &ExprDeref{Ptr: at, Typ: t}), use.Elem()
}

// payloadVal returns the value that opt, a local holding the optional e, is used for.
func (fl *funcLowerer) payloadVal(e ast.Expr, local *Local, opt *types.Optional) (Expr, types.Type) {
	val := optUnwrapValExpr(local, opt)
	if rf, ok := opt.Elem.(*types.View); ok {
		return &ExprDeref{Ptr: val, Typ: rf.Elem}, rf.Elem
	}
	use := fl.info(e).Pointer
	if use == nil {
		return val, opt.Elem
	}
	return &ExprDeref{Ptr: fl.followSteps(use.Steps, val), Typ: use.Elem()}, use.Elem()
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
