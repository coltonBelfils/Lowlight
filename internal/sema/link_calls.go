package sema

import (
	"maps"
	"slices"
	"strings"

	"lowlight/internal/ast"
	"lowlight/internal/diag"
	"lowlight/internal/token"
	"lowlight/internal/types"
)

// What calls do with the links in their arguments (links.go).

func (w *linkWalk) arg(e ast.Expr, p types.FuncParam) linkArg {
	inner := w.a.stripArg(e)
	arg := linkArg{par: p, vals: w.expr(inner), path: strings.Join(w.path(inner), "."), expr: e, stays: w.info(e).RefArg && w.a.leadsByFields(inner)}
	if p.Mode == types.ModeOwn {
		return arg
	}
	arg.at = w.place(inner)
	if inf := w.info(inner); inf.Pointer != nil && inf.Pointer.Opt || p.Type != nil && !isOptional(p.Type) && isOptional(inf.Type) {
		arg.at = w.base(inner)
		arg.vals = join(arg.vals, w.load(arg.at))
	}
	return arg
}

func isOptional(t types.Type) bool {
	_, ok := t.(*types.Optional)
	return ok
}

func (w *linkWalk) call(v *ast.CallExpr) links {
	inf := w.info(v)
	if inf.SiblingCall != nil {
		w.expr(inf.MethodRecv)
		return w.siblingValue(v, inf)
	}
	callee := w.a.resolvedCallee(v)
	var params []types.FuncParam
	known := true
	switch inf.CallKind {
	case CallDirectFunc:
		if inf.TargetFunc != nil {
			params = inf.TargetFunc.Sig.Params
		}
	case CallInterfaceMethod:
		if m := inf.InterfaceMeth; m != nil {
			params = append([]types.FuncParam{{Mode: m.RecvMode}}, m.Params...)
		}
	case CallClosureValue:
		if sig, _ := types.Rep(w.info(callee).OwnType()).(*types.Func); sig != nil {
			params = sig.Params
		}
	default:
		known = false
	}
	var args []linkArg
	off := 0
	if recv := inf.MethodRecv; recv != nil {
		p := types.FuncParam{Mode: inf.MethodRecvMode, Type: w.a.followed(w.info(recv).Type)}
		if known && len(params) > 0 {
			p, off = params[0], 1
		}
		arg := linkArg{par: p, path: strings.Join(w.path(recv), "."), expr: recv}
		arg.vals = w.expr(recv)
		arg.at = w.base(recv)
		if !arg.at.empty() {
			arg.vals = join(arg.vals, w.load(arg.at))
		}
		args = append(args, arg)
	} else if mem, ok := callee.(*ast.MemberExpr); ok && !known && w.info(mem.Base).Type != types.TypeInvalid && w.info(mem).Sym == nil {
		args = append(args, linkArg{par: types.FuncParam{Mode: inf.MethodRecvMode, Type: w.info(mem.Base).Type}, vals: w.expr(mem.Base), at: w.base(mem.Base), expr: mem.Base})
	}
	for i, e := range v.Args {
		p := types.FuncParam{Type: w.info(w.a.stripArg(e)).OwnType()}
		if u, ok := e.(*ast.UnaryExpr); ok && u.Op == token.Amp && w.a.takenRef(u) == nil {
			p.Mode = types.ModeMut
		} else if ok && u.Op == token.KwOwn || inf.CallKind == CallEnumVariant {
			p.Mode = types.ModeOwn
		}
		if known && i+off < len(params) {
			p = params[i+off]
		}
		args = append(args, w.arg(e, p))
	}
	from, _ := calledSources(inf, func() types.Type { return w.info(callee).OwnType() })
	for i := range args {
		args[i].source = from.Has(i) && !inf.Loan
		for k := range args {
			if args[i].par.KeptBy.Has(k) {
				w.keep(args[k].at, args[k].path, args[i].vals, v.Span)
			}
		}
		if args[i].par.Mode == types.ModeMut {
			w.changedAt(args[i].expr, v.Span)
		}
		if sendsAway(args[i].par) {
			for l := range w.held(args[i].vals) {
				w.keptForGood(l, v.Span, "")
			}
		}
	}
	prev := w.callExpr
	w.callExpr = v
	out := w.callWith(v, inf, callee, args)
	w.callExpr = prev
	if inf.PlaceCall {
		return out // only finds a place, which what stands around it reads or changes
	}
	at := w.stmtAt
	if e := w.bm.LendEnd[v]; e != nil && e.GetSpan().End.Offset < at.End.Offset {
		at = e.GetSpan()
	}
	w.during(at, func() { w.use(out, v.Span) })
	return out
}

