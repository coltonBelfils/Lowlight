package sema

import (
	"fmt"
	"strings"

	"lowlight/internal/ast"
	"lowlight/internal/token"
	"lowlight/internal/types"
)

// Loans: a function whose result is `scoped T`, where T is an ordinary type, lends a value that belongs
// to its source, as a read-only parameter does in the other direction. The caller gets the value's
// bits, and never destroys them. An unnamed loan ends with the expression that uses it, one named by
// `if ... as`, `match` or `for` with that construct, and one named by `let scoped` with the block.
//
// A lending call counts as a place inside its source, so the checks for places cover it: it can't be
// changed or moved out of, and what reads it holds the source.

// isLoan reports whether a function declared to return te, which stands for ret, lends its result. If
// the type itself can hold a borrow, such as a reference, the function gives the caller a value that is
// scoped to the source instead. The declaration decides: `scoped ?V` lends for every V.
func isLoan(te ast.TypeExpr, ret types.Type) bool {
	st, ok := te.(*ast.ScopedType)
	return ok && ret != nil && ret != types.TypeInvalid && ret != types.TypeVoid && !holdsBorrow(st.Elem, ret)
}

// holdsBorrow reports whether te, which stands for t, says that its values hold borrows.
func holdsBorrow(te ast.TypeExpr, t types.Type) bool {
	switch v := te.(type) {
	case *ast.OptionalType:
		if o, ok := t.(*types.Optional); ok {
			if _, nested := v.Elem.(*ast.OptionalType); nested {
				return holdsBorrow(v.Elem, t)
			}
			return holdsBorrow(v.Elem, o.Elem)
		}
	case *ast.VectorType:
		if e, ok := types.CollView(t).(*types.Vector); ok {
			return holdsBorrow(v.Elem, e.Elem)
		}
	case *ast.StackArrayType:
		if e, ok := t.(*types.StackArray); ok {
			return holdsBorrow(v.Elem, e.Elem)
		}
	case *ast.SetType:
		if e, ok := types.CollView(t).(*types.Set); ok {
			return holdsBorrow(v.Elem, e.Elem)
		}
	case *ast.MapType:
		if e, ok := types.CollView(t).(*types.Map); ok {
			return holdsBorrow(v.Key, e.Key) || holdsBorrow(v.Value, e.Value)
		}
	case *ast.TupleType:
		if e, ok := t.(*types.Tuple); ok && len(e.Elems) == len(v.Elems) {
			for i := range v.Elems {
				if holdsBorrow(v.Elems[i], e.Elems[i]) {
					return true
				}
			}
			return false
		}
	case *ast.NamedType:
		return namedHoldsBorrow(v, t)
	}
	return borrows(t, false, map[types.Type]bool{})
}

func namedHoldsBorrow(te *ast.NamedType, t types.Type) bool {
	var args []types.Type
	switch v := t.(type) {
	case *types.Struct:
		if v.Borrowing {
			return true
		}
		args = v.TypeArgs
	case *types.Enum:
		if v.Borrowing {
			return true
		}
		args = v.TypeArgs
	case *types.Interface, *types.Func, *types.View:
	default:
		return borrows(t, false, map[types.Type]bool{})
	}
	if te.Module == "" && len(te.TypeArgs) == 0 && typeBaseName(t) != te.Name {
		return false // a type parameter, or a name for the type it stands for
	}
	viaArg := false
	for i, a := range args {
		if !borrows(a, false, map[types.Type]bool{}) {
			continue
		}
		if i < len(te.TypeArgs) && holdsBorrow(te.TypeArgs[i], a) {
			return true
		}
		viaArg = true
	}
	return !viaArg && borrows(t, false, map[types.Type]bool{})
}

// typeBaseName is the name t's type is declared with.
func typeBaseName(t types.Type) string {
	name := t.String()
	if i := strings.IndexByte(name, '['); i >= 0 {
		name = name[:i]
	}
	return name
}

