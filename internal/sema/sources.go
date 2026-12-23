package sema

import (
	"fmt"
	"slices"
	"strings"

	"lowlight/internal/ast"
	"lowlight/internal/diag"
	"lowlight/internal/types"
)

// What a `scoped` result is borrowed from (§7.6). `scoped(a, b) T` names parameters, and `scoped T` on a
// method means the receiver. A call's sources are the arguments for those parameters: while the result is
// in use, none of them can be changed or moved.

// resultSources returns the parameters that a result written te is borrowed from. ps includes the
// receiver if there is one.
func resultSources(te ast.TypeExpr, ps []types.FuncParam, hasReceiver bool) types.ParamSet {
	st, ok := te.(*ast.ScopedType)
	if !ok {
		return 0
	}
	var from types.ParamSet
	for _, s := range st.Sources {
		if i := paramNamed(ps, s.Name); i >= 0 {
			from = from.With(i)
		}
	}
	if len(st.Sources) == 0 && hasReceiver {
		from = from.With(0)
	}
	return from
}

// setKeepers sets KeptBy for the parameters written params, which are the last of ps.
func setKeepers(ps []types.FuncParam, params []ast.Param, hasReceiver bool) {
	off := len(ps) - len(params)
	for i := range params {
		if st, ok := params[i].Type.(*ast.ScopedType); ok {
			if _, own := st.Elem.(*ast.OwnType); own {
				ps[off+i].KeptBy = resultSources(st, ps, hasReceiver && ps[0].Mode != types.ModeOwn)
			}
		}
	}
}

func paramNamed(ps []types.FuncParam, name string) int {
	for i, p := range ps {
		if p.Name == name {
			return i
		}
	}
	return -1
}

// withReceiver returns the parameters of m, a method an interface requires, with its receiver.
func withReceiver(m ast.InterfaceMethod, ps []types.FuncParam) []types.FuncParam {
	recv := types.FuncParam{Name: "self", Mode: recvModeToParamMode(m.RecvMode)}
	return append([]types.FuncParam{recv}, ps...)
}

func interfaceResultSources(m ast.InterfaceMethod, ps []types.FuncParam) types.ParamSet {
	return resultSources(m.Ret, withReceiver(m, ps), true)
}

func setInterfaceKeepers(m ast.InterfaceMethod, ps []types.FuncParam) {
	all := withReceiver(m, ps)
	setKeepers(all, m.Params, true)
	copy(ps, all[1:])
}

// scopedResult writes ret as the `scoped` result of a function that borrows it from the given parameters.
// recv is 1 if the first of them is a receiver, which params leaves out, and otherwise 0. A parameter
// without a name gets one.
func scopedResult(from types.ParamSet, recv int, params []ast.Param, ret ast.TypeExpr, span diag.Span) ast.TypeExpr {
	if from == 0 || ret == nil {
		return ret
	}
	st := &ast.ScopedType{Elem: ret, Span: span}
	st.Sources = nameSources(from, recv, params, span)
	return st
}

// nameSources lists the parameters in set for `scoped(...)`: nothing if that is just the receiver.
func nameSources(set types.ParamSet, recv int, params []ast.Param, span diag.Span) []ast.SourceName {
	var names []ast.SourceName
	if recv == 1 && set == types.ParamSet(0).With(0) {
		return nil
	}
	if recv == 1 && set.Has(0) {
		names = append(names, ast.SourceName{Name: "self", Span: span})
	}
	for i := range params {
		if !set.Has(i + recv) {
			continue
		}
		if params[i].Name == "" {
			params[i].Name = fmt.Sprintf("p%d", i)
			if isOptionalSyntax(params[i].Type) {
				params[i].Name += "?"
				params[i].IsOptName = true
			}
		}
		names = append(names, ast.SourceName{Name: params[i].Name, Span: span})
	}
	return names
}

