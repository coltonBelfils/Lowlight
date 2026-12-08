package codegen

import (
	"fmt"

	"lowlight/internal/ir"
	"lowlight/internal/types"
)

func (g *cEmitter) emitStackArrayMethods(a *types.StackArray) {
	m := a.Mangled()
	cArr := CType(a)
	cElem := CType(a.Elem)

	optElem := types.NewOptional(a.Elem)
	if g.hasOptionalType(optElem) && g.canCopy(a.Elem) {
		cOpt := CType(optElem)
		g.line("static inline %s ll_arr_get__%s(%s a, int64_t idx) {", cOpt, m, cArr)
		g.line("    if (idx < 0 || idx >= %dLL) return %s;", a.Size, optNoneC(optElem))
		g.line("    return %s;", wrapSomeC(optElem, a.Elem, fmt.Sprintf("%s(a.data[idx])", g.copyExpr(a.Elem))))
		g.line("}")
	}
	if CanEqType(g.prog, a.Elem) {
		g.line("static inline bool ll_arr_contains__%s(%s a, %s needle) {", m, cArr, cElem)
		g.line("    for (int64_t i = 0; i < %dLL; i++) {", a.Size)
		g.line("        if (%s) return true;", stripOuterParens(g.eqInlineExpr(a.Elem, "a.data[i]", "needle")))
		g.line("    }")
		g.line("    return false;")
		g.line("}")
	}
}

func optNoneC(opt *types.Optional) string {
	if opt.IsBoxed() {
		return fmt.Sprintf("((%s)NULL)", CType(opt))
	}
	return fmt.Sprintf("(%s){ .has_value = false }", CType(opt))
}

func wrapSomeC(opt *types.Optional, elem types.Type, valExpr string) string {
	// Nested optionals flatten (`?(?T) -> ?T`), so retrieved `?T` elements are already wrapped.
	if _, isOpt := elem.(*types.Optional); isOpt {
		return valExpr
	}
	return optSomeC(opt, valExpr)
}

func optSomeC(opt *types.Optional, valExpr string) string {
	if opt.IsBoxed() {
		st := opt.Elem.(*types.Struct)
		return fmt.Sprintf("%s(%s)", ir.BoxOptFnName(st), valExpr)
	}
	return fmt.Sprintf("(%s){ .has_value = true, .value = %s }", CType(opt), valExpr)
}
