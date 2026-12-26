package sema

import (
	"slices"
	"strings"

	"lowlight/internal/ast"
	"lowlight/internal/token"
	"lowlight/internal/types"
)

// Places reached through references, for the by-field rule (field_rule.go).
//
// Two references may point at the same value, so what matters about `a.kids` is not the variable `a`
// but that it is the field `kids` of some Node. A fieldPlace says that: the type of the value the last
// reference points at, and the steps from there.

type placeBase int

const (
	baseOwned placeBase = iota // a local variable or temporary: no reference points into it
	baseRef                    // reached through a reference
	baseParam                  // in a borrowed parameter, which may be what a reference points at
)

// fieldPlace is a place `steps` away from a value of type typs[0]. typs[i+1] is the type after steps[i].
type fieldPlace struct {
	base  placeBase
	param *Symbol // for baseParam
	steps []string
	typs  []types.Type
	// from holds the reads and borrows the place was reached through, such as the loop whose
	// variable it starts with. Changing it doesn't conflict with those.
	from []*fieldHold
	// others are the places that the value may be in instead, when a function borrowed it from one of
	// several arguments, or from behind a reference in one. See all.
	others []fieldPlace
	// shell means only the list, optional or enum here, not the values in it: a reference to one of
	// those stays good while they change, but not while elements are added or it gets a new value.
	shell bool
	cut   bool // it was shortened, see after
	// ref is the reference that it starts from, for messages. In a place from another function it means nothing.
	ref ast.Expr
}

func newPlace(base placeBase, t types.Type) fieldPlace {
	return fieldPlace{base: base, typs: []types.Type{t}}
}

// placeAt returns the place of type t that the reference ref points at.
func placeAt(ref ast.Expr, t types.Type) fieldPlace {
	p := newPlace(baseRef, t)
	p.ref = ref
	return p
}

func (p fieldPlace) root() types.Type { return p.typs[0] }
func (p fieldPlace) typ() types.Type  { return p.typs[len(p.typs)-1] }

func (p fieldPlace) step(name string, t types.Type) fieldPlace {
	p.steps = append(p.steps[:len(p.steps):len(p.steps)], name)
	p.typs = append(p.typs[:len(p.typs):len(p.typs)], t)
	if len(p.others) > 0 {
		others := make([]fieldPlace, len(p.others))
		for i, q := range p.others {
			others[i] = q.step(name, t)
		}
		p.others = others
	}
	return p
}

// all returns every place that p may stand for, each on its own.
func (p fieldPlace) all() []fieldPlace {
	if len(p.typs) == 0 {
		return nil
	}
	out := append([]fieldPlace{p}, p.others...)
	for i := range out {
		out[i].others = nil
		out[i].from = p.from
	}
	return out
}

// after returns q, a place in a value of p's type, as a place starting where p starts.
func (p fieldPlace) after(q fieldPlace) fieldPlace {
	for i, s := range q.steps {
		p = p.step(s, q.typs[i+1])
	}
	p.shell, p.cut = q.shell, p.cut || q.cut
	// In a recursive type a path can go on forever. Where it comes back to a type it has passed, it
	// ends: that place contains the rest.
	for j := range p.typs {
		for i := range j {
			if sameType(p.typs[i], p.typs[j]) {
				p.steps, p.typs = p.steps[:j], p.typs[:j+1]
				p.shell, p.cut = false, true
				return p
			}
		}
	}
	return p
}

// upToUnstable returns the longest part of p whose address doesn't move when the values around it
// change: a list's elements and an optional's or enum's payload may move or disappear. ok is false
// if that is all of p.
func (p fieldPlace) upToUnstable() (fieldPlace, bool) {
	for i, s := range p.steps {
		if s == "[]" || s == "?" || s == "*" {
			p.steps, p.typs = p.steps[:i], p.typs[:i+1]
			return p, true
		}
	}
	return p, false
}

// shells returns the containers whose changes can move or destroy the value at p.
func (p fieldPlace) shells() []fieldPlace {
	var out []fieldPlace
	for i, s := range p.steps {
		if _, inline := p.typs[i].(*types.StackArray); s == "?" || s == "*" || s == "[]" && !inline {
			c := p
			c.steps, c.typs, c.others, c.shell = p.steps[:i], p.typs[:i+1], nil, true
			out = append(out, c)
		}
	}
	return out
}

// along returns the part of p that path (see placePath) leads to, as far as it goes along fields.
func (p fieldPlace) along(path string) fieldPlace {
	for _, name := range splitPath(path) {
		st, ok := types.UnwrapDistinct(p.typ()).(*types.Struct)
		if !ok {
			break
		}
		f, _ := st.FieldByName(name)
		if f == nil {
			break
		}
		p = p.step(f.Name, f.Type)
	}
	return p
}

func (p fieldPlace) key() string {
	k := typeKey(p.root()) + "|" + strings.Join(p.steps, ".")
	if p.param != nil {
		k = p.param.Name + "|" + k
	}
	if p.shell {
		k += "|shell"
	}
	return k
}

