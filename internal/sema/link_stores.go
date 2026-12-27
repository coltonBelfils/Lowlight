package sema

import (
	"fmt"

	"lowlight/internal/diag"
	"lowlight/internal/types"
)

// Storing links in places, and the errors for what would outlive its home (links.go).

// store records that vals are stored in p.
func (w *linkWalk) store(p linkPlace, vals links, span diag.Span, via string) {
	w.storeIn(p, vals, span, via, map[any]bool{})
}

func (w *linkWalk) storeIn(p linkPlace, vals links, span diag.Span, via string, seen map[any]bool) {
	if len(vals) == 0 {
		return
	}
	if p.top {
		w.handOver(vals, span, via, howTop)
	}
	for t := range p.shared {
		for v := range w.held(vals) {
			if w.pointees(w.typs[t]).fits(v) {
				w.storedBehindHandle(v, span, via)
			}
		}
	}
	for s := range p.vars {
		if s == nil || seen[s] || s.IsTopLevel {
			continue
		}
		seen[s] = true
		fit := w.fit(vals, s.Type)
		set := w.st.vars[s]
		w.addTo(&set, fit)
		w.st.vars[s] = set
		if al, ok := w.st.alias[s]; ok {
			w.storeIn(al, vals, span, via, seen)
		}
		for v := range w.held(fit) {
			w.checkVar(s, v, span, via)
			w.checkShared(s.Type, v, span, via)
		}
		w.storeShared(s.Type, fit, span, via)
	}
	for l := range p.in {
		if l.kind == linkCode || seen[l] {
			continue
		}
		seen[l] = true
		if l.sib != "" {
			if l.typ != linkUnknown && l.typ != linkKept {
				vals = w.fit(vals, w.typs[l.typ])
			}
			for v := range w.held(vals) {
				if v.dropped && (v.sib != l.sib || v.home != l.home) {
					w.storeDropped(l, v, span, via, seen)
				} else {
					w.checkSibling(l, v, span, via)
				}
			}
			continue
		}
		fit := vals
		if l.typ != linkUnknown && l.typ != linkKept {
			fit = w.fit(vals, w.typs[l.typ])
		}
		set := w.st.values[l]
		w.addTo(&set, fit)
		w.st.values[l] = set
		for v := range w.held(fit) {
			w.check(l, v, span, via)
			w.checkShared(w.typs[l.typ], v, span, via)
		}
		w.storeShared(w.typs[l.typ], fit, span, via)
		if l.home.kind != homeVar {
			for v := range fit {
				if v.kind == linkCode {
					w.noteStore(l, v, span)
				}
			}
		}
		if q, ok := w.st.inside[l]; ok {
			w.storeIn(q, join(fit, w.followedByDrop(l.typ, fit)), span, via, seen)
		}
	}
}

// checkShared checks that v isn't stored behind a handle, a value of type t, if something may follow it when the
// last such handle is gone.
func (w *linkWalk) checkShared(t types.Type, v link, span diag.Span, via string) {
	if v.dropped && w.a.sharesDropSlot(t) {
		w.keptForGood(v, span, via)
	}
}

// keptForGood checks v, which is stored where nothing says how long it stays: in another thread, or in what
// several handles share. The types show that for references, but not for what only its destruction follows.
func (w *linkWalk) keptForGood(v link, span diag.Span, via string) {
	switch {
	case !v.dropped:
	case v.home.kind == homeVar:
		if !w.report || w.unsafe > 0 {
			return
		}
		what := "this"
		if via != "" {
			what = fmt.Sprintf("%q", via)
		}
		w.add(diag.Diagnostic{Severity: diag.Error, Span: span, Full: span,
			Message: fmt.Sprintf("%s hands a value to another thread or handle, but something in it follows its references when it is destroyed, and what that refers to in %q may be gone by then", what, v.home.sym.Name),
			Hint:    "destroy it here, or do the work before the end of the block instead of in `drop`"})
	case v.home.kind != homeNowhere && !w.st.kept[v]:
		w.st.kept[v] = true
		w.grew = true
	}
}

// storedBehindHandle checks v, which is stored where several handles can lead (linkPlace.shared). The type of
// those doesn't show it, so nothing borrowed can be there.
func (w *linkWalk) storedBehindHandle(v link, span diag.Span, via string) {
	switch {
	case v.dropped:
		w.keptForGood(v, span, via)
	case v.kind == linkBound || v.typ == linkFn:
	case fromArg(v):
		if !w.st.kept[v] {
			w.st.kept[v] = true
			w.grew = true
		}
	case v.home.kind == homeVar || v.typ != linkUnknown:
		if !w.report || w.unsafe > 0 {
			return
		}
		what, to := "this", "something borrowed"
		if via != "" {
			what = fmt.Sprintf("%q", via)
		}
		if v.home.kind == homeVar {
			to = fmt.Sprintf("something in %q", v.home.sym.Name)
		}
		w.add(diag.Diagnostic{Severity: diag.Error, Span: span, Full: span,
			Message: fmt.Sprintf("%s can store a reference to %s behind a pointer that others can share, and they may use it after that is gone", what, to),
			Hint:    "store owned data, such as a copy, or put the values in an arena beside the reference and make that field `scoped` to it"})
	}
}

