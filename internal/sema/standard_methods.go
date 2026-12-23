package sema

import (
	"fmt"

	"lowlight/internal/diag"
	"lowlight/internal/types"
)

// Printing, copying, comparing and hashing call a method that a type may define: the one of `Printable`,
// `Copyable`, `Equatable`, `Comparable` or `Hashable`. A method with one of these names and another
// signature is an ordinary method, which only code that names it calls.

// isStandard reports whether fi has the signature that the interface with a method called name asks
// for. ret is fi's result, or nil if that isn't known yet.
func isStandard(fi *FuncInstance, name string, ret types.Type) bool {
	var want types.Type
	params := 1
	switch name {
	case "to_string":
		want = types.TypeString
	case "copy":
	case "hash":
		want = types.TypeU64
	case "eq":
		want, params = types.TypeBool, 2
	case "cmp":
		want, params = types.TypeInt, 2
	default:
		return true
	}
	sig := fi.Sig
	if sig == nil || len(sig.Params) != params || sig.Params[0].Mode != types.ModeRead {
		return false
	}
	// The first parameter may have another name than `self`.
	self := sig.Params[0].Type
	if fi.RecvType != nil && !self.Equals(fi.RecvType) {
		return false
	}
	if params == 2 && (sig.Params[1].Mode != types.ModeRead || !sig.Params[1].Type.Equals(self)) {
		return false
	}
	if want == nil {
		want = self
	}
	// Whoever calls the method destroys the result, so it can't be lent.
	return !sig.Loan && (ret == nil || ret == types.TypeInvalid || ret.Equals(want))
}

// standardMethod returns t's method called name if it does what the interface of std/core asks for.
func (a *Analyzer) standardMethod(t types.Type, name string) *FuncInstance {
	fi := a.LookupMethod(t, name, nil, diag.Span{})
	if fi == nil {
		return nil
	}
	ret := fi.Sig.Ret
	if fi.RetInferred && fi.InferState != 1 { // 1: being checked now
		ret = a.ensureFuncRetResolved(fi, diag.Span{})
	}
	if !isStandard(fi, name, ret) {
		return nil
	}
	return fi
}

// standardHint explains why the method of t called name isn't used, or returns "" if t has none.
func (a *Analyzer) standardHint(t types.Type, name string) string {
	fi := a.LookupMethod(t, name, nil, diag.Span{})
	if fi == nil || a.standardMethod(t, name) != nil {
		return ""
	}
	sig := map[string]string{
		"to_string": "fn(self) string",
		"copy":      "fn(self) " + t.String(),
		"hash":      "fn(self) u64",
		"eq":        "fn(self, other: " + t.String() + ") bool",
		"cmp":       "fn(self, other: " + t.String() + ") int",
	}[name]
	if fi.Sig.Loan {
		return fmt.Sprintf("its `%s` lends the result; it has to give a new one: `%s`", name, sig)
	}
	return fmt.Sprintf("its `%s` has another signature than `%s`, so it is used only by name", name, sig)
}
