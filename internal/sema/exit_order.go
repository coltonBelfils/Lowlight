package sema

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"lowlight/internal/diag"
	"lowlight/internal/types"
)

// The order of top-level values.
//
// They are destroyed in the reverse of the order in which they are initialized. So one has to come after
// every other one that is used
//   - while it is initialized: by its initializer, and by what that calls, and
//   - while it is destroyed: by the destructors of what is in it, and by what those call.
//
// Then what it uses is there both times. A cycle is an error.
//
// A call of a closure or of a method of an interface value could run anything of that type. While a value is
// initialized, only what was made on the way can be meant, or what is in the top-level values used. When it
// is destroyed the program has run, so that can be whatever the program uses as such a value anywhere.
//
// Values of `process.keep` are all in one top-level value of std/process, so they have a single place in the
// order: before the top-level values that their destructors use are destroyed.

// exitOrder finds the order.
type exitOrder struct {
	a       *Analyzer
	uses    map[any]*codeUses          // by *FuncInstance, *LambdaInfo, *TopVarInit and *types.Struct
	drops   map[string]*FuncInstance   // by the typeKey of the receiver
	endings map[string]*ending         // see end
	inits   map[*TopVarInit]*codeReach // what initializing each value runs
	program *valuePool                 // what all code that the program can run makes
}

// ending is what destroying a value of some type runs.
type ending struct {
	drops []*FuncInstance
	open  []types.Type // the interfaces and closures in it
}

// topUse is a use of a top-level value.
type topUse struct {
	tv   *TopVarInit
	by   *codeUses
	span diag.Span
}

// topDep says that the value from has to come after use.tv.
type topDep struct {
	from   *TopVarInit
	use    topUse
	atExit bool
	r      *codeReach
}

// valuePool is the closures, functions and types that values may be of.
type valuePool struct {
	lits  map[string][]*LambdaInfo
	fns   map[string][]*FuncInstance
	types map[string]bool
}

func (p *valuePool) add(u *codeUses) {
	if p.lits == nil {
		p.lits, p.fns, p.types = map[string][]*LambdaInfo{}, map[string][]*FuncInstance{}, map[string]bool{}
	}
	for _, li := range u.lits {
		k := closureKey(li.Sig)
		p.lits[k] = append(p.lits[k], li)
	}
	for _, fi := range u.fns {
		k := closureKey(fi.Sig)
		p.fns[k] = append(p.fns[k], fi)
	}
	for t := range u.types {
		p.types[t] = true
	}
}

// codeReach is the code that can run from some start.
type codeReach struct {
	x    *exitOrder
	list []*codeUses
	from map[*codeUses]*codeUses // what leads to it
	tops []topUse                // the first use of each
	pool *valuePool              // what the closures and interface values used can be
	any  bool                    // every closure and function used as a value may run

	// The closures (by closureKey) and interface methods called, and the interfaces and closures destroyed.
	sigs  []caused[string]
	meths []caused[ifaceMethod]
	open  []caused[types.Type]
	seen  map[string]bool // what is in those three, and the types that were destroyed
}

// caused is something that by does, for the first time.
type caused[T any] struct {
	v  T
	by *codeUses
}

func (x *exitOrder) reach(pool *valuePool) *codeReach {
	return &codeReach{x: x, pool: pool, from: map[*codeUses]*codeUses{}, seen: map[string]bool{}}
}