// placeName names p for messages: `Node.kids`.
func (a *Analyzer) placeName(p fieldPlace) string {
	var b strings.Builder
	b.WriteString(p.root().String())
	for i, s := range p.steps {
		if st, ok := types.Rep(p.typs[i]).(*types.Struct); ok && (st.Lang != "" || !IsExported(s) || a.isStdStructTemplate(st, a.Prog.GenStructList)) {
			break // how a list or another library type stores its values is of no interest
		}
		switch s {
		case "[]", "?", "*":
		default:
			b.WriteString("." + s)
		}
	}
	return b.String()
}

func typeKey(t types.Type) string {
	if t == nil {
		return ""
	}
	return t.Mangled()
}

func sameType(a, b types.Type) bool {
	return a == b || a != nil && b != nil && typeKey(a) == typeKey(b)
}

// sameRoot reports whether p and q overlap if they start at the same value.
func (p fieldPlace) sameRoot(q fieldPlace) bool {
	return sameType(p.root(), q.root()) && p.stepsOverlap(q, 0, 0)
}

// stepsOverlap compares the steps of p from i on with those of q from j on.
func (p fieldPlace) stepsOverlap(q fieldPlace, i, j int) bool {
	a, b := p.steps[i:], q.steps[j:]
	if !pathsOverlap(a, b) {
		return false
	}
	if q.shell {
		p, q, a, b = q, p, b, a
	}
	if !p.shell || q.shell || p.cut || q.cut || len(b) <= len(a) {
		return true
	}
	next := b[len(a)]
	return next != "[]" && next != "?" && next != "*"
}

// placesOverlap reports whether p and q can be the same memory, or one can be inside the other. If one is a
// shell, it reports whether changing the other can change that shell.
func (a *Analyzer) placesOverlap(p, q fieldPlace) bool {
	return a.reaches(p, q) || a.reaches(q, p)
}

// reaches reports whether q can start somewhere on p's path, or inside p.
func (a *Analyzer) reaches(p, q fieldPlace) bool {
	for i, t := range p.typs {
		if sameType(t, q.root()) && p.stepsOverlap(q, i, 0) {
			return true
		}
	}
	return !(p.shell && !q.cut) && a.holdsByValue(p.typ(), q.root())
}

// placesBehind returns the places of a t that a value of type from leads to through the references in it.
func (a *Analyzer) placesBehind(from, t types.Type) []fieldPlace {
	k := [2]string{typeKey(from), typeKey(t)}
	if ps, ok := a.behindRefs[k]; ok {
		return ps
	}
	in := t
	if o, ok := t.(*types.Optional); ok {
		in = o.Elem // a function can lend a value as an optional
	}
	var out []fieldPlace
	seen := map[types.Type]bool{}
	var visit func(types.Type) bool
	visit = func(u types.Type) bool {
		if ifc, ok := u.(*types.Interface); ok {
			seen[u] = true
			for _, vt := range a.behind(ifc) {
				anyPart(vt.Concrete, seen, visit)
			}
		} else if el, ok := a.pointee(u); ok && (sameType(el, in) || a.holdsByValue(el, in)) {
			out = append(out, newPlace(baseRef, el).step("*", t))
		}
		return false
	}
	anyPart(from, seen, visit)
	if a.behindRefs == nil {
		a.behindRefs = map[[2]string][]fieldPlace{}
	}
	a.behindRefs[k] = out
	return out
}

// spares reports whether changing p can't affect held, a value that a function lent from an unknown part
// of its source. Replacing a plain value frees nothing, so p has to be in held or the other way around,
// and the types say whether it can be.
func (a *Analyzer) spares(p, held fieldPlace) bool {
	if !slices.Contains(held.steps, "*") || p.base == baseOwned || !isPlain(p.typ()) {
		return false
	}
	t := held.typ()
	return !slices.ContainsFunc(p.typs, func(u types.Type) bool { return sameType(t, u) }) &&
		!a.holdsByValue(t, p.root()) && !a.holdsByValue(p.typ(), t)
}

// holdsByValue reports whether a value of type t can contain one of type u. What t only refers to
// doesn't count. A raw pointer does: std's containers own what theirs point at. So does a closure, which
// may own what any closure of its type captured.
func (a *Analyzer) holdsByValue(t, u types.Type) bool {
	k := [2]string{typeKey(t), typeKey(u)}
	if r, ok := a.byValue[k]; ok {
		return r
	}
	seen := map[string]bool{}
	var has func(t types.Type) bool
	any := func(ts ...types.Type) bool {
		for _, t := range ts {
			if t != nil && (sameType(t, u) || has(t)) {
				return true
			}
		}
		return false
	}
	has = func(t types.Type) bool {
		if t == nil || seen[typeKey(t)] {
			return false
		}
		if _, ok := a.pointee(t); ok {
			return false
		}
		seen[typeKey(t)] = true
		switch v := types.CollView(t).(type) {
		case *types.Optional:
			return any(v.Elem)
		case *types.Vector:
			return any(v.Elem)
		case *types.StackArray:
			return any(v.Elem)
		case *types.Ptr:
			return any(v.Elem)
		case *types.Set:
			return any(v.Elem)
		case *types.Map:
			return any(v.Key, v.Value)
		case *types.Tuple:
			return any(v.Elems...)
		case *types.Distinct:
			return any(v.Base)
		case *types.Enum:
			for _, vr := range v.Variants {
				if any(vr.Payload) {
					return true
				}
			}
		case *types.Struct:
			for _, f := range v.Fields {
				if any(f.Type) {
					return true
				}
			}
		case *types.Interface:
			for _, vt := range a.behind(v) {
				if any(vt.Concrete) {
					return true
				}
			}
		case *types.Func:
			for _, li := range a.lambdasLike(v) {
				for _, c := range li.Captures {
					if !c.Borrowed && any(c.Type) {
						return true
					}
				}
			}
		}
		return false
	}
	r := has(t)
	if a.byValue == nil {
		a.byValue = map[[2]string]bool{}
	}
	a.byValue[k] = r
	return r
}