// borrows reports whether a value of type t can only be understood as holding a borrow: a reference, a
// `scoped` type, or something that contains one. A closure or interface value counts, but not one
// inside a struct or enum (inNominal), which would be declared `scoped` if it held a borrow.
func borrows(t types.Type, inNominal bool, seen map[types.Type]bool) bool {
	switch v := types.CollView(t).(type) {
	case *types.Func:
		return v.Closure && !inNominal
	case *types.Interface:
		return !inNominal
	case *types.View:
		return true
	case *types.Optional:
		return borrows(v.Elem, inNominal, seen)
	case *types.Vector:
		return borrows(v.Elem, inNominal, seen)
	case *types.StackArray:
		return borrows(v.Elem, inNominal, seen)
	case *types.Set:
		return borrows(v.Elem, inNominal, seen)
	case *types.Map:
		return borrows(v.Key, inNominal, seen) || borrows(v.Value, inNominal, seen)
	case *types.Distinct:
		return borrows(v.Base, inNominal, seen)
	case *types.Tuple:
		for _, e := range v.Elems {
			if borrows(e, inNominal, seen) {
				return true
			}
		}
	case *types.Struct:
		if v.Borrowing || seen[v] {
			return v.Borrowing
		}
		seen[v] = true
		for _, f := range v.Fields {
			if borrows(f.Type, true, seen) {
				return true
			}
		}
	case *types.Enum:
		if v.Borrowing || seen[v] {
			return v.Borrowing
		}
		seen[v] = true
		for _, vr := range v.Variants {
			if vr.Payload != nil && borrows(vr.Payload, true, seen) {
				return true
			}
		}
	}
	return false
}

// loanSource returns the expression that a call's lent result belongs to, or nil if it lends nothing.
func (fc *funcChecker) loanSource(call *ast.CallExpr) ast.Expr {
	if inf := fc.a.infoFor(call); inf != nil && inf.Loan {
		return inf.MethodRecv
	}
	return nil
}

// loanInside returns the source of the lending call that the place e is inside of, or nil. The call can
// lend any part of its source, so a place in what it lends stands for the whole source.
func (fc *funcChecker) loanInside(e ast.Expr) ast.Expr {
	for {
		switch v := e.(type) {
		case *ast.UnaryExpr:
			e = v.Operand
		case *ast.UnsafeExpr:
			e = v.Expr
		case *ast.MemberExpr:
			if IsVariantShorthand(v) {
				return nil
			}
			e = fc.a.resolvedMemberBase(v)
		case *ast.IndexExpr:
			e = v.Base
		case *ast.SliceExpr:
			e = v.Base
		case *ast.CallExpr:
			if src := fc.loanSource(v); src != nil {
				return src
			}
			inf := fc.a.infoFor(v)
			if inf == nil || !isProjectionBuiltin(inf.BuiltinName) || inf.MethodRecv == nil {
				return nil
			}
			e = inf.MethodRecv
		default:
			return nil
		}
	}
}

// lentCopy returns the lending call whose result the place e lies in directly, or nil. The caller has a
// copy of the bits of that result, so the address of e is not the one that the owner knows.
func (fc *funcChecker) lentCopy(e ast.Expr) *ast.CallExpr {
	for {
		e = unwrapExprWrappers(e)
		inf := fc.a.infoFor(e)
		if inf.through() {
			return nil
		}
		switch v := e.(type) {
		case *ast.UnaryExpr:
			if v.Op != token.Amp && v.Op != token.KwOwn {
				return nil
			}
			e = v.Operand
		case *ast.MemberExpr:
			if IsVariantShorthand(v) {
				return nil
			}
			e = fc.a.resolvedMemberBase(v)
		case *ast.IndexExpr:
			if _, inline := fc.a.infoFor(v.Base).Type.(*types.StackArray); !inline {
				return nil
			}
			e = v.Base
		case *ast.CallExpr:
			if inf.Loan {
				return v
			}
			if !isProjectionBuiltin(inf.BuiltinName) || inf.MethodRecv == nil {
				return nil
			}
			e = inf.MethodRecv
		default:
			return nil
		}
	}
}

