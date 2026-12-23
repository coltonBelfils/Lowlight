package sema

import (
	"slices"

	"lowlight/internal/ast"
	"lowlight/internal/token"
	"lowlight/internal/types"
)

// When a borrow ends early (§7.6).
//
// What a `scoped` result is borrowed from stays borrowed until the block ends, because the result can be
// stored anywhere in it. Often it clearly isn't:
//
//	pool.must_ref(h).depth = 1                  // done after the statement
//	if(pool.ref(h) as n): n.name = "b"          // done after the `if`, unless something in it keeps `n`
//
// endResult then ends the borrow, and notes that in BodyMaps.LendEnds for the by-field rule and the links.

// leaving is a value of tether depth ad that something in the block at `depth` got.
type leaving struct {
	depth, ad int
	refs      bool // the links follow it
}

func (fc *funcChecker) noteLeaving(depth, ad int, vals ...ast.Expr) {
	if ad > 0 {
		refs := !slices.ContainsFunc(vals, func(v ast.Expr) bool { return !fc.a.onlyRefs(fc.a.infoFor(v).OwnType()) })
		fc.leavings = append(fc.leavings, leaving{depth, ad, refs && len(vals) > 0})
	}
}

// endNamed ends what the calls in e borrowed after the statement `at`, in which names stood for what e gives
// or a part of it. since is the length of fc.leavings before that. It does nothing if one of those may have
// been kept outside the statement in a way that needs the borrow.
func (fc *funcChecker) endNamed(at, e ast.Expr, since int) {
	d := fc.curDepth()
	if !slices.ContainsFunc(fc.leavings[since:], func(l leaving) bool { return l.depth <= d && (l.ad >= d || !l.refs) }) {
		fc.endResult(at, e)
	}
}

// endResult ends what the calls that made the value e borrowed for it: with `at` that value is used up.
func (fc *funcChecker) endResult(at, e ast.Expr) {
	bm := fc.a.curBM
	for _, c := range fc.resultCalls(e, nil) {
		fc.endLends(c)
		if _, ended := bm.LendEnd[c]; !ended && (len(fc.callSources(c)) > 0 || isRefTo(c)) {
			bm.LendEnd[c] = at
			bm.LendEnds[at] = append(bm.LendEnds[at], c)
		}
	}
}

// forgetEnd forgets where what call borrows ends, because it is being checked again.
func (bm *BodyMaps) forgetEnd(call *ast.CallExpr) {
	if at, ok := bm.LendEnd[call]; ok {
		delete(bm.LendEnd, call)
		bm.LendEnds[at] = slices.DeleteFunc(bm.LendEnds[at], func(c *ast.CallExpr) bool { return c == call })
	}
}

// resultCalls adds to out the calls that the value of e, or the place e, comes from, if nothing else can have
// kept what they returned.
func (fc *funcChecker) resultCalls(e ast.Expr, out []*ast.CallExpr) []*ast.CallExpr {
	for e != nil {
		e = unwrapExprWrappers(e)
		inf := fc.a.infoFor(e)
		switch v := e.(type) {
		case *ast.UnaryExpr:
			if inf.RefCall != nil {
				e = inf.RefCall
				continue
			}
			e = v.Operand
		case *ast.MemberExpr:
			if inf.Sym != nil || inf.EnumVariant != nil || IsVariantShorthand(v) {
				return out
			}
			if inf.SiblingCall != nil {
				out = append(out, inf.SiblingCall)
			}
			e = fc.a.resolvedMemberBase(v)
		case *ast.IndexExpr:
			if inf.IndexCall != nil {
				e = inf.IndexCall
				continue
			}
			e = v.Base
		case *ast.SliceExpr:
			e = v.Base
		case *ast.BinaryExpr:
			if v.Op != token.QuestQuest {
				return out
			}
			out = fc.resultCalls(v.Right, out)
			e = v.Left
		case *ast.CallExpr:
			if inf.SiblingCall != nil {
				out = append(out, inf.SiblingCall)
			}
			if !isProjectionBuiltin(inf.BuiltinName) {
				out = append(out, v)
			}
			fc.eachArg(v, func(i int, arg ast.Expr) {
				if !fc.a.mayStore(v, i, arg) {
					out = fc.resultCalls(arg, out)
				}
			})
			return out
		default:
			return out
		}
	}
	return out
}

// eachArg calls f with the receiver of call, as number -1, and its arguments.
func (fc *funcChecker) eachArg(call *ast.CallExpr, f func(int, ast.Expr)) {
	if recv := fc.a.infoFor(call).MethodRecv; recv != nil {
		f(-1, recv)
	}
	for i, arg := range call.Args {
		f(i, arg)
	}
}

// endArgs ends what the arguments of call borrowed that it can't have kept.
func (fc *funcChecker) endArgs(call *ast.CallExpr) {
	inf := fc.a.infoFor(call)
	if inf.PlaceCall || isProjectionBuiltin(inf.BuiltinName) {
		return
	}
	if inf.Loan || typeMayHoldArenaRef(inf.OwnType()) {
		return // what uses the result ends them
	}
	fc.eachArg(call, func(i int, arg ast.Expr) {
		if !fc.a.mayStore(call, i, arg) {
			fc.endResult(call, arg)
		}
	})
}

// mayStore reports whether what is called by call could store its argument e, number i, or something made from
// it, anywhere but in its result.
func (a *Analyzer) mayStore(call *ast.CallExpr, i int, e ast.Expr) bool {
	e = stripOwn(e)
	inf := a.infoFor(call)
	if inf.MethodRecv != nil {
		i++
	}
	if a.takenRef(e) != nil {
		return a.mayStoreRef(call, i)
	}
	var params []types.FuncParam
	switch {
	case i == 0 && inf.MethodRecv != nil && inf.BuiltinName != "":
		return false // built-in methods only store their arguments in it
	case inf.CallKind == CallDirectFunc && inf.TargetFunc != nil && inf.TargetFunc.Sig != nil:
		params = inf.TargetFunc.Sig.Params
	case inf.CallKind == CallInterfaceMethod && inf.InterfaceMeth != nil:
		params = append([]types.FuncParam{{Mode: inf.MethodRecvMode, Type: a.infoFor(inf.MethodRecv).Type}}, inf.InterfaceMeth.Params...)
	}
	if u, ok := e.(*ast.UnaryExpr); ok && u.Op == token.Amp {
		e = u.Operand
	}
	if i < len(params) {
		p := params[i]
		if p.KeptBy != 0 {
			return true
		}
		if base, _ := a.refBase(e); base != nil && a.pointerType(p.Type) == nil {
			return false // it gets what the reference refers to, not the reference
		}
	}
	return typeMayHoldArenaRef(a.infoFor(e).OwnType()) && a.mayStoreRef(call, i)
}