// callWith makes the call v, whose arguments are known.
func (w *linkWalk) callWith(v *ast.CallExpr, inf *ExprInfo, callee ast.Expr, args []linkArg) links {
	switch inf.CallKind {
	case CallDirectFunc:
		if inf.TargetFunc != nil {
			return w.callFunc(inf.TargetFunc, args, inf.OwnType(), v.Span)
		}
	case CallClosureValue:
		fns := w.expr(callee)
		w.runsHere(fns)
		return w.callValue(fns, args, inf.OwnType(), v.Span)
	case CallInterfaceMethod:
		if m := inf.InterfaceMeth; m != nil {
			ifc := w.a.calledInterface(w.bm, inf)
			if ifc == nil {
				break
			}
			var out links
			for _, fi := range w.a.methodsBehind(ifc, m.Name) {
				out = join(out, w.callFunc(fi, args, inf.OwnType(), v.Span))
			}
			return out
		}
	case CallEnumVariant, CallTypeConvert, CallInterfaceBox:
		var out links
		for _, a := range args {
			out = join(out, a.vals)
		}
		return out
	}
	return w.callUnknown("", args, inf.OwnType(), nil, v.Span)
}

// matters reports whether a call with these arguments can do anything to links.
func (w *linkWalk) matters(args []linkArg) bool {
	for _, a := range args {
		if len(a.vals) > 0 || !a.at.nowhere() {
			return true
		}
	}
	return false
}

func (w *linkWalk) callFunc(fi *FuncInstance, args []linkArg, ret types.Type, span diag.Span) links {
	if !w.matters(args) && !w.hasCode(ret) && !(w.binds && w.pointees(ret).drops) {
		return nil
	}
	f := w.a.reach(fi)
	if fi.Body == nil || fi.BodyMaps == nil || f == nil || f.unsafe {
		args = slices.Clone(args)
		for i := range args {
			args[i].source = fi.Sig.From.Has(i) && !fi.Sig.Loan
		}
		if st := w.fns[fi]; st != nil {
			w.applyStores(st, args, map[linkHome]links{}, span) // as far as it can be known
		}
		code := &unknownCode{follows: w.followsRefs(fi), named: !w.a.inStd(fi.DeclSpan.Start.File)}
		if f != nil && code.follows {
			w.addChanges(code, f)
		}
		out := w.callUnknown(fi.Name, args, ret, code, span)
		if w.binds && fi.hasBody() && code.named {
			// `unsafe` takes over what references may do, but not which thread destroys what the function makes.
			st := w.stateOf(fi)
			in := w.walkOf(st)
			out = join(out, w.substituteAll(st, handedDrops(in.handed(in.fit(st.fn.out, ret))), args, nil))
		}
		return out
	}
	return w.apply(w.stateOf(fi), args, ret, span)
}

// apply does what the function of st does to args, and returns its result.
func (w *linkWalk) apply(st *linkState, args []linkArg, ret types.Type, span diag.Span) links {
	results := map[linkHome]links{}
	for callee, c := range st.calls {
		var with []linkArg
		for _, a := range c.args {
			b := linkArg{par: a.par, source: a.source, vals: w.substituteAll(st, a.vals, args, results)}
			b.at = w.substitutePlace(st, a.at, args, results)
			with = append(with, b)
		}
		if fns := w.substitute(st, callee, args, results); len(fns) > 0 {
			results[callee.home] = join(results[callee.home], w.callValue(fns, with, c.ret, span))
		}
	}
	w.applyStores(st, args, results, span)
	return w.fit(w.substituteAll(st, st.fn.out, args, results), ret)
}

