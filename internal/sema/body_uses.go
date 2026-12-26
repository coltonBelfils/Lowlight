package sema

import (
	"lowlight/internal/ast"
	"lowlight/internal/diag"
	"lowlight/internal/token"
	"lowlight/internal/types"
)

// codeUses is what the code of one function, closure, top-level initializer or field default uses. It leaves
// out what the closures in it use; they are in lits.
type codeUses struct {
	name  string
	tops  []topMention    // top-level values
	calls []*FuncInstance // including the calls that the compiler makes by itself
	lits  []*LambdaInfo
	fns   []*FuncInstance // functions used as values
	made  []*types.Struct // whose field defaults run
	sigs  []*types.Func   // the types of the closures and function values that may be called
	meths []ifaceMethod   // called on interface values
	ends  []types.Type    // the types of values that may be destroyed
	types map[string]bool // the typeKeys of all expressions
	refs  bool            // it uses what a pointer type points at
}

type topMention struct {
	v    *Symbol
	span diag.Span
}

type ifaceMethod struct {
	ifc  *types.Interface
	name string
}

// useScan fills a codeUses.
//
// To tell which values are destroyed, it follows who has them. An expression whose value goes to something
// else, such as a list, a caller or an `own` parameter, is given. Any other value that is made or moved there
// may be destroyed. So may a variable, unless it is certain to be moved: in the branch that declares it, with
// no way out before that.
type useScan struct {
	a  *Analyzer
	bm *BodyMaps
	*codeUses

	branch, branches int // the current branch, and how many there were
	exits            int // how many ways out there were
	owned            map[*Symbol]ownedAt
	order            []*Symbol    // of owned
	targets          map[int]bool // whether the values that `<-` leaves a construct with are given, by TargetID
}

// ownedAt is where a variable got its value.
type ownedAt struct{ branch, exits int }

func (a *Analyzer) newUseScan(name string, bm *BodyMaps) *useScan {
	return &useScan{a: a, bm: bm, codeUses: &codeUses{name: name, types: map[string]bool{}}, owned: map[*Symbol]ownedAt{}, targets: map[int]bool{}}
}

// scanUses scans body, the body of a function with the parameters syms, or an initializer.
func (a *Analyzer) scanUses(name string, bm *BodyMaps, body ast.Expr, syms []*Symbol, params []types.FuncParam) *codeUses {
	prev := a.curBM
	a.curBM = bm
	defer func() { a.curBM = prev }()
	s := a.newUseScan(name, bm)
	for i, p := range params {
		if i < len(syms) && p.Mode == types.ModeOwn {
			s.own(syms[i])
		}
	}
	s.give(body)
	return s.finish()
}

// scanDefaults scans the default values of the fields of decl.
func (a *Analyzer) scanDefaults(name string, bm *BodyMaps, decl *ast.StructDecl) *codeUses {
	prev := a.curBM
	a.curBM = bm
	defer func() { a.curBM = prev }()
	s := a.newUseScan(name, bm)
	for _, f := range decl.Fields {
		s.give(f.Default)
	}
	return s.finish()
}

// finish notes that the variables that still have a value are destroyed.
func (s *useScan) finish() *codeUses {
	for _, sym := range s.order {
		if _, ok := s.owned[sym]; ok {
			s.destroys(sym.Type)
		}
	}
	return s.codeUses
}

// What each piece of code uses is found once, when it is first asked for.

// usesOf returns what fi uses, or nil if it has no body.
func (a *Analyzer) usesOf(fi *FuncInstance) *codeUses {
	return a.usesOnce(fi, func() *codeUses {
		if !fi.hasBody() {
			return nil
		}
		return a.scanUses(fi.Name, fi.BodyMaps, fi.Body, fi.ParamSyms, fi.Sig.Params)
	})
}

func (a *Analyzer) usesOfClosure(li *LambdaInfo) *codeUses {
	return a.usesOnce(li, func() *codeUses {
		return a.scanUses("a closure", li.BodyMaps, li.Lit.Body, li.ParamSyms, li.Sig.Params)
	})
}

// usesOfTop returns what initializing tv uses.
func (a *Analyzer) usesOfTop(tv *TopVarInit) *codeUses {
	return a.usesOnce(tv, func() *codeUses { return a.scanUses("", a.Prog.TopBodyMaps, tv.Decl.Value, nil, nil) })
}

// usesOfDefaults returns what the field defaults of st use.
func (a *Analyzer) usesOfDefaults(st *types.Struct) *codeUses {
	return a.usesOnce(st, func() *codeUses {
		bm, decl := a.Prog.StructBodyMaps[st], a.Prog.StructDecls[st]
		if bm == nil || decl == nil {
			return nil
		}
		return a.scanDefaults("the defaults of "+st.Name, bm, decl)
	})
}

