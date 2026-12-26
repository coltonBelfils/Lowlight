package sema

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"lowlight/internal/ast"
	"lowlight/internal/diag"
)

// The scan of what code uses (body_uses.go) walks the syntax tree itself, so it can forget a construct. Here
// it is compared with what the checker noted for the expressions, for all of std and the examples.
func TestScanFindsAllUses(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	entries, err := filepath.Glob(filepath.Join(root, "examples", "*.ll"))
	if err != nil || len(entries) == 0 {
		t.Fatalf("no examples: %v", err)
	}
	dirs, err := os.ReadDir(filepath.Join(root, "std"))
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range dirs {
		if d.IsDir() && d.Name() != "json" { // which doesn't compile yet
			entries = append(entries, filepath.Join(root, "std", d.Name()))
		}
	}
	for _, entry := range entries {
		t.Run(filepath.Base(entry), func(t *testing.T) {
			t.Parallel()
			rep := diag.NewReporter()
			_, a := runCheckWithOptionsAndAnalyzer(CheckOptions{EntryPath: entry, StdDir: filepath.Join(root, "std")}, rep)
			if rep.HasErrors() {
				t.Skipf("has errors:\n%s", rep.Format())
			}
			// Several bodies share one BodyMaps, such as all top-level initializers.
			found := map[*BodyMaps][]*codeUses{}
			for _, fi := range a.bodies() {
				found[fi.BodyMaps] = append(found[fi.BodyMaps], a.usesOf(fi))
			}
			for _, tv := range a.Prog.TopVars {
				found[a.Prog.TopBodyMaps] = append(found[a.Prog.TopBodyMaps], a.usesOfTop(tv))
			}
			for bm, us := range found {
				for i := 0; i < len(us); i++ { // the closures in them have the same BodyMaps
					for _, li := range us[i].lits {
						us = append(us, a.usesOfClosure(li))
					}
				}
				checkUses(t, a, bm, us)
			}
		})
	}
}

func checkUses(t *testing.T, a *Analyzer, bm *BodyMaps, us []*codeUses) {
	has := func(f func(*codeUses) bool) bool { return slices.ContainsFunc(us, f) }
	// What has run at compile time isn't in the program.
	atComptime := func(e ast.Expr) bool {
		at := e.GetSpan().Start
		for c := range bm.ComptimeVals {
			sp := c.GetSpan()
			if sp.Start.File == at.File && sp.Start.Offset <= at.Offset && at.Offset < sp.End.Offset {
				return true
			}
		}
		return false
	}
	miss := func(e ast.Expr, what string) {
		if atComptime(e) {
			return
		}
		p := e.GetSpan().Start
		t.Errorf("%s: %s isn't in what %s uses", fmt.Sprintf("%s:%d:%d", p.File, p.Line, p.Col), what, us[0].name)
	}
	for e, inf := range bm.ExprInfos {
		if inf.Pointer != nil && !has(func(u *codeUses) bool { return u.refs }) {
			miss(e, "following a pointer")
		}
		for _, fi := range []*FuncInstance{inf.TargetFunc, inf.OpMethod} {
			if fi != nil && !has(func(u *codeUses) bool { return slices.Contains(u.calls, fi) }) {
				miss(e, "a call of "+fi.Name)
			}
		}
		if _, ok := e.(*ast.IdentExpr); ok && a.topVarMap[inf.Sym] != nil &&
			!has(func(u *codeUses) bool {
				return slices.ContainsFunc(u.tops, func(m topMention) bool { return m.v == inf.Sym })
			}) {
			miss(e, "the value "+inf.Sym.Name)
		}
		if _, ok := e.(*ast.CallExpr); ok {
			switch inf.CallKind {
			case CallInterfaceMethod:
				if !has(func(u *codeUses) bool {
					return slices.ContainsFunc(u.meths, func(m ifaceMethod) bool { return m.name == inf.InterfaceMeth.Name })
				}) {
					miss(e, "the method "+inf.InterfaceMeth.Name)
				}
			case CallClosureValue:
				if !has(func(u *codeUses) bool { return len(u.sigs) > 0 }) {
					miss(e, "a call of a closure")
				}
			}
		}
		if li := inf.Lambda; li != nil && li.BodyMaps != nil && !has(func(u *codeUses) bool { return slices.Contains(u.lits, li) }) {
			miss(e, "a closure")
		}
	}
}
