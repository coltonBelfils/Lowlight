package sema

import (
	"fmt"
	"slices"

	"lowlight/internal/diag"
	"lowlight/internal/types"
)

// What destructors do with the links in a value (links.go).

// dropFollows reports whether destroying a value of type typ runs code that can follow v.
func (l *linker) dropFollows(typ linkType, v link) bool {
	t := l.typs[typ]
	return t != nil && l.dropsThrough(t, v)
}

func (l *linker) dropsThrough(t types.Type, v link) bool {
	if isPlain(t) {
		return false
	}
	if v.dropped {
		return l.pointees(t).fits(v)
	}
	for _, f := range l.a.droppers(t) {
		if f != nil && f.fi != nil && l.pointees(f.fi.RecvType).fits(v) && l.followsRefs(f.fi) {
			return true
		}
	}
	return false
}

// followsRefs reports whether fi, or something it runs, uses what a reference points at.
func (l *linker) followsRefs(fi *FuncInstance) bool {
	if r, ok := l.follows[fi]; ok {
		return r
	}
	seen := map[*codeUses]bool{}
	var follows func(u *codeUses) bool
	fn := func(fi *FuncInstance) bool { return follows(l.a.usesOf(fi)) }
	follows = func(u *codeUses) bool {
		if u == nil || seen[u] {
			return false
		}
		seen[u] = true
		return u.refs || len(u.meths) > 0 || slices.ContainsFunc(u.sigs, l.mayFollowRefs) || slices.ContainsFunc(u.calls, fn) ||
			slices.ContainsFunc(u.lits, func(li *LambdaInfo) bool { return follows(l.a.usesOfClosure(li)) }) ||
			slices.ContainsFunc(u.made, func(st *types.Struct) bool { return follows(l.a.usesOfDefaults(st)) }) ||
			slices.ContainsFunc(u.ends, func(t types.Type) bool { return slices.ContainsFunc(l.a.dropsOf(t), fn) })
	}
	r := fn(fi)
	l.follows[fi] = r
	return r
}

// mayFollowRefs reports whether a function value of type f may use what a reference points at: one that it
// has captured, or one that it is given.
func (l *linker) mayFollowRefs(f *types.Func) bool {
	return f.Closure || slices.ContainsFunc(f.Params, func(p types.FuncParam) bool { return l.leads(p.Type) })
}

// checkDrops checks the variables whose destruction follows references: what those refer to has to be
// destroyed later.
func (l *linker) checkDrops(st *linkState) {
	w := &linkWalk{linker: l, st: st}
	for s, d := range st.decls {
		if s.BindKind != BindOwned || s.Type == nil || isPlain(s.Type) || d.scope == nil {
			continue
		}
		for v := range w.load(linkPlace{vars: map[*Symbol]bool{s: true}}) {
			if v.kind == linkCode {
				for h := range w.droppedWith(v) {
					if h.home.kind == homeVar && !w.outlivesStrictly(h.home.sym, s) {
						w.failDrop(s.Span, s.Type, h, h.home.sym)
					}
				}
			}
			if !l.dropsThrough(s.Type, v) {
				continue
			}
			for h := range w.held(links{v: true}) {
				switch {
				case h.home.kind != homeVar:
				case h.home.sym == s:
					if slices.ContainsFunc(st.partsOf(h), func(p string) bool { return l.dropsAfter(s.Type, v, splitPath(p)) }) {
						w.failDropOrder(s, h)
					}
				case !w.outlivesStrictly(h.home.sym, s):
					w.failDrop(s.Span, s.Type, v, h.home.sym)
				}
			}
		}
	}
}

// dropsAfter reports whether a t, which holds v, can follow v when it is destroyed although the part `path`
// of that t, which v refers to, is gone by then. The fields of a struct are destroyed from last to first.
func (l *linker) dropsAfter(t types.Type, v link, path []string) bool {
	st, ok := types.UnwrapDistinct(t).(*types.Struct)
	if !ok || st.Lang != "" || len(path) == 0 {
		return l.dropsThrough(t, v)
	}
	for _, f := range st.Fields {
		if f.Name == path[0] {
			return l.dropsAfter(f.Type, v, path[1:])
		}
		if l.dropsThrough(f.Type, v) {
			return true
		}
	}
	return l.dropsThrough(t, v) // what a pointer in it owns
}

func (w *linkWalk) failDropOrder(s *Symbol, to link) {
	if !w.report || w.unsafe > 0 {
		return
	}
	part := placeName(s, splitPath(w.st.partsOf(to)[0]))
	w.add(diag.Diagnostic{Severity: diag.Error, Span: s.Span, Full: s.Span,
		Message: fmt.Sprintf("part of %q follows its references when it is destroyed, but what it refers to in %q may be destroyed first", s.Name, part),
		Hint:    "the last field of a struct is destroyed first, so put what others refer to before them"})
}

// droppedWith returns what destroying the closure code follows, as links that only that does (link.dropped).
func (w *linkWalk) droppedWith(code link) links {
	out, seen := links{}, links{}
	var add func(code link)
	add = func(code link) {
		if seen[code] || code.code.lit == nil {
			return
		}
		seen[code] = true
		if code.code.state != w.st { // see bring
			for v := range w.st.values[code] {
				if v.dropped {
					out[v] = true
				}
			}
			return
		}
		for _, c := range code.code.lit.Captures {
			if !c.Moved || c.OuterSym == nil {
				continue
			}
			for v := range w.load(varPlace(c.OuterSym)) {
				if v.kind == linkCode {
					add(v)
				} else if w.dropsThrough(c.OuterSym.Type, v) {
					v.dropped = true
					out[v] = true
				}
			}
		}
	}
	add(code)
	return out
}
