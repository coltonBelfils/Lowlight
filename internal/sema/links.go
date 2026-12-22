package sema

import (
	"fmt"
	"sort"

	"lowlight/internal/ast"
	"lowlight/internal/diag"
	"lowlight/internal/token"
	"lowlight/internal/types"
)

// Links between values that references lead to (§7.6).
//
// The borrow checker gives a value one tether: the innermost variable it depends on. That says where
// the value may go, but not what may be stored behind it. A node in an inner arena can link to a node
// in an outer one, and a store through that link puts something in the outer arena:
//
//	let n = inner.alloc(Node[next?: q])       // q is in `outer`
//	if(&n.next? as x): x.next? = n            // q.next? would outlive n
//
// This pass follows the links. A link stands for the values of one type in one home: the variable that
// owns them, or a place that only the caller knows. linkState.values says which links the values of
// each link can hold, and vars does so for variables, without regard to the order of statements. Each
// store behind a reference is then checked for every home it can end up in.
//
// A function is summarized in terms of its arguments: what it returns, what it stores behind what, and
// how it calls the closures it gets. Functions can be recursive, so everything is repeated until nothing
// is new. What a function with `unsafe` in it does isn't known; its signature and the fields it changes
// (field_rule.go) say what it may do.

type linkHomeKind uint8

const (
	homeVar    linkHomeKind = iota // owned by the local variable sym
	homeArg                        // where the argument idx itself is
	homeBehind                     // where the values are that the argument idx refers to
	homeDeep                       // where the values are that those lead to
)

type linkHome struct {
	kind linkHomeKind
	sym  *Symbol
	idx  int
}

type linkKind uint8

const (
	linkValue  linkKind = iota // values of type typ in home
	linkCode                   // the closure or function code
	linkResult                 // what a closure returns that the argument home.idx is or leads to
)

type link struct {
	kind linkKind
	home linkHome
	typ  string // typeKey; "" if only the running program knows, linkFn for a function value
	code *linkBody
}

// linkFn is the typ of a function value (`fn`), which refers to nothing but can be called.
const linkFn = "fn"

type links map[link]bool

// linkPlace is where something is stored: in variables, or in the values of some links.
type linkPlace struct {
	vars map[*Symbol]bool
	in   links
}

type linkScope struct {
	outer *linkScope
	body  *linkBody // the innermost closure around it, if any
}

type linkDecl struct {
	scope *linkScope
	order int
}

// linkBody is a function or a closure.
type linkBody struct {
	name  string
	fi    *FuncInstance
	lit   *LambdaInfo
	syms  []*Symbol
	sig   []types.FuncParam
	body  ast.Expr
	bm    *BodyMaps
	state *linkState
	out   links // what it returns
}

type linkCall struct {
	args []linkArg
	ret  types.Type
	span diag.Span
}

type linkArg struct {
	vals links
	at   linkPlace
	par  types.FuncParam
}

// linkState is what is known about one function, with the closures in it.
type linkState struct {
	fn     *linkBody
	unsafe bool // callers go by the signature
	vars   map[*Symbol]links
	alias  map[*Symbol]linkPlace // what a borrowing variable stands for
	values map[link]links
	inside map[link]linkPlace // for values that are part of a variable: the place that holds them
	yields map[int]links      // by target
	decls  map[*Symbol]linkDecl
	lits   map[litKey]*linkBody
	params map[*Symbol]int
	stores map[[2]link]diag.Span // [into, value], both from arguments
	calls  map[link]*linkCall    // of closures from arguments
	inited bool
}

type linker struct {
	a       *Analyzer
	fns     map[*FuncInstance]*linkState
	order   []*linkState
	grew    bool
	direct  map[string]*pointees
	typs    map[string]types.Type
	follows map[*FuncInstance]bool
	report  bool
	errs    []diag.Diagnostic
	seen    map[string]bool
}

type linkWalk struct {
	*linker
	st     *linkState
	body   *linkBody
	bm     *BodyMaps
	scope  *linkScope
	unsafe int
}

// checkLinks checks every function that makes references.
func (a *Analyzer) checkLinks() {
	l := &linker{a: a, fns: map[*FuncInstance]*linkState{}, direct: map[string]*pointees{},
		typs: map[string]types.Type{}, follows: map[*FuncInstance]bool{}, seen: map[string]bool{}}
	var roots []*linkState
	for _, fi := range a.Prog.Funcs {
		if fi.Body != nil && fi.BodyMaps != nil && fi.Checked && l.makesReferences(fi) {
			roots = append(roots, l.stateOf(fi))
		}
	}
	if len(roots) == 0 {
		return
	}
	for l.grew = true; l.grew; {
		l.grew = false
		for i := 0; i < len(l.order); i++ {
			l.walk(l.order[i])
		}
	}
	l.report = true
	for _, st := range roots {
		l.walk(st)
		l.checkDrops(st)
	}
	sort.Slice(l.errs, func(i, j int) bool {
		p, q := l.errs[i].Span.Start, l.errs[j].Span.Start
		return p.File < q.File || p.File == q.File && p.Offset < q.Offset
	})
	for _, d := range l.errs {
		a.Rep.Report(d)
	}
}

// makesReferences reports whether fi calls something that gives it a reference.
func (l *linker) makesReferences(fi *FuncInstance) bool {
	var in func(bm *BodyMaps) bool
	in = func(bm *BodyMaps) bool {
		for e, inf := range bm.ExprInfos {
			switch v := e.(type) {
			case *ast.CallExpr:
				if l.resultIsScoped(bm, v, inf) && len(l.pointees(inf.OwnType()).keys()) > 0 {
					return true
				}
			case *ast.FuncLit:
				if inf.Lambda != nil && inf.Lambda.BodyMaps != nil && inf.Lambda.BodyMaps != bm && in(inf.Lambda.BodyMaps) {
					return true
				}
			}
		}
		return false
	}
	return in(fi.BodyMaps)
}

