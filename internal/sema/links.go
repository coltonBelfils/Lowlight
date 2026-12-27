package sema

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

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
//
// The links also say how long a variable has to stay as it is. The borrow checker keeps what a `scoped`
// result is borrowed from until the end of the block that the call is in. A reference can be stored in
// something that lives longer; from then on, the variable it was made from can't change until that ends
// too (link_holds.go).

type linkHomeKind uint8

const (
	homeVar     linkHomeKind = iota // owned by the local variable sym
	homeArg                         // where the argument idx itself is
	homeBehind                      // where the values are that the argument idx refers to
	homeDeep                        // where the values are that those lead to
	homeNowhere                     // in a temporary, or in what a closure gets from unknown code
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
	linkArena                  // only in a linkPlace: the field `sib`, which a sibling is scoped to (sibling_fields.go)
	linkSlot                   // only in a linkPlace: that sibling, whose type is typ
	linkBound                  // values of type typ that only the thread they are on may destroy (thread_bound.go)
)

// linkType is the type of the values that a link stands for: a number that linker.typ gives it, or one of these.
type linkType int32

const (
	linkUnknown linkType = iota // only the running program knows it
	linkFn                      // a function value (`fn`), which refers to nothing but can be called
	linkDrops                   // the values in an argument that only its destruction follows (link.dropped)
	linkKept                    // the closures that something keeps (types.FuncParam.KeptBy)
	linkAny                     // only in link.via: a value of an unknown type
	firstLinkType
)

type link struct {
	kind linkKind
	home linkHome
	typ  linkType
	// code is the closure or function of a linkCode. For a linkBound, it is the closure that put it there, if one
	// did.
	code *linkBody
	// via is the type of the value that the values are in, if that was itself reached through a
	// reference: with a `Ref[Ctx]` in c, `c.arena.alloc(...)` makes a value in a Ctx that is in home. Otherwise 0.
	via linkType
	// within is set if nothing keeps what the values are in from changing once this block ends, so no
	// reference to them may leave it.
	within *linkScope
	// stays is set if the values are where only fields lead from the one of type via, so that they stay for
	// as long as that does.
	stays bool
	// sib is set if the values are in the memory of a field that a sibling is scoped to: the part of the
	// variable that this field is, or sibUnsure.
	sib string
	// dropped is set if only the destruction of something follows it. An arena doesn't say what is in it, but
	// destroys that too, wherever the arena has gone.
	dropped bool
}

// someCode is a function that only its type says something about, such as one from a top-level variable.
var someCode = link{home: linkHome{kind: homeNowhere}, typ: linkFn}

// noScope is a block that nothing is in.
var noScope = &linkScope{}

type links map[link]bool

// linkPlace is where something is stored: in variables, or in the values of some links.
type linkPlace struct {
	vars map[*Symbol]bool
	in   links
	held bool // only for as long as a lock is held or a call lasts
	top  bool // also in a top-level variable, which any thread can use
	// shared has the types of the values that a pointer which isn't `scoped`, such as a
	// reference-counted one, leads through to there. Another one like it can use them for longer than anything
	// known here.
	shared map[linkType]bool
}

type linkScope struct {
	outer *linkScope
	body  *linkBody // the innermost closure around it, if any
	span  diag.Span // empty for a whole function
}

type linkScopeKey struct {
	outer *linkScope
	node  any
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
	scope *linkScope
	state *linkState
	facts *fieldFacts
	out   links // what it returns
	here  bool  // a closure that this thread may call (runsHere)
}

type linkCall struct {
	args []linkArg
	ret  types.Type
	span diag.Span
}

type linkArg struct {
	vals   links
	at     linkPlace
	par    types.FuncParam
	source bool   // the call's result is borrowed from it
	path   string // the part of its variable that it is (link_holds.go)
	expr   ast.Expr
	stays  bool // it is a `&place` to where only fields lead from a reference (taken_refs.go)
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
	scopes map[linkScopeKey]*linkScope
	lits   map[litKey]*linkBody
	params map[*Symbol]int
	stores map[[2]link]diag.Span // [into, value], both from arguments
	kept   links                 // from arguments: what is kept, or only destroyed, by something out of sight (storedBehindHandle, keptForGood)
	sent   links                 // from arguments: what may go to another thread (handOver)
	runs   links                 // from arguments: closures that this function calls (runsHere)
	calls  map[link]*linkCall    // of closures from arguments
	holdState
	inited bool
}