// applyStores stores in args what the function of st stores there.
func (w *linkWalk) applyStores(st *linkState, args []linkArg, results map[linkHome]links, span diag.Span) {
	name := st.fn.name
	for k := range st.stores {
		into, val := w.substitute(st, k[0], args, results), w.substitute(st, k[1], args, results)
		if len(into) > 0 && len(val) > 0 {
			w.store(linkPlace{in: into}, val, span, name)
		}
	}
	for v := range st.kept {
		for l := range w.held(w.substitute(st, v, args, results)) {
			if v.dropped {
				w.keptForGood(l, span, name)
			} else {
				w.storedBehindHandle(l, span, name)
			}
		}
	}
	for v := range st.runs {
		if i := v.home.idx; i < len(args) && !(st.unsafe && w.a.inStd(st.fn.fi.DeclSpan.Start.File) && runsAway(args[i].par.Type)) {
			w.runsHere(w.substitute(st, v, args, results))
		}
	}
	for v := range st.sent {
		w.handOver(w.substitute(st, v, args, results), span, name, howSent)
	}
	for i, s := range st.fn.syms {
		if s == nil || i >= len(args) || args[i].at.empty() {
			continue
		}
		added := links{}
		for v := range st.vars[s] {
			if v.kind != linkValue || v.home.kind != homeBehind || v.home.idx != i || v.via != linkUnknown {
				added[v] = true
			}
		}
		w.store(args[i].at, w.substituteAll(st, added, args, results), span, name)
	}
}

func (w *linkWalk) substituteAll(st *linkState, ls links, args []linkArg, results map[linkHome]links) links {
	var out links
	for l := range ls {
		out = join(out, w.substitute(st, l, args, results))
	}
	return out
}

// substitute returns what l, seen from inside the function of st called with args, is here.
func (w *linkWalk) substitute(st *linkState, l link, args []linkArg, results map[linkHome]links) links {
	switch {
	case l.kind == linkCode:
		w.bring(st, l, args, results)
		return links{l: true}
	case l == someCode:
		return links{l: true}
	case l.kind == linkBound:
		l.code = nil
		return w.putHere(links{l: true})
	}
	if l.home.kind == homeVar || l.home.kind == homeNowhere || l.home.idx >= len(args) {
		return nil // it ends with the function; reported there
	}
	if l.dropped && l.typ != linkDrops {
		l.dropped = false
		out := links{}
		for v := range w.substitute(st, l, args, results) {
			if v.kind == linkCode {
				maps.Copy(out, w.droppedWith(v))
				continue
			}
			v.dropped = true
			out[v] = true
		}
		return out
	}
	arg := args[l.home.idx]
	pick := func(vals links, typ linkType) links {
		out := links{}
		for v := range vals {
			switch {
			case typ == linkDrops && v.kind == linkCode:
				maps.Copy(out, w.droppedWith(v))
			case typ == linkDrops && (v.dropped || v.typ == linkUnknown):
				v.dropped = true
				out[v] = true
			case typ == linkDrops:
			case typ == linkUnknown || v.typ == typ || v.typ == linkUnknown && v.kind != linkCode || typ == linkFn && v.kind == linkCode:
				out[v] = true
			}
		}
		return out
	}
	if l.kind == linkResult {
		return pick(w.reach(results[l.home]), l.typ)
	}
	if l.home.kind == homeArg {
		var out links
		if l.sib != "" {
			return w.seenFrom(l, arg.at, arg.path, arg.par.Mode == types.ModeMut)
		}
		for _, p := range st.partsOf(l) {
			at := arg.at
			at.shared = joinKeys(at.shared, st.inside[l].shared)
			made := w.made(at, l.typ, joinPath(arg.path, p), l.stays, arg.par.Mode == types.ModeMut)
			w.madeBy(made, l.home.idx, p)
			out = join(out, made)
		}
		return join(out, w.madeInSlots(st, l, args, results))
	}
	vals := arg.vals
	if l.home.kind == homeDeep {
		var next links
		for v := range arg.vals {
			next = join(next, w.contents(v))
		}
		vals = w.reach(next)
	}
	switch l.via {
	case linkUnknown:
		return pick(vals, l.typ)
	case linkAny:
	default:
		vals = pick(vals, l.via)
	}
	if l.sib != "" {
		return w.seenFrom(l, linkPlace{in: vals}, "", false)
	}
	return join(w.made(linkPlace{in: vals, shared: st.inside[l].shared}, l.typ, "", l.stays, false), w.madeInSlots(st, l, args, results))
}

