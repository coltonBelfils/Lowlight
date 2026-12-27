package sema

import (
	"fmt"
	"slices"
	"strings"

	"lowlight/internal/ast"
	"lowlight/internal/diag"
	"lowlight/internal/types"
)

// Errors about a borrowed value that would outlive what it is scoped to (§7.6).

// lambdaName is the name that errors give a function literal.
const lambdaName = "<lambda>"

const untilBlockEnds = " until the end of the block"

// reportEscape reports that value can't be used as `cannot` says, such as "escape the `if` branch",
// because it is borrowed.
func (fc *funcChecker) reportEscape(span diag.Span, value ast.Expr, cannot string) {
	fc.reportEscapeWithHint(span, value, untilBlockEnds, cannot, "")
}

// reportEscapeWithHint also says how long value is borrowed if that isn't as long as its source lasts.
func (fc *funcChecker) reportEscapeWithHint(span diag.Span, value ast.Expr, until, cannot, hint string) {
	if !fc.escapeReported(value) {
		why, _ := fc.whyBorrowed(value, until)
		fc.a.Rep.ErrorWithHint(span, why+", so it cannot "+cannot, hint)
	}
}

// whyBorrowed says that value is borrowed, and returns the variable that it is borrowed from if that is known.
func (fc *funcChecker) whyBorrowed(value ast.Expr, until string) (string, *Symbol) {
	depth := fc.ownDepth(value)
	from := fc.scopedTo(value, depth, map[*Symbol]bool{})
	switch {
	case from == nil:
		return "this value is borrowed", nil
	case from.ScopeDepth == depth || until == "" && from.BindKind == BindOwned:
		return fmt.Sprintf("this value is scoped to %q", from.Name), from
	}
	return fmt.Sprintf("this value is borrowed from %q", from.Name) + until, from
}

// reportResultEscape reports that value can't be the result of a function.
func (fc *funcChecker) reportResultEscape(span diag.Span, value ast.Expr, cannot string) {
	if !fc.escapeReported(value) {
		why, from := fc.whyBorrowed(value, "")
		fc.a.Rep.ErrorWithHint(span, why+", so it cannot "+cannot, fc.scopedResultHint(from))
	}
}

// scopedResultHint is the hint for a value that can't leave the function that borrowed it from the variable
// from. It shows the result type to write if from is a parameter that the caller keeps.
func (fc *funcChecker) scopedResultHint(from *Symbol) string {
	const general = "take what it is borrowed from as a parameter, and name that in the result type: `fn(arena: Arena, ...) scoped(arena) Ref[T]`"
	if from == nil || from.BindKind == BindOwned || fc.funcDepth > 0 || fc.curFn == nil {
		return general
	}
	ret := fc.curFn.Sig.Ret
	if ret == nil || ret == types.TypeInvalid || !slices.Contains(fc.curFn.ParamSyms, from) {
		return general
	}
	scoped := "scoped"
	if names := append(fc.sourceNames(), from.Name); len(names) > 1 || names[0] != "self" {
		scoped = fmt.Sprintf("scoped(%s)", strings.Join(names, ", "))
	}
	if len(fc.curFn.TypeSubst) > 0 {
		return fmt.Sprintf("it is borrowed from `%s`: write `%s` before the result type", from.Name, scoped) // ret isn't as written
	}
	return fmt.Sprintf("it is borrowed from `%s`: make the result type `%s %s`", from.Name, scoped, ret)
}

// reportFuncEscape reports that the function `name` returns value.
func (fc *funcChecker) reportFuncEscape(span diag.Span, value ast.Expr, name string) {
	cannot := "escape the closure"
	if name != lambdaName {
		cannot = fmt.Sprintf("escape function %q", name)
	}
	fc.reportResultEscape(span, value, cannot)
}

// checkBlockEscape checks that the value of b, of tether depth ad, doesn't depend on a variable of b.
func (fc *funcChecker) checkBlockEscape(b *ast.BlockExpr, ad int) {
	escapes := ad >= fc.curDepth()
	if escapes {
		i := slices.IndexFunc(fc.cfStack, func(t *cfTarget) bool { return t.body == b })
		if i >= 0 {
			fc.reportFuncEscape(b.Tail.GetSpan(), b.Tail, fc.cfStack[i].name)
		} else {
			fc.reportEscape(b.Tail.GetSpan(), b.Tail, "escape the block")
		}
	}
	if fc.escaped == nil {
		fc.escaped = map[*ast.BlockExpr]bool{}
	}
	fc.escaped[b] = escapes // for each time that b is checked
}

// escapeReported reports whether checkBlockEscape has reported a block that e gets its value from, so
// that one mistake gives one error.
func (fc *funcChecker) escapeReported(e ast.Expr) bool {
	switch v := e.(type) {
	case *ast.BlockExpr:
		return fc.escaped[v] || fc.escapeReported(v.Tail)
	case *ast.IfExpr:
		return fc.escapeReported(v.Then) || fc.escapeReported(v.Else)
	case *ast.MatchExpr:
		return slices.ContainsFunc(fc.matchArms(v), func(arm ast.MatchArm) bool { return fc.escapeReported(arm.Body) })
	case *ast.ForExpr:
		return fc.escapeReported(v.Body) || fc.escapeReported(v.Else)
	case *ast.WhileExpr:
		return fc.escapeReported(v.Body) || fc.escapeReported(v.Else)
	case *ast.LockExpr:
		return fc.escapeReported(v.Body)
	}
	return false
}