// loanCall returns the lending call whose result e is, or nil.
func (fc *funcChecker) loanCall(e ast.Expr) *ast.CallExpr {
	for {
		e = unwrapExprWrappers(e)
		if u, ok := e.(*ast.UnaryExpr); ok && (u.Op == token.KwOwn || u.Op == token.Amp) {
			e = u.Operand
			continue
		}
		break
	}
	if call, ok := e.(*ast.CallExpr); ok && fc.a.infoFor(call).Loan {
		return call
	}
	return nil
}

// loanName names what a lending call lends, for messages: `dir.get_owner()`.
func (fc *funcChecker) loanName(call *ast.CallExpr) string {
	mem, ok := fc.a.resolvedCallee(call).(*ast.MemberExpr)
	if !ok {
		return "this value"
	}
	args := ""
	if len(call.Args) > 0 {
		args = "..."
	}
	if root, path := fc.placePath(fc.a.resolvedMemberBase(mem)); root != nil {
		return fmt.Sprintf("`%s.%s(%s)`", placeName(root, path), mem.Member, args)
	}
	return fmt.Sprintf("the result of `.%s(%s)`", mem.Member, args)
}

// rejectLoan reports taking what a call only lends, if e is such a call. name is the variable it was
// meant for, if any.
func (fc *funcChecker) rejectLoan(e ast.Expr, name string) bool {
	call := fc.loanCall(e)
	if call == nil {
		return false
	}
	hint := "write `.copy()` after it to get your own"
	if name != "" {
		hint = fmt.Sprintf("write `let scoped %s = ...` to borrow it, or `.copy()` it", name)
	}
	fc.a.Rep.ErrorWithHint(e.GetSpan(), fmt.Sprintf("%s is lent, not given", fc.loanName(call)), hint)
	return true
}

// lender is what a borrowed value belongs to: a place, or something that is always there.
type lender struct {
	place ast.Expr // nil for a constant
	sym   *Symbol  // the variable place is in, or nil if a raw pointer leads to it
	loan  *ast.CallExpr
}

// lenders returns what the value of e belongs to. ok is false if e makes a new value.
func (fc *funcChecker) lenders(e ast.Expr) (from []lender, ok bool) {
	e = unwrapExprWrappers(e)
	inf := fc.a.infoFor(e)
	if inf.through() {
		return []lender{{place: e, sym: fc.rootSymbolOfExpr(e)}}, true
	}
	if isLiteral(e) {
		return nil, true
	}
	switch v := e.(type) {
	case *ast.IdentExpr:
		sym := fc.lookupVar(v.Name)
		if sym == nil || sym.FuncInst != nil || sym.GenFunc != nil || sym.ExternFn != nil || inf.EnumVariant != nil {
			return nil, false
		}
		if sym.IsTopLevel && sym.IsBind || sym.IsConst || sym.IsConstParam {
			return nil, true
		}
		return []lender{{place: e, sym: sym}}, true
	case *ast.MemberExpr:
		if inf.EnumVariant != nil || inf.IsOptChain || v.QuestDot {
			return nil, false
		}
		if inf.Sym != nil {
			return nil, inf.Sym.IsTopLevel && inf.Sym.IsBind && inf.Sym.FuncInst == nil
		}
		return fc.partOf(e, fc.a.resolvedMemberBase(v))
	case *ast.IndexExpr:
		if inf.IndexCall != nil {
			return nil, false
		}
		if _, raw := fc.a.infoFor(v.Base).Type.(*types.Ptr); raw {
			return []lender{{place: e}}, true
		}
		return fc.partOf(e, v.Base)
	case *ast.SliceExpr:
		return fc.partOf(e, v.Base)
	case *ast.UnaryExpr:
		if v.Op == token.Star {
			return []lender{{place: e}}, true
		}
	case *ast.BinaryExpr:
		if v.Op != token.QuestQuest {
			return nil, false
		}
		from, ok := fc.lenders(v.Left)
		if fc.a.infoFor(v.Right).Type == types.TypeNever {
			return from, ok
		}
		other, okRight := fc.lenders(v.Right)
		return append(from, other...), ok && okRight
	case *ast.CallExpr:
		if src := fc.loanSource(v); src != nil {
			from, ok := fc.partOf(e, src)
			for i := range from {
				from[i].loan = v
			}
			return from, ok
		}
		if isProjectionBuiltin(inf.BuiltinName) && inf.MethodRecv != nil && !inf.IsOptChain {
			return fc.partOf(e, inf.MethodRecv)
		}
	}
	return nil, false
}