// nameKeepers writes what keeps the closures among ps, whose type expressions are in params, which
// leaves out the receiver if recv is 1.
func nameKeepers(ps []types.FuncParam, recv int, params []ast.Param, span diag.Span) {
	for i := range params {
		st, ok := params[i].Type.(*ast.ScopedType)
		if i < len(ps) && ok {
			st.Sources = nameSources(ps[i].KeptBy, recv, params, span)
		}
	}
}

func isOptionalSyntax(te ast.TypeExpr) bool {
	switch v := te.(type) {
	case *ast.OptionalType:
		return true
	case *ast.OwnType:
		return isOptionalSyntax(v.Elem)
	case *ast.MutBorrowType:
		return isOptionalSyntax(v.Elem)
	}
	return false
}

// checkResultSources reports what is wrong with the sources of a result written te. span is the whole
// declaration.
func (a *Analyzer) checkResultSources(te ast.TypeExpr, ps []types.FuncParam, hasReceiver bool, span diag.Span) {
	st, ok := te.(*ast.ScopedType)
	if !ok {
		return
	}
	if st.Span.Start.File != "" {
		span = st.Span
	}
	if len(st.Sources) == 0 {
		switch {
		case hasReceiver:
			if ps[0].Mode == types.ModeOwn {
				a.reportOwnSelfResult(span)
			}
		case len(ps) == 0:
			a.Rep.ErrorWithHint(span, "a `scoped` result is borrowed from a parameter, but this function has none",
				"drop `scoped`")
		default:
			a.Rep.ErrorWithHint(span, "this `scoped` result doesn't say which parameter it is borrowed from", nameSourceHint(ps))
		}
		return
	}
	seen := map[string]bool{}
	for _, s := range st.Sources {
		i := paramNamed(ps, s.Name)
		switch {
		case seen[s.Name]:
			a.reportListedTwice(s)
		case i < 0 && s.Name == "self":
			a.Rep.ErrorWithHint(s.Span, "there is no `self` here to borrow the result from", nameSourceHint(ps))
		case i < 0:
			a.Rep.ErrorWithHint(s.Span, fmt.Sprintf("there is no parameter %q to borrow the result from", s.Name), nameSourceHint(ps))
		case i >= types.MaxParamSet:
			a.Rep.Errorf(s.Span, "a result can only be borrowed from the first %d parameters", types.MaxParamSet)
		case ps[i].Mode == types.ModeOwn && s.Name == "self":
			a.reportOwnSelfResult(s.Span)
		case ps[i].Mode == types.ModeOwn:
			a.Rep.ErrorWithHint(s.Span, fmt.Sprintf("the result is borrowed from %q, but this function takes %q away with `own`", s.Name, s.Name),
				fmt.Sprintf("write `%s: T` or `%s: &T`, or drop `scoped` to give the value away", s.Name, s.Name))
		}
		seen[s.Name] = true
	}
}

func (a *Analyzer) reportListedTwice(s ast.SourceName) {
	a.Rep.Errorf(s.Span, "%q is listed twice", s.Name)
}

// checkKeepers checks the lists of parameters written `scoped(x) own cl()`. params are the last of ps.
func (a *Analyzer) checkKeepers(params []ast.Param, ps []types.FuncParam, hasReceiver bool) {
	off := len(ps) - len(params)
	for i, p := range params {
		st, ok := p.Type.(*ast.ScopedType)
		if !ok || len(st.Sources) == 0 {
			continue
		}
		seen := map[string]bool{}
		for _, s := range st.Sources {
			j := paramNamed(ps, s.Name)
			switch {
			case ps[off+i].Mode != types.ModeOwn:
				a.Rep.ErrorWithHint(s.Span, fmt.Sprintf("%q can't keep a closure that this function only borrows", s.Name),
					fmt.Sprintf("write `scoped(%s) own cl(...)` to let %q keep it, or `scoped cl(...)` to use it during the call only", s.Name, s.Name))
			case seen[s.Name]:
				a.reportListedTwice(s)
			case j < 0 && s.Name == "self":
				a.Rep.Errorf(s.Span, "there is no `self` here to keep the closure")
			case j < 0:
				a.Rep.Errorf(s.Span, "there is no parameter %q to keep the closure", s.Name)
			case j == off+i || ps[j].Scoped:
				a.Rep.Errorf(s.Span, "%q is a `scoped` closure, which can't keep another one", s.Name)
			case ps[j].Mode == types.ModeOwn:
				a.Rep.ErrorWithHint(s.Span, fmt.Sprintf("%q can't keep the closure for the caller: this function takes %q away with `own`", s.Name, s.Name),
					fmt.Sprintf("write `%s: T` or `%s: &T`, or drop the list to use the closure during the call only", s.Name, s.Name))
			case j >= types.MaxParamSet:
				a.Rep.Errorf(s.Span, "only the first %d parameters can keep a closure", types.MaxParamSet)
			}
			seen[s.Name] = true
		}
	}
}