// followedByDrop returns the links in vals that destroying a value of type typ, which holds them, follows. What
// that value is in destroys it, also if its type doesn't say so.
func (w *linkWalk) followedByDrop(typ linkType, vals links) links {
	var out links
	for v := range w.held(vals) {
		if !v.dropped && v.typ != linkFn && w.dropFollows(typ, v) {
			if out == nil {
				out = links{}
			}
			v.dropped = true
			out[v] = true
		}
	}
	return out
}

// keep records that the part `path` of the place p keeps the closures in vals.
func (w *linkWalk) keep(p linkPlace, path string, vals links, span diag.Span) {
	w.store(linkPlace{in: w.made(p, linkKept, path, false, false)}, vals, span, "")
}

// held returns vals with every closure replaced by what it holds.
func (w *linkWalk) held(vals links) links {
	hasCode := false
	for v := range vals {
		hasCode = hasCode || v.kind == linkCode
	}
	if !hasCode {
		return vals
	}
	out, seen := links{}, links{}
	var add func(vals links)
	add = func(vals links) {
		for v := range vals {
			if v.kind != linkCode {
				out[v] = true
			} else if !seen[v] {
				seen[v] = true
				add(w.contents(v))
			}
		}
	}
	add(vals)
	return out
}

// checkVar checks storing val in the variable s.
func (w *linkWalk) checkVar(s *Symbol, val link, span diag.Span, via string) {
	_, isParam := w.st.params[s]
	outside := isParam && s.BindKind != BindOwned
	if s.BindKind != BindOwned && !outside {
		return // it stands for other places
	}
	into := fmt.Sprintf("%q", s.Name)
	d, known := w.st.decls[s]
	switch {
	case val.within != nil && known && (outside || !d.scope.within(val.within)):
		w.failWithin(span, via, val, into)
	case val.home.kind != homeVar:
	case outside:
		w.fail(span, via, val.home.sym, into)
	case !w.outlives(val.home.sym, s):
		w.fail(span, via, val.home.sym, into)
	}
	w.hold(s, outside, val, span)
}

// check reports a value stored in one that outlives it.
func (w *linkWalk) check(into, val link, span diag.Span, via string) {
	intoArg, valArg := into.home.kind != homeVar, val.home.kind != homeVar
	if into.sib != "" {
		w.checkSibling(into, val, span, via)
		return
	}
	name := "a value from outside this function"
	if !intoArg {
		name = fmt.Sprintf("a value in %q", into.home.sym.Name)
	}
	switch {
	case into.within == noScope:
		return // what a temporary holds ends with it
	case val.within != nil && (into.within == nil || !into.within.within(val.within)):
		w.failWithin(span, via, val, name)
		return
	case intoArg && valArg:
		w.noteStore(into, val, span)
	case valArg:
	case intoArg:
		w.fail(span, via, val.home.sym, name)
	case !w.outlives(val.home.sym, into.home.sym):
		w.fail(span, via, val.home.sym, name)
	case into.typ == linkKept:
		// What keeps a closure destroys it before anything that was borrowed from it.
		if val.home != into.home && !w.outlivesStrictly(val.home.sym, into.home.sym) {
			w.failKept(span, val.home.sym, into.home.sym)
		}
	case w.dropFollows(into.typ, val) && !w.outlivesStrictly(val.home.sym, into.home.sym):
		w.failDrop(span, w.typs[into.typ], val, val.home.sym)
	}
	if into.home == val.home && w.samePart(into, val) {
		return // whatever ends one of them ends the other
	}
	w.hold(w.st.homeOf(into), intoArg, val, span)
}

// noteStore records for the callers that val is stored in into.
func (w *linkWalk) noteStore(into, val link, span diag.Span) {
	k := [2]link{into, val}
	if _, ok := w.st.stores[k]; !ok {
		w.st.stores[k] = span
		w.grew = true
	}
}

// returned records that a function or closure returns vals at span.
func (w *linkWalk) returned(vals links, span diag.Span) {
	w.addTo(&w.body.out, vals)
	if !w.report {
		return
	}
	w.checkSlotLeaves(vals, span)
	var from types.ParamSet
	var ret types.Type
	if w.body.fi != nil {
		from, ret = w.body.fi.Sig.From, w.body.fi.Sig.Ret
	} else {
		from, ret = w.body.lit.Sig.From, w.body.lit.Sig.Ret
	}
	for v := range w.held(w.fit(vals, ret)) {
		switch {
		case v.within != nil:
			if from == 0 {
				w.failWithin(span, "", v, "the result of this function")
			}
		case v.home.kind == homeVar:
			if d, ok := w.st.decls[v.home.sym]; ok && (w.body.lit == nil || d.scope.inBody(w.body)) {
				w.fail(span, "", v.home.sym, "the result of this function")
			}
		case v.home.kind == homeArg && w.body.fi != nil && !from.Has(v.home.idx):
			w.failUnnamed(span, v.home.idx)
		}
	}
}

