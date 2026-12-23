package sema

import (
	"fmt"
	"slices"

	"lowlight/internal/ast"
	"lowlight/internal/diag"
	"lowlight/internal/token"
	"lowlight/internal/types"
)

// Pointer types: a type marked `@unsafe_guarantee(Pointer)` whose `target` method returns the address
// of a value can be used like that value (§7.6). `Ref[T]` is one, written in std/core.

// PointerType is what the checker knows about a type that points at another.
type PointerType struct {
	Type   types.Type
	Elem   types.Type    // what it points at
	Target *FuncInstance // its `target` method
	Field  string        // the field `target` returns, if that is all it does
}

// PointerUse says that an expression's value is a pointer used in place of the value it points at.
// The expression then has that value's type in ExprInfo.Type, and is a place that can be changed.
type PointerUse struct {
	Own   types.Type     // the expression's own type
	Steps []*PointerType // the pointers to follow; more than one for a pointer to a pointer
	// Opt: the expression is an optional pointer, used so by `?.`. ExprInfo.Type is still Own.
	Opt bool
	// Raw: the operand of `*`. ExprInfo.Type is the raw pointer that `target` returns.
	Raw bool
}

// Elem is the type of the value the pointer is used for.
func (u *PointerUse) Elem() types.Type { return u.Steps[len(u.Steps)-1].Elem }

// OwnType is the expression's type before any pointer in it is followed.
func (inf *ExprInfo) OwnType() types.Type {
	if inf.Pointer != nil {
		return inf.Pointer.Own
	}
	return inf.Type
}

// through reports whether the expression stands for a value that a pointer points at.
func (inf *ExprInfo) through() bool { return inf.Pointer != nil && !inf.Pointer.Opt }

// hasPointerTypes reports whether the program uses any type as a pointer.
func (a *Analyzer) hasPointerTypes() bool {
	return anyPointer(a, a.Prog.Structs) || anyPointer(a, a.Prog.Enums) || anyPointer(a, a.Prog.Distincts)
}

func anyPointer[T types.Type](a *Analyzer, ts []T) bool {
	return slices.ContainsFunc(ts, func(t T) bool { return a.pointerType(t) != nil })
}

// claims reports whether t is marked `@unsafe_guarantee(name)`.
func claims(t types.Type, name string) bool {
	var attrs []types.Attribute
	switch v := types.Rep(t).(type) {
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
			if arg == name {
				return true
			}
		}
	}
	return false
}

// pointerType returns what t points at, or nil if t isn't a pointer type.
func (a *Analyzer) pointerType(t types.Type) *PointerType {
	switch t.(type) {
	case *types.Struct, *types.Enum, *types.Distinct:
	default:
		return nil
	}
	if p, ok := a.Prog.pointers[t]; ok {
		return p
	}
	if !claims(t, "Pointer") {
		return nil
	}
	var p *PointerType
	fi := a.LookupMethod(t, "target", nil, diag.Span{})
	if fi != nil && !fi.IsStaticAssoc && len(fi.Sig.Params) == 1 && fi.Sig.Params[0].Mode == types.ModeRead {
		if at, ok := a.ensureFuncRetResolved(fi, diag.Span{}).(*types.Ptr); ok {
			p = &PointerType{Type: t, Elem: at.Elem, Target: fi, Field: returnedField(fi.Body)}
		}
	}
	if a.Prog.pointers == nil {
		a.Prog.pointers = map[types.Type]*PointerType{}
	}
	a.Prog.pointers[t] = p
	return p
}

// returnedField returns f if body is `self.f`, and "" otherwise.
func returnedField(body ast.Expr) string {
	if b, ok := body.(*ast.BlockExpr); ok && len(b.Stmts) == 0 && b.Tail != nil {
		body = b.Tail
	}
	if m, ok := body.(*ast.MemberExpr); ok {
		if id, ok := m.Base.(*ast.IdentExpr); ok && id.Name == "self" && !m.QuestDot {
			return m.Member
		}
	}
	return ""
}

// Behind returns the type that t leads to without its `?` and the pointers around it: Node for
// `?Ref[Node]`. It is for editors.
func (prog *CheckedProgram) Behind(t types.Type) types.Type {
	for {
		switch v := t.(type) {
		case *types.Optional:
			t = v.Elem
			continue
		}
		p := prog.PointerTo(t)
		if p == nil {
			return t
		}
		t = p.Elem
	}
}

// PointerTo returns what the checker knows about the pointer type t, or nil if t isn't one, or isn't
// used in the program.
func (prog *CheckedProgram) PointerTo(t types.Type) *PointerType {
	if prog == nil || t == nil {
		return nil
	}
	return prog.pointers[t]
}

// pointee returns what a pointer type points at.
func (a *Analyzer) pointee(t types.Type) (types.Type, bool) {
	if p := a.pointerType(t); p != nil {
		return p.Elem, true
	}
	return nil, false
}