// nameSourceHint shows how to name the parameters that a result can be borrowed from.
func nameSourceHint(ps []types.FuncParam) string {
	var names, numbers []string
	for _, p := range ps {
		if p.Name == "" {
			return "name the parameter, as in `fn(users: [User]) scoped(users) User`"
		}
		if p.Mode == types.ModeOwn || p.Scoped {
			continue
		}
		if t, ok := p.Type.(*types.Primitive); ok && t.IsPlain() {
			numbers = append(numbers, p.Name) // hardly what is meant
		} else {
			names = append(names, p.Name)
		}
	}
	if len(names) == 0 {
		names = numbers
	}
	if len(names) == 0 {
		return "drop `scoped` to give the value away"
	}
	hint := fmt.Sprintf("name the parameter: `scoped(%s) ...`", names[0])
	if len(names) > 1 {
		hint += fmt.Sprintf(", or several: `scoped(%s) ...`", strings.Join(names, ", "))
	}
	return hint
}

// callSource is an argument (or the receiver) that the `scoped` result of a call is borrowed from.
type callSource struct {
	arg  ast.Expr
	mode types.ParamMode
}

// calledSources returns which parameters the result of the call inf is borrowed from, counting a receiver as
// the first of them, and the parameters without the receiver. typeOf gives the type of the called value.
func calledSources(inf *ExprInfo, typeOf func() types.Type) (types.ParamSet, []types.FuncParam) {
	switch {
	case inf == nil:
	case inf.CallKind == CallInterfaceMethod && inf.InterfaceMeth != nil:
		return inf.InterfaceMeth.From, inf.InterfaceMeth.Params
	case inf.CallKind == CallDirectFunc && inf.TargetFunc != nil && inf.TargetFunc.Sig != nil:
		sig := inf.TargetFunc.Sig
		if inf.MethodRecv != nil && len(sig.Params) > 0 {
			return sig.From, sig.Params[1:]
		}
		return sig.From, sig.Params
	case inf.CallKind == CallClosureValue:
		if sig, ok := types.CollView(typeOf()).(*types.Func); ok {
			return sig.From, sig.Params
		}
	}
	return 0, nil
}

// callSources returns what the result of call is borrowed from: nothing if it isn't `scoped`.
func (a *Analyzer) callSources(call *ast.CallExpr, inf *ExprInfo, typeOf func() types.Type) []callSource {
	if inf != nil && inf.Sibling != nil {
		return []callSource{{inf.Sibling, types.ModeRead}}
	}
	from, ps := calledSources(inf, typeOf)
	if from == 0 {
		return nil
	}
	var out []callSource
	off := 0
	if inf.MethodRecv != nil {
		off = 1
		if from.Has(0) {
			out = append(out, callSource{inf.MethodRecv, inf.MethodRecvMode})
		}
	}
	for i, arg := range call.Args {
		if i < len(ps) && from.Has(i+off) {
			out = append(out, callSource{a.stripArg(arg), ps[i].Mode})
		}
	}
	return out
}

