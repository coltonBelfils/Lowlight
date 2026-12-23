package sema

import (
	"cmp"
	"fmt"
	"slices"

	"lowlight/internal/ast"
	"lowlight/internal/types"
)

// Borrows that functions keep for good (§7.6).
//
// A function's caller compares its arguments with each other, but doesn't see the function store one
// in a top-level cell, or in a channel whose other end may live anywhere. So the function body is
// treated like a closure's (kept_params.go): values from its plain parameters have tether depth 1, and
// escape records where one is stored out of the caller's sight. Once every body is checked,
// findGlobalKeeps follows those records from callee to caller, and calls that give such a parameter a
// borrow are reported.

// callerDepth is the tether depth of `scoped` closures and of references made from a parameter, which
// can't be kept at all, unless what keeps them is another parameter. Values from other parameters have depth 1.
const callerDepth = 2

// globalKeep says that a function keeps parameter `to`, if only() holds.
type globalKeep struct {
	to   closureSlot
	only func() bool
}

// plainDepth is ad, or 0 if ad only says that the value came from the function's caller.
func plainDepth(ad int) int {
	if ad == 1 {
		return 0
	}
	return ad
}

// tetherFuncParams tethers the parameters of fi, the function being checked, to its caller.
func (fc *funcChecker) tetherFuncParams(fi *FuncInstance) {
	fc.base = &lambdaFrame{paramDepth: 1, params: fi.ParamSyms, sig: fi.Sig.Params, from: fi.Sig.From}
	for i, sym := range fi.ParamSyms {
		p := fi.Sig.Params[i]
		if i == 0 && fi.IsMethod && !fi.IsStaticAssoc {
			p = recvParam(p)
		}
		if !p.Scoped && !sendsAway(p) && typeMayHoldArenaRef(p.Type) {
			sym.ArenaDepth = 1
		}
	}
}

// noteGlobalKeeps records what the checked function fi keeps.
func (fc *funcChecker) noteGlobalKeeps(fi *FuncInstance) {
	for _, k := range fc.base.keeps {
		for _, i := range k.params {
			fc.a.globalKeeps = append(fc.a.globalKeeps, globalKeep{closureSlot{fn: fi, param: i}, k.only})
		}
	}
}

// findGlobalKeeps resolves globalKeeps once every function body is checked.
func (a *Analyzer) findGlobalKeeps() {
	a.kept = map[closureSlot]bool{}
	for changed := true; changed; {
		changed = false
		for _, g := range a.globalKeeps {
			if !a.kept[g.to] && (g.only == nil || g.only()) {
				a.kept[g.to], changed = true, true
			}
		}
	}
}

// keptAt reports whether the function in slot, or a method behind its interface, keeps slot.param.
func (a *Analyzer) keptAt(slot closureSlot) bool {
	if slot.fn != nil {
		return a.kept[slot]
	}
	for _, vt := range a.behind(slot.ifc) {
		for _, m := range vt.Methods {
			if m != nil && m.IsMethod && baseName(m.Name) == slot.method && a.kept[closureSlot{fn: m, param: slot.param}] {
				return true
			}
		}
	}
	return false
}

// checkGlobalKeep checks giving arg to the parameter p that slot names. source says that the result is
// borrowed from it.
func (fc *funcChecker) checkGlobalKeep(slot closureSlot, p types.FuncParam, source bool, arg ast.Expr) {
	if arg == nil || fc.unsafeDepth > 0 || p.Scoped && !returnsBorrowing(p.Type) || sendsAway(p) {
		return
	}
	ad := fc.anchoredDepth(arg, source)
	if ad == 0 {
		return
	}
	a := fc.a
	only := func() bool { return a.keptAt(slot) }
	fc.escapeKept(arg, ad, keptParam{span: arg.GetSpan(), call: -1, only: only}, func() {
		name := slot.method
		if slot.fn != nil {
			name = slot.fn.Name
		}
		a.atEnd = append(a.atEnd, func() {
			if only() {
				a.Rep.ErrorWithHint(arg.GetSpan(),
					fmt.Sprintf("this value holds a borrow, but %q may store it somewhere that outlives the borrow, such as a top-level variable or a channel", name),
					"pass owned data (such as a `.copy()`), or let the function copy what it stores")
			}
		})
	})
}

