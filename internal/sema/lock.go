package sema

import (
	"fmt"
	"path/filepath"
	"strings"

	"lowlight/internal/ast"
	"lowlight/internal/diag"
	"lowlight/internal/types"
)

// LockInfo describes a checked `lock` expression. Acquire and Release are calls the checker builds on
// Subject, a hidden variable that borrows the lock, so the lock expression is evaluated once.
type LockInfo struct {
	Subject *Symbol
	Var     *Symbol
	Acquire *ast.CallExpr // returns a pointer to the guarded value
	Release *ast.CallExpr

	// With `when`: Wait's argument is WaitNanos, which lowering sets before each call. With `timeout`,
	// TimeoutNanos is the timeout in nanoseconds, read from the hidden variable Timeout.
	Wait         *ast.CallExpr
	WaitNanos    *Symbol
	Timeout      *Symbol
	TimeoutNanos *ast.CallExpr
}

// heldLock is a place locked by an enclosing `lock`.
type heldLock struct {
	root      *Symbol
	path      []string
	funcDepth int
}

// claimsLockable reports whether t, or what it refers to, is marked `@unsafe_guarantee(Lockable)`.
func claimsLockable(t types.Type) bool {
	var attrs []types.Attribute
	switch v := types.Rep(t).(type) {
	case *types.Ref:
		return claimsLockable(v.Elem)
	case *types.Struct:
		attrs = v.Attributes
	case *types.Enum:
		attrs = v.Attributes
	case *types.Distinct:
		attrs = v.Attributes
	}
	for _, at := range attrs {
		if at.Name != "unsafe_guarantee" {
			continue
		}
		for _, arg := range at.Args {
			if arg == "Lockable" {
				return true
			}
		}
	}
	return false
}

// isLockInterface reports whether ifc is an instance of `Lockable[T]`, `SharedLockable[T]`, or
// `Waitable[T]`.
func (a *Analyzer) isLockInterface(ifc *types.Interface) bool {
	ifc = ifc.BaseIface()
	for _, tmpl := range []*GenericInterfaceTemplate{a.Prog.GenIfaceLockable, a.Prog.GenIfaceSharedLock, a.Prog.GenIfaceWaitable} {
		if tmpl != nil && a.Prog.TypeSpans[ifc] == tmpl.Decl.Span && strings.HasPrefix(ifc.Name, tmpl.Decl.Name+"[") {
			return true
		}
	}
	return false
}

func isLockHook(name string) bool {
	switch name {
	case "acquire", "release", "acquire_shared", "release_shared", "wait":
		return true
	}
	return false
}

// lockHooks returns the type guarded by t's acquire/release pair, or nil if t has no such methods.
func (a *Analyzer) lockHooks(t types.Type, acquire, release string) types.Type {
	if r, ok := t.(*types.Ref); ok {
		t = r.Elem
	}
	hook := func(name string) types.Type {
		if ifc, ok := t.(*types.Interface); ok {
			for _, m := range ifc.BaseIface().Methods {
				if m.Name == name {
					return m.Ret
				}
			}
			return nil
		}
		fi := a.LookupMethod(t, name, nil, diag.Span{})
		if fi == nil || fi.IsStaticAssoc || len(fi.Sig.Params) != 1 || fi.Sig.Params[0].Mode != types.ModeRead ||
			fi.Sig.Params[0].Pin || fi.Sig.ScopedRet {
			return nil
		}
		return a.ensureFuncRetResolved(fi, diag.Span{})
	}
	p, ok := hook(acquire).(*types.Ptr)
	if !ok || hook(release) != types.TypeVoid {
		return nil
	}
	return p.Elem
}

// checkLockHookUse rejects calling a lock's hooks outside `lock` and the lock type's package.
func (fc *funcChecker) checkLockHookUse(fi *FuncInstance, span diag.Span) {
	if fc.inLockHook || fi.IsStaticAssoc || fi.Sig == nil || len(fi.Sig.Params) == 0 || fi.Mod == nil {
		return
	}
	name := fi.Name[strings.LastIndex(fi.Name, ".")+1:]
	if isLockHook(name) && claimsLockable(fi.Sig.Params[0].Type) && !fc.a.SamePackage(fc.mod, fi.Mod) {
		fc.reportLockHook(name, span)
	}
}

func (fc *funcChecker) reportLockHook(name string, span diag.Span) {
	fc.a.Rep.ErrorWithHint(span,
		fmt.Sprintf("`%s` can only be called by `lock` and inside the lock type's own package", name),
		"write `lock(&v in m): ...`, which always releases the lock")
}