// followed returns the type of the value t leads to, following any pointers.
func (a *Analyzer) followed(t types.Type) types.Type {
	for {
		el, ok := a.pointee(t)
		if !ok {
			return t
		}
		t = el
	}
}

// through returns the type e has where it is used like the value it points at: as the base of `.` and
// `[]`, as what a loop goes over, and so on. t is e's type, or what is in it if e is optional. If t is
// a pointer type, through marks e as used for what it points at, unless stop says that the
// pointer type itself provides what is asked for.
func (fc *funcChecker) through(e ast.Expr, t types.Type, stop func(types.Type) bool) types.Type {
	var steps []*PointerType
	for {
		p := fc.a.pointerType(t)
		if p == nil || stop != nil && stop(t) || len(steps) == 16 {
			break
		}
		steps = append(steps, p)
		t = p.Elem
	}
	if len(steps) > 0 {
		fc.follow(e, steps, false)
	}
	return t
}

func (fc *funcChecker) follow(e ast.Expr, steps []*PointerType, raw bool) {
	// The mark goes on the expression that makes the pointer, inside `unsafe` and `comptime`.
	inner := unwrapExprWrappers(e)
	inf := fc.a.infoFor(inner)
	use := &PointerUse{Own: inf.Type, Steps: steps, Raw: raw}
	_, use.Opt = inf.Type.(*types.Optional)
	inf.Pointer = use
	if use.Opt {
		return
	}
	t := use.Elem()
	if raw {
		t = &types.Ptr{Elem: t}
	}
	for ; e != inner; e = unwrapOnce(e) {
		fc.a.infoFor(e).Type = t
	}
	inf.Type = t
}

func unwrapOnce(e ast.Expr) ast.Expr {
	switch v := e.(type) {
	case *ast.UnsafeExpr:
		return v.Expr
	case *ast.ComptimeExpr:
		return v.Expr
	}
	return e
}

// hasOwnMethod reports whether t declares a method called name itself, which is then called instead of
// one of the value t points at.
func (fc *funcChecker) hasOwnMethod(t types.Type, name string) bool {
	if fc.a.lookupGenericMethodTemplate(t, name) != nil {
		return true
	}
	_, ok := fc.a.methods[TypeMethodKey(t)][name]
	return ok
}

// hasOwnField reports whether t has a field called name that code here may use.
func (fc *funcChecker) hasOwnField(t types.Type, name string) bool {
	st, ok := types.UnwrapDistinct(t).(*types.Struct)
	if !ok {
		return false
	}
	f, _ := st.FieldByName(name)
	return f != nil && (IsExported(f.Name) || fc.a.SamePackageDir(fc.mod, st.PkgDir, "") || fc.a.SamePackage(fc.mod, fc.a.typeModule(st)))
}

// throughArg is through for an argument of type t where a parameter of type want is expected. The
// pointer itself is passed if it fits.
func (fc *funcChecker) throughArg(arg ast.Expr, t, want types.Type) types.Type {
	if want == nil || want == types.TypeInvalid || fc.a.pointerType(t) == nil || fc.a.fitsParam(t, want) {
		return t
	}
	at := t
	for {
		p := fc.a.pointerType(at)
		if p == nil {
			return t // reported as a mismatch
		}
		if at = p.Elem; fc.a.fitsParam(at, want) {
			return fc.through(arg, t, func(s types.Type) bool { return s == at })
		}
	}
}

// fitsParam reports whether a value of type got can be passed for a parameter of type want.
func (a *Analyzer) fitsParam(got, want types.Type) bool {
	if got.Equals(want) || types.DropsProps(got, want) {
		return true
	}
	if opt, ok := want.(*types.Optional); ok && got.Equals(opt.Elem) {
		return true
	}
	if ifc, ok := want.(*types.Interface); ok && !ifc.UsesSelf {
		return a.ImplementsInterface(got, ifc)
	}
	elem, isList := a.listOrVecElem(want)
	if view, ok := a.isArrayViewStruct(want); ok {
		elem, isList = view.TypeArgs[0], true
	}
	if isList {
		if arr, ok := got.(*types.StackArray); ok {
			return arr.Elem.Equals(elem)
		}
		if view, ok := a.isArrayViewStruct(got); ok {
			return view.TypeArgs[0].Equals(elem)
		}
	}
	return false
}

// checkTargetUse rejects calling a pointer type's `target` outside the type's package.
func (fc *funcChecker) checkTargetUse(fi *FuncInstance, span diag.Span) {
	if fi.IsStaticAssoc || fi.RecvType == nil || fi.Mod == nil || fc.a.SamePackage(fc.mod, fi.Mod) {
		return
	}
	if p := fc.a.pointerType(fi.RecvType); p != nil && p.Target == fi {
		fc.reportTarget(fi.RecvType, span)
	}
}

func (fc *funcChecker) reportTarget(ptr types.Type, span diag.Span) {
	fc.a.Rep.ErrorWithHint(span,
		fmt.Sprintf("`target` can only be called by the compiler and inside the package of %s", ptr),
		"use the pointer like the value it points at, or write `*r` for the value itself")
}

