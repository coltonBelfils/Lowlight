package sema

import (
	"lowlight/internal/ast"
	"lowlight/internal/diag"
	"lowlight/internal/token"
)

// Temporaries in compile-time evaluation: a value that a statement makes and only reads lives until the
// end of the statement, as at run time (stmtTemps in the ir package).

type ctTemp struct {
	val  *ctVal
	span diag.Span
}

// read evaluates e for something that only reads its value.
func (s *ctState) read(e ast.Expr) (*ctVal, ctSignal) {
	val, sig := s.evalExpr(e)
	if sig.kind == sigNone && s.fresh(e, false) {
		s.hold(val, e.GetSpan())
	}
	return val, sig
}

// hold keeps val, which nothing owns, until the end of the statement.
func (s *ctState) hold(val *ctVal, span diag.Span) {
	if val != nil && val.ty != nil && !val.ty.IsPlain() {
		s.temps = append(s.temps, ctTemp{val, span})
	}
}

// dropTemps drops the temporaries after the first mark ones, the last one first.
func (s *ctState) dropTemps(mark int) ctSignal {
	for len(s.temps) > mark {
		t := s.temps[len(s.temps)-1]
		s.temps = s.temps[:len(s.temps)-1]
		if sig := s.dropValue(t.val.ty, t.val, t.span); sig.kind != sigNone {
			return sig
		}
	}
	return okSig()
}

// endTemps is dropTemps for a statement, or another construct with its own temporaries, that ended with val and sig.
func (s *ctState) endTemps(mark int, val *ctVal, sig ctSignal) (*ctVal, ctSignal) {
	if sig.kind == sigAbort {
		return nil, sig
	}
	if dsig := s.dropTemps(mark); dsig.kind != sigNone {
		return nil, dsig
	}
	return val, sig
}

// evalWhole evaluates e, which is not part of a statement: its temporaries end with it.
func (s *ctState) evalWhole(e ast.Expr) (*ctVal, ctSignal) { return s.evalResult(e, false) }

// evalResult is evalWhole for e as the result of a block, a function or a branch. Nothing uses it if void is set.
func (s *ctState) evalResult(e ast.Expr, void bool) (*ctVal, ctSignal) {
	mark := len(s.temps)
	val, sig := s.evalUsed(e, void)
	return s.endTemps(mark, val, sig)
}

func (s *ctState) evalUsed(e ast.Expr, void bool) (*ctVal, ctSignal) {
	if void {
		return s.evalVoid(e)
	}
	return s.evalExpr(e)
}

// evalVoid evaluates e, whose value nothing uses.
func (s *ctState) evalVoid(e ast.Expr) (*ctVal, ctSignal) {
	eval := s.read
	switch e.(type) {
	case *ast.BlockExpr, *ast.IfExpr, *ast.ForExpr, *ast.WhileExpr, *ast.MatchExpr, *ast.StmtBodyExpr, *ast.UnsafeExpr, *ast.ComptimeExpr:
		s.void = e
		eval = s.evalExpr
	}
	_, sig := eval(e)
	return newCtVoid(), sig
}

// header evaluates e, which an `if`, `for` or `match` reads or takes apart while its body runs. It keeps the
// temporaries that the body may still use, and drops the ones after the first mark that it can't.
func (s *ctState) header(mark int, e ast.Expr) (*ctVal, ctSignal) {
	vals, sig := s.headers(mark, []ast.Expr{e})
	if sig.kind != sigNone {
		return nil, sig
	}
	return vals[0], okSig()
}

func (s *ctState) headers(mark int, es []ast.Expr) ([]*ctVal, ctSignal) {
	vals, keep := make([]*ctVal, len(es)), false
	for i, e := range es {
		val, sig := s.evalExpr(e)
		if sig.kind != sigNone {
			return nil, sig
		}
		_, view := e.(*ast.SliceExpr)
		vals[i], keep = val, keep || view || !s.fresh(e, false) && !s.inVariable(e)
	}
	if !keep {
		if sig := s.dropTemps(mark); sig.kind != sigNone {
			return nil, sig
		}
	}
	for i, e := range es {
		if s.fresh(e, false) {
			s.hold(vals[i], e.GetSpan())
		}
	}
	return vals, okSig()
}

// fresh reports whether evaluating e makes a value that nothing owns yet. With own, e is a pointer that is
// evaluated for itself. isFreshResourceRValue in the ir package is the same rule.
func (s *ctState) fresh(e ast.Expr, own bool) bool {
	inf := s.infoFor(e)
	if inf != nil && (inf.Pointer != nil && !own || inf.Loan || inf.Lent) {
		return false
	}
	switch v := e.(type) {
	case *ast.ComptimeExpr:
		return s.fresh(v.Expr, own)
	case *ast.UnsafeExpr:
		return s.fresh(v.Expr, own)
	case *ast.IdentExpr, *ast.MemberExpr:
		return inf != nil && (inf.IsOptChain || inf.EnumVariant != nil && inf.EnumType != nil && inf.EnumType.IsTagged)
	case *ast.IndexExpr:
		return inf != nil && inf.IndexCall != nil && !inf.IndexPlace
	case *ast.UnaryExpr:
		if v.Op == token.KwOwn {
			return s.fresh(v.Operand, own)
		}
		return v.Op != token.Star && (v.Op != token.Amp || inf != nil && inf.RefCall != nil)
	case *ast.CallExpr:
		if inf != nil && !inf.IsOptChain {
			switch inf.BuiltinName {
			case "struct.field", "seq.elem", "enum.payload", "distinct.underlying":
				return false
			}
		}
	}
	return true
}