func (a *Analyzer) usesOnce(of any, scan func() *codeUses) *codeUses {
	u, ok := a.uses[of]
	if !ok {
		u = scan()
		if a.uses == nil {
			a.uses = map[any]*codeUses{}
		}
		a.uses[of] = u
	}
	return u
}

func (s *useScan) info(e ast.Expr) *ExprInfo {
	if inf := s.bm.ExprInfos[e]; inf != nil {
		return inf
	}
	return &ExprInfo{Type: types.TypeInvalid}
}

// destroys notes that a value of type t may be destroyed.
func (s *useScan) destroys(t types.Type) {
	if !isPlain(t) {
		s.ends = append(s.ends, t)
	}
}

// ignores notes that `??` after e destroys the failure if e is a result that failed.
func (s *useScan) ignores(e ast.Expr) {
	if en := types.AsResult(s.info(e).OwnType()); en != nil {
		for _, f := range en.ResultFailures() {
			if f.Payload != nil {
				s.destroys(f.Payload)
			}
		}
	}
}

func (s *useScan) calling(fi *FuncInstance) {
	if fi != nil {
		s.calls = append(s.calls, fi)
	}
}

// runs notes that a function value of type t may be called.
func (s *useScan) runs(t types.Type) {
	if t == nil {
		return
	}
	if o, ok := t.(*types.Optional); ok {
		t = o.Elem
	}
	if f, ok := types.Rep(t).(*types.Func); ok {
		s.sigs = append(s.sigs, f)
	}
}

func (s *useScan) implicit(calls []implicitCall) {
	for _, c := range calls {
		s.calling(c.fi)
	}
}

func (s *useScan) name(sym *Symbol, span diag.Span) {
	switch {
	case sym == nil:
	case sym.FuncInst != nil:
		s.fns = append(s.fns, sym.FuncInst)
	case s.a.topVarMap[sym] != nil:
		s.tops = append(s.tops, topMention{sym, span})
	}
}

// own notes that the variable sym has got a value of its own.
func (s *useScan) own(sym *Symbol) {
	if sym == nil || isPlain(sym.Type) {
		return
	}
	if _, ok := s.owned[sym]; ok {
		s.destroys(sym.Type)
	}
	s.owned[sym] = ownedAt{s.branch, s.exits}
	s.order = append(s.order, sym)
}

// moves notes that the value of the variable sym is moved.
func (s *useScan) moves(sym *Symbol) {
	if at, ok := s.owned[sym]; ok && at == (ownedAt{s.branch, s.exits}) {
		delete(s.owned, sym)
	}
}

// inBranch runs f for code that may not run, or not once.
func (s *useScan) inBranch(f func()) {
	prev := s.branch
	s.branches++
	s.branch = s.branches
	f()
	s.branch = prev
}

func (s *useScan) maybe(e ast.Expr, given bool) {
	if e != nil {
		s.inBranch(func() { s.scan(e, given) })
	}
}

func (s *useScan) expr(e ast.Expr) { s.scan(e, false) }
func (s *useScan) give(e ast.Expr) { s.scan(e, true) }

