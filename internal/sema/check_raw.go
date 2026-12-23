package sema

import (
	"fmt"
	"slices"
	"strings"

	"lowlight/internal/ast"
	"lowlight/internal/diag"
	"lowlight/internal/types"
)

// Checks for the operations of std/raw that the compiler implements (see raw_names.go). A function
// becomes a CallIntrinsic and a method of Ptr a CallBuiltinMethod, with the operation's name as the
// BuiltinName.

func (fc *funcChecker) requireUnsafe(call *ast.CallExpr, what string) {
	if fc.unsafeDepth == 0 {
		fc.a.Rep.Errorf(call.Span, "`%s` requires `unsafe`", what)
	}
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// checkRawFuncValue rejects a std/raw operation used as a value where calling it would be rejected.
func (fc *funcChecker) checkRawFuncValue(sym *Symbol, span diag.Span) {
	if sym.FuncInst == nil || fc.unsafeDepth > 0 {
		return
	}
	name := sym.FuncInst.Intrinsic
	if fc.a.trustsCaller(sym.FuncInst) {
		name = "raw." + sym.Name
	}
	if name != "" {
		fc.a.Rep.Errorf(span, "using `%s` as a value requires `unsafe`", name)
	}
}

// checkRawUse rejects calling fi outside `unsafe` if it is a function of std/raw that needs it.
func (fc *funcChecker) checkRawUse(fi *FuncInstance, span diag.Span) {
	if fc.unsafeDepth == 0 && fc.a.trustsCaller(fi) {
		name, _, _ := strings.Cut(fi.Name, "[") // without type arguments
		fc.a.Rep.Errorf(span, "`raw.%s` requires `unsafe`", name)
	}
}

// trustsCaller reports whether fi is a function of std/raw, written in Lowlight, that is only safe if
// its caller keeps a promise that nothing can check: that a pointer it is given is good, that a lock is
// or isn't held, or that nobody uses a thread's values any more. A call needs `unsafe`.
func (a *Analyzer) trustsCaller(fi *FuncInstance) bool {
	if fi.Intrinsic != "" || fi.Sig == nil || !a.inRaw(fi.Mod) {
		return false
	}
	switch fi.Name {
	case "drop_thread_locals", "Lock.lock", "Lock.unlock", "Condvar.wait", "Condvar.wait_timeout":
		return true
	}
	// No method takes a pointer, except as a T that it only keeps.
	return fi.RecvType == nil && slices.ContainsFunc(fi.Sig.Params, func(p types.FuncParam) bool {
		_, ok := p.Type.(*types.Ptr)
		return ok
	})
}

func rawParams(ps ...types.FuncParam) []types.FuncParam {
	for i := range ps {
		ps[i].Mode = types.ModeRead
	}
	return ps
}

// describeRaw returns a declaration in std/raw with its type parameters replaced, for editors to show.
// It is not checked or compiled.
func (a *Analyzer) describeRaw(tmpl *GenericFuncTemplate, recv, targ types.Type) *FuncInstance {
	subst := map[string]types.Type{}
	var fi *FuncInstance
	if decl := tmpl.MethodDecl; decl != nil {
		subst[decl.RecvTypeParams[0]] = recv.(*types.Ptr).Elem
		for _, tp := range decl.TypeParams {
			subst[tp.Name] = targ
		}
		fi = a.buildMethodInstance(tmpl.Mod, recv, decl, subst)
	} else {
		decl := tmpl.VarDecl
		for _, tp := range decl.TypeParams {
			subst[tp.Name] = targ
		}
		fi = a.buildFuncInstanceFromLit(tmpl.Mod, decl.Name, decl.Value.(*ast.FuncLit), subst)
		fi.DeclSpan, fi.Doc, fi.IsConst = decl.Span, decl.Doc, decl.IsConst
	}
	if fi.Sig.Ret == nil {
		fi.Sig.Ret = types.TypeVoid
	}
	return fi
}

// checkRawCall checks a call to a function of std/raw that the compiler implements: fi, or if it is
// generic, tmpl.
func (fc *funcChecker) checkRawCall(fi *FuncInstance, tmpl *GenericFuncTemplate, call *ast.CallExpr, expected types.Type) types.Type {
	inf := fc.a.infoFor(call)
	if tmpl == nil {
		inf.RawDecl = fi
		return fc.checkRawOp(fi.Intrinsic, call, expected)
	}
	ty := fc.checkRawOp(tmpl.Intrinsic, call, expected)
	if fc.a.ideMode {
		targ := inf.IntrinsicType
		if targ == nil && len(call.Args) > 0 {
			targ = fc.a.infoFor(call.Args[0]).Type
			if p, ok := targ.(*types.Ptr); ok {
				targ = p.Elem
			}
		}
		if targ == nil {
			targ = types.TypeInvalid
		}
		inf.RawDecl = fc.a.describeRaw(tmpl, nil, targ)
	}
	return ty
}

func (fc *funcChecker) checkRawOp(op string, call *ast.CallExpr, expected types.Type) types.Type {
	if at := atomicIntrinsics[op]; at != nil {
		return fc.checkAtomicCall(op, at, call)
	}
	fc.requireUnsafe(call, op)
	inf := fc.a.infoFor(call)
	inf.CallKind = CallIntrinsic
	inf.BuiltinName = op

	params := func(ps ...types.FuncParam) {
		fc.checkSignatureArgs(rawParams(ps...), call.Args, nil, call.Span)
	}
	noTypeArgs := func() {
		if len(call.TypeArgs) > 0 {
			fc.a.Rep.Errorf(call.Span, "`%s` takes no type arguments", op)
		}
	}
	// typeArg resolves the `T` of `raw.alloc[T](...)`, or takes it from the pointer type that the
	// call's result is expected to have.
	typeArg := func() types.Type {
		if len(call.TypeArgs) == 1 {
			return fc.a.resolveValueType(fc.mod, call.TypeArgs[0], fc.subst, false)
		}
		if want, ok := expected.(*types.Ptr); ok && len(call.TypeArgs) == 0 {
			return want.Elem
		}
		fc.a.Rep.Errorf(call.Span, "`%s` needs 1 type argument: `%s[T](...)`", op, op)
		return types.TypeInvalid
	}
	nargs := func(want int) bool {
		if len(call.Args) == want {
			return true
		}
		fc.a.Rep.Errorf(call.Span, "`%s` expects %d argument%s, got %d", op, want, plural(want), len(call.Args))
		for _, arg := range call.Args {
			fc.checkExpr(arg, true)
		}
		return false
	}
	// ptrArg checks that argument i is a pointer and returns what it points at. A type argument may
	// be written, but it has to be the same type.
	ptrArg := func(i int) types.Type {
		ty := fc.checkExpr(call.Args[i], true)
		p, ok := ty.(*types.Ptr)
		if !ok {
			if ty != types.TypeInvalid {
				fc.a.Rep.Errorf(call.Args[i].GetSpan(), "`%s` takes a `raw.Ptr[T]`, got %s", op, ty.String())
			}
			return types.TypeInvalid
		}
		if len(call.TypeArgs) > 0 {
			if t := typeArg(); t != types.TypeInvalid && !t.Equals(p.Elem) {
				fc.a.Rep.Errorf(call.Args[i].GetSpan(), "expected `raw.Ptr[%s]`, got %s", t.String(), ty.String())
			}
		}
		return p.Elem
	}
	result := func(elem, ty types.Type) types.Type {
		inf.IntrinsicType = elem
		if elem == types.TypeInvalid {
			ty = types.TypeInvalid
		}
		inf.Type = ty
		return ty
	}
	count := types.FuncParam{Name: "count", Type: types.TypeInt}
	bytesTo := types.FuncParam{Name: "to", Type: &types.Ptr{Elem: types.TypeU8}}

	switch op {
	case "raw.alloc", "raw.alloc_uninit":
		elem := typeArg()
		params(count)
		return result(elem, &types.Ptr{Elem: elem})

	case "raw.null":
		elem := typeArg()
		params()
		return result(elem, &types.Ptr{Elem: elem})

	case "raw.from_addr":
		elem := typeArg()
		params(types.FuncParam{Name: "addr", Type: types.TypeU64})
		return result(elem, &types.Ptr{Elem: elem})

	case "raw.realloc":
		if !nargs(2) {
			return result(types.TypeInvalid, nil)
		}
		elem := ptrArg(0)
		ty := fc.checkExprExpect(call.Args[1], types.TypeInt, true)
		fc.verifyAssignable(ty, types.TypeInt, call.Args[1], call.Args[1].GetSpan(), "`raw.realloc` count")
		return result(elem, &types.Ptr{Elem: elem})

	case "raw.free":
		if nargs(1) {
			ptrArg(0)
		}
		inf.Type = types.TypeVoid
		return types.TypeVoid

	case "raw.addr_of":
		if !nargs(1) {
			return result(types.TypeInvalid, nil)
		}
		place := call.Args[0]
		ty := fc.checkExpr(place, true)
		if _, isLval, _, _ := fc.analyzePlace(place); !isLval {
			if ty != types.TypeInvalid {
				fc.a.Rep.Errorf(place.GetSpan(), "`raw.addr_of` takes a variable, field, or element")
			}
		} else if lent := fc.lentCopy(place); lent != nil {
			fc.a.Rep.ErrorWithHint(place.GetSpan(), fmt.Sprintf("cannot take the address of %s, which is only lent", fc.loanName(lent)),
				"a lent value is read through a copy of its bits; take the address where the value is stored")
		} else {
			fc.checkUnalignedPackedFieldAddr(place, "take `raw.addr_of` of")
		}
		return result(ty, &types.Ptr{Elem: ty})

	case "raw.copy_bytes":
		noTypeArgs()
		params(bytesTo, types.FuncParam{Name: "from", Type: &types.Ptr{Elem: types.TypeU8}}, count)
	case "raw.zero_bytes":
		noTypeArgs()
		params(bytesTo, count)
	case "raw.fill_bytes":
		noTypeArgs()
		params(bytesTo, types.FuncParam{Name: "value", Type: types.TypeU8}, count)

	case "raw.c_str":
		noTypeArgs()
		params(types.FuncParam{Name: "s", Type: types.TypeString})
		return result(types.TypeU8, &types.Ptr{Elem: types.TypeU8})

	case "raw.fn_at":
		if len(call.TypeArgs) != 1 {
			fc.a.Rep.Errorf(call.Span, "`raw.fn_at` needs the function's type: `raw.fn_at[extern fn(...) R](p)`")
			for _, arg := range call.Args {
				fc.checkExpr(arg, true)
			}
			return result(types.TypeInvalid, nil)
		}
		ty := typeArg()
		if ft, ok := ty.(*types.Func); ty != types.TypeInvalid && (!ok || !ft.Extern) {
			fc.a.Rep.Errorf(call.Span, "`raw.fn_at[F](p)` needs an `extern fn(...)` type for `F`, got %s", ty.String())
			ty = types.TypeInvalid
		}
		if nargs(1) {
			at := fc.checkExpr(call.Args[0], true)
			if _, ok := at.(*types.Ptr); !ok && at != types.TypeInvalid {
				fc.a.Rep.Errorf(call.Args[0].GetSpan(), "`raw.fn_at` takes a `raw.Ptr[T]`, got %s", at.String())
			}
		}
		return result(ty, ty)

	case "raw.fn_addr":
		noTypeArgs()
		if nargs(1) {
			ty := fc.checkExpr(call.Args[0], true)
			if ft, ok := ty.(*types.Func); ty != types.TypeInvalid && (!ok || !ft.Extern) {
				fc.a.Rep.Errorf(call.Args[0].GetSpan(), "`raw.fn_addr` takes an `extern fn`, got %s", ty.String())
			}
		}
		inf.Type = types.TypeU64
		return types.TypeU64

	case "raw.syscall":
		noTypeArgs()
		if len(call.Args) < 1 || len(call.Args) > 7 {
			fc.a.Rep.Errorf(call.Span, "`raw.syscall(number, a1, ..., a6)` takes a number and up to 6 arguments, got %d", len(call.Args))
		}
		for _, arg := range call.Args {
			ty := fc.checkExprExpect(arg, types.TypeInt, true)
			fc.verifyAssignable(ty, types.TypeInt, arg, arg.GetSpan(), "`raw.syscall` argument")
		}
		inf.Type = types.TypeInt
		return types.TypeInt
	}
	inf.Type = types.TypeVoid
	return types.TypeVoid
}

// checkPtrMethod checks a call to tmpl, a method of `Ptr[T]` that the compiler implements. The receiver
// is already checked, and the caller has set the call's MethodRecv and IsOptChain.
func (fc *funcChecker) checkPtrMethod(tmpl *GenericFuncTemplate, ptr *types.Ptr, mem *ast.MemberExpr, call *ast.CallExpr) types.Type {
	op := tmpl.Intrinsic
	fc.requireUnsafe(call, "."+mem.Member+"()")
	inf := fc.a.infoFor(call)
	if fc.a.ideMode {
		defer func() { inf.RawDecl = fc.a.describeRaw(tmpl, ptr, inf.IntrinsicType) }()
	}
	inf.BuiltinName = op
	inf.IntrinsicType = ptr.Elem
	if op != "ptr.cast" && len(call.TypeArgs) > 0 {
		fc.a.Rep.Errorf(call.Span, "`.%s()` takes no type arguments", mem.Member)
	}
	params := func(ps ...types.FuncParam) {
		fc.checkSignatureArgs(rawParams(ps...), call.Args, nil, call.Span)
	}
	switch op {
	case "ptr.add":
		params(types.FuncParam{Name: "count", Type: types.TypeInt})
		return ptr
	case "ptr.addr":
		params()
		return types.TypeU64
	case "ptr.is_null":
		params()
		return types.TypeBool
	case "ptr.read":
		params()
		return ptr.Elem
	case "ptr.cast":
		params()
		if len(call.TypeArgs) != 1 {
			fc.a.Rep.Errorf(call.Span, "`.cast()` needs the new element type: `.cast[U]()`")
			return types.TypeInvalid
		}
		elem := fc.a.resolveValueType(fc.mod, call.TypeArgs[0], fc.subst, false)
		if elem == types.TypeInvalid {
			return elem
		}
		inf.IntrinsicType = elem
		return &types.Ptr{Elem: elem}
	case "ptr.write":
		if len(call.Args) != 1 {
			fc.a.Rep.Errorf(call.Span, "`.write()` expects 1 argument, got %d", len(call.Args))
			for _, arg := range call.Args {
				fc.checkExpr(arg, true)
			}
			return types.TypeVoid
		}
		val := call.Args[0]
		ty := fc.checkExprExpect(val, ptr.Elem, true)
		fc.verifyAssignable(ty, ptr.Elem, val, val.GetSpan(), "`.write()` value")
		fc.consumeValue(val, ptr.Elem, true)
	}
	return types.TypeVoid
}
