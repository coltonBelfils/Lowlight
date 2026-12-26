package sema

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"lowlight/internal/ast"
	"lowlight/internal/diag"
)

// How long a variable that references were made from has to stay as it is (§7.6).
//
// In the block that makes a reference, the borrow checker keeps the variable from changing. The reference
// can go into something that lives longer:
//
//	let found: ?Ref[Node] = none
//	{ found? = arena.alloc(Node[]) }
//	arena.reset()                        // `found?` would dangle
//
// Every such store is a linkHold. Once a function has been walked, checkHolds compares its holds with
// the changes and moves that the borrow checker noted (BodyMaps.Changes). A hold starts at the store and
// ends with the block of what the reference was stored in, whatever that holds by then. A change
// earlier in a loop comes after the store as well, in the next iteration.

// linkHold says that something made from the variable that owns val is used until into ends.
type linkHold struct {
	into    *Symbol // nil if until is set, or if unknown
	outside bool    // it is stored in what the parameter into refers to, which ends after the function
	val     link
	span    diag.Span
	until   diag.Span // set for a value that nothing holds: the statement that uses it
}

type holdState struct {
	parts    map[link]map[string]bool // which parts of their variable references were made from
	holds    map[linkHold]bool
	loops    map[diag.Span]bool // loops and closures: what in them can run again
	branches [][]diag.Span      // of which only one runs
	assigns  []assignSpans
	ended    map[diag.Span]diag.Span // from a place that a call or assignment changes to that
	stored   map[link]bool           // references that something in this function holds
	makers   map[link][]linkMaker    // for references made from an argument, by the function called
}

// linkMaker is a call of a function that makes references from its argument arg, or from the part `part`
// of it.
type linkMaker struct {
	facts *fieldFacts // of the function that makes the call
	call  *ast.CallExpr
	arg   int
	part  string
}

// assignSpans are the parts of an assignment that don't run in the order of the source: value runs before all of
// the targets.
type assignSpans struct {
	targets []diag.Span
	value   diag.Span
}

func newHoldState() holdState {
	return holdState{parts: map[link]map[string]bool{}, holds: map[linkHold]bool{}, loops: map[diag.Span]bool{}, ended: map[diag.Span]diag.Span{},
		stored: map[link]bool{}, makers: map[link][]linkMaker{}}
}

// madeFrom records that references l are made from the part `path` of their variable: "" for all of it.
func (w *linkWalk) madeFrom(l link, path string) {
	set := w.st.parts[l]
	if set == nil {
		set = map[string]bool{}
		w.st.parts[l] = set
	}
	if !set[path] {
		set[path] = true
		w.grew = true
	}
}

// partsOf returns the parts that the references l are made from.
func (st *linkState) partsOf(l link) []string {
	if set := st.parts[l]; len(set) > 0 {
		return sortedKeys(set)
	}
	return []string{""}
}

func joinPath(a, b string) string {
	if a == "" || b == "" {
		return a + b
	}
	return a + "." + b
}

func splitPath(p string) []string {
	if p == "" {
		return nil
	}
	return strings.Split(p, ".")
}

// samePart reports whether a and b are made from one and the same part of a variable.
func (w *linkWalk) samePart(a, b link) bool {
	p, q := w.st.partsOf(a), w.st.partsOf(b)
	return len(p) == 1 && slices.Equal(p, q)
}

// path returns which part of its variable e is (see placePath).
func (w *linkWalk) path(e ast.Expr) []string {
	part := func(base ast.Expr, step string) []string {
		p := w.path(base)
		return append(p[:len(p):len(p)], step)
	}
	switch v := unwrapExprWrappers(e).(type) {
	case *ast.UnaryExpr:
		if c := w.info(v).RefCall; c != nil {
			return w.path(c)
		}
		return w.path(v.Operand)
	case *ast.MemberExpr:
		return part(w.a.resolvedMemberBase(v), v.Member)
	case *ast.IndexExpr:
		if w.info(v).IndexPlace {
			return []string{"*"}
		}
		return part(v.Base, "[]")
	case *ast.SliceExpr:
		return part(v.Base, "[]")
	case *ast.CallExpr:
		if inf := w.info(v); inf.MethodRecv != nil && isProjectionBuiltin(inf.BuiltinName) {
			return part(inf.MethodRecv, "*")
		}
		return []string{"*"}
	}
	return nil
}

