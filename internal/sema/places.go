package sema

import (
	"fmt"

	"lowlight/internal/ast"
	"lowlight/internal/token"
	"lowlight/internal/types"
)

// `x[k]` is a place, like an element of a list, if x's type has the methods of `PlaceIndexable[K, V]` (§5.7).
// ExprInfo.IndexCall is then the call that finds it, and ExprInfo.IndexPlace is set. Where `x[k]` is read,
// that is `x.must_at(k)`, which lends the element. Where it is changed, that is `x.must_ref(k)`, whose
// ExprInfo.Pointer says to use the `Ref[V]` it returns for the element.
//
// The checks for borrows treat `x[k]` as a part of x that isn't known, so x is in use for exactly as long as
// a list would be for `xs[i]`. The by-field rule and the links also look at what the call returns: a
// `must_ref` can return a reference to something outside x.
//
// In a map `m[k] = v` can add an element, so there `m[k]` isn't a place. A type that has `insert` is
// one of those, whatever else it has.

const (
	placeReadMethod   = "must_at"
	placeChangeMethod = "must_ref"
)

// indexesPlace reports whether `x[k]` on an x of type t is a place that calls find.
func (fc *funcChecker) indexesPlace(t types.Type) bool {
	return !isBuiltinIndexBase(t) && !fc.hasIndexMethod(t, "insert") &&
		fc.hasIndexMethod(t, placeReadMethod) && fc.hasIndexMethod(t, placeChangeMethod)
}

// placeCall checks the call of method that finds idx. It returns the type of the element.
func (fc *funcChecker) placeCall(idx *ast.IndexExpr, method string) (*ast.CallExpr, types.Type) {
	mem := &ast.MemberExpr{Base: idx.Base, Member: method, Span: idx.Span}
	call := &ast.CallExpr{Callee: mem, Args: []ast.Expr{idx.Index}, Span: idx.Span}
	inf := fc.a.infoFor(call)
	inf.PlaceCall = true
	if method == placeChangeMethod {
		fc.changed.mem = mem
	}
	t := fc.checkExpr(call, true)
	if t == types.TypeInvalid {
		return call, t
	}
	from, _ := calledSources(inf, func() types.Type { return nil })
	var good bool
	if method == placeReadMethod {
		good = inf.Loan && inf.MethodRecvMode == types.ModeRead && from.Has(0)
	} else if p := fc.a.pointerType(t); p != nil && p.Type.IsPlain() && inf.MethodRecvMode == types.ModeMut && from.Has(0) {
		good = true
		fc.follow(call, []*PointerType{p}, false)
		t = p.Elem
	}
	if !good {
		fc.a.Rep.ErrorWithHint(idx.Span,
			fmt.Sprintf("cannot index value of type %s: its method `%s` is not the one of `PlaceIndexable[K, V]`", fc.a.infoFor(idx.Base).Type, method),
			"`x[k]` needs `must_at: fn(self, key: K) scoped V` and `must_ref: fn(&self, key: K) scoped Ref[V]`")
		return call, types.TypeInvalid
	}
	return call, t
}

// checkIndexPlace checks `x[k]` where that is a place, as one that is read.
func (fc *funcChecker) checkIndexPlace(idx *ast.IndexExpr) types.Type {
	inf := fc.a.infoFor(idx)
	fc.readsAllOf(idx.Base)
	if !onlyNames(idx) {
		if fc.placeMoves == nil {
			fc.placeMoves = map[*ast.IndexExpr]map[*Symbol]MoveState{}
		}
		fc.placeMoves[idx] = fc.cloneMoves()
	}
	inf.IndexCall, inf.Type = fc.placeCall(idx, placeReadMethod)
	inf.IndexPlace = inf.Type != types.TypeInvalid
	return inf.Type
}

// onlyNames reports whether checking e twice does no harm: it moves nothing.
func onlyNames(e ast.Expr) bool {
	switch v := e.(type) {
	case *ast.IdentExpr, *ast.IntLit, *ast.StringLit:
		return true
	case *ast.MemberExpr:
		return onlyNames(v.Base)
	case *ast.IndexExpr:
		return onlyNames(v.Base) && onlyNames(v.Index)
	}
	return false
}

