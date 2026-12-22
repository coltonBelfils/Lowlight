// Package ir defines Lowlight's Mid-Level Intermediate Representation (MIR),
// which makes monomorphized types, temporary lifetimes, move zeroing, and
// scope/unwind Drop sequences completely explicit before backend code generation.
package ir

import (
	"fmt"
	"sort"
	"strings"

	"lowlight/internal/sema"
	"lowlight/internal/token"
	"lowlight/internal/types"
)

// Program is the lowered, backend-ready MIR representation of an entire Lowlight program.
type Program struct {
	Checked       *sema.CheckedProgram
	ExternHeaders []string
	ExternFuncs   []*sema.ExternFunc

	// Concrete nominal & parameterized types in deterministic emission order.
	// OrderedTypes is a post-order topological sort of all value/composite types
	// so every value-embedded field/element type is defined before its container in C11.
	OrderedTypes []types.Type
	Enums        []*types.Enum
	Distincts    []*types.Distinct
	Structs      []*types.Struct
	Optionals    []*types.Optional // non-boxed optionals needing `typedef struct { bool has_value; T value; }`
	Vectors      []*types.Vector
	Arrays       []*types.StackArray
	Tuples       []*types.Tuple
	FuncTypes    []*types.Func
	Interfaces   []*types.Interface
	VTables      []*sema.VTableImpl
	TargetTriple string

	// Top-level constants, functions, lambdas, and entry point
	Globals      []*Global
	Funcs        []*Function
	StaticThunks []*StaticThunk
	MainFunc     *Function
	TestMainFunc *Function
	TestFuncs    []*Function
	TestMode     bool

	// Release enables release optimizations (--release) while preserving deterministic bounds/shift traps.
	Release bool

	// FPContract lets the backend fuse a float multiply and add into one fused multiply-add
	// (LLVM `contract` flags), matching C11's -ffp-contract=on. Set for --release builds
	// unless --strict-fp asks for IEEE-exact separate rounding.
	FPContract bool

	// DebugInfo makes lowering record source positions and variable names, and the LLVM backend
	// emit DWARF from them.
	DebugInfo bool
	// DebugPrefixMap replaces the start of the paths debug info records: each pair is an old prefix
	// and its replacement. The first that matches applies.
	DebugPrefixMap [][2]string
}

// StaticThunk records a top-level static function referenced as a first-class closure value.
type StaticThunk struct {
	ThunkCName string
	TargetFunc *sema.FuncInstance
	FuncType   *types.Func
	// CCallback marks a test-build wrapper around an `extern fn` that C calls: it takes no
	// environment, and while the callback runs it clears the test runner's jump target, so a panic
	// ends the test run instead of jumping back across the C frames. Target is then the C name of
	// the wrapped function (a top-level function or an `extern fn` literal).
	CCallback bool
	Target    string
}

// TargetCName is the C name of the function the thunk calls.
func (t *StaticThunk) TargetCName() string {
	if t.TargetFunc != nil {
		return t.TargetFunc.CName
	}
	return t.Target
}

// Global represents an initialized top-level `bind` or baked `const` global.
type Global struct {
	Name       string
	CName      string
	PkgID      string
	Type       types.Type
	IsConst    bool
	StaticInit *StaticVal
	Locals     []*Local
	InitInstr  []Instr
	InitExpr   Expr
	File       string // where it is declared, for debug info
	Line       int

	// ThreadLocal gives each thread its own copy, starting as StaticInit, or zeroed without one.
	// It can't have InitInstr or InitExpr, which would run on the main thread only, and it is
	// never dropped. It is writable, unlike an IsConst global.
	ThreadLocal bool
}

// HasRuntimeInit reports whether `main` initializes the global before running the program, and
// drops it afterwards.
func (gl *Global) HasRuntimeInit() bool {
	return gl.StaticInit == nil && !gl.ThreadLocal
}

// StaticStructField holds a single statically initialized field of a baked struct constant.
type StaticStructField struct {
	Name  string
	Value *StaticVal
}