// lambdasLike returns the closures of type f, which only a closure type can hold.
func (a *Analyzer) lambdasLike(f *types.Func) []*LambdaInfo {
	if !f.Closure {
		return nil
	}
	if a.lambdas == nil {
		a.lambdas = map[string][]*LambdaInfo{}
		for _, li := range a.Prog.Lambdas {
			if len(li.Captures) > 0 {
				k := closureKey(li.Sig)
				a.lambdas[k] = append(a.lambdas[k], li)
			}
		}
	}
	return a.lambdas[closureKey(f)]
}

// place returns the place e names; ok is false if e is a new value.
func (w *fieldWalker) place(e ast.Expr) (p fieldPlace, ok bool) {
	inf := w.info(e)
	if inf.through() {
		return placeAt(e, inf.Pointer.Elem()), true
	}
	switch v := e.(type) {
	case *ast.IdentExpr:
		return w.symPlace(inf.Sym, inf.Type)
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
			if t, ok := w.a.pointee(w.info(unwrapExprWrappers(v.Operand)).OwnType()); ok {
				return placeAt(v.Operand, t), true
			}
			return newPlace(baseOwned, inf.Type), true // through a raw pointer: up to the unsafe code
		}
	case *ast.MemberExpr:
		if inf.EnumVariant != nil || inf.EnumType != nil || inf.Sym != nil && inf.Sym.IsTopLevel {
			return p, false
		}
		base := w.a.resolvedMemberBase(v)
		p, ok = w.basePlace(base)
		if !ok {
			return p, false
		}
		return p.member(v, inf), true
	case *ast.IndexExpr:
		if inf.IndexPlace {
			return w.resultPlace(inf.IndexCall, inf.OwnType())
		}
		if inf.IndexCall != nil {
			return p, false
		}
		p, ok = w.basePlace(v.Base)
		if !ok {
			return p, false
		}
		return p.step("[]", inf.Type), true
	case *ast.SliceExpr:
		return w.basePlace(v.Base)
	case *ast.CallExpr:
		if inf.RefSlice {
			return p, false
		}
		if inf.MethodRecv != nil && isProjectionBuiltin(inf.BuiltinName) {
			p, ok = w.basePlace(inf.MethodRecv)
			if !ok {
				return p, false
			}
			return p.step("*", inf.Type), true
		}
		return w.resultPlace(v, inf.Type)
	}
	return p, false
}

// basePlace is place for an expression whose value is used through `.`, `[]` or a loop: a reference
// stands for what it points at, and an optional for what is in it.
func (w *fieldWalker) basePlace(e ast.Expr) (fieldPlace, bool) {
	t := w.info(e).Type
	p, ok := w.place(e)
	if ok {
		t = p.typ()
	}
	if o, isOpt := t.(*types.Optional); isOpt {
		t = o.Elem
		if ok {
			p = p.step("?", t)
		}
	}
	if el, isRef := w.a.pointee(t); isRef {
		return placeAt(e, el), true
	}
	return p, ok
}

// symPlace returns the place a variable stands for.
func (w *fieldWalker) symPlace(sym *Symbol, t types.Type) (fieldPlace, bool) {
	if sym == nil || sym.FuncInst != nil || sym.GenFunc != nil || sym.ExternFn != nil {
		return fieldPlace{}, false
	}
	if sym.Type != nil {
		t = sym.Type
	}
	if p, ok := w.names[sym]; ok {
		return p, true
	}
	if m, ok := w.params[sym]; ok && m.Mode != types.ModeOwn {
		p := newPlace(baseParam, t)
		p.param = sym
		return p, true
	}
	return newPlace(baseOwned, t), true
}

// member returns the field or tuple element of p that m names.
func (p fieldPlace) member(m *ast.MemberExpr, inf *ExprInfo) fieldPlace {
	name, t := m.Member, inf.Type
	if inf.ResolvedField != "" {
		name = inf.ResolvedField
	}
	if st, ok := types.UnwrapDistinct(p.typ()).(*types.Struct); ok {
		f, _ := st.FieldByName(name)
		if f == nil {
			f, _ = st.FieldByName(name + "?")
		}
		if f != nil {
			name, t = f.Name, f.Type
		}
	}
	return p.step(name, t)
}
