package codegen

import (
	"fmt"

	"lowlight/internal/ir"
	"lowlight/internal/types"
)

var llvmAtomicOrders = map[ir.AtomicOrder]string{
	ir.OrderRelaxed: "monotonic",
	ir.OrderAcquire: "acquire",
	ir.OrderRelease: "release",
	ir.OrderAcqRel:  "acq_rel",
	ir.OrderSeqCst:  "seq_cst",
}

var cAtomicOrders = map[ir.AtomicOrder]string{
	ir.OrderRelaxed: "__ATOMIC_RELAXED",
	ir.OrderAcquire: "__ATOMIC_ACQUIRE",
	ir.OrderRelease: "__ATOMIC_RELEASE",
	ir.OrderAcqRel:  "__ATOMIC_ACQ_REL",
	ir.OrderSeqCst:  "__ATOMIC_SEQ_CST",
}

// atomicRMWNames holds LLVM's `atomicrmw` operation names, which for add through xor are also
// the suffixes of C's `__atomic_fetch_*` builtins.
var atomicRMWNames = map[ir.AtomicOp]string{
	ir.AtomicSwap: "xchg",
	ir.AtomicAdd:  "add",
	ir.AtomicSub:  "sub",
	ir.AtomicAnd:  "and",
	ir.AtomicOr:   "or",
	ir.AtomicXor:  "xor",
	ir.AtomicMin:  "min",
	ir.AtomicMax:  "max",
}

func isBoolType(t types.Type) bool {
	prim, ok := t.(*types.Primitive)
	return ok && prim.Kind == types.PrimBool
}

func (g *llvmEmitter) emitAtomic(v *ir.ExprAtomic) string {
	order := llvmAtomicOrders[v.Order]
	if v.Op == ir.AtomicFence {
		g.indentLine(1, "fence %s", order)
		return "void"
	}

	// LLVM has no atomic i1; a bool is stored as a 0 or 1 byte.
	ty, isBool := g.llvmType(v.Elem), isBoolType(v.Elem)
	if isBool {
		ty = "i8"
	}
	operand := func(e ir.Expr) string {
		val := g.emitExpr(e)
		if !isBool {
			return val
		}
		r := g.newReg()
		g.indentLine(1, "%s = zext i1 %s to i8", r, val)
		return r
	}
	result := func(r string) string {
		if !isBool {
			return r
		}
		b := g.newReg()
		g.indentLine(1, "%s = trunc i8 %s to i1", b, r)
		return b
	}
	align := g.typeAlign(v.Elem)
	ptr := g.emitExpr(v.Ptr)

	switch v.Op {
	case ir.AtomicLoad:
		r := g.newReg()
		g.indentLine(1, "%s = load atomic %s, ptr %s %s, align %d", r, ty, ptr, order, align)
		return result(r)
	case ir.AtomicStore:
		val := operand(v.Val)
		g.indentLine(1, "store atomic %s %s, ptr %s %s, align %d", ty, val, ptr, order, align)
		return "void"
	case ir.AtomicCompareExchange:
		expected := operand(v.Expected)
		val := operand(v.Val)
		pair, r := g.newReg(), g.newReg()
		g.indentLine(1, "%s = cmpxchg ptr %s, %s %s, %s %s %s %s, align %d", pair, ptr, ty, expected, ty, val, order, llvmAtomicOrders[v.FailOrder], align)
		g.indentLine(1, "%s = extractvalue { %s, i1 } %s, 0", r, ty, pair)
		return result(r)
	}

	op := atomicRMWNames[v.Op]
	if prim, ok := v.Elem.(*types.Primitive); ok && prim.IsUnsignedInt() && (v.Op == ir.AtomicMin || v.Op == ir.AtomicMax) {
		op = "u" + op
	}
	val := operand(v.Val)
	r := g.newReg()
	g.indentLine(1, "%s = atomicrmw %s ptr %s, %s %s %s, align %d", r, op, ptr, ty, val, order, align)
	return result(r)
}

func (g *cEmitter) emitAtomic(v *ir.ExprAtomic) string {
	order := cAtomicOrders[v.Order]
	if v.Op == ir.AtomicFence {
		return fmt.Sprintf("__atomic_thread_fence(%s)", order)
	}

	// The builtins' arithmetic rejects bool, and the helpers take any pointer as `void*`.
	ty, suffix := CType(v.Elem), ""
	switch e := v.Elem.(type) {
	case *types.Ptr:
		ty, suffix = "void*", "ptr"
	case *types.Primitive:
		switch {
		case e.Kind == types.PrimBool:
			ty, suffix = "uint8_t", "u8"
		case e.IsUnsignedInt():
			suffix = fmt.Sprintf("u%d", e.BitWidth())
		default:
			suffix = fmt.Sprintf("i%d", e.BitWidth())
		}
	}
	ptr := fmt.Sprintf("(%s*)(%s)", ty, g.emitExpr(v.Ptr))
	operand := func(e ir.Expr) string { return fmt.Sprintf("(%s)(%s)", ty, g.emitExpr(e)) }
	result := func(call string) string { return fmt.Sprintf("((%s)%s)", CType(v.Elem), call) }

	switch v.Op {
	case ir.AtomicLoad:
		return result(fmt.Sprintf("__atomic_load_n(%s, %s)", ptr, order))
	case ir.AtomicStore:
		return fmt.Sprintf("__atomic_store_n(%s, %s, %s)", ptr, operand(v.Val), order)
	case ir.AtomicSwap:
		return result(fmt.Sprintf("__atomic_exchange_n(%s, %s, %s)", ptr, operand(v.Val), order))
	case ir.AtomicCompareExchange:
		return result(fmt.Sprintf("ll_atomic_cas_%s(%s, %s, %s, %s, %s)", suffix, ptr, operand(v.Expected), operand(v.Val), order, cAtomicOrders[v.FailOrder]))
	case ir.AtomicMin, ir.AtomicMax:
		return result(fmt.Sprintf("ll_atomic_%s_%s(%s, %s, %s)", atomicRMWNames[v.Op], suffix, ptr, operand(v.Val), order))
	}
	return result(fmt.Sprintf("__atomic_fetch_%s(%s, %s, %s)", atomicRMWNames[v.Op], ptr, operand(v.Val), order))
}
