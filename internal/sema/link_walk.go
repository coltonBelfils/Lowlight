package sema

import (
	"lowlight/internal/ast"
	"lowlight/internal/diag"
	"lowlight/internal/token"
	"lowlight/internal/types"
)

// The links of statements and expressions (links.go).

func (w *linkWalk) info(e ast.Expr) *ExprInfo {
	if inf := w.bm.ExprInfos[e]; inf != nil {
		return inf
	}
	return &ExprInfo{Type: types.TypeInvalid}
}

func (w *linkWalk) declare(s *Symbol) {
	if s == nil {
		return
	}
	if _, ok := w.st.decls[s]; !ok {
		w.st.decls[s] = linkDecl{scope: w.scope, order: len(w.st.decls)}
	}
}

// block walks the block that node stands for, which is at span.
func (w *linkWalk) block(node any, span diag.Span, fn func()) {
	prev := w.scope
	key := linkScopeKey{prev, node}
	w.scope = w.st.scopes[key]
	if w.scope == nil {
		w.scope = &linkScope{outer: prev, body: prev.body, span: span}
		w.st.scopes[key] = w.scope
	}
	fn()
	w.scope = prev
}

func (w *linkWalk) assignVar(s *Symbol, vals links, span diag.Span) {
	if s != nil {
		w.declare(s)
		w.store(linkPlace{vars: map[*Symbol]bool{s: true}}, vals, span, "")
	}
}

// bind declares s as a name for a part of p, or for a part of vals if that is a new value.
func (w *linkWalk) bind(s *Symbol, p linkPlace, vals links) {
	if s == nil {
		return
	}
	w.declare(s)
	if s.BindKind != BindOwned && !isPlain(s.Type) || s.BindKind == BindMutBorrow {
		w.standFor(s, p)
	}
	set := w.st.vars[s]
	w.addTo(&set, w.fit(vals, s.Type))
	w.st.vars[s] = set
}

func (w *linkWalk) stmt(s ast.Stmt) {
	defer func(prev diag.Span) { w.stmtAt = prev }(w.stmtAt)
	outer := w.stmtAt
	w.stmtAt = s.GetSpan()
	switch v := s.(type) {
	case *ast.ExprStmt:
		w.expr(v.Expr)
	case *ast.UnwindStmt:
		vals := w.expr(v.Value)
		inf := w.bm.UnwindInfos[v]
		if len(vals) == 0 || inf == nil {
			return
		}
		if inf.TargetKind == ast.UnwindFunc {
			w.returned(vals, v.Span)
			return
		}
		w.stmtAt = outer
		w.use(vals, v.Span)
		set := w.st.yields[inf.TargetID]
		w.addTo(&set, vals)
		w.st.yields[inf.TargetID] = set
	case *ast.VarStmt:
		each := w.unpacked(v.Value, v.IsUnpack, len(w.bm.UnpackVarSymbols[v]))
		vals := each[0]
		if v.FallbackUnwind != nil {
			w.stmt(v.FallbackUnwind)
		}
		if v.IsUnpack {
			for i, s := range w.bm.UnpackVarSymbols[v] {
				w.assignVar(s, each[min(i, len(each)-1)], v.Span)
			}
			return
		}
		if s := w.bm.VarSymbols[v]; s != nil {
			w.assignVar(s, vals, v.Span)
			if v.Scoped {
				for _, e := range w.bm.results(v.Value) {
					w.standFor(s, w.place(e))
				}
			}
		}
	case *ast.AssignStmt:
		w.assign(v)
	}
}

// unpacked walks the value e of a statement. For an `unpack` of a tuple literal into n targets it returns
// what each element holds, and otherwise one value for everything.
func (w *linkWalk) unpacked(e ast.Expr, unpack bool, n int) []links {
	if t, ok := e.(*ast.TupleLit); ok && unpack && len(t.Elems) == n && n > 0 {
		var each []links
		for _, x := range t.Elems {
			each = append(each, w.expr(x))
		}
		return each
	}
	return []links{w.expr(e)}
}

func (w *linkWalk) assign(v *ast.AssignStmt) {
	each := w.unpacked(v.Value, v.IsUnpack, len(v.UnpackTargets))
	targets := v.UnpackTargets
	if !v.IsUnpack {
		targets = []ast.Expr{v.Target}
	}
	w.assigns(v, targets)
	for i, t := range targets {
		w.expr(t)
		if ie, ok := unwrapExprWrappers(t).(*ast.IndexExpr); ok {
			if c := w.info(ie).IndexAssignCall; c != nil {
				w.call(c)
				continue
			}
		}
		w.changedAt(t, v.Span)
		w.store(w.place(t), each[min(i, len(each)-1)], v.Span, "")
	}
	if fi := w.info(v.Target).OpMethod; fi != nil {
		w.opCall(fi, v.Span, v.Target, v.Value)
	}
	w.implicit(w.a.implicitInsert(w.bm, v))
	if v.FallbackUnwind != nil {
		w.stmt(v.FallbackUnwind)
	}
}

