package sema

import (
	"fmt"
	"slices"

	"lowlight/internal/diag"
	"lowlight/internal/types"
)

// CanUseField reports whether code in mod may use the field called name of st. A field whose name starts
// with `_` is private to its package. The fields of the prelude's collections are private to std: they say
// where the elements are and how many there are, so changing one would let safe code read past the end.
func (prog *CheckedProgram) CanUseField(mod *Module, st *types.Struct, name string) bool {
	if prog.SamePackageDir(mod, st.PkgDir, "") || prog.SamePackage(mod, prog.StructMods[st]) {
		return true
	}
	if isCollectionStruct(st) {
		return isStdModule(mod)
	}
	return IsExported(name)
}

func isCollectionStruct(st *types.Struct) bool {
	return slices.Contains([]string{"list", "array", "set", "map"}, st.Lang)
}

func isStdModule(mod *Module) bool { return mod != nil && mod.Pkg != nil && mod.Pkg.IsStd }

// checkFieldUse reports a field of st that the code being checked can't use, and whether it can.
func (fc *funcChecker) checkFieldUse(st *types.Struct, name string, span diag.Span) bool {
	if fc.a.Prog.CanUseField(fc.mod, st, name) {
		return true
	}
	if isCollectionStruct(st) {
		fc.reportCollectionField(st, name, span)
	} else {
		fc.a.Rep.Errorf(span, "cannot access unexported field %q of struct %s outside its package", name, st)
	}
	return false
}

// reportCollectionField reports the use of a field of the list, array, set or map type t outside std.
func (fc *funcChecker) reportCollectionField(t types.Type, name string, span diag.Span) {
	hint := "it says how the collection stores its elements; use the collection's methods"
	if name == "len" || name == "cap" {
		hint = fmt.Sprintf("call the method: `%s()`", name)
	}
	fc.a.Rep.ErrorWithHint(span, fmt.Sprintf("cannot use field `%s` of %s here: it is private to the standard library", name, t), hint)
}
