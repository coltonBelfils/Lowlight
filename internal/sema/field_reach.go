package sema

import (
	"cmp"
	"fmt"
	"slices"

	"lowlight/internal/ast"
	"lowlight/internal/diag"
	"lowlight/internal/types"
)

// Which functions the by-field rule looks at (field_rule.go), and in which order.
//
// Most of std is not used by a given program, and std is checked by itself. So only the functions of other
// packages are always looked at, and the initializers and field defaults of std, for the closures in them.
// What those can call follows when something asks for its facts (reach), including every call that the
// compiler makes by itself (implicit_calls.go). A called function is summarized before its caller, so most
// are done in one go. When the summary of one grows afterwards, because functions are recursive or because
// another function turns out to be used as a value, the ones that asked for it are done again.

// fnValue is a function or closure that is used as a value.
type fnValue struct {
	fi    *FuncInstance
	facts *fieldFacts // for a closure
}

// fnClass is all the function values of one type, with the functions that asked for them.
type fnClass struct {
	vals  []fnValue
	users factSet
}

// factSet is an ordered set.
type factSet struct {
	list []*fieldFacts
	has  map[*fieldFacts]bool
}

func (s *factSet) add(f *fieldFacts) {
	if f != nil && !s.has[f] {
		if s.has == nil {
			s.has = map[*fieldFacts]bool{}
		}
		s.has[f] = true
		s.list = append(s.list, f)
	}
}

// factTable is what the by-field rule knows about the program.
type factTable struct {
	of   map[*FuncInstance]*fieldFacts
	all  []*fieldFacts
	done int // how many of all have been summarized at least once
	// summing is the function being summarized, and stale those to do again.
	summing *fieldFacts
	stale   []*fieldFacts

	values  []fnValue
	valued  map[*FuncInstance]bool
	classed int // how many of values are in classes
	classes map[string]*fnClass
	drops   map[string][]*FuncInstance // see droppers
}

// checkFieldRule runs the rule over the whole program.
func (a *Analyzer) checkFieldRule() {
	a.facts.of, a.facts.classes, a.facts.drops = map[*FuncInstance]*fieldFacts{}, map[string]*fnClass{}, map[string][]*FuncInstance{}
	for _, fi := range a.bodies() {
		if fi.isInit() || a.alwaysChecked(fi) {
			a.walkFunc(fi)
		}
	}
	// Closures made at compile time are in code that the walk skips.
	for _, li := range a.ctClosures {
		if li.BodyMaps != nil && !slices.ContainsFunc(a.facts.all, func(f *fieldFacts) bool { return f.lit == li }) {
			a.newFieldWalker(li.BodyMaps, nil).lambda(li)
		}
	}
	a.checkAllFacts()
}

// alwaysChecked reports whether the rule looks at fi even if nothing is seen to call it.
func (a *Analyzer) alwaysChecked(fi *FuncInstance) bool {
	return fi.Mod == nil || fi.Mod.Pkg == nil || !fi.Mod.Pkg.IsStd || a.Prog.IsEntryPackageMod(fi.Mod)
}

// bodies returns the functions of the program, and one for each top-level initializer and field default.
func (a *Analyzer) bodies() []*FuncInstance {
	if a.allBodies != nil {
		return a.allBodies
	}
	var out []*FuncInstance
	for _, fi := range a.Prog.Funcs {
		if fi.hasBody() {
			out = append(out, fi)
		}
	}
	code := func(fi *FuncInstance, t types.Type, body ast.Expr, bm *BodyMaps) {
		if body != nil && bm != nil {
			fi.Sig, fi.Body, fi.BodyMaps, fi.DeclSpan, fi.Checked = &types.Func{Ret: t}, body, bm, body.GetSpan(), true
			out = append(out, fi)
		}
	}
	for _, tv := range a.Prog.TopVars {
		code(&FuncInstance{Name: tv.Sym.Name, Mod: tv.Mod, TopVar: tv.Sym}, tv.Sym.Type, tv.Decl.Value, a.Prog.TopBodyMaps)
	}
	for _, st := range a.Prog.Structs {
		if decl := a.Prog.StructDecls[st]; decl != nil {
			for i, f := range decl.Fields {
				if i < len(st.Fields) {
					fi := &FuncInstance{Name: st.Name + "." + f.Name, Mod: a.Prog.StructMods[st], DefaultOf: st, DefaultField: f.Name}
					code(fi, st.Fields[i].Type, f.Default, a.Prog.StructBodyMaps[st])
				}
			}
		}
	}
	a.allBodies = out
	return out
}

// isInit reports whether bodies made fi for an initializer or a field default.
func (fi *FuncInstance) isInit() bool { return fi.CName == "" }

func (fi *FuncInstance) hasBody() bool { return fi.Body != nil && fi.BodyMaps != nil && fi.Checked }

func (a *Analyzer) checkAllFacts() {
	a.settleFacts()
	fs := slices.Clone(a.facts.all)
	slices.SortStableFunc(fs, func(f, g *fieldFacts) int {
		p, q := f.pos(), g.pos()
		return cmp.Or(cmp.Compare(p.File, q.File), cmp.Compare(p.Offset, q.Offset))
	})
	start := a.Rep.Len()
	for _, f := range fs {
		a.checkFacts(f)
	}
	a.Rep.DropRepeatsSince(start)
}

