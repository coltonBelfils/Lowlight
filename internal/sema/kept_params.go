package sema

import (
	"fmt"
	"slices"

	"lowlight/internal/ast"
	"lowlight/internal/diag"
	"lowlight/internal/token"
	"lowlight/internal/types"
)

// Borrows kept through closures and interfaces (§7.6).
//
// A function's caller compares its arguments, so that one can't be stored in another that outlives it.
// A closure's captures and the value behind an interface don't show up there. Instead:
//
//   - In a closure body, parameters are tethered to a depth of their own (lambdaFrame.paramDepth), so
//     storing one outside the closure is found like any other escape. It is not an error yet: escape
//     records it as a keptParam.
//   - A closure that keeps a parameter must not be called with a borrow that ends too soon. That is
//     checked where the closure goes: at its calls if it stays in a variable, and at the end of the
//     program check if it is passed to a function, since that function may lend it its own locals
//     (Analyzer.lends) or pass it on.
//   - Closures stored elsewhere (fields, lists, results) can't be followed. They may not keep
//     parameters that are borrows by nature (`Ref[T]`, `scoped` types); closures and
//     interface values they may keep. If one in the program does (Analyzer.storedKeeper), calling a
//     stored closure with such an argument that borrows is an error.

// closureSlot is argument `arg` of the closure in parameter `param` of fn, or of method `method` of
// any value behind ifc.
type closureSlot struct {
	fn     *FuncInstance
	ifc    *types.Interface
	method string
	param  int // the receiver is 0
	arg    int
}

// keptParam is a place in a closure body that keeps one of the closure's parameters.
type keptParam struct {
	span   diag.Span
	params []int
	dest   *Symbol     // what keeps it, if known
	depth  int         // the deepest tether dest may hold
	call   int         // >= 0: dest is a closure parameter that gets it as argument `call`
	only   func() bool // if set, says at the end whether it is really kept
	isFunc bool        // a function used as a value, not a closure
}

// keptCheck reports kept at the end if slot's function lends that argument.
type keptCheck struct {
	slot closureSlot
	kept keptParam
	n    int // how many parameters the closure has
}

type lendEdge struct{ from, to closureSlot }

// storedKeep says that a stored closure with n parameters keeps its parameter arg, if only() holds.
type storedKeep struct {
	n, arg int
	only   func() bool
}

// pendingClosure is a use of a closure that keeps parameters, or of a closure parameter, until
// something that follows the closure claims it.
type pendingClosure struct {
	lit  *LambdaInfo
	slot *closureSlot
	sig  *types.Func
}

// isBorrowType reports whether t holds a borrow by nature, not only through a closure or interface.
func isBorrowType(t types.Type) bool {
	return anyPart(t, map[types.Type]bool{}, func(t types.Type) bool {
		switch v := t.(type) {
		case *types.Struct:
			return v.Borrowing
		case *types.Enum:
			return v.Borrowing
		}
		return false
	})
}

func closureType(t types.Type) *types.Func {
	if f, ok := t.(*types.Func); ok && f.Closure {
		return f
	}
	return nil
}

// tetherParams tethers the parameters of the closure lf to its caller.
func (lf *lambdaFrame) tetherParams(syms []*Symbol, params []types.FuncParam, from types.ParamSet) {
	lf.params, lf.sig, lf.from = syms, params, from
	for i, sym := range syms {
		switch p := params[i]; {
		case p.Scoped:
			sym.ArenaDepth = lf.paramDepth + 1
		case !sendsAway(p) && typeMayHoldArenaRef(p.Type):
			sym.ArenaDepth = lf.paramDepth
		}
	}
}

// frameAt returns the open closure whose caller's values have tether depth d.
func (fc *funcChecker) frameAt(d int) *lambdaFrame {
	for _, lf := range fc.lambdaStack {
		if d == lf.paramDepth || d == lf.paramDepth+1 {
			return lf
		}
	}
	if d == 1 {
		return fc.base
	}
	return nil
}

// depthBelow is arenaDepthOfExpr without tethers of depth `limit` or more.
func (fc *funcChecker) depthBelow(e ast.Expr, limit int) int {
	prev := fc.below
	fc.below = limit
	defer func() { fc.below = prev }()
	return fc.arenaDepthOfExpr(e)
}