// canWait reports whether t has the `wait` hook. Interface values never do: no lock interface has
// both `acquire` and `wait`.
func (a *Analyzer) canWait(t types.Type) bool {
	if r, ok := t.(*types.Ref); ok {
		t = r.Elem
	}
	if _, ok := t.(*types.Interface); ok {
		return false
	}
	fi := a.LookupMethod(t, "wait", nil, diag.Span{})
	return fi != nil && !fi.IsStaticAssoc && len(fi.Sig.Params) == 2 &&
		fi.Sig.Params[0].Mode == types.ModeRead && !fi.Sig.Params[0].Pin &&
		fi.Sig.Params[1].Type == types.TypeInt && a.ensureFuncRetResolved(fi, diag.Span{}) == types.TypeBool
}

// warnLockCond warns that the `when` condition being checked, if any, depends on more than the
// locked value: such state can change without a release, so nothing would check the condition again.
func (fc *funcChecker) warnLockCond(what string, span diag.Span) {
	if !fc.inLockCond || fc.inLockHook || fc.probing > 0 {
		return
	}
	fc.a.Rep.Report(diag.Diagnostic{
		Severity: diag.Warning,
		Span:     span,
		Message:  fmt.Sprintf("this `when` condition uses %s, but is checked again only when the lock is released", what),
		Hint:     "test only the locked value; use `timeout(d)` to stop waiting after a while",
	})
}

// checkStdInLockCond warns when a `when` condition calls std code whose answer can change without a
// release.
func (fc *funcChecker) checkStdInLockCond(fi *FuncInstance, span diag.Span) {
	if !fc.inLockCond || fi.Mod == nil || fi.Mod.Pkg == nil {
		return
	}
	name := fi.Name[strings.LastIndex(fi.Name, ".")+1:]
	switch fi.Mod.Pkg.ID {
	case "std/time":
		if strings.HasPrefix(name, "now") || strings.HasPrefix(name, "elapsed") {
			fc.warnLockCond("a clock", span)
		}
	case "std/sync":
		if strings.HasPrefix(fi.Name, "Atomic[") {
			fc.warnLockCond("an atomic", span)
		} else if strings.HasPrefix(fi.Name, "CancelToken.") {
			fc.warnLockCond("a cancel token", span)
		}
	case "std/channel", "std/select":
		fc.warnLockCond("a channel", span)
	}
}

// checkLockTimeout checks le's timeout, which is evaluated once, before the lock is taken.
func (fc *funcChecker) checkLockTimeout(le *ast.LockExpr) types.Type {
	ty := fc.checkExpr(le.Timeout, true)
	if ty == types.TypeInvalid || ty == types.TypeNever {
		return types.TypeInvalid
	}
	if st, ok := ty.(*types.Struct); ok && st.Name == "Duration" {
		if pkg := fc.a.Prog.PackageByID["std/time"]; pkg != nil && filepath.Dir(fc.a.Prog.TypeSpans[st].Start.File) == pkg.Dir {
			return ty
		}
	}
	fc.a.Rep.ErrorWithHint(le.Timeout.GetSpan(), fmt.Sprintf("`timeout` expects a `time.Duration`, got %s", ty),
		"import \"std/time\" and write, for example, `timeout(time.Duration.from_secs(1.0))`")
	return types.TypeInvalid
}

// checkLockCond checks le's `when` condition, which may run many times and only reads v.
func (fc *funcChecker) checkLockCond(le *ast.LockExpr, v *Symbol) {
	isBind, kind, prev := v.IsBind, v.BindKind, fc.inLockCond
	v.IsBind, v.BindKind, fc.inLockCond = true, BindReadBorrow, true
	loop := fc.openLoop()
	before := fc.cloneMoves()
	depth := fc.curDepth()
	fc.pushScope()
	ty := fc.checkExprExpect(le.When, types.TypeBool, true)
	fc.popScope()
	if ty != types.TypeInvalid && ty != types.TypeNever && !ty.Equals(types.TypeBool) {
		fc.a.reportTruthiness(le.When, ty, "`when`")
	}
	for sym, state := range before {
		if sym.ScopeDepth <= depth && state == MoveAlive && fc.moves[sym] != MoveAlive {
			fc.a.Rep.ErrorWithHint(le.When.GetSpan(),
				fmt.Sprintf("variable %q is moved in a `when` condition, which may run more than once", sym.Name),
				"borrow the variable or `.copy()` it instead of moving")
		}
	}
	fc.checkLoopCarried(loop, ty != types.TypeNever)
	v.IsBind, v.BindKind, fc.inLockCond = isBind, kind, prev
}

