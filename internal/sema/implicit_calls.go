package sema

import (
	"strings"

	"lowlight/internal/ast"
	"lowlight/internal/diag"
	"lowlight/internal/token"
	"lowlight/internal/types"
)

// implicitCall is a method that the compiler calls by itself, such as `to_string` for `"${x}"` and `eq` for
// `x == y`. The by-field rule and the links follow these calls like written ones. They mirror what
// internal/ir makes of the same expressions.
type implicitCall struct {
	fi   *FuncInstance
	span diag.Span
	args []ast.Expr // the first is the receiver; nil for a value made on the way
	// path leads from each argument to the part of it that fi gets, for example an element of an array.
	path []implicitStep
}

// implicitStep is a step of a fieldPlace, or one through a reference if name is empty.
type implicitStep struct {
	name string
	typ  types.Type
}

type implicitFinder struct {
	a     *Analyzer
	bm    *BodyMaps
	calls []implicitCall
	seen  map[string]bool // the closure and interface types that the current call looked behind
}

// implicitCalls returns the calls that the compiler adds to those written in e, without its parts.
func (a *Analyzer) implicitCalls(bm *BodyMaps, e ast.Expr) []implicitCall {
	f := &implicitFinder{a: a, bm: bm}
	switch v := e.(type) {
	case *ast.InterpStringExpr:
		for _, x := range v.Exprs {
			f.call("to_string", f.typ(x), x)
		}
	case *ast.BinaryExpr:
		if inf := bm.ExprInfos[v]; inf == nil || inf.OpMethod == nil {
			f.compare(v)
		}
	case *ast.CallExpr:
		f.builtin(v)
	case *ast.MemberExpr:
		if inf := bm.ExprInfos[v]; inf != nil && inf.IsOptChain && !inf.Type.IsPlain() {
			f.call("copy", inf.Type, v)
		}
	case *ast.ArrayLit:
		if len(v.Elems) == 1 { // `[n: x]`
			f.call("copy", f.typ(v.Elems[0]), v.Elems[0])
		}
	case *ast.SetLit:
		for _, x := range v.Elems {
			f.call("insert", f.typ(v), nil, x)
		}
	case *ast.MapLit:
		for _, en := range v.Entries {
			f.call("insert", f.typ(v), nil, en.Key, en.Value)
		}
	case *ast.ForExpr:
		f.collect(v)
	case *ast.WhileExpr:
		f.collect(v)
	case *ast.FuncLit:
		if inf := bm.ExprInfos[v]; inf != nil && inf.Lambda != nil {
			for _, c := range inf.Lambda.Captures {
				if !c.Borrowed && !c.Type.IsPlain() { // moved, but copied out of an enclosing closure
					f.call("copy", c.Type, nil)
				}
			}
		}
	}
	return f.calls
}

// implicitPatternCalls does the same for a pattern that subject is matched with.
func (a *Analyzer) implicitPatternCalls(bm *BodyMaps, pat ast.Pattern, subject ast.Expr) []implicitCall {
	f := &implicitFinder{a: a, bm: bm}
	switch p := pat.(type) {
	case *ast.ExprPattern:
		f.call("eq", f.typ(subject), subject, p.Expr)
	case *ast.ContainsPattern:
		ci := bm.ContainsPatterns[p]
		switch {
		case ci == nil:
		case ci.TargetFunc != nil:
			f.add(ci.TargetFunc, nil, p.Container, subject)
		case ci.InterfaceMeth != nil:
			f.behind(ci.ContainerType, ci.InterfaceMeth.Name, nil, p.Container, subject)
		case ci.Kind == ContainsBuiltinArr:
			f.call("eq", ci.ElemType, nil, subject)
		case ci.Kind == ContainsBuiltinVec:
			f.call("contains", ci.ContainerType, p.Container, subject)
		default:
			f.call("has", ci.ContainerType, p.Container, subject)
		}
	}
	return f.calls
}

// implicitInsert returns the call that `m[k] = v` makes if m is a map.
func (a *Analyzer) implicitInsert(bm *BodyMaps, v *ast.AssignStmt) []implicitCall {
	f := &implicitFinder{a: a, bm: bm}
	if ie, ok := unwrapExprWrappers(v.Target).(*ast.IndexExpr); ok && !v.IsUnpack && v.Op == token.Assign {
		if t := f.typ(ie.Base); t != nil {
			if _, _, isMap := types.MapKV(t); isMap {
				f.call("insert", t, ie.Base, ie.Index, v.Value)
			}
		}
	}
	return f.calls
}

func isNone(e ast.Expr) bool {
	_, ok := e.(*ast.NoneLit)
	return ok
}

func (f *implicitFinder) typ(e ast.Expr) types.Type {
	if e == nil {
		return nil
	}
	if inf := f.bm.ExprInfos[e]; inf != nil {
		return inf.Type
	}
	return nil
}