func (l *linker) resultIsScoped(bm *BodyMaps, v *ast.CallExpr, inf *ExprInfo) bool {
	switch {
	case inf.CallKind == CallInterfaceMethod:
		return inf.InterfaceMeth != nil && inf.InterfaceMeth.ScopedRet
	case inf.CallKind == CallClosureValue:
		sig, _ := types.Rep(typeIn(bm, l.a.resolvedCallee(v))).(*types.Func)
		return sig != nil && sig.ScopedRet
	}
	return inf.TargetFunc != nil && inf.TargetFunc.Sig.ScopedRet
}

func (l *linker) stateOf(fi *FuncInstance) *linkState {
	if st := l.fns[fi]; st != nil {
		return st
	}
	st := &linkState{vars: map[*Symbol]links{}, alias: map[*Symbol]linkPlace{}, values: map[link]links{},
		inside: map[link]linkPlace{}, yields: map[int]links{}, decls: map[*Symbol]linkDecl{}, lits: map[litKey]*linkBody{},
		params: map[*Symbol]int{}, stores: map[[2]link]diag.Span{}, calls: map[link]*linkCall{}}
	st.fn = &linkBody{name: fi.Name, fi: fi, syms: fi.ParamSyms, sig: fi.Sig.Params, body: fi.Body, bm: fi.BodyMaps, state: st, out: links{}}
	if f := l.a.fieldFacts[fi]; f == nil || f.unsafe {
		st.unsafe = true
	}
	l.fns[fi] = st
	l.order = append(l.order, st)
	l.grew = true
	return st
}

func (l *linker) walk(st *linkState) {
	prev := l.a.curBM
	l.a.curBM = st.fn.bm
	defer func() { l.a.curBM = prev }()
	w := &linkWalk{linker: l, st: st, body: st.fn, bm: st.fn.bm, scope: &linkScope{}}
	for i, s := range st.fn.syms {
		if s == nil || i >= len(st.fn.sig) {
			continue
		}
		w.declare(s)
		if !st.inited {
			st.params[s] = i
			vals := links{}
			for _, k := range l.pointees(s.Type).keys() {
				vals[link{home: linkHome{kind: homeBehind, idx: i}, typ: k}] = true
			}
			st.vars[s] = vals
		}
	}
	st.inited = true
	w.addTo(&st.fn.out, w.expr(st.fn.body))
}

// ----------------------------------------------------------------------------
// Types
// ----------------------------------------------------------------------------

// pointees says what the references in a value refer to.
type pointees struct {
	types map[string]bool
	any   bool // a closure or interface value, which hides what it holds
	code  bool
}

func (p *pointees) keys() []string {
	ks := sortedKeys(p.types)
	if p.any {
		ks = append(ks, "")
	}
	return ks
}

func (p *pointees) fits(l link) bool {
	if l.kind == linkCode {
		return p.any || p.code
	}
	return p.any || l.typ == "" && len(p.types) > 0 || p.types[l.typ]
}

func (l *linker) pointees(t types.Type) *pointees {
	if t == nil {
		return &pointees{}
	}
	key := typeKey(t)
	if p := l.direct[key]; p != nil {
		return p
	}
	p := &pointees{types: map[string]bool{}}
	l.direct[key] = p
	l.directParts(t, p, map[string]bool{})
	return p
}

func (l *linker) directParts(t types.Type, p *pointees, seen map[string]bool) {
	if t == nil {
		return
	}
	if el, ok := l.a.pointee(t); ok {
		k := typeKey(el)
		p.types[k] = true
		l.typs[k] = el
		return
	}
	each := func(ts ...types.Type) {
		for _, t := range ts {
			l.directParts(t, p, seen)
		}
	}
	switch v := types.CollView(t).(type) {
	case *types.Interface, *types.TypeParamVar:
		p.any = true
	case *types.Func:
		p.code = true
		if v.Closure {
			p.any = true
		} else {
			p.types[linkFn] = true
		}
	case *types.Ptr:
		each(v.Elem)
	case *types.Optional:
		each(v.Elem)
	case *types.Vector:
		each(v.Elem)
	case *types.StackArray:
		each(v.Elem)
	case *types.Set:
		each(v.Elem)
	case *types.Map:
		each(v.Key, v.Value)
	case *types.Distinct:
		each(v.Base)
	case *types.Tuple:
		each(v.Elems...)
	case *types.Enum:
		if k := typeKey(t); !seen[k] {
			seen[k] = true
			for _, vr := range v.Variants {
				each(vr.Payload)
			}
		}
	case *types.Struct:
		if k := typeKey(t); !seen[k] {
			seen[k] = true
			for _, f := range v.Fields {
				each(f.Type)
			}
		}
	}
}

func (l *linker) fit(vals links, t types.Type) links {
	p := l.pointees(t)
	var out links
	for v := range vals {
		if p.fits(v) {
			if out == nil {
				out = links{}
			}
			out[v] = true
		}
	}
	return out
}

// ----------------------------------------------------------------------------
// Sets of links and places
// ----------------------------------------------------------------------------

func (l *linker) addTo(dst *links, src links) {
	for v := range src {
		if !(*dst)[v] {
			if *dst == nil {
				*dst = links{}
			}
			(*dst)[v] = true
			l.grew = true
		}
	}
}

func join(sets ...links) links {
	var out links
	fresh := false
	for _, s := range sets {
		if len(s) == 0 {
			continue
		}
		if out == nil {
			out = s
			continue
		}
		if !fresh {
			c := make(links, len(out)+len(s))
			for v := range out {
				c[v] = true
			}
			out, fresh = c, true
		}
		for v := range s {
			out[v] = true
		}
	}
	return out
}

func (p linkPlace) empty() bool { return len(p.vars) == 0 && len(p.in) == 0 }