func (fc *funcChecker) callSources(call *ast.CallExpr) []callSource {
	return fc.a.callSources(call, fc.a.infoFor(call), func() types.Type {
		if callee := fc.a.resolvedCallee(call); callee != nil {
			return fc.a.infoFor(callee).OwnType()
		}
		return nil
	})
}

// loanSources returns the expressions that a call's lent result belongs to: nothing if it lends nothing.
func (fc *funcChecker) loanSources(call *ast.CallExpr) []callSource {
	if inf := fc.a.infoFor(call); inf != nil && inf.Loan {
		return fc.callSources(call)
	}
	return nil
}

// rootPlace is the part `path` of the variable root.
type rootPlace struct {
	root *Symbol
	path []string
}

// places returns the variables that the place e is in, with the parts of them it is in. There can be
// several only if e is inside what a call lends from more than one argument.
func (fc *funcChecker) places(e ast.Expr) []rootPlace {
	if from := fc.loanInside(e); len(from) > 0 {
		var out []rootPlace
		for _, s := range from {
			out = append(out, fc.places(s.arg)...)
		}
		return out
	}
	if root, path := fc.placePath(e); root != nil {
		return []rootPlace{{root, path}}
	}
	return nil
}

// roots returns the variables that the place e is in.
func (fc *funcChecker) roots(e ast.Expr) []*Symbol {
	if from := fc.loanInside(e); len(from) > 0 {
		var out []*Symbol
		for _, s := range from {
			out = append(out, fc.roots(s.arg)...)
		}
		return out
	}
	if root := fc.rootSymbolOfExpr(e); root != nil {
		return []*Symbol{root}
	}
	return nil
}

// lockRoots returns the variables that an `if`, `match` or loop over the place e keeps from changing: the
// ones it is in, except where it is reached through a plain pointer such as a `Ref[T]`. Then the variable
// can change, since the borrow is of what it pointed at, and the by-field rule says what may happen to
// that (field_rule.go). Calls do lock it, so that no argument changes it before the call uses it.
func (fc *funcChecker) lockRoots(e ast.Expr) []*Symbol {
	if fc.isThroughRef(e) {
		return nil
	}
	if from := fc.loanInside(e); len(from) > 0 {
		var out []*Symbol
		for _, s := range from {
			out = append(out, fc.lockRoots(s.arg)...)
		}
		return out
	}
	if root := fc.rootSymbolOfExpr(e); root != nil {
		return []*Symbol{root}
	}
	return nil
}

// lock keeps syms from changing until the returned function is called.
func (fc *funcChecker) lock(syms []*Symbol) (unlock func()) {
	for _, s := range syms {
		fc.activeBorrows[s]++
	}
	return func() {
		for _, s := range syms {
			fc.activeBorrows[s]--
		}
	}
}