// checkLockExpr checks `lock([&]v in m) [when(cond) [timeout(d)]]: body` (§21.5).
func (fc *funcChecker) checkLockExpr(le *ast.LockExpr, expected types.Type, needValue bool) types.Type {
	inf := fc.a.infoFor(le)
	allowVoid := fc.inferVoidOrValue
	fc.inferVoidOrValue = false
	if fc.inConstContext() {
		fc.recordConstViolation(le.Span, "`lock` can't run at compile time", "", nil)
	}
	fc.warnLockCond("another lock", le.Span)

	subjTy := fc.checkExpr(le.Subject, true)
	fc.markViewIfApplicable(le.Subject, subjTy)
	elem, acquire, release := fc.resolveLock(le, subjTy)
	fc.a.checkOptionalIdentRule(le.Var, le.VarIsOpt, elem, le.VarSpan, "`lock` variable")
	root, path := fc.placePath(le.Subject)
	id := fc.a.allocTargetID()
	outerDepth := fc.curDepth()
	arenaDepth := fc.arenaDepthOfExpr(le.Subject)
	fc.pushScope()
	declare := func(name, cname string, ty types.Type, mut bool) *Symbol {
		sym := &Symbol{
			Name:          name,
			CName:         fmt.Sprintf("%s_lock_%d", types.SanitizeCIdent(cname), id),
			Type:          ty,
			IsBind:        !mut,
			BindKind:      BindReadBorrow,
			ScopeDepth:    fc.curDepth(),
			ArenaDepth:    arenaDepth,
			DeclFuncDepth: fc.funcDepth,
			Span:          le.VarSpan,
		}
		if mut {
			sym.BindKind = BindMutBorrow
		}
		fc.scopes[len(fc.scopes)-1].vars[name] = sym
		fc.moves[sym] = MoveAlive
		return sym
	}
	if root != nil {
		fc.addLend(root, lendState{path: path, depth: fc.curDepth(), binding: le.Var})
	}
	timeoutTy := types.Type(types.TypeInvalid)
	if le.Timeout != nil {
		timeoutTy = fc.checkLockTimeout(le)
	}
	if root != nil {
		fc.checkDoubleLock(le, root, path)
		fc.heldLocks = append(fc.heldLocks, heldLock{root, path, fc.funcDepth})
		defer func() { fc.heldLocks = fc.heldLocks[:len(fc.heldLocks)-1] }()
	}
	var v *Symbol
	if elem != types.TypeInvalid {
		li := &LockInfo{Subject: declare("lock subject", "held", subjTy, false)}
		callOn := func(base *Symbol, name string, span diag.Span, args ...ast.Expr) *ast.CallExpr {
			call := &ast.CallExpr{
				Callee: &ast.MemberExpr{Base: &ast.IdentExpr{Name: base.Name, Span: span}, Member: name, Span: span},
				Args:   args,
				Span:   span,
			}
			prev := fc.inLockHook
			fc.inLockHook = true
			fc.checkExpr(call, true)
			fc.inLockHook = prev
			return call
		}
		span := le.Subject.GetSpan()
		li.Acquire, li.Release = callOn(li.Subject, acquire, span), callOn(li.Subject, release, span)
		if le.When != nil {
			li.WaitNanos = declare("lock wait", "wait", types.TypeInt, false)
			li.Wait = callOn(li.Subject, "wait", span, &ast.IdentExpr{Name: li.WaitNanos.Name, Span: span})
		}
		if timeoutTy != types.TypeInvalid {
			li.Timeout = declare("lock timeout", "timeout", timeoutTy, false)
			li.TimeoutNanos = callOn(li.Timeout, "to_nanos", le.Timeout.GetSpan())
		}
		fc.a.curBM.Locks[le] = li
		v = declare(le.Var, le.Var, elem, le.VarMut)
		li.Var = v
	} else {
		v = declare(le.Var, le.Var, elem, le.VarMut)
	}
	if le.VarMut {
		v.Origin = root
	}
	if le.When != nil {
		fc.checkLockCond(le, v)
	}

	beforeBody := fc.moves
	if le.Timeout != nil {
		beforeBody = fc.cloneMoves()
	}
	ty := fc.checkLockBody(le, expected, needValue, allowVoid)
	if le.Timeout != nil {
		// The body may not run, as in an `if` without `else`.
		if fc.a.infoFor(le.Body).Type == types.TypeNever {
			fc.moves = beforeBody
		} else {
			fc.moves = mergeMoveMaps(beforeBody, fc.moves)
		}
	}
	if needValue && ty != types.TypeVoid && ty != types.TypeNever {
		ad := fc.arenaDepthOfExpr(le.Body)
		if ad > outerDepth {
			fc.a.Rep.Errorf(le.Body.GetSpan(), "value tied to an anchor (a `ref[T]` or `scoped` result) cannot escape the `lock` body")
		}
		inf.YieldArenaDepth = ad
		if typeMayHoldArenaRef(ty) || ad > 0 {
			fc.lowerPinnedArenasTo(outerDepth)
		}
	}
	fc.popScope()
	inf.Type = ty
	return ty
}

