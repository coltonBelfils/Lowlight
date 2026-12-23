package sema

import (
	"fmt"
	"slices"

	"lowlight/internal/ast"
	"lowlight/internal/token"
	"lowlight/internal/types"
)

// `&place` as a value (§7.6) is a `Ref[T]` to the place. It stands for a call of the std/core function
// marked `@lang("ref_to")`, which borrows the place like any `scoped` result does, so everything that
// follows calls follows it too.

//
// `&xs[a..b]` is a `SliceRef[T]`, and stands for a call of the method `_slice_ref` in the same way.

// refToName is what the call in ExprInfo.RefCall calls. No name in a program can be `&`.
const refToName = "&"

const sliceRefMethod = "_slice_ref"

func (fc *funcChecker) checkTakenRef(u *ast.UnaryExpr) types.Type {
	inf := fc.a.infoFor(u)
	if sl := takenSlice(u); sl != nil {
		inf.Type = fc.checkTakenSlice(u, sl)
		return inf.Type
	}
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

// takenSlice returns the slice in a `&xs[a..b]`.
func takenSlice(e ast.Expr) *ast.SliceExpr {
	if u, ok := e.(*ast.UnaryExpr); ok && u.Op == token.Amp {
		sl, _ := unwrapExprWrappers(u.Operand).(*ast.SliceExpr)
		return sl
	}
	return nil
}

func (fc *funcChecker) checkTakenSlice(u *ast.UnaryExpr, sl *ast.SliceExpr) types.Type {
	t := fc.a.followed(fc.probe(sl.Base))
	if t == types.TypeInvalid {
		return fc.checkExpr(sl.Base, true)
	}
	if !hasSliceRef(t) {
		if types.CollView(t) == types.TypeString {
			fc.a.Rep.ErrorWithHint(u.Span, "cannot take a reference to part of a string, which can't be changed in place", "`s[a..b]` without `&` reads it")
		} else {
			fc.a.Rep.Errorf(sl.Span, "cannot slice value of type %s", t.String())
		}
		return types.TypeInvalid
	}
	lo, hi := sl.Low, sl.High
	for _, e := range []ast.Expr{lo, hi} {
		if e != nil && !fc.probe(e).Equals(types.TypeInt) {
			fc.checkSliceExpr(sl) // reports it, unless `e` adapts to an `int`
			break
		}
	}
	if lo == nil {
		lo = &ast.IntLit{Raw: "0", Span: sl.Span}
	}
	if hi == nil {
		hi = &ast.NoneLit{Span: sl.Span}
	}
	call := &ast.CallExpr{Callee: &ast.MemberExpr{Base: sl.Base, Member: sliceRefMethod, BaseMark: token.Amp, Span: u.Span},
		Args: []ast.Expr{lo, hi, &ast.BoolLit{Val: sl.Inclusive, Span: sl.Span}}, Span: u.Span}
	fc.a.infoFor(call).RefSlice = true
	fc.a.infoFor(u).RefCall = call
	return fc.checkExpr(call, true)
}

// hasSliceRef reports whether t has the method `_slice_ref`.
func hasSliceRef(t types.Type) bool {
	if _, ok := types.SliceRefElem(t); ok {
		return true
	}
	switch v := types.CollView(t).(type) {
	case *types.Vector, *types.StackArray:
		return true
	case *types.Struct:
		return v.Lang == "list" || v.Lang == "array"
	}
	return false
}

// probe returns the type of e without any effects.
func (fc *funcChecker) probe(e ast.Expr) types.Type {
	moves := fc.cloneMoves()
	fc.probing++
	t := fc.checkExpr(e, true)
	fc.probing--
	fc.moves = moves
	return t
}

// refToMaybeNone reports a `&place` whose place may be `none`.
func (fc *funcChecker) refToMaybeNone(u *ast.UnaryExpr) bool {
	if _, ok := fc.probe(u.Operand).(*types.Optional); !ok {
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

// isRefTo reports whether call stands for a `&place` that isn't a `&xs[a..b]`.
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

// eachLend calls f with what the `&place` that ref stands for borrowed. ref may be nil.
func (fc *funcChecker) eachLend(ref *ast.CallExpr, f func(*lendState)) {
	if ref == nil {
		return
	}
	for _, ls := range fc.lent {
		for i := range ls {
			if ls[i].ref == ref {
				f(&ls[i])
			}
		}
	}
}

// takenPart is takenRef for a `&xs[a..b]`.
func (a *Analyzer) takenPart(e ast.Expr) *ast.CallExpr {
	if takenSlice(e) == nil {
		return nil
	}
	return a.takenRef(e)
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

// wantsRef reports whether u, which is a `&place`, is a value for a parameter of type t: one that takes a
// pointer, or a `SliceRef` for a `&xs[a..b]`.
func (fc *funcChecker) wantsRef(t types.Type, u *ast.UnaryExpr) bool {
	if o, ok := t.(*types.Optional); ok {
		t = o.Elem
	}
	if _, ok := types.SliceRefElem(t); ok {
		return takenSlice(u) != nil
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

// mayKeep reports whether what is called by call could keep a reference that it gets as its argument arg,
// where -1 is the receiver: in its result, behind the reference, or in something else it gets. If not, then `&place` as the argument
// borrows the place for the call only, like it does for a `&T` parameter.
func (a *Analyzer) mayKeep(call *ast.CallExpr, arg int) bool {
	inf := a.infoFor(call)
	if inf.CallKind != CallDirectFunc || inf.TargetFunc == nil || inf.TargetFunc.Sig == nil || inf.Loan || typeMayHoldArenaRef(inf.OwnType()) {
		return true
	}
	params := inf.TargetFunc.Sig.Params
	if inf.MethodRecv != nil {
		arg++
	}
	for i, p := range params {
		if p.Type == nil || a.leadsToBorrowSlot(p.Type, map[types.Type]bool{}) || holdsCellOfBorrowing(p.Type) ||
			i != arg && p.Mode == types.ModeMut && typeMayHoldArenaRef(p.Type) {
			return true
		}
	}
	return false
}

// takenArgs returns the calls that the arguments of call stand for that are a `&place`, by the index of the
// argument, where -1 is the receiver.
func (a *Analyzer) takenArgs(call *ast.CallExpr) map[int]*ast.CallExpr {
	var out map[int]*ast.CallExpr
	add := func(i int, e ast.Expr) {
		if c := a.takenRef(e); c != nil {
			if out == nil {
				out = map[int]*ast.CallExpr{}
			}
			out[i] = c
		}
	}
	if recv := a.infoFor(call).MethodRecv; recv != nil {
		add(-1, unwrapExprWrappers(recv))
	}
	for i, e := range call.Args {
		add(i, e)
	}
	return out
}

// endBriefLends ends what the arguments of call borrowed that it can't have kept.
func (fc *funcChecker) endBriefLends(call *ast.CallExpr) {
	for i, c := range fc.a.takenArgs(call) {
		if !fc.a.mayKeep(call, i) {
			fc.endLends(c)
		}
	}
}

// endLends ends what the `&place` that ref stands for borrowed. ref may be nil.
func (fc *funcChecker) endLends(ref *ast.CallExpr) {
	if ref == nil {
		return
	}
	for sym, ls := range fc.lent {
		if left := slices.DeleteFunc(slices.Clone(ls), func(l lendState) bool { return l.ref == ref }); len(left) < len(ls) {
			fc.lent[sym] = left
		}
	}
}
