package sema

import (
	"fmt"

	"lowlight/internal/ast"
	"lowlight/internal/types"
)

// Closures that may outlive the call (§7.7, §21.4).
//
// A function that takes a `+ Sendable` closure without `scoped` may hand it to a detached thread, so
// the closure must not hold a borrowing value. Callers check that for every parameter whose type
// contains such a closure or interface (sendsAway). A function can't know where its other borrowing
// parameters come from (a `SliceRef[T]`, or a `T` that is one), so where it has one, it may only pass
// on closures that can't hold it (checkSentAway).

// anyPart reports whether t or a part of it satisfies f, looking behind the raw pointers a struct
// may own.
func anyPart(t types.Type, seen map[types.Type]bool, f func(types.Type) bool) bool {
	return anyPartIn(t, seen, func(st *types.Struct) []types.StructField { return st.Fields }, f)
}

// anyOuterPart is anyPart for the parts that may refer to something outside the struct they are in
// (outerFields).
func anyOuterPart(t types.Type, f func(types.Type) bool) bool {
	return anyPartIn(t, map[types.Type]bool{}, outerFields, f)
}

func anyPartIn(t types.Type, seen map[types.Type]bool, fields func(*types.Struct) []types.StructField, f func(types.Type) bool) bool {
	if t == nil || t == types.TypeInvalid || seen[t] {
		return false
	}
	if f(t) {
		return true
	}
	switch v := types.CollView(t).(type) {
	case *types.Ptr:
		return anyPartIn(v.Elem, seen, fields, f)
	case *types.Optional:
		return anyPartIn(v.Elem, seen, fields, f)
	case *types.Vector:
		return anyPartIn(v.Elem, seen, fields, f)
	case *types.StackArray:
		return anyPartIn(v.Elem, seen, fields, f)
	case *types.Set:
		return anyPartIn(v.Elem, seen, fields, f)
	case *types.Map:
		return anyPartIn(v.Key, seen, fields, f) || anyPartIn(v.Value, seen, fields, f)
	case *types.Distinct:
		return anyPartIn(v.Base, seen, fields, f)
	case *types.Tuple:
		for _, el := range v.Elems {
			if anyPartIn(el, seen, fields, f) {
				return true
			}
		}
	case *types.Enum:
		seen[t] = true
		for _, vr := range v.Variants {
			if anyPartIn(vr.Payload, seen, fields, f) {
				return true
			}
		}
	case *types.Struct:
		seen[t] = true
		for _, fd := range fields(v) {
			if anyPartIn(fd.Type, seen, fields, f) {
				return true
			}
		}
	}
	return false
}

// isSentClosure reports whether t is a closure or interface type that another thread may use.
func isSentClosure(t types.Type) bool {
	switch v := t.(type) {
	case *types.Func:
		return v.Closure && v.Props&(types.PropSendable|types.PropShareable) != 0
	case *types.Interface:
		return v.Props&(types.PropSendable|types.PropShareable) != 0
	}
	return false
}

// sendsAway reports whether the function may hand what it gets for p to a detached thread.
func sendsAway(p types.FuncParam) bool {
	return !p.Scoped && !p.Opaque && anyPart(p.Type, map[types.Type]bool{}, isSentClosure)
}

// recvParam is fi's receiver as sendsAway sees it: in `List[T].push`, what T holds is not the
// method's business.
func recvParam(p types.FuncParam) types.FuncParam {
	t := p.Type
	if v, ok := types.CollView(t).(*types.Struct); ok {
		for _, arg := range v.TypeArgs {
			p.Opaque = p.Opaque || typeMayHoldArenaRef(arg)
		}
	} else if _, ok := t.(*types.Struct); !ok {
		p.Opaque = true
	}
	return p
}

// maySendBorrow reports whether a value of type t can hold a borrowing value that other threads may use.
func maySendBorrow(t types.Type) bool {
	return anyPart(t, map[types.Type]bool{}, func(t types.Type) bool {
		switch v := t.(type) {
		case *types.Struct:
			return v.Borrowing && types.MissingProp(t, types.PropSendable) == nil
		case *types.Enum:
			return v.Borrowing && types.MissingProp(t, types.PropSendable) == nil
		}
		return isSentClosure(t)
	})
}