// orderTopVars puts the top-level values into their order.
func (a *Analyzer) orderTopVars() {
	x := &exitOrder{a: a, uses: map[any]*codeUses{}, drops: map[string]*FuncInstance{}, endings: map[string]*ending{}, inits: map[*TopVarInit]*codeReach{}}
	for _, fi := range a.Prog.Funcs {
		if fi.IsDrop && fi.RecvType != nil && fi.hasBody() {
			x.drops[typeKey(fi.RecvType)] = fi
		}
	}
	var vals []*TopVarInit
	for _, tv := range a.Prog.TopVars {
		if !tv.Sym.IsConst {
			vals = append(vals, tv)
		}
	}
	x.followInits(vals)
	deps := map[*TopVarInit][]topDep{}
	at := map[*TopVarInit]int{}
	for i, tv := range a.Prog.TopVars {
		at[tv] = i
	}
	for _, tv := range vals {
		r := x.exit(tv)
		for _, u := range r.tops {
			// What std's own values do with themselves is their business: destroying a kept value may keep another.
			if x.endsAtExit(u.tv.Sym.Type) && !(u.tv == tv && inStd(tv)) {
				deps[tv] = append(deps[tv], topDep{from: tv, use: u, atExit: true, r: r})
			}
		}
		for _, u := range x.inits[tv].tops {
			deps[tv] = append(deps[tv], topDep{from: tv, use: u, r: x.inits[tv]})
		}
		slices.SortStableFunc(deps[tv], func(d, e topDep) int { return cmp.Compare(at[d.use.tv], at[e.use.tv]) })
	}

	var out []*TopVarInit
	state := map[*TopVarInit]int{} // 1: on the way, 2: done
	bad := map[*TopVarInit]bool{}
	var way []topDep
	var visit func(tv *TopVarInit)
	visit = func(tv *TopVarInit) {
		state[tv] = 1
		for _, d := range deps[tv] {
			way = append(way, d)
			switch state[d.use.tv] {
			case 0:
				visit(d.use.tv)
			case 1:
				i := slices.IndexFunc(way, func(e topDep) bool { return e.from == d.use.tv })
				if cycle := way[i:]; !slices.ContainsFunc(cycle, func(e topDep) bool { return bad[e.from] }) {
					for _, e := range cycle {
						bad[e.from] = true
					}
					x.reportCycle(cycle)
				}
			}
			way = way[:len(way)-1]
		}
		state[tv] = 2
		out = append(out, tv)
	}
	for _, tv := range a.Prog.TopVars {
		if state[tv] == 0 {
			visit(tv)
		}
	}
	a.Prog.TopVars = out
}

// followInits finds what initializing each of vals runs.
func (x *exitOrder) followInits(vals []*TopVarInit) {
	for _, tv := range vals {
		x.inits[tv] = x.reach(&valuePool{}).start(x.initOf(tv))
	}
	for grew := true; grew; {
		grew = false
		for _, tv := range vals {
			from := x.sharing(tv, vals)
			if len(from) == 1 {
				continue
			}
			pool := &valuePool{}
			for _, u := range from[1:] {
				for _, c := range x.inits[u].list {
					pool.add(c)
				}
			}
			r := x.reach(pool).start(x.initOf(tv))
			if len(r.list) > len(x.inits[tv].list) || len(r.tops) > len(x.inits[tv].tops) {
				x.inits[tv], grew = r, true
			}
		}
	}
}

// sharing returns tv and the values whose initializers may have made closures and interface values that the
// initializer of tv can find in a top-level value.
func (x *exitOrder) sharing(tv *TopVarInit, vals []*TopVarInit) []*TopVarInit {
	out := []*TopVarInit{tv}
	add := func(tv *TopVarInit) {
		if !slices.Contains(out, tv) {
			out = append(out, tv)
		}
	}
	for i := 0; i < len(out); i++ {
		for _, u := range x.inits[out[i]].tops {
			t := u.tv.Sym.Type
			if !anyPart(t, map[types.Type]bool{}, isOpen) {
				continue
			}
			add(u.tv)
			if anyPart(t, map[types.Type]bool{}, isRawPtr) { // others may have put something there
				for _, w := range vals {
					if slices.ContainsFunc(x.inits[w].tops, func(v topUse) bool { return v.tv == u.tv }) {
						add(w)
					}
				}
			}
		}
	}
	return out
}