// checkLockBody checks le's body and returns the type of the whole expression: with `timeout`, the
// body's type made optional.
func (fc *funcChecker) checkLockBody(le *ast.LockExpr, expected types.Type, needValue, allowVoid bool) types.Type {
	if !needValue {
		if fc.checkVoidOrDiscardedBody(le.Body) == types.TypeNever && le.Timeout == nil {
			return types.TypeNever
		}
		return types.TypeVoid
	}
	if expected == types.TypeVoid || expected == types.TypeInvalid {
		expected = nil
	}
	var ty types.Type
	if allowVoid && expected == nil {
		ty = fc.checkInferOrValue(le.Body, nil)
	} else {
		ty = fc.checkExprExpect(le.Body, expected, true)
	}
	switch {
	case ty == types.TypeVoid:
		if !allowVoid || expected != nil {
			fc.a.Rep.Errorf(le.Body.GetSpan(), "`lock` used as a value must have a body that evaluates to a value")
			return types.TypeInvalid
		}
	case ty == types.TypeInvalid:
	case ty == types.TypeNever:
		if le.Timeout == nil {
			return ty
		}
		if allowVoid && expected == nil {
			return types.TypeVoid
		}
		if _, ok := expected.(*types.Optional); ok {
			return expected
		}
		fc.a.Rep.Errorf(le.Body.GetSpan(), "`lock` used as a value must have a body that evaluates to a value")
		return types.TypeInvalid
	case expected != nil:
		fc.verifyAssignable(ty, expected, le.Body, le.Body.GetSpan(), "`lock` body")
		fc.consumeValue(le.Body, expected, false)
		ty = expected
	default:
		fc.consumeValue(le.Body, ty, false)
	}
	if le.Timeout != nil && ty != types.TypeVoid && ty != types.TypeInvalid {
		return types.NewOptional(ty)
	}
	return ty
}

// resolveLock returns the type le's lock guards and the hooks to call, or TypeInvalid after
// reporting why the value can't be locked this way.
func (fc *funcChecker) resolveLock(le *ast.LockExpr, t types.Type) (elem types.Type, acquire, release string) {
	if t == types.TypeInvalid || t == types.TypeNever {
		return types.TypeInvalid, "", ""
	}
	exclusive := fc.a.lockHooks(t, "acquire", "release")
	shared := fc.a.lockHooks(t, "acquire_shared", "release_shared")
	span := le.Subject.GetSpan()
	ifc, isIfc := t.(*types.Interface)
	switch {
	case exclusive == nil && shared == nil || isIfc && !fc.a.isLockInterface(ifc):
		fc.a.Rep.ErrorWithHint(span, fmt.Sprintf("cannot lock a value of type %s: it does not implement `Lockable[T]`", t),
			"a lock type has `acquire: fn(self) ptr[T]` and `release: fn(self)` methods and is marked `@unsafe_guarantee(Lockable)`")
	case !isIfc && !claimsLockable(t):
		fc.a.Rep.ErrorWithHint(span, fmt.Sprintf("cannot lock a value of type %s: the type does not promise that its methods lock", t),
			"if they do, add `@unsafe_guarantee(Lockable)` to the type")
	case !le.VarMut && shared != nil && le.When == nil:
		return shared, "acquire_shared", "release_shared"
	case exclusive == nil:
		fc.a.Rep.ErrorWithHint(span, fmt.Sprintf("cannot lock a value of type %s exclusively: it only implements `SharedLockable[T]`", t),
			fmt.Sprintf("write `lock(%s in ...)` to read the value", le.Var))
	case le.When != nil && !fc.a.canWait(t):
		hint := "waiting needs a `wait: fn(self, timeout_ns: int) bool` method, as in `Waitable[T]`"
		if isIfc {
			hint = "take the lock by its own type: an interface value can't be waited on"
		}
		fc.a.Rep.ErrorWithHint(span, fmt.Sprintf("cannot wait on a lock of type %s: it has no `wait` hook", t), hint)
	default:
		return exclusive, "acquire", "release"
	}
	return types.TypeInvalid, "", ""
}

// checkDoubleLock rejects locking a place an enclosing `lock` in the same function already holds,
// which would deadlock. Elements may differ at run time, so `ms[i]` inside `ms[j]` is allowed.
func (fc *funcChecker) checkDoubleLock(le *ast.LockExpr, root *Symbol, path []string) {
	for _, step := range path {
		if step == "[]" || step == "*" {
			return
		}
	}
	for _, h := range fc.heldLocks {
		if h.root == root && h.funcDepth == fc.funcDepth && samePath(h.path, path) {
			fc.a.Rep.ErrorWithHint(le.Subject.GetSpan(),
				fmt.Sprintf("%q is already locked here: locking it again would deadlock", placeName(root, path)),
				"use the variable the outer `lock` binds")
			return
		}
	}
}