func (w *linkWalk) substitutePlace(st *linkState, p linkPlace, args []linkArg, results map[linkHome]links) linkPlace {
	in := links{}
	out := linkPlace{in: in, held: p.held, top: p.top, shared: p.shared}
	for s := range p.vars {
		if i, ok := st.params[s]; ok && i < len(args) {
			out = out.with(args[i].at)
		} else if !ok {
			in[link{home: linkHome{kind: homeNowhere}, typ: w.typ(s.Type)}] = true // it ends with the function
		}
	}
	for l := range p.in {
		for v := range w.substitute(st, l, args, results) {
			in[v] = true
		}
	}
	return out.with(linkPlace{in: in})
}

// callValue calls the closures and functions fns.
func (w *linkWalk) callValue(fns links, args []linkArg, ret types.Type, span diag.Span) links {
	var out links
	for f := range fns {
		switch {
		case f.kind == linkCode && f.code.fi != nil:
			out = join(out, w.callFunc(f.code.fi, args, ret, span))
		case f.kind == linkCode && f.code.state == w.st:
			w.giveArgs(f.code, args)
			out = join(out, w.fit(w.closureResult(f.code, args), ret))
		case f.kind == linkCode:
			// A closure that another function made.
			with := append(args[:len(args):len(args)], linkArg{vals: w.contents(f)})
			out = join(out, w.callUnknown("", with, ret, w.codeFor(with), span))
		case (f.sib != "" || f.home.kind == homeNowhere) && (f.typ == linkUnknown || f.typ == linkFn):
			// One in the memory that a field is scoped to, which nothing keeps track of, or from out of sight.
			out = join(out, w.callUnknown("", args, ret, w.codeFor(args), span))
		case (f.typ == linkUnknown || f.typ == linkFn) && f.home.kind != homeVar:
			c := w.st.calls[f]
			if c == nil {
				c = &linkCall{ret: ret, span: span, args: make([]linkArg, len(args))}
				w.st.calls[f] = c
				w.grew = true
			}
			for i := range min(len(args), len(c.args)) {
				c.args[i].par, c.args[i].source = args[i].par, args[i].source
				w.addTo(&c.args[i].vals, args[i].vals)
				old := c.args[i].at
				if sum := old.with(w.known(args[i].at)); !sum.sameAs(old) {
					c.args[i].at = sum
					w.grew = true
				}
			}
			for _, k := range w.pointees(ret).keys() {
				out = join(out, links{link{kind: linkResult, home: f.home, typ: k, dropped: k == linkDrops}: true})
			}
			if len(args) > 0 {
				w.localsTo(args, span)
			}
		}
	}
	return out
}

// known replaces the borrowing variables in p by what they stand for.
func (w *linkWalk) known(p linkPlace) linkPlace {
	out := linkPlace{in: p.in, top: p.top, shared: p.shared}
	for s := range p.vars {
		if _, isParam := w.st.params[s]; !isParam {
			if al, ok := w.st.alias[s]; ok && s.BindKind != BindOwned {
				out = out.with(al)
				continue
			}
		}
		out = out.with(linkPlace{vars: map[*Symbol]bool{s: true}})
	}
	return out
}