type linker struct {
	a       *Analyzer
	fns     map[*FuncInstance]*linkState
	order   []*linkState
	grew    bool
	direct  map[linkType]*pointees
	typs    []types.Type        // by linkType
	numbers map[string]linkType // by typeKey
	known   map[types.Type]linkType
	follows map[*FuncInstance]bool
	refs    map[types.Type]bool
	loading map[link]bool // see contents
	binds   bool          // the program has destructors that may only run on one thread (thread_bound.go)
	bound   boundDrops
	settled bool // what borrowing variables stand for is known
	report  bool
	errs    []linkError
	seen    map[string]bool
}

type linkWalk struct {
	*linker
	st     *linkState
	body   *linkBody
	bm     *BodyMaps
	scope  *linkScope
	unsafe int
	stmtAt diag.Span // the statement being walked
	// callExpr is the call being made, if it is one that is written in the body.
	callExpr *ast.CallExpr
}

// checkLinks checks every function that has references.
func (a *Analyzer) checkLinks() {
	l := &linker{a: a, fns: map[*FuncInstance]*linkState{}, direct: map[linkType]*pointees{},
		typs: make([]types.Type, firstLinkType), numbers: map[string]linkType{}, known: map[types.Type]linkType{},
		follows: map[*FuncInstance]bool{}, refs: map[types.Type]bool{}, loading: map[link]bool{}, seen: map[string]bool{}}
	l.binds = l.findBoundDrops()
	// Like the by-field rule, this only looks at the instances of std's generic functions that something
	// calls.
	var roots []*linkState
	noted := 0
	note := func() {
		for ; noted < len(a.facts.all); noted++ {
			if fi := a.facts.all[noted].fi; fi != nil && (a.alwaysChecked(fi) || fi.IsGenericInst || fi.IsDerived) && l.hasReferences(fi) {
				roots = append(roots, l.stateOf(fi))
			}
		}
	}
	if note(); len(roots) == 0 {
		return
	}
	for i := range 2 {
		l.settled = i == 1
		for l.grew = true; l.grew; {
			l.grew = a.settleFacts()
			note()
			for i := 0; i < len(l.order); i++ {
				l.walk(l.order[i])
			}
		}
	}
	l.report = true
	lent := false
	for _, st := range roots {
		l.walk(st)
		l.checkDrops(st)
		l.checkHolds(st)
		lent = l.lendStored(st) || lent
	}
	if lent && len(l.errs) == 0 {
		a.checkAllFacts()
	}
	// The walk finds them in any order. One error for each place is enough.
	slices.SortFunc(l.errs, func(d, e linkError) int {
		return cmp.Or(cmp.Compare(d.Span.Start.File, e.Span.Start.File), cmp.Compare(d.Span.Start.Offset, e.Span.Start.Offset),
			cmp.Compare(d.Span.End.Offset, e.Span.End.Offset), d.rank-e.rank, cmp.Compare(d.Message, e.Message))
	})
	for i, d := range l.errs {
		inner := func(e linkError) bool {
			return e.Span != d.Span && e.Span.Start.File == d.Span.Start.File && contains(d.Span, e.Span)
		}
		if (i == 0 || d.Span != l.errs[i-1].Span) && !(d.loose && slices.ContainsFunc(l.errs, inner)) {
			a.Rep.Report(d.Diagnostic)
		}
	}
}

// hasReferences reports whether there are references in fi.
func (l *linker) hasReferences(fi *FuncInstance) bool {
	return anyInfo(fi.BodyMaps, func(inf *ExprInfo) bool {
		t := inf.OwnType()
		if t == nil {
			return false
		}
		has, ok := l.refs[t]
		if !ok {
			p := l.pointees(t)
			has = l.binds && (p.drops || anyPart(t, map[types.Type]bool{}, isSentClosure))
			for k := range p.types {
				has = has || k != linkFn
			}
			l.refs[t] = has
		}
		return has
	})
}

