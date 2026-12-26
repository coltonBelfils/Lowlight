package sema

import (
	"fmt"
	"slices"
	"sort"

	"lowlight/internal/ast"
	"lowlight/internal/diag"
	"lowlight/internal/token"
	"lowlight/internal/types"
)

// The by-field rule (§7.4): while a field is read through a reference, nothing may change that field
// on any value of the type through a reference, also not in a called function.
//
// The borrow checker follows variables, so it doesn't see that two references point at one value. This
// pass does it by field instead (field_places.go), once every body is checked:
//
//   - fieldWalker walks each function and closure once and notes, in evaluation order, the changes and
//     the calls, each with what is being read at that moment.
//   - summarize works out what each function changes and which of its closure parameters it calls while
//     something is read, from what the functions that it calls do (field_reach.go).
//   - checkFacts compares each change with what is being read.
//
// A parameter may be what a reference points at. Two parameters can't be the same value, because the
// call would give one place to both (checkCallArgs). A parameter against a reference of the same type
// is checked in the function. Against a reference to a larger value, which may contain what the
// parameter borrows, only the caller knows: that becomes one of the function's demands.
//
// What a `scoped` result is borrowed from is held until the block ends (fieldLend). If a `&self` method
// lent it, as `split_at_mut` does, the result may change it without a trace, so it can't be read either.

// fieldHold is a place being read or borrowed for a while.
type fieldHold struct {
	place fieldPlace
	span  diag.Span
	what  string       // what reads it, for messages: "this loop"
	lent  bool         // to a value that can be stored, not only read here
	takes bool         // what holds it may change it, so nothing else may read it
	also  []*fieldHold // the same for the other places that the value may be in
	// lender is the call that lent it, for messages.
	lender *ast.CallExpr
}

// fieldLend holds the source of a `scoped` result from the call that made it until its block ends.
type fieldLend struct {
	*fieldHold
	param *Symbol // set if the result can leave the block: the parameter that it is borrowed from
	seq   int
	end   *int
	loops []int
}

// covers reports whether ev can happen while l lasts.
func (l *fieldLend) covers(ev *fieldEvent) bool {
	if l.param == nil {
		return ev.seq > l.seq && ev.seq <= *l.end
	}
	return ev.seq > l.seq || shareLoop(l.loops, ev.loops)
}

func shareLoop(a, b []int) bool {
	return slices.ContainsFunc(a, func(l int) bool { return slices.Contains(b, l) })
}

// fieldEvent is a change, a read or a call, with what is held at that point.
type fieldEvent struct {
	span  diag.Span
	seq   int
	end   *int // when the block ends
	loops []int
	holds []*fieldHold
	read  *fieldPlace // only noted if a.fieldsTaken
	// change is what an assignment, or a `&` borrow by code outside the program, changes.
	change *fieldPlace
	call   *fieldCall
	// ending says that only holds are held, and with leaves also what the result of the function may be
	// borrowed from: this is where a block ends.
	ending, leaves bool
}

type fieldCall struct {
	expr    *ast.CallExpr
	name    string
	targets func() []*fieldFacts
	args    []fieldArg // the receiver comes first
	// drops is the type of a value that is destroyed here, or made here and so destroyed somewhere near.
	drops types.Type
	// closureParam is the parameter that is called, when a function calls its own closure parameter.
	closureParam *Symbol
}

// onlyDrops reports whether nothing happens at ev but the end of a value.
func (ev *fieldEvent) onlyDrops() bool {
	return ev.call != nil && ev.call.drops != nil && ev.call.expr == nil && ev.call.targets == nil
}

type fieldArg struct {
	place  fieldPlace
	held   bool // a borrow of place, not a copy or a new value
	mut    bool
	stored bool // through a `&self` method that needs the place, not what is in it
	span   diag.Span
	// closures returns the closures and functions that it may be, if the callee can call it. For a parameter
	// passed on, which only the caller knows, closureParam is set instead.
	closures     func() []*fieldFacts
	closureParam *Symbol
}

// paramUse is a use of a read-only parameter. Those are passed as copied bits, so what they point at
// may be gone after a change.
type paramUse struct {
	place fieldPlace
	seq   int
	loops []int
	span  diag.Span
}

// changeCause says where a function makes a change, for messages.
type changeCause struct {
	place fieldPlace
	span  diag.Span
	next  *changeCause // for a change made by a call: the same in the called function
}

// demand says that param and other must not overlap, because the function changes one while it reads
// the other. In a closure, other may also be in a parameter of the function around it.
type demand struct {
	param fieldPlace
	other fieldPlace
	span  diag.Span
}

// givenArg is what a function calls one of its closure parameters with, as argument arg.
type givenArg struct {
	arg   int
	place fieldPlace
}

// fieldFacts is what one function or closure does.
type fieldFacts struct {
	name   string
	fi     *FuncInstance
	lit    *LambdaInfo
	bm     *BodyMaps
	syms   []*Symbol
	sig    []types.FuncParam
	unsafe bool    // it uses `unsafe`, so what it does to its parameters isn't known in detail
	begun  bool    // it has been summarized at least once
	stale  bool    // it has to be summarized again
	users  factSet // whose summaries depend on it
	events []fieldEvent
	uses   []paramUse
	lends  []*fieldLend

	seen    map[string]*changeCause          // read through references, or in what a closure captured
	changes map[string]*changeCause          // through references, or in what a closure captured
	params  map[string]*changeCause          // in `&` parameters
	reads   map[*Symbol]map[string]fieldHold // held while calling a closure parameter
	gives   map[*Symbol]map[string]givenArg  // by closure parameter
	demands map[string]demand
}

func (arg *fieldArg) mayCall() []*fieldFacts {
	if arg.closures == nil {
		return nil
	}
	return arg.closures()
}

func (f *fieldFacts) paramIndex(sym *Symbol) int {
	for i, s := range f.syms {
		if s == sym {
			return i
		}
	}
	return -1
}

type fieldWalker struct {
	a      *Analyzer
	bm     *BodyMaps
	facts  *fieldFacts
	names  map[*Symbol]fieldPlace      // variables that stand for a place: `if ... as`, loops
	params map[*Symbol]types.FuncParam // of this function and the closures' around it
	holds  []*fieldHold
	loops  []int
	seq    *int
	end    *int                             // when the block ends
	lits   map[*Symbol]func() []*fieldFacts // variables that always hold a known closure or function
	made   []madeValue                      // what the enclosing blocks and statements destroy
	starts map[int]int                      // by TargetID: the length of made before a construct
	given  ast.Expr                         // what gets the value of this says when it is destroyed
}

// madeValue is a value that is destroyed when its block or statement ends, unless it was given away.
type madeValue struct {
	typ   types.Type
	span  diag.Span
	param bool // an `own` parameter
}

func (w *fieldWalker) info(e ast.Expr) *ExprInfo {
	if inf := w.bm.ExprInfos[e]; inf != nil {
		return inf
	}
	return &ExprInfo{Type: types.TypeInvalid}
}

// walkFunc returns the facts of fi, and adds those of it and the closures in it to the table.
func (a *Analyzer) walkFunc(fi *FuncInstance) *fieldFacts {
	prev := a.curBM
	a.curBM = fi.BodyMaps
	defer func() { a.curBM = prev }()
	f := &fieldFacts{name: fi.Name, fi: fi, bm: fi.BodyMaps, syms: fi.ParamSyms, sig: fi.Sig.Params}
	f.init()
	a.facts.of[fi] = f
	a.facts.all = append(a.facts.all, f)
	w := a.newFieldWalker(fi.BodyMaps, f)
	w.body(f, fi.Body)
	return f
}

// body walks e, the body of the function or closure f.
func (w *fieldWalker) body(f *fieldFacts, e ast.Expr) {
	w.addParams(f)
	w.expr(e)
	w.destroy(0, e, "the result")
}

func (a *Analyzer) newFieldWalker(bm *BodyMaps, f *fieldFacts) *fieldWalker {
	seq, end := 0, endless
	return &fieldWalker{a: a, bm: bm, facts: f, names: map[*Symbol]fieldPlace{}, params: map[*Symbol]types.FuncParam{},
		lits: map[*Symbol]func() []*fieldFacts{}, seq: &seq, end: &end, starts: map[int]int{}}
}

// endless is the end of a block that is still being walked.
const endless = 1 << 60

func (f *fieldFacts) init() {
	f.seen = map[string]*changeCause{}
	f.changes, f.params = map[string]*changeCause{}, map[string]*changeCause{}
	f.reads, f.demands = map[*Symbol]map[string]fieldHold{}, map[string]demand{}
	f.gives = map[*Symbol]map[string]givenArg{}
}

func (w *fieldWalker) addParams(f *fieldFacts) {
	for i, s := range f.syms {
		if s != nil && i < len(f.sig) {
			w.params[s] = f.sig[i]
			if f.sig[i].Mode == types.ModeOwn && w.a.runsDrop(s.Type) {
				w.made = append(w.made, madeValue{typ: s.Type, span: s.Span, param: true})
			}
		}
	}
}