// ownDepth is arenaDepthOfExpr without what the closures being checked got from their callers.
func (fc *funcChecker) ownDepth(e ast.Expr) int {
	d := fc.arenaDepthOfExpr(e)
	for lf := fc.frameAt(d); lf != nil; lf = fc.frameAt(d) {
		d = fc.depthBelow(e, lf.paramDepth)
	}
	return d
}

func (fc *funcChecker) cut(d int) int {
	if fc.below > 0 && d >= fc.below {
		return 0
	}
	return d
}

func (sym *Symbol) depthBelow(limit int) int {
	if limit == 0 || sym.ArenaDepth < limit {
		return sym.ArenaDepth
	}
	if sym.OuterDepth < limit {
		return sym.OuterDepth
	}
	return 0
}

// outerDepth is Symbol.OuterDepth for a value e of tether depth ad.
func (fc *funcChecker) outerDepth(e ast.Expr, ad int) int {
	if lf := fc.frameAt(ad); lf != nil {
		return fc.depthBelow(e, lf.paramDepth)
	}
	return 0
}

// setTether gives the new variable sym the tether depth ad of the value e.
func (fc *funcChecker) setTether(sym *Symbol, ad int, e ast.Expr) {
	sym.ArenaDepth, sym.OuterDepth = ad, fc.outerDepth(e, ad)
}

// escape handles storing val, of tether depth ad, in dest, which may only hold tethers up to depth.
// What a closure got from its caller is noted as kept; anything else is reported.
func (fc *funcChecker) escape(val ast.Expr, ad, depth int, dest *Symbol, report func()) {
	fc.escapeKept(val, ad, keptParam{span: val.GetSpan(), dest: dest, depth: depth, call: -1}, report)
}

func (fc *funcChecker) escapeKept(val ast.Expr, ad int, k keptParam, report func()) {
	if ad == callerDepth && (k.depth == 1 || k.dest != nil && k.dest.isParam() && k.dest.DeclFuncDepth == 0) && fc.followed(val) {
		return // a reference made from a parameter, stored in another one: up to the caller (links.go)
	}
	for ad > k.depth {
		lf := fc.frameAt(ad)
		if lf == nil {
			report()
			return
		}
		// What the closure's own parameters may hold is up to its caller, as for any function.
		if k.dest == nil || k.dest.IsTopLevel || k.dest.DeclFuncDepth < lf.funcDepth || k.dest.ScopeDepth > 0 {
			k.params = lf.paramsIn(fc.rootSymbolOfExpr(stripOwn(val)))
			lf.keeps = append(lf.keeps, k)
		}
		ad = fc.depthBelow(val, lf.paramDepth)
	}
}

// paramsIn returns the parameters that a value rooted at sym may come from.
func (lf *lambdaFrame) paramsIn(sym *Symbol) []int {
	if i := slices.Index(lf.params, sym); sym != nil && i >= 0 {
		return []int{i}
	}
	var all []int
	for i, p := range lf.sig {
		if p.Scoped || lf.from.Has(i) || typeMayHoldArenaRef(p.Type) {
			all = append(all, i)
		}
	}
	return all
}

func (a *Analyzer) reportKept(k keptParam, why string) {
	report := func() {
		what := "closure"
		if k.isFunc {
			what = "function"
		}
		a.Rep.ErrorWithHint(k.span, "this "+what+" keeps a value it is called with, but "+why,
			"keep owned data (such as a copy of what it needs) instead")
	}
	if k.only == nil {
		report()
		return
	}
	a.atEnd = append(a.atEnd, func() {
		if k.only() {
			report()
		}
	})
}

const endsTooSoon = "this call can give it a borrow that ends too soon"

// closureUse follows the closure value e: its literal, or the function parameter that brought it.
func (fc *funcChecker) closureUse(e ast.Expr) (use pendingClosure, known bool) {
	if fi := fc.funcValue(e); fi != nil {
		return pendingClosure{lit: fc.funcAsClosure(e, fi)}, true
	}
	switch v := e.(type) {
	case *ast.FuncLit:
		return pendingClosure{lit: fc.a.infoFor(v).Lambda}, true
	case *ast.IdentExpr:
		sym := fc.a.infoFor(v).Sym
		if sym == nil {
			return use, false
		}
		if sym.Lit != nil {
			return pendingClosure{lit: sym.Lit}, true
		}
		if slot, ok := fc.a.closureParams[sym]; ok {
			return pendingClosure{slot: &slot}, true
		}
		// A closure's own closure parameters are checked where it is called.
		return use, sym.IsCallerClosure
	}
	return use, false
}