// localsTo checks a call of a closure that only the caller of this function knows, with values that end
// here: it may store one argument behind another.
func (w *linkWalk) localsTo(args []linkArg, span diag.Span) {
	local := false
	for _, a := range args {
		for v := range a.vals {
			local = local || v.kind == linkValue && v.home.kind == homeVar
		}
	}
	if !local {
		return
	}
	w.link(args, w.codeFor(args).changes, "", span)
}

// closureResult returns what a call of the closure code, which is in this function, returns.
func (w *linkWalk) closureResult(code *linkBody, args []linkArg) links {
	var out links
	for v := range code.out {
		if v.within == nil || !v.within.within(code.scope) {
			out = join(out, links{v: true})
			continue
		}
		for i, a := range args {
			if code.lit.Sig.From.Has(i) {
				out = join(out, w.made(a.at, v.typ, a.path, v.stays, a.par.Mode == types.ModeMut))
			}
		}
	}
	return out
}

func (w *linkWalk) giveArgs(code *linkBody, args []linkArg) {
	for i, s := range code.syms {
		if s == nil || i >= len(args) {
			continue
		}
		set := w.st.vars[s]
		w.addTo(&set, w.fit(args[i].vals, s.Type))
		w.st.vars[s] = set
		if s.BindKind != BindOwned {
			w.standFor(s, args[i].at)
		}
	}
}

// unknownCode is what is known about code that isn't analyzed.
type unknownCode struct {
	changes []*changeCause // changes through references that can store a borrow
	follows bool           // it may look at what references point at
	named   bool           // it may name functions itself, which the built-ins and std don't do
}

// codeFor returns what may happen when any closure or function in the program that takes args gets them.
func (w *linkWalk) codeFor(args []linkArg) *unknownCode {
	u := &unknownCode{follows: true, named: true}
	var params []types.FuncParam
	for _, a := range args {
		if a.par.Type != nil {
			params = append(params, a.par)
		}
	}
	for _, f := range w.a.closuresTaking(params) {
		w.addChanges(u, f)
	}
	return u
}

// addChanges adds the changes f makes that can store a reference or a function.
func (w *linkWalk) addChanges(u *unknownCode, f *fieldFacts) {
	for _, k := range sortedKeys(f.changes) {
		if ch := f.changes[k]; w.a.changesBorrow(ch.place) || w.hasCode(ch.place.typ()) {
			u.changes = append(u.changes, ch)
		}
	}
}

// link checks code that may make changes with anything it reaches through args.
func (w *linkWalk) link(args []linkArg, changes []*changeCause, name string, span diag.Span) {
	if len(changes) == 0 {
		return
	}
	all := links{someCode: true}
	for _, a := range args {
		all = join(all, a.vals)
	}
	all = w.reach(all)
	for _, ch := range changes {
		in := links{}
		key := w.typ(ch.place.root())
		for v := range all {
			if v.kind != linkCode && (v.typ == key || v.typ == linkUnknown) {
				in[v] = true
			}
		}
		if len(in) > 0 {
			w.store(linkPlace{in: in}, w.fit(all, ch.place.typ()), span, name)
		}
	}
}

