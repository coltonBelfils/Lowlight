package sema

import (
	"fmt"
	"slices"
	"strings"

	"lowlight/internal/ast"
	"lowlight/internal/diag"
	"lowlight/internal/token"
	"lowlight/internal/types"
)

// Fields scoped to a sibling (§7.6).
//
//	define Stack[T] struct [
//		arena: Arena,
//		head?: scoped(arena) ?Ref[_Node[T]],
//	]
//
// `head?` holds references to what is in the memory of `arena`, and nothing else that is scoped. That
// memory stays where it is when a Stack moves, which the type of `arena` promises
// (`@unsafe_guarantee(Stable)`), so a Stack goes anywhere, like a struct without references.
//
// For the borrow checker and the by-field rule, `s.head?` is like the `scoped` result of a method of
// `s.arena`. ExprInfo.SiblingCall is a call that stands for that. The links (links.go) check what is stored:
//
//   - in `s.head?`, and in a value in the memory of `s.arena`, only references into the memory of `s.arena`
//     of the same s;
//   - to know that it is the same s, s has to be a variable or parameter, or a field of one.
//
// So nothing outside a Stack can see that there are references in it, and typeMayHoldArenaRef and the
// like leave such fields out. `s.arena` can't change on its own (checkSiblingOwner).

// siblingType returns the type of the field f of td without its `scoped(...)`, and the field that names.
func (a *Analyzer) siblingType(td *ast.StructDecl, f ast.StructField) (ast.TypeExpr, string) {
	st, ok := f.Type.(*ast.ScopedType)
	if !ok {
		return f.Type, ""
	}
	owners, seen := []string{}, false
	for _, o := range td.Fields {
		if seen = seen || o.Name == f.Name; !seen {
			owners = append(owners, o.Name)
		}
	}
	example := "arena"
	if len(owners) > 0 {
		example = owners[0]
	}
	switch {
	case len(st.Sources) == 0:
		a.Rep.ErrorWithHint(st.Span, fmt.Sprintf("this doesn't say which field %q borrows from", f.Name),
			fmt.Sprintf("name a field before it: `%s: scoped(%s) ...`", f.Name, example))
	case len(st.Sources) > 1:
		a.Rep.Errorf(st.Sources[1].Span, "a field can be scoped to one other field, not to several")
	default:
		name := st.Sources[0].Name
		for _, o := range owners {
			if o == name {
				return st.Elem, name
			}
		}
		for _, o := range td.Fields {
			if o.Name == name {
				a.Rep.ErrorWithHint(st.Sources[0].Span, fmt.Sprintf("%q has to come before %q, which refers to something in it", name, f.Name),
					"fields are destroyed in reverse order")
				return st.Elem, ""
			}
		}
		a.Rep.Errorf(st.Sources[0].Span, "struct %s has no field %q", td.Name, name)
	}
	return st.Elem, ""
}

// checkSiblingFields checks the fields scoped to another one in every struct that an earlier call didn't check.
func (a *Analyzer) checkSiblingFields() {
	for ; a.siblingsChecked < len(a.Prog.Structs); a.siblingsChecked++ {
		st := a.Prog.Structs[a.siblingsChecked]
		decl := a.Prog.StructDecls[st]
		for i := range st.Fields {
			f := &st.Fields[i]
			if f.ScopedTo == "" || decl == nil || i >= len(decl.Fields) {
				continue
			}
			at := decl.Fields[i].Type.(*ast.ScopedType)
			for _, attr := range decl.Attributes {
				if attr.Name == "derive" && attr.HasArg("Copyable") && typeMayHoldArenaRef(f.Type) {
					a.Rep.ErrorWithHint(attr.Span, fmt.Sprintf("cannot derive Copyable for %s: %q of the copy would still refer to something in the original", st.Name, f.Name),
						"write a `copy` method that makes the values again")
				}
			}
			if o, _ := st.FieldByName(f.ScopedTo); o == nil {
				continue
			} else if s, ok := o.Type.(*types.Struct); !ok || !claims(s, "Stable") {
				a.Rep.ErrorWithHint(at.Sources[0].Span, fmt.Sprintf("%q can't be scoped to %q: a %s doesn't promise that what it lends stays where it is when it moves", f.Name, o.Name, o.Type),
					"only a type marked `@unsafe_guarantee(Stable)`, such as `Arena`, does")
			}
			if typeMayHoldArenaRef(f.Type) && !a.onlyRefs(f.Type) {
				a.Rep.ErrorWithHint(at.Elem.GetSpan(), fmt.Sprintf("a field scoped to another one can hold only references that are followed, but a %s can hide what it borrows", f.Type),
					"use `Ref[T]`s, or types made of them, without closures and interface values")
			}
		}
	}
}