func stripArg(e ast.Expr) ast.Expr {
	e = stripOwn(e)
	if u, ok := e.(*ast.UnaryExpr); ok && u.Op == token.Amp {
		e = unwrapExprWrappers(u.Operand)
	}
	return e
}

// notePending remembers a closure use until claimClosure.
func (fc *funcChecker) notePending(e ast.Expr, t types.Type) {
	sig, ok := t.(*types.Func)
	if !ok || fc.probing > 0 {
		return
	}
	if use, ok := fc.closureUse(e); ok && (use.slot != nil || use.lit != nil && len(use.lit.Keeps) > 0) {
		if fc.pendingClosures == nil {
			fc.pendingClosures = map[ast.Expr]pendingClosure{}
		}
		use.sig = sig
		fc.pendingClosures[e] = use
	}
}

// nameClosure follows a closure into the new variable sym.
func (fc *funcChecker) nameClosure(sym *Symbol, value ast.Expr) {
	if closureType(sym.Type) == nil || fc.probing > 0 {
		return
	}
	value = stripArg(value)
	use, ok := fc.closureUse(value)
	if !ok {
		return
	}
	delete(fc.pendingClosures, value)
	sym.Lit = use.lit
	if use.slot != nil {
		fc.a.closureParams[sym] = *use.slot
	}
	sym.IsCallerClosure = use.lit == nil && use.slot == nil
}

// forgetClosure stops following the closure in sym, which is being assigned another value.
func (fc *funcChecker) forgetClosure(sym *Symbol, target ast.Expr) {
	if sym == nil || closureType(sym.Type) == nil || fc.probing > 0 {
		return
	}
	fc.notePending(target, sym.Type)
	sym.Lit, sym.IsCallerClosure = nil, false
	delete(fc.a.closureParams, sym)
}

// flushClosures handles closures that went where they can't be followed.
func (fc *funcChecker) flushClosures() {
	var exprs []ast.Expr
	for e := range fc.pendingClosures {
		exprs = append(exprs, e)
	}
	slices.SortFunc(exprs, func(a, b ast.Expr) int { return a.GetSpan().Start.Offset - b.GetSpan().Start.Offset })
	for _, e := range exprs {
		use := fc.pendingClosures[e]
		for i, p := range use.sig.Params {
			if !use.sig.From.Has(i) && !isBorrowType(p.Type) {
				if use.slot != nil {
					use.slot.arg = i
					fc.a.storedSlots[*use.slot] = true
					continue
				}
				for _, k := range use.lit.Keeps {
					if slices.Contains(k.params, i) {
						fc.a.storedKeeps = append(fc.a.storedKeeps, storedKeep{len(use.sig.Params), i, k.only})
					}
				}
				continue
			}
			if use.slot != nil {
				use.slot.arg = i
				fc.a.lends[*use.slot] = true
				continue
			}
			for _, k := range use.lit.Keeps {
				if slices.Contains(k.params, i) {
					fc.keptOrLent(k, "it is stored where the compiler can't see what borrows it is called with")
				}
			}
		}
	}
	fc.pendingClosures = nil
}

func (fc *funcChecker) keptOrLent(k keptParam, why string) {
	if k.call < 0 {
		fc.a.reportKept(k, why)
	} else if slot, ok := fc.a.closureParams[k.dest]; ok {
		slot.arg = k.call
		fc.a.lends[slot] = true
	}
}

// anchoredDepth is the tether depth of what a function can keep of arg. source says that its result is
// borrowed from arg, so it can also keep what it makes from arg.
func (fc *funcChecker) anchoredDepth(arg ast.Expr, source bool) int {
	ad := fc.arenaDepthOfExpr(arg)
	if sym := fc.rootSymbolOfExpr(arg); source && sym != nil {
		ad = max(ad, fc.madeDepth(sym))
	}
	return ad
}

// giveKept checks giving arg, of tether depth ad, to a closure that keeps it as k says.
func (fc *funcChecker) giveKept(k keptParam, arg ast.Expr, ad int) {
	if k.call >= 0 {
		fc.lendTo(k.dest, k.call, arg, ad)
		return
	}
	fc.escapeKept(arg, ad, k, func() { fc.a.reportKept(k, endsTooSoon) })
	if k.only == nil {
		fc.noteStored(k.dest, ad, arg)
	}
}