func (p linkPlace) with(q linkPlace) linkPlace {
	if p.empty() {
		return q
	}
	if q.empty() {
		return p
	}
	vars := map[*Symbol]bool{}
	for s := range p.vars {
		vars[s] = true
	}
	for s := range q.vars {
		vars[s] = true
	}
	return linkPlace{vars: vars, in: join(p.in, q.in)}
}

// standFor makes a borrowing variable stand for a place.
func (w *linkWalk) standFor(s *Symbol, p linkPlace) {
	if s == nil || p.empty() || len(p.vars) == 1 && p.vars[s] {
		return
	}
	old := w.st.alias[s]
	if sum := old.with(p); len(sum.vars) != len(old.vars) || len(sum.in) != len(old.in) {
		w.st.alias[s] = sum
		w.grew = true
	}
}

// contents returns what the values of l hold.
func (w *linkWalk) contents(l link) links {
	out := w.st.values[l]
	if l.kind == linkCode {
		if l.code.state == w.st && l.code.lit != nil {
			for _, c := range l.code.lit.Captures {
				out = join(out, w.load(linkPlace{vars: map[*Symbol]bool{c.OuterSym: true}}))
			}
		}
		return out
	}
	if p, ok := w.st.inside[l]; ok {
		out = join(out, w.fit(w.load(p), w.typs[l.typ]))
	}
	if l.home.kind == homeVar {
		return out
	}
	// A value the caller knows more about.
	from := links{}
	home := linkHome{kind: homeDeep, idx: l.home.idx}
	if l.kind == linkResult {
		home = l.home
	}
	if l.typ == "" {
		from[link{kind: l.kind, home: home}] = true
	} else {
		for _, k := range w.pointees(w.typs[l.typ]).keys() {
			from[link{kind: l.kind, home: home, typ: k}] = true
		}
	}
	return join(out, from)
}

// reach returns vals and everything they lead to.
func (w *linkWalk) reach(vals links) links {
	if len(vals) == 0 {
		return nil
	}
	out := make(links, len(vals))
	var todo []link
	for v := range vals {
		out[v] = true
		todo = append(todo, v)
	}
	for len(todo) > 0 {
		v := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		for c := range w.contents(v) {
			if !out[c] {
				out[c] = true
				todo = append(todo, c)
			}
		}
	}
	return out
}

func (w *linkWalk) load(p linkPlace) links { return w.loadFrom(p, map[*Symbol]bool{}) }

func (w *linkWalk) loadFrom(p linkPlace, seen map[*Symbol]bool) links {
	var out links
	for s := range p.vars {
		if s == nil || seen[s] {
			continue
		}
		seen[s] = true
		out = join(out, w.st.vars[s], w.fit(w.loadFrom(w.st.alias[s], seen), s.Type))
	}
	for l := range p.in {
		out = join(out, w.contents(l))
	}
	return out
}

// homes returns where the place p is.
func (w *linkWalk) homes(p linkPlace) map[linkHome]bool {
	out := map[linkHome]bool{}
	seen := map[*Symbol]bool{}
	var add func(p linkPlace)
	add = func(p linkPlace) {
		for s := range p.vars {
			if s == nil || seen[s] || s.IsTopLevel {
				continue
			}
			seen[s] = true
			if al, ok := w.st.alias[s]; ok && s.BindKind != BindOwned {
				add(al)
			} else if i, ok := w.st.params[s]; ok && s.BindKind != BindOwned {
				out[linkHome{kind: homeArg, idx: i}] = true
			} else if s.BindKind == BindOwned {
				out[linkHome{sym: s}] = true
			}
		}
		for l := range p.in {
			if l.kind != linkCode {
				out[l.home] = true
			}
		}
	}
	add(p)
	return out
}

// ----------------------------------------------------------------------------
// Stores
// ----------------------------------------------------------------------------

// store records that vals are stored in p.
func (w *linkWalk) store(p linkPlace, vals links, span diag.Span, via string) {
	w.storeIn(p, vals, span, via, map[*Symbol]bool{})
}

