package sema

import (
	"fmt"
	"slices"
	"strings"

	"lowlight/internal/ast"
	"lowlight/internal/diag"
	"lowlight/internal/types"
)

// resolvePropType resolves `T + Sendable` (§3.17), where T is a closure or interface value type.
func (a *Analyzer) resolvePropType(mod *Module, v *ast.PropType, subst map[string]types.Type, allowSelf bool) types.Type {
	base := a.resolveValueType(mod, v.Elem, subst, allowSelf)
	if base == types.TypeInvalid {
		return base
	}
	var props types.Prop
	for _, pr := range v.Props {
		p := types.PropNamed(pr.Name)
		if props&p != 0 {
			a.Rep.Errorf(pr.Span, "duplicate `+ %s`", pr.Name)
		}
		props |= p
	}
	switch t := base.(type) {
	case *types.Func:
		if t.Closure {
			return t.WithProps(props)
		}
		a.Rep.ErrorWithHint(v.Span, fmt.Sprintf("`+ %s` isn't needed on %s: a function that captures nothing is always Sendable and Shareable", props, t),
			"drop the suffix")
		return types.TypeInvalid
	case *types.Interface:
		ifc := t.WithProps(props)
		a.Prog.InterfaceMods[ifc] = a.Prog.InterfaceMods[t]
		return ifc
	case *types.Optional:
		switch t.Elem.(type) {
		case *types.Func, *types.Interface:
			a.Rep.ErrorWithHint(v.Span, fmt.Sprintf("`+ %s` applies to the whole type, and an optional can't have it", props),
				fmt.Sprintf("put it inside the optional: `?(%s + %s)`", t.Elem, props))
			return types.TypeInvalid
		}
	}
	a.Rep.ErrorWithHint(v.Span, fmt.Sprintf("`+ %s` can only be added to a `cl` type or an interface, not %s", props, base),
		"other types get these properties from their parts")
	return types.TypeInvalid
}

// withPropSuffix writes te as `te + props`.
func withPropSuffix(te ast.TypeExpr, props types.Prop, span diag.Span) ast.TypeExpr {
	if props == 0 {
		return te
	}
	pt := &ast.PropType{Elem: te, Span: span}
	props.Each(func(p types.Prop) { pt.Props = append(pt.Props, ast.PropName{Name: p.String(), Span: span}) })
	return pt
}

// whyMissing describes m, the reason a type lacks property p. t is the type that was asked about.
func whyMissing(t types.Type, p types.Prop, m *types.Missing) string {
	what := ""
	switch v := m.Type.(type) {
	case *types.Ptr:
		what = fmt.Sprintf("%s is never %s", m.Type, p)
	case *types.TypeParamVar:
		what = fmt.Sprintf("type parameter %s has no `%s` bound", v.Name, p)
	case *types.Func, *types.Interface:
		what = fmt.Sprintf("%s has no `+ %s`", m.Type, p)
	default:
		what = fmt.Sprintf("%s is not %s", m.Type, p)
	}
	if m.Path != "" {
		return what + " (" + m.Path + ")"
	}
	if m.Type.Equals(t) && p == types.PropPlain {
		return ""
	}
	return what
}

// requireProps reports an error at span unless t has every property in p. context says what needs
// it ("required by spawn").
func (a *Analyzer) requireProps(t types.Type, p types.Prop, span diag.Span, context string) bool {
	if t == nil || t == types.TypeInvalid {
		return true
	}
	ok := true
	p.Each(func(q types.Prop) {
		m := types.MissingProp(t, q)
		if m == nil || !ok {
			return
		}
		ok = false
		msg := fmt.Sprintf("type %s is not %s", t, q)
		if context != "" {
			msg += " (" + context + ")"
		}
		if why := whyMissing(t, q, m); why != "" {
			a.Rep.ErrorWithHint(span, msg, why)
		} else {
			a.Rep.Errorf(span, "%s", msg)
		}
	})
	return ok
}

