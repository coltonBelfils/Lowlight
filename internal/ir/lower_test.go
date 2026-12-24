package ir

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lowlight/internal/ast"
	"lowlight/internal/diag"
	"lowlight/internal/sema"
)

func TestFormatSpanPosRelativeAndFallback(t *testing.T) {
	origWd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	defer func() { _ = os.Chdir(origWd) }()

	wsDir := t.TempDir()
	subDir := filepath.Join(wsDir, "pkg", "sub")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	insideFile := filepath.Join(subDir, "json.ll")
	if err := os.WriteFile(insideFile, []byte(""), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	if err := os.Chdir(wsDir); err != nil {
		t.Fatalf("chdir: %v", err)
	}

	exprInside := &ast.IdentExpr{
		Name: "x",
		Span: diag.Span{Start: diag.Pos{File: insideFile, Line: 541, Col: 2}},
	}
	file, line, col := formatSpanPos(exprInside)
	if file != "pkg/sub/json.ll" || line != 541 || col != 2 {
		t.Fatalf("inside workspace: got (%q, %d, %d), want (%q, 541, 2)", file, line, col, "pkg/sub/json.ll")
	}

	outsideFile := filepath.Join(t.TempDir(), "external.ll")
	exprOutside := &ast.IdentExpr{
		Name: "y",
		Span: diag.Span{Start: diag.Pos{File: outsideFile, Line: 12, Col: 7}},
	}
	fileOut, lineOut, colOut := formatSpanPos(exprOutside)
	if fileOut != "external.ll" || lineOut != 12 || colOut != 7 {
		t.Fatalf("outside workspace: got (%q, %d, %d), want (%q, 12, 7)", fileOut, lineOut, colOut, "external.ll")
	}

	exprRel := &ast.IdentExpr{
		Name: "z",
		Span: diag.Span{Start: diag.Pos{File: "a\\b\\c.ll", Line: 3, Col: 4}},
	}
	if runtimeFile, _, _ := formatSpanPos(exprRel); runtimeFile == "" {
		t.Fatalf("expected non-empty path for relative input")
	}
}

func TestAsVariantOptional(t *testing.T) {
	checkSrc := func(src string) (*sema.CheckedProgram, *diag.Reporter) {
		rep := diag.NewReporter()
		prog := sema.Check("as_variant_opt.ll", src, "", rep)
		return prog, rep
	}

	// 1. Standalone as_variant on an optional payload variant must be rejected by sema
	// because ?(?T) flattens to ?T.
	_, badRep := checkSrc(`
define Box enum [Empty, Maybe: ?int]
bind f = fn(b: Box) ?int: b.as_variant(comp.variants_of[Box]()[1])
`)
	if !badRep.HasErrors() {
		t.Fatalf("expected standalone as_variant on optional payload to fail sema")
	}
	foundErr := false
	for _, d := range badRep.Diagnostics() {
		if d.Severity == diag.Error && strings.Contains(d.Message, "optional payload") {
			foundErr = true
			break
		}
	}
	if !foundErr {
		t.Fatalf("expected optional payload error, got: %+v", badRep.Diagnostics())
	}

	// 2. Conditional unwrap `if (b.as_variant(vr) as p):` lowers cleanly via tag equality without flattening.
	prog, rep := checkSrc(`
define Box enum [Empty, Maybe: ?int]
bind inspect = fn(b: Box) int: {
	if (b.as_variant(comp.variants_of[Box]()[1]) as p?): p? ?? -1
	else: -999
}
`)
	if rep.HasErrors() {
		t.Fatalf("unexpected sema errors: %+v", rep.Diagnostics())
	}
	irp := Lower(prog, false, false)
	if irp == nil || len(irp.Funcs) == 0 {
		t.Fatalf("expected lowered IR functions")
	}
}

// callsOf returns the calls in ins of functions whose name contains target.
func callsOf(ins []Instr, target string) []*ExprCall {
	var calls []*ExprCall
	var expr func(e Expr)
	expr = func(e Expr) {
		switch v := e.(type) {
		case *ExprField:
			expr(v.Base)
		case *ExprIndex:
			expr(v.Base)
			expr(v.Index)
		case *ExprDeref:
			expr(v.Ptr)
		case *ExprAddrOf:
			expr(v.Place)
		case *ExprBinary:
			expr(v.Left)
			expr(v.Right)
		case *ExprUnary:
			expr(v.Operand)
		case *ExprCast:
			expr(v.Val)
		case *ExprCall:
			if ref, ok := v.Callee.(*ExprFuncRef); ok && strings.Contains(ref.Name, target) {
				calls = append(calls, v)
			}
			expr(v.Callee)
			for _, a := range v.Args {
				expr(a)
			}
		}
	}
	var instrs func(ins []Instr)
	instrs = func(ins []Instr) {
		for _, in := range ins {
			switch v := in.(type) {
			case *InstrAssign:
				expr(v.Dst)
				expr(v.Expr)
			case *InstrCompoundAssign:
				expr(v.Dst)
				expr(v.Expr)
			case *InstrExpr:
				expr(v.Expr)
			case *InstrIf:
				expr(v.Cond)
				instrs(v.Then)
				instrs(v.Else)
			case *InstrWhile:
				expr(v.Cond)
				instrs(v.Body)
			case *InstrBlock:
				instrs(v.Body)
			case *InstrReturn:
				expr(v.Expr)
			}
		}
	}
	instrs(ins)
	return calls
}

// `b[i]` is the call `b.must_get(i)`, which gets the place of `b[i]` if must_get is `@track_caller`: its own
// file, line and column, or those of the caller in a function that is `@track_caller` itself.
func TestIndexExprTrackCaller(t *testing.T) {
	src := `
define Box struct [items: [int]]
bind Box.len = fn(self) int: self.items.len()
bind Box.get = fn(self, i: int) ?int: self.items.get(i)
@track_caller
bind Box.must_get = fn(self, i: int) int: self.items[i]

bind direct = fn(b: Box) int:
	b[1]

@track_caller
bind forwards = fn(b: Box) int:
	b[1]
`
	rep := diag.NewReporter()
	prog := sema.Check("idx_track.ll", src, "", rep)
	if rep.HasErrors() {
		t.Fatalf("unexpected sema errors:\n%s", rep.Format())
	}
	irp := Lower(prog, false, false)

	// callerArgs returns the last three arguments of the call of Box.must_get that fn returns.
	callerArgs := func(name string) []Expr {
		t.Helper()
		for _, f := range irp.Funcs {
			if !strings.HasSuffix(f.Name, name) {
				continue
			}
			for _, call := range callsOf(f.Body, "must_get") {
				if ref := call.Callee.(*ExprFuncRef); ref.TargetFunc == nil || ref.FuncType != ref.TargetFunc.Sig {
					t.Fatalf("%s: the call doesn't name its target: %+v", name, ref)
				}
				if len(call.Args) != 5 {
					t.Fatalf("%s: %d arguments, want 2 and the 3 for the place", name, len(call.Args))
				}
				return call.Args[2:]
			}
		}
		t.Fatalf("no call of must_get in %s", name)
		return nil
	}

	at := callerArgs("direct")
	if file, ok := at[0].(*ExprLitString); !ok || file.Val != "idx_track.ll" {
		t.Errorf("direct: file = %#v", at[0])
	}
	for i, want := range []uint64{9, 2} {
		if lit, ok := at[i+1].(*ExprLitInt); !ok || lit.Val != want {
			t.Errorf("direct: argument %d = %#v, want %d", i+1, at[i+1], want)
		}
	}
	for i, a := range callerArgs("forwards") {
		if loc, ok := a.(*ExprLocal); !ok || !strings.HasPrefix(loc.Local.CName, "_ll_caller_") {
			t.Errorf("forwards: argument %d = %#v, want the caller's", i, a)
		}
	}
}

func TestCompoundAssignEvalOnce(t *testing.T) {
	src := `
bind next_idx = fn(c: &int) int: {
	c += 1
	c - 1
}

bind bump_list = fn(xs: &[int], c: &int) int: {
	xs[next_idx(&c)] += 10
	0
}

bind bump_arr = fn(arr: &[3: int], c: &int) int: {
	arr[next_idx(&c)] += 5
	0
}

bind bump_matrix = fn(mat: &[[int]], r: &int, c: &int) int: {
	mat[next_idx(&r)][next_idx(&c)] += 7
	0
}
`
	rep := diag.NewReporter()
	prog := sema.Check("compound_once.ll", src, "", rep)
	if rep.HasErrors() {
		t.Fatalf("unexpected sema errors:\n%s", rep.Format())
	}
	irp := Lower(prog, false, false)

	findFn := func(name string) *Function {
		for _, f := range irp.Funcs {
			if strings.Contains(f.Name, name) {
				return f
			}
		}
		t.Fatalf("missing lowered function %q", name)
		return nil
	}

	for _, tc := range []struct {
		fnName       string
		wantNextIdx  int
		wantBoundsCk int
	}{
		{"bump_list", 1, 1},
		{"bump_arr", 1, 1},
		{"bump_matrix", 2, 2},
	} {
		fn := findFn(tc.fnName)
		if got := len(callsOf(fn.Body, "next_idx")); got != tc.wantNextIdx {
			t.Fatalf("%s: next_idx call count = %d, want %d", tc.fnName, got, tc.wantNextIdx)
		}
		if got := len(callsOf(fn.Body, "ll_check_bounds")); got != tc.wantBoundsCk {
			t.Fatalf("%s: ll_check_bounds count = %d, want %d", tc.fnName, got, tc.wantBoundsCk)
		}
	}
}

func TestOptionalChainMutMethodLowering(t *testing.T) {
	src := `
define Box struct [
	items?: ?[int],
]

bind mutate_opt = fn(x?: &?[int]): {
	let opt?: ?[int] = [1]
	opt?.push(2)
	x?.push(3)
}

bind mutate_field = fn(b: &Box): {
	b.items?.push(4)
}
`
	rep := diag.NewReporter()
	prog := sema.Check("opt_mut_lower.ll", src, "", rep)
	if rep.HasErrors() {
		t.Fatalf("unexpected sema errors:\n%s", rep.Format())
	}
	irp := Lower(prog, false, false)

	var hasOptValPtr func(Expr) bool
	hasOptValPtr = func(e Expr) bool {
		if e == nil {
			return false
		}
		switch v := e.(type) {
		case *ExprOptionalValuePtr:
			return true
		case *ExprDeref:
			return hasOptValPtr(v.Ptr)
		case *ExprAddrOf:
			return hasOptValPtr(v.Place)
		case *ExprCast:
			return hasOptValPtr(v.Val)
		case *ExprField:
			return hasOptValPtr(v.Base)
		}
		return false
	}

	var checkExpr func(Expr, *bool, *bool)
	checkExpr = func(e Expr, sawPtrCall, sawReadUnwrap *bool) {
		if e == nil {
			return
		}
		switch v := e.(type) {
		case *ExprOptionalValue:
			*sawReadUnwrap = true
		case *ExprOptionalValuePtr:
			_ = v
		case *ExprCall:
			if ref, ok := v.Callee.(*ExprFuncRef); ok && strings.Contains(ref.Name, "push") && len(v.Args) > 0 {
				if hasOptValPtr(v.Args[0]) {
					*sawPtrCall = true
				}
			}
			checkExpr(v.Callee, sawPtrCall, sawReadUnwrap)
			for _, a := range v.Args {
				checkExpr(a, sawPtrCall, sawReadUnwrap)
			}
		case *ExprField:
			checkExpr(v.Base, sawPtrCall, sawReadUnwrap)
		case *ExprDeref:
			checkExpr(v.Ptr, sawPtrCall, sawReadUnwrap)
		case *ExprAddrOf:
			checkExpr(v.Place, sawPtrCall, sawReadUnwrap)
		case *ExprCast:
			checkExpr(v.Val, sawPtrCall, sawReadUnwrap)
		}
	}

	var walk func([]Instr, bool, *bool, *bool)
	walk = func(ins []Instr, inIf bool, sawPtrCall, sawReadUnwrap *bool) {
		for _, in := range ins {
			switch v := in.(type) {
			case *InstrIf:
				walk(v.Then, true, sawPtrCall, sawReadUnwrap)
				walk(v.Else, true, sawPtrCall, sawReadUnwrap)
			case *InstrAssign:
				if inIf {
					checkExpr(v.Expr, sawPtrCall, sawReadUnwrap)
				}
			case *InstrExpr:
				if inIf {
					checkExpr(v.Expr, sawPtrCall, sawReadUnwrap)
				}
			case *InstrBlock:
				walk(v.Body, inIf, sawPtrCall, sawReadUnwrap)
			}
		}
	}

	for _, name := range []string{"mutate_opt", "mutate_field"} {
		var fn *Function
		for _, f := range irp.Funcs {
			if strings.Contains(f.Name, name) {
				fn = f
				break
			}
		}
		if fn == nil {
			t.Fatalf("missing lowered function %q", name)
		}
		var sawPtrCall, sawReadUnwrap bool
		walk(fn.Body, false, &sawPtrCall, &sawReadUnwrap)
		if !sawPtrCall {
			t.Fatalf("%s: expected conditional push call using ExprOptionalValuePtr", name)
		}
		if sawReadUnwrap {
			t.Fatalf("%s: unexpected read-copy ExprOptionalValue in mutating optional chain", name)
		}
	}
}

// A loan is never moved or destroyed, so it has no flag that says whether it was moved.
func TestLoanHasNoMovedFlag(t *testing.T) {
	rep := diag.NewReporter()
	prog := sema.Check("loan_flag.ll", `
define Res struct [n: int]
bind Res.drop = fn(&self): println("drop")
define Box struct [res: Res]
bind Box.get = fn(self) scoped Res: self.res
bind lend = fn(b: Box) int: {
	let scoped r = b.get()
	r.n
}
bind own_one = fn() int: {
	let r = Res[n: 1]
	r.n
}
bind main = fn(): println(lend(Box[res: Res[n: 1]]) + own_one())
`, "", rep)
	if rep.HasErrors() {
		t.Fatalf("unexpected sema errors:\n%s", rep.Format())
	}
	flags := map[string]bool{}
	for _, f := range Lower(prog, false, false).Funcs {
		for _, l := range f.Locals {
			for _, name := range []string{"lend", "own_one"} {
				if strings.HasSuffix(f.Name, name) && l.Type.String() == "Res" && l.MovedFlag != "" {
					flags[name] = true
				}
			}
		}
	}
	if flags["lend"] || !flags["own_one"] {
		t.Fatalf("functions with a moved flag for their Res: %v", flags)
	}
}
