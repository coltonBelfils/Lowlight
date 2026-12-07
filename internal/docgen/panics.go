package docgen

import (
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strings"

	"lowlight/internal/ast"
)

// MissingPanicsDoc records a public function or method whose body can panic but whose doc
// comment has no `# Panics` section.
type MissingPanicsDoc struct {
	File     string
	Line     int
	ItemName string
	Reason   string // the first panicking construct found, e.g. "calls panic" or "calls must_get"
}

func (m MissingPanicsDoc) String() string {
	return fmt.Sprintf("%s:%d: %s can panic (%s) but its doc comment has no `# Panics` section",
		m.File, m.Line, m.ItemName, m.Reason)
}

var panicsHeadingRe = regexp.MustCompile(`(?m)^\s*#+\s*Panics\s*$`)

// hasPanicsSection reports whether doc contains a `# Panics` heading.
func hasPanicsSection(doc string) bool {
	return panicsHeadingRe.MatchString(doc)
}

// LintPanics returns the public functions and methods in targetMods (every indexed module when
// targetMods is empty) whose bodies can panic but whose docs lack a `# Panics` section.
//
// A body "can panic" when it directly calls `panic`, `unwrap`, `expect`, or a `must_*` function or
// method, or ends a result chain with `default panic`. The check is syntactic and does not follow
// calls into other functions, and nested function literals are skipped: a closure that panics only
// panics when something calls it. Implicit traps such as `c[i]` indexing, slicing, and division are
// not counted, since nearly every function has them and their failure is documented by the
// operation itself.
func (idx *SymbolIndex) LintPanics(targetMods map[string]bool) []MissingPanicsDoc {
	var paths []string
	for p := range idx.ModFiles {
		if len(targetMods) == 0 || targetMods[p] {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)

	var out []MissingPanicsDoc
	check := func(file string, line int, name, doc string, body ast.Expr) {
		if body == nil || hasPanicsSection(doc) {
			return
		}
		if reason := findPanic(body); reason != "" {
			out = append(out, MissingPanicsDoc{File: file, Line: line, ItemName: name, Reason: reason})
		}
	}
	for _, path := range paths {
		decls := idx.ActiveDecls[path]
		if decls == nil {
			if f := idx.ModFiles[path]; f != nil {
				decls = f.Decls
			}
		}
		// The fallback path walks every branch of a top-level `comptime if`, as ValidateLinks does.
		var flat []ast.Decl
		var flatten func([]ast.Decl)
		flatten = func(ds []ast.Decl) {
			for _, d := range ds {
				if ci, ok := d.(*ast.TopComptimeIfDecl); ok {
					flatten(ci.ThenDecls)
					if ci.ElseIf != nil {
						flatten([]ast.Decl{ci.ElseIf})
					}
					flatten(ci.ElseDecls)
					continue
				}
				flat = append(flat, d)
			}
		}
		flatten(decls)
		for _, d := range flat {
			switch v := d.(type) {
			case *ast.MethodDecl:
				if isPrivateOrTestOnly(v.Name, v.Attributes) || strings.HasPrefix(v.RecvType, "_") ||
					ast.FindAttribute(v.Attributes, "test_only") != nil {
					continue
				}
				check(path, v.Span.Start.Line, v.RecvType+"."+v.Name, v.Doc, v.Body)
			case *ast.VarDecl:
				if (!v.IsBind && !v.IsConst) || isPrivateOrTestOnly(v.Name, v.Attributes) ||
					ast.FindAttribute(v.Attributes, "test_only") != nil {
					continue
				}
				if fl, ok := v.Value.(*ast.FuncLit); ok {
					check(path, v.Span.Start.Line, v.Name, v.Doc, fl.Body)
				}
			}
		}
	}
	return out
}

var astPkgPath = reflect.TypeOf(ast.CallExpr{}).PkgPath()

// findPanic walks an expression tree and describes the first construct that panics, or returns "".
//
// It walks by reflection so that it keeps up with new AST node types without a hand-written
// visitor; it only needs to recognize the few node shapes that panic.
func findPanic(root ast.Expr) string {
	reason := ""
	var walk func(v reflect.Value)
	walk = func(v reflect.Value) {
		if reason != "" || !v.IsValid() {
			return
		}
		switch v.Kind() {
		case reflect.Interface, reflect.Pointer:
			if v.IsNil() {
				return
			}
			if v.Kind() == reflect.Pointer && v.Type().Elem().Kind() == reflect.Struct {
				switch n := v.Interface().(type) {
				case *ast.FuncLit:
					// root is a function's body, so any literal here is nested, and a nested
					// function only panics when something calls it.
					return
				case *ast.CallExpr:
					if r := panicCallReason(n); r != "" {
						reason = r
						return
					}
				case *ast.MatchExpr:
					if n.DefaultPanic {
						reason = "uses `default panic`"
						return
					}
				}
			}
			walk(v.Elem())
		case reflect.Struct:
			for i := 0; i < v.NumField(); i++ {
				f := v.Field(i)
				if !v.Type().Field(i).IsExported() {
					continue
				}
				if mayHoldNodes(f.Type()) {
					walk(f)
				}
			}
		case reflect.Slice, reflect.Array:
			if !mayHoldNodes(v.Type().Elem()) {
				return
			}
			for i := 0; i < v.Len(); i++ {
				walk(v.Index(i))
			}
		}
	}
	walk(reflect.ValueOf(root))
	return reason
}

// mayHoldNodes reports whether a value of type t can contain AST expressions or statements, so
// the walk can skip spans, strings, and other leaves.
func mayHoldNodes(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Interface:
		return true
	case reflect.Pointer:
		return t.Elem().Kind() == reflect.Struct && t.Elem().PkgPath() == astPkgPath
	case reflect.Slice, reflect.Array:
		return mayHoldNodes(t.Elem())
	case reflect.Struct:
		return t.PkgPath() == astPkgPath
	}
	return false
}

// panicCallReason describes call if it is a direct call that panics, or returns "".
func panicCallReason(call *ast.CallExpr) string {
	name := ""
	switch c := call.Callee.(type) {
	case *ast.IdentExpr:
		name = c.Name
		if name == "panic" {
			return "calls panic"
		}
	case *ast.MemberExpr:
		name = c.Member
		if name == "unwrap" || name == "expect" {
			return "calls " + name
		}
	}
	if strings.HasPrefix(name, "must_") {
		return "calls " + name
	}
	return ""
}