func (w *linkWalk) storeIn(p linkPlace, vals links, span diag.Span, via string, seen map[*Symbol]bool) {
	if len(vals) == 0 {
		return
	}
	for s := range p.vars {
		if s == nil || seen[s] || s.IsTopLevel {
			continue
		}
		seen[s] = true
		set := w.st.vars[s]
		w.addTo(&set, w.fit(vals, s.Type))
		w.st.vars[s] = set
		if al, ok := w.st.alias[s]; ok {
			w.storeIn(al, vals, span, via, seen)
		}
	}
	for l := range p.in {
		if l.kind == linkCode {
			continue
		}
		fit := vals
		if l.typ != "" {
			fit = w.fit(vals, w.typs[l.typ])
		}
		set := w.st.values[l]
		w.addTo(&set, fit)
		w.st.values[l] = set
		for v := range w.held(fit) {
			w.check(l, v, span, via)
		}
		if q, ok := w.st.inside[l]; ok {
			w.storeIn(q, fit, span, via, seen)
		}
	}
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

// check reports a value stored in one that outlives it.
func (w *linkWalk) check(into, val link, span diag.Span, via string) {
	intoArg, valArg := into.home.kind != homeVar, val.home.kind != homeVar
	switch {
	case intoArg && valArg:
		k := [2]link{into, val}
		if _, ok := w.st.stores[k]; !ok {
			w.st.stores[k] = span
			w.grew = true
		}
	case valArg:
	case intoArg:
		w.fail(span, via, val.home.sym, "a value from outside this function")
	case !w.outlives(val.home.sym, into.home.sym):
		w.fail(span, via, val.home.sym, fmt.Sprintf("a value in %q", into.home.sym.Name))
	case w.dropFollows(into.typ, val) && !w.outlivesStrictly(val.home.sym, into.home.sym):
		w.failDrop(span, w.typs[into.typ], val.home.sym)
	}
}

func (w *linkWalk) fail(span diag.Span, via string, from *Symbol, into string) {
	if !w.report || w.unsafe > 0 {
		return
	}
	msg := fmt.Sprintf("this can store something scoped to %q in %s, which lives longer", from.Name, into)
	if via != "" {
		msg = fmt.Sprintf("%q can store something scoped to %q in %s, which lives longer", via, from.Name, into)
	}
	w.add(diag.Diagnostic{Severity: diag.Error, Span: span, Full: span, Message: msg,
		Hint: "one of the values here leads to the longer-lived one; a reference may only be stored behind a value that doesn't outlive what it refers to"})
}

func (w *linkWalk) failDrop(span diag.Span, holder types.Type, from *Symbol) {
	if !w.report || w.unsafe > 0 {
		return
	}
	w.add(diag.Diagnostic{Severity: diag.Error, Span: span, Full: span,
		Message: fmt.Sprintf("%s follows its references when it is destroyed, but what this refers to in %q may be destroyed first", holder.String(), from.Name),
		Hint:    "refer to something declared before the holder, or do the work before the end of the block instead of in `drop`"})
}

func (l *linker) add(d diag.Diagnostic) {
	k := fmt.Sprintf("%s:%d:%d", d.Span.Start.File, d.Span.Start.Offset, d.Span.End.Offset)
	if !l.seen[k] {
		l.seen[k] = true
		l.errs = append(l.errs, d)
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

// ----------------------------------------------------------------------------
// Destruction
// ----------------------------------------------------------------------------

// dropFollows reports whether destroying a value of type typ runs code that can follow v.
func (l *linker) dropFollows(typ string, v link) bool {
	t := l.typs[typ]
	return t != nil && l.dropsThrough(t, v)
}

func (l *linker) dropsThrough(t types.Type, v link) bool {
	if isPlain(t) {
		return false
	}
	for _, f := range l.a.droppers(t) {
		if f != nil && f.fi != nil && l.pointees(f.fi.RecvType).fits(v) && l.followsRefs(f.fi) {
			return true
		}
	}
	return false
}

// followsRefs reports whether fi, or something it calls, uses what a reference points at.
func (l *linker) followsRefs(fi *FuncInstance) bool {
	if r, ok := l.follows[fi]; ok {
		return r
	}
	seen := map[*FuncInstance]bool{fi: true}
	todo := []*FuncInstance{fi}
	for len(todo) > 0 {
		f := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if f.BodyMaps == nil {
			continue
		}
		var uses bool
		uses, todo = l.usesRefs(f.BodyMaps, seen, todo)
		if uses {
			l.follows[fi] = true
			return true
		}
	}
	for f := range seen {
		l.follows[f] = false
	}
	return false
}

func (l *linker) usesRefs(bm *BodyMaps, seen map[*FuncInstance]bool, todo []*FuncInstance) (bool, []*FuncInstance) {
	isView := func(e ast.Expr) bool {
		inf := bm.ExprInfos[e]
		if inf == nil || inf.Type == nil {
			return false
		}
		_, ok := inf.Type.(*types.View)
		return ok
	}
	visit := func(fi *FuncInstance) {
		if fi != nil && !seen[fi] {
			seen[fi] = true
			todo = append(todo, fi)
		}
	}
	for e, inf := range bm.ExprInfos {
		if inf.Pointer != nil {
			return true, todo
		}
		switch v := e.(type) {
		case *ast.MemberExpr:
			if isView(v.Base) {
				return true, todo
			}
		case *ast.CallExpr:
			switch inf.CallKind {
			case CallClosureValue:
				if sig, ok := types.Rep(typeIn(bm, l.a.resolvedCallee(v))).(*types.Func); !ok || sig.Closure {
					return true, todo
				}
			case CallInterfaceMethod:
				return true, todo
			default:
				visit(inf.TargetFunc)
			}
		case *ast.FuncLit:
			if inf.Lambda != nil && inf.Lambda.BodyMaps != nil && inf.Lambda.BodyMaps != bm {
				var uses bool
				if uses, todo = l.usesRefs(inf.Lambda.BodyMaps, seen, todo); uses {
					return true, todo
				}
			}
		}
		visit(inf.OpMethod)
	}
	return false, todo
}

func typeIn(bm *BodyMaps, e ast.Expr) types.Type {
	if inf := bm.ExprInfos[e]; inf != nil && inf.Type != nil {
		return inf.Type
	}
	return types.TypeInvalid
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
				w.checkCaptureDrops(s, v)
			}
			if !l.dropsThrough(s.Type, v) {
				continue
			}
			for h := range w.held(links{v: true}) {
				if h.home.kind == homeVar && h.home.sym != s && !w.outlivesStrictly(h.home.sym, s) {
					w.failDrop(s.Span, s.Type, h.home.sym)
				}
			}
		}
	}
}

// checkCaptureDrops checks what is destroyed with the closure code when the variable s is.
func (w *linkWalk) checkCaptureDrops(s *Symbol, code link) {
	if code.code.lit == nil || code.code.state != w.st {
		return
	}
	for _, c := range code.code.lit.Captures {
		if !c.Moved || c.OuterSym == nil {
			continue
		}
		for v := range w.load(linkPlace{vars: map[*Symbol]bool{c.OuterSym: true}}) {
			if v.kind != linkCode && v.home.kind == homeVar && w.dropsThrough(c.OuterSym.Type, v) && !w.outlivesStrictly(v.home.sym, s) {
				w.failDrop(s.Span, c.OuterSym.Type, v.home.sym)
			}
		}
	}
}

// ----------------------------------------------------------------------------
// Walking a body
// ----------------------------------------------------------------------------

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

