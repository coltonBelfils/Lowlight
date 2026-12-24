package sema

import (
	"fmt"
	"slices"

	"lowlight/internal/ast"
	"lowlight/internal/diag"
	"lowlight/internal/types"
)

// Values that only their own thread may destroy (§21.3).
//
// An arena is Sendable whatever is in it, because its type doesn't say. For most values that is fine: what
// isn't Sendable can't be reached from the other thread, since a `Ref[T]` can't go there. But whoever destroys
// the arena also runs the destructors of the values in it, and one that uses a raw pointer or a counter
// without a lock has to run on the thread that made the value.
//
// The links (links.go) follow such values as they follow references: a link of kind linkBound says that
// something holds a value of type typ that only the thread that put it there may destroy. It starts where a
// function with `unsafe` gets a value to store out of sight, as in `Arena.alloc`. handOver reports it where
// the value could go to another thread.

// boundDrops is what the pass knows about types.
type boundDrops struct {
	defaults map[*types.Struct][]*FuncInstance // the default values of fields
	drops    map[string]bool                   // the types with a destructor
	in       map[string]links                  // see boundIn
	handles  map[string][]types.Type           // see threadHandles
}

// unsendable returns what in t may not go to another thread, or nil. References don't count: other checks make
// sure that no destructor follows one to something that is gone.
func (a *Analyzer) unsendable(t types.Type) *types.Missing {
	return types.MissingPropBut(t, types.PropSendable, func(t types.Type) bool {
		_, ok := a.pointee(t)
		return ok && !ownsPointee(t)
	})
}

// mayHideDrops reports whether a type of the program's own can hold values of any type, with functions that
// destroy them. Those of std need references.
func (a *Analyzer) mayHideDrops() bool {
	return slices.ContainsFunc(a.Prog.Structs, func(st *types.Struct) bool {
		mod := a.Prog.StructMods[st]
		return mod != nil && mod.Pkg != nil && !mod.Pkg.IsStd && slices.ContainsFunc(st.Fields, func(f types.StructField) bool { return destroysAny(f.Type) })
	})
}

// findBoundDrops reports whether the program has destructors that may only run on the thread of their value.
func (l *linker) findBoundDrops() bool {
	l.bound = boundDrops{drops: map[string]bool{}, in: map[string]links{}, handles: map[string][]types.Type{}}
	l.bound.defaults = map[*types.Struct][]*FuncInstance{}
	any := false
	for _, fi := range l.a.bodies() {
		if fi.DefaultOf != nil {
			l.bound.defaults[fi.DefaultOf] = append(l.bound.defaults[fi.DefaultOf], fi)
		}
		if fi.IsDrop && fi.RecvType != nil {
			l.bound.drops[typeKey(fi.RecvType)] = true
			any = any || l.a.unsendable(fi.RecvType) != nil
		}
	}
	return any
}

// boundIn returns a link for each type in t whose destructor may only run on the thread that made the value.
// A part that is Sendable takes care of what is in it.
func (l *linker) boundIn(t types.Type) links {
	if t == nil || isPlain(t) {
		return nil
	}
	key := typeKey(t)
	if out, ok := l.bound.in[key]; ok {
		return out
	}
	var out links
	seen := map[string]bool{}
	var add func(ts ...types.Type)
	add = func(ts ...types.Type) {
		for _, t := range ts {
			if t == nil || seen[typeKey(t)] {
				continue
			}
			k := typeKey(t)
			seen[k] = true
			if isPlain(t) || l.a.unsendable(t) == nil {
				continue
			}
			if l.bound.drops[k] {
				l.typs[k] = t
				if out == nil {
					out = links{}
				}
				out[link{kind: linkBound, home: linkHome{kind: homeNowhere}, typ: k, dropped: true}] = true
			}
			add(l.a.ownParts(t)...)
		}
	}
	add(t)
	l.bound.in[key] = out
	return out
}

// ownParts returns the types of the values that a t holds itself.
func (a *Analyzer) ownParts(t types.Type) []types.Type {
	switch v := types.CollView(t).(type) {
	case *types.Optional:
		return []types.Type{v.Elem}
	case *types.Vector:
		return []types.Type{v.Elem}
	case *types.StackArray:
		return []types.Type{v.Elem}
	case *types.Ptr:
		return []types.Type{v.Elem}
	case *types.Set:
		return []types.Type{v.Elem}
	case *types.Map:
		return []types.Type{v.Key, v.Value}
	case *types.Tuple:
		return v.Elems
	case *types.Distinct:
		return []types.Type{v.Base}
	}
	var out []types.Type
	switch v := types.CollView(t).(type) {
	case *types.Enum:
		for _, vr := range v.Variants {
			out = append(out, vr.Payload)
		}
	case *types.Struct:
		for _, f := range v.Fields {
			out = append(out, f.Type)
		}
	case *types.Interface:
		for _, vt := range a.behind(v) {
			out = append(out, vt.Concrete)
		}
	case *types.Func:
		for _, li := range a.lambdasLike(v) {
			for _, c := range li.Captures {
				if !c.Borrowed {
					out = append(out, c.Type)
				}
			}
		}
	}
	return out
}