func (w *linkWalk) failUnnamed(span diag.Span, param int) {
	if !w.report || w.unsafe > 0 {
		return
	}
	name := w.body.fi.Sig.Params[param].Name
	word := "scoped(" + name + ")"
	if name == "self" {
		word = "scoped"
	}
	w.add(diag.Diagnostic{Severity: diag.Error, Span: span, Full: span,
		Message: fmt.Sprintf("the result refers to something in %q, but the function doesn't say so", name),
		Hint:    fmt.Sprintf("write the result type as `%s %s`, so that callers keep %q as it is while they use the result", word, w.body.fi.Sig.Ret, name)})
}

func (w *linkWalk) failWithin(span diag.Span, via string, val link, into string) {
	if !w.report || w.unsafe > 0 {
		return
	}
	what := "this"
	if via != "" {
		what = fmt.Sprintf("%q", via)
	}
	why, hint := "that is reached through another reference", "nothing keeps it from changing after this block; store a copy, or pass the variable that owns it"
	if val.within == noScope {
		why, hint = "in a temporary value, which is destroyed at the end of the statement", "bind it to a variable first, for example `let a = ...`"
	} else if val.via == linkUnknown {
		why = "that is only borrowed here"
	}
	w.addRanked(2, diag.Diagnostic{Severity: diag.Error, Span: span, Full: span,
		Message: fmt.Sprintf("%s can store a reference to something %s in %s, which lives longer", what, why, into), Hint: hint})
}

func (w *linkWalk) failKept(span diag.Span, from, keeper *Symbol) {
	if !w.report || w.unsafe > 0 {
		return
	}
	w.add(diag.Diagnostic{Severity: diag.Error, Span: span, Full: span,
		Message: fmt.Sprintf("%q keeps this closure, which refers to something in %q, but %q is destroyed first", keeper.Name, from.Name, from.Name),
		Hint:    fmt.Sprintf("declare %q before %q", from.Name, keeper.Name)})
}

func (w *linkWalk) fail(span diag.Span, via string, from *Symbol, into string) {
	if !w.report || w.unsafe > 0 {
		return
	}
	rank, msg := 1, fmt.Sprintf("this can store something scoped to %q in %s, which lives longer", from.Name, into)
	if via != "" {
		rank, msg = 0, fmt.Sprintf("%q can store something scoped to %q in %s, which lives longer", via, from.Name, into)
	}
	w.addRanked(rank, diag.Diagnostic{Severity: diag.Error, Span: span, Full: span, Message: msg,
		Hint: "one of the values here leads to the longer-lived one; a reference may only be stored behind a value that doesn't outlive what it refers to"})
}

func (w *linkWalk) failDrop(span diag.Span, holder types.Type, val link, from *Symbol) {
	if !w.report || w.unsafe > 0 {
		return
	}
	what, that := holder.String(), "this"
	if val.dropped {
		what, that = "something in this "+what, "that"
	}
	w.add(diag.Diagnostic{Severity: diag.Error, Span: span, Full: span,
		Message: fmt.Sprintf("%s follows its references when it is destroyed, but what %s refers to in %q may be destroyed first", what, that, from.Name),
		Hint:    "refer to something declared before the holder, or do the work before the end of the block instead of in `drop`"})
}

// linkError is an error with its rank among others for the same place, which is lower if it says more.
type linkError struct {
	diag.Diagnostic
	rank  int
	loose bool // only counts if there is no other error in its span
}

func (l *linker) add(d diag.Diagnostic) { l.addRanked(0, d) }

func (l *linker) addRanked(rank int, d diag.Diagnostic) {
	k := fmt.Sprintf("%s:%d:%d %s", d.Span.Start.File, d.Span.Start.Offset, d.Span.End.Offset, d.Message)
	if !l.seen[k] {
		l.seen[k] = true
		l.errs = append(l.errs, linkError{Diagnostic: d, rank: rank})
	}
}

func (s *linkScope) within(outer *linkScope) bool {
	for ; s != nil; s = s.outer {
		if s == outer {
			return true
		}
	}
	return false
}

func (s *linkScope) inBody(b *linkBody) bool {
	for ; s != nil; s = s.outer {
		if s.body == b {
			return true
		}
	}
	return false
}

// outlives reports whether a lives at least until the block of b ends.
func (w *linkWalk) outlives(a, b *Symbol) bool {
	if a == b {
		return true
	}
	da, okA := w.st.decls[a]
	db, okB := w.st.decls[b]
	if !okA || !okB || db.scope.within(da.scope) {
		return true
	}
	// What a closure is given lives as long as the call.
	return db.scope.body != nil && !da.scope.inBody(db.scope.body)
}

// outlivesStrictly reports whether a is destroyed after b.
func (w *linkWalk) outlivesStrictly(a, b *Symbol) bool {
	da, okA := w.st.decls[a]
	db, okB := w.st.decls[b]
	return !okA || !okB || a != b && w.outlives(a, b) && (da.scope != db.scope || da.order < db.order)
}
