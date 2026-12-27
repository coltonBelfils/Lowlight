package sema

import (
	"cmp"
	"slices"

	"lowlight/internal/ast"
	"lowlight/internal/diag"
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
