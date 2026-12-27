package sema

import (
	"fmt"
	"slices"
	"strings"

	"lowlight/internal/ast"
	"lowlight/internal/diag"
	"lowlight/internal/types"
)

// Hints for the by-field rule (field_rule.go) when something changes while a `scoped` result or a `&place`
// borrows it. To make the change later is no help if the function didn't have to borrow at all, or if the
// change goes through the borrowed reference itself.

// lentHint returns a hint for c, a conflict in f with what the call c.lender lent, or "" if nothing says more
// than the usual one. at is the place that the reference is to, if a function took that.
func (a *Analyzer) lentHint(f *fieldFacts, c conflict) (hint string, at diag.Span) {
	if c.lender == nil {
		return "", at
	}
	prev := a.curBM
	a.curBM = f.bm
	defer func() { a.curBM = prev }()
	through := a.changedThrough(f.bm, c)
	if isRefTo(c.lender) {
		if through {
			hint = "make the change on the place itself, not through a reference to it"
		}
		return hint, at
	}
	inf := a.infoFor(c.lender)
	name := a.callName(c.lender, inf)
	inStd := false
	if fi := inf.TargetFunc; inf.CallKind == CallDirectFunc && fi != nil {
		inStd = a.inStd(fi.DeclSpan.Start.File)
		var made bool
		if at, made = a.takesRef(fi); !made && !inStd {
			return fmt.Sprintf("leave `%s` out of the result type of `%s`: it makes no new reference, so it doesn't need to borrow anything", scopedWord(fi), name), at
		}
	}
	switch {
	case !through:
		return "", diag.Span{}
	case inStd:
		at = diag.Span{}
		if inf.MethodRecv != nil && slices.Contains(a.methodNames(a.behindRef(inf.MethodRecv)), "update") {
			return fmt.Sprintf("make the change in a closure given to `.update()`, not through the reference that `%s` returned", name), at
		}
	}
	return fmt.Sprintf("make the change on the place itself, not through the reference that `%s` returned", name), at
}

// changedThrough reports whether the change in c is made through the reference that c.lender returned, or one
// that was read through it.
func (a *Analyzer) changedThrough(bm *BodyMaps, c conflict) bool {
	seen := map[*Symbol]bool{}
	var lent func(e ast.Expr) bool
	lent = func(e ast.Expr) bool {
		return slices.ContainsFunc(bm.results(e), func(r ast.Expr) bool {
			r = a.stripArg(r)
			switch v := r.(type) {
			case *ast.IdentExpr:
				sym := a.infoFor(v).Sym
				if sym == nil || seen[sym] || a.getsOther(bm, sym) {
					return false
				}
				seen[sym] = true
				return lent(sym.TiedBy)
			case *ast.MemberExpr:
				return lent(a.resolvedMemberBase(v))
			case *ast.IndexExpr:
				return lent(v.Base)
			}
			return r == ast.Expr(c.lender)
		})
	}
	if c.inside == nil {
		return c.change.ref != nil && lent(c.change.ref)
	}
	// The called function makes the change through some reference. If it got only this one, that is it.
	var refs []ast.Expr
	for _, e := range append([]ast.Expr{a.infoFor(c.inside).MethodRecv}, c.inside.Args...) {
		if e != nil && typeMayHoldArenaRef(a.infoFor(a.stripArg(e)).OwnType()) {
			refs = append(refs, e)
		}
	}
	return len(refs) == 1 && lent(refs[0])
}

// takesRef reports whether fi returns a reference that it took itself, with a `&place` or a function that
// lends, which only a `scoped` result may be. at is the first `&place` that is a result as it is. If fi
// can't be followed, it reports true.
func (a *Analyzer) takesRef(fi *FuncInstance) (at diag.Span, taken bool) {
	if f := a.facts.of[fi]; f == nil || f.unsafe || !fi.hasBody() {
		return at, true
	}
	prev := a.curBM
	a.curBM = fi.BodyMaps
	defer func() { a.curBM = prev }()
	seen := map[*Symbol]bool{}
	// whole says that e is the result, and not only something it is read from or made with.
	var follow func(e ast.Expr, whole bool)
	follow = func(e ast.Expr, whole bool) {
		for _, r := range fi.BodyMaps.results(e) {
			if c := a.takenRef(r); c != nil {
				r = c
			}
			switch v := r.(type) {
			case *ast.IdentExpr:
				if sym := a.infoFor(v).Sym; sym != nil && !seen[sym] {
					seen[sym] = true
					taken = taken || !sym.isParam() && a.getsOther(fi.BodyMaps, sym)
					follow(sym.TiedBy, whole)
				}
				continue
			case *ast.CallExpr:
				inf := a.infoFor(v)
				typeOf := func() types.Type { return a.infoFor(a.resolvedCallee(v)).OwnType() }
				if inf.SiblingCall != nil || len(a.callSources(v, inf, typeOf)) > 0 {
					taken = true
					if whole && isRefTo(v) && (at.Start.File == "" || v.Span.Start.Offset < at.Start.Offset) {
						at = v.Span
					}
					continue
				}
			case *ast.ForExpr, *ast.WhileExpr, *ast.LockExpr, *ast.FuncLit:
				taken = true
			}
			for _, p := range a.borrowParts(r) {
				follow(p, false)
			}
		}
	}
	follow(fi.Body, true)
	for u, inf := range fi.BodyMaps.UnwindInfos {
		if inf.TargetID == fi.FuncTargetID {
			follow(u.Value, true)
		}
	}
	return at, taken
}

// getsOther reports whether the variable sym, in the function of bm, may hold another reference than the one
// that it is declared with. To change what a reference points at doesn't count.
func (a *Analyzer) getsOther(bm *BodyMaps, sym *Symbol) bool {
	t := sym.Type
	if o, ok := t.(*types.Optional); ok {
		t = o.Elem
	}
	if _, isRef := a.pointee(t); !isRef {
		return a.isReassigned(sym)
	}
	return slices.ContainsFunc(bm.Changes, func(u varUse) bool {
		through := len(u.path) > 0 || u.action == "mutate" || strings.HasPrefix(u.action, "call `&self` method")
		return u.sym == sym && !u.moves() && !through
	})
}

// scopedWord returns what the result type of fi says about what it borrows from.
func scopedWord(fi *FuncInstance) string {
	var names []string
	for i, name := range fi.ParamNames {
		if fi.Sig.From.Has(i) {
			names = append(names, name)
		}
	}
	if len(names) == 1 && names[0] == "self" {
		return "scoped"
	}
	return fmt.Sprintf("scoped(%s)", strings.Join(names, ", "))
}

// behindRef returns the type of e, or of what it points at if it is a reference.
func (a *Analyzer) behindRef(e ast.Expr) types.Type {
	t := a.infoFor(e).Type
	if el, ok := a.pointee(t); ok {
		return el
	}
	return t
}