// reportStoreEscape reports storing value in the variable dest. Only `unsafe` code may keep a `scoped`
// closure parameter (§7.7), so that gets a hint.
func (fc *funcChecker) reportStoreEscape(span diag.Span, value ast.Expr, dest string) {
	hint := ""
	if r := fc.rootSymbolOfExpr(value); r != nil && r.IsScopedParam {
		hint = "a `scoped` closure may borrow the caller's variables; pass it to something that keeps closures, such as `thread.Scope`, or take a closure that isn't `scoped`"
	}
	fc.reportEscapeWithHint(span, value, untilBlockEnds, fmt.Sprintf("escape into %q, which is declared in an outer scope", dest), hint)
}

// scopedTo returns the variable that gives e the tether depth ad, if that is known.
func (fc *funcChecker) scopedTo(e ast.Expr, ad int, seen map[*Symbol]bool) *Symbol {
	if e == nil || ad <= 0 {
		return nil
	}
	ofSym := func(sym *Symbol) *Symbol {
		if sym == nil || seen[sym] {
			return nil
		}
		seen[sym] = true
		return fc.scopedTo(sym.TiedBy, ad, seen)
	}
	var parts []ast.Expr
	switch v := e.(type) {
	case *ast.IdentExpr:
		sym := fc.a.infoFor(v).Sym
		if sym == nil {
			sym = fc.lookupVar(v.Name)
		}
		return ofSym(sym)
	case *ast.FuncLit:
		if li := fc.a.infoFor(v).Lambda; li != nil {
			for _, c := range li.Captures {
				if c.OuterSym.ArenaDepth == ad {
					return ofSym(c.OuterSym)
				}
			}
		}
		return nil
	case *ast.CallExpr:
		inf := fc.a.infoFor(v)
		if inf.SiblingCall != nil {
			return fc.scopedTo(inf.SiblingCall, ad, seen)
		}
		if lent, ok := fc.lendCallDepth[v]; ok {
			for _, s := range fc.callSources(v) {
				for _, root := range fc.roots(s.arg) {
					if root.ArenaDepth != ad && !fc.isThroughRef(s.arg) && fc.sourceDepth(v, s, root, lent) == ad {
						return root
					}
				}
			}
		}
		parts = fc.a.borrowParts(v)
	default:
		parts = fc.a.borrowParts(e)
	}
	for _, p := range parts {
		if p != nil && fc.arenaDepthOfExpr(p) == ad {
			if from := fc.scopedTo(p, ad, seen); from != nil {
				return from
			}
		}
	}
	return nil
}

// borrowParts returns the parts of e that its value may get a borrow from. Calls, variables and closures are
// the caller's to follow, but for the arguments of a call.
func (a *Analyzer) borrowParts(e ast.Expr) (parts []ast.Expr) {
	switch v := e.(type) {
	case *ast.CallExpr:
		parts = append(parts, a.resolvedCallee(v), a.infoFor(v).MethodRecv)
		parts = append(parts, v.Args...)
	case *ast.UnsafeExpr:
		parts = []ast.Expr{v.Expr}
	case *ast.UnaryExpr:
		parts = []ast.Expr{v.Operand}
		if c := a.takenRef(v); c != nil {
			parts = []ast.Expr{c}
		}
	case *ast.MemberExpr:
		parts = []ast.Expr{a.resolvedMemberBase(v)}
		if c := a.infoFor(v).SiblingCall; c != nil {
			parts = []ast.Expr{c}
		}
	case *ast.IndexExpr:
		parts = []ast.Expr{v.Base}
	case *ast.SliceExpr:
		parts = []ast.Expr{v.Base}
	case *ast.BinaryExpr:
		parts = []ast.Expr{v.Left, v.Right}
	case *ast.IfExpr:
		parts = []ast.Expr{v.Then, v.Else}
	case *ast.BlockExpr:
		parts = []ast.Expr{v.Tail}
	case *ast.MatchExpr:
		for _, arm := range a.matchArms(v) {
			parts = append(parts, arm.Body)
		}
	case *ast.StructLit:
		for _, f := range v.Fields {
			parts = append(parts, f.Value)
		}
	case *ast.VecLit:
		parts = v.Elems
	case *ast.ArrayLit:
		parts = v.Elems
	case *ast.SetLit:
		parts = v.Elems
	case *ast.TupleLit:
		parts = v.Elems
	case *ast.MapLit:
		for _, ent := range v.Entries {
			parts = append(parts, ent.Key, ent.Value)
		}
	}
	return parts
}

// checkScopedCarries reports a `scoped` result of a type that can't hold a borrow, such as `scoped int`:
// it would forget what it is scoped to at the first call.
func (a *Analyzer) checkScopedCarries(fi *FuncInstance) {
	ret := fi.Sig.Ret
	if !fi.Sig.ScopedRet || fi.RetInferred || ret == nil || ret == types.TypeInvalid || fi.Sig.Loan ||
		typeIsTypeParam(ret) || typeMayHoldArenaRef(ret) {
		return
	}
	a.Rep.ErrorWithHint(fi.DeclSpan,
		fmt.Sprintf("function %q has a `scoped` result of type %s, which can't hold anything borrowed", fi.Name, ret),
		"a `scoped` result must be `Ref[T]`, a type declared `scoped` (`define Name scoped struct [...]`), or contain one; otherwise drop `scoped`")
}