// ----------------------------------------------------------------------------
// Walking a body
// ----------------------------------------------------------------------------

func (w *fieldWalker) hold(p fieldPlace, span diag.Span, what string) *fieldHold {
	return w.holdAll(p, false, span, what)
}

// holdFor holds p for variables that borrow what is in it. One that can change that doesn't mind other
// changes of it, as long as it stays where it is.
func (w *fieldWalker) holdFor(p fieldPlace, mut bool, span diag.Span, what string) *fieldHold {
	return w.holdAll(p, mut, span, what)
}

func (w *fieldWalker) holdAll(p fieldPlace, mut bool, span diag.Span, what string) *fieldHold {
	var first *fieldHold
	w.holds = w.holds[:len(w.holds):len(w.holds)]
	for _, q := range p.all() {
		q.shell = q.shell || mut
		h := &fieldHold{place: q, span: span, what: what, lent: mut}
		w.holds = append(w.holds, h)
		if first == nil {
			first = h
		} else {
			first.also = append(first.also, h)
		}
	}
	return first
}

func (w *fieldWalker) event(e fieldEvent) {
	*w.seq++
	e.seq, e.end, e.loops, e.holds = *w.seq, w.end, w.loops, w.holds
	w.facts.events = append(w.facts.events, e)
}

func (w *fieldWalker) change(p fieldPlace, span diag.Span) {
	for _, q := range p.all() {
		if q.base != baseOwned {
			w.event(fieldEvent{span: span, change: &q})
		}
	}
}

// makes notes that a value of type t is made here, or replaced or given away, and so destroyed somewhere near.
func (w *fieldWalker) makes(t types.Type, span diag.Span) {
	if w.a.runsDrop(t) {
		w.made = append(w.made, madeValue{typ: t, span: span})
		w.event(fieldEvent{span: span, call: &fieldCall{name: "this", drops: t}})
	}
}

// destroy notes that what was made since from is destroyed, and then forgets it. e is what is used after that:
// the result of a block, or the value of a variable. what names it for messages.
func (w *fieldWalker) destroy(from int, e ast.Expr, what string) {
	w.destroyBefore(from, e, what)
	w.made = w.made[:from:from]
}

// destroyBefore is destroy, for one of the ways to leave a block.
func (w *fieldWalker) destroyBefore(from int, e ast.Expr, what string) {
	if len(w.made) == from {
		return
	}
	prev := w.holds
	w.holds = nil
	leaves := w.holdResult(e, what)
	for i, m := range w.made[from:] {
		again := slices.ContainsFunc(w.made[from+i+1:], func(n madeValue) bool { return sameType(m.typ, n.typ) })
		if m.param || !again && (leaves || len(w.holds) > 0) {
			w.event(fieldEvent{span: m.span, call: &fieldCall{name: "this", drops: m.typ}, ending: true, leaves: leaves})
		}
	}
	w.holds = prev
}

// holdResult holds what the value e is borrowed from. It reports whether e may also be borrowed from
// something that it can't tell.
func (w *fieldWalker) holdResult(e ast.Expr, what string) (unknown bool) {
	for _, r := range w.bm.results(e) {
		lent := false
		for _, l := range w.facts.lends {
			if l.span == r.GetSpan() {
				h := *l.fieldHold
				h.what = what
				w.holds, lent = append(w.holds[:len(w.holds):len(w.holds)], &h), true
			}
		}
		p, ok := w.place(r)
		if ok && len(p.typs) > 0 && !isPlain(p.typ()) {
			if _, isRef := w.a.pointee(p.typ()); !isRef {
				for _, q := range p.all() {
					if q.base != baseOwned {
						w.hold(q, r.GetSpan(), what).lent = true
						lent = true
					}
				}
			}
		}
		unknown = unknown || !lent && typeMayHoldArenaRef(w.info(r).OwnType())
	}
	return unknown
}

func (w *fieldWalker) inLoop(fn func()) {
	*w.seq++
	prev := w.loops
	w.loops = append(prev[:len(prev):len(prev)], *w.seq)
	fn()
	w.loops = prev
}

// scoped runs fn and then forgets what it started to hold.
func (w *fieldWalker) scoped(fn func()) {
	prev := w.holds
	fn()
	w.holds = prev
}

// block is scoped for what the borrow checker treats as a block of its own.
func (w *fieldWalker) block(fn func()) {
	prev, end := w.end, endless
	w.end = &end
	w.scoped(fn)
	end = *w.seq
	w.end = prev
}

// lend holds what the `scoped` result of call is borrowed from. The result can be stored anywhere in the
// block, so that lasts until the block ends. A lent value is held by what uses it instead.
func (w *fieldWalker) lend(call *ast.CallExpr) {
	inf := w.info(call)
	if inf.Loan || inf.PlaceCall {
		return
	}
	if isRefTo(call) {
		w.lendRef(call)
		return
	}
	for _, s := range w.sources(call) {
		p, ok := w.basePlace(s.arg)
		if !ok {
			continue
		}
		t := inf.OwnType()
		refs := w.a.onlyRefs(t)
		what := "the reference"
		if inf.Sibling != nil {
			what = fmt.Sprintf("the value of `%s`", w.a.callName(call, inf))
		} else if !inf.RefSlice {
			what = fmt.Sprintf("the result of `%s`", w.a.callName(call, inf))
		}
		for _, q := range p.all() {
			if q.base == baseOwned {
				continue
			}
			param := w.lender(s.arg, refs && s.mode == types.ModeRead && q.base == baseParam)
			w.facts.lends = append(w.facts.lends, &fieldLend{param: param, seq: *w.seq, end: w.end, loops: w.loops,
				fieldHold: &fieldHold{place: q.step("*", t), span: call.Span, what: what, lent: true, takes: !refs && s.mode == types.ModeMut, lender: call}})
		}
	}
}

// lendRef is lend for a `&place` (taken_refs.go). A reference follows changes of what it points at, so that
// only has to stay where it is.
func (w *fieldWalker) lendRef(call *ast.CallExpr) {
	arg := w.a.stripArg(call.Args[0])
	p, ok := w.place(arg)
	if !ok {
		return
	}
	for _, q := range p.all() {
		if q.base == baseOwned {
			continue
		}
		param := w.lender(arg, false)
		for _, c := range q.shells() {
			w.facts.lends = append(w.facts.lends, &fieldLend{param: param, seq: *w.seq, end: w.end, loops: w.loops,
				fieldHold: &fieldHold{place: c, span: call.Span, what: "the reference", lent: true, lender: call}})
		}
	}
}

// lendArg holds the argument that m makes references from, like lend does. It reports whether that is new
// and the argument is reached through a reference or is in a parameter.
func (f *fieldFacts) lendArg(m linkMaker) bool {
	i := slices.IndexFunc(f.events, func(ev fieldEvent) bool { return ev.call != nil && ev.call.expr == m.call })
	if i < 0 || m.arg >= len(f.events[i].call.args) {
		return false
	}
	ev := &f.events[i]
	arg := ev.call.args[m.arg]
	if len(arg.place.typs) == 0 {
		return false
	}
	lent := false
	for _, p := range arg.place.all() {
		if p.base == baseOwned {
			continue
		}
		h := &fieldHold{place: p.along(m.part).step("*", types.TypeVoid), span: m.call.Span, what: "what `" + ev.call.name + "` stored", lent: true}
		if slices.ContainsFunc(f.lends, func(l *fieldLend) bool { return l.span == h.span && l.place.key() == h.place.key() }) {
			continue
		}
		l := &fieldLend{fieldHold: h, seq: ev.seq, end: ev.end, loops: ev.loops}
		if p.base == baseParam {
			l.param = p.param
		}
		f.lends = append(f.lends, l)
		lent = true
	}
	return lent
}

// lender returns the parameter that e is in, if what is borrowed from e can leave the block: always if it
// is a reference, and otherwise only as the result of the function.
func (w *fieldWalker) lender(e ast.Expr, always bool) *Symbol {
	switch v := unwrapExprWrappers(e).(type) {
	case *ast.IdentExpr:
		sym := w.info(v).Sym
		if _, ok := w.params[sym]; ok && (always || sym.IsLendSource) {
			return sym
		}
	case *ast.UnaryExpr:
		if c := w.info(v).RefCall; c != nil {
			return w.lender(c, always)
		}
		return w.lender(v.Operand, always)
	case *ast.MemberExpr:
		return w.lender(w.a.resolvedMemberBase(v), always)
	case *ast.IndexExpr:
		return w.lender(v.Base, always)
	case *ast.SliceExpr:
		return w.lender(v.Base, always)
	case *ast.CallExpr:
		if inf := w.info(v); inf.MethodRecv != nil && isProjectionBuiltin(inf.BuiltinName) {
			return w.lender(inf.MethodRecv, always)
		}
		for _, s := range w.sources(v) {
			if sym := w.lender(s.arg, always); sym != nil {
				return sym
			}
		}
	}
	return nil
}