// checkOperatorKeep checks the operands of an operator that calls fi.
func (fc *funcChecker) checkOperatorKeep(fi *FuncInstance, left, right ast.Expr) {
	if fc.probing == 0 && len(fi.Sig.Params) == 2 {
		fc.checkGlobalKeep(closureSlot{fn: fi}, recvParam(fi.Sig.Params[0]), fi.Sig.From.Has(0), left)
		fc.checkGlobalKeep(closureSlot{fn: fi, param: 1}, fi.Sig.Params[1], fi.Sig.From.Has(1), right)
	}
}

// funcValue returns the function that e names, if any.
func (fc *funcChecker) funcValue(e ast.Expr) *FuncInstance {
	switch e.(type) {
	case *ast.IdentExpr, *ast.MemberExpr:
		if sym := fc.a.infoFor(e).Sym; sym != nil {
			return sym.FuncInst
		}
	}
	return nil
}

// funcAsClosure describes the use e of fi as a value like a closure that keeps what fi keeps.
func (fc *funcChecker) funcAsClosure(e ast.Expr, fi *FuncInstance) *LambdaInfo {
	li, a := &LambdaInfo{}, fc.a
	for i, p := range fi.Sig.Params {
		if p.Scoped || sendsAway(p) || !fi.Sig.From.Has(i) && !typeMayHoldArenaRef(p.Type) {
			continue
		}
		slot := closureSlot{fn: fi, param: i}
		li.Keeps = append(li.Keeps, keptParam{span: e.GetSpan(), params: []int{i}, call: -1, isFunc: true,
			only: func() bool { return a.keptAt(slot) }})
	}
	return li
}

// mayStoreBorrow reports whether a borrow can be stored behind a read-only t, also looking at the
// types used as the interfaces in it. It is only known once every body is checked.
func (a *Analyzer) mayStoreBorrow(t types.Type) bool {
	seen := map[string]bool{}
	var check func(t types.Type) bool
	check = func(t types.Type) bool {
		return holdsCellOfBorrowing(t) || anyPart(t, map[types.Type]bool{}, func(t types.Type) bool {
			ifc, ok := t.(*types.Interface)
			if !ok || seen[ifc.BaseIface().Mangled()] {
				return false
			}
			seen[ifc.BaseIface().Mangled()] = true
			return a.anyBehind(ifc, check)
		})
	}
	return check(t)
}

// isImplicitMethod reports whether the compiler may call fi on its own (operators, interpolation,
// pattern matching, container helpers, or destruction).
func isImplicitMethod(fi *FuncInstance) bool {
	if fi == nil || !fi.IsMethod || fi.IsStaticAssoc {
		return false
	}
	if fi.IsDrop {
		return true
	}
	switch baseName(fi.Name) {
	case "eq", "cmp", "hash", "to_string", "contains", "copy", "drop":
		return true
	}
	return false
}

// checkImplicitGlobalKeeps rejects implicitly called methods that store a parameter in a
// top-level cell or channel, since their compiler-generated calls aren't checked at call sites.
func (a *Analyzer) checkImplicitGlobalKeeps() {
	seen := map[*FuncInstance]bool{}
	var bad []*FuncInstance
	for slot, ok := range a.kept {
		if !ok || slot.fn == nil || slot.fn.IsDerived || !isImplicitMethod(slot.fn) || seen[slot.fn] {
			continue
		}
		seen[slot.fn] = true
		bad = append(bad, slot.fn)
	}
	slices.SortFunc(bad, func(x, y *FuncInstance) int {
		if c := cmp.Compare(x.DeclSpan.Start.File, y.DeclSpan.Start.File); c != 0 {
			return c
		}
		if c := cmp.Compare(x.DeclSpan.Start.Offset, y.DeclSpan.Start.Offset); c != 0 {
			return c
		}
		return cmp.Compare(x.Name, y.Name)
	})
	for _, fi := range bad {
		a.Rep.ErrorWithHint(fi.DeclSpan,
			fmt.Sprintf("method %q may store a borrow somewhere that outlives it, such as a top-level variable or a channel", fi.Name),
			"methods called implicitly by the compiler (`eq`, `cmp`, `hash`, `to_string`, `contains`, `copy`, `drop`) must not keep borrows; copy owned data instead")
	}
}
