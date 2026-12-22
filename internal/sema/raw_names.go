package sema

import (
	"fmt"
	"path/filepath"
	"strings"

	"lowlight/internal/ast"
	"lowlight/internal/diag"
	"lowlight/internal/types"
)

// std/raw is the only place that names raw memory: `Ptr[T]`, allocation, atomics and the C helpers.
//
// The compiler implements the lowest operations itself. std/raw declares each of them all the same,
// with its documentation, and marks the declaration with `@lang("raw.alloc")` or, for a method of
// Ptr, `@lang("ptr.add")`. A call to such a declaration never runs its body: it is checked by
// checkRawCall and checkPtrMethod and lowered to the operation.
//
// std/core is built on raw memory and std/raw uses prelude types such as `string`, so the two are
// loaded together: each sees the other's exported names unqualified. Every other file has to
// `import "std/raw"`. This is the only special case in the package loader.

// rawFuncOps and ptrMethodOps are the operations std/raw may name with `@lang`.
var rawFuncOps = map[string]bool{
	"raw.alloc": true, "raw.alloc_uninit": true, "raw.realloc": true, "raw.free": true,
	"raw.null": true, "raw.from_addr": true, "raw.addr_of": true, "raw.ref_at": true, "raw.view_at": true,
	"raw.copy_bytes": true, "raw.zero_bytes": true, "raw.fill_bytes": true,
	"raw.fn_at": true, "raw.fn_addr": true, "raw.c_str": true, "raw.syscall": true,
}

var ptrMethodOps = map[string]bool{
	"ptr.add": true, "ptr.cast": true, "ptr.addr": true, "ptr.is_null": true, "ptr.read": true, "ptr.write": true,
}

func (a *Analyzer) rawDir() string {
	return filepath.Join(filepath.Clean(a.StdDir), "raw")
}

// isCoreUnit reports whether the package is one of the two that are compiled as one unit.
func isCoreUnit(id string) bool { return id == "std/core" || id == "std/raw" }

// loadRaw loads std/raw, whether or not anything imports it, and shows its names to std/core.
func (a *Analyzer) loadRaw(isEntry bool) {
	a.rawPkg = a.loadPackageDir(a.rawDir(), "std/raw", "raw", true, false, isEntry, false, diag.Span{})
	if a.rawPkg == nil {
		return
	}
	for _, mod := range a.corePkg.Files {
		mod.Imports = append(mod.Imports, a.rawPkg.PrimaryMod)
	}
}

func (a *Analyzer) inRaw(mod *Module) bool {
	return mod != nil && mod.Pkg != nil && mod.Pkg == a.rawPkg
}

// rawOp returns the operation a declaration in std/raw names with `@lang`, or "".
func (a *Analyzer) rawOp(mod *Module, attrs []ast.Attribute, ops map[string]bool) string {
	if !a.inRaw(mod) {
		return ""
	}
	attr := ast.FindAttribute(attrs, "lang")
	if attr == nil || len(attr.Args) == 0 {
		return ""
	}
	name := strings.Trim(attr.Args[0], "\"")
	if ops[name] || strings.HasPrefix(name, "raw.atomic_") && atomicIntrinsics[name] != nil {
		return name
	}
	a.Rep.Errorf(attr.Span, "unknown raw operation @lang(%q)", name)
	return ""
}

// missingImportHint explains a use of `name.something` where name is a package of std that the file
// doesn't import. It returns "" for any other name.
func (a *Analyzer) missingImportHint(mod *Module, name string) string {
	if mod == nil || mod.Aliased[name] != nil || name == "core" || !IsExported(name) || !a.packageDirExists(filepath.Join(a.StdDir, name)) {
		return ""
	}
	return fmt.Sprintf("add `import \"std/%s\"`", name)
}

func (a *Analyzer) reportUnknownType(mod *Module, v *ast.NamedType) {
	msg := fmt.Sprintf("unknown type %q", v.Name)
	if hint := a.missingImportHint(mod, v.Module); v.Module != "" && hint != "" {
		a.Rep.ErrorWithHint(v.Span, fmt.Sprintf("unknown type `%s.%s`", v.Module, v.Name), hint)
		return
	}
	a.Rep.Errorf(v.Span, "%s", msg)
}

// resolvePtrType resolves `raw.Ptr[T]`. The compiler builds the type itself; std/raw's declaration
// gives it its name, its documentation and its methods.
func (a *Analyzer) resolvePtrType(mod *Module, v *ast.NamedType, subst map[string]types.Type, allowSelf bool) types.Type {
	if len(v.TypeArgs) != 1 {
		a.Rep.Errorf(v.Span, "`raw.Ptr[T]` takes exactly 1 type argument")
		return types.TypeInvalid
	}
	elem := a.resolveValueType(mod, v.TypeArgs[0], subst, allowSelf)
	if elem == types.TypeInvalid {
		return types.TypeInvalid
	}
	return &types.Ptr{Elem: elem}
}