func (w *fieldWalker) stmt(s ast.Stmt) {
	switch v := s.(type) {
	case *ast.ExprStmt:
		made := len(w.made)
		w.expr(v.Expr)
		w.made = w.made[:made:made]
	case *ast.UnwindStmt:
		w.expr(v.Value)
		if v.Value != nil {
			w.destroyBefore(w.startOf(v), v.Value, "the result")
		}
	case *ast.VarStmt:
		lends, made := len(w.facts.lends), len(w.made)
		if v.Value != nil {
			w.give(v.Value)
		}
		if v.FallbackUnwind != nil {
			w.stmt(v.FallbackUnwind)
		}
		sym := w.bm.VarSymbols[v]
		if v.Value != nil {
			w.destroy(made, v.Value, fmt.Sprintf("%q", v.Name))
		}
		if sym == nil || v.Value == nil {
			return
		}
		if !v.Scoped {
			w.makes(sym.Type, v.Span)
		}
		if fs := w.knownClosure(stripOwn(v.Value)); fs != nil && !w.a.isReassigned(sym) {
			w.lits[sym] = fs
		}
		p, ok := w.lentPlace(v, sym.Type)
		if !ok || p.base == baseOwned {
			return
		}
		what := fmt.Sprintf("%q", v.Name)
		from := p.from[:len(p.from):len(p.from)]
		if v.Scoped {
			from = append(from, w.hold(p, v.Span, what))
		}
		for _, l := range w.facts.lends[lends:] {
			for _, e := range w.bm.results(v.Value) {
				if e.GetSpan() == l.span {
					l.what, l.span = what, v.Span
					from = append(from, l.fieldHold)
				}
			}
		}
		if _, isRef := w.a.pointee(sym.Type); !isRef {
			p.from = from
			w.names[sym] = p
		}
	case *ast.AssignStmt:
		made := len(w.made)
		w.assign(v)
		w.made = w.made[:made:made]
	}
}

// startOf returns the length of w.made before the construct that v leaves.
func (w *fieldWalker) startOf(v *ast.UnwindStmt) int {
	for id, n := range w.starts {
		if slices.Contains(w.bm.Yields[id], v.Value) {
			return n
		}
	}
	return 0
}

// lentPlace returns the place that the new variable v, whose type is t, borrows from: what a
// `let scoped` variable names, and what a call it is declared with borrows its result from.
func (w *fieldWalker) lentPlace(v *ast.VarStmt, t types.Type) (p fieldPlace, ok bool) {
	for _, e := range w.bm.results(v.Value) {
		call, isCall := e.(*ast.CallExpr)
		switch {
		case isCall:
			q, okQ := w.resultPlace(call, t)
			p, ok = eitherPlace(p, ok, q, okQ)
		case v.Scoped:
			q, okQ := w.place(e)
			p, ok = eitherPlace(p, ok, q, okQ)
		}
	}
	return p, ok
}

func (w *fieldWalker) assign(v *ast.AssignStmt) {
	targets := v.UnpackTargets
	if !v.IsUnpack {
		targets = []ast.Expr{v.Target}
	}
	inf := w.info(v.Target)
	compound := !v.IsUnpack && v.Op != token.Assign
	n := len(w.holds)
	nLends := len(w.facts.lends)
	defer func() {
		for _, t := range targets {
			w.endAt(t, nLends)
		}
	}()
	if compound {
		// As for a variable, the right side can't change a target that isn't plain, though that is read later.
		if p, ok := w.place(v.Target); ok && p.base != baseOwned && !isPlain(p.typ()) {
			w.hold(p, v.Target.GetSpan(), "this assignment")
		}
	}
	w.give(v.Value)
	w.holds = w.holds[:n]
	for _, t := range targets {
		if compound {
			// A value that is borrowed must last until the target, which runs after it, is changed.
			if p, ok := w.place(v.Value); ok && p.base != baseOwned && !isPlain(p.typ()) {
				w.hold(p, v.Value.GetSpan(), "the right side of this assignment")
			}
		}
		w.placeParts(t)
		w.holds = w.holds[:n]
		if p, ok := w.place(t); ok {
			w.change(p, t.GetSpan())
			if p.base == baseOwned && !compound {
				w.makes(p.typ(), t.GetSpan())
			}
		} else if ie, isIndex := unwrapExprWrappers(t).(*ast.IndexExpr); isIndex {
			if call := w.info(ie).IndexAssignCall; call != nil {
				w.call(call)
			}
		}
	}
	if inf.OpMethod != nil {
		w.opCall(inf.OpMethod, v.Span, v.Target, v.Value)
	}
	w.implicit(w.a.implicitInsert(w.bm, v))
	if v.FallbackUnwind != nil {
		w.stmt(v.FallbackUnwind)
	}
}

func (w *fieldWalker) opCall(fi *FuncInstance, span diag.Span, operands ...ast.Expr) {
	c := &fieldCall{name: fi.Name, targets: w.a.factsOf(fi)}
	for i, e := range operands {
		if i < len(fi.Sig.Params) {
			c.args = append(c.args, w.arg(e, fi.Sig.Params[i]))
		}
	}
	w.event(fieldEvent{span: span, call: c})
}

// use notes that what e names is read.
func (w *fieldWalker) use(e ast.Expr) {
	p, ok := w.place(e)
	if ok {
		w.read(p, e.GetSpan())
	}
	if !ok || p.base != baseParam || w.params[p.param].Mode != types.ModeRead || isPlain(p.typ()) || isPlain(p.root()) {
		return
	}
	*w.seq++
	u := paramUse{place: p, seq: *w.seq, loops: w.loops, span: e.GetSpan()}
	if w.facts.paramIndex(p.param) < 0 {
		u.seq = 1 << 60 // captured by a closure, which may run later
	}
	w.facts.uses = append(w.facts.uses, u)
}

// read notes that p is read, which only matters if something may have a place to itself.
func (w *fieldWalker) read(p fieldPlace, span diag.Span) {
	if w.a.fieldsTaken && p.base != baseOwned {
		w.event(fieldEvent{span: span, read: &p})
	}
}

// placeParts walks the expressions inside the place e, such as indexes and calls it starts from.
func (w *fieldWalker) placeParts(e ast.Expr) {
	switch v := e.(type) {
	case nil, *ast.IdentExpr:
	case *ast.UnsafeExpr:
		w.facts.unsafe = true
		w.placeParts(v.Expr)
	case *ast.UnaryExpr:
		if c := w.info(v).RefCall; c != nil {
			w.expr(c)
			return
		}
		w.placeParts(v.Operand)
	case *ast.MemberExpr:
		w.placeParts(w.a.resolvedMemberBase(v))
		if c := w.info(v).SiblingCall; c != nil {
			w.lend(c)
		}
	case *ast.IndexExpr:
		if c := w.info(v).IndexCall; c != nil {
			w.expr(v)
			return
		}
		w.placeParts(v.Base)
		// The list is read again after the index, but not what it may itself be in.
		w.scoped(func() {
			if p, ok := w.basePlace(v.Base); ok && p.base != baseOwned {
				if p, part := p.upToUnstable(); part {
					w.hold(p, v.Base.GetSpan(), "this expression")
				}
			}
			w.expr(v.Index)
		})
	case *ast.SliceExpr:
		w.placeParts(v.Base)
		w.scoped(func() {
			w.holdPlace(v.Base, "this expression")
			w.expr(v.Low)
			w.expr(v.High)
		})
	default:
		w.expr(e)
	}
}

// holdPlace holds what e names if using it means pointing into it.
func (w *fieldWalker) holdPlace(e ast.Expr, what string) *fieldHold {
	if e == nil {
		return nil
	}
	p, ok := w.basePlace(e)
	if !ok || p.base == baseOwned || isPlain(p.typ()) {
		return nil
	}
	return w.hold(p, e.GetSpan(), what)
}

func isPlain(t types.Type) bool {
	return t == nil || t == types.TypeInvalid || t == types.TypeVoid || t == types.TypeNever || t.IsPlain()
}

func (w *fieldWalker) expr(e ast.Expr) {
	n := len(w.facts.lends)
	w.exprInner(e)
	w.endAt(e, n)
}

// endAt ends what e is the end of (lend_ends.go), among the lends from number from on.
func (w *fieldWalker) endAt(e ast.Expr, from int) {
	if len(w.facts.lends) > from && w.bm != nil {
		for _, c := range w.bm.LendEnds[e] {
			w.endLends(c, from)
		}
	}
}

func (w *fieldWalker) exprInner(e ast.Expr) {
	if inf := w.bm.ExprInfos[e]; inf != nil && inf.TargetID != 0 {
		w.starts[inf.TargetID] = len(w.made)
		defer delete(w.starts, inf.TargetID)
	}
	w.parts(e)
	w.implicit(w.a.implicitCalls(w.bm, e))
}