func (f *fieldFacts) pos() diag.Pos {
	if f.lit != nil {
		return f.lit.Lit.Span.Start
	}
	return f.fi.Body.GetSpan().Start
}

// settleFacts brings all summaries up to date. It reports whether any wasn't.
func (a *Analyzer) settleFacts() bool {
	t := &a.facts
	for any := false; ; any = true {
		a.classValues()
		switch n := len(t.stale); {
		case t.done < len(t.all):
			t.done++
			a.use(t.all[t.done-1])
		case n > 0:
			f := t.stale[n-1]
			t.stale = t.stale[:n-1]
			a.summarizeNow(f)
		default:
			return any
		}
	}
}

// reach returns the facts of fi, or nil if it has no body.
func (a *Analyzer) reach(fi *FuncInstance) *fieldFacts {
	f, ok := a.facts.of[fi]
	if !ok && fi.hasBody() {
		f = a.walkFunc(fi)
	}
	if f == nil {
		return nil
	}
	return a.use(f)
}

// use returns f, which the function being summarized depends on.
func (a *Analyzer) use(f *fieldFacts) *fieldFacts {
	f.users.add(a.facts.summing)
	if !f.begun {
		a.summarizeNow(f)
	}
	return f
}

func (a *Analyzer) summarizeNow(f *fieldFacts) {
	prev := a.facts.summing
	a.facts.summing = f
	f.begun, f.stale = true, false
	if a.summarize(f) {
		a.redo(&f.users)
	}
	a.facts.summing = prev
}

func (a *Analyzer) redo(fs *factSet) {
	for _, f := range fs.list {
		a.again(f)
	}
}

// again has f summarized again.
func (a *Analyzer) again(f *fieldFacts) {
	if !f.stale {
		f.stale = true
		a.facts.stale = append(a.facts.stale, f)
	}
}

func (a *Analyzer) factsOf(fi *FuncInstance) func() []*fieldFacts {
	return func() []*fieldFacts {
		if f := a.reach(fi); f != nil {
			return []*fieldFacts{f}
		}
		return nil
	}
}

// droppers returns the `drop` methods of t and of what it contains.
func (a *Analyzer) droppers(t types.Type) []*fieldFacts {
	var out []*fieldFacts
	for _, fi := range a.dropsOf(t) {
		out = append(out, a.reach(fi))
	}
	return out
}

// runsDrop reports whether t has droppers.
func (a *Analyzer) runsDrop(t types.Type) bool { return !isPlain(t) && len(a.dropsOf(t)) > 0 }

func (a *Analyzer) dropsOf(t types.Type) []*FuncInstance {
	k := typeKey(t)
	fis, ok := a.facts.drops[k]
	if !ok {
		for _, fi := range a.bodies() {
			if fi.IsDrop && fi.RecvType != nil && (sameType(fi.RecvType, t) || a.holdsByValue(t, fi.RecvType)) {
				fis = append(fis, fi)
			}
		}
		a.facts.drops[k] = fis
	}
	return fis
}

// noteFnValue notes that sym is used as a value if it names a function.
func (a *Analyzer) noteFnValue(sym *Symbol) {
	if sym == nil || sym.FuncInst == nil || a.facts.valued[sym.FuncInst] {
		return
	}
	if a.facts.valued == nil {
		a.facts.valued = map[*FuncInstance]bool{}
	}
	a.facts.valued[sym.FuncInst] = true
	a.facts.values = append(a.facts.values, fnValue{fi: sym.FuncInst})
}

// classValues adds the new function values to their classes.
func (a *Analyzer) classValues() {
	t := &a.facts
	for ; t.classed < len(t.values); t.classed++ {
		v := t.values[t.classed]
		var sig *types.Func
		if v.fi != nil {
			sig = v.fi.Sig
		} else {
			sig = v.facts.lit.Sig
		}
		for _, k := range []string{paramsKey(sig.Params), closureKey(sig)} {
			c := a.class(k)
			c.vals = append(c.vals, v)
			a.redo(&c.users)
		}
	}
}

func (a *Analyzer) class(k string) *fnClass {
	c := a.facts.classes[k]
	if c == nil {
		c = &fnClass{}
		a.facts.classes[k] = c
	}
	return c
}

// closuresLike returns every closure and function value in the program of type sig, for a call of one
// that can't be followed.
func (a *Analyzer) closuresLike(sig *types.Func) []*fieldFacts { return a.valuesIn(closureKey(sig)) }

// closuresTaking is closuresLike for any result.
func (a *Analyzer) closuresTaking(params []types.FuncParam) []*fieldFacts {
	return a.valuesIn(paramsKey(params))
}

func (a *Analyzer) valuesIn(k string) []*fieldFacts {
	a.classValues()
	c := a.class(k)
	c.users.add(a.facts.summing)
	var out []*fieldFacts
	for _, v := range slices.Clone(c.vals) {
		f := v.facts
		if f != nil {
			a.use(f)
		} else {
			f = a.reach(v.fi)
		}
		if f != nil {
			out = append(out, f)
		}
	}
	return out
}

func closureKey(f *types.Func) string { return paramsKey(f.Params) + ")" + typeKey(f.Ret) }

func paramsKey(params []types.FuncParam) string {
	k := ""
	for _, p := range params {
		k += fmt.Sprintf("%d%s,", p.Mode, typeKey(p.Type))
	}
	return k
}