// anyInfo reports whether f holds for an expression in bm, or in a closure in it.
func anyInfo(bm *BodyMaps, f func(*ExprInfo) bool) bool {
	for _, inf := range bm.ExprInfos {
		if f(inf) || inf.Lambda != nil && inf.Lambda.BodyMaps != nil && inf.Lambda.BodyMaps != bm && anyInfo(inf.Lambda.BodyMaps, f) {
			return true
		}
	}
	return false
}

func (l *linker) stateOf(fi *FuncInstance) *linkState {
	if st := l.fns[fi]; st != nil {
		return st
	}
	st := &linkState{vars: map[*Symbol]links{}, alias: map[*Symbol]linkPlace{}, values: map[link]links{},
		inside: map[link]linkPlace{}, yields: map[int]links{}, decls: map[*Symbol]linkDecl{}, scopes: map[linkScopeKey]*linkScope{}, lits: map[litKey]*linkBody{},
		params: map[*Symbol]int{}, stores: map[[2]link]diag.Span{}, kept: links{}, sent: links{}, runs: links{}, calls: map[link]*linkCall{}, holdState: newHoldState()}
	f := l.a.reach(fi)
	st.fn = &linkBody{name: fi.Name, fi: fi, syms: fi.ParamSyms, sig: fi.Sig.Params, body: fi.Body, bm: fi.BodyMaps, scope: &linkScope{}, state: st, facts: f, out: links{}}
	st.unsafe = f == nil || f.unsafe
	l.fns[fi] = st
	l.order = append(l.order, st)
	l.grew = true
	return st
}

func (l *linker) walk(st *linkState) {
	prev := l.a.curBM
	l.a.curBM = st.fn.bm
	defer func() { l.a.curBM = prev }()
	w := l.walkOf(st)
	for i, s := range st.fn.syms {
		if s == nil || i >= len(st.fn.sig) {
			continue
		}
		w.declare(s)
		if !st.inited {
			st.params[s] = i
			vals := links{}
			for _, k := range l.pointees(s.Type).keys() {
				vals[link{home: linkHome{kind: homeBehind, idx: i}, typ: k, dropped: k == linkDrops}] = true
			}
			st.vars[s] = vals
		}
	}
	st.inited = true
	w.stmtAt = st.fn.body.GetSpan()
	vals := w.expr(st.fn.body)
	w.returned(vals, st.fn.body.GetSpan())
	if fi := st.fn.fi; w.binds && fi.TopVar != nil {
		w.handOver(w.fit(vals, fi.TopVar.Type), st.fn.body.GetSpan(), "", howTop)
	}
}

// ----------------------------------------------------------------------------
// Types
// ----------------------------------------------------------------------------

// typ returns the number of t.
func (l *linker) typ(t types.Type) linkType {
	if t == nil {
		return linkUnknown
	}
	n, ok := l.known[t]
	if !ok {
		key := typeKey(t)
		if n, ok = l.numbers[key]; !ok {
			n = linkType(len(l.typs))
			l.numbers[key], l.typs = n, append(l.typs, t)
		}
		l.known[t] = n
	}
	return n
}

// pointees says what the references in a value refer to.
type pointees struct {
	types  map[linkType]bool
	any    bool // a closure or interface value, which hides what it holds
	code   bool
	hidden map[linkType]bool // what the fields scoped to a sibling refer to (sibling_fields.go)
	drops  bool              // it destroys values that its type doesn't show, like an arena
}

func (p *pointees) keys() []linkType {
	ks := make([]linkType, 0, len(p.types)+1)
	for k := range p.types {
		ks = append(ks, k)
	}
	if p.any {
		ks = append(ks, linkUnknown)
	} else if p.drops {
		ks = append(ks, linkDrops)
	}
	return ks
}

func (p *pointees) fits(l link) bool {
	if l.dropped {
		return p.any || p.drops
	}
	if l.kind == linkCode {
		return p.any || p.code
	}
	return p.any || l.typ == linkUnknown && len(p.types) > 0 || p.types[l.typ]
}

func (l *linker) pointees(t types.Type) *pointees {
	if t == nil {
		return &pointees{}
	}
	key := l.typ(t)
	if p := l.direct[key]; p != nil {
		return p
	}
	p := &pointees{types: map[linkType]bool{}}
	l.direct[key] = p
	l.directParts(t, p, map[linkType]bool{})
	return p
}

