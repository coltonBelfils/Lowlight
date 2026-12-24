package sema

import (
	"fmt"
	"slices"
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
	case *types.Interface, *types.Func:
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
			if f.ScopedTo == "" && borrows(f.Type, true, seen) {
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

// loanInside returns the sources of the lending call that the place e is inside of, if it is in one. The
// call can lend any part of them, so a place in what it lends stands for all of each.
func (fc *funcChecker) loanInside(e ast.Expr) []callSource {
	for {
		switch v := e.(type) {
		case *ast.UnaryExpr:
			if fc.a.takenRef(v) != nil {
				return nil
			}
			e = v.Operand
		case *ast.UnsafeExpr:
			e = v.Expr
		case *ast.MemberExpr:
			if IsVariantShorthand(v) {
				return nil
			}
			e = fc.a.resolvedMemberBase(v)
		case *ast.IndexExpr:
			if inf := fc.a.infoFor(v); inf.IndexPlace {
				return fc.callSources(inf.IndexCall)
			}
			e = v.Base
		case *ast.SliceExpr:
			e = v.Base
		case *ast.CallExpr:
			if from := fc.loanSources(v); len(from) > 0 {
				return from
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
			if v.Op != token.Amp && v.Op != token.KwOwn || inf.RefCall != nil {
				return nil
			}
			e = v.Operand
		case *ast.MemberExpr:
			if IsVariantShorthand(v) {
				return nil
			}
			e = fc.a.resolvedMemberBase(v)
		case *ast.IndexExpr:
			if c := fc.a.lendsIndex(v); c != nil {
				return c
			}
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
		if u, ok := e.(*ast.UnaryExpr); ok && (u.Op == token.KwOwn || u.Op == token.Amp) && fc.a.takenRef(u) == nil {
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
	args := ""
	if len(call.Args) > 0 {
		args = "..."
	}
	if !ok || fc.a.infoFor(call).MethodRecv == nil {
		if name := calleeName(fc.a.resolvedCallee(call)); name != "" {
			return fmt.Sprintf("`%s(%s)`", name, args)
		}
		return "this value"
	}
	if root, path := fc.placePath(fc.a.resolvedMemberBase(mem)); root != nil {
		return fmt.Sprintf("`%s.%s(%s)`", placeName(root, path), mem.Member, args)
	}
	return fmt.Sprintf("the result of `.%s(%s)`", mem.Member, args)
}

// rejectLoan reports taking what a call only lends, if e is such a call. A plain value is copied instead, as
// one in a field is. name is the variable it was meant for, if any.
func (fc *funcChecker) rejectLoan(e ast.Expr, name string) bool {
	call := fc.loanCall(e)
	if call == nil || fc.a.infoFor(call).Type.IsPlain() {
		return false
	}
	hint := "write `.copy()` after it to get your own"
	switch name {
	case "":
	case "_":
		hint = "leave out `let _ =`: there is nothing to throw away"
	default:
		hint = fmt.Sprintf("write `let scoped %s = ...` to borrow it, or `.copy()` it", name)
	}
	fc.a.Rep.ErrorWithHint(e.GetSpan(), fmt.Sprintf("%s is lent, not given", fc.loanName(call)), hint)
	return true
}

// rejectLentFallback reports a `??` after e, a result of type t that stays with its owner: it would take the
// success value out, and destroy a failure. It does nothing if e is new, or plain.
func (fc *funcChecker) rejectLentFallback(e ast.Expr, t types.Type) bool {
	if types.AsResult(t) == nil || t.IsPlain() || !slices.ContainsFunc(fc.a.curBM.results(e), func(r ast.Expr) bool {
		_, ok := fc.lenders(r)
		return ok
	}) {
		return false
	}
	fc.a.Rep.ErrorWithHint(e.GetSpan(), "this result is lent, so it can't be unwrapped with `??`",
		"use a `match` to read what is in it: `match(r!): when value(v): v default: ...`")
	return true
}

// lender is what a borrowed value belongs to: a place, or something that is always there.
type lender struct {
	place ast.Expr // nil for a constant
	path  []string // the path of place in sym, as placePath gives it, or nil for all of sym
	sym   *Symbol  // the variable place is in, or nil if a raw pointer leads to it
	excl  bool     // a call lends it from a `&` parameter, so nothing else may use it meanwhile
}

// lenders returns what the value of e belongs to. ok is false if e makes a new value.
func (fc *funcChecker) lenders(e ast.Expr) (from []lender, ok bool) {
	from, ok = fc.lendersOf(e)
	for i, l := range from {
		if root, path := fc.placePath(l.place); root == l.sym {
			from[i].path = path
		}
	}
	return from, ok
}

// lendersOnly returns what the value of e belongs to, or nil if e may make a new value.
func (fc *funcChecker) lendersOnly(e ast.Expr) []lender {
	if from, ok := fc.lenders(fc.a.stripArg(e)); ok {
		return from
	}
	return nil
}

func (fc *funcChecker) lendersOf(e ast.Expr) (from []lender, ok bool) {
	e = unwrapExprWrappers(e)
	if fc.a.infoFor(e).through() {
		return fc.lendersBehind(e, e)
	}
	return fc.ownLenders(e)
}

// lendersBehind returns the lenders of place, which the pointer p leads to: everything that p may have come
// from, since what it points at can be in any of that. ok is false if that isn't known.
func (fc *funcChecker) lendersBehind(p, place ast.Expr) (from []lender, ok bool) {
	ok = true
	add := func(more []lender, okMore bool) {
		for _, l := range more {
			if !slices.ContainsFunc(from, func(x lender) bool { return x.sym == l.sym && x.excl == l.excl }) {
				from = append(from, lender{place: place, sym: l.sym, excl: l.excl})
			}
		}
		ok = ok && okMore
	}
	// held adds what e, a value that is used to make p, may hold pointers from.
	held := func(e ast.Expr) {
		if e != nil && typeMayHoldArenaRef(fc.a.infoFor(e).OwnType()) {
			add(fc.lendersBehind(fc.a.stripArg(e), place))
		}
	}
	for _, e := range fc.a.curBM.results(p) {
		inf := fc.a.infoFor(e)
		switch v := e.(type) {
		case *ast.IdentExpr:
			sym := inf.Sym // e may be in a block that is closed
			if sym == nil {
				sym = fc.lookupVar(v.Name)
			}
			if sym != nil && !sym.IsTopLevel && sym.FuncInst == nil {
				add([]lender{{sym: sym}}, true)
			}
		case *ast.UnaryExpr:
			if c := fc.a.takenRef(v); c != nil {
				add(fc.lendersBehind(c, place))
			} else {
				add(fc.lendersBehind(v.Operand, place))
			}
		case *ast.MemberExpr:
			if inf.SiblingCall != nil {
				add(fc.lendersBehind(inf.SiblingCall, place))
			} else if inf.Sym == nil && !IsVariantShorthand(v) {
				add(fc.lendersBehind(fc.a.resolvedMemberBase(v), place))
			}
		case *ast.IndexExpr:
			if inf.IndexCall != nil {
				add(fc.lendersBehind(inf.IndexCall, place))
			} else {
				add(fc.lendersBehind(v.Base, place))
			}
		case *ast.SliceExpr:
			add(fc.lendersBehind(v.Base, place))
		case *ast.CallExpr:
			if inf.SiblingCall != nil {
				add(fc.lendersBehind(inf.SiblingCall, place))
				continue
			}
			sources := fc.callSources(v)
			for _, s := range sources {
				more, okMore := fc.lendersBehind(s.arg, place)
				for i := range more {
					more[i].excl = more[i].excl || s.mode == types.ModeMut
				}
				add(more, okMore)
			}
			if inf.Sibling != nil {
				continue
			}
			if inf.CallKind == CallClosureValue {
				held(fc.a.resolvedCallee(v))
			}
			fc.eachArg(v, func(_ int, arg ast.Expr) {
				if !slices.ContainsFunc(sources, func(s callSource) bool { return s.arg == fc.a.stripArg(arg) }) {
					held(arg)
				}
			})
		case *ast.StructLit:
			for _, f := range v.Fields {
				held(f.Value)
			}
		case *ast.TupleLit:
			for _, x := range v.Elems {
				held(x)
			}
		case *ast.VecLit:
			for _, x := range v.Elems {
				held(x)
			}
		case *ast.ArrayLit:
			for _, x := range v.Elems {
				held(x)
			}
		case *ast.FuncLit:
			if inf.Lambda == nil {
				ok = false
				continue
			}
			for _, c := range inf.Lambda.Captures {
				if c.Borrowed || typeMayHoldArenaRef(c.Type) {
					add([]lender{{sym: c.OuterSym}}, true)
				}
			}
		default:
			ok = ok && isLiteral(e)
		}
	}
	return from, ok
}

// ownLenders is lendersOf for the value of e itself, also if that is a pointer used like what it points at.
func (fc *funcChecker) ownLenders(e ast.Expr) (from []lender, ok bool) {
	inf := fc.a.infoFor(e)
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
		if inf.IndexPlace {
			return fc.lentBy(inf.IndexCall)
		}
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
			if _, raw := fc.a.infoFor(unwrapExprWrappers(v.Operand)).OwnType().(*types.Ptr); raw {
				return []lender{{place: e}}, true
			}
			return fc.lendersBehind(v.Operand, e)
		}
	case *ast.BinaryExpr:
		if v.Op != token.QuestQuest {
			return nil, false
		}
		from, ok := fc.lendersOf(v.Left)
		if fc.a.infoFor(v.Right).Type == types.TypeNever {
			return from, ok
		}
		other, okRight := fc.lendersOf(v.Right)
		return append(from, other...), ok && okRight
	case *ast.CallExpr:
		if inf.Loan {
			return fc.lentBy(v)
		}
		if isProjectionBuiltin(inf.BuiltinName) && inf.MethodRecv != nil && !inf.IsOptChain {
			return fc.partOf(e, inf.MethodRecv)
		}
	}
	return nil, false
}

// lentBy returns the lenders of what call gives.
func (fc *funcChecker) lentBy(call *ast.CallExpr) (from []lender, ok bool) {
	ok = true
	for _, s := range fc.callSources(call) {
		one, okOne := fc.lendersOf(s.arg)
		for i := range one {
			one[i].excl = one[i].excl || s.mode == types.ModeMut
		}
		from, ok = append(from, one...), ok && okOne
	}
	return from, ok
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
	from, ok := fc.lendersOf(base)
	if len(fc.loanInside(e)) > 0 {
		return from, ok // what a call lends can be any part of its sources
	}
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
	outer := fc.loanVar
	fc.loanVar = &loanVar{depth: fc.curDepth()}
	value := unwrapExprWrappers(s.Value)
	fc.markLent(s.Value, lentVar)
	fc.markLent(value, lentVar)
	ty := fc.checkExprExpect(s.Value, expect, true)
	if declTy != nil && s.FallbackUnwind == nil {
		ty = fc.throughAssigned(s.Value, ty, declTy)
	}
	valTy := ty
	if ty != types.TypeInvalid && ty != types.TypeNever {
		fc.consumeValue(value, ty, false)
	}
	lv := fc.loanVar
	fc.loanVar = outer
	if s.FallbackUnwind != nil {
		fc.checkFallbackUnwindStmt(s.FallbackUnwind)
		if o, ok := ty.(*types.Optional); ok {
			ty = o.Elem
		} else if ty != types.TypeInvalid {
			if !fc.rejectLentFallback(value, ty) {
				fc.reportBadFallbackSubject(s.Value.GetSpan(), ty)
			}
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
	if s.Name == "_" {
		fc.a.Rep.ErrorWithHint(s.Span, "`_` can't borrow anything", "leave out `let scoped _ =`: nothing would use what it borrows")
		return types.TypeVoid
	}
	fc.a.checkOptionalIdentRule(s.Name, s.IsOptName, ty, s.Span, "variable")

	if ty != types.TypeInvalid && ty != types.TypeNever {
		fc.reportNotLent(s.Name, value, lv)
	}
	fc.markViewIfApplicable(value, valTy)
	fc.a.infoFor(s.Value).Lent = true

	sym := fc.declareLocal(s.Name, ty, true, BindReadBorrow, s.Span)
	sym.From, sym.IsLoan = lv.from, true
	for _, l := range lv.from {
		if l.sym == nil || l.sym == sym {
			continue
		}
		fc.addLend(l.sym, lendState{path: l.path, depth: fc.curDepth(), exclusive: l.excl, binding: s.Name, loan: true})
	}
	fc.setTether(sym, fc.arenaDepthOfExpr(s.Value), s.Value)
	fc.a.curBM.VarSymbols[s] = sym
	if valTy == types.TypeNever {
		return types.TypeNever
	}
	return types.TypeVoid
}

// loanVar collects what the value of a `let scoped` variable belongs to, one result at a time, while the
// variables that a result names are in scope.
type loanVar struct {
	depth int // the scope the variable is declared in
	from  []lender
	lent  bool     // some result belongs to something
	bad   ast.Expr // a result that is new, or gone when the value has been worked out
	local *Symbol  // the variable inside the value that bad belongs to, if it does
}

// add notes that e can be the value of the variable.
func (fc *funcChecker) addToLoanVar(e ast.Expr) {
	lv := fc.loanVar
	if lv == nil || isLiteral(e) {
		return
	}
	from, ok := fc.lenders(e)
	if !ok && lv.bad == nil {
		lv.bad = e
	}
	lv.lent = lv.lent || ok
	seen := map[*Symbol]bool{}
	var add func(l lender, excl bool)
	add = func(l lender, excl bool) {
		l.excl = l.excl || excl
		if l.sym == nil || l.sym.ScopeDepth <= lv.depth {
			lv.from = append(lv.from, l)
			return
		}
		if seen[l.sym] {
			return
		}
		seen[l.sym] = true
		if len(l.sym.From) == 0 && lv.bad == nil {
			lv.bad, lv.local = e, l.sym
		}
		for _, f := range l.sym.From {
			add(f, l.excl)
		}
	}
	for _, l := range from {
		add(l, false)
	}
}

// reportNotLent reports a `let scoped` variable called name if its value doesn't belong to something
// that is still there afterwards.
func (fc *funcChecker) reportNotLent(name string, value ast.Expr, lv *loanVar) {
	at := lv.bad
	if at == nil {
		if lv.lent {
			return
		}
		at = value
	}
	switch call := fc.loanCall(at); {
	case lv.local != nil:
		fc.a.Rep.ErrorWithHint(at.GetSpan(), fmt.Sprintf("%q is gone at the end of its block, so %q can't borrow it", lv.local.Name, name),
			fmt.Sprintf("declare %q before %q", lv.local.Name, name))
	case call != nil:
		fc.a.Rep.ErrorWithHint(at.GetSpan(),
			fmt.Sprintf("%s belongs to a temporary value, which is destroyed at the end of the statement", fc.loanName(call)),
			"put that value in a variable first, for example `let a = ...`, so it lives until the end of the block")
	case at != value:
		fc.a.Rep.ErrorWithHint(at.GetSpan(), "`let scoped` needs a value that belongs to something else, but this one is new",
			fmt.Sprintf("put it in a variable before %q, for example `let a = ...`", name))
	default:
		fc.a.Rep.ErrorWithHint(at.GetSpan(), "`let scoped` needs a value that belongs to something else, but this one is new",
			fmt.Sprintf("write `let %s = ...` to own it", name))
	}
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

func lendsResult(lends bool) lentUse {
	if lends {
		return lentResult
	}
	return notLent
}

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
	if inf.Type == types.TypeInvalid || inf.Type == types.TypeNever {
		return
	}
	if use == lentVar {
		fc.addToLoanVar(e)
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
			sources := fc.sourceNames()
			switch {
			case sym.DeclFuncDepth < fc.funcDepth:
				fc.a.Rep.ErrorWithHint(e.GetSpan(), fmt.Sprintf("the result is borrowed from %s, but this value belongs to %q, which the closure captured", quoted(sources), sym.Name),
					"give the closure a parameter for it, and name that")
			case sym.BindKind == BindOwned:
				fc.a.Rep.ErrorWithHint(e.GetSpan(), fmt.Sprintf("%q is destroyed when the function returns, so it can't be lent", sym.Name),
					"return part of what the function borrows from, or drop `scoped` to give the value away")
			default:
				fc.a.Rep.ErrorWithHint(e.GetSpan(), fmt.Sprintf("the result is borrowed from %s, but this value belongs to %q", quoted(sources), sym.Name),
					fmt.Sprintf("write `scoped(%s) ...` to borrow from both", strings.Join(append(sources, sym.Name), ", ")))
			}
			return
		}
	}
}

// sourceNames returns the parameters that the result of the function being checked is borrowed from.
func (fc *funcChecker) sourceNames() []string {
	var names []string
	for _, sc := range fc.scopes {
		var in []*Symbol
		for _, sym := range sc.vars {
			if sym.IsLendSource && sym.DeclFuncDepth == fc.funcDepth {
				in = append(in, sym)
			}
		}
		slices.SortFunc(in, func(x, y *Symbol) int { return x.Span.Start.Offset - y.Span.Start.Offset })
		for _, sym := range in {
			names = append(names, sym.Name)
		}
	}
	return names
}

// quoted writes names as `"a" and "b"`.
func quoted(names []string) string {
	out := ""
	for i, n := range names {
		switch {
		case i > 0 && i == len(names)-1:
			out += " and "
		case i > 0:
			out += ", "
		}
		if n == "self" {
			out += "`self`"
		} else {
			out += fmt.Sprintf("%q", n)
		}
	}
	return out
}

// notSource returns the variable l belongs to if this function's result is not borrowed from it.
func (fc *funcChecker) notSource(l lender, seen map[*Symbol]bool) *Symbol {
	if l.sym == nil || seen[l.sym] {
		return nil
	}
	own := l.sym.DeclFuncDepth == fc.funcDepth
	if own && l.sym.IsLendSource {
		return nil
	}
	seen[l.sym] = true
	if !own || len(l.sym.From) == 0 {
		return l.sym // it owns its value, or stands for one that nothing here lends
	}
	for _, f := range l.sym.From {
		if bad := fc.notSource(f, seen); bad != nil {
			return bad
		}
	}
	return nil
}