// checkStableDecl checks a type marked `@unsafe_guarantee(Stable)`.
func (a *Analyzer) checkStableDecl(at ast.Attribute, t types.Type) {
	if t == nil || t == types.TypeInvalid {
		return
	}
	st, ok := t.(*types.Struct)
	if !ok {
		a.Rep.Errorf(at.Span, "only a struct can be marked `@unsafe_guarantee(Stable)`")
		return
	}
	if t.IsPlain() {
		a.Rep.ErrorWithHint(at.Span, fmt.Sprintf("%s is Plain, so a copy of it could free the memory that the original lends", st),
			"`Stable` is for types that own memory; hold it in a `raw.Cell` or a list")
		return
	}
	for _, f := range st.Fields {
		if IsExported(f.Name) {
			a.Rep.ErrorWithHint(at.Span, fmt.Sprintf("%s promises that what it lends stays where it is, but a reference to its field %q moves with it", st, f.Name),
				fmt.Sprintf("make the field private: `_%s`", f.Name))
			return
		}
	}
}

// fieldIn returns the field that e, a place, is of its base, and the struct that is in. f is nil if e isn't a
// field.
func (a *Analyzer) fieldIn(e ast.Expr) (base ast.Expr, st *types.Struct, f *types.StructField) {
	inf := a.infoFor(e)
	name := ""
	switch v := e.(type) {
	case *ast.MemberExpr:
		if inf.EnumVariant != nil || inf.EnumType != nil || inf.Sym != nil || IsVariantShorthand(v) {
			return nil, nil, nil
		}
		base, name = a.resolvedMemberBase(v), v.Member
	case *ast.CallExpr:
		if inf.BuiltinName != "struct.field" || inf.MethodRecv == nil {
			return nil, nil, nil
		}
		base, name = inf.MethodRecv, inf.ResolvedField
	default:
		return nil, nil, nil
	}
	t := a.infoFor(base).Type
	if t == nil {
		return nil, nil, nil
	}
	t = a.followed(t)
	if o, ok := t.(*types.Optional); ok {
		t = a.followed(o.Elem)
	}
	st, ok := types.UnwrapDistinct(t).(*types.Struct)
	if !ok {
		return nil, nil, nil
	}
	if f, _ = st.FieldByName(name); f == nil {
		f, _ = st.FieldByName(name + "?")
	}
	return base, st, f
}

// siblingScoped returns the field that e is if that is scoped to a sibling, and what it is a field of.
func (a *Analyzer) siblingScoped(e ast.Expr) (base ast.Expr, f *types.StructField) {
	base, _, f = a.fieldIn(e)
	if f == nil || f.ScopedTo == "" {
		return nil, nil
	}
	return base, f
}

// inSiblingScoped reports whether the place e is a field scoped to a sibling, or is in one.
func (a *Analyzer) inSiblingScoped(e ast.Expr) bool {
	for e != nil {
		e = unwrapExprWrappers(e)
		inf := a.infoFor(e)
		if inf.through() || a.takenRef(e) != nil {
			return false
		}
		if _, f := a.siblingScoped(e); f != nil {
			return true
		}
		switch v := e.(type) {
		case *ast.UnaryExpr:
			if v.Op == token.Star {
				return false
			}
			e = v.Operand
		case *ast.MemberExpr:
			if IsVariantShorthand(v) {
				return false
			}
			e = a.resolvedMemberBase(v)
		case *ast.IndexExpr:
			e = v.Base
		case *ast.SliceExpr:
			e = v.Base
		case *ast.CallExpr:
			if !isProjectionBuiltin(inf.BuiltinName) {
				return false
			}
			e = inf.MethodRecv
		default:
			return false
		}
	}
	return false
}

