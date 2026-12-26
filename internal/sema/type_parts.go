package sema

import (
	"slices"

	"lowlight/internal/types"
)

// What a type is made of. Passes that look for something in a type go through its parts with these, and only
// say what is special about their question.

// eachPart calls f for the types that t consists of directly, until f returns true, and reports whether it
// did. These are the types of its elements, fields and payloads, and what a raw pointer points at.
func eachPart(t types.Type, f func(types.Type) bool) bool {
	switch v := types.CollView(t).(type) {
	case *types.Optional:
		return f(v.Elem)
	case *types.Vector:
		return f(v.Elem)
	case *types.StackArray:
		return f(v.Elem)
	case *types.Ptr:
		return f(v.Elem)
	case *types.Set:
		return f(v.Elem)
	case *types.Map:
		return f(v.Key) || f(v.Value)
	case *types.Distinct:
		return f(v.Base)
	case *types.Tuple:
		return slices.ContainsFunc(v.Elems, f)
	case *types.Enum:
		return slices.ContainsFunc(v.Variants, func(vr types.EnumVariant) bool { return vr.Payload != nil && f(vr.Payload) })
	case *types.Struct:
		return slices.ContainsFunc(v.Fields, func(fd types.StructField) bool { return f(fd.Type) })
	}
	return false
}

// eachOwnPart does the same for all that a t may hold itself. That includes what its type doesn't show: the
// value of an interface, and what a closure has captured.
func (a *Analyzer) eachOwnPart(t types.Type, f func(types.Type) bool) bool {
	switch v := t.(type) {
	case *types.Interface:
		return slices.ContainsFunc(a.behind(v), func(vt *VTableImpl) bool { return f(vt.Concrete) })
	case *types.Func:
		return slices.ContainsFunc(a.lambdasLike(v), func(li *LambdaInfo) bool {
			return slices.ContainsFunc(li.Captures, func(c Capture) bool { return !c.Borrowed && f(c.Type) })
		})
	}
	return eachPart(t, f)
}