func isLiteral(e ast.Expr) bool {
	switch unwrapExprWrappers(e).(type) {
	case *ast.NoneLit, *ast.IntLit, *ast.FloatLit, *ast.BoolLit, *ast.CharLit, *ast.StringLit:
		return true
	}
	return false
}

// partOf returns the lenders of the place e, which is inside base.
func (fc *funcChecker) partOf(e, base ast.Expr) ([]lender, bool) {
	from, ok := fc.lenders(base)
	for i := range from {
		from[i].place = e
	}
	return from, ok
}

// checkLoanVar checks `let scoped x = v`, where x borrows what v lends, or the place v, until the end of
// the block.
func (fc *funcChecker) checkLoanVar(s *ast.VarStmt) types.Type {
	var declTy types.Type
	if s.Type != nil {
		declTy = fc.a.resolveValueType(fc.mod, s.Type, fc.subst, false)
	}
	expect := declTy
	if expect != nil && s.FallbackUnwind != nil {
		expect = types.NewOptional(expect)
	}
	if b, ok := unwrapExprWrappers(s.Value).(*ast.BinaryExpr); ok && b.Op == token.QuestQuest {
		fc.markLent(s.Value, lentVar)
		fc.markLent(b, lentVar)
	}
	ty := fc.checkExprExpect(s.Value, expect, true)
	valTy := ty
	if s.FallbackUnwind != nil {
		fc.checkFallbackUnwindStmt(s.FallbackUnwind)
		if o, ok := ty.(*types.Optional); ok {
			ty = o.Elem
		} else if ty != types.TypeInvalid {
			fc.reportBadFallbackSubject(s.Value.GetSpan(), ty)
			ty = types.TypeInvalid
		}
		if declTy != nil {
			fc.verifyAssignable(ty, declTy, nil, s.Value.GetSpan(), "variable declaration")
			ty = declTy
		}
	} else if declTy != nil {
		fc.verifyAssignable(ty, declTy, s.Value, s.Value.GetSpan(), fmt.Sprintf("declaration of %q", s.Name))
		ty = declTy
	}
	if ty == types.TypeVoid {
		fc.a.Rep.Errorf(s.Span, "cannot initialize variable %q with a `void` non-value expression", s.Name)
		ty = types.TypeInvalid
	}
	fc.a.checkOptionalIdentRule(s.Name, s.IsOptName, ty, s.Span, "variable")

	from, ok := fc.lenders(s.Value)
	if isLiteral(s.Value) {
		ok = false
	}
	switch {
	case ty == types.TypeInvalid || ty == types.TypeNever:
	case !ok && fc.loanCall(s.Value) != nil:
		fc.a.Rep.ErrorWithHint(s.Value.GetSpan(),
			fmt.Sprintf("%s belongs to a temporary value, which is destroyed at the end of the statement", fc.loanName(fc.loanCall(s.Value))),
			"put that value in a variable first, for example `let a = ...`, so it lives until the end of the block")
	case !ok:
		fc.a.Rep.ErrorWithHint(s.Value.GetSpan(), "`let scoped` needs a value that belongs to something else, but this one is new",
			fmt.Sprintf("write `let %s = ...` to own it", s.Name))
	}
	fc.markViewIfApplicable(unwrapExprWrappers(s.Value), valTy)
	fc.a.infoFor(unwrapExprWrappers(s.Value)).Lent = true

	sym := fc.declareLocal(s.Name, ty, true, BindReadBorrow, s.Span)
	sym.From, sym.IsLoan = from, true
	for _, l := range from {
		if l.sym == nil || l.sym == sym {
			continue
		}
		_, path := fc.placePath(l.place)
		excl := l.loan != nil && fc.a.infoFor(l.loan).MethodRecvMode == types.ModeMut
		fc.addLend(l.sym, lendState{path: path, depth: fc.curDepth(), exclusive: excl, binding: s.Name, loan: true})
	}
	fc.setTether(sym, fc.arenaDepthOfExpr(s.Value), s.Value)
	fc.a.curBM.VarSymbols[s] = sym
	if valTy == types.TypeNever {
		return types.TypeNever
	}
	return types.TypeVoid
}

