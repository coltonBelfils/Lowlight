package sema

import (
	"lowlight/internal/ast"
	"lowlight/internal/token"
	"lowlight/internal/types"
)

// The place an expression stands for (links.go).

// follow returns the values that the references in p refer to, for a reference of type t.
func (w *linkWalk) follow(vals links, elem types.Type) linkPlace {
	key := w.typ(elem)
	in := links{}
	for v := range vals {
		if v.kind != linkCode && !v.dropped && (v.typ == key || v.typ == linkUnknown) {
			in[v] = true
		}
	}
	return linkPlace{in: in}
}

// steps returns what the pointers in e lead to, where p is the place of e itself.
func (w *linkWalk) steps(e ast.Expr, p linkPlace, steps []*PointerType) linkPlace {
	for i, s := range steps {
		switch {
		case ownsPointee(s.Type):
			// It lives in p, or is shared with others that keep it for at least as long.
			p.shared = joinKeys(p.shared, map[linkType]bool{w.typ(s.Elem): true})
		case i > 0:
			p = w.follow(w.load(p), s.Elem)
		default:
			p = w.follow(w.valuesAt(e, p), s.Elem)
		}
	}
	return p
}

// ownsPointee reports whether what t, a pointer type, points at lives for as long as the pointer does because
// of what the type does, as for a reference-counted one. A `scoped` type refers to something that others own.
func ownsPointee(t types.Type) bool {
	switch v := types.UnwrapDistinct(t).(type) {
	case *types.Struct:
		return !v.Borrowing
	case *types.Enum:
		return !v.Borrowing
	}
	return false
}

// place returns where the value of e is, which is nowhere for a new value.
func (w *linkWalk) place(e ast.Expr) linkPlace {
	inf := w.info(e)
	p := w.ownPlace(e)
	if inf.through() && !inf.Pointer.Raw {
		return w.steps(e, p, inf.Pointer.Steps)
	}
	return p
}

// valuesAt returns what e itself holds, whose place is p.
func (w *linkWalk) valuesAt(e ast.Expr, p linkPlace) links {
	if !p.empty() {
		return w.fit(w.load(p), w.info(e).OwnType())
	}
	return w.fit(w.again(e), w.info(e).OwnType())
}

// again returns the value of e, which has been walked already.
func (w *linkWalk) again(e ast.Expr) links {
	errs, report := w.errs, w.report
	w.report = false
	vals := w.own(e)
	w.errs, w.report = errs, report
	return vals
}

// base is place for an expression whose value is used through `.`, `[]`, a loop or a match.
func (w *linkWalk) base(e ast.Expr) linkPlace {
	inf := w.info(e)
	if ue := unwrapOnce(e); ue != e {
		return w.base(ue)
	}
	if inf.Pointer != nil && inf.Pointer.Opt {
		return w.steps(e, w.ownPlace(e), inf.Pointer.Steps)
	}
	return w.place(e)
}

func (w *linkWalk) ownPlace(e ast.Expr) linkPlace {
	inf := w.info(e)
	switch v := e.(type) {
	case *ast.IdentExpr:
		if s := inf.Sym; s != nil && s.FuncInst == nil && s.GenFunc == nil && s.ExternFn == nil {
			if s.IsTopLevel {
				return linkPlace{top: true}
			}
			return linkPlace{vars: map[*Symbol]bool{s: true}}
		}
	case *ast.UnsafeExpr:
		return w.place(v.Expr)
	case *ast.ComptimeExpr:
		return w.place(v.Expr)
	case *ast.UnaryExpr:
		if inf.RefCall != nil {
			return w.place(inf.RefCall)
		}
		switch v.Op {
		case token.Amp, token.KwOwn:
			return w.place(v.Operand)
		case token.Star:
			op := unwrapExprWrappers(v.Operand)
			oi := w.info(op)
			if oi.Pointer != nil {
				return w.steps(op, w.ownPlace(op), oi.Pointer.Steps)
			}
			return w.place(v.Operand) // a raw pointer: up to the unsafe code
		}
	case *ast.MemberExpr:
		if inf.EnumVariant != nil || inf.EnumType != nil || inf.Sym != nil && inf.Sym.IsTopLevel {
			return linkPlace{top: inf.Sym != nil && inf.Sym.FuncInst == nil}
		}
		return w.member(v)
	case *ast.IndexExpr:
		switch {
		case inf.changesPlace():
			return w.place(inf.IndexCall).with(w.base(v.Base))
		case inf.IndexPlace:
			return w.place(inf.IndexCall)
		case inf.IndexCall == nil:
			return w.base(v.Base)
		}
	case *ast.SliceExpr:
		return w.base(v.Base)
	case *ast.CallExpr:
		if inf.Loan {
			var p linkPlace
			for _, s := range w.a.callSources(v, inf, func() types.Type { return w.info(w.a.resolvedCallee(v)).OwnType() }) {
				p = p.with(w.base(s.arg))
			}
			return p
		}
		if inf.MethodRecv != nil && (isProjectionBuiltin(inf.BuiltinName) || isRawPtr(inf.Type)) {
			return w.member(v)
		}
	}
	return linkPlace{}
}