// exit finds what destroying tv runs.
func (x *exitOrder) exit(tv *TopVarInit) *codeReach {
	r := x.reach(nil)
	if e := x.end(tv.Sym.Type); len(e.drops) == 0 && len(e.open) == 0 {
		return r
	}
	if x.program == nil {
		x.program = &valuePool{}
		p := x.reach(nil)
		p.any = true
		for _, fi := range x.a.bodies() {
			if fi.TopVar == nil && fi.DefaultOf == nil && x.a.alwaysChecked(fi) {
				p.visit(x.fn(fi), nil)
			}
		}
		for _, tv := range x.a.Prog.TopVars {
			p.visit(x.initOf(tv), nil)
		}
		p.settle()
		for _, u := range p.list {
			x.program.add(u)
		}
	}
	r.pool = x.program
	r.end(tv.Sym.Type, nil)
	r.settle()
	return r
}

func (x *exitOrder) initOf(tv *TopVarInit) *codeUses {
	u := x.uses[tv]
	if u == nil {
		u = x.a.scanUses("", x.a.Prog.TopBodyMaps, tv.Decl.Value, nil, nil)
		x.uses[tv] = u
	}
	return u
}

// fn returns what fi uses, or nil if it has no body.
func (x *exitOrder) fn(fi *FuncInstance) *codeUses {
	u, ok := x.uses[fi]
	if !ok {
		if fi.hasBody() {
			u = x.a.scanUses(fi.Name, fi.BodyMaps, fi.Body, fi.ParamSyms, fi.Sig.Params)
		}
		x.uses[fi] = u
	}
	return u
}

func (x *exitOrder) lit(li *LambdaInfo) *codeUses {
	u, ok := x.uses[li]
	if !ok {
		u = x.a.scanUses("a closure", li.BodyMaps, li.Lit.Body, li.ParamSyms, li.Sig.Params)
		x.uses[li] = u
	}
	return u
}

// defaults returns what the field defaults of st use.
func (x *exitOrder) defaults(st *types.Struct) *codeUses {
	u, ok := x.uses[st]
	if ok {
		return u
	}
	bm, decl := x.a.Prog.StructBodyMaps[st], x.a.Prog.StructDecls[st]
	if bm != nil && decl != nil {
		s := x.a.newUseScan("the defaults of "+st.Name, bm)
		prev := x.a.curBM
		x.a.curBM = bm
		for _, f := range decl.Fields {
			s.give(f.Default)
		}
		x.a.curBM = prev
		u = s.codeUses
	}
	x.uses[st] = u
	return u
}

// end returns what destroying a value of type t runs.
func (x *exitOrder) end(t types.Type) *ending {
	k := typeKey(t)
	if e := x.endings[k]; e != nil {
		return e
	}
	e := &ending{}
	seen := map[string]bool{}
	var add func(ts ...types.Type)
	add = func(ts ...types.Type) {
		for _, t := range ts {
			if isPlain(t) || seen[typeKey(t)] {
				continue
			}
			if _, ok := x.a.pointee(t); ok {
				continue
			}
			seen[typeKey(t)] = true
			if fi := x.drops[typeKey(t)]; fi != nil {
				e.drops = append(e.drops, fi)
			}
			switch v := types.CollView(t).(type) {
			case *types.Optional:
				add(v.Elem)
			case *types.Vector:
				add(v.Elem)
			case *types.StackArray:
				add(v.Elem)
			case *types.Set:
				add(v.Elem)
			case *types.Map:
				add(v.Key, v.Value)
			case *types.Tuple:
				add(v.Elems...)
			case *types.Distinct:
				add(v.Base)
			case *types.Enum:
				for _, vr := range v.Variants {
					add(vr.Payload)
				}
			case *types.Struct:
				for _, f := range v.Fields {
					add(f.Type)
				}
			case *types.Interface, *types.Func:
				e.open = append(e.open, v)
			}
		}
	}
	add(t)
	x.endings[k] = e
	return e
}

