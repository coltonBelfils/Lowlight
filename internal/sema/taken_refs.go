package sema

import (
	"fmt"

	"lowlight/internal/ast"
	"lowlight/internal/token"
	"lowlight/internal/types"
)

// `&place` as a value (§7.6) is a `Ref[T]` to the place. It stands for a call of the std/core function
// marked `@lang("ref_to")`, which borrows the place like any `scoped` result does, so everything that
// follows calls follows it too.

// refToName is what the call in ExprInfo.RefCall calls. No name in a program can be `&`.
const refToName = "&"

func (fc *funcChecker) checkTakenRef(u *ast.UnaryExpr) types.Type {
	inf := fc.a.infoFor(u)
	if fc.refToMaybeNone(u) {
		inf.Type = types.TypeInvalid
		return inf.Type
	}
	arg := &ast.UnaryExpr{Op: token.Amp, Operand: u.Operand, Span: u.Span}
	call := &ast.CallExpr{Callee: &ast.IdentExpr{Name: refToName, Span: u.Span}, Args: []ast.Expr{arg}, Span: u.Span}
	inf.RefCall = call
	fc.a.infoFor(arg).RefArg = true
	inf.Type = fc.checkExpr(call, true)
	return inf.Type
}

// refToMaybeNone reports a `&place` whose place may be `none`.
func (fc *funcChecker) refToMaybeNone(u *ast.UnaryExpr) bool {
	moves := fc.cloneMoves()
	fc.probing++
	t := fc.checkExpr(u.Operand, true)
	fc.probing--
	fc.moves = moves
	if _, ok := t.(*types.Optional); !ok {
		return false
	}
	name, what := "x", "this value"
	if root, path := fc.placePath(u.Operand); root != nil {
		name = placeName(root, path)
		what = fmt.Sprintf("%q", name)
	}
	fc.a.Rep.ErrorWithHint(u.Span, fmt.Sprintf("%s may be `none`, so there may be nothing to refer to", what),
		fmt.Sprintf("check it first: `if(&%s as &v): ...`, and then use `&v`", name))
	return true
}

// isRefTo reports whether call stands for a `&place`.
func isRefTo(call *ast.CallExpr) bool {
	id, ok := call.Callee.(*ast.IdentExpr)
	return ok && id.Name == refToName
}

// takenRef returns the call that e stands for if it is a `&place` used as a value, and otherwise nil.
func (a *Analyzer) takenRef(e ast.Expr) *ast.CallExpr {
	if u, ok := e.(*ast.UnaryExpr); ok && u.Op == token.Amp {
		return a.infoFor(u).RefCall
	}
	return nil
}

// stripArg returns what the argument e passes: the place in `&place`, unless that is a value itself.
func (a *Analyzer) stripArg(e ast.Expr) ast.Expr {
	e = stripOwn(e)
	if c := a.takenRef(e); c != nil {
		return c
	}
	if u, ok := e.(*ast.UnaryExpr); ok && u.Op == token.Amp {
		return unwrapExprWrappers(u.Operand)
	}
	return e
}

// wantsRef reports whether a parameter of type t takes a pointer, so that `&place` for it is a value.
func (fc *funcChecker) wantsRef(t types.Type) bool {
	if o, ok := t.(*types.Optional); ok {
		t = o.Elem
	}
	return fc.a.pointerType(t) != nil
}

// unwrapsToInfer reports whether the type arguments of a call follow from the type of what the mark on
// its argument u is on. A `&place` for an `own` parameter is a value.
func unwrapsToInfer(u *ast.UnaryExpr, p ast.Param) bool {
	_, own := p.Type.(*ast.OwnType)
	return u.Op == token.KwOwn || u.Op == token.Amp && !own
}

// borrowAction says for messages what the mark in the argument u does.
func (fc *funcChecker) borrowAction(u *ast.UnaryExpr) string {
	if fc.a.infoFor(u).RefArg {
		return "take a reference to"
	}
	return "mutably borrow"
}

// refBase returns the reference that leads to place, which is reached through one. stays is false if place
// is in a list, optional or enum behind that reference, which may move or destroy it.
func (a *Analyzer) refBase(place ast.Expr) (base ast.Expr, stays bool) {
	stays = true
	for e := place; e != nil; {
		e = unwrapExprWrappers(e)
		inf := a.infoFor(e)
		if inf.through() {
			return e, stays
		}
		switch v := e.(type) {
		case *ast.UnaryExpr:
			if v.Op == token.Star {
				return v.Operand, stays
			}
			e = v.Operand
		case *ast.MemberExpr:
			e = a.resolvedMemberBase(v)
		case *ast.IndexExpr:
			if _, inline := a.infoFor(v.Base).Type.(*types.StackArray); !inline {
				stays = false
			}
			e = v.Base
		case *ast.CallExpr:
			if !isProjectionBuiltin(inf.BuiltinName) || inf.MethodRecv == nil {
				return nil, false
			}
			stays = stays && inf.BuiltinName == "struct.field"
			e = inf.MethodRecv
		default:
			return nil, false
		}
	}
	return nil, false
}

// leadsByFields reports whether only fields lead to place from a reference.
func (a *Analyzer) leadsByFields(place ast.Expr) bool {
	base, stays := a.refBase(place)
	return base != nil && stays
}