func (w *linkWalk) opCall(fi *FuncInstance, span diag.Span, operands ...ast.Expr) links {
	var args []linkArg
	for i, e := range operands {
		if i < len(fi.Sig.Params) {
			args = append(args, w.arg(e, fi.Sig.Params[i]))
		}
	}
	return w.callFunc(fi, args, fi.Sig.Ret, span)
}

// expr walks e and returns what its value holds.
func (w *linkWalk) expr(e ast.Expr) links {
	if e == nil {
		return nil
	}
	inf := w.info(e)
	if inf.through() && !inf.Pointer.Raw {
		w.own(e)
		return w.fit(w.load(w.place(e)), inf.Type)
	}
	vals := w.own(e)
	w.implicit(w.a.implicitCalls(w.bm, e))
	if w.bm.ComptimeVals[e] != nil {
		vals = join(vals, links{someCode: true})
	}
	return w.fit(vals, inf.OwnType())
}

func (w *linkWalk) all(es ...ast.Expr) links {
	var out links
	for _, e := range es {
		out = join(out, w.expr(e))
	}
	return out
}

// implicit makes calls that the compiler makes by itself. They return nothing that refers to something new.
func (w *linkWalk) implicit(calls []implicitCall) {
	for _, c := range calls {
		args := make([]linkArg, len(c.fi.Sig.Params))
		for i, p := range c.fi.Sig.Params {
			args[i].par = p
			if i < len(c.args) && c.args[i] != nil && w.leads(w.info(c.args[i]).OwnType()) {
				args[i] = w.arg(c.args[i], p)
			}
		}
		w.callFunc(c.fi, args, c.fi.Sig.Ret, c.span)
	}
}

// own is expr for the value of e itself, before a pointer in it is followed.
func (w *linkWalk) own(e ast.Expr) links {
	inf := w.info(e)
	switch v := e.(type) {
	case *ast.IdentExpr:
		s := inf.Sym
		switch {
		case s == nil:
		case s.FuncInst != nil:
			return links{link{kind: linkCode, code: w.stateOf(s.FuncInst).fn}: true}
		case s.IsTopLevel || s.ConstVal != nil:
			return links{someCode: true}
		default:
			return w.load(linkPlace{vars: map[*Symbol]bool{s: true}})
		}
	case *ast.MemberExpr:
		if s := inf.Sym; s != nil && s.FuncInst != nil {
			return links{link{kind: linkCode, code: w.stateOf(s.FuncInst).fn}: true}
		} else if s != nil {
			return links{someCode: true}
		}
		base := w.a.resolvedMemberBase(v)
		vals := w.expr(base)
		if inf.SiblingCall != nil {
			return w.siblingValue(v, inf)
		}
		if p := w.base(base); !p.empty() {
			return w.load(p)
		}
		return vals
	case *ast.IndexExpr:
		if c := inf.IndexCall; c != nil {
			return w.expr(c)
		}
		vals := w.expr(v.Base)
		w.expr(v.Index)
		if p := w.base(v.Base); !p.empty() {
			return w.load(p)
		}
		return vals
	case *ast.SliceExpr:
		vals := w.expr(v.Base)
		w.expr(v.Low)
		w.expr(v.High)
		if p := w.base(v.Base); !p.empty() {
			return w.load(p)
		}
		return vals
	case *ast.UnsafeExpr:
		w.unsafe++
		defer func() { w.unsafe-- }()
		return w.expr(v.Expr)
	case *ast.ComptimeExpr:
		if w.bm.ComptimeVals[v] == nil {
			return w.expr(v.Expr)
		}
	case *ast.UnaryExpr:
		if inf.RefCall != nil {
			return w.expr(inf.RefCall)
		}
		vals := w.expr(v.Operand)
		if v.Op == token.Star {
			if p := w.place(v); !p.empty() {
				return w.load(p)
			}
		}
		return vals
	case *ast.BinaryExpr:
		vals := w.all(v.Left, v.Right)
		if inf.OpMethod != nil {
			return w.opCall(inf.OpMethod, v.Span, v.Left, v.Right)
		}
		return vals
	case *ast.InterpStringExpr:
		w.all(v.Exprs...)
	case *ast.VecLit:
		return w.all(v.Elems...)
	case *ast.ArrayLit:
		return w.all(v.Elems...)
	case *ast.SetLit:
		return w.all(v.Elems...)
	case *ast.TupleLit:
		return w.all(v.Elems...)
	case *ast.MapLit:
		var out links
		for _, en := range v.Entries {
			out = join(out, w.all(en.Key, en.Value))
		}
		return out
	case *ast.StructLit:
		var out links
		for _, f := range v.Fields {
			vals := w.expr(f.Value)
			w.checkSiblingLit(inf.StructType, f.Name, vals, f.Value.GetSpan())
			out = join(out, vals)
		}
		if st := inf.StructType; st != nil && len(v.Fields) < len(st.Fields) {
			out = join(out, links{someCode: true}, w.boundDefaults(v, st)) // from a default
		}
		return out
	case *ast.RangeExpr:
		return w.all(v.Low, v.High)
	case *ast.CallExpr:
		return w.call(v)
	case *ast.FuncLit:
		return w.closure(v, inf.Lambda)
	case *ast.BlockExpr:
		var out links
		if v.Unsafe {
			w.unsafe++
			defer func() { w.unsafe-- }()
		}
		w.block(v, v.Span, func() {
			for _, s := range v.Stmts {
				w.stmt(s)
			}
			out = w.expr(v.Tail)
			if v.Tail != nil {
				w.use(out, v.Tail.GetSpan())
			}
		})
		return w.yielded(inf, out)
	case *ast.StmtBodyExpr:
		w.block(v, v.Stmt.GetSpan(), func() { w.stmt(v.Stmt) })
	case *ast.IfExpr:
		return w.yielded(inf, w.ifExpr(v))
	case *ast.MatchExpr:
		return w.yielded(inf, w.match(v))
	case *ast.LockExpr:
		return w.yielded(inf, w.lock(v))
	case *ast.ForExpr:
		if u := w.bm.ComptimeForUnrolls[v]; u != nil {
			var out links
			w.repeats(v.Span)
			for _, it := range u.Iters {
				vals := w.expr(it.Body)
				if st := u.CollectStruct; st != nil && it.TargetIdx < len(st.Fields) {
					w.checkSiblingLit(st, st.Fields[it.TargetIdx].Name, w.yielded(inf, vals), v.Span)
				}
				out = join(out, vals)
			}
			return w.yielded(inf, out)
		}
		return w.yielded(inf, w.loop(v, v.Kind, v.CondOrIter, v.RangeEnd, w.bm.ForSymbols[v], v.Body, v.Else))
	case *ast.WhileExpr:
		return w.yielded(inf, w.loop(v, v.Kind, v.CondOrIter, v.RangeEnd, w.bm.WhileSymbols[v], v.Body, v.Else))
	}
	return nil
}