// StaticVal represents an immutable, backend-ready compile-time constant tree baked into
// static `.rodata` storage (primitives, strings, zero-cap `List[T]` views, arrays, tuples,
// structs, enums, optionals, and non-closure static functions).
type StaticVal struct {
	Kind        sema.StaticKind
	Type        types.Type
	Uint        uint64
	SignedVal   int64
	IsSigned    bool
	Float       float64
	Bool        bool
	Char        rune
	Str         string
	HasRawBytes bool
	RawBytes    []byte
	Elems       []*StaticVal
	Fields     []StaticStructField
	VariantVal int64
	VariantCN  string
	Payload    *StaticVal
	HasOpt     bool
	OptElem    *StaticVal
	FnEntry    string // non-empty C function name for StaticFn (static thunk or non-closure lambda)
}

// Local represents a function-scoped variable or compiler-synthesized slot.
type Local struct {
	CName      string
	Type       types.Type
	IsMutPtr   bool   // true when C representation is `T*` (`&T` parameter or mutable unwrap `if (&u?)`)
	MovedFlag  string // non-empty C bool var name when `Type` is a Struct with custom `Drop`
	MovedLocal *Local // typed MIR local holding the moved boolean flag
	IsParam    bool
	// NoZeroInit marks a plain-typed temporary that is written before any read on every path,
	// so the backends skip zero-initializing it. Zeroing such a slot is wasted work, and when its
	// address reaches a call (a struct returned through a hidden pointer) the C compiler cannot
	// prove the zeroing dead, which costs a memset per use in a loop.
	NoZeroInit bool
	// Debug describes a variable the program declares. It is nil for compiler temporaries, and
	// without Program.DebugInfo.
	Debug *DebugVar
}

// Function is a lowered function, method, or lambda body in MIR.
type Function struct {
	Name           string
	DebugName      string // what a debugger calls it
	CName          string
	PkgID          string
	IsGeneric      bool
	Params         []*Local
	RetType        types.Type
	Locals         []*Local
	Body           []Instr
	IsLambda       bool
	LambdaInfo     *sema.LambdaInfo
	IsAlwaysInline bool
	IsNoInline     bool
	IsTest         bool
	IsTestOnly     bool
	TestDesc       string
	File           string
	Line           int
	Col            int
}

// -----------------------------------------------------------------------------
// MIR Instructions
// -----------------------------------------------------------------------------

type Instr interface {
	irInstr()
}

// InstrAssign: `Dst = Expr;`
type InstrAssign struct {
	Dst  Expr
	Expr Expr
}

func (*InstrAssign) irInstr() {}

// InstrCompoundAssign: `Dst += Expr;` (or helper call for string `+=` / safe shifts)
type InstrCompoundAssign struct {
	Op   token.Kind
	Type types.Type
	Dst  Expr
	Expr Expr
	File string
	Line int
}

func (*InstrCompoundAssign) irInstr() {}

// InstrExpr: standalone void call or side-effect expression `Expr;`
type InstrExpr struct {
	Expr Expr
}

func (*InstrExpr) irInstr() {}

// InstrZero: zeroes a moved local variable slot so subsequent scope-exit Drop is a no-op.
type InstrZero struct {
	Var       *Local
	VarName   string
	Type      types.Type
	MovedFlag string
}

func (*InstrZero) irInstr() {}

func (z *InstrZero) Name() string {
	if z.Var != nil {
		return z.Var.CName
	}
	return z.VarName
}

// InstrDrop: deterministically drops `Var` if live.
type InstrDrop struct {
	Var       *Local
	VarName   string
	Type      types.Type
	MovedFlag string
}

func (*InstrDrop) irInstr() {}

func (d *InstrDrop) Name() string {
	if d.Var != nil {
		return d.Var.CName
	}
	return d.VarName
}

// InstrIf: `if (Cond) { Then... } else { Else... }`
type InstrIf struct {
	Cond Expr
	Then []Instr
	Else []Instr
}

