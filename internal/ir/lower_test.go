package ir

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lowlight/internal/ast"
	"lowlight/internal/diag"
	"lowlight/internal/sema"
	"lowlight/internal/types"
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

func TestIndexExprTrackCaller(t *testing.T) {
	span := diag.Span{Start: diag.Pos{File: "idx_track.ll", Line: 42, Col: 9}}
	targetFI := &sema.FuncInstance{
		Name:        "must_get",
		CName:       "ll_fn_Box_must_get",
		TrackCaller: true,
		Sig: &types.Func{
			Params: []types.FuncParam{
				{Name: "self", Type: types.TypeInt, Mode: types.ModeRead},
				{Name: "idx", Type: types.TypeInt, Mode: types.ModeRead},
			},
			Ret: types.TypeInt,
		},
	}

	makeIndexExpr := func() *ast.IndexExpr {
		return &ast.IndexExpr{
			Base:  &ast.IntLit{Val: 1, Span: span},
			Index: &ast.IntLit{Val: 7, Span: span},
			Span:  span,
		}
	}

	makeLowerer := func(callerTrack bool) (*funcLowerer, *sema.BodyMaps) {
		bm := &sema.BodyMaps{
			ExprInfos: make(map[ast.Expr]*sema.ExprInfo),
		}
		currFunc := &sema.FuncInstance{
			Name:        "caller",
			CName:       "ll_fn_caller",
			TrackCaller: callerTrack,
			Sig:         &types.Func{Ret: types.TypeInt},
		}
		fl := &funcLowerer{
			bm:       bm,
			tc:       newTypeCollector(),
			currFunc: currFunc,
		}
		if callerTrack {
			fl.callerFileLoc = &Local{CName: "_ll_caller_file", Type: types.TypeString}
			fl.callerLineLoc = &Local{CName: "_ll_caller_line", Type: types.TypeInt}
			fl.callerColLoc = &Local{CName: "_ll_caller_col", Type: types.TypeInt}
		}
		return fl, bm
	}

	// 1. Direct caller passes literal (file, line, col) args and populates TargetFunc/FuncType.
	fl1, bm1 := makeLowerer(false)
	idx1 := makeIndexExpr()
	bm1.ExprInfos[idx1.Base] = &sema.ExprInfo{Type: types.TypeInt}
	bm1.ExprInfos[idx1.Index] = &sema.ExprInfo{Type: types.TypeInt}
	inf1 := &sema.ExprInfo{Type: types.TypeInt, TargetFunc: targetFI}
	res1 := fl1.lowerIndexExpr(idx1, inf1, false)
	call1, ok := res1.(*ExprCall)
	if !ok {
		t.Fatalf("expected *ExprCall, got %T", res1)
	}
	callee1, ok := call1.Callee.(*ExprFuncRef)
	if !ok {
		t.Fatalf("expected *ExprFuncRef, got %T", call1.Callee)
	}
	if callee1.TargetFunc != targetFI || callee1.FuncType != targetFI.Sig {
		t.Fatalf("expected TargetFunc and FuncType populated on ExprFuncRef, got %+v", callee1)
	}
	if len(call1.Args) != 5 {
		t.Fatalf("expected 5 args (2 + 3 caller loc), got %d", len(call1.Args))
	}
	if lineLit, ok := call1.Args[3].(*ExprLitInt); !ok || lineLit.Val != 42 {
		t.Fatalf("expected caller line literal 42, got %#v", call1.Args[3])
	}
	if colLit, ok := call1.Args[4].(*ExprLitInt); !ok || colLit.Val != 9 {
		t.Fatalf("expected caller col literal 9, got %#v", call1.Args[4])
	}

	// 2. Enclosing @track_caller function forwards its own caller location locals.
	fl2, bm2 := makeLowerer(true)
	idx2 := makeIndexExpr()
	bm2.ExprInfos[idx2.Base] = &sema.ExprInfo{Type: types.TypeInt}
	bm2.ExprInfos[idx2.Index] = &sema.ExprInfo{Type: types.TypeInt}
	inf2 := &sema.ExprInfo{Type: types.TypeInt, TargetFunc: targetFI}
	res2 := fl2.lowerIndexExpr(idx2, inf2, false)
	call2, ok := res2.(*ExprCall)
	if !ok {
		t.Fatalf("expected *ExprCall, got %T", res2)
	}
	if len(call2.Args) != 5 {
		t.Fatalf("expected 5 args (2 + 3 forwarded caller loc), got %d", len(call2.Args))
	}
	if loc, ok := call2.Args[2].(*ExprLocal); !ok || loc.Local != fl2.callerFileLoc {
		t.Fatalf("expected forwarded callerFileLoc, got %#v", call2.Args[2])
	}
	if loc, ok := call2.Args[3].(*ExprLocal); !ok || loc.Local != fl2.callerLineLoc {
		t.Fatalf("expected forwarded callerLineLoc, got %#v", call2.Args[3])
	}
	if loc, ok := call2.Args[4].(*ExprLocal); !ok || loc.Local != fl2.callerColLoc {
		t.Fatalf("expected forwarded callerColLoc, got %#v", call2.Args[4])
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

	var countExprCalls func(e Expr, target string) int
	countExprCalls = func(e Expr, target string) int {
		if e == nil {
			return 0
		}
		n := 0
		switch v := e.(type) {
		case *ExprField:
			n += countExprCalls(v.Base, target)
		case *ExprIndex:
			n += countExprCalls(v.Base, target) + countExprCalls(v.Index, target)
		case *ExprDeref:
			n += countExprCalls(v.Ptr, target)
		case *ExprAddrOf:
			n += countExprCalls(v.Place, target)
		case *ExprBinary:
			n += countExprCalls(v.Left, target) + countExprCalls(v.Right, target)
		case *ExprUnary:
			n += countExprCalls(v.Operand, target)
		case *ExprCast:
			n += countExprCalls(v.Val, target)
		case *ExprCall:
			if ref, ok := v.Callee.(*ExprFuncRef); ok && strings.Contains(ref.Name, target) {
				n++
			}
			n += countExprCalls(v.Callee, target)
			for _, a := range v.Args {
				n += countExprCalls(a, target)
			}
		}
		return n
	}

	var countInstrCalls func(ins []Instr, target string) int
	countInstrCalls = func(ins []Instr, target string) int {
		n := 0
		for _, in := range ins {
			switch v := in.(type) {
			case *InstrAssign:
				n += countExprCalls(v.Dst, target) + countExprCalls(v.Expr, target)
			case *InstrCompoundAssign:
				n += countExprCalls(v.Dst, target) + countExprCalls(v.Expr, target)
			case *InstrExpr:
				n += countExprCalls(v.Expr, target)
			case *InstrIf:
				n += countExprCalls(v.Cond, target) + countInstrCalls(v.Then, target) + countInstrCalls(v.Else, target)
			case *InstrWhile:
				n += countExprCalls(v.Cond, target) + countInstrCalls(v.Body, target)
			case *InstrBlock:
				n += countInstrCalls(v.Body, target)
			case *InstrReturn:
				n += countExprCalls(v.Expr, target)
			}
		}
		return n
	}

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
		if got := countInstrCalls(fn.Body, "next_idx"); got != tc.wantNextIdx {
			t.Fatalf("%s: next_idx call count = %d, want %d", tc.fnName, got, tc.wantNextIdx)
		}
		if got := countInstrCalls(fn.Body, "ll_check_bounds"); got != tc.wantBoundsCk {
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