// callUnknown calls code of which only the signature is known: a built-in, or a function with `unsafe`.
func (w *linkWalk) callUnknown(name string, args []linkArg, ret types.Type, code *unknownCode, span diag.Span) links {
	if code == nil {
		code = &unknownCode{}
	} else if w.binds {
		w.handOverArgs(args, span, name)
	}
	if w.binds {
		args = w.withBound(args, ret)
	}
	if !w.matters(args) && !(code.named && w.hasCode(ret)) {
		return nil
	}
	var all links
	if code.named {
		all = links{someCode: true}
	}
	for _, a := range args {
		all = join(all, a.vals)
		if a.par.Type != nil {
			all = join(all, w.hiddenLinks(a.at, a.par.Type))
		}
	}
	if code.follows {
		all = w.reach(all)
	}
	var results links
	for i, a := range args {
		if code.named || !runsAway(a.par.Type) {
			w.runsHere(a.vals)
		}
		for v := range a.vals {
			if v.kind != linkCode {
				if (v.typ == linkUnknown || v.typ == linkFn) && v.home.kind != homeVar && isClosure(a.par.Type) {
					results = join(results, w.callValue(links{v: true}, w.anyArgs(a.par.Type, args, i, all), a.par.Type.(*types.Func).Ret, span))
				}
				continue
			}
			sig := v.code.sig
			with := make([]linkArg, len(sig))
			for j := range sig {
				with[j] = linkArg{par: sig[j], vals: w.fit(all, sig[j].Type), at: w.places(args, i)}
			}
			var r types.Type
			if v.code.fi != nil {
				r = v.code.fi.Sig.Ret
			} else {
				r = v.code.lit.Sig.Ret
			}
			results = join(results, w.callValue(links{v: true}, with, r, span))
		}
	}
	all = join(all, results)
	for i, a := range args {
		if a.at.nowhere() || a.par.Type == nil {
			continue
		}
		if a.par.Mode == types.ModeMut || w.a.sharesBorrowSlot(a.par.Type) || holdsCellOfBorrowing(a.par.Type) || isRawPtr(a.par.Type) {
			// What only this argument has is in it already. The call doesn't store that anew.
			vals := maps.Clone(all)
			others := slices.Concat(args[:i], args[i+1:])
			for v := range a.vals {
				if !results[v] && !slices.ContainsFunc(others, func(b linkArg) bool { return b.vals[v] }) {
					delete(vals, v)
				}
			}
			w.store(a.at, w.fit(vals, a.par.Type), span, "")
		}
	}
	w.link(args, code.changes, name, span)

	// A `scoped` result refers to something in the arguments that it is borrowed from.
	made := links{}
	scoped := false
	for _, a := range args {
		if !a.source {
			continue
		}
		scoped = true
		for _, k := range w.pointees(ret).keys() {
			if k == linkFn {
				continue
			}
			for n := range w.made(a.at, k, a.path, a.stays, a.par.Mode == types.ModeMut) {
				n.dropped = k == linkDrops
				made[n] = true
			}
			if a.par.Type != nil {
				for n := range w.reach(w.hiddenLinks(a.at, a.par.Type)) {
					if n.typ == k {
						made[n] = true
					}
				}
			}
		}
	}
	if !scoped {
		return w.fit(all, ret)
	}
	var out links
	for _, a := range args {
		if a.par.Mode == types.ModeOwn && a.par.Type != nil {
			// An owned value goes into what the result refers to, as in `Arena.alloc`.
			key, in := w.typ(a.par.Type), links{}
			for n := range made {
				if n.typ == key {
					in[n] = true
				}
			}
			if len(in) > 0 {
				w.store(linkPlace{in: in}, a.vals, span, "")
				continue
			}
		}
		out = join(out, w.fit(a.vals, ret))
	}
	return join(out, made, w.fit(results, ret))
}

func isClosure(t types.Type) bool {
	_, ok := t.(*types.Func)
	return ok
}

func isRawPtr(t types.Type) bool {
	_, ok := t.(*types.Ptr)
	return ok
}

// places returns where all arguments but args[skip] are: a closure may get a part of any of them.
func (w *linkWalk) places(args []linkArg, skip int) linkPlace {
	var out linkPlace
	for i, a := range args {
		if i != skip {
			out = out.with(a.at)
		}
	}
	out.held = !out.empty() // for the call
	return out
}

func (w *linkWalk) anyArgs(t types.Type, args []linkArg, skip int, all links) []linkArg {
	f, _ := t.(*types.Func)
	out := make([]linkArg, len(f.Params))
	for i, p := range f.Params {
		out[i] = linkArg{par: p, vals: w.fit(all, p.Type), at: w.places(args, skip)}
	}
	return out
}