// scan looks at e. If given is set, something else gets its value.
func (s *useScan) scan(e ast.Expr, given bool) {
	if e == nil {
		return
	}
	inf := s.info(e)
	if t := inf.OwnType(); t != nil && t != types.TypeInvalid {
		s.types[typeKey(t)] = true
	}
	if inf.TargetID != 0 {
		s.targets[inf.TargetID] = given
	}
	if inf.Pointer != nil {
		s.refs = true
		for _, p := range inf.Pointer.Steps {
			s.calling(p.Target)
		}
	}
	made := func() {
		if !given {
			s.destroys(inf.OwnType())
		}
	}
	switch v := e.(type) {
	case *ast.IdentExpr:
		s.name(inf.Sym, v.Span)
		if inf.MovedLocal != nil {
			s.moves(inf.MovedLocal)
			made()
		}
	case *ast.MemberExpr:
		s.name(inf.Sym, v.Span)
		s.expr(s.a.resolvedMemberBase(v))
		if inf.MovesField {
			made()
		}
	case *ast.SliceExpr:
		s.expr(v.Base)
		s.expr(v.Low)
		s.expr(v.High)
	case *ast.IndexExpr:
		if c := inf.IndexCall; c != nil {
			s.scan(c, given)
			return
		}
		s.expr(v.Base)
		s.expr(v.Index)
	case *ast.UnsafeExpr:
		s.scan(v.Expr, given)
	case *ast.ComptimeExpr:
		if s.bm.ComptimeVals[v] == nil {
			s.scan(v.Expr, given)
		}
	case *ast.UnaryExpr:
		if c := inf.RefCall; c != nil {
			s.scan(c, given)
			return
		}
		s.scan(v.Operand, given && v.Op == token.KwOwn)
	case *ast.BinaryExpr:
		switch v.Op {
		case token.QuestQuest:
			s.scan(v.Left, given)
			s.ignores(v.Left)
			s.maybe(v.Right, given)
		case token.KwAnd, token.KwOr:
			s.expr(v.Left)
			s.maybe(v.Right, false)
		default:
			s.expr(v.Left)
			s.expr(v.Right)
		}
		if inf.OpMethod != nil {
			s.calling(inf.OpMethod)
			made()
		}
	case *ast.InterpStringExpr:
		for _, x := range v.Exprs {
			s.expr(x)
		}
	case *ast.VecLit:
		s.elems(v.Elems)
		made()
	case *ast.ArrayLit:
		s.elems(v.Elems)
		made()
	case *ast.SetLit:
		s.elems(v.Elems)
		made()
	case *ast.TupleLit:
		s.elems(v.Elems)
		made()
	case *ast.MapLit:
		for _, en := range v.Entries {
			s.give(en.Key)
			s.give(en.Value)
		}
		made()
	case *ast.StructLit:
		for _, f := range v.Fields {
			s.give(f.Value)
		}
		if inf.StructType != nil && len(v.Fields) < len(inf.StructType.Fields) {
			s.made = append(s.made, inf.StructType)
		}
		made()
	case *ast.RangeExpr:
		s.expr(v.Low)
		s.expr(v.High)
	case *ast.CallExpr:
		s.call(v, inf)
		if !inf.Loan && !inf.PlaceCall {
			made()
		}
	case *ast.FuncLit:
		if li := inf.Lambda; li != nil && li.BodyMaps != nil {
			s.lits = append(s.lits, li)
			for _, c := range li.Captures {
				if !c.Borrowed {
					s.moves(c.OuterSym)
				}
			}
		}
		made()
	case *ast.BlockExpr:
		for _, st := range v.Stmts {
			s.stmt(st)
		}
		s.scan(v.Tail, given)
	case *ast.StmtBodyExpr:
		s.stmt(v.Stmt)
	case *ast.IfExpr:
		if b, ok := s.bm.ComptimeIfBranch[v]; ok && v.IsComptime {
			switch b {
			case 0:
				s.scan(v.Then, given)
			case 1, 2:
				s.scan(v.Else, given)
			}
			return
		}
		s.expr(v.Cond)
		s.name(s.bm.IfOriginSyms[v], v.Span) // of `if(x?)`, which has no Cond
		s.maybe(v.Then, given)
		s.maybe(v.Else, given)
	case *ast.MatchExpr:
		s.match(v, given)
	case *ast.LockExpr:
		s.expr(v.Subject)
		if li := s.bm.Locks[v]; li != nil {
			for _, c := range []*ast.CallExpr{li.Acquire, li.Release, li.Wait, li.TimeoutNanos} {
				if c != nil {
					s.expr(c)
				}
			}
		}
		s.expr(v.When)
		s.expr(v.Timeout)
		s.scan(v.Body, given)
	case *ast.ForExpr:
		if u := s.bm.ComptimeForUnrolls[v]; u != nil {
			for _, it := range u.Iters {
				s.maybe(it.Body, true)
			}
		} else {
			s.loop(v.CondOrIter, v.RangeEnd, v.Body, v.Else, given)
		}
		made()
	case *ast.WhileExpr:
		s.loop(v.CondOrIter, v.RangeEnd, v.Body, v.Else, given)
		made()
	}
	s.implicit(s.a.implicitCalls(s.bm, e))
}

func (s *useScan) elems(es []ast.Expr) {
	for _, e := range es {
		s.give(e)
	}
}

func (s *useScan) loop(iter, end, body, els ast.Expr, given bool) {
	s.inBranch(func() {
		s.expr(iter)
		s.expr(end)
		s.give(body)
	})
	s.maybe(els, given)
}