// outerFields returns the fields of st that may refer to something outside it. One scoped to a sibling can't, and
// neither can what is in that sibling (checkSibling).
func outerFields(st *types.Struct) []types.StructField {
	if !slices.ContainsFunc(st.Fields, func(f types.StructField) bool { return f.ScopedTo != "" }) {
		return st.Fields
	}
	var out []types.StructField
	for _, f := range st.Fields {
		if f.ScopedTo == "" && st.ScopedToField(f.Name) == nil {
			out = append(out, f)
		}
	}
	return out
}

// useSiblingScoped borrows what the field e is scoped to, if it is scoped to a sibling. t is its type.
func (fc *funcChecker) useSiblingScoped(e ast.Expr, t types.Type) {
	base, f := fc.a.siblingScoped(e)
	if f == nil || t == types.TypeInvalid {
		return
	}
	inf := fc.a.infoFor(e)
	call := inf.SiblingCall
	if call == nil {
		call = &ast.CallExpr{Callee: &ast.IdentExpr{Name: f.Name, Span: e.GetSpan()}, Span: e.GetSpan()}
		inf.SiblingCall = call
	}
	owner := &ast.MemberExpr{Base: base, Member: f.ScopedTo, Span: base.GetSpan()}
	_, st, _ := fc.a.fieldIn(e)
	of, _ := st.FieldByName(f.ScopedTo)
	fc.a.infoFor(owner).Type = of.Type
	ci := fc.a.infoFor(call)
	ci.Type, ci.Sibling = t, owner
	fc.borrowSources(call)
}

// checkSiblingOwner reports changing or moving a field that a sibling is scoped to: `action` place.
func (fc *funcChecker) checkSiblingOwner(place ast.Expr, action string) bool {
	for e := place; e != nil; {
		e = unwrapExprWrappers(e)
		inf := fc.a.infoFor(e)
		if e != place && inf.through() || fc.a.takenRef(e) != nil {
			return true
		}
		base, st, f := fc.a.fieldIn(e)
		if f != nil {
			if by := st.ScopedToField(f.Name); by != nil {
				name := f.Name
				if root, path := fc.placePath(e); root != nil {
					name = placeName(root, path)
				}
				fc.a.Rep.ErrorWithHint(place.GetSpan(), fmt.Sprintf("cannot %s %q: %q refers to what is in it", action, name, by.Name),
					fmt.Sprintf("change or move the whole %s instead", st))
				return false
			}
			e = base
			continue
		}
		switch v := e.(type) {
		case *ast.UnaryExpr:
			if v.Op == token.Star {
				return true
			}
			e = v.Operand
		case *ast.IndexExpr:
			e = v.Base
		case *ast.SliceExpr:
			e = v.Base
		case *ast.CallExpr:
			if !isProjectionBuiltin(inf.BuiltinName) {
				return true
			}
			e = inf.MethodRecv
		default:
			return true
		}
	}
	return true
}

// ----------------------------------------------------------------------------
// Links
// ----------------------------------------------------------------------------

// sibUnsure is link.sib if it isn't known which field it is, or of which struct in link.home.
const sibUnsure = "?"

// inSibling returns the place of the field `name` that a sibling is scoped to, in a struct whose place is p
// and which is the part `path` of its variable. For linkSlot it is the place of that sibling, of type t.
func (w *linkWalk) inSibling(p linkPlace, path, name string, kind linkKind, t types.Type) linkPlace {
	sib := joinPath(path, name)
	if !w.oneStruct(p, sib) {
		sib = sibUnsure
	}
	typ := ""
	if t != nil {
		typ = typeKey(t)
		w.typs[typ] = t
	}
	in := links{}
	for _, m := range w.homes(p, typ, sib, false, false) {
		m.link.kind, m.link.sib = kind, sib
		in[m.link] = true
	}
	return linkPlace{in: in}
}