// noteParam records what the function being checked knows about its parameter sym.
func (fc *funcChecker) noteParam(sym *Symbol, p types.FuncParam) {
	sym.Written = p.Written
	if p.Scoped {
		// It may borrow the caller's variables, so it can be called and passed on to other `scoped`
		// parameters, but not stored, returned or captured.
		sym.IsScopedParam, sym.KeptBy, sym.ArenaDepth = true, p.KeptBy, callerDepth
	}
	if sendsAway(p) {
		_, sym.OutlivesCall = p.Type.(*types.Func)
	} else if !p.Scoped && maySendBorrow(p.Type) {
		fc.borrowingParam = sym
	}
}

// checkSentAway checks the argument for a parameter p that sendsAway.
func (fc *funcChecker) checkSentAway(arg ast.Expr, p types.FuncParam) {
	if fc.unsafeDepth > 0 || !sendsAway(p) {
		return
	}
	if sym := fc.rootSymbolOfExpr(arg); sym != nil && (sym.IsScopedParam || sym.HoldsScoped) {
		return // reported as a scoped closure that escapes
	}
	hint := "let the function finish with the closure before it returns (`scoped` on its parameter), or move owned data into the closure instead"
	if fc.ownDepth(arg) > 0 {
		fc.a.Rep.ErrorWithHint(arg.GetSpan(),
			fmt.Sprintf("this value holds a borrow, but the function may keep the `+ Sendable` closure in its %s parameter after it returns", p.Type), hint)
		return
	}
	if fc.borrowingParam == nil || fc.outlivesCall(arg) {
		return
	}
	fc.a.Rep.ErrorWithHint(arg.GetSpan(),
		fmt.Sprintf("this value may hold the borrow in parameter %q, but the function may keep the `+ Sendable` closure in its %s parameter after it returns", fc.borrowingParam.Name, p.Type), hint)
}

// outlivesCall reports whether e can't hold a borrow that one of this function's parameters brought.
func (fc *funcChecker) outlivesCall(e ast.Expr) bool {
	switch v := stripOwn(e).(type) {
	case *ast.IdentExpr:
		sym := fc.lookupVar(v.Name)
		return sym != nil && (sym.OutlivesCall || sym.IsTopLevel)
	case *ast.FuncLit:
		li := fc.a.infoFor(v).Lambda
		if li == nil {
			return true
		}
		for _, c := range li.Captures {
			if !c.OuterSym.OutlivesCall && maySendBorrow(c.Type) {
				return false
			}
		}
		return true
	}
	return !maySendBorrow(fc.a.infoFor(e).Type)
}

// isOpaqueParam reports whether te names its value's type only through type parameters, so the
// function can't tell whether there is a `+ Sendable` closure in it.
func isOpaqueParam(te ast.TypeExpr, subst map[string]types.Type) bool {
	generic, sent := namesTypeParam(te, subst)
	return generic && !sent
}

// written returns how te, the type of something, is written.
func written(te ast.TypeExpr, subst map[string]types.Type) types.Written {
	if generic, _ := namesTypeParam(te, subst); !generic {
		return types.WrittenOut
	}
	if isDirectSubstTypeParam(te, subst) {
		return types.WrittenAny
	}
	return types.WrittenWithParams
}

// namesTypeParam reports whether te names a type parameter, and whether it names a property (`+ Sendable`).
func namesTypeParam(te ast.TypeExpr, subst map[string]types.Type) (generic, sent bool) {
	if len(subst) == 0 {
		return false, false
	}
	var walk func(te ast.TypeExpr)
	walk = func(te ast.TypeExpr) {
		switch v := te.(type) {
		case *ast.NamedType:
			if _, ok := subst[v.Name]; ok && v.Module == "" {
				generic = true
			}
			for _, arg := range v.TypeArgs {
				walk(arg)
			}
		case *ast.OptionalType:
			walk(v.Elem)
		case *ast.MutBorrowType:
			walk(v.Elem)
		case *ast.OwnType:
			walk(v.Elem)
		case *ast.ScopedType:
			walk(v.Elem)
		case *ast.VectorType:
			walk(v.Elem)
		case *ast.StackArrayType:
			walk(v.Elem)
		case *ast.SetType:
			walk(v.Elem)
		case *ast.MapType:
			walk(v.Key)
			walk(v.Value)
		case *ast.TupleType:
			for _, el := range v.Elems {
				walk(el)
			}
		case *ast.PropType:
			sent = true
		}
	}
	walk(te)
	return generic, sent
}