func (*InstrIf) irInstr() {}

// InstrWhile: `while (Cond) { Body... }`
type InstrWhile struct {
	Cond Expr
	Body []Instr
}

func (*InstrWhile) irInstr() {}

// InstrBlock wraps a scoped block `{ Body... }`.
type InstrBlock struct {
	Body []Instr
}

func (*InstrBlock) irInstr() {}

// InstrLabel: `Name:;`
type InstrLabel struct {
	Name string
}

func (*InstrLabel) irInstr() {}

// InstrGoto: `goto Label;` (always preceded by explicit InstrDrop cleanup!)
type InstrGoto struct {
	Label string
}

func (*InstrGoto) irInstr() {}

// InstrReturn: `return [Expr];` (always preceded by explicit InstrDrop cleanup!)
type InstrReturn struct {
	Expr Expr
}

func (*InstrReturn) irInstr() {}

// -----------------------------------------------------------------------------
// Concrete Type Collector & Topological Sorter
// -----------------------------------------------------------------------------

type typeCollector struct {
	optSeen  map[string]*types.Optional
	vecSeen  map[string]*types.Vector
	arrSeen  map[string]*types.StackArray
	tupSeen  map[string]*types.Tuple
	fnSeen   map[string]*types.Func
	ifcSeen  map[string]*types.Interface
	stSeen   map[*types.Struct]bool
	enSeen   map[*types.Enum]bool
	distSeen map[*types.Distinct]bool

	opts     []*types.Optional
	vecs     []*types.Vector
	arrs     []*types.StackArray
	tups     []*types.Tuple
	fns      []*types.Func
	ifcs     []*types.Interface
	sts      []*types.Struct
	ens      []*types.Enum
	dists    []*types.Distinct
	ordered  []types.Type
	deferred []types.Type
	inVisit  int

	skipTestOnly bool // leave out `@test_only` types, except as a field of some other type
}

func newTypeCollector() *typeCollector {
	return &typeCollector{
		optSeen:  make(map[string]*types.Optional),
		vecSeen:  make(map[string]*types.Vector),
		arrSeen:  make(map[string]*types.StackArray),
		tupSeen:  make(map[string]*types.Tuple),
		fnSeen:   make(map[string]*types.Func),
		ifcSeen:  make(map[string]*types.Interface),
		stSeen:   make(map[*types.Struct]bool),
		enSeen:   make(map[*types.Enum]bool),
		distSeen: make(map[*types.Distinct]bool),
	}
}

func (tc *typeCollector) deferVisit(t types.Type) {
	if t != nil {
		tc.deferred = append(tc.deferred, t)
	}
}

func (tc *typeCollector) visit(t types.Type) {
	if tc.inVisit == 0 && tc.skipTestOnly && sema.TypeContainsTestOnly(t) {
		return
	}
	tc.inVisit++
	tc.visitValue(t)
	tc.inVisit--
	if tc.inVisit == 0 {
		for len(tc.deferred) > 0 {
			next := tc.deferred[0]
			tc.deferred = tc.deferred[1:]
			tc.inVisit++
			tc.visitValue(next)
			tc.inVisit--
		}
	}
}