// checkClosureProps checks that a closure literal's captures give it the properties in want (§21.3).
func (fc *funcChecker) checkClosureProps(fl *ast.FuncLit, caps []Capture, want types.Prop) {
	want.Each(func(p types.Prop) {
		for _, c := range caps {
			t, need, how := c.Type, p, "moves"
			if c.Type.IsPlain() {
				how = "copies"
			}
			if c.Borrowed {
				t = c.Elem
				how = "borrows"
				if c.Mut {
					how = "changes"
				}
				if p == types.PropSendable && !c.Mut {
					need = types.PropShareable
				}
			}
			if p == types.PropShareable && c.Mut {
				fc.a.Rep.ErrorWithHint(fl.Span,
					fmt.Sprintf("this closure can't be Shareable: it changes captured variable %q", c.Name),
					"several threads may call it at once; use an atomic or a lock, or combine the threads' results afterwards")
				continue
			}
			m := types.MissingProp(t, need)
			if m == nil {
				continue
			}
			fc.a.Rep.ErrorWithHint(fl.Span,
				fmt.Sprintf("this closure can't be %s: it %s %q, and %s is not %s", p, how, c.Name, t, need),
				whyMissing(t, need, m))
		}
	})
}

// propClaims returns the properties a type declaration's `@unsafe_guarantee` attributes claim.
// Malformed arguments are skipped here and reported by checkGuarantees.
func propClaims(attrs []ast.Attribute, tps []ast.TypeParam) []types.PropClaim {
	var out []types.PropClaim
	for _, at := range attrs {
		if at.Name != "unsafe_guarantee" {
			continue
		}
		for _, arg := range at.Args {
			if c, err := parsePropClaim(arg, tps); err == "" && c.Prop != 0 {
				out = append(out, c)
			}
		}
	}
	return out
}

// parsePropClaim parses one `@unsafe_guarantee` argument, `P` or `P when T: A + B`. The result's
// Prop is 0 for `Lockable` and `Pointer`, which are interfaces, and for `Stable` (sibling_fields.go).
func parsePropClaim(arg string, tps []ast.TypeParam) (types.PropClaim, string) {
	name, cond, hasCond := strings.Cut(arg, " when ")
	if name == "Plain" {
		return types.PropClaim{}, "`@unsafe_guarantee(Plain)` is not allowed: the compiler must know how to copy and destroy every value"
	}
	if name == "Lockable" || name == "Pointer" || name == "Stable" {
		if hasCond {
			return types.PropClaim{}, fmt.Sprintf("`%s` can't have a `when` condition", name)
		}
		return types.PropClaim{}, ""
	}
	c := types.PropClaim{Prop: types.PropNamed(name), Cond: hasCond}
	if c.Prop == 0 {
		return c, fmt.Sprintf("`@unsafe_guarantee` accepts `Sendable`, `Shareable`, `Lockable`, `Pointer`, and `Stable`, not %q", name)
	}
	if !hasCond {
		return c, ""
	}
	tpName, needs, _ := strings.Cut(cond, ": ")
	c.Arg = -1
	for i, tp := range tps {
		if tp.Name == tpName && !tp.IsConst {
			c.Arg = i
		}
	}
	if c.Arg < 0 {
		return c, fmt.Sprintf("%q is not a type parameter of this type", tpName)
	}
	for _, n := range strings.Split(needs, " + ") {
		p := types.PropNamed(n)
		if p == 0 {
			return c, fmt.Sprintf("%q is not a type property; a condition accepts `Plain`, `Sendable`, and `Shareable`", n)
		}
		c.Needs |= p
	}
	return c, ""
}