// oneStruct reports whether p and path name one struct: a variable or parameter, or a field of one.
func (w *linkWalk) oneStruct(p linkPlace, path string) bool {
	if len(p.in) > 0 || len(p.vars) != 1 {
		return false
	}
	for _, step := range splitPath(path) {
		if step == "[]" || step == "*" || step == sibUnsure {
			return false
		}
	}
	for s := range p.vars {
		if s == nil || s.BindKind == BindOwned {
			return s != nil
		}
		_, isParam := w.st.params[s]
		_, alias := w.st.alias[s]
		return isParam && !alias
	}
	return false
}

// member returns the place of e, which is a field or another part of its base.
func (w *linkWalk) member(e ast.Expr) linkPlace {
	base, st, f := w.a.fieldIn(e)
	if f == nil {
		if m, ok := e.(*ast.MemberExpr); ok {
			return w.base(w.a.resolvedMemberBase(m))
		}
		return w.base(w.info(e).MethodRecv)
	}
	p := w.base(base)
	path := strings.Join(w.path(base), ".")
	switch {
	case f.ScopedTo != "":
		return w.inSibling(p, path, f.ScopedTo, linkSlot, f.Type)
	case st.ScopedToField(f.Name) != nil:
		return w.inSibling(p, path, f.Name, linkArena, nil)
	}
	return p
}

// siblingValue returns what the field e, which is scoped to a sibling, holds.
func (w *linkWalk) siblingValue(e ast.Expr, inf *ExprInfo) links {
	vals := w.load(w.ownPlace(e))
	at := w.stmtAt
	if end := w.bm.LendEnd[inf.SiblingCall]; end != nil && end.GetSpan().End.Offset < at.End.Offset {
		at = end.GetSpan()
	}
	w.during(at, func() { w.use(vals, e.GetSpan()) })
	return vals
}

// seenFrom returns the links here for l, which is in the memory of a field that a sibling is scoped to, or is
// such a field, in a called function that got the place p for it, the part `path` of its variable.
func (w *linkWalk) seenFrom(l link, p linkPlace, path string, excl bool) links {
	out := links{}
	for in := range w.inSibling(p, path, l.sib, linkArena, nil).in {
		in.kind, in.typ = l.kind, l.typ
		if excl {
			in.within = w.scope
		}
		out[in] = true
		w.madeFrom(in, in.sibPart())
	}
	return out
}

// siblingLinks returns what a value of type t can hold that is in the memory that l is in.
func (w *linkWalk) siblingLinks(l link, t types.Type) links {
	var out links
	for _, k := range w.pointees(t).keys() {
		m := l
		m.kind, m.typ, m.dropped = linkValue, k, k == linkDrops
		if out == nil {
			out = links{}
		}
		out[m] = true
		w.madeFrom(m, m.sibPart())
	}
	return out
}

func (l link) sibPart() string {
	if l.sib == sibUnsure {
		return ""
	}
	return l.sib
}

// storeDropped notes that something in the field `into` is destroyed with the struct and follows val then.
func (w *linkWalk) storeDropped(into, val link, span diag.Span, via string, seen map[any]bool) {
	switch into.home.kind {
	case homeVar, homeArg:
		w.storeIn(linkPlace{vars: map[*Symbol]bool{w.st.homeOf(into): true}}, links{val: true}, span, via, seen)
	default:
		into.sib = ""
		w.check(into, val, span, via)
	}
}

// checkSibling checks storing val in into, which is in the memory of a field that a sibling is scoped to, or
// is that sibling. What is in that memory may only refer to more of it.
func (w *linkWalk) checkSibling(into, val link, span diag.Span, via string) {
	if val.typ == linkFn {
		return
	}
	if val.kind == linkValue && into.sib != sibUnsure && val.sib == into.sib && val.home == into.home {
		if into.kind == linkValue && w.dropFollows(into.typ, val) {
			w.failDrop(span, w.typs[into.typ], val, w.st.homeOf(val))
		}
		return
	}
	if !w.report || w.unsafe > 0 {
		return
	}
	what := "this"
	if via != "" {
		what = fmt.Sprintf("%q", via)
	}
	msg, hint := "", "do this in a method of the struct, where `self` says which one it is"
	home := w.st.homeOf(into)
	switch {
	case home != nil && into.sib != sibUnsure:
		owner := placeName(home, splitPath(into.sib))
		hint = fmt.Sprintf("make the value with %q, or keep the reference in a field that isn't `scoped`", owner)
		if into.kind == linkSlot {
			msg = fmt.Sprintf("%s can store a reference to something outside %q in a field that is scoped to it", what, owner)
		} else {
			msg = fmt.Sprintf("%s can store a reference to something outside %q in it, but another field is scoped to it, so it can hold only references to itself", what, owner)
		}
	case into.kind == linkSlot:
		msg = fmt.Sprintf("%s can store a reference to something else than the sibling that the field is scoped to", what)
	default:
		msg = fmt.Sprintf("%s can store a reference to something else in a field that another one is scoped to", what)
	}
	w.add(diag.Diagnostic{Severity: diag.Error, Span: span, Full: span, Message: msg, Hint: hint})
}

