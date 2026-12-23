package lsp

import (
	"fmt"
	"strings"

	"lowlight/internal/ast"
	"lowlight/internal/sema"
	"lowlight/internal/types"
)

// signature returns the parameters and the result of a function as they are written in its declaration, with
// `scoped` and what it names: `task: scoped(crew) own cl()`, `scoped(a, b) User`. method tells whether the
// first parameter is the receiver. ret is "" if there is no result. ty writes a type.
func signature(f *types.Func, method bool, ty func(types.Type) string) (params []string, ret string) {
	name := func(i int) string {
		if n := f.Params[i].Name; n != "" {
			return n
		}
		if i == 0 && method {
			return "self"
		}
		return fmt.Sprintf("p%d", i+1)
	}
	// scoped writes the word with the names of the parameters in set, or without if it is only the receiver.
	scoped := func(set types.ParamSet) string {
		var names []string
		for i := range f.Params {
			if set.Has(i) {
				names = append(names, name(i))
			}
		}
		if len(names) == 0 || method && len(names) == 1 && set.Has(0) {
			return "scoped "
		}
		return "scoped(" + strings.Join(names, ", ") + ") "
	}
	for i, p := range f.Params {
		if i == 0 && method {
			params = append(params, p.Mode.Prefix()+"self")
			continue
		}
		words := p.Prefix()
		if p.KeptBy != 0 {
			words = scoped(p.KeptBy) + p.Mode.Prefix()
		}
		params = append(params, name(i)+": "+words+ty(p.Type))
	}
	if f.Ret == nil || f.Ret.Equals(types.TypeVoid) {
		return params, ""
	}
	if ret = ty(f.Ret); types.HasProps(f.Ret) {
		ret = "(" + ret + ")"
	}
	if f.ScopedRet {
		ret = scoped(f.From) + ret
	}
	return params, ret
}

// signatureText writes a signature: `fn(self, n: int) scoped User`.
func signatureText(f *types.Func, method bool, ty func(types.Type) string) string {
	params, ret := signature(f, method, ty)
	return callText("fn", params, ret)
}

// callText writes name(params) ret.
func callText(name string, params []string, ret string) string {
	s := name + "(" + strings.Join(params, ", ") + ")"
	if ret != "" {
		s += " " + ret
	}
	return s
}

// hasReceiver reports whether the first parameter of fi is a receiver.
func hasReceiver(fi *sema.FuncInstance) bool {
	return fi.IsMethod && !fi.IsStaticAssoc && len(fi.Sig.Params) > 0
}

// namedSig returns the signature of fi, with the names of its parameters.
func namedSig(fi *sema.FuncInstance) *types.Func {
	sig := *fi.Sig
	sig.Params = append([]types.FuncParam(nil), sig.Params...)
	for i := range sig.Params {
		if sig.Params[i].Name == "" && i < len(fi.ParamNames) {
			sig.Params[i].Name = fi.ParamNames[i]
		}
	}
	return &sig
}

// interfaceMethodFunc returns the signature of a method that an interface requires, with its receiver.
func interfaceMethodFunc(m types.InterfaceMethod) *types.Func {
	recv := types.FuncParam{Name: "self", Mode: m.RecvMode, Type: types.TypeSelf}
	return &types.Func{Params: append([]types.FuncParam{recv}, m.Params...), Ret: m.Ret, ScopedRet: m.ScopedRet, From: m.From}
}

// receiverWord writes the receiver of a method declared with mode m.
func receiverWord(m ast.ReceiverMode) string {
	switch m {
	case ast.RecvMut:
		return "&self"
	case ast.RecvOwn:
		return "own self"
	}
	return "self"
}

// inOptChain returns f with the result it has after `?.`: an optional one.
func inOptChain(f *types.Func, optChain bool) *types.Func {
	if !optChain || f.Ret == nil || f.Ret.Equals(types.TypeVoid) {
		return f
	}
	g := *f
	g.Ret = types.NewOptional(f.Ret)
	return &g
}