func (w *linkWalk) block(fn func()) {
	prev := w.scope
	w.scope = &linkScope{outer: prev}
	if prev != nil {
		w.scope.body = prev.body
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
func (w *linkWalk) bind(s *Symbol, p linkPlace, vals links, span diag.Span) {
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
			w.addTo(&w.body.out, vals)
			return
		}
		set := w.st.yields[inf.TargetID]
		w.addTo(&set, vals)
		w.st.yields[inf.TargetID] = set
	case *ast.VarStmt:
		vals := w.expr(v.Value)
		if v.FallbackUnwind != nil {
			w.stmt(v.FallbackUnwind)
		}
		if v.IsUnpack {
			for _, s := range w.bm.UnpackVarSymbols[v] {
				w.assignVar(s, vals, v.Span)
			}
			return
		}
		if s := w.bm.VarSymbols[v]; s != nil {
			w.assignVar(s, vals, v.Span)
			if v.Scoped {
				w.standFor(s, w.place(v.Value))
			}
		}
	case *ast.AssignStmt:
		w.assign(v)
	}
}

func (w *linkWalk) assign(v *ast.AssignStmt) {
	vals := w.expr(v.Value)
	targets := v.UnpackTargets
	if !v.IsUnpack {
		targets = []ast.Expr{v.Target}
	}
	for _, t := range targets {
		w.expr(t)
		if ie, ok := unwrapExprWrappers(t).(*ast.IndexExpr); ok {
			if c := w.info(ie).IndexAssignCall; c != nil {
				w.call(c)
				continue
			}
		}
		w.store(w.place(t), vals, v.Span, "")
	}
	if fi := w.info(v.Target).OpMethod; fi != nil {
		w.opCall(fi, v.Span, v.Target, v.Value)
	}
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
	return w.fit(w.own(e), inf.OwnType())
}

func (w *linkWalk) all(es ...ast.Expr) links {
	var out links
	for _, e := range es {
		out = join(out, w.expr(e))
	}
	return out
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
		case !s.IsTopLevel:
			return w.load(linkPlace{vars: map[*Symbol]bool{s: true}})
		}
	case *ast.MemberExpr:
		if s := inf.Sym; s != nil && s.FuncInst != nil {
			return links{link{kind: linkCode, code: w.stateOf(s.FuncInst).fn}: true}
		}
		base := w.a.resolvedMemberBase(v)
		vals := w.expr(base)
		if p := w.base(base); !p.empty() {
			return w.load(p)
		}
		return vals
	case *ast.IndexExpr:
		if c := inf.IndexCall; c != nil {
			return w.call(c)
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
			out = join(out, w.expr(f.Value))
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
		w.block(func() {
			for _, s := range v.Stmts {
				w.stmt(s)
			}
			out = w.expr(v.Tail)
		})
		return w.yielded(inf, out)
	case *ast.StmtBodyExpr:
		w.block(func() { w.stmt(v.Stmt) })
	case *ast.IfExpr:
		return w.yielded(inf, w.ifExpr(v))
	case *ast.MatchExpr:
		return w.yielded(inf, w.match(v))
	case *ast.LockExpr:
		return w.yielded(inf, w.lock(v))
	case *ast.ForExpr:
		if u := w.bm.ComptimeForUnrolls[v]; u != nil {
			var out links
			for _, it := range u.Iters {
				out = join(out, w.expr(it.Body))
			}
			return w.yielded(inf, out)
		}
		return w.yielded(inf, w.loop(v.Kind, v.CondOrIter, v.RangeEnd, w.bm.ForSymbols[v], v.Body, v.Else))
	case *ast.WhileExpr:
		return w.yielded(inf, w.loop(v.Kind, v.CondOrIter, v.RangeEnd, w.bm.WhileSymbols[v], v.Body, v.Else))
	}
	return nil
}

func (w *linkWalk) yielded(inf *ExprInfo, vals links) links {
	return join(vals, w.st.yields[inf.TargetID])
}