func (w *linkWalk) yielded(inf *ExprInfo, vals links) links {
	return join(vals, w.st.yields[inf.TargetID])
}

func (w *linkWalk) loop(v ast.Expr, kind ast.ForKind, iter, end ast.Expr, syms [2]*Symbol, body, els ast.Expr) links {
	var out links
	if kind == ast.ForIter && isBuiltinIndexBase(w.a.followed(w.info(iter).Type)) {
		w.repeats(body.GetSpan()) // what it goes over is found once
	} else {
		w.repeats(v.GetSpan())
	}
	w.block(v, v.GetSpan(), func() {
		at := w.stmtAt
		if w.a.takenPart(iter) != nil {
			at = v.GetSpan()
		} else if kind == ast.ForCond {
			at = iter.GetSpan()
		}
		var vals links
		w.during(at, func() { vals = w.all(iter, end) })
		if kind == ast.ForIter {
			p := w.base(iter)
			vals = join(vals, w.load(p))
			t := w.a.followed(w.info(iter).Type)
			if _, ok := t.(*types.Optional); !ok && !isBuiltinIndexBase(t) {
				vals = w.reach(vals) // what the type's own iterator gives
			}
			for _, s := range syms {
				w.bind(s, p, vals)
			}
		}
		out = w.expr(body)
	})
	return join(out, w.expr(els))
}

// during runs fn, in which what is used stays in use until the end of at.
func (w *linkWalk) during(at diag.Span, fn func()) {
	prev := w.stmtAt
	w.stmtAt = at
	fn()
	w.stmtAt = prev
}