// checkGuarantees validates every type's `@guarantee` and `@unsafe_guarantee` attributes, and
// checks that types have the properties their `@guarantee`s promise (§3.17).
func (a *Analyzer) checkGuarantees() {
	for _, mod := range a.Prog.Modules {
		for _, d := range mod.ActiveDecls() {
			switch td := d.(type) {
			case *ast.StructDecl:
				a.checkDeclGuarantees(td.Attributes, td.TypeParams, func(vars []types.Type) types.Type {
					if g := mod.GenericStructs[td.Name]; g != nil && len(vars) > 0 {
						if st := a.instantiateStruct(g, vars, td.Span); st != nil {
							return st
						}
						return nil
					}
					return mod.Types[td.Name]
				})
			case *ast.EnumDecl:
				a.checkDeclGuarantees(td.Attributes, td.TypeParams, func(vars []types.Type) types.Type {
					if g := mod.GenericEnums[td.Name]; g != nil && len(vars) > 0 {
						if en := a.instantiateEnum(g, vars, td.Span); en != nil {
							return en
						}
						return nil
					}
					return mod.Types[td.Name]
				})
			case *ast.DistinctTypeDecl:
				a.checkDeclGuarantees(td.Attributes, nil, func([]types.Type) types.Type { return mod.Types[td.Name] })
			}
		}
	}
}

func (a *Analyzer) checkDeclGuarantees(attrs []ast.Attribute, tps []ast.TypeParam, typeWith func(vars []types.Type) types.Type) {
	for _, at := range attrs {
		if at.Name != "guarantee" && at.Name != "unsafe_guarantee" {
			continue
		}
		if len(at.Args) == 0 {
			a.Rep.Errorf(at.Span, "`@%s` needs at least one property, such as `@%s(Sendable)`", at.Name, at.Name)
			continue
		}
		for _, arg := range at.Args {
			if at.Name == "unsafe_guarantee" {
				if _, err := parsePropClaim(arg, tps); err != "" {
					a.Rep.Errorf(at.Span, "%s", err)
				} else if arg == "Pointer" {
					a.checkPointerDecl(at, typeWith(typeVars(tps, 0)))
				} else if arg == "Stable" {
					a.checkStableDecl(at, typeWith(typeVars(tps, 0)))
				}
				continue
			}
			p := types.PropNamed(arg)
			if p == 0 {
				a.Rep.Errorf(at.Span, "`@guarantee` accepts `Plain`, `Sendable`, and `Shareable`, not %q", arg)
				continue
			}
			// A generic type promises the property for type arguments that have it.
			vars := typeVars(tps, p)
			symbolic := !slices.ContainsFunc(tps, func(tp ast.TypeParam) bool { return tp.IsConst })
			if !symbolic {
				a.Rep.Errorf(at.Span, "`@guarantee` is not supported on a type with `const` parameters")
				continue
			}
			t := typeWith(vars)
			if t == nil || t == types.TypeInvalid {
				continue
			}
			if m := types.MissingProp(t, p); m != nil {
				a.Rep.ErrorWithHint(at.Span, fmt.Sprintf("%s is not %s, as `@guarantee` promises", t, p), whyMissing(t, p, m))
			}
		}
	}
}

// typeVars returns a type variable with property p for each type parameter.
func typeVars(tps []ast.TypeParam, p types.Prop) []types.Type {
	vars := make([]types.Type, len(tps))
	for i, tp := range tps {
		vars[i] = &types.TypeParamVar{Name: tp.Name, PropPlain: p == types.PropPlain, Props: p &^ types.PropPlain}
	}
	return vars
}

// checkTopVarShareable reports a top-level constant that other threads couldn't safely read (§21.3).
func (a *Analyzer) checkTopVarShareable(tv *TopVarInit) {
	t := tv.Sym.Type
	if tv.Sym.IsConst || tv.Sym.ComptimeOnly || t == nil || t == types.TypeInvalid {
		return
	}
	m := types.MissingProp(t, types.PropShareable)
	if m == nil {
		return
	}
	hint := whyMissing(t, types.PropShareable, m)
	switch m.Type.(type) {
	case *types.Func, *types.Interface:
		hint += fmt.Sprintf("; write the type as `%s + Shareable`", m.Type)
	}
	a.Rep.ErrorWithHint(tv.Decl.Span,
		fmt.Sprintf("top-level `bind` %q must be Shareable, because any thread may read it, but %s is not", tv.Sym.Name, t), hint)
}