// endsAtExit reports whether a top-level value of type t can't be used any more once the program has ended
// what it destroys: it is destroyed itself, or refers to something.
func (x *exitOrder) endsAtExit(t types.Type) bool {
	return anyPart(t, map[types.Type]bool{}, func(t types.Type) bool {
		switch v := types.CollView(t).(type) {
		case *types.Primitive:
			return !v.IsPlain()
		case *types.Func:
			return v.Closure
		case *types.Ptr, *types.Interface, *types.Vector, *types.Set, *types.Map:
			return true
		}
		_, isRef := x.a.pointee(t)
		return isRef || x.drops[typeKey(t)] != nil
	})
}

// isOpen reports whether t is a type whose values may run code that the type doesn't tell.
func isOpen(t types.Type) bool {
	switch t.(type) {
	case *types.Func, *types.Interface:
		return true
	}
	return false
}

// start follows u and everything it leads to. What is made on the way joins the pool.
func (r *codeReach) start(u *codeUses) *codeReach {
	r.visit(u, nil)
	for n := 0; n < len(r.list); {
		for ; n < len(r.list); n++ {
			r.pool.add(r.list[n])
		}
		r.settle()
	}
	return r
}

// first reports whether k wasn't seen before.
func (r *codeReach) first(k string) bool {
	if r.seen[k] {
		return false
	}
	r.seen[k] = true
	return true
}

// visit notes that u runs because of by.
func (r *codeReach) visit(u, by *codeUses) {
	if u == nil {
		return
	}
	if _, ok := r.from[u]; !ok {
		r.from[u] = by
		r.list = append(r.list, u)
	}
}

// end notes that by destroys a value of type t.
func (r *codeReach) end(t types.Type, by *codeUses) {
	if !r.first("end " + typeKey(t)) {
		return
	}
	e := r.x.end(t)
	for _, fi := range e.drops {
		r.visit(r.x.fn(fi), by)
	}
	for _, o := range e.open {
		if r.first("open " + typeKey(o)) {
			r.open = append(r.open, caused[types.Type]{o, by})
		}
	}
}

// settle follows everything that wasn't yet.
func (r *codeReach) settle() {
	x := r.x
	for done := 0; ; {
		for ; done < len(r.list); done++ {
			r.follow(r.list[done])
		}
		for _, m := range r.meths {
			for _, vt := range r.behind(m.v.ifc) {
				for _, fi := range vt.Methods {
					if fi != nil && fi.IsMethod && baseName(fi.Name) == m.v.name {
						r.visit(x.fn(fi), m.by)
					}
				}
			}
		}
		if !r.any {
			for _, s := range r.sigs {
				for _, li := range r.pool.lits[s.v] {
					r.visit(x.lit(li), s.by)
				}
				for _, fi := range r.pool.fns[s.v] {
					r.visit(x.fn(fi), s.by)
				}
			}
			for i := 0; i < len(r.open); i++ {
				o := r.open[i]
				switch t := o.v.(type) {
				case *types.Interface:
					for _, vt := range r.behind(t) {
						r.end(vt.Concrete, o.by)
					}
				case *types.Func:
					for _, li := range r.pool.lits[closureKey(t)] {
						for _, c := range li.Captures {
							if !c.Borrowed {
								r.end(c.Type, o.by)
							}
						}
					}
				}
			}
		}
		if done == len(r.list) {
			return
		}
	}
}

// behind returns the types that a value of type ifc can have.
func (r *codeReach) behind(ifc *types.Interface) []*VTableImpl {
	vts := r.x.a.behind(ifc)
	if r.any {
		return vts
	}
	return slices.DeleteFunc(vts, func(vt *VTableImpl) bool { return !r.pool.types[typeKey(vt.Concrete)] })
}

