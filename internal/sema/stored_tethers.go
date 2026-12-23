package sema

import (
	"fmt"
	"slices"

	"lowlight/internal/ast"
	"lowlight/internal/types"
)

// Storing borrowing values (§7.6).
//
// A borrowed value may be stored only where it is destroyed no later than what it is scoped to. The
// place it is stored in then carries the tether, so moving the container out is caught too.

// storeRoot returns the variable that really holds the place e: a `&` binding (`for(&x in xs)`,
// `if(&x?)`, `when a(&p)`, `lock(&v in m)`) stands for the variable it points into.
func (fc *funcChecker) storeRoot(e ast.Expr) *Symbol { return fc.rootSymbolOfExpr(e).origin() }

func (s *Symbol) origin() *Symbol {
	for s != nil && s.Origin != nil {
		s = s.Origin
	}
	return s
}

// keepLent keeps parameters lent when vals, of tether depth ad, leave their block for one of the given
// depth. What a function makes from a parameter it can return may leave every block in it, while a lend ends
// with its own block:
//
//	let v = { self.view() }
//	self.clear()               // `v` would dangle
//
// It isn't known which of the lends vals come from, so all of them last longer. The links follow references.
func (fc *funcChecker) keepLent(depth, ad int, vals ...ast.Expr) {
	fc.noteLeaving(depth, ad, vals...)
	if ad == 0 || fc.probing > 0 || !slices.ContainsFunc(vals, func(v ast.Expr) bool { return !fc.a.onlyRefs(fc.a.infoFor(v).OwnType()) }) {
		return
	}
	for sym, ls := range fc.lent {
		if !sym.origin().isParam() || fc.madeDepth(sym.origin()) > ad {
			continue
		}
		longer := append([]lendState(nil), ls...)
		for i, l := range ls {
			if l.depth > depth && l.binding == "" && !l.task && !l.keeps {
				longer[i].depth = depth
			}
		}
		fc.lent[sym] = longer
	}
}

// depthLeaving returns the tether depth of e, the body of a block or branch. If used, its value goes on to a
// block of the given depth.
func (fc *funcChecker) depthLeaving(e ast.Expr, depth int, used bool) int {
	ad := fc.arenaDepthOfExpr(e)
	if used {
		fc.keepLent(depth, ad, e)
	}
	return ad
}

// noteStored records that a value with tether depth ad now lives somewhere under sym.
func (fc *funcChecker) noteStored(sym *Symbol, ad int, vals ...ast.Expr) {
	if o := sym.origin(); o != nil {
		fc.keepLent(max(o.ScopeDepth, 1), ad, vals...)
	} else {
		fc.noteLeaving(0, ad, vals...)
	}
	outer := 0
	for lf := fc.frameAt(ad); lf != nil; lf = fc.frameAt(ad) {
		outer = 0
		for _, v := range vals {
			outer = max(outer, fc.depthBelow(v, lf.paramDepth))
		}
		if sym == nil || sym.DeclFuncDepth >= lf.funcDepth {
			break
		}
		ad, outer = outer, 0 // a closure's parameters mean nothing outside it; see escape
	}
	for ; sym != nil; sym = sym.Origin {
		if sym.ScopeDepth == 0 || sym.IsTopLevel || !typeMayHoldArenaRef(sym.Type) {
			continue
		}
		next := max(ad, sym.ArenaDepth)
		below := 0
		if fc.frameAt(next) != nil {
			below = max(outer, sym.OuterDepth, min(ad, sym.ArenaDepth))
			if below == next {
				below = max(outer, sym.OuterDepth)
			}
		}
		if next > sym.ArenaDepth || below > sym.OuterDepth {
			if next > sym.ArenaDepth && len(vals) > 0 {
				sym.TiedBy = vals[len(vals)-1]
			}
			sym.ArenaDepth, sym.OuterDepth = next, below
			fc.raised = append(fc.raised, sym)
		}
	}
}

// setOrigins makes the innermost block's `&` bindings stand for root.
func (fc *funcChecker) setOrigins(root *Symbol) {
	for _, sym := range fc.scopes[len(fc.scopes)-1].vars {
		if sym.BindKind == BindMutBorrow && sym.Origin == nil && sym != root {
			sym.Origin = root
		}
	}
}

// storesInOwnMemory reports whether the place e lies inside its variable's own value, rather than
// behind a `Ref[T]`, whose target something else owns.
func (fc *funcChecker) storesInOwnMemory(e ast.Expr) bool {
	for {
		switch v := e.(type) {
		case *ast.UnaryExpr:
			if fc.a.takenRef(v) != nil {
				return false
			}
			e = v.Operand
			continue
		case *ast.UnsafeExpr:
			e = v.Expr
			continue
		case *ast.MemberExpr:
			e = fc.a.resolvedMemberBase(v)
		case *ast.IndexExpr:
			if fc.a.infoFor(v).IndexPlace {
				return false // `must_ref` may lead anywhere
			}
			e = v.Base
		case *ast.IdentExpr:
			sym := fc.lookupVar(v.Name)
			return sym != nil && sym.Origin == nil
		default:
			return false
		}
		if fc.a.infoFor(e).through() {
			return false
		}
	}
}