func (f *implicitFinder) compare(v *ast.BinaryExpr) {
	name := "cmp"
	switch v.Op {
	case token.Eq, token.Neq:
		name = "eq"
	case token.Lt, token.Lte, token.Gt, token.Gte:
	default:
		return
	}
	if isNone(v.Left) || isNone(v.Right) {
		return
	}
	t := f.typ(v.Left)
	if inf := f.bm.ExprInfos[v.Left]; t == nil || inf.WrapOptional {
		t = f.typ(v.Right)
	}
	f.call(name, t, v.Left, v.Right)
}

func (f *implicitFinder) builtin(v *ast.CallExpr) {
	inf := f.bm.ExprInfos[v]
	if inf == nil || inf.CallKind != CallBuiltinFunc && inf.CallKind != CallBuiltinMethod {
		return
	}
	switch inf.BuiltinName {
	case "print", "println", "eprint", "eprintln", "panic":
		for _, x := range v.Args {
			f.call("to_string", f.typ(x), x)
		}
		return
	case "assert":
		// A failed `assert(a == b)` shows both.
		if b, ok := unwrapExprWrappers(v.Args[0]).(*ast.BinaryExpr); ok {
			f.call("to_string", f.typ(b.Left), b.Left)
			f.call("to_string", f.typ(b.Right), b.Right)
		}
		return
	}
	if inf.MethodRecv == nil {
		return
	}
	recv := f.typ(inf.MethodRecv)
	switch _, name, _ := strings.Cut(inf.BuiltinName, "."); name {
	case "copy", "to_string", "hash":
		f.call(name, recv, inf.MethodRecv)
	case "contains":
		f.call("eq", recv, append([]ast.Expr{inf.MethodRecv}, v.Args...)...)
	default:
		if inf.Type != nil && !inf.Type.IsPlain() { // some return a copy of a part
			f.call("copy", inf.Type, nil)
		}
	}
}

// collect finds the calls that add the results of a loop to a collection.
func (f *implicitFinder) collect(e ast.Expr) {
	t := f.typ(e)
	switch types.CollView(t).(type) {
	case nil, *types.Primitive, *types.Optional:
	case *types.Set, *types.Map:
		f.call("insert", t, nil)
	default:
		f.call("push", t, nil)
	}
}

// call adds the calls of the method name that are made for a value of type t.
func (f *implicitFinder) call(name string, t types.Type, args ...ast.Expr) {
	f.seen = nil
	f.find(name, t, nil, args)
}

func (f *implicitFinder) find(name string, t types.Type, path []implicitStep, args []ast.Expr) {
	if _, ok := t.(*types.Primitive); ok || t == nil {
		return
	}
	fi := f.a.Prog.LookupConcreteMethod(t, name)
	if fi == nil && name == "eq" {
		fi = f.a.Prog.LookupConcreteMethod(t, "cmp")
	}
	if fi != nil {
		f.add(fi, path, args...)
		return
	}
	in := func(step string, t types.Type) {
		f.find(name, t, append(path[:len(path):len(path)], implicitStep{step, t}), args)
	}
	if el, ok := f.a.pointee(t); ok {
		in("", el)
		return
	}
	switch v := t.(type) {
	case *types.Distinct:
		f.find(name, v.Base, path, args)
	case *types.Optional:
		in("?", v.Elem)
	case *types.StackArray:
		in("[]", v.Elem)
	case *types.Vector:
		in("[]", v.Elem)
	case *types.Interface:
		f.behind(v, name, path, args...)
	case *types.Func:
		if name != "copy" || !v.Closure || f.visited(name, v) {
			return
		}
		for _, li := range f.a.Prog.Lambdas {
			if closureKey(li.Sig) == closureKey(v) {
				for _, c := range li.Captures {
					f.find(name, c.Type, nil, []ast.Expr{nil})
				}
			}
		}
	}
}

// visited reports whether the method name was looked for behind t before.
func (f *implicitFinder) visited(name string, t types.Type) bool {
	k := name + " " + typeKey(t)
	if f.seen[k] {
		return true
	}
	if f.seen == nil {
		f.seen = map[string]bool{}
	}
	f.seen[k] = true
	return false
}

// behind adds the calls of the method name of an interface.
func (f *implicitFinder) behind(t types.Type, name string, path []implicitStep, args ...ast.Expr) {
	ifc, ok := t.(*types.Interface)
	if !ok || f.visited(name, t) {
		return
	}
	for _, vt := range f.a.behind(ifc) {
		f.find(name, vt.Concrete, path, args)
	}
}

func (f *implicitFinder) add(fi *FuncInstance, path []implicitStep, args ...ast.Expr) {
	c := implicitCall{fi: fi, args: args, path: path}
	for _, e := range args {
		if e != nil {
			c.span = e.GetSpan()
			break
		}
	}
	f.calls = append(f.calls, c)
}