func (s *useScan) stmt(st ast.Stmt) {
	switch v := st.(type) {
	case *ast.ExprStmt:
		s.expr(v.Expr)
	case *ast.UnwindStmt:
		given := true // to the caller
		if ui := s.bm.UnwindInfos[v]; ui != nil && !ui.IsContinue {
			if g, ok := s.targets[ui.TargetID]; ok {
				given = g
			}
		}
		s.scan(v.Value, given)
		s.exits++
	case *ast.VarStmt:
		if v.Scoped {
			s.expr(v.Value)
		} else {
			s.give(v.Value)
		}
		if v.FallbackUnwind != nil {
			s.ignores(v.Value)
			s.inBranch(func() { s.stmt(v.FallbackUnwind) })
		}
		if v.Scoped || v.Value == nil || s.info(v.Value).Lent {
			return
		}
		syms := s.bm.UnpackVarSymbols[v]
		if !v.IsUnpack {
			syms = []*Symbol{s.bm.VarSymbols[v]}
		}
		for _, sym := range syms {
			if sym == nil { // `_`
				s.destroys(s.info(v.Value).OwnType())
			}
			s.own(sym)
		}
	case *ast.AssignStmt:
		s.give(v.Value)
		targets := v.UnpackTargets
		if !v.IsUnpack {
			targets = []ast.Expr{v.Target}
		}
		for _, t := range targets {
			if ie, ok := unwrapExprWrappers(t).(*ast.IndexExpr); ok && s.info(ie).IndexAssignCall != nil {
				s.expr(s.info(ie).IndexAssignCall)
				if v.Op == token.Assign {
					continue
				}
			}
			s.expr(t)
			s.destroys(s.info(t).OwnType()) // the old value, and later the new one
		}
		if !v.IsUnpack {
			s.calling(s.info(v.Target).OpMethod)
		}
		s.implicit(s.a.implicitInsert(s.bm, v))
		if v.FallbackUnwind != nil {
			s.ignores(v.Value)
			s.inBranch(func() { s.stmt(v.FallbackUnwind) })
		}
	}
}

func (s *useScan) match(v *ast.MatchExpr, given bool) {
	for _, e := range v.Scrutinees {
		s.expr(e)
	}
	arms := v.Arms
	if m, ok := s.bm.MatchArms[v]; ok {
		arms = m
	}
	chosen, comptime := s.bm.ComptimeMatchArm[v]
	for i, arm := range arms {
		if comptime && i != chosen {
			continue
		}
		for _, c := range arm.Cases {
			for j, pat := range c.Patterns {
				var subject ast.Expr // `match:` has none
				if j < len(v.Scrutinees) {
					subject = v.Scrutinees[j]
				}
				s.pattern(pat, subject)
			}
		}
		s.maybe(arm.Body, given)
	}
}

func (s *useScan) pattern(pat ast.Pattern, subject ast.Expr) {
	switch p := pat.(type) {
	case *ast.ExprPattern:
		s.expr(p.Expr)
		s.implicit(s.a.implicitPatternCalls(s.bm, p, subject))
	case *ast.ContainsPattern:
		s.expr(p.Container)
		s.implicit(s.a.implicitPatternCalls(s.bm, p, subject))
	case *ast.MethodPattern:
		if mi := s.bm.MethodPatterns[p]; mi != nil && s.bm.BareVariantPatterns[p] == nil {
			s.expr(mi.Call)
		}
	}
}

func (s *useScan) call(v *ast.CallExpr, inf *ExprInfo) {
	callee := s.a.resolvedCallee(v)
	var params []types.FuncParam
	switch inf.CallKind {
	case CallDirectFunc:
		s.calling(inf.TargetFunc)
		if inf.TargetFunc != nil {
			params = inf.TargetFunc.Sig.Params
		}
	case CallInterfaceMethod:
		if m := inf.InterfaceMeth; m != nil {
			params = append([]types.FuncParam{{Mode: m.RecvMode}}, m.Params...)
			if ifc := s.a.calledInterface(s.bm, inf); ifc != nil {
				s.meths = append(s.meths, ifaceMethod{ifc, m.Name})
			}
		}
	case CallClosureValue:
		s.expr(callee)
		s.runs(s.info(callee).Type)
		if f, ok := types.Rep(s.info(callee).Type).(*types.Func); ok {
			params = f.Params
		}
	}
	off := 0
	if recv := inf.MethodRecv; recv != nil {
		mode := inf.MethodRecvMode
		if len(params) > 0 {
			mode, off = params[0].Mode, 1
		}
		s.scan(recv, mode == types.ModeOwn)
		if params == nil && mode == types.ModeMut { // may destroy what is in it
			s.destroys(s.info(recv).Type)
		}
	} else if mem, ok := callee.(*ast.MemberExpr); ok && params == nil && inf.TargetFunc == nil && s.info(mem).Sym == nil {
		s.expr(mem.Base)
	}
	for i, x := range v.Args {
		u, _ := x.(*ast.UnaryExpr)
		given := u != nil && u.Op == token.KwOwn || inf.CallKind == CallEnumVariant || inf.CallKind == CallInterfaceBox || inf.CallKind == CallTypeConvert
		if i+off < len(params) {
			given = params[i+off].Mode == types.ModeOwn
		}
		s.scan(x, given)
		if inf.CallKind == CallExternC {
			s.runs(s.info(s.a.stripArg(x)).Type)
		}
	}
}
