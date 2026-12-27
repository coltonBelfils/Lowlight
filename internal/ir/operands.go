package ir

import (
	"slices"
	"strings"

	"lowlight/internal/ast"
	"lowlight/internal/types"
)

// Operands run from left to right (SPECIFICATION.md §5.1). Lowering one can return an expression that is computed
// later, together with the ones after it, so what a later one changes must not reach it.

// lowerNext lowers an operand that comes after the ones in done. The plain values among those that have to be
// computed before it are stored first, and done then holds the variables they are in. That goes for what it could
// change, and for calls that could change what it reads. The checker rules out both for the other values.
func (fl *funcLowerer) lowerNext(done []Expr, lower func() Expr) Expr {
	fl.pushInstrBuf()
	e := lower()
	code := fl.popInstrBuf()
	if before := slices.ContainsFunc(code, runs); before || runsCode(e) {
		for i, d := range done {
			if d != nil && !isFixed(d) && (before || isAggregatePlace(d)) {
				done[i] = fl.store(d)
			}
		}
	} else if len(code) > 0 {
		for i, d := range done {
			if d != nil && runsCode(d) {
				done[i] = fl.store(d)
			}
		}
	}
	for _, ins := range code {
		fl.emit(ins)
	}
	return e
}

// lowerReads lowers args, which are only read, and returns them after the ones in done, which run before them.
func (fl *funcLowerer) lowerReads(args []ast.Expr, done ...Expr) []Expr {
	for _, arg := range args {
		done = append(done, fl.lowerNext(done, func() Expr { return fl.lowerExprRead(arg) }))
	}
	return done
}

// lowerPair lowers the operands of a binary operator, which only reads them.
func (fl *funcLowerer) lowerPair(b *ast.BinaryExpr) (left, right Expr) {
	both := fl.lowerReads([]ast.Expr{b.Left, b.Right})
	return both[0], both[1]
}

// store computes e now, if its value is plain, and returns the variable that holds it.
func (fl *funcLowerer) store(e Expr) Expr {
	t := e.Type()
	if t == nil || !t.IsPlain() || t == types.TypeVoid || t == types.TypeNever {
		return e
	}
	slot := fl.allocSlot("_ll_operand", t)
	fl.assignLocal(slot, e)
	return NewLocalExpr(slot)
}

// runs reports whether ins may change more than a variable of the compiler's own.
func runs(ins Instr) bool {
	set, ok := ins.(*InstrAssign)
	return !ok || !isOwnLocal(set.Dst) || runsCode(set.Expr)
}

// isOwnLocal reports whether e is a variable that the compiler made, which is set once.
func isOwnLocal(e Expr) bool {
	l, ok := e.(*ExprLocal)
	return ok && strings.HasPrefix(l.Local.CName, "_ll_")
}

// isFixed reports whether nothing can change the value of e.
func isFixed(e Expr) bool {
	switch v := e.(type) {
	case *ExprLitInt, *ExprLitFloat, *ExprLitBool, *ExprLitChar, *ExprLitString, *ExprLitCString, *ExprLitNone, *ExprLitZero, *ExprConst, *ExprFuncRef:
		return true
	case *ExprLocal:
		return isOwnLocal(v) || v.Local.IsMutPtr // the second is an address
	case *ExprAddrOf:
		_, local := v.Place.(*ExprLocal)
		return local
	case *ExprField:
		return !v.IsPtr && isFixed(v.Base)
	case *ExprCast:
		return isFixed(v.Val)
	}
	return false
}

// isAggregatePlace reports whether e reads a value of several parts from memory. A call copies such an argument
// only once all of them are computed, in C.
func isAggregatePlace(e Expr) bool {
	switch v := e.(type) {
	case *ExprCast:
		return isAggregatePlace(v.Val)
	case *ExprLocal, *ExprGlobal, *ExprDeref, *ExprField, *ExprIndex, *ExprOptionalValue:
		switch t := types.UnwrapDistinct(e.Type()).(type) {
		case *types.Struct, *types.Tuple, *types.StackArray, *types.Optional:
			return true
		case *types.Enum:
			return t.IsTagged
		}
	}
	return false
}