// boundDefaults returns the links for what the defaults of the fields that v leaves out hold.
func (w *linkWalk) boundDefaults(v *ast.StructLit, st *types.Struct) links {
	if !w.binds {
		return nil
	}
	var out links
	for _, fi := range w.bound.defaults[st] {
		if !slices.ContainsFunc(v.Fields, func(f ast.StructFieldInit) bool { return st.Name+"."+f.Name == fi.Name }) {
			out = join(out, w.putHere(boundOnly(w.stateOf(fi).fn.out)))
		}
	}
	return out
}

// withBound adds to args the links for what they give away and is stored out of sight.
func (w *linkWalk) withBound(args []linkArg) []linkArg {
	cloned := false
	for i, a := range args {
		var ls links
		if a.par.Mode == types.ModeOwn {
			ls = w.boundIn(a.par.Type)
		}
		if f, ok := a.par.Type.(*types.Func); ok {
			ls = join(ls, w.boundIn(f.Ret)) // it can store what the closure returns
		}
		if ls = w.putHere(ls); len(ls) > 0 {
			if !cloned {
				args, cloned = append([]linkArg(nil), args...), true
			}
			args[i].vals = join(a.vals, ls)
		}
	}
	return args
}

// fromArg reports whether the callers know what v is.
func fromArg(v link) bool {
	return v.kind != linkCode && v.home.kind != homeVar && v.home.kind != homeNowhere
}

// putHere returns the links in ls, which are all of kind linkBound, for values that the code being walked
// stores somewhere.
func (w *linkWalk) putHere(ls links) links {
	if len(ls) == 0 || w.body.lit == nil {
		return ls
	}
	out := links{}
	for v := range ls {
		v.code = w.body
		out[v] = true
	}
	return out
}

// runsHere notes that the closures in fns are called by the function being walked itself. Those that only
// other threads call destroy what they made on the same thread.
func (w *linkWalk) runsHere(fns links) {
	if w.body.lit != nil && !w.body.here {
		return
	}
	for f := range fns {
		switch {
		case f.kind == linkCode:
			if f.code.lit != nil && !f.code.here {
				f.code.here = true
				w.grew = true
			}
		case fromArg(f) && !f.dropped && !w.st.runs[f]:
			w.st.runs[f] = true
			w.grew = true
		}
	}
}

// handed returns what matters if vals go to another thread: the values that this one has to destroy, and what
// the callers know about the arguments.
func (w *linkWalk) handed(vals links) links {
	out, seen := links{}, links{}
	// from is a closure that takes along what vals are in. It may then also hold what it puts there itself.
	var add func(vals links, from *linkBody)
	add = func(vals links, from *linkBody) {
		for v := range vals {
			if v.kind == linkBound {
				if from == nil || v.code == nil || !v.code.scope.inBody(from) {
					out[v] = true
				}
				continue
			}
			if fromArg(v) && (v.dropped || v.typ == "" || v.typ == linkFn) {
				out[v] = true
				continue // the callers look at what is in it
			}
			if seen[v] || v.dropped {
				continue
			}
			seen[v] = true
			switch code := v.code; {
			case v.kind != linkCode:
				add(w.contents(v), nil)
			case code.fi != nil:
				add(boundOnly(w.fit(code.out, code.fi.Sig.Ret)), nil)
			case code.state != w.st:
				add(w.st.values[v], nil)
			default:
				for _, c := range code.lit.Captures {
					from := code
					if c.Borrowed || code.here {
						from = nil
					}
					add(w.load(varPlace(c.OuterSym)), from)
				}
				add(boundOnly(w.fit(code.out, code.lit.Sig.Ret)), nil)
			}
		}
	}
	add(vals, nil)
	return out
}

func boundOnly(vals links) links {
	out := links{}
	for v := range vals {
		if v.kind == linkBound {
			out[v] = true
		}
	}
	return out
}

// bring notes what the closure code, which the function of st made, holds, as the caller sees it.
func (w *linkWalk) bring(st *linkState, code link, args []linkArg, results map[linkHome]links) {
	if code.code == nil || code.code.lit == nil || st == w.st {
		return
	}
	in := &linkWalk{linker: w.linker, st: st, body: st.fn, bm: st.fn.bm, scope: st.fn.scope}
	set := w.st.values[code]
	for v := range in.handed(links{code: true}) {
		w.addTo(&set, w.substitute(st, v, args, results))
	}
	w.st.values[code] = set
}