// leads reports whether a t can refer to something.
func (l *linker) leads(t types.Type) bool {
	p := l.pointees(t)
	return p.any || len(p.types) > 1 || len(p.types) == 1 && !p.types[linkFn]
}

// hasCode reports whether a function can be called through a t.
func (l *linker) hasCode(t types.Type) bool {
	p := l.pointees(t)
	return p.any || p.code
}

func (l *linker) directParts(t types.Type, p *pointees, seen map[linkType]bool) {
	if t == nil {
		return
	}
	if el, ok := l.a.pointee(t); ok && !ownsPointee(t) {
		p.types[l.typ(el)] = true
		return
	}
	each := func(t types.Type) bool { l.directParts(t, p, seen); return false }
	switch v := types.CollView(t).(type) {
	case *types.Interface, *types.TypeParamVar:
		p.any = true
	case *types.Func:
		p.code = true
		if v.Closure {
			p.any = true
		} else {
			p.types[linkFn] = true
			p.drops = p.drops || destroysAny(v)
		}
	case *types.Enum:
		if k := l.typ(t); !seen[k] {
			seen[k] = true
			eachPart(t, each)
		}
	case *types.Struct:
		if k := l.typ(t); !seen[k] {
			seen[k] = true
			for _, f := range v.Fields {
				if f.ScopedTo == "" {
					each(f.Type)
					continue
				}
				h := &pointees{types: map[linkType]bool{}}
				l.directParts(f.Type, h, map[linkType]bool{})
				if p.hidden == nil {
					p.hidden = map[linkType]bool{}
				}
				for _, ks := range []map[linkType]bool{h.types, h.hidden} {
					for k := range ks {
						if k != linkFn {
							p.hidden[k] = true
						}
					}
				}
			}
		}
	default:
		eachPart(t, each)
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

// nowhere reports whether nothing is known of p, not even that it is in some top-level variable or shared.
func (p linkPlace) nowhere() bool { return p.empty() && !p.top && len(p.shared) == 0 }

// sameAs reports whether p, which was made by adding to q, is no more than that.
func (p linkPlace) sameAs(q linkPlace) bool {
	return len(p.vars) == len(q.vars) && len(p.in) == len(q.in) && p.top == q.top && len(p.shared) == len(q.shared)
}

func varPlace(s *Symbol) linkPlace { return linkPlace{vars: map[*Symbol]bool{s: true}} }

// joinKeys returns the keys of a and b, neither of which it changes.
func joinKeys(a, b map[linkType]bool) map[linkType]bool {
	if len(a) == 0 {
		return b
	}
	out := maps.Clone(a)
	maps.Copy(out, b)
	return out
}

func (p linkPlace) with(q linkPlace) linkPlace {
	p.top, p.shared = p.top || q.top, joinKeys(p.shared, q.shared)
	if p.empty() {
		q.top, q.shared = p.top, p.shared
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
	return linkPlace{vars: vars, in: join(p.in, q.in), held: p.held || q.held, top: p.top, shared: p.shared}
}

// standFor makes a borrowing variable stand for a place.
func (w *linkWalk) standFor(s *Symbol, p linkPlace) {
	if s == nil || p.nowhere() || len(p.vars) == 1 && p.vars[s] {
		return
	}
	old := w.st.alias[s]
	if sum := old.with(p); !sum.sameAs(old) || sum.held != old.held {
		w.st.alias[s] = sum
		w.grew = true
	}
}

// contents returns what the values of l hold.
func (w *linkWalk) contents(l link) links {
	switch {
	case l.kind == linkArena || l.dropped:
		return nil
	case l.sib != "" && l.typ == linkUnknown:
		return links{l: true}
	case l.sib != "":
		return w.siblingLinks(l, w.typs[l.typ])
	}
	out := w.st.values[l]
	if l.kind == linkCode {
		if l.code.state == w.st && l.code.lit != nil {
			for _, c := range l.code.lit.Captures {
				out = join(out, w.load(linkPlace{vars: map[*Symbol]bool{c.OuterSym: true}}))
			}
		}
		return out
	}
	if p, ok := w.st.inside[l]; ok && !w.loading[l] {
		w.loading[l] = true // a list node can be inside another one
		in := w.load(p)
		delete(w.loading, l)
		if l.typ != linkUnknown {
			in = w.fit(in, w.typs[l.typ])
		}
		out = join(out, in)
	}
	if l.home.kind == homeVar || l.home.kind == homeNowhere {
		return out
	}
	// A value the caller knows more about.
	from := links{}
	home := linkHome{kind: homeDeep, idx: l.home.idx}
	if l.kind == linkResult {
		home = l.home
	}
	if l.typ == linkUnknown {
		from[link{kind: l.kind, home: home}] = true
	} else {
		for _, k := range w.pointees(w.typs[l.typ]).keys() {
			from[link{kind: l.kind, home: home, typ: k, dropped: k == linkDrops}] = true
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
		next := w.contents(v)
		if v.kind == linkValue && v.typ != linkUnknown {
			next = join(next, w.hiddenLinks(linkPlace{in: links{v: true}}, w.typs[v.typ]))
		}
		for c := range next {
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

// madeLink is a link for references that are made from the part `part` of the variable in its home.
type madeLink struct {
	link
	part string
}

// homes returns the links for references of type typ that are made from the part `path` of the place p. For
// stays, see link. excl is set if nothing else may use p until the block ends; the references end with it then.
func (w *linkWalk) homes(p linkPlace, typ linkType, path string, stays, excl bool) []madeLink {
	var out []madeLink
	seen := map[*Symbol]bool{}
	var add func(p linkPlace, held bool, path string)
	add = func(p linkPlace, held bool, path string) {
		var within *linkScope
		if held = held || p.held; held {
			within = w.scope
		}
		for s := range p.vars {
			if s == nil || seen[s] || s.IsTopLevel {
				continue
			}
			seen[s] = true
			i, isParam := w.st.params[s]
			l := link{typ: typ, within: within}
			switch al, ok := w.st.alias[s]; {
			case s.BindKind == BindOwned:
				l.home = linkHome{sym: s}
			case ok:
				add(al, held, "") // some part of what the variable stands for
				continue
			case isParam:
				l.home = linkHome{kind: homeArg, idx: i}
			case w.settled:
				// A closure gets it from code that isn't known.
				l.home, l.within = linkHome{kind: homeNowhere}, w.scope
			default:
				continue
			}
			out = append(out, madeLink{l, path})
		}
		for l := range p.in {
			switch l.kind {
			case linkCode:
			case linkArena:
				m := l
				m.kind, m.typ = linkValue, typ
				if held {
					m.within = w.scope
				}
				out = append(out, madeLink{m, l.sibPart()})
			default:
				m := link{home: l.home, typ: typ, via: cmp.Or(l.via, l.typ, linkAny)}
				if stays && (l.via == linkUnknown || l.stays) {
					m.stays, m.within = true, l.within
				} else {
					// The by-field rule keeps what a reference leads to as it is until the block ends.
					m.within = w.scope
				}
				out = append(out, madeLink{m, ""})
			}
		}
	}
	add(p, excl, path)
	if p.empty() && w.settled {
		out = append(out, madeLink{link{home: linkHome{kind: homeNowhere}, typ: typ, within: noScope}, ""})
	}
	return out
}

// made is homes for references that the function being walked makes.
func (w *linkWalk) made(p linkPlace, typ linkType, path string, stays, excl bool) links {
	out := links{}
	for _, m := range w.homes(p, typ, path, stays, excl) {
		out[m.link] = true
		w.madeFrom(m.link, m.part)
	}
	// What is stored in a part is stored in the whole, and the other way around.
	at := w.known(p)
	for l := range out {
		if l.sib != "" {
			continue // there is only one thing it can hold
		}
		old := w.st.inside[l]
		if sum := old.with(at); !sum.sameAs(old) {
			w.st.inside[l] = sum
			w.grew = true
		}
	}
	return out
}

// ----------------------------------------------------------------------------
// Stores
// ----------------------------------------------------------------------------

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
		if !v.dropped && w.dropFollows(typ, v) {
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

// ----------------------------------------------------------------------------
// Destruction
// ----------------------------------------------------------------------------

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

// ----------------------------------------------------------------------------
// Places
// ----------------------------------------------------------------------------

// follow returns the values that the references in p refer to, for a reference of type t.
func (w *linkWalk) follow(vals links, elem types.Type) linkPlace {
	key := w.typ(elem)
	in := links{}
	for v := range vals {
		if v.kind != linkCode && !v.dropped && (v.typ == key || v.typ == linkUnknown) {
			in[v] = true
		}
	}
	return linkPlace{in: in}
}

// steps returns what the pointers in e lead to, where p is the place of e itself.
func (w *linkWalk) steps(e ast.Expr, p linkPlace, steps []*PointerType) linkPlace {
	for i, s := range steps {
		switch {
		case ownsPointee(s.Type):
			// It lives in p, or is shared with others that keep it for at least as long.
			p.shared = joinKeys(p.shared, map[linkType]bool{w.typ(s.Elem): true})
		case i > 0:
			p = w.follow(w.load(p), s.Elem)
		default:
			p = w.follow(w.valuesAt(e, p), s.Elem)
		}
	}
	return p
}

// ownsPointee reports whether what t, a pointer type, points at lives for as long as the pointer does because
// of what the type does, as for a reference-counted one. A `scoped` type refers to something that others own.
func ownsPointee(t types.Type) bool {
	switch v := types.UnwrapDistinct(t).(type) {
	case *types.Struct:
		return !v.Borrowing
	case *types.Enum:
		return !v.Borrowing
	}
	return false
}

// place returns where the value of e is, which is nowhere for a new value.
func (w *linkWalk) place(e ast.Expr) linkPlace {
	inf := w.info(e)
	p := w.ownPlace(e)
	if inf.through() && !inf.Pointer.Raw {
		return w.steps(e, p, inf.Pointer.Steps)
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
		return w.steps(e, w.ownPlace(e), inf.Pointer.Steps)
	}
	return w.place(e)
}

func (w *linkWalk) ownPlace(e ast.Expr) linkPlace {
	inf := w.info(e)
	switch v := e.(type) {
	case *ast.IdentExpr:
		if s := inf.Sym; s != nil && s.FuncInst == nil && s.GenFunc == nil && s.ExternFn == nil {
			if s.IsTopLevel {
				return linkPlace{top: true}
			}
			return linkPlace{vars: map[*Symbol]bool{s: true}}
		}
	case *ast.UnsafeExpr:
		return w.place(v.Expr)
	case *ast.ComptimeExpr:
		return w.place(v.Expr)
	case *ast.UnaryExpr:
		if inf.RefCall != nil {
			return w.place(inf.RefCall)
		}
		switch v.Op {
		case token.Amp, token.KwOwn:
			return w.place(v.Operand)
		case token.Star:
			op := unwrapExprWrappers(v.Operand)
			oi := w.info(op)
			if oi.Pointer != nil {
				return w.steps(op, w.ownPlace(op), oi.Pointer.Steps)
			}
			return w.place(v.Operand) // a raw pointer: up to the unsafe code
		}
	case *ast.MemberExpr:
		if inf.EnumVariant != nil || inf.EnumType != nil || inf.Sym != nil && inf.Sym.IsTopLevel {
			return linkPlace{top: inf.Sym != nil && inf.Sym.FuncInst == nil}
		}
		return w.member(v)
	case *ast.IndexExpr:
		switch {
		case inf.changesPlace():
			return w.place(inf.IndexCall).with(w.base(v.Base))
		case inf.IndexPlace:
			return w.place(inf.IndexCall)
		case inf.IndexCall == nil:
			return w.base(v.Base)
		}
	case *ast.SliceExpr:
		return w.base(v.Base)
	case *ast.CallExpr:
		if inf.Loan {
			var p linkPlace
			for _, s := range w.a.callSources(v, inf, func() types.Type { return w.info(w.a.resolvedCallee(v)).OwnType() }) {
				p = p.with(w.base(s.arg))
			}
			return p
		}
		if inf.MethodRecv != nil && (isProjectionBuiltin(inf.BuiltinName) || isRawPtr(inf.Type)) {
			return w.member(v)
		}
	}
	return linkPlace{}
}

// ----------------------------------------------------------------------------
// Calls
// ----------------------------------------------------------------------------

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
			out = join(out, w.substituteAll(st, boundOnly(in.handed(in.fit(st.fn.out, ret))), args, nil))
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
		args = w.withBound(args)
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