// implicit notes calls that the compiler makes by itself.
func (w *fieldWalker) implicit(calls []implicitCall) {
	for _, ic := range calls {
		c := &fieldCall{name: ic.fi.Name, targets: w.a.factsOf(ic.fi)}
		for i, p := range ic.fi.Sig.Params {
			var arg fieldArg
			if i < len(ic.args) && ic.args[i] != nil {
				arg = w.arg(ic.args[i], p)
				for _, s := range ic.path {
					if !arg.held {
						break
					}
					if s.name == "" {
						arg.place = newPlace(baseRef, s.typ)
					} else if s.name != "?" || arg.place.typ() != s.typ { // place already looks into an optional
						arg.place = arg.place.step(s.name, s.typ)
					}
				}
			}
			c.args = append(c.args, arg)
		}
		w.event(fieldEvent{span: ic.span, call: c})
	}
}

// parts walks the expressions that e is made of, and notes what e itself does with them.
func (w *fieldWalker) parts(e ast.Expr) {
	given := e != nil && w.given == e
	w.given = nil
	made := func(t types.Type) {
		if !given {
			w.makes(t, e.GetSpan())
		}
	}
	switch v := e.(type) {
	case nil:
	case *ast.IdentExpr:
		w.a.noteFnValue(w.info(v).Sym)
		w.use(v)
	case *ast.MemberExpr, *ast.SliceExpr:
		w.a.noteFnValue(w.info(v).Sym)
		w.use(v)
		w.placeParts(v)
	case *ast.IndexExpr:
		if c := w.info(v).IndexCall; c != nil {
			w.call(c)
			return
		}
		w.use(v)
		w.placeParts(v)
	case *ast.UnsafeExpr:
		w.facts.unsafe = true
		w.expr(v.Expr)
	case *ast.ComptimeExpr:
		if w.bm.ComptimeVals[v] == nil {
			w.expr(v.Expr)
		}
	case *ast.UnaryExpr:
		if c := w.info(v).RefCall; c != nil {
			w.call(c)
			return
		}
		w.expr(v.Operand)
		if v.Op == token.KwOwn {
			made(w.info(v.Operand).OwnType())
		}
	case *ast.BinaryExpr:
		w.expr(v.Left)
		w.scoped(func() {
			w.holdPlace(v.Left, "this expression")
			w.expr(v.Right)
		})
		if fi := w.info(v).OpMethod; fi != nil {
			w.opCall(fi, v.Span, v.Left, v.Right)
		}
	case *ast.InterpStringExpr:
		w.scoped(func() { w.inOrder(v.Exprs, "this string") })
	case *ast.VecLit:
		w.inOrder(v.Elems, "")
		made(w.info(v).Type)
	case *ast.ArrayLit:
		w.inOrder(v.Elems, "")
		made(w.info(v).Type)
	case *ast.SetLit:
		w.inOrder(v.Elems, "")
		made(w.info(v).Type)
	case *ast.TupleLit:
		w.inOrder(v.Elems, "")
		made(w.info(v).Type)
	case *ast.MapLit:
		for _, en := range v.Entries {
			w.expr(en.Key)
			w.expr(en.Value)
		}
		made(w.info(v).Type)
	case *ast.StructLit:
		for _, f := range v.Fields {
			w.give(f.Value)
		}
		made(w.info(v).Type)
	case *ast.RangeExpr:
		w.expr(v.Low)
		w.expr(v.High)
	case *ast.CallExpr:
		w.call(v)
	case *ast.FuncLit:
		w.closure(v)
		made(w.info(v).Type)
	case *ast.BlockExpr:
		if v.Unsafe {
			w.facts.unsafe = true
		}
		w.block(func() {
			made := len(w.made)
			for _, s := range v.Stmts {
				w.stmt(s)
			}
			w.expr(v.Tail)
			w.leave(made, v.Tail)
		})
	case *ast.StmtBodyExpr:
		w.block(func() { w.stmt(v.Stmt) })
	case *ast.IfExpr:
		w.ifExpr(v)
	case *ast.MatchExpr:
		w.match(v)
	case *ast.LockExpr:
		w.lock(v)
	case *ast.ForExpr:
		if u := w.bm.ComptimeForUnrolls[v]; u != nil {
			for _, it := range u.Iters {
				w.expr(it.Body)
			}
			return
		}
		w.loop(v.Kind, v.CondOrIter, v.RangeEnd, w.bm.ForSymbols[v], v.Var1Mut || v.Var2Mut, v.Body, v.Else)
	case *ast.WhileExpr:
		w.loop(v.Kind, v.CondOrIter, v.RangeEnd, w.bm.WhileSymbols[v], v.Var1Mut || v.Var2Mut, v.Body, v.Else)
	}
}

// give walks e, whose value is given to something that says when it is destroyed.
func (w *fieldWalker) give(e ast.Expr) {
	w.given = e
	w.expr(e)
}

// branch walks e, a block or a value of its own that is destroyed at its end, except for its result.
func (w *fieldWalker) branch(e ast.Expr) {
	made := len(w.made)
	w.expr(e)
	w.leave(made, e)
}

// leave notes that a block with the result e, in which everything since from was made, ends.
func (w *fieldWalker) leave(from int, e ast.Expr) {
	w.destroy(from, e, "the result of this block")
	if e != nil && !w.info(e).Lent && w.a.runsDrop(w.info(e).OwnType()) {
		w.made = append(w.made, madeValue{typ: w.info(e).OwnType(), span: e.GetSpan()})
	}
}

func (w *fieldWalker) inOrder(es []ast.Expr, what string) {
	for _, e := range es {
		w.give(e)
		if what != "" {
			w.holdPlace(e, what)
		}
	}
}

// bind makes sym stand for the place p, reached through h. A plain value is copied out, so its
// variable stands for itself.
func (w *fieldWalker) bind(sym *Symbol, p fieldPlace, h *fieldHold, mut bool) {
	if sym == nil || !mut && isPlain(sym.Type) {
		return
	}
	if h != nil {
		p.from = append(p.from[:len(p.from):len(p.from)], h)
	}
	w.names[sym] = p.step("*", sym.Type)
}

func (w *fieldWalker) loop(kind ast.ForKind, iter, end ast.Expr, syms [2]*Symbol, mut bool, body, els ast.Expr) {
	w.block(func() {
		if kind == ast.ForCond {
			w.inLoop(func() { w.expr(iter); w.branch(body) })
			return
		}
		nLends, made := len(w.facts.lends), len(w.made)
		w.expr(iter)
		w.expr(end)
		defer w.endLends(w.a.takenPart(iter), nLends)
		if kind == ast.ForIter {
			if p, ok := w.basePlace(iter); ok && p.base != baseOwned {
				h := w.holdFor(p, mut, iter.GetSpan(), "this loop")
				for _, s := range syms {
					w.bind(s, p, h, mut)
				}
			}
		}
		w.destroyBefore(made, iter, "this loop")
		w.inLoop(func() { w.branch(body) })
	})
	w.branch(els)
}

// endLends ends what the `&place` that ref stands for borrowed. It is among the lends from number from on.
// ref may be nil.
func (w *fieldWalker) endLends(ref *ast.CallExpr, from int) {
	if ref == nil {
		return
	}
	end := *w.seq
	for _, l := range w.facts.lends[from:] {
		if l.span == ref.Span && l.end == w.end {
			l.end, l.param = &end, nil
		}
	}
}

func (w *fieldWalker) ifExpr(v *ast.IfExpr) {
	if v.IsComptime {
		if b, ok := w.bm.ComptimeIfBranch[v]; ok {
			switch b {
			case 0:
				w.expr(v.Then)
			case 1, 2:
				w.expr(v.Else)
			}
			return
		}
	}
	nLends, made := len(w.facts.lends), len(w.made)
	w.expr(v.Cond)
	w.block(func() {
		if v.CondKind != ast.IfCondBool {
			var p fieldPlace
			var ok bool
			span := v.BindSpan
			if v.Cond != nil {
				p, ok = w.place(v.Cond)
				span = v.Cond.GetSpan()
			} else if orig := w.bm.IfOriginSyms[v]; orig != nil {
				p, ok = w.symPlace(orig, orig.Type)
			}
			if sym := w.bm.IfUnwrapSyms[v]; ok && sym != nil && p.base != baseOwned && (v.MutUnwrap || !isPlain(sym.Type)) {
				w.bind(sym, p, w.holdFor(p, v.MutUnwrap, span, "this `if`"), v.MutUnwrap)
			}
			w.destroyBefore(made, v.Cond, "this `if`")
		}
		w.branch(v.Then)
	})
	w.endAt(v, nLends)
	w.branch(v.Else)
}