// borrowSources notes what the result of call is borrowed from, once the call is checked. A lent value
// makes the call a place in its sources. Any other `scoped` result, which can be stored, holds them until
// the block ends.
func (fc *funcChecker) borrowSources(call *ast.CallExpr) {
	inf := fc.a.infoFor(call)
	fc.a.curBM.forgetEnd(call)
	if inf.MethodRecv == nil {
		switch inf.CallKind {
		case CallDirectFunc:
			inf.Loan = inf.TargetFunc != nil && inf.TargetFunc.Sig != nil && inf.TargetFunc.Sig.Loan
		case CallClosureValue:
			sig, ok := types.CollView(fc.a.infoFor(fc.a.resolvedCallee(call)).OwnType()).(*types.Func)
			inf.Loan = ok && sig.Loan
		}
	}
	if inf.Type == types.TypeInvalid || inf.Loan || inf.PlaceCall {
		return
	}
	for _, s := range fc.callSources(call) {
		places := fc.places(s.arg)
		if len(places) == 0 && fc.isNew(s.arg) {
			// A temporary is destroyed at the end of the statement, so nothing may depend on it.
			name, hint := fc.callName(call), "bind it to a variable first, for example `let a = ...`, so it lives until the end of the block"
			if inf.Sibling != nil {
				fc.a.Rep.ErrorWithHint(call.Span,
					fmt.Sprintf("%q refers to something in a temporary value, which is destroyed at the end of the statement", name), hint)
				continue
			}
			if isRefTo(call) {
				if at, _ := fc.a.refBase(s.arg); at != nil { // others were reported already
					fc.a.Rep.ErrorWithHint(s.arg.GetSpan(), "cannot take a reference to something in a temporary value, which is destroyed at the end of the statement", hint)
				}
				continue
			}
			if s.arg == inf.MethodRecv {
				fc.a.Rep.ErrorWithHint(call.Span,
					fmt.Sprintf("cannot call `%s` on a temporary value: it is destroyed at the end of the statement while its `scoped` result may still be live", name), hint)
			} else {
				fc.a.Rep.ErrorWithHint(s.arg.GetSpan(),
					fmt.Sprintf("this is a temporary value: it is destroyed at the end of the statement while the `scoped` result of `%s` may still be live", name), hint)
			}
			continue
		}
		if isRefTo(call) && fc.isThroughRef(s.arg) {
			if !fc.a.leadsByFields(s.arg) {
				fc.lendCallDepth[call] = fc.curDepth()
			}
			continue
		}
		for _, p := range places {
			through := fc.isThroughRef(s.arg)
			fc.lend(p.root, p.path, call, s.mode == types.ModeMut, through)
			if s.mode == types.ModeMut && (p.root.BindKind != BindOwned || through) && !fc.a.onlyRefs(inf.OwnType()) {
				fc.a.fieldsTaken = true
			}
		}
	}
}

// isNew reports whether e is a value that nothing else holds, which is destroyed after the statement.
func (fc *funcChecker) isNew(e ast.Expr) bool {
	if at, _ := fc.a.refBase(e); at != nil {
		at = unwrapExprWrappers(at)
		if p := fc.a.infoFor(at).Pointer; p != nil && !p.Steps[0].Type.IsPlain() {
			// What a pointer with a `drop` leads to may go with it.
			_, ok := fc.ownLenders(at)
			return !ok
		}
	}
	_, ok := fc.lenders(e)
	return !ok && !fc.isThroughRef(e)
}

// callName names a call for messages: `.view()` for a method, `pick()` for a function.
func (fc *funcChecker) callName(call *ast.CallExpr) string {
	return fc.a.callName(call, fc.a.infoFor(call))
}

func (a *Analyzer) callName(call *ast.CallExpr, inf *ExprInfo) string {
	name := calleeName(a.resolvedCallee(call))
	if inf.Sibling != nil {
		return name
	}
	if inf.MethodRecv != nil {
		if i := strings.LastIndexByte(name, '.'); i >= 0 {
			name = name[i:]
		}
	}
	return name + "()"
}

// calleeName returns the name that a call calls something by: `pick`, `mod.pick` or `x.get`.
func calleeName(callee ast.Expr) string {
	switch v := unwrapExprWrappers(callee).(type) {
	case *ast.IdentExpr:
		return v.Name
	case *ast.MemberExpr:
		return calleeName(v.Base) + "." + v.Member
	}
	return ""
}

func (sym *Symbol) isParam() bool { return sym.ScopeDepth == 0 && !sym.IsTopLevel }

// sourceDepth is the tether depth of the result of call, which is borrowed from s in the variable root.
// lent is the block that root is lent in for it.
func (fc *funcChecker) sourceDepth(call *ast.CallExpr, s callSource, root *Symbol, lent int) int {
	refs := s.mode == types.ModeRead && fc.a.onlyRefs(fc.a.infoFor(call).OwnType()) && !fc.isThroughRef(s.arg)
	switch {
	case root.isParam() && root.IsLendAnchor && (refs || root.DeclFuncDepth == fc.funcDepth):
		return fc.madeDepth(root) // the function's own result may be borrowed from it
	case refs && (root.isParam() || root.BindKind == BindOwned):
		return fc.madeDepth(root) // the links say how long root has to stay as it is (link_holds.go)
	case isRefTo(call) && root.BindKind != BindOwned && len(root.From) > 0:
		if p := fc.partOfSource(root); p != nil {
			return fc.madeDepth(p) // `for(&x in self.items): func <- &x`
		}
	}
	return lent
}