// lendTo notes that the closure parameter f is called with arg.
func (fc *funcChecker) lendTo(f *Symbol, i int, arg ast.Expr, ad int) {
	slot, ok := fc.a.closureParams[f]
	if !ok {
		return
	}
	slot.arg = i
	fc.escapeKept(arg, ad, keptParam{span: arg.GetSpan(), dest: f, depth: callerDepth, call: i}, func() { fc.a.lends[slot] = true })
}

// followClosures runs after a call: it checks what the called closure may keep, and follows the
// closures among the arguments.
func (fc *funcChecker) followClosures(call *ast.CallExpr) {
	if fc.probing > 0 {
		return
	}
	inf := fc.a.infoFor(call)
	callee := fc.a.resolvedCallee(call)
	if inf.CallKind == CallDirectFunc {
		delete(fc.pendingClosures, callee)
	}
	var params []types.FuncParam
	var from types.ParamSet
	slot, follows := closureSlot{}, true
	off := 0
	if inf.MethodRecv != nil {
		off = 1
	}
	switch {
	case inf.CallKind == CallDirectFunc && inf.TargetFunc != nil:
		slot.fn, params, from = inf.TargetFunc, inf.TargetFunc.Sig.Params, inf.TargetFunc.Sig.From
	case inf.CallKind == CallInterfaceMethod && inf.InterfaceMeth != nil:
		m := inf.InterfaceMeth
		t := fc.a.infoFor(inf.MethodRecv).Type
		if o, ok := t.(*types.Optional); ok {
			t = o.Elem
		}
		t = fc.a.followed(t)
		slot.ifc, _ = t.(*types.Interface)
		if slot.ifc == nil {
			return
		}
		slot.method = m.Name
		params, from = append([]types.FuncParam{{Mode: m.RecvMode}}, m.Params...), m.From
		if m.RecvMode == types.ModeRead {
			fc.checkInterfaceKeeps(slot.ifc, inf.MethodRecv, m, call.Args)
		}
	case inf.CallKind == CallClosureValue:
		sig, ok := fc.a.infoFor(callee).Type.(*types.Func)
		if !ok {
			return
		}
		params, from, follows = sig.Params, sig.From, false
		fc.checkClosureKeeps(callee, sig, call.Args)
	default:
		return
	}
	if len(params) != len(call.Args)+off {
		return
	}
	if follows {
		if recv := inf.MethodRecv; recv != nil {
			p := params[0]
			if slot.fn != nil {
				p = recvParam(p)
			}
			fc.checkGlobalKeep(slot, p, from.Has(0), recv)
		}
		for i, arg := range call.Args {
			at := slot
			at.param = i + off
			fc.checkGlobalKeep(at, params[i+off], from.Has(i+off), arg)
		}
	}

	for i, arg := range call.Args {
		e := stripArg(arg)
		sig := closureType(fc.a.infoFor(e).Type)
		if fc.funcValue(e) != nil {
			sig = closureType(params[i+off].Type)
		}
		if sig == nil {
			continue
		}
		use, known := fc.closureUse(e)
		delete(fc.pendingClosures, e)
		slot.param = i + off
		for j, p := range sig.Params {
			if !p.Scoped && !sig.From.Has(j) && !typeMayHoldArenaRef(p.Type) {
				continue
			}
			at := slot
			at.arg = j
			switch {
			case use.slot != nil:
				to := *use.slot
				to.arg = j
				if follows {
					fc.a.lendEdges = append(fc.a.lendEdges, lendEdge{at, to})
				} else {
					fc.a.lends[to] = true
				}
			case use.lit != nil:
				for _, k := range use.lit.Keeps {
					if !slices.Contains(k.params, j) {
						continue
					}
					if !follows {
						if fc.unsafeDepth == 0 {
							fc.keptOrLent(k, "it is passed to a function the compiler can't see, which may call it with a short-lived borrow")
						}
						continue
					}
					if k.call < 0 {
						fc.a.keptChecks = append(fc.a.keptChecks, keptCheck{at, k, len(sig.Params)})
					} else if to, ok := fc.a.closureParams[k.dest]; ok {
						to.arg = k.call
						// If the closure is stored, whoever calls it may reach `to`.
						fc.a.keptChecks = append(fc.a.keptChecks, keptCheck{at, keptParam{call: k.call}, len(sig.Params)})
						fc.a.lendEdges = append(fc.a.lendEdges, lendEdge{at, to})
					}
					// The function may also call it with what the other arguments hold.
					if inf.MethodRecv != nil {
						fc.giveKept(k, inf.MethodRecv, fc.anchoredDepth(inf.MethodRecv, from.Has(0)))
					}
					for o, other := range call.Args {
						if op := params[o+off]; o != i && (!op.Scoped || returnsBorrowing(op.Type)) {
							fc.giveKept(k, other, fc.anchoredDepth(other, from.Has(o+off)))
						}
					}
				}
			case !known && follows && !isBorrowType(p.Type):
				fc.a.keptChecks = append(fc.a.keptChecks, keptCheck{at, keptParam{span: arg.GetSpan(), call: -1, only: fc.a.storedKeeper(sig, j)}, 0})
			}
		}
	}
}