// follow notes what u, which runs, does.
func (r *codeReach) follow(u *codeUses) {
	x := r.x
	for _, s := range u.tops {
		if s.v.IsConst { // made at compile time, but there may be functions in it
			r.visit(x.initOf(x.a.topVarMap[s.v]), u)
		} else if !slices.ContainsFunc(r.tops, func(t topUse) bool { return t.tv.Sym == s.v }) {
			r.tops = append(r.tops, topUse{x.a.topVarMap[s.v], u, s.span})
		}
	}
	for _, fi := range u.calls {
		r.visit(x.fn(fi), u)
	}
	for _, st := range u.made {
		r.visit(x.defaults(st), u)
	}
	for _, t := range u.ends {
		r.end(t, u)
	}
	for _, m := range u.meths {
		if r.first("call " + m.ifc.BaseIface().Mangled() + "." + m.name) {
			r.meths = append(r.meths, caused[ifaceMethod]{m, u})
		}
	}
	if r.any {
		for _, li := range u.lits {
			r.visit(x.lit(li), u)
		}
		for _, fi := range u.fns {
			r.visit(x.fn(fi), u)
		}
		return
	}
	for _, f := range u.sigs {
		if k := closureKey(f); r.first("run " + k) {
			r.sigs = append(r.sigs, caused[string]{k, u})
		}
	}
}

// through names the functions that lead to u.
func (r *codeReach) through(u *codeUses) string {
	var names []string
	for ; u != nil; u = r.from[u] {
		if u.name != "" {
			names = append(names, u.name)
		}
	}
	slices.Reverse(names)
	if len(names) == 0 {
		return ""
	}
	if n := len(names); n > 5 {
		names = append(append(names[:2:2], "..."), names[n-2:]...)
	}
	return " through `" + strings.Join(names, " -> ") + "`"
}

func inStd(tv *TopVarInit) bool { return tv.Mod != nil && tv.Mod.Pkg != nil && tv.Mod.Pkg.IsStd }

// reportCycle reports that each of cycle has to come after the next one.
func (x *exitOrder) reportCycle(cycle []topDep) {
	cycle = slices.Clone(cycle)
	if i := slices.IndexFunc(cycle, func(d topDep) bool { return !inStd(d.from) }); i > 0 {
		cycle = append(cycle[i:], cycle[:i]...)
	}
	name := func(tv *TopVarInit) string {
		if inStd(tv) {
			return tv.Mod.Pkg.Name + "." + tv.Sym.Name
		}
		return tv.Sym.Name
	}
	first := cycle[0].from
	names := []string{name(first)}
	var rel []diag.RelatedInfo
	atExit, kept := false, false
	for _, d := range cycle {
		names = append(names, name(d.use.tv))
		verb := "initialized"
		if d.atExit {
			verb, atExit = "destroyed", true
		}
		kept = kept || inStd(d.from) && d.from.Sym.Name == "_kept" && d.from.Mod.Pkg.Name == "process"
		rel = append(rel, diag.RelatedInfo{Span: d.use.span, Message: fmt.Sprintf("`%s` is used here when `%s` is %s%s", name(d.use.tv), name(d.from), verb, d.r.through(d.use.by))})
	}
	hint := "a top-level value can only be used once it is initialized; make one of them locally, or compute it on first use with a `sync.Lazy`"
	if atExit {
		hint = "top-level values are destroyed in the reverse of the order in which they are initialized, so a destructor can only use ones that need nothing from its own value"
	}
	if kept {
		hint = "all values kept with `process.keep` are destroyed together, before every top-level value that one of their destructors uses; don't keep a value in an initializer, make it a top-level value itself"
	}
	x.a.Rep.Report(diag.Diagnostic{
		Severity: diag.Error,
		Span:     first.Decl.Span,
		Message:  fmt.Sprintf("cyclic dependency detected in top-level `bind` declaration %q (%s)", first.Sym.Name, strings.Join(names, " -> ")),
		Hint:     hint,
		Related:  rel,
	})
}