// throughMark is through for something that a pointer type can't provide itself.
func (fc *funcChecker) throughMark(e ast.Expr, t types.Type) types.Type {
	return fc.through(e, t, nil)
}

// throughPrinted is through for a value that is printed.
func (fc *funcChecker) throughPrinted(e ast.Expr, t types.Type) types.Type {
	if fc.a.supportsToString(t) || !fc.a.supportsToString(fc.a.followed(t)) {
		return t
	}
	return fc.throughMark(e, t)
}

// indexesItself reports whether `c[k]` on a pointer type means its own method.
func (fc *funcChecker) indexesItself(t types.Type) bool {
	return fc.hasOwnMethod(t, "must_get") || fc.hasOwnMethod(t, "get") || fc.hasOwnMethod(t, placeReadMethod)
}

// isEnum reports whether t is an enum, so that `match` on it means its own variants.
func isEnum(t types.Type) bool {
	_, ok := t.(*types.Enum)
	return ok
}

// writtenAs returns how the type of e is written in this function.
func (fc *funcChecker) writtenAs(e ast.Expr) types.Written {
	switch v := stripOwn(e).(type) {
	case *ast.IdentExpr:
		if sym := fc.lookupVar(v.Name); sym != nil {
			return sym.Written
		}
	case *ast.UnaryExpr:
		if v.Op == token.Amp {
			return types.WrittenWithParams // a pointer to the operand
		}
	case *ast.MemberExpr:
		st, ok := fc.a.followed(fc.a.infoFor(fc.a.resolvedMemberBase(v)).OwnType()).(*types.Struct)
		if ok {
			for _, f := range st.Fields {
				if f.Name == v.Member {
					return f.Written
				}
			}
		}
	case *ast.CallExpr:
		if fi := fc.a.infoFor(v).TargetFunc; fi != nil && len(fi.TypeSubst) == 0 {
			return types.WrittenOut
		}
	}
	return types.WrittenAny
}

// methodIsOwn returns the stop function of through for the call of a method on recv.
func (fc *funcChecker) methodIsOwn(recv ast.Expr, name string, args int) func(types.Type) bool {
	as := fc.writtenAs(recv)
	return func(t types.Type) bool {
		known := as != types.WrittenAny
		if as == types.WrittenWithParams {
			as = types.WrittenAny // what it points at can be a T
		}
		if name == "copy" && args == 0 && !known {
			// In generic code, `v.copy()` on a T is a T, also when T is a pointer.
			for _, arg := range fc.subst {
				if t.Equals(arg) {
					return true
				}
			}
		}
		return fc.hasOwnMethod(t, name) || fc.hasOwnField(t, name)
	}
}

// inferFromArg infers type parameters from an argument of type got for a parameter of type pat. A
// pointer that doesn't match pat stands for what it points at.
func (a *Analyzer) inferFromArg(pat ast.TypeExpr, got types.Type, tpNames map[string]bool, out map[string]types.Type) {
	n := len(out)
	matchTypeExprForInference(pat, got, tpNames, out)
	for p := a.pointerType(got); p != nil && len(out) == n; p = a.pointerType(p.Elem) {
		matchTypeExprForInference(pat, p.Elem, tpNames, out)
	}
}

// isPointerInterface reports whether ifc is an instance of `Pointer[T]`.
func (a *Analyzer) isPointerInterface(ifc *types.Interface) bool {
	return a.isInstance(ifc, a.Prog.GenIfacePointer)
}

// pointerHint returns how to get a value of type want from a pointer of type got, or "".
func (a *Analyzer) pointerHint(got, want types.Type) string {
	if a.pointerType(got) == nil || !a.fitsParam(a.followed(got), want) {
		return ""
	}
	if want.IsPlain() {
		return "write `*r` for the value that a pointer `r` points at"
	}
	hint := fmt.Sprintf("a %s doesn't own what it points at", got)
	if a.supportsCopy(a.followed(got)) {
		hint += "; write `r.copy()` for a copy"
	}
	return hint
}

// pointerOperandHint is pointerHint for the operands of an operator.
func (a *Analyzer) pointerOperandHint(l, r types.Type) string {
	if a.pointerType(l) != nil && a.followed(l).Equals(a.followed(r)) || a.pointerType(r) != nil && a.followed(r).Equals(l) {
		return "write `*r` for the value that a pointer `r` points at"
	}
	return ""
}

// checkPointerDecl checks the `target` method of a type marked `@unsafe_guarantee(Pointer)`.
func (a *Analyzer) checkPointerDecl(at ast.Attribute, t types.Type) {
	if t == nil || t == types.TypeInvalid || a.pointerType(t) != nil {
		return
	}
	a.Rep.ErrorWithHint(at.Span, fmt.Sprintf("%s promises to be a pointer, but has no method `target: fn(self) raw.Ptr[T]`", t),
		"`target` returns the address of the value that the pointer stands for")
}