func (w *fieldWalker) match(v *ast.MatchExpr) {
	arms := v.Arms
	if m, ok := w.bm.MatchArms[v]; ok {
		arms = m
	}
	// The subjects are read where they are, until the patterns have found an arm.
	outer := w.holds
	defer func() { w.holds = outer }()
	for i, s := range v.Scrutinees {
		made := len(w.made)
		w.expr(s)
		w.destroyBefore(made, s, "this `match`")
		w.holdSubject(s, bindsMut(v, i, w.info(s).Type))
	}
	subjects := len(w.holds)
	chosen, comptime := w.bm.ComptimeMatchArm[v]
	for i, arm := range arms {
		if comptime && i != chosen {
			continue
		}
		w.block(func() {
			for _, c := range arm.Cases {
				for j, pat := range c.Patterns {
					var s ast.Expr
					if j < len(v.Scrutinees) {
						s = v.Scrutinees[j]
					}
					w.pattern(pat, s)
				}
			}
			w.holds = append(outer[:len(outer):len(outer)], w.holds[subjects:]...)
			w.branch(arm.Body)
		})
	}
}

// holdSubject holds a subject of a `match`. A plain one is copied, or if its patterns change it, it only has
// to stay where it is.
func (w *fieldWalker) holdSubject(e ast.Expr, changed bool) {
	const what = "this `match`"
	if p, ok := w.basePlace(e); ok && isPlain(p.typ()) {
		if !changed {
			return
		}
		for _, q := range p.all() {
			for _, c := range q.shells() {
				if q.base != baseOwned {
					w.hold(c, e.GetSpan(), what)
				}
			}
		}
		return
	}
	w.holdPlace(e, what)
}

func (w *fieldWalker) pattern(pat ast.Pattern, subject ast.Expr) {
	switch p := pat.(type) {
	case *ast.ExprPattern:
		w.expr(p.Expr)
		w.implicit(w.a.implicitPatternCalls(w.bm, p, subject))
	case *ast.ContainsPattern:
		w.expr(p.Container)
		w.implicit(w.a.implicitPatternCalls(w.bm, p, subject))
	case *ast.MethodPattern:
		if vp := w.bm.BareVariantPatterns[p]; vp != nil {
			w.pattern(vp, subject)
		} else if mi := w.bm.MethodPatterns[p]; mi != nil {
			w.call(mi.Call)
		}
	case *ast.VariantPattern:
		if subject == nil {
			return
		}
		place, ok := w.basePlace(subject)
		if !ok || place.base == baseOwned {
			return
		}
		for i, sym := range w.bm.PatternSyms[p] {
			mut := i < len(p.Bindings) && p.Bindings[i].Mode == ast.PatternBindMut
			if sym != nil && (mut || !isPlain(sym.Type)) {
				w.bind(sym, place, w.holdFor(place, mut, subject.GetSpan(), "this `match`"), mut)
			}
		}
	}
}

func (w *fieldWalker) lock(v *ast.LockExpr) {
	w.expr(v.Subject)
	hook := func(c *ast.CallExpr) {
		if c != nil {
			w.expr(c)
		}
	}
	li := w.bm.Locks[v]
	if li != nil {
		hook(li.Acquire)
		defer hook(li.Release)
	}
	w.block(func() {
		if p, ok := w.basePlace(v.Subject); ok && p.base != baseOwned {
			w.hold(p, v.Subject.GetSpan(), "this `lock`")
		}
		w.expr(v.When)
		w.expr(v.Timeout)
		if li != nil {
			hook(li.Wait)
		}
		w.expr(v.Body)
	})
}

// litKey names a closure in one instance of the function around it.
type litKey struct {
	bm  *BodyMaps
	lit *ast.FuncLit
}

func (w *fieldWalker) closure(v *ast.FuncLit) *fieldFacts {
	if f := w.a.litFacts[litKey{w.bm, v}]; f != nil {
		return f
	}
	li := w.info(v).Lambda
	if li == nil {
		return nil
	}
	f := w.lambda(li)
	// What it makes from a parameter of the function around it may still be there after it has run.
	for _, l := range f.lends {
		if l.param != nil && f.paramIndex(l.param) < 0 {
			w.facts.lends = append(w.facts.lends, &fieldLend{fieldHold: l.fieldHold, param: l.param, seq: *w.seq, end: w.end, loops: w.loops})
		}
	}
	// It reads its captures whenever it runs.
	for _, u := range f.uses {
		if u.seq == 1<<60 {
			w.facts.uses = append(w.facts.uses, u)
		}
	}
	return f
}

// lambda walks the closure li.
func (w *fieldWalker) lambda(li *LambdaInfo) *fieldFacts {
	f := &fieldFacts{name: "this closure", lit: li, syms: li.ParamSyms, sig: li.Sig.Params}
	f.init()
	if w.a.litFacts == nil {
		w.a.litFacts = map[litKey]*fieldFacts{}
	}
	w.a.litFacts[litKey{w.bm, li.Lit}] = f
	w.a.facts.all = append(w.a.facts.all, f)
	w.a.facts.values = append(w.a.facts.values, fnValue{facts: f})
	inner := *w
	if li.BodyMaps != nil {
		inner.bm = li.BodyMaps
	}
	f.bm = inner.bm
	// The closure runs later, when what is held here may be free again. What its caller holds while
	// it runs is checked at the call.
	seq, end := 0, endless
	inner.facts, inner.holds, inner.loops, inner.seq, inner.end = f, nil, nil, &seq, &end
	inner.made, inner.starts, inner.given = nil, map[int]int{}, nil
	prev := w.a.curBM
	w.a.curBM = inner.bm
	inner.body(f, li.Lit.Body)
	w.a.curBM = prev
	return f
}

// sources returns what the result of call is borrowed from.
func (w *fieldWalker) sources(call *ast.CallExpr) []callSource {
	return w.a.callSources(call, w.info(call), func() types.Type { return w.info(w.a.resolvedCallee(call)).OwnType() })
}

// resultPlace returns the place that the result of call, a value of type t, is borrowed from. If there
// can be several, the others are in p.others.
func (w *fieldWalker) resultPlace(call *ast.CallExpr, t types.Type) (p fieldPlace, ok bool) {
	for _, s := range w.sources(call) {
		q, okQ := w.basePlace(s.arg)
		if okQ {
			q = q.step("*", t)
		}
		p, ok = eitherPlace(p, ok, q, okQ)
		for _, q := range w.a.placesBehind(w.info(s.arg).Type, t) {
			p, ok = eitherPlace(p, ok, q, true)
		}
	}
	return p, ok
}

// eitherPlace returns the place of a value that is in p or in q, of which either may not be a place.
func eitherPlace(p fieldPlace, okP bool, q fieldPlace, okQ bool) (fieldPlace, bool) {
	switch {
	case !okQ:
		return p, okP
	case !okP:
		return q, true
	case p.base == baseOwned:
		p, q = q, p
	}
	if q.base != baseOwned {
		p.others = append(p.others[:len(p.others):len(p.others)], q)
	}
	p.others = append(p.others[:len(p.others):len(p.others)], q.others...)
	return p, true
}

// arg describes an argument e for a parameter p.
func (w *fieldWalker) arg(e ast.Expr, p types.FuncParam) fieldArg {
	arg := fieldArg{span: e.GetSpan(), mut: p.Mode == types.ModeMut}
	inner := w.a.stripArg(e)
	t := w.info(inner).Type
	if ft, ok := types.Rep(p.Type).(*types.Func); ok {
		arg.closures, arg.closureParam = w.closureOf(inner, ft)
	}
	if p.Mode == types.ModeOwn {
		return arg
	}
	var ok bool
	// A reference passed as a reference is copied; passed as what it points at, it borrows that.
	if _, isRef := w.a.pointee(t); isRef {
		if _, wantsRef := w.a.pointee(p.Type); wantsRef && p.Mode == types.ModeRead {
			return arg
		}
	}
	if _, wantsRef := w.a.pointee(p.Type); wantsRef {
		arg.place, ok = w.place(inner)
	} else {
		arg.place, ok = w.basePlaceFor(inner, p.Type)
	}
	arg.held = ok && arg.place.base != baseOwned && (p.Mode == types.ModeMut || !isPlain(p.Type) || typeIsTypeParam(p.Type))
	return arg
}

// basePlaceFor is basePlace, but keeps an optional whole when the parameter takes an optional.
func (w *fieldWalker) basePlaceFor(e ast.Expr, want types.Type) (fieldPlace, bool) {
	if _, wantsOpt := want.(*types.Optional); wantsOpt {
		return w.place(e)
	}
	return w.basePlace(e)
}

// closureOf returns the closures and functions that e, a function value of type sig, may be. If only the
// caller knows, it returns the parameter that e is instead.
func (w *fieldWalker) closureOf(e ast.Expr, sig *types.Func) (func() []*fieldFacts, *Symbol) {
	if fs := w.knownClosure(e); fs != nil {
		return fs, nil
	}
	if id, ok := e.(*ast.IdentExpr); ok {
		sym := w.info(id).Sym
		if i := w.facts.paramIndex(sym); sym != nil && i >= 0 && (w.facts.sig[i].Mode == types.ModeRead || !w.a.isReassigned(sym)) {
			return nil, sym
		}
	}
	return func() []*fieldFacts { return w.a.closuresLike(sig) }, nil
}