func (tc *typeCollector) visitValue(t types.Type) {
	if t == nil || t == types.TypeInvalid || t == types.TypeVoid || t == types.TypeNever {
		return
	}
	if types.FindComptimeOnlyType(t) != nil {
		return
	}
	if _, isTP := t.(*types.TypeParamVar); isTP {
		return
	}
	if _, isSelf := t.(*types.SelfPlaceholder); isSelf {
		return
	}

	switch v := types.Rep(t).(type) {
	case *types.Primitive:
		return
	case *types.Ptr:
		tc.deferVisit(v.Elem)
	case *types.View:
		tc.deferVisit(v.Elem)
	case *types.Enum:
		if v.IsComptimeOnly {
			return
		}
		if !tc.enSeen[v] {
			tc.enSeen[v] = true
			if !v.IsTagged {
				tc.ens = append(tc.ens, v)
			} else {
				for _, vr := range v.Variants {
					if vr.Kind == types.VariantTuple {
						tc.visitValue(vr.Payload)
					}
				}
				tc.ordered = append(tc.ordered, v)
			}
		}
	case *types.Distinct:
		if v.IsComptimeOnly {
			return
		}
		if !tc.distSeen[v] {
			tc.distSeen[v] = true
			tc.visitValue(v.Base)
			tc.dists = append(tc.dists, v)
			tc.ordered = append(tc.ordered, v)
		}
	case *types.Struct:
		if v.IsComptimeOnly {
			return
		}
		if strings.HasPrefix(v.CName, "ll_lambda_env_") {
			return
		}
		if v.Lang == "list" && len(v.TypeArgs) == 1 {
			tc.visit(&types.Vector{Elem: v.TypeArgs[0]})
		}
		if !tc.stSeen[v] {
			tc.stSeen[v] = true
			for _, f := range v.Fields {
				tc.visitValue(f.Type)
			}
			tc.sts = append(tc.sts, v)
			tc.ordered = append(tc.ordered, v)
		}
	case *types.Optional:
		if v.IsBoxed() {
			tc.deferVisit(v.Elem)
		} else {
			k := v.Mangled()
			if _, ok := tc.optSeen[k]; !ok {
				tc.optSeen[k] = v
				tc.visitValue(v.Elem)
				tc.opts = append(tc.opts, v)
				tc.ordered = append(tc.ordered, v)
			}
		}
	case *types.Vector:
		k := v.Mangled()
		if _, ok := tc.vecSeen[k]; !ok {
			tc.vecSeen[k] = v
			tc.deferVisit(v.Elem)
			tc.vecs = append(tc.vecs, v)
			tc.ordered = append(tc.ordered, v)
		}
	case *types.StackArray:
		k := v.Mangled()
		if _, ok := tc.arrSeen[k]; !ok {
			tc.arrSeen[k] = v
			tc.visitValue(v.Elem)
			tc.arrs = append(tc.arrs, v)
			tc.ordered = append(tc.ordered, v)
		}
	case *types.Set, *types.Map:
		// `#[T]` and `#[K: V]` are the std/core Set and Map structs by the time code is lowered.
		panic(fmt.Sprintf("ir: structural %s reached the type collector", v.String()))
	case *types.Tuple:
		k := v.Mangled()
		if _, ok := tc.tupSeen[k]; !ok {
			tc.tupSeen[k] = v
			for _, el := range v.Elems {
				tc.visitValue(el)
			}
			tc.tups = append(tc.tups, v)
			tc.ordered = append(tc.ordered, v)
		}
	case *types.Func:
		k := v.Mangled()
		if _, ok := tc.fnSeen[k]; !ok {
			tc.fnSeen[k] = v
			for _, p := range v.Params {
				tc.deferVisit(p.Type)
			}
			tc.deferVisit(v.ABIRet())
			tc.fns = append(tc.fns, v)
			tc.ordered = append(tc.ordered, v)
		}
	case *types.Interface:
		if v.UsesSelf || v.IsComptimeOnly {
			return
		}
		k := v.Mangled()
		if _, ok := tc.ifcSeen[k]; !ok {
			tc.ifcSeen[k] = v
			for _, m := range v.Methods {
				for _, p := range m.Params {
					tc.deferVisit(p.Type)
				}
				tc.deferVisit(m.ABIRet())
			}
			tc.ifcs = append(tc.ifcs, v)
			tc.ordered = append(tc.ordered, v)
		}
	}
}

func sortVTablesDeterministically(m map[string]*sema.VTableImpl) []*sema.VTableImpl {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]*sema.VTableImpl, len(keys))
	for i, k := range keys {
		out[i] = m[k]
	}
	return out
}

func FormatTempName(id int) string {
	return fmt.Sprintf("_ll_t%d", id)
}