// repeats notes that what is at span can run more than once.
func (w *linkWalk) repeats(span diag.Span) {
	if w.report {
		w.st.loops[span] = true
	}
}

// arms notes that only one of the branches at spans runs.
func (w *linkWalk) arms(spans ...diag.Span) {
	if w.report && len(spans) > 1 {
		w.st.branches = append(w.st.branches, spans)
	}
}

// changedAt notes that the change of the place e happens at the end of span.
func (w *linkWalk) changedAt(e ast.Expr, span diag.Span) {
	if w.report {
		w.st.ended[e.GetSpan()] = span
		w.st.ended[w.a.stripArg(e).GetSpan()] = span
	}
}

// homeOf returns the variable that l belongs to, or the parameter that leads to it.
func (st *linkState) homeOf(l link) *Symbol {
	switch l.home.kind {
	case homeArg, homeBehind, homeDeep:
		return st.fn.syms[l.home.idx]
	}
	return l.home.sym
}

// hold records that val is stored in the variable into at span.
func (w *linkWalk) hold(into *Symbol, outside bool, val link, span diag.Span) {
	if !w.report {
		return
	}
	w.st.stored[val] = true
	if val.home.kind == homeVar || val.home.kind == homeArg {
		w.st.holds[linkHold{into: into, outside: outside, val: val, span: span}] = true
	}
}

// use records that the statement being walked uses vals, the value of what is at span.
func (w *linkWalk) use(vals links, span diag.Span) {
	if !w.report || span.End.Offset >= w.stmtAt.End.Offset {
		return
	}
	for v := range w.held(vals) {
		if v.home.kind == homeVar || v.home.kind == homeArg {
			w.st.holds[linkHold{val: v, span: span, until: w.stmtAt}] = true
		}
	}
}

func contains(outer, inner diag.Span) bool {
	return outer.Start.File == inner.Start.File && outer.Start.Offset <= inner.Start.Offset && inner.End.Offset <= outer.End.Offset
}

// checkHolds reports the changes in the function of st to variables that something still refers to.
func (l *linker) checkHolds(st *linkState) {
	if len(st.holds) == 0 {
		return
	}
	changes := map[*Symbol][]varUse{}
	done := map[*BodyMaps]bool{}
	collect := func(bm *BodyMaps) {
		if done[bm] {
			return
		}
		done[bm] = true
		for _, u := range bm.Changes {
			st.owners(u.sym, u.path, map[*Symbol]bool{}, func(s *Symbol, path []string) {
				u.sym, u.path = s, path
				changes[s] = append(changes[s], u)
			})
		}
	}
	collect(st.fn.bm)
	for _, b := range st.lits {
		collect(b.bm)
	}
	holds := make([]linkHold, 0, len(st.holds))
	for h := range st.holds {
		holds = append(holds, h)
	}
	sort.Slice(holds, func(i, j int) bool {
		a, b := holds[i], holds[j]
		if a.span.End.Offset != b.span.End.Offset {
			return a.span.End.Offset < b.span.End.Offset
		}
		if (a.into == nil) != (b.into == nil) {
			return b.into == nil
		}
		return a.into != nil && a.into.Name < b.into.Name
	})
	for _, h := range holds {
		for _, u := range changes[st.homeOf(h.val)] {
			if slices.ContainsFunc(st.partsOf(h.val), func(p string) bool { return pathsOverlap(splitPath(p), u.path) }) {
				l.checkHold(st, h, u)
			}
		}
	}
}

// owners calls f with the variables that sym, which may only borrow, stands for.
func (st *linkState) owners(sym *Symbol, path []string, seen map[*Symbol]bool, f func(*Symbol, []string)) {
	if sym == nil || seen[sym] {
		return
	}
	seen[sym] = true
	al, ok := st.alias[sym]
	if sym.BindKind == BindOwned || !ok {
		f(sym, path)
		return
	}
	for s := range al.vars {
		st.owners(s, nil, seen, f)
	}
}