// checkClosureKeeps checks calling the closure value callee.
func (fc *funcChecker) checkClosureKeeps(callee ast.Expr, sig *types.Func, args []ast.Expr) {
	callee = stripArg(callee)
	use, known := fc.closureUse(callee)
	delete(fc.pendingClosures, callee)
	if !sig.Closure || len(args) != len(sig.Params) {
		return
	}
	for i, arg := range args {
		p := sig.Params[i]
		ad := fc.anchoredDepth(arg, sig.From.Has(i))
		switch {
		case ad == 0:
		case use.lit != nil:
			for _, k := range use.lit.Keeps {
				if slices.Contains(k.params, i) && fc.unsafeDepth == 0 {
					fc.giveKept(k, arg, ad)
				}
			}
		case use.slot != nil:
			fc.lendTo(fc.a.infoFor(callee).Sym, i, arg, ad)
		case known:
			// A closure's own closure parameter. A value from a closure inside it may be kept there.
			if sym := fc.a.infoFor(callee).Sym; sym != nil && sym.DeclFuncDepth < fc.funcDepth {
				if lf := fc.frameAt(ad); lf != nil && sym.DeclFuncDepth < lf.funcDepth {
					fc.escape(arg, ad, lf.paramDepth-1, sym, func() {})
				}
			}
		case fc.unsafeDepth == 0 && !p.Scoped && !sig.From.Has(i) && !isBorrowType(p.Type):
			a, only := fc.a, fc.a.storedKeeper(sig, i)
			fc.escapeKept(arg, ad, keptParam{span: arg.GetSpan(), call: -1, only: only}, func() {
				a.atEnd = append(a.atEnd, func() {
					if only() {
						a.Rep.ErrorWithHint(arg.GetSpan(), "this value holds a borrow, but the closure being called is stored elsewhere and may keep it",
							"pass a value that owns its data, or take the closure as a parameter of this function")
					}
				})
			})
		}
	}
}

// checkInterfaceKeeps checks the arguments of a read-only interface method: a value behind the
// interface may keep them in a cell, or behind a reference it holds.
func (fc *funcChecker) checkInterfaceKeeps(ifc *types.Interface, recv ast.Expr, m *types.InterfaceMethod, args []ast.Expr) {
	params := m.Params
	if fc.unsafeDepth > 0 || len(params) != len(args) {
		return
	}
	root, recvAd := fc.storeRoot(recv), fc.arenaDepthOfExpr(recv)
	for i, arg := range args {
		ad := fc.anchoredDepth(arg, m.From.Has(i+1))
		if ad == 0 || params[i].Scoped && !returnsBorrowing(params[i].Type) {
			continue
		}
		depth, outlives := 0, func() bool { return fc.a.anyBehind(ifc, holdsCellOfBorrowing) }
		if root != nil {
			depth = root.ScopeDepth
		} else if recvAd > 0 {
			depth = recvAd
		}
		check := func(depth int, dest *Symbol, only func() bool) {
			fc.escapeKept(arg, ad, keptParam{span: arg.GetSpan(), dest: dest, depth: depth, call: -1, only: only}, func() {
				fc.a.atEnd = append(fc.a.atEnd, func() {
					if only() {
						fc.a.Rep.ErrorWithHint(arg.GetSpan(),
							fmt.Sprintf("this value holds a borrow, but a type used as %s can keep it after the borrow ends", ifc),
							"pass owned data, or call the method on the concrete type")
					}
				})
			})
		}
		check(depth, root, outlives)
		check(0, root, func() bool { return fc.a.anyBehind(ifc, fc.a.sharesBorrowSlot) })
		if recvAd > 0 && recvAd < ad {
			check(recvAd, root, func() bool { return fc.a.anyBehind(ifc, fc.a.storesBehind) })
		}
	}
}