// partOfSource returns a parameter that this function's result is borrowed from, if the borrowing variable
// sym stands for a part of that or of another such parameter.
func (fc *funcChecker) partOfSource(sym *Symbol) *Symbol {
	if fc.notSource(lender{sym: sym}, map[*Symbol]bool{}) != nil {
		return nil
	}
	for sym != nil && !sym.IsLendAnchor && len(sym.From) > 0 {
		sym = sym.From[0].sym
	}
	return sym
}

// madeDepth is the tether depth of what is made from the variable sym, if nothing but the end of sym
// limits it.
func (fc *funcChecker) madeDepth(sym *Symbol) int {
	if !sym.isParam() {
		if sym.BindKind == BindOwned {
			return sym.ScopeDepth
		}
		return 0
	}
	for _, lf := range fc.lambdaStack {
		if lf.funcDepth == sym.DeclFuncDepth {
			if sym.IsLendAnchor {
				return lf.paramDepth + 1
			}
			return lf.paramDepth + 2
		}
	}
	if sym.IsLendAnchor {
		return 1
	}
	return callerDepth
}

// onlyRefs reports whether a t can borrow, and does so only through pointers such as `Ref[T]`. The links
// (links.go) follow those, wherever they go.
func (a *Analyzer) onlyRefs(t types.Type) bool {
	refs, seen := false, map[string]bool{}
	var ok func(t types.Type) bool
	all := func(ts ...types.Type) bool {
		return !slices.ContainsFunc(ts, func(t types.Type) bool { return !ok(t) })
	}
	ok = func(t types.Type) bool {
		if t == nil || t == types.TypeInvalid || seen[typeKey(t)] {
			return true
		}
		if a.pointerType(t) != nil {
			refs = refs || typeMayHoldArenaRef(t)
			return true
		}
		seen[typeKey(t)] = true
		switch v := types.CollView(t).(type) {
		case *types.Interface, *types.TypeParamVar, *types.SelfPlaceholder:
			return false
		case *types.Func:
			return !v.Closure
		case *types.Ptr:
			return ok(v.Elem)
		case *types.Optional:
			return ok(v.Elem)
		case *types.Vector:
			return ok(v.Elem)
		case *types.StackArray:
			return ok(v.Elem)
		case *types.Set:
			return ok(v.Elem)
		case *types.Map:
			return all(v.Key, v.Value)
		case *types.Distinct:
			return ok(v.Base)
		case *types.Tuple:
			return all(v.Elems...)
		case *types.Enum:
			return !slices.ContainsFunc(v.Variants, func(vr types.EnumVariant) bool { return !ok(vr.Payload) })
		case *types.Struct:
			return !slices.ContainsFunc(v.Fields, func(f types.StructField) bool {
				_, raw := f.Type.(*types.Ptr)
				return raw && v.Borrowing || f.ScopedTo == "" && !ok(f.Type)
			})
		}
		return true
	}
	return ok(t) && refs
}

// followed reports whether the links follow everything that val borrows.
func (fc *funcChecker) followed(val ast.Expr) bool {
	if t, ok := val.(*ast.TupleLit); ok {
		return !slices.ContainsFunc(t.Elems, func(e ast.Expr) bool { return fc.arenaDepthOfExpr(e) > 0 && !fc.followed(e) })
	}
	t := fc.a.infoFor(fc.a.stripArg(val)).OwnType()
	return t != nil && fc.a.onlyRefs(t)
}