// knownClosure returns what e does if it is a certain closure or function, and otherwise nil.
func (w *fieldWalker) knownClosure(e ast.Expr) func() []*fieldFacts {
	switch v := e.(type) {
	case *ast.FuncLit:
		if f := w.closure(v); f != nil {
			return func() []*fieldFacts { return []*fieldFacts{w.a.use(f)} }
		}
	case *ast.IdentExpr, *ast.MemberExpr:
		if sym := w.info(v).Sym; sym != nil {
			if sym.FuncInst != nil {
				return w.a.factsOf(sym.FuncInst)
			}
			return w.lits[sym]
		}
	}
	return nil
}

// isReassigned reports whether the local variable sym may get another value than the one that it is
// declared with.
func (a *Analyzer) isReassigned(sym *Symbol) bool {
	if a.reassigned == nil {
		a.reassigned = map[*Symbol]bool{}
		note := func(bm *BodyMaps) {
			for _, u := range bm.Changes {
				if !u.moves() {
					a.reassigned[u.sym] = true
				}
			}
		}
		for _, fi := range a.bodies() {
			note(fi.BodyMaps)
		}
		for _, li := range a.Prog.Lambdas {
			if li.BodyMaps != nil {
				note(li.BodyMaps)
			}
		}
	}
	return a.reassigned[sym]
}

func (w *fieldWalker) call(v *ast.CallExpr) {
	inf := w.info(v)
	callee := w.a.resolvedCallee(v)
	c := &fieldCall{expr: v, name: "this call"}
	if !inf.Loan && !inf.PlaceCall && w.a.runsDrop(inf.Type) {
		c.drops = inf.Type
	}
	var params []types.FuncParam
	known := true
	switch inf.CallKind {
	case CallDirectFunc:
		if inf.TargetFunc != nil {
			c.name, c.targets, params = inf.TargetFunc.Name, w.a.factsOf(inf.TargetFunc), inf.TargetFunc.Sig.Params
		}
	case CallInterfaceMethod:
		if m := inf.InterfaceMeth; m != nil {
			c.name = m.Name
			params = append([]types.FuncParam{{Mode: m.RecvMode, Type: types.TypeInvalid}}, m.Params...)
			t := w.info(inf.MethodRecv).Type
			if o, ok := t.(*types.Optional); ok {
				t = o.Elem
			}
			if el, ok := w.a.pointee(t); ok {
				t = el
			}
			if ifc, ok := t.(*types.Interface); ok {
				params[0].Type = ifc
				a, name := w.a, m.Name
				c.targets = func() (out []*fieldFacts) {
					for _, vt := range a.behind(ifc) {
						for _, fi := range vt.Methods {
							if fi != nil && fi.IsMethod && baseName(fi.Name) == name {
								out = append(out, a.factsOf(fi)()...)
							}
						}
					}
					return out
				}
			}
		}
	case CallClosureValue:
		w.expr(callee)
		sig, _ := types.Rep(w.info(callee).Type).(*types.Func)
		if sig == nil {
			break
		}
		params = sig.Params
		c.targets, c.closureParam = w.closureOf(w.a.stripArg(callee), sig)
	default:
		known = false
	}

	// The arguments are evaluated in order; what an earlier one borrows stays borrowed.
	n, nLends := len(w.holds), len(w.facts.lends)
	each := func(e ast.Expr, p types.FuncParam) {
		if _, isLit := w.a.stripArg(e).(*ast.FuncLit); isLit {
			w.closure(w.a.stripArg(e).(*ast.FuncLit))
			if !known || p.Mode != types.ModeOwn {
				w.makes(w.info(w.a.stripArg(e)).Type, e.GetSpan())
			}
		} else if p.Mode == types.ModeMut && w.a.takenRef(e) == nil {
			w.placeParts(w.a.stripArg(e))
		} else if known && p.Mode == types.ModeOwn {
			w.give(e)
		} else {
			w.expr(e)
		}
		arg := w.arg(e, p)
		c.args = append(c.args, arg)
		if !arg.held {
			return
		}
		held := arg.place
		if arg.mut {
			w.read(held, arg.span)
			var part bool
			if held, part = held.upToUnstable(); !part {
				return
			}
		}
		w.hold(held, arg.span, "this call")
	}
	off := 0
	if recv := inf.MethodRecv; recv != nil {
		p := types.FuncParam{Mode: inf.MethodRecvMode, Type: w.info(recv).Type}
		if known && len(params) > 0 {
			p, off = params[0], 1
		}
		each(recv, p)
	} else if mem, ok := callee.(*ast.MemberExpr); ok && !known && w.info(mem.Base).Type != types.TypeInvalid && w.info(mem).Sym == nil {
		each(mem.Base, types.FuncParam{Mode: inf.MethodRecvMode, Type: w.info(mem.Base).Type})
	}
	for i, e := range v.Args {
		p := types.FuncParam{Type: w.info(w.a.stripArg(e)).Type}
		if u, ok := e.(*ast.UnaryExpr); ok && u.Op == token.Amp && w.a.takenRef(u) == nil {
			p.Mode = types.ModeMut
		} else if ok && u.Op == token.KwOwn || inf.CallKind == CallEnumVariant {
			p.Mode = types.ModeOwn
		}
		if known && i+off < len(params) {
			p = params[i+off]
		}
		each(e, p)
	}
	w.holds = w.holds[:n]
	w.event(fieldEvent{span: v.Span, call: c})
	if c.drops != nil {
		w.made = append(w.made, madeValue{typ: c.drops, span: v.Span})
	}
	w.endAt(v, nLends)
	if inf.SiblingCall != nil {
		w.lend(inf.SiblingCall)
	}
	w.lend(v)
}

// ----------------------------------------------------------------------------
// What functions change
// ----------------------------------------------------------------------------

// effect is a change an event makes, in terms of the function the event is in.
type effect struct {
	place fieldPlace
	cause *changeCause
	arg   int  // the argument it is made through, or -1
	lit   bool // made by a closure given to the called function
}

func isWhole(p fieldPlace) bool { return len(p.steps) == 0 }

// effects returns the changes ev makes.
func (a *Analyzer) effects(f *fieldFacts, ev *fieldEvent) []effect {
	var out []effect
	add := func(e effect) {
		if e.place.base == baseOwned {
			return
		}
		out = append(out, e)
	}
	if ev.change != nil {
		add(effect{place: *ev.change, cause: &changeCause{place: *ev.change, span: ev.span}, arg: -1})
	}
	c := ev.call
	if c == nil {
		return a.addDrops(out, ev.span)
	}
	whole := func() {
		for i, arg := range c.args {
			if arg.mut {
				for _, p := range arg.place.all() {
					add(effect{place: p, cause: &changeCause{place: p, span: ev.span}, arg: i})
				}
			}
		}
	}
	var targets []*fieldFacts
	if c.targets != nil {
		targets = c.targets()
	}
	if len(targets) == 0 {
		whole()
	}
	out = a.dropEffects(out, c.drops, ev.span)
	for _, t := range targets {
		for _, k := range sortedKeys(t.changes) {
			ch := t.changes[k]
			add(effect{place: ch.place, cause: &changeCause{place: ch.place, span: ch.span, next: ch}, arg: -1})
		}
		for _, k := range sortedKeys(t.params) {
			ch := t.params[k]
			if i := t.paramIndex(ch.place.param); i >= 0 && i < len(c.args) {
				for _, p := range c.args[i].place.all() {
					add(effect{place: p.after(ch.place), cause: &changeCause{place: ch.place, span: ch.span, next: ch}, arg: i})
				}
			}
		}
	}
	for _, arg := range c.args {
		for _, t := range arg.mayCall() {
			for _, k := range sortedKeys(t.changes) {
				ch := t.changes[k]
				add(effect{place: ch.place, cause: &changeCause{place: ch.place, span: ch.span, next: ch}, arg: -1, lit: true})
			}
		}
	}
	return a.addDrops(out, ev.span)
}

// reads returns the places ev reads through references, or in what a closure captured.
func (a *Analyzer) reads(f *fieldFacts, ev *fieldEvent) []effect {
	if !a.fieldsTaken {
		return nil
	}
	if ev.read != nil {
		return []effect{{place: *ev.read, cause: &changeCause{place: *ev.read, span: ev.span}, arg: -1}}
	}
	c := ev.call
	if c == nil {
		return nil
	}
	var out []effect
	add := func(fs ...*fieldFacts) {
		for _, t := range fs {
			for _, k := range sortedKeys(t.seen) {
				r := t.seen[k]
				if f.paramIndex(r.place.param) < 0 || r.place.base == baseRef {
					out = append(out, effect{place: r.place, cause: &changeCause{place: r.place, span: r.span, next: r}, arg: -1})
				}
			}
		}
	}
	if c.targets != nil {
		add(c.targets()...)
	}
	for _, arg := range c.args {
		add(arg.mayCall()...)
	}
	if !isPlain(c.drops) {
		add(a.droppers(c.drops)...)
	}
	return out
}

