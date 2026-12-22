package ir

import (
	"fmt"
	"strings"

	"lowlight/internal/ast"
	"lowlight/internal/diag"
	"lowlight/internal/sema"
)

// InstrLine says which source position the instructions after it come from. Lowering emits it
// only with Program.DebugInfo. It ends where the instruction list does: an `if` starts both of its
// branches at the position of its condition.
type InstrLine struct {
	Pos diag.Pos
	// Resume marks a return to the position of an enclosing construct whose body just ended. The
	// bookkeeping that follows (copying the result out, dropping temporaries) is no step of its
	// own, or a debugger would jump back to the `if` line after each branch.
	Resume bool
	Scope  *DebugScope
}

func (*InstrLine) irInstr() {}

// DebugScope is the part of a function in which a set of variables is visible. A nil scope is the
// whole function.
type DebugScope struct {
	Parent  *DebugScope
	Pos     diag.Pos
	HasVars bool
}

// DebugVar describes a source variable to a debugger.
type DebugVar struct {
	Name  string
	Pos   diag.Pos
	Scope *DebugScope
	Moved bool // something moves the value out of it
}

// bindLocal makes loc the storage of variable sym.
func (fl *funcLowerer) bindLocal(sym *sema.Symbol, loc *Local) {
	fl.symLocals[sym] = loc
	// Hidden variables have names no program can write, such as `lock subject`.
	if !fl.debugInfo() || sym.Name == "_" || strings.Contains(sym.Name, " ") {
		return
	}
	loc.Debug = &DebugVar{Name: sym.Name, Pos: fl.pos}
	if !loc.IsParam {
		loc.Debug.setScope(fl.scope)
	}
}

func (v *DebugVar) setScope(s *DebugScope) {
	v.Scope = s
	if s != nil {
		s.HasVars = true
	}
}

// openScope starts a scope at e for variables declared from here on and for syms, which a header
// already declared. The returned func ends it.
func (fl *funcLowerer) openScope(e ast.Expr, syms ...*sema.Symbol) (end func()) {
	if !fl.debugInfo() || e == nil {
		return func() {}
	}
	outer := fl.scope
	fl.scope = &DebugScope{Parent: outer, Pos: e.GetSpan().Start}
	for _, sym := range syms {
		if loc := fl.symLocals[sym]; sym != nil && loc != nil && loc.Debug != nil {
			loc.Debug.setScope(fl.scope)
		}
	}
	return func() { fl.scope = outer }
}

// declared starts a scope for the variables of s, which were just given their values: a debugger
// must not show them before that. It ends with the enclosing scope.
func (fl *funcLowerer) declared(s *ast.VarStmt) {
	if !fl.debugInfo() {
		return
	}
	syms := fl.bm.UnpackVarSymbols[s]
	if !s.IsUnpack {
		syms = []*sema.Symbol{fl.bm.VarSymbols[s]}
	}
	fl.openScope(s.Value, syms...)
}

// LowerOptions selects how Lower treats a program.
type LowerOptions struct {
	Release   bool
	TestMode  bool
	DebugInfo bool
}

func (fl *funcLowerer) debugInfo() bool {
	return fl.registerThunk != nil && fl.registerThunk.irp != nil && fl.registerThunk.irp.DebugInfo
}

// mark records that the next instructions come from pos.
func (fl *funcLowerer) mark(pos diag.Pos) { fl.emitLine(pos, false) }

func (fl *funcLowerer) emitLine(pos diag.Pos, resume bool) {
	if !fl.debugInfo() || pos.Line <= 0 {
		return
	}
	fl.pos = pos
	// Nothing after a jump runs, and callers look for the jump at the end of the list.
	if !endsWithTerm(fl.curInstrs()) {
		fl.emit(&InstrLine{Pos: pos, Resume: resume, Scope: fl.scope})
	}
}

func (fl *funcLowerer) markExpr(e ast.Expr) {
	if e != nil && fl.debugInfo() {
		fl.mark(e.GetSpan().Start)
	}
}

// markEnd moves to the closing brace of block e, where its locals are dropped.
func (fl *funcLowerer) markEnd(e ast.Expr) {
	if !fl.debugInfo() {
		return
	}
	if u, ok := e.(*ast.UnsafeExpr); ok {
		fl.markEnd(u.Expr)
		return
	}
	b, ok := e.(*ast.BlockExpr)
	if !ok {
		return
	}
	end := b.Span.End
	if end.File == "" {
		end.File = b.Span.Start.File
	}
	if end.Col > 1 {
		end.Col-- // spans are half-open
	}
	fl.mark(end)
}

// enterConstruct marks the header of e, an expression with bodies of its own. header goes back to
// that position between the bodies, and leave goes back to where the enclosing code was.
func (fl *funcLowerer) enterConstruct(e ast.Expr) (header, leave func()) {
	if !fl.debugInfo() {
		return func() {}, func() {}
	}
	outer, at := fl.pos, e.GetSpan().Start
	fl.mark(at)
	return func() { fl.emitLine(at, true) }, func() { fl.emitLine(outer, true) }
}

// callPos is the position a call is reported at: the method name's line in a chain that spans
// several lines, else the start of the call.
func callPos(call *ast.CallExpr) diag.Pos {
	pos := call.Span.Start
	if m, ok := call.Callee.(*ast.MemberExpr); ok && m.Span.End.Line > pos.Line {
		end := m.Span.End
		pos.Line = end.Line
		pos.Col = max(1, end.Col-len(m.Member))
	}
	return pos
}

func closureDebugName(reg *thunkRegistry, li *sema.LambdaInfo) string {
	name := fmt.Sprintf("closure at line %d", li.Lit.Span.Start.Line)
	if in := reg.closureIn[li]; in != "" {
		return in + "." + name
	}
	return name
}