// keepsArgsOutOfElems reports whether a method of recv can store its arguments only in recv itself.
// A built-in collection's code knows nothing about its elements, so it can't store anything behind
// them, and most types hold nothing that something could be stored behind.
func (fc *funcChecker) keepsArgsOutOfElems(recv ast.Expr) bool {
	ty := fc.a.infoFor(recv).Type
	if ty == nil {
		return false
	}
	switch types.CollView(ty).(type) {
	case *types.Vector, *types.Set, *types.Map:
		return fc.storesInOwnMemory(recv)
	}
	return !fc.a.storesBehind(ty) && fc.storesInOwnMemory(recv)
}

// storesBehind reports whether a value of type t may lead to memory that something else owns, which a borrow
// can be stored in. Closures don't count: what they keep is checked where they are called.
func (a *Analyzer) storesBehind(t types.Type) bool {
	return anyOuterPart(t, func(t types.Type) bool {
		if p := a.pointerType(t); p != nil && typeMayHoldArenaRef(p.Elem) {
			return true
		}
		switch v := t.(type) {
		case *types.Interface:
			return true
		case *types.Struct:
			return v.Borrowing && holdsCellOfBorrowing(v)
		case *types.Enum:
			return v.Borrowing && holdsCellOfBorrowing(v)
		}
		return false
	})
}

// holdsCellOfBorrowing reports whether a borrowing value can be stored behind a read-only t: t
// contains a `raw.Cell` whose value may borrow, directly or behind a raw pointer, or may be of any type,
// as in an arena.
func holdsCellOfBorrowing(t types.Type) bool {
	return anyOuterPart(t, func(t types.Type) bool {
		st, ok := t.(*types.Struct)
		return ok && st.Lang == "raw_cell" && len(st.TypeArgs) == 1 && (typeMayHoldArenaRef(st.TypeArgs[0]) || destroysAny(st.TypeArgs[0]))
	})
}

// returnsBorrowing reports whether t is a closure type whose result may borrow: the function that
// takes one can store the result after the closure is gone.
func returnsBorrowing(t types.Type) bool {
	f, ok := t.(*types.Func)
	return ok && f.Ret != nil && typeMayHoldArenaRef(f.Ret)
}

// fitsBehind reports whether a value of type val can be, or lead to, a borrow that a place behind a
// dest can hold: both have to do with the same borrowing type, unless dest leads to a closure or an
// interface value, which can hold anything.
func fitsBehind(val, dest types.Type) bool {
	kinds := func(t types.Type) map[string]bool {
		out := map[string]bool{}
		anyPart(t, map[types.Type]bool{}, func(t types.Type) bool {
			switch v := t.(type) {
			case *types.Interface, *types.TypeParamVar:
				out["any"] = true
			case *types.Func:
				if v.Closure {
					out["any"] = true
				}
			case *types.Struct:
				if v.Borrowing {
					out[typeKey(t)] = true
				}
			case *types.Enum:
				if v.Borrowing {
					out[typeKey(t)] = true
				}
			}
			return false
		})
		return out
	}
	into := kinds(dest)
	if into["any"] || val == nil {
		return true
	}
	for k := range kinds(val) {
		if into[k] {
			return true
		}
	}
	return false
}

// sharesBorrowSlot reports whether t is or holds a handle, such as a channel's `Sender`, to a place
// that other handles share and that can hold a borrow: a raw pointer to something that holds a
// `raw.Cell`, or a pointer type that isn't `scoped`. Another handle may outlive any block, so no
// borrow can be stored there.
func (a *Analyzer) sharesBorrowSlot(t types.Type) bool {
	return anyPart(t, map[types.Type]bool{}, func(t types.Type) bool {
		if p := a.pointerType(t); p != nil {
			// The links follow a `scoped` one, such as `Ref[T]`.
			return !typeMayHoldArenaRef(t) && typeMayHoldArenaRef(p.Elem)
		}
		st, ok := types.CollView(t).(*types.Struct)
		if !ok || st.Lang == "raw_cell" {
			return false
		}
		for _, f := range st.Fields {
			if p, isPtr := f.Type.(*types.Ptr); isPtr && holdsCellOfBorrowing(p.Elem) {
				return true
			}
		}
		return false
	})
}

// sharesDropSlot reports whether t is or holds a handle to a place that other handles share, where values can
// be stored that t doesn't show, as in an arena.
func (a *Analyzer) sharesDropSlot(t types.Type) bool {
	return a.sharesBorrowSlot(t) || anyPart(t, map[types.Type]bool{}, func(t types.Type) bool {
		p := a.pointerType(t)
		return p != nil && !typeMayHoldArenaRef(t) && holdsCellOfBorrowing(p.Elem)
	})
}

func (fc *funcChecker) reportSharedStore(arg ast.Expr, handle types.Type) {
	fc.a.Rep.ErrorWithHint(arg.GetSpan(),
		fmt.Sprintf("%s can't carry a value that holds a borrow: another thread or handle may keep the value after the borrow ends", handle.String()),
		"send owned data (such as a `.copy()`), or capture the borrowed value in a scoped task's closure instead")
}