// heldAt returns what is held when ev happens.
func (f *fieldFacts) heldAt(ev *fieldEvent) []*fieldHold {
	hs := ev.holds
	for _, l := range f.lends {
		if l.covers(ev) && (!ev.ending || ev.leaves && l.param != nil) {
			hs = append(hs[:len(hs):len(hs)], l.fieldHold)
		}
	}
	return hs
}

// addDrops adds what destroying the changed values changes: `n.guards.clear()` runs their `drop`s.
func (a *Analyzer) addDrops(es []effect, span diag.Span) []effect {
	for _, e := range es {
		es = a.dropEffects(es, e.place.typ(), span)
	}
	return es
}

// dropEffects adds what destroying a t changes through references.
func (a *Analyzer) dropEffects(es []effect, t types.Type, span diag.Span) []effect {
	if isPlain(t) {
		return es
	}
	for _, f := range a.droppers(t) {
		for _, k := range sortedKeys(f.changes) {
			ch := f.changes[k]
			es = append(es, effect{place: ch.place, cause: &changeCause{place: ch.place, span: ch.span, next: ch}, arg: -1})
		}
	}
	return es
}

// summarize updates what f changes, reads and demands from what the functions it calls do. It
// reports whether anything is new.
func (a *Analyzer) summarize(f *fieldFacts) bool {
	n := f.size()
	if f.unsafe {
		for i, s := range f.syms {
			if s != nil && i < len(f.sig) && f.sig[i].Mode == types.ModeMut {
				p := newPlace(baseParam, s.Type)
				p.param = s
				f.params[p.key()] = &changeCause{place: p, span: s.Span}
			}
		}
	}
	for i := range f.events {
		ev := &f.events[i]
		for _, e := range a.effects(f, ev) {
			set := f.changes
			if e.place.base == baseParam && f.paramIndex(e.place.param) >= 0 {
				set = f.params
			}
			if k := e.place.key(); set[k] == nil {
				e.cause.place = e.place
				e.cause.span = ev.span
				e.cause.place.from = nil
				set[k] = e.cause
			}
		}
		for _, e := range a.reads(f, ev) {
			if k := e.place.key(); f.seen[k] == nil && (e.place.base == baseRef || f.paramIndex(e.place.param) < 0) {
				e.cause.span, e.cause.place.from = ev.span, nil
				f.seen[k] = e.cause
			}
		}
		a.summarizeClosureCalls(f, ev)
	}
	a.conflicts(f, func(conflict) {})
	return f.size() != n
}

// size says how much the summary of f holds. That only grows.
func (f *fieldFacts) size() int {
	n := len(f.changes) + len(f.params) + len(f.demands) + len(f.seen)
	for _, r := range f.reads {
		n += len(r)
	}
	for _, g := range f.gives {
		n += len(g)
	}
	return n
}

// summarizeClosureCalls notes what f reads while ev runs one of f's own closure parameters.
func (a *Analyzer) summarizeClosureCalls(f *fieldFacts, ev *fieldEvent) {
	c := ev.call
	if c == nil {
		return
	}
	note := func(sym *Symbol, more []fieldHold) {
		if f.paramIndex(sym) < 0 {
			return
		}
		set := f.reads[sym]
		if set == nil {
			set = map[string]fieldHold{}
			f.reads[sym] = set
		}
		put := func(h fieldHold) {
			if h.place.base != baseOwned {
				if _, ok := set[h.place.key()]; !ok {
					h.place.from = nil
					set[h.place.key()] = h
				}
			}
		}
		for _, h := range f.heldAt(ev) {
			put(*h)
		}
		for _, h := range more {
			put(h)
		}
		for _, u := range f.uses {
			if u.after(ev) {
				put(fieldHold{place: u.place, span: u.span, what: f.name})
			}
		}
		if f.unsafe {
			for i, s := range f.syms {
				if s != nil && s != sym && i < len(f.sig) && f.sig[i].Mode != types.ModeOwn && !isPlain(s.Type) {
					p := newPlace(baseParam, s.Type)
					p.param = s
					put(fieldHold{place: p, span: s.Span, what: f.name})
				}
			}
		}
	}
	give := func(sym *Symbol, gs []givenArg) {
		if f.paramIndex(sym) < 0 {
			return
		}
		if f.gives[sym] == nil {
			f.gives[sym] = map[string]givenArg{}
		}
		for _, g := range gs {
			g.place.from = nil
			f.gives[sym][fmt.Sprintf("%d %s", g.arg, g.place.key())] = g
		}
	}
	if c.closureParam != nil {
		note(c.closureParam, nil)
		give(c.closureParam, c.given())
	}
	for i, arg := range c.args {
		if arg.closureParam != nil {
			note(arg.closureParam, a.readsDuring(c, i))
			give(arg.closureParam, a.givenBy(c, i))
		}
	}
}

// given returns the arguments of c that are in a place which something else may refer to.
func (c *fieldCall) given() []givenArg {
	var out []givenArg
	for i, arg := range c.args {
		if arg.held {
			for _, p := range arg.place.all() {
				if p.base != baseOwned {
					out = append(out, givenArg{i, p})
				}
			}
		}
	}
	return out
}

// givenBy returns what the functions called by c call argument i with, in terms of the caller.
func (a *Analyzer) givenBy(c *fieldCall, i int) []givenArg {
	if c.targets == nil {
		return nil
	}
	var out []givenArg
	for _, t := range c.targets() {
		if i >= len(t.syms) {
			continue
		}
		gives := t.gives[t.syms[i]]
		for _, k := range sortedKeys(gives) {
			g := gives[k]
			j := -1
			if g.place.base == baseParam {
				j = t.paramIndex(g.place.param)
			}
			if j < 0 {
				out = append(out, g)
			} else if j < len(c.args) {
				for _, p := range c.args[j].place.all() {
					if p.base != baseOwned {
						out = append(out, givenArg{g.arg, p.after(g.place)})
					}
				}
			}
		}
	}
	return out
}

// readsDuring returns what the functions called by c read while they call argument i, in terms of
// the caller.
func (a *Analyzer) readsDuring(c *fieldCall, i int) []fieldHold {
	var out []fieldHold
	if c.targets == nil {
		// Unknown code: it may read all it was given.
		for j, arg := range c.args {
			if j != i && arg.held {
				out = append(out, fieldHold{place: arg.place, span: arg.span, what: c.name})
			}
		}
		return out
	}
	for _, t := range c.targets() {
		if i >= len(t.syms) {
			continue
		}
		reads := t.reads[t.syms[i]]
		for _, k := range sortedKeys(reads) {
			h := reads[k]
			if h.place.base == baseParam {
				j := t.paramIndex(h.place.param)
				if j >= 0 {
					if j < len(c.args) {
						for _, p := range c.args[j].place.all() {
							at := h
							at.place = p.after(h.place)
							out = append(out, at)
						}
					}
					continue
				}
			}
			out = append(out, h)
		}
	}
	return out
}

// after reports whether u can run after ev.
func (u *paramUse) after(ev *fieldEvent) bool {
	if u.seq > ev.seq {
		return true
	}
	return shareLoop(u.loops, ev.loops)
}

// ----------------------------------------------------------------------------
// Comparing changes with what is read
// ----------------------------------------------------------------------------

// conflict is a change of something that is being read.
type conflict struct {
	span   diag.Span // where it goes wrong
	held   fieldPlace
	reader string // what reads or borrows held
	lent   bool   // it borrows it
	at     diag.Span
	change fieldPlace
	cause  *changeCause
	stale  bool // the reader is a read-only parameter that is used later
	both   bool // held and change are two `&` arguments of one call
	taken  bool // change is only a read, of something that the reader may change
	drop   bool // the `drop` of the value at span makes the change
	// For messages: the call that lent held, and the one that makes the change through a reference that
	// the called function has, if it isn't made here.
	lender, inside *ast.CallExpr
}

// clash compares two places that must not overlap. If only f's caller can tell, it adds a demand.
func (a *Analyzer) clash(f *fieldFacts, p, q fieldPlace, span diag.Span) bool {
	switch {
	case p.base == baseOwned || q.base == baseOwned || len(p.typs) == 0 || len(q.typs) == 0:
		return false
	case p.base == baseRef && q.base == baseRef:
		return a.placesOverlap(p, q)
	case p.base == baseParam && q.base == baseParam:
		// The caller gave them different places, unless one is a parameter of a function around f, a closure.
		own := f.paramIndex(p.param) >= 0
		if p.param == q.param || own && f.paramIndex(q.param) >= 0 || !a.placesOverlap(p, q) {
			return false
		}
		if !own {
			p, q = q, p
		}
		f.demand(p, q, span)
		return false
	}
	if p.sameRoot(q) {
		return true
	}
	if !a.placesOverlap(p, q) {
		return false
	}
	if q.base == baseParam {
		p, q = q, p
	}
	f.demand(p, q, span)
	return false
}