// handOver checks vals, which may go to another thread.
func (w *linkWalk) handOver(vals links, span diag.Span, via, how string) {
	if len(vals) == 0 || !w.binds {
		return
	}
	for v := range w.handed(vals) {
		if v.kind != linkBound {
			if !w.st.sent[v] {
				w.st.sent[v] = true
				w.grew = true
			}
			continue
		}
		if !w.report || w.unsafe > 0 {
			continue
		}
		what, t := "this", w.typs[v.typ]
		if via != "" {
			what = fmt.Sprintf("%q", via)
		}
		why := ""
		if m := w.a.unsendable(t); m != nil {
			if why = whyMissing(t, types.PropSendable, m); why != "" {
				why = ": " + why
			}
		}
		w.errs = append(w.errs, linkError{loose: how == howStored, rank: 1, Diagnostic: diag.Diagnostic{Severity: diag.Error, Span: span, Full: span,
			Message: fmt.Sprintf("%s %s, but it can hold a value of type %s, which only the thread that made it may destroy", what, how, t),
			Hint:    fmt.Sprintf("%s has a `drop` and isn't Sendable%s. Keep such values in an arena that stays on this thread", t, why)}})
	}
}

const (
	howSent   = "hands a value to another thread"
	howStored = "stores a value where other threads can get at it"
	howTop    = "stores a value in a top-level variable, which any thread can use"
)

// runsAway reports whether a function of std that has a parameter of type t runs closures in it on other
// threads.
func runsAway(t types.Type) bool { return anyPart(t, map[types.Type]bool{}, isSentClosure) }

// handOverArgs checks the arguments of a call of code that isn't known. It may run a closure that says so in
// its type on another thread, with any of the other arguments.
func (w *linkWalk) handOverArgs(args []linkArg, span diag.Span, name string) {
	for i, a := range args {
		if a.par.Type == nil || a.par.Opaque || !runsAway(a.par.Type) {
			continue
		}
		w.handOver(a.vals, span, name, howSent)
		f, ok := a.par.Type.(*types.Func)
		if !ok {
			continue
		}
		for _, p := range f.Params {
			if in := w.pointees(p.Type); !in.drops && !in.any {
				continue
			}
			for k, b := range args {
				if k != i {
					w.handOver(b.vals, span, name, howSent)
				}
			}
			break
		}
	}
}

// threadHandles returns the parts of t that are handles to something that several threads share, such as a
// channel's `Sender`: a type that says it is Sendable, and has a raw pointer to something with a `raw.Cell` of
// its own (a lock or a counter), or can be copied.
func (l *linker) threadHandles(t types.Type) []types.Type {
	if t == nil {
		return nil
	}
	key := typeKey(t)
	if out, ok := l.bound.handles[key]; ok {
		return out
	}
	var out []types.Type
	seen := map[string]bool{}
	var add func(t, claims types.Type)
	add = func(t, claims types.Type) {
		if t == nil || seen[typeKey(t)] {
			return
		}
		seen[typeKey(t)] = true
		if _, ok := l.a.pointee(t); ok && !ownsPointee(t) {
			return
		}
		st, ok := types.CollView(t).(*types.Struct)
		if !ok {
			switch types.CollView(t).(type) {
			case *types.Interface, *types.Func:
			default:
				for _, p := range l.a.ownParts(t) {
					add(p, claims)
				}
			}
			return
		}
		if len(st.Claims) > 0 && types.HasProp(t, types.PropSendable) {
			claims = t
		}
		for _, f := range st.Fields {
			if p, ok := f.Type.(*types.Ptr); ok && st.Lang != "raw_cell" && claims != nil && (isPlain(claims) || hasOwnCell(p.Elem, st.TypeArgs)) {
				out = append(out, claims)
				return
			}
			add(f.Type, claims)
		}
	}
	add(t, nil)
	l.bound.handles[key] = out
	return out
}

// hasOwnCell reports whether t has a `raw.Cell` in it that isn't in one of the types args.
func hasOwnCell(t types.Type, args []types.Type) bool {
	seen := map[types.Type]bool{}
	for _, a := range args {
		seen[a] = true
	}
	return anyPart(t, seen, func(t types.Type) bool {
		st, ok := t.(*types.Struct)
		return ok && st.Lang == "raw_cell"
	})
}

// storeShared checks vals, which are stored in a value of type t, in case other threads can get at them there.
func (w *linkWalk) storeShared(t types.Type, vals links, span diag.Span, via string) {
	if !w.binds || len(vals) == 0 {
		return
	}
	for _, h := range w.threadHandles(t) {
		w.handOver(w.fit(vals, h), span, via, howStored)
	}
}