// readsAllOf notes that any part of the place e may be read, not only the one that e is followed by.
func (fc *funcChecker) readsAllOf(e ast.Expr) {
	at := e
	for {
		switch v := at.(type) {
		case *ast.MemberExpr:
			at = v.Base
			continue
		case *ast.IndexExpr:
			at = v.Base
			continue
		case *ast.IdentExpr:
			delete(fc.readPaths, v)
			fc.registerReadPath(e)
		}
		return
	}
}

// indexPlaceIn returns the `x[k]` that calls find and that place is or is in, or nil. What is behind a
// reference in one isn't in it.
func (fc *funcChecker) indexPlaceIn(place ast.Expr) *ast.IndexExpr {
	for e := place; e != nil; {
		e = unwrapExprWrappers(e)
		inf := fc.a.infoFor(e)
		if inf.through() {
			return nil
		}
		switch v := e.(type) {
		case *ast.IndexExpr:
			if inf.IndexPlace {
				return v
			}
			if inf.IndexCall != nil {
				return nil
			}
			e = v.Base
		case *ast.MemberExpr:
			if IsVariantShorthand(v) {
				return nil
			}
			e = fc.a.resolvedMemberBase(v)
		case *ast.UnaryExpr:
			if v.Op == token.Star || inf.RefCall != nil {
				return nil
			}
			e = v.Operand
		case *ast.CallExpr:
			if !isProjectionBuiltin(inf.BuiltinName) {
				return nil
			}
			e = inf.MethodRecv
		default:
			return nil
		}
	}
	return nil
}

// changedPlace is the receiver of a `must_ref` call that stands for changing something.
type changedPlace struct {
	mem    *ast.MemberExpr
	action string // what the program does with the element
	marked bool   // placeMarked where it does that
}

// changePlace makes the `x[k]` that place is in, if it is in one, stand for `x.must_ref(k)`, because
// place is about to be changed. It reports whether x can be changed.
func (fc *funcChecker) changePlace(place ast.Expr, action string) bool {
	idx := fc.indexPlaceIn(place)
	if idx == nil {
		return true
	}
	inf := fc.a.infoFor(idx)
	if inf.changesPlace() {
		return true
	}
	// `x` and `k` are checked again, in the state they were first checked in.
	now := fc.moves
	if m, ok := fc.placeMoves[idx]; ok {
		fc.moves = fc.cloneMovesFrom(m)
	}
	outer, marked, errs := fc.changed, fc.placeMarked, fc.a.Rep.Len()
	fc.changed, fc.placeMarked = &changedPlace{action: action, marked: marked}, false
	call, t := fc.placeCall(idx, placeChangeMethod)
	fc.changed, fc.placeMarked, fc.moves = outer, marked, now
	if t == types.TypeInvalid {
		return false
	}
	if !t.Equals(inf.placeType()) {
		fc.a.Rep.Errorf(idx.Span, "cannot index value of type %s: `must_at` gives a %s, but `must_ref` a reference to a %s", fc.a.infoFor(idx.Base).Type, inf.placeType(), t)
		return false
	}
	inf.IndexCall = call
	return fc.a.Rep.Len() == errs
}

// placeType is the type of the element that inf, the information of an `x[k]`, stands for.
func (inf *ExprInfo) placeType() types.Type { return inf.OwnType() }

// changesPlace reports whether inf is that of an `x[k]` that stands for `x.must_ref(k)`.
func (inf *ExprInfo) changesPlace() bool {
	if !inf.IndexPlace {
		return false
	}
	mem, _ := inf.IndexCall.Callee.(*ast.MemberExpr)
	return mem != nil && mem.Member == placeChangeMethod
}

// lendsIndex returns the lending call that e, an `x[k]`, stands for, or nil.
func (a *Analyzer) lendsIndex(e *ast.IndexExpr) *ast.CallExpr {
	if inf := a.infoFor(e); inf.IndexPlace && !inf.changesPlace() {
		return inf.IndexCall
	}
	return nil
}