func (f *fieldFacts) demand(p, q fieldPlace, span diag.Span) {
	p.from, q.from = nil, nil
	if k := p.key() + " " + q.key(); f.demands[k].param.typs == nil {
		f.demands[k] = demand{param: p, other: q, span: span}
	}
}

func (a *Analyzer) conflicts(f *fieldFacts, found func(conflict)) {
	for i := range f.events {
		ev := &f.events[i]
		effects, holds := a.effects(f, ev), f.heldAt(ev)
		if slices.ContainsFunc(holds, func(h *fieldHold) bool { return h.takes }) {
			for _, e := range a.reads(f, ev) {
				for _, h := range holds {
					if h.takes && !reachedThrough(e.place, h) && a.clash(f, h.place, e.place, ev.span) {
						found(conflict{span: ev.span, held: h.place, reader: h.what, at: h.span, change: e.place, cause: e.cause, taken: true})
					}
				}
			}
		}
		for _, e := range effects {
			for _, h := range holds {
				if !reachedThrough(e.place, h) && !a.spares(e.place, h.place) && a.clash(f, h.place, e.place, ev.span) {
					c := conflict{span: ev.span, held: h.place, reader: h.what, lent: h.lent, at: h.span, change: e.place, cause: e.cause, drop: ev.onlyDrops(), lender: h.lender}
					if e.arg < 0 && e.cause.next != nil && ev.call != nil {
						c.inside = ev.call.expr
					}
					found(c)
				}
			}
			if f.lit != nil && e.place.base == baseParam && !isPlain(e.place.typ()) {
				// What only the caller can compare with a parameter of the function around f.
				for j := range f.uses {
					if u := &f.uses[j]; u.after(ev) && u.place.param != e.place.param {
						a.clash(f, u.place, e.place, ev.span)
					}
				}
			}
			if e.place.base == baseRef && !isPlain(e.place.typ()) {
				for j := range f.uses {
					u := &f.uses[j]
					if u.after(ev) && u.place.sameRoot(e.place) {
						found(conflict{span: ev.span, held: u.place, reader: u.place.param.Name, at: u.span, change: e.place, cause: e.cause, stale: true, drop: ev.onlyDrops()})
						break
					}
				}
			}
		}
		if ev.call != nil {
			a.callConflicts(f, ev, effects, found)
		}
	}
}

func reachedThrough(p fieldPlace, h *fieldHold) bool {
	return slices.ContainsFunc(p.from, func(x *fieldHold) bool { return x == h || slices.Contains(x.also, h) })
}

// callConflicts compares the arguments of a call with each other and with what the call changes.
func (a *Analyzer) callConflicts(f *fieldFacts, ev *fieldEvent, effects []effect, found func(conflict)) {
	c := ev.call
	for i, arg := range c.args {
		if !arg.held {
			continue
		}
		for _, e := range effects {
			// Two `&` arguments are compared below. A whole value is checked in the called function,
			// which knows what it reads of it.
			if e.arg == i || e.arg >= 0 && arg.mut && c.args[e.arg].mut || e.arg < 0 && isWhole(arg.place) && sameType(arg.place.root(), e.place.root()) {
				continue
			}
			for _, p := range arg.place.all() {
				if a.clash(f, p, e.place, ev.span) {
					found(conflict{span: arg.span, held: p, reader: "this argument", at: ev.span, change: e.place, cause: e.cause})
				}
			}
		}
		for j := i + 1; j < len(c.args); j++ {
			other := c.args[j]
			if !other.held || !arg.mut || !other.mut {
				continue
			}
			for _, p := range arg.place.all() {
				for _, q := range other.place.all() {
					if a.clash(f, p, q, ev.span) {
						found(conflict{span: other.span, held: q, reader: "this argument", at: arg.span, change: p, both: true})
					}
				}
			}
		}
	}
	for i, arg := range c.args {
		closures := arg.mayCall()
		if len(closures) == 0 {
			continue
		}
		for _, h := range a.readsDuring(c, i) {
			for _, t := range closures {
				for _, k := range sortedKeys(t.changes) {
					ch := t.changes[k]
					if a.clash(f, h.place, ch.place, ev.span) {
						found(conflict{span: arg.span, held: h.place, reader: c.name, at: h.span, change: ch.place, cause: ch})
					}
				}
			}
		}
	}
	demands := func(t *fieldFacts, given []givenArg) {
		for _, k := range sortedKeys(t.demands) {
			d := t.demands[k]
			var ps []fieldPlace
			if i := t.paramIndex(d.param.param); i < 0 {
				ps = append(ps, d.param)
			} else {
				for _, g := range given {
					if g.arg == i {
						ps = append(ps, g.place.after(d.param))
					}
				}
			}
			for _, p := range ps {
				if a.clash(f, p, d.other, ev.span) {
					found(conflict{span: ev.span, held: p, reader: t.name, at: d.span, change: d.other})
				}
			}
		}
	}
	for i, arg := range c.args {
		if closures := arg.mayCall(); len(closures) > 0 {
			given := a.givenBy(c, i)
			for _, t := range closures {
				demands(t, given)
			}
		}
	}
	if c.targets != nil {
		given := c.given()
		for _, t := range c.targets() {
			demands(t, given)
		}
	}
}

func (a *Analyzer) checkFacts(f *fieldFacts) {
	// One mistake can clash in several ways, as with the length and the elements of a list. The one with
	// the shortest name says the most.
	type key struct{ span, at diag.Span }
	found := map[key]conflict{}
	var order []key
	a.conflicts(f, func(c conflict) {
		k := key{c.span, c.at}
		old, ok := found[k]
		if !ok {
			order = append(order, k)
		}
		if !ok || len(c.change.steps) < len(old.change.steps) {
			found[k] = c
		}
	})
	for _, k := range order {
		a.reportConflict(f, found[k])
	}
}

func (a *Analyzer) reportConflict(f *fieldFacts, c conflict) {
	d := diag.Diagnostic{Severity: diag.Error, Span: c.span, Full: c.span}
	what, change, held := "this", a.placeName(c.change), a.placeName(c.held)
	var taken diag.Span
	if c.cause != nil && c.cause.next != nil {
		what = "this call"
	}
	if c.drop {
		what = "destroying this value"
	}
	switch {
	case c.taken:
		d.Message = fmt.Sprintf("%s reads `%s` while %s has `%s` to itself, which may be the same value", what, change, c.reader, held)
		d.Hint = fmt.Sprintf("read it through %s, or after its block ends", c.reader)
	case c.stale:
		d.Message = fmt.Sprintf("%s changes `%s`, but %q may be the same value and is used afterwards", what, change, c.reader)
		d.Hint = fmt.Sprintf("copy what you need from %q first", c.reader)
	case c.both:
		d.Message = fmt.Sprintf("this argument may be the same `%s` as another one that the call can change", held)
		d.Hint = "change them in two calls, or work on a copy"
	case c.reader == "this argument":
		d.Message = fmt.Sprintf("the call changes `%s` while it reads this argument, `%s`, which may be the same value", change, held)
		d.Hint = "pass a copy"
		if isWhole(c.held) {
			d.Hint = fmt.Sprintf("pass a copy, or let the parameter take a reference to `%s`", held)
		}
	default:
		verb := "reads"
		d.Hint = "make the change afterwards, or read from a copy"
		if c.lent {
			verb = "borrows"
			d.Hint = "make the change after the block ends, or borrow in an inner `{ ... }` block"
			if !c.drop {
				if hint, at := a.lentHint(f, c); hint != "" {
					d.Hint, taken = hint, at
				}
			}
		}
		d.Message = fmt.Sprintf("%s changes `%s` while %s %s `%s`, which may be the same value", what, change, c.reader, verb, held)
		if c.reader == "this loop" {
			d.Hint = "loop by index, `for(i in 0..xs.len())`, or over a copy, `for(x in xs.copy())`"
		}
		if c.drop {
			d.Hint = fmt.Sprintf("let the value end before or after that, or use a copy of `%s`", held)
		}
	}
	note := func(span diag.Span, msg string) {
		if span != c.span && span.Start.File != "" {
			d.Related = append(d.Related, diag.RelatedInfo{Span: span, Message: msg})
		}
	}
	if c.both {
		note(c.at, "the other argument")
	} else if c.reader != "this argument" {
		if c.taken || c.lent {
			note(c.at, "borrowed here")
		} else {
			note(c.at, "read here")
		}
	}
	note(taken, "it returns a reference to this place")
	if c.cause != nil {
		// How a call gets to the change, up to where it enters the standard library.
		var spans []diag.Span
		for ch := c.cause; ch != nil && !a.inStd(ch.span.Start.File); ch = ch.next {
			if n := len(spans); n == 0 || spans[n-1] != ch.span {
				spans = append(spans, ch.span)
			}
		}
		done := "changed here"
		if c.taken {
			done = "read here"
		}
		for i, span := range spans {
			if i < len(spans)-1 {
				note(span, "through this call")
			} else {
				note(span, done)
			}
		}
	}
	a.Rep.Report(d)
}

func sortedKeys[V any](m map[string]V) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}