// hiddenLinks returns the links for the references in fields that are scoped to a sibling, in a t at p.
func (w *linkWalk) hiddenLinks(p linkPlace, t types.Type) links {
	hidden := w.pointees(t).hidden
	if len(hidden) == 0 {
		return nil
	}
	out := links{}
	for l := range w.inSibling(p, "", sibUnsure, linkArena, nil).in {
		for k := range hidden {
			m := l
			m.kind, m.typ = linkValue, k
			out[m] = true
			w.madeFrom(m, "")
		}
	}
	return out
}

// changesBorrow reports whether a change of p can store a borrow that the struct it is in doesn't own.
func (a *Analyzer) changesBorrow(p fieldPlace) bool {
	for i, step := range p.steps {
		if st, ok := types.UnwrapDistinct(p.typs[i]).(*types.Struct); ok {
			if f, _ := st.FieldByName(step); f != nil && f.ScopedTo != "" {
				return false
			}
		}
	}
	return typeMayHoldArenaRef(p.typ())
}

// slotsAround returns the fields scoped to a sibling that the values of l may be inside of.
func (st *linkState) slotsAround(l link) links {
	out, seen := links{}, links{l: true}
	for todo := []link{l}; len(todo) > 0; {
		v := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		for in := range st.inside[v].in {
			switch {
			case in.kind == linkSlot:
				out[in] = true
			case !seen[in]:
				seen[in] = true
				todo = append(todo, in)
			}
		}
	}
	return out
}

// madeInSlots returns the links here for references l that a called function made to the inside of fields scoped
// to a sibling, so that nothing else is stored there through them.
func (w *linkWalk) madeInSlots(st *linkState, l link, args []linkArg, results map[linkHome]links) links {
	in := w.substituteAll(st, st.slotsAround(l), args, results)
	if len(in) == 0 {
		return nil
	}
	return w.made(linkPlace{in: in}, l.typ, "", l.stays, false)
}

// checkSlotLeaves reports a result that refers to a reference in a field scoped to a sibling: the caller
// could put another one there.
func (w *linkWalk) checkSlotLeaves(vals links, span diag.Span) {
	if w.unsafe > 0 {
		return
	}
	for v := range w.held(vals) {
		if len(w.pointees(w.typs[v.typ]).types) == 0 {
			continue
		}
		for l := range w.st.slotsAround(v) {
			w.add(diag.Diagnostic{Severity: diag.Error, Span: span, Full: span,
				Message: fmt.Sprintf("this refers to the inside of a field scoped to %q, where the caller could store a reference to something else", l.sib),
				Hint:    "return the reference that is in the field instead"})
		}
	}
}

// checkSiblingLit checks what a struct literal puts in a field scoped to a sibling: nothing can refer to the
// sibling yet.
func (w *linkWalk) checkSiblingLit(st *types.Struct, name string, vals links, span diag.Span) {
	if st == nil || !w.report || w.unsafe > 0 {
		return
	}
	sf, _ := st.FieldByName(name)
	if sf == nil || sf.ScopedTo == "" || len(w.held(w.fit(vals, sf.Type))) == 0 {
		return
	}
	hint := fmt.Sprintf("set %q after making the struct", name)
	if strings.HasSuffix(name, "?") {
		hint = "start with `none`, and " + hint
	}
	w.add(diag.Diagnostic{Severity: diag.Error, Span: span, Full: span,
		Message: fmt.Sprintf("%q is scoped to %q, so it can't start with a reference to something else", name, sf.ScopedTo), Hint: hint})
}
