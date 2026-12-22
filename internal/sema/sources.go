package sema

import (
	"fmt"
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
	if len(st.Sources) > 0 {
		return from
	}
	for i, p := range ps {
		if p.Pin {
			from = from.With(i)
		}
	}
	if from == 0 && hasReceiver {
		from = from.With(0)
	}
	return from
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
	recv := types.FuncParam{Name: "self", Mode: recvModeToParamMode(m.RecvMode), Pin: m.RecvPin}
	return append([]types.FuncParam{recv}, ps...)
}

func interfaceResultSources(m ast.InterfaceMethod, ps []types.FuncParam) types.ParamSet {
	return resultSources(m.Ret, withReceiver(m, ps), true)
}

// scopedResult writes ret as the `scoped` result of a function that borrows it from the given parameters.
// recv is 1 if the first of them is a receiver, which params leaves out, and otherwise 0. A parameter
// without a name gets one.
func scopedResult(from types.ParamSet, recv int, params []ast.Param, ret ast.TypeExpr, span diag.Span) ast.TypeExpr {
	if from == 0 || ret == nil {
		return ret
	}
	st := &ast.ScopedType{Elem: ret, Span: span}
	if recv == 1 && from == types.ParamSet(0).With(0) {
		return st
	}
	if recv == 1 && from.Has(0) {
		st.Sources = append(st.Sources, ast.SourceName{Name: "self", Span: span})
	}
	for i := range params {
		if !from.Has(i + recv) {
			continue
		}
		if params[i].Name == "" {
			params[i].Name = fmt.Sprintf("p%d", i)
			if isOptionalSyntax(params[i].Type) {
				params[i].Name += "?"
				params[i].IsOptName = true
			}
		}
		st.Sources = append(st.Sources, ast.SourceName{Name: params[i].Name, Span: span})
	}
	return st
}

func isOptionalSyntax(te ast.TypeExpr) bool {
	switch v := te.(type) {
	case *ast.OptionalType:
		return true
	case *ast.OwnType:
		return isOptionalSyntax(v.Elem)
	case *ast.MutBorrowType:
		return isOptionalSyntax(v.Elem)
	case *ast.PinType:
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
		case hasPinParam(ps):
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
			a.Rep.Errorf(s.Span, "%q is listed twice", s.Name)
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

// nameSourceHint shows how to name the parameters that a result can be borrowed from.
func nameSourceHint(ps []types.FuncParam) string {
	var names []string
	for _, p := range ps {
		if p.Name == "" {
			return "name the parameter, as in `fn(users: [User]) scoped(users) User`"
		}
		if p.Mode != types.ModeOwn && !p.Scoped {
			names = append(names, p.Name)
		}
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
	pin  bool
}

// callSources returns what the result of call is borrowed from: nothing if it isn't `scoped`. typeOf
// gives the type of the called value.
func callSources(call *ast.CallExpr, inf *ExprInfo, typeOf func() types.Type) []callSource {
	var from types.ParamSet
	var ps []types.FuncParam
	recvPin := false
	switch {
	case inf == nil:
		return nil
	case inf.CallKind == CallInterfaceMethod && inf.InterfaceMeth != nil:
		from, ps, recvPin = inf.InterfaceMeth.From, inf.InterfaceMeth.Params, inf.InterfaceMeth.RecvPin
	case inf.CallKind == CallDirectFunc && inf.TargetFunc != nil && inf.TargetFunc.Sig != nil:
		from, ps = inf.TargetFunc.Sig.From, inf.TargetFunc.Sig.Params
		if inf.MethodRecv != nil && len(ps) > 0 {
			ps, recvPin = ps[1:], ps[0].Pin
		}
	case inf.CallKind == CallClosureValue:
		if sig, ok := types.CollView(typeOf()).(*types.Func); ok {
			from, ps = sig.From, sig.Params
		}
	}
	if from == 0 {
		return nil
	}
	var out []callSource
	off := 0
	if inf.MethodRecv != nil {
		off = 1
		if from.Has(0) {
			out = append(out, callSource{inf.MethodRecv, inf.MethodRecvMode, recvPin})
		}
	}
	for i, arg := range call.Args {
		if i < len(ps) && from.Has(i+off) {
			out = append(out, callSource{stripArg(arg), ps[i].Mode, ps[i].Pin})
		}
	}
	return out
}

func (fc *funcChecker) callSources(call *ast.CallExpr) []callSource {
	return callSources(call, fc.a.infoFor(call), func() types.Type {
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
	if inf.MethodRecv == nil {
		switch inf.CallKind {
		case CallDirectFunc:
			inf.Loan = inf.TargetFunc != nil && inf.TargetFunc.Sig != nil && inf.TargetFunc.Sig.Loan
		case CallClosureValue:
			sig, ok := types.CollView(fc.a.infoFor(fc.a.resolvedCallee(call)).OwnType()).(*types.Func)
			inf.Loan = ok && sig.Loan
		}
	}
	if inf.Type == types.TypeInvalid || inf.Loan {
		return
	}
	for _, s := range fc.callSources(call) {
		if s.pin {
			continue // checkPinReceiverRules, applyPin
		}
		places := fc.places(s.arg)
		if len(places) == 0 && fc.isNew(s.arg) {
			// A temporary is destroyed at the end of the statement, so nothing may depend on it.
			name, hint := fc.callName(call), "bind it to a variable first, for example `let a = ...`, so it lives until the end of the block"
			if s.arg == inf.MethodRecv {
				fc.a.Rep.ErrorWithHint(call.Span,
					fmt.Sprintf("cannot call `%s` on a temporary value: it is destroyed at the end of the statement while its `scoped` result may still be live", name), hint)
			} else {
				fc.a.Rep.ErrorWithHint(s.arg.GetSpan(),
					fmt.Sprintf("this is a temporary value: it is destroyed at the end of the statement while the `scoped` result of `%s` may still be live", name), hint)
			}
			continue
		}
		for _, p := range places {
			fc.lend(p.root, p.path, call, s.mode == types.ModeMut, fc.callName(call))
		}
	}
}

// isNew reports whether e is a value that nothing else holds, which is destroyed after the statement.
func (fc *funcChecker) isNew(e ast.Expr) bool {
	_, ok := fc.lenders(e)
	return !ok && !fc.isThroughRef(e)
}

// callName names a call for messages: `.view()` for a method, `pick()` for a function.
func (fc *funcChecker) callName(call *ast.CallExpr) string {
	name := calleeName(fc.a.resolvedCallee(call))
	if fc.a.infoFor(call).MethodRecv != nil {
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
