package sema

import (
	"lowlight/internal/ast"
	"lowlight/internal/types"
)

// evalPtrMethod runs a method of `raw.Ptr[T]` on the pointer pv at compile time.
func (s *ctState) evalPtrMethod(call *ast.CallExpr, inf *ExprInfo, pv *ctVal) (*ctVal, ctSignal) {
	if !s.allowStdUnsafe() {
		return nil, abortSig(call.Span, "using a raw pointer (`%s`) is forbidden at compile time", inf.BuiltinName)
	}
	isPtr := pv != nil && pv.kind == ctPointer && pv.ptrVal != nil
	isNull := !isPtr || pv.ptrVal.alloc == nil && pv.ptrVal.place == nil
	deref := func() (*ctPlace, ctSignal) {
		if !isPtr {
			return nil, abortSig(call.Span, "`%s` needs a pointer at compile time", inf.BuiltinName)
		}
		dp, sig := s.ptrDerefPlace(pv.ptrVal, call.Span)
		return &dp, sig
	}

	switch inf.BuiltinName {
	case "ptr.is_null":
		return newCtBool(isNull), okSig()

	case "ptr.addr":
		return newCtInt(pv.ptrAddr(), types.TypeU64), okSig()

	case "ptr.cast":
		if !isPtr {
			return nil, abortSig(call.Span, "unsupported `ptr.cast` at compile time")
		}
		cp := *pv.ptrVal
		cp.elemTy = inf.IntrinsicType
		cp.elemSize = s.simElemSize(inf.IntrinsicType)
		cp.castTy = inf.IntrinsicType
		return &ctVal{kind: ctPointer, ty: &types.Ptr{Elem: inf.IntrinsicType}, ptrVal: &cp}, okSig()

	case "ptr.read":
		dp, sig := deref()
		if sig.kind != sigNone {
			return nil, sig
		}
		val, sig := dp.get()
		if sig.kind != sigNone {
			return nil, sig
		}
		return val.clone(), okSig()

	case "ptr.write":
		nv, sig := s.evalExpr(call.Args[0])
		if sig.kind != sigNone {
			return nil, sig
		}
		dp, sig := deref()
		if sig.kind != sigNone {
			return nil, sig
		}
		return newCtVoid(), dp.set(nv.clone())

	case "ptr.add":
		ov, sig := s.evalExpr(call.Args[0])
		if sig.kind != sigNone {
			return nil, sig
		}
		off := ov.asInt64()
		if isPtr && pv.ptrVal.frameAlive != nil && !*pv.ptrVal.frameAlive {
			return nil, abortSig(call.Span, "`ptr.add` use-after-return on stack pointer at compile time")
		}
		if off == 0 && (isNull || pv.ptrVal.alloc == nil) {
			return pv, okSig()
		}
		if isNull {
			return nil, abortSig(call.Span, "null pointer arithmetic in `ptr.add` at compile time")
		}
		p := pv.ptrVal
		if p.alloc == nil {
			return nil, abortSig(call.Span, "pointer arithmetic on non-heap address in `ptr.add` at compile time")
		}
		if p.alloc.freed {
			return nil, abortSig(call.Span, "`ptr.add` on freed pointer at compile time")
		}
		delta, okMul := mulInt64Checked(off, p.elemSize)
		if !okMul {
			return nil, abortSig(call.Span, "`ptr.add` byte offset overflow (%d * %d)", off, p.elemSize)
		}
		newOff, okAdd := addInt64Checked(p.byteOff, delta)
		if !okAdd {
			return nil, abortSig(call.Span, "`ptr.add` byte offset overflow")
		}
		cp := *p
		cp.byteOff = newOff
		if off != 0 {
			cp.place = nil
		}
		return &ctVal{kind: ctPointer, ty: pv.ty, ptrVal: &cp}, okSig()
	}
	return nil, abortSig(call.Span, "unsupported `%s` at compile time", inf.BuiltinName)
}
