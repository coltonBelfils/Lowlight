package sema

import (
	"fmt"
	"strings"

	"lowlight/internal/ast"
	"lowlight/internal/diag"
	"lowlight/internal/types"
)

// IsVariantShorthand reports whether m is `_.variant` or `!.member`, which name a variant of the enum
// or a member of the result type expected where they are written. `_` is never a value here, even when
// a discarded `_` is in scope. (The lexer makes the `!` of `!.` an identifier, which no name can be.)
func IsVariantShorthand(m *ast.MemberExpr) bool {
	id, ok := m.Base.(*ast.IdentExpr)
	return ok && (id.Name == "_" || id.Name == "!") && !id.IsOpt && !m.QuestDot && !m.MemberHasOpt && len(m.BaseTypeArgs) == 0
}

// variantShorthandOf returns the shorthand of a `_.variant` or `_.variant(payload)` expression (or `!.`), or nil.
func variantShorthandOf(e ast.Expr) *ast.MemberExpr {
	if call, ok := e.(*ast.CallExpr); ok {
		e = call.Callee
	}
	if m, ok := e.(*ast.MemberExpr); ok && IsVariantShorthand(m) {
		return m
	}
	return nil
}

// needsExpectedType reports whether e has no type of its own, so checking it without an expected
// type (to infer type arguments) would only produce an error.
func needsExpectedType(e ast.Expr) bool {
	_, isNone := e.(*ast.NoneLit)
	return isNone || variantShorthandOf(e) != nil
}

// hasNoTypeParams reports whether t certainly mentions none of the type parameters in tpNames, so a
// value for it can't help infer them and is best checked later, against its real type.
func hasNoTypeParams(t ast.TypeExpr, tpNames map[string]bool) bool {
	all := func(ts ...ast.TypeExpr) bool {
		for _, t := range ts {
			if !hasNoTypeParams(t, tpNames) {
				return false
			}
		}
		return true
	}
	switch v := t.(type) {
	case *ast.NamedType:
		return !tpNames[v.Name] && all(v.TypeArgs...)
	case *ast.OptionalType:
		return all(v.Elem)
	case *ast.PropType:
		return all(v.Elem)
	case *ast.OwnType:
		return all(v.Elem)
	case *ast.VectorType:
		return all(v.Elem)
	case *ast.SetType:
		return all(v.Elem)
	case *ast.MapType:
		return all(v.Key, v.Value)
	case *ast.TupleType:
		return all(v.Elems...)
	}
	return false
}

// enumQualifier is how m names its enum, for use in messages.
func enumQualifier(m *ast.MemberExpr, en *types.Enum) string {
	if IsVariantShorthand(m) {
		return m.Base.(*ast.IdentExpr).Name
	}
	return en.Name
}

// expectedEnum returns the enum or result type that `_` or `!` stands for where `expected` is wanted, or nil.
func expectedEnum(expected types.Type) *types.Enum {
	if opt, ok := expected.(*types.Optional); ok {
		expected = opt.Elem
	}
	en, _ := expected.(*types.Enum)
	return en
}

// variantShorthandResolves reports whether the shorthand m (written as e) names a variant of the expected
// enum or result type, and reports an error when it doesn't. The usual `Enum.variant` checks then do the rest.
func (fc *funcChecker) variantShorthandResolves(m *ast.MemberExpr, e ast.Expr, expected types.Type) bool {
	mark, kind := m.Base.(*ast.IdentExpr).Name, "enum"
	if mark == "!" {
		kind = "result"
	}
	short := mark + "." + m.Member
	en := expectedEnum(expected)
	isResult := en != nil && types.AsResult(en) != nil
	if en != nil && isResult == (mark == "!") {
		fc.a.infoFor(m.Base).Type = en // What the mark stands for, for editor features.
		if _, ok := en.VariantByName(m.Member); ok {
			return true
		}
	}
	if expected == types.TypeInvalid {
		return false // Already reported.
	}
	switch {
	case expected == nil:
		fc.a.Rep.ErrorWithHint(m.Span, fmt.Sprintf("`%s` needs a known %s type, and nothing here gives one", short, kind),
			fmt.Sprintf("write the type's name, as in `Type.%s`, or annotate the type", m.Member))
	case en == nil:
		fc.a.Rep.Errorf(m.Span, "`%s` needs %s, but %s is expected here", short, map[string]string{"enum": "an enum", "result": "a result type"}[kind], expected.String())
	case isResult && mark == "_":
		fc.a.Rep.ErrorWithHint(m.Span, fmt.Sprintf("`%s` is for enums, but %s is a result type", short, en.String()),
			fmt.Sprintf("write `!.%s`", m.Member))
	case !isResult && mark == "!":
		fc.a.Rep.ErrorWithHint(m.Span, fmt.Sprintf("`%s` is for results, but %s is an enum", short, en.String()),
			fmt.Sprintf("write `_.%s`", m.Member))
	default:
		cands := closestNames(m.Member, fc.a.enumMemberNames(fc.mod, en, false))
		hint := ""
		if len(cands) > 0 {
			hint = fmt.Sprintf("did you mean `%s.%s`?", mark, strings.Join(cands, "` or `"+mark+"."))
		}
		what, member := "enum", "variant"
		if isResult {
			what, member = "result", "member"
		}
		fc.a.errorWithRename(fc.a.focusSpan(m), fmt.Sprintf("%s %s has no %s %q", what, en.String(), member, m.Member), m.Member, hint, cands)
	}
	if call, ok := e.(*ast.CallExpr); ok {
		for _, a := range call.Args {
			if !needsExpectedType(a) {
				_ = fc.checkExpr(a, true)
			}
		}
	}
	return false
}

// rejectBareResultMember reports a member of the expected result type `en` built by its bare name
// (`missing(k)`, `forbidden`), which must be written `!.missing(k)`. A name that is also a variable or
// function in scope is that instead.
func (fc *funcChecker) rejectBareResultMember(e ast.Expr, en *types.Enum) bool {
	callee := e
	call, isCall := e.(*ast.CallExpr)
	if isCall {
		callee = call.Callee
	}
	id, ok := callee.(*ast.IdentExpr)
	if !ok || id.IsOpt || fc.lookupVar(id.Name) != nil {
		return false
	}
	v, ok := en.VariantByName(id.Name)
	if !ok {
		return false
	}
	form := id.Name
	if v.Payload != nil {
		form += "(...)"
	}
	fc.a.Rep.Report(diag.Diagnostic{
		Severity: diag.Error,
		Span:     id.Span,
		Full:     e.GetSpan(),
		Message:  fmt.Sprintf("a member of %s is built with `!.`, not by its bare name", en.String()),
		Hint:     fmt.Sprintf("write `!.%s`", form),
		Data:     map[string]string{"kind": "result_shorthand", "member": id.Name},
	})
	if isCall {
		for _, a := range call.Args {
			_ = fc.checkExprExpect(a, v.Payload, true)
		}
	}
	return true
}
