package sema

import (
	"slices"

	"lowlight/internal/ast"
	"lowlight/internal/types"
)

// atomicIntrinsic describes one of the `atomic_*` functions of std/raw.
type atomicIntrinsic struct {
	usage     string   // the call form shown when the argument count is wrong
	values    []string // the arguments between the pointer and the orderings, for messages
	noBool    bool
	noPtr     bool
	badOrders []string // orderings that make no sense for the operation
}

var atomicIntrinsics = map[string]*atomicIntrinsic{
	"raw.atomic_load":             {usage: "(p, order)", badOrders: []string{"release", "acq_rel"}},
	"raw.atomic_store":            {usage: "(p, val, order)", values: []string{"value"}, badOrders: []string{"acquire", "acq_rel"}},
	"raw.atomic_swap":             {usage: "(p, val, order)", values: []string{"value"}},
	"raw.atomic_add":              {usage: "(p, val, order)", values: []string{"value"}, noBool: true, noPtr: true},
	"raw.atomic_sub":              {usage: "(p, val, order)", values: []string{"value"}, noBool: true, noPtr: true},
	"raw.atomic_and":              {usage: "(p, val, order)", values: []string{"value"}, noPtr: true},
	"raw.atomic_or":               {usage: "(p, val, order)", values: []string{"value"}, noPtr: true},
	"raw.atomic_xor":              {usage: "(p, val, order)", values: []string{"value"}, noPtr: true},
	"raw.atomic_min":              {usage: "(p, val, order)", values: []string{"value"}, noBool: true, noPtr: true},
	"raw.atomic_max":              {usage: "(p, val, order)", values: []string{"value"}, noBool: true, noPtr: true},
	"raw.atomic_compare_exchange": {usage: "(p, expected, val, success, failure)", values: []string{"expected value", "value"}},
	"raw.atomic_fence":            {usage: "(order)", badOrders: []string{"relaxed"}},
}

// allows reports whether the operation works on elem, and describes what it does work on.
func (op *atomicIntrinsic) allows(elem types.Type) (bool, string) {
	want := "integers, `bool` and `raw.Ptr[T]`"
	if op.noBool {
		want = "integers"
	} else if op.noPtr {
		want = "integers and `bool`"
	}
	switch t := elem.(type) {
	case *types.TypeParamVar:
		return true, want // checked when the generic function is instantiated
	case *types.Ptr:
		return !op.noPtr, want
	case *types.Primitive:
		return t.IsInteger() || t.Kind == types.PrimBool && !op.noBool, want
	}
	return false, want
}

// checkAtomicCall checks a call of the intrinsic `name`. IntrinsicType is the element type, and
// each ordering argument's ExprInfo holds its variant.
func (fc *funcChecker) checkAtomicCall(name string, op *atomicIntrinsic, call *ast.CallExpr) types.Type {
	inf := fc.a.infoFor(call)
	inf.Type = types.TypeInvalid
	fc.warnLockCond("an atomic", call.Span)
	if fc.unsafeDepth == 0 {
		fc.a.Rep.Errorf(call.Span, "`%s` requires `unsafe`", name)
	}
	if len(call.TypeArgs) > 0 {
		fc.a.Rep.Errorf(call.Span, "`%s` takes no type arguments", name)
		return types.TypeInvalid
	}
	isFence, isCAS := name == "raw.atomic_fence", name == "raw.atomic_compare_exchange"
	want := len(op.values) + 2
	if isFence {
		want = 1
	} else if isCAS {
		want++
	}
	if len(call.Args) != want {
		plural := "s"
		if want == 1 {
			plural = ""
		}
		fc.a.Rep.Errorf(call.Span, "`%s%s` expects %d argument%s, got %d", name, op.usage, want, plural, len(call.Args))
		return types.TypeInvalid
	}

	res, orders := types.Type(types.TypeVoid), call.Args
	if !isFence {
		pty := fc.checkExpr(call.Args[0], true)
		pt, ok := pty.(*types.Ptr)
		if !ok {
			if pty != types.TypeInvalid {
				fc.a.Rep.Errorf(call.Args[0].GetSpan(), "`%s` requires `raw.Ptr[T]`, got %s", name, pty.String())
			}
			return types.TypeInvalid
		}
		if ok, works := op.allows(pt.Elem); !ok {
			if pt.Elem != types.TypeInvalid {
				fc.a.Rep.Errorf(call.Args[0].GetSpan(), "`%s` works on %s, not %s", name, works, pt.Elem.String())
			}
			return types.TypeInvalid
		}
		for i, what := range op.values {
			arg := call.Args[i+1]
			vty := fc.checkExprExpect(arg, pt.Elem, true)
			fc.verifyAssignable(vty, pt.Elem, arg, arg.GetSpan(), name+" "+what)
		}
		inf.IntrinsicType = pt.Elem
		if name != "raw.atomic_store" {
			res = pt.Elem
		}
		orders = call.Args[1+len(op.values):]
	}

	fc.checkAtomicOrder(orders[0], "`"+name+"`", op.badOrders)
	if isCAS {
		// Nothing is stored on failure, so its ordering is that of a load.
		fc.checkAtomicOrder(orders[1], "`"+name+"` failure", atomicIntrinsics["raw.atomic_load"].badOrders)
	}
	inf.CallKind = CallIntrinsic
	inf.BuiltinName = name
	inf.Type = res
	return res
}

// checkAtomicOrder checks an ordering argument. The backends need to know it at compile time, so
// it must name a variant of the prelude's `Ordering` directly.
func (fc *funcChecker) checkAtomicOrder(arg ast.Expr, what string, bad []string) {
	ordering := fc.a.Prog.EnumOrdering
	if ordering == nil {
		fc.a.Rep.Errorf(arg.GetSpan(), "atomic operations need the prelude's `Ordering`")
		return
	}
	ty := fc.checkExprExpect(arg, ordering, true)
	if ty == types.TypeInvalid {
		return
	}
	if !fc.verifyAssignable(ty, ordering, arg, arg.GetSpan(), what+" ordering") {
		return
	}
	variant := fc.a.infoFor(arg).EnumVariant
	if variant == nil {
		fc.a.Rep.Errorf(arg.GetSpan(), "the ordering must be written as an `Ordering` variant, such as `Ordering.seq_cst`")
		return
	}
	if slices.Contains(bad, variant.Name) {
		fc.a.Rep.Errorf(arg.GetSpan(), "%s can't use `Ordering.%s`", what, variant.Name)
	}
}