// checkHold reports the change u to the variable that h.val is made from if it can come during h.
func (l *linker) checkHold(st *linkState, h linkHold, u varUse) {
	end := u.span
	if e, ok := st.ended[u.span]; ok {
		end = e
	}
	during := h.until
	if h.into != nil && !h.outside {
		during = st.decls[h.into].scope.span
	}
	if during != (diag.Span{}) && !contains(during, u.span) {
		return
	}
	name := "something outside this function"
	switch {
	case h.until != (diag.Span{}):
		name = "this statement"
	case h.into != nil:
		name = fmt.Sprintf("%q", h.into.Name)
	}
	what := fmt.Sprintf("cannot %s %q", u.action, placeName(u.sym, u.path))
	if st.runsAfter(end, h.span) && !st.eitherOr(h.span, u.span) {
		hint := fmt.Sprintf("do this before line %d, or end what uses it first by putting it in an inner `{ ... }` block", h.span.Start.Line)
		l.add(diag.Diagnostic{Severity: diag.Error, Span: u.span, Full: u.span,
			Message: fmt.Sprintf("%s here: %s may still refer to something in it", what, name), Hint: hint})
		return
	}
	if h.until != (diag.Span{}) {
		return
	}
	for r := range st.loops {
		if contains(r, h.span) && contains(r, u.span) && !contains(r, u.sym.Span) && (h.outside || h.into == nil || !contains(r, h.into.Span)) {
			hint := "the reference has to end first"
			if !h.outside && h.into != nil {
				hint = fmt.Sprintf("declare %q inside the loop or closure, so that it ends with each run", h.into.Name)
			}
			l.add(diag.Diagnostic{Severity: diag.Error, Span: u.span, Full: u.span,
				Message: fmt.Sprintf("%s here: this runs more than once, and %s may refer to something in it from an earlier run", what, name), Hint: hint})
			return
		}
	}
}

// madeBy notes that the function called by w.call makes the references ls from the part `part` of its
// argument arg.
func (w *linkWalk) madeBy(ls links, arg int, part string) {
	if !w.report || w.callExpr == nil || w.body.facts == nil {
		return
	}
	m := linkMaker{facts: w.body.facts, call: w.callExpr, arg: arg, part: part}
	for l := range ls {
		if !slices.Contains(w.st.makers[l], m) {
			w.st.makers[l] = append(w.st.makers[l], m)
		}
	}
}

// lendStored makes the by-field rule hold what references are made from that a called function stores
// somewhere: with a `Ref[Ctx]` in c, `fill(c.arena, &nodes)` borrows `Ctx.arena` like `c.arena.alloc(...)`
// does. It reports whether there are any.
func (l *linker) lendStored(st *linkState) bool {
	found := false
	for v := range st.stored {
		for _, m := range st.makers[v] {
			if m.facts.lendArg(m) {
				l.a.again(m.facts)
				found = true
			}
		}
	}
	return found
}

// assigns notes in which order the parts of v run.
func (w *linkWalk) assigns(v *ast.AssignStmt, targets []ast.Expr) {
	if !w.report {
		return
	}
	if ie, ok := unwrapExprWrappers(v.Target).(*ast.IndexExpr); ok && !v.IsUnpack {
		if w.info(ie).IndexAssignCall != nil {
			return // `c.must_set(i, v)`, which runs in the order of the source
		}
		if w.a.implicitInsert(w.bm, v) != nil {
			targets = []ast.Expr{ie.Base} // the key runs first, then the value, and then this
		}
	}
	as := assignSpans{value: v.Value.GetSpan()}
	for _, t := range targets {
		as.targets = append(as.targets, t.GetSpan())
	}
	w.st.assigns = append(w.st.assigns, as)
}

// runsAfter reports whether what is at a ends after what is at b does, if both run once.
func (st *linkState) runsAfter(a, b diag.Span) bool {
	for _, as := range st.assigns {
		inTarget := func(s diag.Span) bool {
			return slices.ContainsFunc(as.targets, func(t diag.Span) bool { return contains(t, s) })
		}
		if inTarget(a) && contains(as.value, b) {
			return true
		}
		if contains(as.value, a) && inTarget(b) {
			return false
		}
	}
	return a.End.Offset > b.End.Offset
}

// eitherOr reports whether a and b are in branches of which only one runs.
func (st *linkState) eitherOr(a, b diag.Span) bool {
	return slices.ContainsFunc(st.branches, func(arms []diag.Span) bool {
		in := func(s diag.Span) int {
			return slices.IndexFunc(arms, func(arm diag.Span) bool { return contains(arm, s) })
		}
		i, j := in(a), in(b)
		return i >= 0 && j >= 0 && i != j
	})
}