// behind returns the vtables of values used as ifc, including through another interface.
func (a *Analyzer) behind(ifc *types.Interface) []*VTableImpl {
	var out []*VTableImpl
	seen := map[string]bool{}
	var add func(ifc *types.Interface)
	add = func(ifc *types.Interface) {
		name := ifc.BaseIface().Mangled()
		if seen[name] {
			return
		}
		seen[name] = true
		for _, vt := range a.boxed {
			if vt.Iface.BaseIface().Mangled() != name {
				continue
			}
			if from, ok := vt.Concrete.(*types.Interface); ok {
				add(from)
			} else {
				out = append(out, vt)
			}
		}
	}
	add(ifc)
	return out
}

// anyBehind reports whether a value of a type with property f is used as ifc.
func (a *Analyzer) anyBehind(ifc *types.Interface, f func(types.Type) bool) bool {
	return slices.ContainsFunc(a.behind(ifc), func(vt *VTableImpl) bool { return f(vt.Concrete) })
}

// storedKeeper returns a function that says, at the end, whether a stored closure that could have
// type sig keeps its parameter arg.
func (a *Analyzer) storedKeeper(sig *types.Func, arg int) func() bool {
	n := len(sig.Params)
	return func() bool {
		return slices.ContainsFunc(a.storedKeeps, func(k storedKeep) bool {
			return k.n == n && k.arg == arg && (k.only == nil || k.only())
		})
	}
}

// slotIn reports whether slot's function, or a method behind its interface, is in set: a.lends if it
// may call its closure with a borrow of its own, a.storedSlots if it stores the closure.
func (a *Analyzer) slotIn(set map[closureSlot]bool, slot closureSlot) bool {
	if slot.fn != nil {
		if slot.param >= len(slot.fn.Sig.Params) {
			return false
		}
		sig := closureType(slot.fn.Sig.Params[slot.param].Type)
		// `?cl(...)` and the like are not followed, so they count as stored.
		return set[slot] || sig == nil
	}
	for _, vt := range a.behind(slot.ifc) {
		for _, m := range vt.Methods {
			if m != nil && m.IsMethod && baseName(m.Name) == slot.method &&
				a.slotIn(set, closureSlot{fn: m, param: slot.param, arg: slot.arg}) {
				return true
			}
		}
	}
	return false
}

func baseName(method string) string {
	for i := len(method) - 1; i >= 0; i-- {
		if method[i] == '.' {
			return method[i+1:]
		}
	}
	return method
}

// checkKeptParams runs once every function body is checked.
func (a *Analyzer) checkKeptParams() {
	for changed := true; changed; {
		changed = false
		for _, e := range a.lendEdges {
			if !a.lends[e.to] && a.slotIn(a.lends, e.from) {
				a.lends[e.to], changed = true, true
			}
			if !a.storedSlots[e.to] && a.slotIn(a.storedSlots, e.from) {
				a.storedSlots[e.to], changed = true, true
			}
		}
	}
	for _, c := range a.keptChecks {
		if a.slotIn(a.storedSlots, c.slot) {
			a.storedKeeps = append(a.storedKeeps, storedKeep{c.n, c.slot.arg, c.kept.only})
		}
	}
	a.findGlobalKeeps()
	start := a.Rep.Len()
	a.checkImplicitGlobalKeeps()
	for _, c := range a.keptChecks {
		if c.kept.call < 0 && a.slotIn(a.lends, c.slot) {
			name := c.slot.method
			if c.slot.fn != nil {
				name = c.slot.fn.Name
			}
			a.reportKept(c.kept, fmt.Sprintf("%q may call it with a borrow of its own that ends first", name))
		}
	}
	for i := 0; i < len(a.atEnd); i++ {
		a.atEnd[i]()
	}
	// Loops and closures may have been checked more than once.
	a.Rep.DropRepeatsSince(start)
}