// inVariable reports whether e is a variable, or a part of one that is found without a call.
func (s *ctState) inVariable(e ast.Expr) bool {
	for {
		inf := s.infoFor(e)
		if inf == nil || inf.Pointer != nil || inf.Loan || inf.IsOptChain {
			return false
		}
		switch v := e.(type) {
		case *ast.ComptimeExpr:
			e = v.Expr
		case *ast.UnsafeExpr:
			e = v.Expr
		case *ast.IdentExpr:
			return true
		case *ast.MemberExpr:
			e = s.resolvedMemberBase(v)
		case *ast.IndexExpr:
			if inf.IndexCall != nil {
				return false
			}
			e = v.Base
		default:
			return false
		}
	}
}

// takeWhole evaluates e, a value that a part is moved out of, and takes it from its variable.
func (s *ctState) takeWhole(e ast.Expr) (*ctVal, ctSignal) {
	whole, sig := s.evalExpr(e)
	if sig.kind != sigNone {
		return nil, sig
	}
	if inf := s.infoFor(unwrapExprWrappers(e)); inf != nil && inf.Sym != nil {
		if sl, ok := s.lookupSlot(inf.Sym); ok {
			sl.moved = true
		}
	}
	return whole, okSig()
}

// takePart moves part out of whole, and drops the rest of it.
func (s *ctState) takePart(whole, part *ctVal, span diag.Span) (*ctVal, ctSignal) {
	switch {
	case whole.kind == ctStruct && whole.st != nil:
		for name, v := range whole.st.fields {
			if v == part {
				delete(whole.st.fields, name)
			}
		}
	case whole.kind == ctTuple && whole.tup != nil:
		without(whole.tup.elems, part)
	case whole.kind == ctArray && whole.arr != nil:
		without(whole.arr.elems, part)
	case whole.kind == ctEnum:
		whole.payload = nil
	}
	return part, s.dropValue(whole.ty, whole, span)
}

func without(vals []*ctVal, part *ctVal) {
	for i, v := range vals {
		if v == part {
			vals[i] = nil
		}
	}
}

// copyOf returns a copy of val that shares nothing with it, as the type's `copy` makes it.
func (s *ctState) copyOf(val *ctVal, span diag.Span) (*ctVal, ctSignal) {
	if val == nil {
		return nil, okSig()
	}
	all := func(vals []*ctVal) ctSignal {
		for i, v := range vals {
			c, sig := s.copyOf(v, span)
			if sig.kind != sigNone {
				return sig
			}
			vals[i] = c
		}
		return okSig()
	}
	switch val.kind {
	case ctString:
		if val.sAlloc != nil && !val.sAlloc.readOnly && val.sCap > 0 {
			return s.newOwnedCtString(ctStringStr(val), span)
		}
	case ctStruct, ctEnum:
		if val.ty == nil || val.ty.IsPlain() {
			break
		}
		if fn := s.a.LookupMethod(val.ty, "copy", nil, span); fn != nil {
			if !s.isCallable(fn) {
				return nil, abortSig(span, "custom `copy` method %q is not marked `const`", fn.Name)
			}
			return s.callFuncInstance(fn, valArgs(val), span)
		}
	case ctFn:
		c := val.clone()
		c.captures = make(map[*Symbol]*ctSlot, len(val.captures))
		borrowed := map[*Symbol]bool{}
		if val.lambda != nil {
			for _, capInfo := range val.lambda.Captures {
				borrowed[capInfo.OuterSym] = capInfo.Borrowed
			}
		}
		for sym, sl := range val.captures {
			if borrowed[sym] || sl == nil || sl.val == nil {
				c.captures[sym] = sl
				continue
			}
			v, sig := s.copyOf(sl.val, span)
			if sig.kind != sigNone {
				return nil, sig
			}
			own := *sl
			own.val = v
			c.captures[sym] = &own
		}
		return c, okSig()
	case ctOpt:
		c := val.clone()
		if !c.hasOpt {
			return c, okSig()
		}
		in, sig := s.copyOf(val.optElem, span)
		c.optElem = in
		return c, sig
	case ctTuple:
		c := val.clone()
		return c, all(c.tup.elems)
	case ctArray:
		c := val.clone()
		return c, all(c.arr.elems)
	case ctList:
		c := val.clone()
		return c, all(c.list.elems)
	}
	return val.clone(), okSig()
}
