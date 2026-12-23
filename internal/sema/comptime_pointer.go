package sema

import (
	"lowlight/internal/ast"
	"lowlight/internal/diag"
	"lowlight/internal/types"
)

// References in compile-time evaluation: a value of a pointer type (pointer.go) used for what it points at.

// followed returns the place that e, a pointer used so, leads to.
func (s *ctState) followed(e ast.Expr, use *PointerUse) (ctPlace, ctSignal) {
	val, sig := s.readOwn(e)
	if sig.kind != sigNone {
		return ctPlace{}, sig
	}
	return s.followSteps(val, use.Steps, e.GetSpan())
}

// followedOpt is followed for a pointer that may be `none`: the place holds `none`, or what it leads to.
func (s *ctState) followedOpt(e ast.Expr, use *PointerUse) (ctPlace, ctSignal) {
	val, sig := s.readOwn(e)
	if sig.kind != sigNone {
		return ctPlace{}, sig
	}
	if val == nil || val.kind != ctOpt || !val.hasOpt {
		return ctPlace{
			get: func() (*ctVal, ctSignal) { return val, okSig() },
			set: func(*ctVal) ctSignal { return abortSig(e.GetSpan(), "cannot change `none` at compile time") },
		}, okSig()
	}
	at, sig := s.followSteps(val.optElem, use.Steps, e.GetSpan())
	if sig.kind != sigNone {
		return ctPlace{}, sig
	}
	pl := at
	pl.get = func() (*ctVal, ctSignal) {
		in, sig := at.get()
		if sig.kind != sigNone {
			return nil, sig
		}
		return newCtSome(types.NewOptional(use.Elem()), in), okSig()
	}
	pl.set = func(nv *ctVal) ctSignal {
		if nv != nil && nv.kind == ctOpt {
			nv = nv.optElem
		}
		return at.set(nv)
	}
	return pl, okSig()
}

// evalOwn returns the pointer that e is, rather than what it points at.
func (s *ctState) evalOwn(e ast.Expr) (*ctVal, ctSignal) {
	s.own = e
	return s.evalExpr(e)
}

// readOwn is evalOwn for a pointer that is only followed.
func (s *ctState) readOwn(e ast.Expr) (*ctVal, ctSignal) {
	val, sig := s.evalOwn(e)
	if sig.kind == sigNone && s.fresh(e, true) {
		s.hold(val, e.GetSpan())
	}
	return val, sig
}

func (s *ctState) followSteps(val *ctVal, steps []*PointerType, span diag.Span) (pl ctPlace, sig ctSignal) {
	for i, p := range steps {
		if i > 0 {
			if val, sig = pl.get(); sig.kind != sigNone {
				return ctPlace{}, sig
			}
		}
		at, sig := s.targetOf(val, p, span)
		if sig.kind != sigNone {
			return ctPlace{}, sig
		}
		if pl, sig = s.ptrDerefPlace(at.ptrVal, span); sig.kind != sigNone {
			return ctPlace{}, sig
		}
	}
	return pl, okSig()
}

// targetOf returns the address that p's `target` method returns for val.
func (s *ctState) targetOf(val *ctVal, p *PointerType, span diag.Span) (*ctVal, ctSignal) {
	var at *ctVal
	if p.Field != "" && val != nil && val.kind == ctStruct && val.st != nil {
		at = val.st.fields[p.Field]
	} else {
		var sig ctSignal
		if at, sig = s.callFuncInstance(p.Target, []ctArg{{val: val}}, span); sig.kind != sigNone {
			return nil, sig
		}
	}
	if at == nil || at.kind != ctPointer {
		return nil, abortSig(span, "%s has no address at compile time", p.Type)
	}
	return at, okSig()
}

// evalPointer returns the value of e, a pointer used for what it points at.
func (s *ctState) evalPointer(e ast.Expr, use *PointerUse) (*ctVal, ctSignal) {
	switch {
	case use.Raw:
		val, sig := s.readOwn(e)
		if sig.kind != sigNone {
			return nil, sig
		}
		return s.targetOf(val, use.Steps[0], e.GetSpan())
	case use.Opt:
		val, sig := s.readOwn(e)
		if sig.kind != sigNone || val == nil || val.kind != ctOpt || !val.hasOpt {
			return val, sig
		}
		pl, sig := s.followSteps(val.optElem, use.Steps, e.GetSpan())
		if sig.kind != sigNone {
			return nil, sig
		}
		in, sig := pl.get()
		if sig.kind != sigNone {
			return nil, sig
		}
		return newCtSome(types.NewOptional(use.Elem()), in), okSig()
	}
	pl, sig := s.followed(e, use)
	if sig.kind != sigNone {
		return nil, sig
	}
	return pl.get()
}