// loanVarName names a `let scoped` variable for messages: `"boss", which is lent by "dir"`.
func loanVarName(sym *Symbol) string {
	for _, l := range sym.From {
		if l.sym != nil {
			return fmt.Sprintf("%q, which is lent by %q", sym.Name, l.sym.Name)
		}
	}
	return fmt.Sprintf("%q, which is only lent", sym.Name)
}

// lentUse says where the value of an expression goes that stays with its owner.
type lentUse uint8

const (
	notLent    lentUse = iota
	lentResult         // the result of a lending function, which must belong to its source
	lentVar            // a `let scoped` variable
)

// markLent marks the expressions that can give the value of e, which its owner keeps. consumeValue then
// leaves the value where it is, and checks what it belongs to.
func (fc *funcChecker) markLent(e ast.Expr, use lentUse) {
	if fc.lentExprs == nil {
		fc.lentExprs = make(map[ast.Expr]lentUse)
	}
	fc.lentExprs[e] = use
	switch v := e.(type) {
	case *ast.UnsafeExpr:
		fc.markLent(v.Expr, use)
	case *ast.BinaryExpr:
		if v.Op == token.QuestQuest {
			fc.markLent(v.Left, use)
			fc.markLent(v.Right, use)
		}
	case *ast.BlockExpr:
		if v.Tail != nil {
			fc.markLent(v.Tail, use)
		}
	case *ast.IfExpr:
		fc.markLent(v.Then, use)
		if v.Else != nil {
			fc.markLent(v.Else, use)
		}
	case *ast.MatchExpr:
		for i := range v.Arms {
			fc.markLent(v.Arms[i].Body, use)
		}
	}
}

// checkLent checks e, whose value stays with its owner. The result of a lending function must belong to
// its source.
func (fc *funcChecker) checkLent(e ast.Expr, ty types.Type, use lentUse) {
	fc.a.infoFor(e).Lent = true
	switch v := unwrapExprWrappers(e).(type) {
	case *ast.BlockExpr, *ast.IfExpr, *ast.MatchExpr:
		return // its results are checked on their own
	case *ast.BinaryExpr:
		if v.Op == token.QuestQuest {
			return
		}
	case *ast.SliceExpr:
		fc.markViewIfApplicable(v, ty)
	}
	inf := fc.a.infoFor(e)
	if use == lentVar || inf.Type == types.TypeInvalid || inf.Type == types.TypeNever {
		return
	}
	from, ok := fc.lenders(e)
	if !ok {
		fc.a.Rep.ErrorWithHint(e.GetSpan(), "this function lends its result, but this value is new, so nothing would own it",
			"return part of what the function borrows from, or drop `scoped` to give the value away")
		return
	}
	for _, l := range from {
		if sym := fc.notSource(l, map[*Symbol]bool{}); sym != nil {
			if sym.BindKind == BindOwned {
				fc.a.Rep.ErrorWithHint(e.GetSpan(), fmt.Sprintf("%q is destroyed when the function returns, so it can't be lent", sym.Name),
					"return part of what the function borrows from, or drop `scoped` to give the value away")
			} else {
				fc.a.Rep.Errorf(e.GetSpan(), "the result is borrowed from `self`, but this value belongs to %q", sym.Name)
			}
			return
		}
	}
}

// notSource returns the variable l belongs to if this function's result is not borrowed from it.
func (fc *funcChecker) notSource(l lender, seen map[*Symbol]bool) *Symbol {
	if l.sym == nil || l.sym.IsLendAnchor || seen[l.sym] {
		return nil
	}
	seen[l.sym] = true
	if l.sym.BindKind == BindOwned || len(l.sym.From) == 0 {
		return l.sym
	}
	for _, f := range l.sym.From {
		if bad := fc.notSource(f, seen); bad != nil {
			return bad
		}
	}
	return nil
}
