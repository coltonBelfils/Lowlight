package codegen_test

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"

	"lowlight/internal/codegen"
	"lowlight/internal/ir"
	"lowlight/internal/sema"
	"lowlight/internal/types"
)

// atomicFunc is `fn(p: raw.Ptr[elem], a: elem, b: elem)` whose body is one atomic operation.
func atomicFunc(name string, elem types.Type, op ir.AtomicOp, order, fail ir.AtomicOrder) *ir.Function {
	p := &ir.Local{CName: "p", Type: &types.Ptr{Elem: elem}, IsParam: true}
	a := &ir.Local{CName: "a", Type: elem, IsParam: true}
	b := &ir.Local{CName: "b", Type: elem, IsParam: true}
	e := &ir.ExprAtomic{Op: op, Elem: elem, Order: order, FailOrder: fail}
	if op != ir.AtomicFence {
		e.Ptr = ir.NewLocalExpr(p)
	}
	switch op {
	case ir.AtomicLoad, ir.AtomicFence:
	case ir.AtomicCompareExchange:
		e.Expected, e.Val = ir.NewLocalExpr(a), ir.NewLocalExpr(b)
	default:
		e.Val = ir.NewLocalExpr(a)
	}
	fn := &ir.Function{Name: name, CName: name, Params: []*ir.Local{p, a, b}, RetType: e.Type()}
	if e.Type().Equals(types.TypeVoid) {
		fn.Body = []ir.Instr{ir.NewInstrExpr(e)}
	} else {
		fn.Body = []ir.Instr{ir.NewInstrReturn(e)}
	}
	return fn
}

// Behaviour on one machine can't tell a weak ordering from a strong one, so this checks the
// emitted operation itself.
func TestAtomicLowering(t *testing.T) {
	ptrU8 := &types.Ptr{Elem: types.TypeU8}
	cases := []struct {
		elem        types.Type
		op          ir.AtomicOp
		order, fail ir.AtomicOrder
		llvm, c     string
	}{
		{types.TypeInt, ir.AtomicLoad, ir.OrderAcquire, 0, "load atomic i64, ptr %", "__ATOMIC_ACQUIRE"},
		{types.TypeInt, ir.AtomicStore, ir.OrderRelease, 0, " release, align 8", "__ATOMIC_RELEASE"},
		{types.TypeI32, ir.AtomicSwap, ir.OrderAcqRel, 0, "atomicrmw xchg ptr", "__ATOMIC_ACQ_REL"},
		{types.TypeU16, ir.AtomicAdd, ir.OrderRelaxed, 0, "atomicrmw add ptr", "__ATOMIC_RELAXED"},
		{types.TypeU8, ir.AtomicSub, ir.OrderSeqCst, 0, "atomicrmw sub ptr", "__ATOMIC_SEQ_CST"},
		{types.TypeInt, ir.AtomicAnd, ir.OrderSeqCst, 0, "atomicrmw and ptr", "__atomic_fetch_and"},
		{types.TypeBool, ir.AtomicOr, ir.OrderSeqCst, 0, "atomicrmw or ptr", "__atomic_fetch_or"},
		{types.TypeBool, ir.AtomicXor, ir.OrderSeqCst, 0, "atomicrmw xor ptr", "__atomic_fetch_xor"},
		{types.TypeI8, ir.AtomicMin, ir.OrderSeqCst, 0, "atomicrmw min ptr", "ll_atomic_min_i8"},
		{types.TypeU64, ir.AtomicMin, ir.OrderSeqCst, 0, "atomicrmw umin ptr", "ll_atomic_min_u64"},
		{types.TypeInt, ir.AtomicMax, ir.OrderSeqCst, 0, "atomicrmw max ptr", "ll_atomic_max_i64"},
		{types.TypeU32, ir.AtomicMax, ir.OrderSeqCst, 0, "atomicrmw umax ptr", "ll_atomic_max_u32"},
		{types.TypeInt, ir.AtomicCompareExchange, ir.OrderAcqRel, ir.OrderAcquire, " acq_rel acquire, align 8", "__ATOMIC_ACQ_REL, __ATOMIC_ACQUIRE"},
		{types.TypeBool, ir.AtomicCompareExchange, ir.OrderSeqCst, ir.OrderRelaxed, " seq_cst monotonic, align 1", "__ATOMIC_SEQ_CST, __ATOMIC_RELAXED"},
		{ptrU8, ir.AtomicCompareExchange, ir.OrderRelease, ir.OrderRelaxed, "cmpxchg ptr", "__ATOMIC_RELEASE, __ATOMIC_RELAXED"},
		{types.TypeBool, ir.AtomicLoad, ir.OrderRelaxed, 0, "load atomic i8, ptr %", "__ATOMIC_RELAXED"},
		{types.TypeBool, ir.AtomicStore, ir.OrderSeqCst, 0, "store atomic i8", "__ATOMIC_SEQ_CST"},
		{ptrU8, ir.AtomicLoad, ir.OrderAcquire, 0, "load atomic ptr, ptr %", "__ATOMIC_ACQUIRE"},
		{ptrU8, ir.AtomicSwap, ir.OrderSeqCst, 0, "atomicrmw xchg ptr", "__ATOMIC_SEQ_CST"},
		{types.TypeInt, ir.AtomicFence, ir.OrderAcqRel, 0, "fence acq_rel", "__atomic_thread_fence(__ATOMIC_ACQ_REL)"},
	}
	prog := &ir.Program{Checked: &sema.CheckedProgram{}}
	for i, tc := range cases {
		prog.Funcs = append(prog.Funcs, atomicFunc(fmt.Sprintf("ll_fn_atomic%d_", i), tc.elem, tc.op, tc.order, tc.fail))
	}
	ll, c := codegen.EmitLLVM(prog), codegen.EmitC(prog)
	for i, tc := range cases {
		name := fmt.Sprintf("ll_fn_atomic%d_(", i)
		if body := definition(t, ll, "@"+name); !strings.Contains(body, tc.llvm) {
			t.Errorf("case %d: LLVM is missing %q:\n%s", i, tc.llvm, body)
		}
		if body := definition(t, c, name); !strings.Contains(body, tc.c) {
			t.Errorf("case %d: C11 is missing %q:\n%s", i, tc.c, body)
		}
	}
	checkWithClang(t, "ir", ll+"\ndefine i32 @main() {\n  ret i32 0\n}\n", "-Wno-override-module")
	checkWithClang(t, "c", c+"\nint main(void) { return 0; }\n", "-std=c11", "-Wall", "-Wextra", "-Werror")
}

// definition returns the text of the last function in src whose header contains name, which in C
// skips its prototype.
func definition(t *testing.T, src, name string) string {
	t.Helper()
	start := strings.LastIndex(src, name)
	if start < 0 {
		t.Fatalf("%q not emitted", name)
	}
	end := strings.Index(src[start:], "\n}\n")
	if end < 0 {
		t.Fatalf("%q has no body", name)
	}
	return src[start : start+end]
}

func checkWithClang(t *testing.T, lang, src string, flags ...string) {
	t.Helper()
	if _, err := exec.LookPath("clang"); err != nil {
		return
	}
	cmd := exec.Command("clang", append(flags, "-x", lang, "-", "-S", "-o", os.DevNull)...)
	cmd.Stdin = strings.NewReader(src)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("clang rejected the emitted %s: %v\n%s", lang, err, out)
	}
}