func (w *linkWalk) ifExpr(v *ast.IfExpr) links {
	if v.IsComptime {
		if b, ok := w.bm.ComptimeIfBranch[v]; ok {
			switch b {
			case 0:
				return w.expr(v.Then)
			case 1, 2:
				return w.expr(v.Else)
			}
			return nil
		}
	}
	var vals, out links
	if v.Cond != nil {
		at := v.Cond.GetSpan()
		if w.bm.IfUnwrapSyms[v] != nil {
			at.End = v.Then.GetSpan().End
		}
		w.during(at, func() { vals = w.expr(v.Cond) })
	}
	if v.Else != nil {
		w.arms(v.Then.GetSpan(), v.Else.GetSpan())
	}
	w.block(v, v.Then.GetSpan(), func() {
		if s := w.bm.IfUnwrapSyms[v]; s != nil {
			var p linkPlace
			if v.Cond != nil {
				p = w.place(v.Cond)
			} else if orig := w.bm.IfOriginSyms[v]; orig != nil {
				p = linkPlace{vars: map[*Symbol]bool{orig: true}}
			}
			w.bind(s, p, join(vals, w.load(p)))
		}
		out = w.expr(v.Then)
	})
	return join(out, w.expr(v.Else))
}

func (w *linkWalk) match(v *ast.MatchExpr) links {
	arms := v.Arms
	if m, ok := w.bm.MatchArms[v]; ok {
		arms = m
	}
	vals := make([]links, len(v.Scrutinees))
	places := make([]linkPlace, len(v.Scrutinees))
	for i, s := range v.Scrutinees {
		at := w.stmtAt
		if t := w.info(s).OwnType(); isPlain(t) && !typeMayHoldArenaRef(t) {
			at = s.GetSpan()
		}
		w.during(at, func() { vals[i] = w.expr(s) })
		places[i] = w.base(s)
		vals[i] = join(vals[i], w.load(places[i]))
	}
	chosen, comptime := w.bm.ComptimeMatchArm[v]
	var out links
	var spans []diag.Span
	for i := range arms {
		arm := &arms[i]
		if comptime && i != chosen {
			continue
		}
		spans = append(spans, arm.Body.GetSpan())
		w.block(arm, arm.Body.GetSpan(), func() {
			for _, c := range arm.Cases {
				for j, pat := range c.Patterns {
					if j < len(vals) {
						w.pattern(pat, v.Scrutinees[j], places[j], vals[j])
					} else {
						w.pattern(pat, nil, linkPlace{}, nil)
					}
				}
			}
			out = join(out, w.expr(arm.Body))
		})
	}
	w.arms(spans...)
	return out
}

func (w *linkWalk) pattern(pat ast.Pattern, subject ast.Expr, p linkPlace, vals links) {
	switch v := pat.(type) {
	case *ast.ExprPattern:
		w.expr(v.Expr)
		w.implicit(w.a.implicitPatternCalls(w.bm, v, subject))
	case *ast.ContainsPattern:
		w.expr(v.Container)
		w.implicit(w.a.implicitPatternCalls(w.bm, v, subject))
	case *ast.MethodPattern:
		if vp := w.bm.BareVariantPatterns[v]; vp != nil {
			w.pattern(vp, subject, p, vals)
		} else if mi := w.bm.MethodPatterns[v]; mi != nil {
			w.call(mi.Call)
		}
	case *ast.VariantPattern:
		for _, s := range w.bm.PatternSyms[v] {
			w.bind(s, p, vals)
		}
	}
}

func (w *linkWalk) lock(v *ast.LockExpr) links {
	vals := w.expr(v.Subject)
	var out links
	w.block(v, v.Span, func() {
		if li := w.bm.Locks[v]; li != nil {
			p := w.base(v.Subject)
			p.held = true
			w.bind(li.Var, p, join(vals, w.load(p)))
			for _, c := range []*ast.CallExpr{li.Acquire, li.Wait, li.Release} {
				if c != nil {
					w.expr(c)
				}
			}
		}
		w.all(v.When, v.Timeout)
		out = w.expr(v.Body)
	})
	return out
}

func (w *linkWalk) closure(v *ast.FuncLit, li *LambdaInfo) links {
	if li == nil {
		return nil
	}
	key := litKey{w.bm, v}
	b := w.st.lits[key]
	if b == nil {
		b = &linkBody{name: "this closure", lit: li, syms: li.ParamSyms, sig: li.Sig.Params, body: v.Body, bm: li.BodyMaps, scope: &linkScope{outer: w.scope, span: v.Span}, state: w.st, facts: w.a.litFacts[key], out: links{}}
		b.scope.body = b
		if b.bm == nil {
			b.bm = w.bm
		}
		w.st.lits[key] = b
		w.grew = true
	}
	inner := &linkWalk{linker: w.linker, st: w.st, body: b, bm: b.bm, scope: b.scope, unsafe: w.unsafe, stmtAt: v.Body.GetSpan()}
	for _, s := range b.syms {
		inner.declare(s)
	}
	w.repeats(v.Span)
	prev := w.a.curBM
	w.a.curBM = b.bm
	inner.returned(inner.expr(v.Body), v.Body.GetSpan())
	w.a.curBM = prev
	return links{link{kind: linkCode, code: b}: true}
}