func (w *linkWalk) loop(kind ast.ForKind, iter, end ast.Expr, syms [2]*Symbol, body, els ast.Expr) links {
	var out links
	w.block(func() {
		vals := w.all(iter, end)
		if kind == ast.ForIter {
			p := w.base(iter)
			vals = join(vals, w.load(p))
			t := w.a.followed(w.info(iter).Type)
			if _, ok := t.(*types.Optional); !ok && !isBuiltinIndexBase(t) {
				vals = w.reach(vals) // what the type's own iterator gives
			}
			for _, s := range syms {
				w.bind(s, p, vals, iter.GetSpan())
			}
		}
		out = w.expr(body)
	})
	return join(out, w.expr(els))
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
	vals := w.expr(v.Cond)
	var out links
	w.block(func() {
		if s := w.bm.IfUnwrapSyms[v]; s != nil {
			var p linkPlace
			if v.Cond != nil {
				p = w.place(v.Cond)
			} else if orig := w.bm.IfOriginSyms[v]; orig != nil {
				p = linkPlace{vars: map[*Symbol]bool{orig: true}}
			}
			w.bind(s, p, join(vals, w.load(p)), v.Span)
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
		vals[i] = w.expr(s)
		places[i] = w.base(s)
		vals[i] = join(vals[i], w.load(places[i]))
	}
	chosen, comptime := w.bm.ComptimeMatchArm[v]
	var out links
	for i, arm := range arms {
		if comptime && i != chosen {
			continue
		}
		w.block(func() {
			for _, c := range arm.Cases {
				for j, pat := range c.Patterns {
					if j < len(vals) {
						w.pattern(pat, places[j], vals[j])
					} else {
						w.pattern(pat, linkPlace{}, nil)
					}
				}
			}
			out = join(out, w.expr(arm.Body))
		})
	}
	return out
}

func (w *linkWalk) pattern(pat ast.Pattern, p linkPlace, vals links) {
	switch v := pat.(type) {
	case *ast.ExprPattern:
		w.expr(v.Expr)
	case *ast.ContainsPattern:
		w.expr(v.Container)
	case *ast.MethodPattern:
		if vp := w.bm.BareVariantPatterns[v]; vp != nil {
			w.pattern(vp, p, vals)
		} else if mi := w.bm.MethodPatterns[v]; mi != nil {
			w.call(mi.Call)
		}
	case *ast.VariantPattern:
		for _, s := range w.bm.PatternSyms[v] {
			w.bind(s, p, vals, v.Span)
		}
	}
}

func (w *linkWalk) lock(v *ast.LockExpr) links {
	vals := w.expr(v.Subject)
	var out links
	w.block(func() {
		if li := w.bm.Locks[v]; li != nil {
			p := w.base(v.Subject)
			w.bind(li.Var, p, join(vals, w.load(p)), v.Span)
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
		b = &linkBody{name: "this closure", lit: li, syms: li.ParamSyms, sig: li.Sig.Params, body: v.Body, bm: li.BodyMaps, state: w.st, out: links{}}
		if b.bm == nil {
			b.bm = w.bm
		}
		w.st.lits[key] = b
		w.grew = true
	}
	inner := &linkWalk{linker: w.linker, st: w.st, body: b, bm: b.bm, scope: &linkScope{outer: w.scope, body: b}}
	for _, s := range b.syms {
		inner.declare(s)
	}
	prev := w.a.curBM
	w.a.curBM = b.bm
	w.addTo(&b.out, inner.expr(v.Body))
	w.a.curBM = prev
	return links{link{kind: linkCode, code: b}: true}
}

// ----------------------------------------------------------------------------
// Places
// ----------------------------------------------------------------------------

// follow returns the values that the references in p refer to, for a reference of type t.
func (w *linkWalk) follow(vals links, elem types.Type) linkPlace {
	key := typeKey(elem)
	w.typs[key] = elem
	in := links{}
	for v := range vals {
		if v.kind != linkCode && (v.typ == key || v.typ == "") {
			in[v] = true
		}
	}
	return linkPlace{in: in}
}

func (w *linkWalk) steps(vals links, steps []*PointerType) linkPlace {
	p := linkPlace{in: links{}}
	for i, s := range steps {
		if i > 0 {
			vals = w.load(p)
		}
		p = w.follow(vals, s.Elem)
	}
	return p
}

// place returns where the value of e is, which is nowhere for a new value.
func (w *linkWalk) place(e ast.Expr) linkPlace {
	inf := w.info(e)
	p := w.ownPlace(e)
	if inf.through() && !inf.Pointer.Raw {
		return w.steps(w.valuesAt(e, p), inf.Pointer.Steps)
	}
	return p
}

// valuesAt returns what e itself holds, whose place is p.
func (w *linkWalk) valuesAt(e ast.Expr, p linkPlace) links {
	if !p.empty() {
		return w.fit(w.load(p), w.info(e).OwnType())
	}
	return w.fit(w.again(e), w.info(e).OwnType())
}

// again returns the value of e, which has been walked already.
func (w *linkWalk) again(e ast.Expr) links {
	errs, report := w.errs, w.report
	w.report = false
	vals := w.own(e)
	w.errs, w.report = errs, report
	return vals
}

// base is place for an expression whose value is used through `.`, `[]`, a loop or a match.
func (w *linkWalk) base(e ast.Expr) linkPlace {
	inf := w.info(e)
	if ue := unwrapOnce(e); ue != e {
		return w.base(ue)
	}
	if inf.Pointer != nil && inf.Pointer.Opt {
		return w.steps(w.valuesAt(e, w.ownPlace(e)), inf.Pointer.Steps)
	}
	p := w.place(e)
	t := inf.Type
	if o, ok := t.(*types.Optional); ok {
		t = o.Elem
	}
	if v, ok := t.(*types.View); ok {
		return w.follow(w.valuesAt(e, p), v.Elem)
	}
	return p
}

func (w *linkWalk) ownPlace(e ast.Expr) linkPlace {
	inf := w.info(e)
	switch v := e.(type) {
	case *ast.IdentExpr:
		if s := inf.Sym; s != nil && s.FuncInst == nil && s.GenFunc == nil && s.ExternFn == nil && !s.IsTopLevel {
			return linkPlace{vars: map[*Symbol]bool{s: true}}
		}
	case *ast.UnsafeExpr:
		return w.place(v.Expr)
	case *ast.ComptimeExpr:
		return w.place(v.Expr)
	case *ast.UnaryExpr:
		switch v.Op {
		case token.Amp, token.KwOwn:
			return w.place(v.Operand)
		case token.Star:
			op := unwrapExprWrappers(v.Operand)
			oi := w.info(op)
			if oi.Pointer != nil {
				return w.steps(w.valuesAt(op, w.ownPlace(op)), oi.Pointer.Steps)
			}
			if vt, ok := oi.Type.(*types.View); ok {
				return w.follow(w.valuesAt(op, w.ownPlace(op)), vt.Elem)
			}
			return w.place(v.Operand) // a raw pointer: up to the unsafe code
		}
	case *ast.MemberExpr:
		if inf.EnumVariant != nil || inf.EnumType != nil || inf.Sym != nil && inf.Sym.IsTopLevel {
			return linkPlace{}
		}
		return w.base(w.a.resolvedMemberBase(v))
	case *ast.IndexExpr:
		if inf.IndexCall == nil {
			return w.base(v.Base)
		}
	case *ast.SliceExpr:
		return w.base(v.Base)
	case *ast.CallExpr:
		if inf.MethodRecv != nil && (isProjectionBuiltin(inf.BuiltinName) || inf.Loan || isRawPtr(inf.Type)) {
			return w.base(inf.MethodRecv)
		}
	}
	return linkPlace{}
}

// ----------------------------------------------------------------------------
// Calls
// ----------------------------------------------------------------------------

func (w *linkWalk) arg(e ast.Expr, p types.FuncParam) linkArg {
	inner := stripArg(e)
	arg := linkArg{par: p, vals: w.expr(inner)}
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
			params = append([]types.FuncParam{{Mode: m.RecvMode, Pin: m.RecvPin}}, m.Params...)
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
		arg := linkArg{par: p, vals: w.expr(recv)}
		arg.at = w.base(recv)
		if !arg.at.empty() {
			arg.vals = join(arg.vals, w.load(arg.at))
		}
		args = append(args, arg)
	} else if mem, ok := callee.(*ast.MemberExpr); ok && !known && w.info(mem.Base).Type != types.TypeInvalid && w.info(mem).Sym == nil {
		args = append(args, linkArg{par: types.FuncParam{Mode: inf.MethodRecvMode, Type: w.info(mem.Base).Type}, vals: w.expr(mem.Base), at: w.base(mem.Base)})
	}
	for i, e := range v.Args {
		p := types.FuncParam{Type: w.info(stripArg(e)).OwnType()}
		if u, ok := e.(*ast.UnaryExpr); ok && u.Op == token.Amp {
			p.Mode = types.ModeMut
		} else if ok && u.Op == token.KwOwn || inf.CallKind == CallEnumVariant {
			p.Mode = types.ModeOwn
		}
		if known && i+off < len(params) {
			p = params[i+off]
		}
		args = append(args, w.arg(e, p))
	}
	switch inf.CallKind {
	case CallDirectFunc:
		if inf.TargetFunc != nil {
			return w.callFunc(inf.TargetFunc, args, inf.OwnType(), v.Span)
		}
	case CallClosureValue:
		return w.callValue(w.expr(callee), args, inf.OwnType(), v.Span)
	case CallInterfaceMethod:
		if m := inf.InterfaceMeth; m != nil {
			t := w.a.followed(w.info(inf.MethodRecv).Type)
			if o, ok := t.(*types.Optional); ok {
				t = w.a.followed(o.Elem)
			}
			ifc, _ := t.(*types.Interface)
			if ifc == nil {
				break
			}
			var out links
			for _, vt := range w.a.behind(ifc) {
				for _, fi := range vt.Methods {
					if fi != nil && fi.IsMethod && baseName(fi.Name) == m.Name {
						out = join(out, w.callFunc(fi, args, inf.OwnType(), v.Span))
					}
				}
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
	return w.callUnknown("", args, inf.OwnType(), false, nil, v.Span)
}

// matters reports whether a call with these arguments can do anything to links.
func (w *linkWalk) matters(args []linkArg) bool {
	for _, a := range args {
		if len(a.vals) > 0 || !a.at.empty() {
			return true
		}
	}
	return false
}

func (w *linkWalk) callFunc(fi *FuncInstance, args []linkArg, ret types.Type, span diag.Span) links {
	if !w.matters(args) {
		return nil
	}
	f := w.a.fieldFacts[fi]
	if fi.Body == nil || fi.BodyMaps == nil || f == nil || f.unsafe {
		var changes []*changeCause
		if f != nil && w.followsRefs(fi) {
			for _, k := range sortedKeys(f.changes) {
				if ch := f.changes[k]; typeMayHoldArenaRef(ch.place.typ()) {
					changes = append(changes, ch)
				}
			}
		}
		return w.callUnknown(fi.Name, args, ret, fi.Sig.ScopedRet, &unknownCode{changes: changes, follows: w.followsRefs(fi)}, span)
	}
	return w.apply(w.stateOf(fi), args, ret, span)
}

// apply does what the function of st does to args, and returns its result.
func (w *linkWalk) apply(st *linkState, args []linkArg, ret types.Type, span diag.Span) links {
	name := st.fn.name
	results := map[linkHome]links{}
	sub := func(l link) links { return w.substitute(l, args, results) }
	subAll := func(ls links) links {
		var out links
		for l := range ls {
			out = join(out, sub(l))
		}
		return out
	}
	for callee, c := range st.calls {
		var with []linkArg
		for _, a := range c.args {
			b := linkArg{par: a.par, vals: subAll(a.vals)}
			b.at = w.substitutePlace(st, a.at, args, sub)
			with = append(with, b)
		}
		if fns := sub(callee); len(fns) > 0 {
			results[callee.home] = join(results[callee.home], w.callValue(fns, with, c.ret, span))
		}
	}
	for k := range st.stores {
		into, val := sub(k[0]), sub(k[1])
		if len(into) > 0 && len(val) > 0 {
			w.store(linkPlace{in: into}, val, span, name)
		}
	}
	for i, s := range st.fn.syms {
		if s == nil || i >= len(args) || args[i].at.empty() {
			continue
		}
		added := links{}
		for v := range st.vars[s] {
			if v.kind != linkValue || v.home.kind != homeBehind || v.home.idx != i {
				added[v] = true
			}
		}
		w.store(args[i].at, subAll(added), span, name)
	}
	return w.fit(subAll(st.fn.out), ret)
}

// substitute returns what l, seen from inside a function called with args, is here.
func (w *linkWalk) substitute(l link, args []linkArg, results map[linkHome]links) links {
	if l.kind == linkCode {
		return links{l: true}
	}
	if l.home.kind == homeVar || l.home.idx >= len(args) {
		return nil // a local variable of the function; reported there
	}
	arg := args[l.home.idx]
	pick := func(vals links) links {
		out := links{}
		for v := range vals {
			if l.typ == "" || v.typ == l.typ || v.typ == "" && v.kind != linkCode || l.typ == linkFn && v.kind == linkCode {
				out[v] = true
			}
		}
		return out
	}
	if l.kind == linkResult {
		return pick(w.reach(results[l.home]))
	}
	switch l.home.kind {
	case homeArg:
		out := links{}
		for h := range w.homes(arg.at) {
			n := link{home: h, typ: l.typ}
			out[n] = true
		}
		return out
	case homeBehind:
		return pick(arg.vals)
	}
	var next links
	for v := range arg.vals {
		next = join(next, w.contents(v))
	}
	return pick(w.reach(next))
}

func (w *linkWalk) substitutePlace(st *linkState, p linkPlace, args []linkArg, sub func(link) links) linkPlace {
	var out linkPlace
	for s := range p.vars {
		if i, ok := st.params[s]; ok && i < len(args) {
			out = out.with(args[i].at)
		}
	}
	in := links{}
	for l := range p.in {
		for v := range sub(l) {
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
			w.giveArgs(f.code, args, span)
			out = join(out, w.fit(f.code.out, ret))
		case f.kind == linkCode:
			// A closure that another function made.
			with := append(args[:len(args):len(args)], linkArg{vals: w.contents(f)})
			out = join(out, w.callUnknown("", with, ret, false, w.closureCode(f.code.lit.Sig), span))
		case (f.typ == "" || f.typ == linkFn) && f.home.kind != homeVar:
			c := w.st.calls[f]
			if c == nil {
				c = &linkCall{ret: ret, span: span, args: make([]linkArg, len(args))}
				w.st.calls[f] = c
				w.grew = true
			}
			for i := range min(len(args), len(c.args)) {
				c.args[i].par = args[i].par
				w.addTo(&c.args[i].vals, args[i].vals)
				old := c.args[i].at
				if sum := old.with(w.known(args[i].at)); len(sum.vars) != len(old.vars) || len(sum.in) != len(old.in) {
					c.args[i].at = sum
					w.grew = true
				}
			}
			for _, k := range w.pointees(ret).keys() {
				out = join(out, links{link{kind: linkResult, home: f.home, typ: k}: true})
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
	out := linkPlace{in: p.in}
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
	var changes []*changeCause
	seen := map[string]bool{}
	for _, f := range w.a.closureFacts {
		if len(f.sig) != len(args) {
			continue
		}
		same := true
		for i := range args {
			same = same && args[i].par.Type != nil && sameType(f.sig[i].Type, args[i].par.Type)
		}
		if !same {
			continue
		}
		for _, k := range sortedKeys(f.changes) {
			if ch := f.changes[k]; !seen[k] && typeMayHoldArenaRef(ch.place.typ()) {
				seen[k] = true
				changes = append(changes, ch)
			}
		}
	}
	w.link(args, changes, "", span)
}

func (w *linkWalk) giveArgs(code *linkBody, args []linkArg, span diag.Span) {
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
}

func (w *linkWalk) closureCode(sig *types.Func) *unknownCode {
	u := &unknownCode{follows: true}
	for _, f := range w.a.closuresLike(sig) {
		for _, k := range sortedKeys(f.changes) {
			if ch := f.changes[k]; typeMayHoldArenaRef(ch.place.typ()) {
				u.changes = append(u.changes, ch)
			}
		}
	}
	return u
}

// link checks code that may make changes with anything it reaches through args.
func (w *linkWalk) link(args []linkArg, changes []*changeCause, name string, span diag.Span) {
	if len(changes) == 0 {
		return
	}
	var all links
	for _, a := range args {
		all = join(all, a.vals)
	}
	all = w.reach(all)
	for _, ch := range changes {
		in := links{}
		key := typeKey(ch.place.root())
		for v := range all {
			if v.kind != linkCode && (v.typ == key || v.typ == "") {
				in[v] = true
			}
		}
		if len(in) > 0 {
			w.store(linkPlace{in: in}, w.fit(all, ch.place.typ()), span, name)
		}
	}
}

// callUnknown calls code of which only the signature is known: a built-in, or a function with `unsafe`.
func (w *linkWalk) callUnknown(name string, args []linkArg, ret types.Type, scoped bool, code *unknownCode, span diag.Span) links {
	if !w.matters(args) {
		return nil
	}
	if code == nil {
		code = &unknownCode{}
	}
	var all links
	for _, a := range args {
		all = join(all, a.vals)
	}
	if code.follows {
		all = w.reach(all)
	}
	var results links
	for i, a := range args {
		for v := range a.vals {
			if v.kind != linkCode {
				if (v.typ == "" || v.typ == linkFn) && v.home.kind != homeVar && isClosure(a.par.Type) {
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
	for _, a := range args {
		if a.at.empty() || a.par.Type == nil {
			continue
		}
		if a.par.Mode == types.ModeMut || w.a.sharesBorrowSlot(a.par.Type) || holdsCellOfBorrowing(a.par.Type) || isRawPtr(a.par.Type) {
			w.store(a.at, w.fit(all, a.par.Type), span, "")
		}
	}
	w.link(args, code.changes, name, span)
	if !scoped {
		return w.fit(all, ret)
	}

	// The result refers to something in the arguments it is scoped to.
	var out links
	made := links{}
	for i, a := range args {
		if !a.par.Pin && (i > 0 || a.par.Mode == types.ModeOwn) {
			continue
		}
		for h := range w.homes(a.at) {
			for _, k := range w.pointees(ret).keys() {
				if k != "" && k != linkFn {
					n := link{home: h, typ: k}
					made[n] = true
					if a.par.Mode == types.ModeRead && !a.par.Pin {
						w.st.inside[n] = w.st.inside[n].with(w.known(a.at))
					}
				}
			}
		}
	}
	for _, a := range args {
		if a.par.Mode == types.ModeOwn && a.par.Type != nil {
			// An owned value goes into what the result refers to, as in `Arena.alloc`.
			key, in := typeKey(a.par.Type), links{}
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
		if a.par.Pin || a.at.empty() && a.par.Mode != types.ModeOwn {
			continue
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
