package codegen

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"lowlight/internal/diag"
	"lowlight/internal/ir"
	"lowlight/internal/sema"
	"lowlight/internal/types"
)

// debugInfo builds the DWARF metadata of one LLVM module. A nil *debugInfo emits nothing.
//
// The compile unit says C11 because lldb only fully supports languages it knows: it then shows
// variables named `next?` and types named `?int`, and evaluates simple expressions over them.
type debugInfo struct {
	g     *llvmEmitter
	first int // the number of nodes[0]
	next  int
	nodes []string
	ids   map[string]int // node text to number, for nodes that may be shared
	cu    int
	// mainFile is the file of the compile unit.
	mainFile int
	types    map[string]int

	// The function being emitted; scope is 0 outside one that has debug info.
	scope     int
	scopeFile string
	scopeLine int
	scopes    map[*ir.DebugScope]int
	loc       int // the !DILocation of the instructions being written
	base      ir.InstrLine

	// holders has a pointer to each variable that a move can empty. The debugger reads the variable
	// through it; a move points it at @ll_dbg_moved, which holds zeros and takes movedSize bytes.
	holders   map[*ir.Local]string
	movedSize int

	usesDeclare bool
	// globals lists the DIGlobalVariableExpression of each global; the compile unit must list them.
	globals []string
}

func newDebugInfo(g *llvmEmitter) *debugInfo {
	if !g.prog.DebugInfo {
		return nil
	}
	// The extern header metadata takes the first numbers.
	first := len(g.prog.ExternHeaders)
	d := &debugInfo{g: g, first: first, next: first, ids: make(map[string]int), types: make(map[string]int)}
	main := "lowlight"
	for _, fn := range g.prog.Funcs {
		if fn.File != "" && (g.unitMode == UnitStandalone || g.defineFuncs[fn.CName]) {
			main = fn.File
			break
		}
	}
	if g.unitMode != UnitPackage && g.prog.MainFunc != nil && g.prog.MainFunc.File != "" {
		main = g.prog.MainFunc.File
	}
	d.mainFile = d.file(main)
	d.cu = d.distinct("!DICompileUnit(language: DW_LANG_C11, file: !%d, producer: \"lowlight\", isOptimized: %t, runtimeVersion: 0, emissionKind: FullDebug, splitDebugInlining: false, nameTableKind: None)",
		d.mainFile, g.prog.Release)
	return d
}

// node returns the number of a metadata node, sharing nodes with the same text.
func (d *debugInfo) node(format string, args ...any) int {
	text := fmt.Sprintf(format, args...)
	if id, ok := d.ids[text]; ok {
		return id
	}
	id := d.add(text)
	d.ids[text] = id
	return id
}

func (d *debugInfo) distinct(format string, args ...any) int {
	return d.add("distinct " + fmt.Sprintf(format, args...))
}

func (d *debugInfo) add(text string) int {
	id := d.next
	d.next++
	d.nodes = append(d.nodes, text)
	return id
}

// file returns the DIFile of path. Debuggers match breakpoints by name and open the file from its
// directory, so both must be absolute.
func (d *debugInfo) file(path string) int {
	path = debugPath(d.g.prog, path)
	return d.node(`!DIFile(filename: "%s", directory: "%s")`,
		escapeLLVMMetaString(filepath.Base(path)), escapeLLVMMetaString(filepath.Dir(path)))
}

// isStd reports whether path belongs to the standard library, unless the program is that std package
// itself. Debuggers step over functions named `std.NAME`.
func (d *debugInfo) isStd(path string) bool {
	checked := d.g.prog.Checked
	if checked == nil || checked.StdDir == "" {
		return false
	}
	dir := absPath(filepath.Dir(path))
	rel, err := filepath.Rel(absPath(checked.StdDir), dir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	return checked.EntryMod == nil || absPath(filepath.Dir(checked.EntryMod.Path)) != dir
}

// debugPath is path as debug info records it: absolute, with Program.DebugPrefixMap applied.
func debugPath(prog *ir.Program, path string) string {
	path = absPath(path)
	for _, m := range prog.DebugPrefixMap {
		if rest, ok := strings.CutPrefix(path, m[0]); ok && (rest == "" || rest[0] == filepath.Separator || strings.HasSuffix(m[0], string(filepath.Separator))) {
			return m[1] + rest
		}
	}
	return path
}

func absPath(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		return abs
	}
	return path
}

// beginFunction starts fn and returns what goes before the `{` of its definition.
func (d *debugInfo) beginFunction(fn *ir.Function, local bool) string {
	if d == nil || fn.File == "" || fn.Line <= 0 {
		return ""
	}
	flags := "DISPFlagDefinition"
	if local {
		flags = "DISPFlagLocalToUnit | " + flags
	}
	if d.g.prog.Release {
		flags += " | DISPFlagOptimized"
	}
	name := fn.DebugName
	if name == "" {
		name = fn.Name
	}
	if d.isStd(fn.File) {
		name = "std." + name
	}
	file := d.file(fn.File)
	sig := d.node("!DISubroutineType(types: !%d)", d.node("!{%s}", d.returnType(fn.RetType)))
	// No linkageName: lldb would show it in place of the name.
	d.scope = d.distinct(`!DISubprogram(name: "%s", scope: !%d, file: !%d, line: %d, type: !%d, scopeLine: %d, flags: DIFlagPrototyped, spFlags: %s, unit: !%d)`,
		escapeLLVMMetaString(name), file, file, fn.Line, sig, fn.Line, flags, d.cu)
	d.scopeFile, d.scopeLine = fn.File, fn.Line
	d.scopes = make(map[*ir.DebugScope]int)
	d.base = ir.InstrLine{Pos: diag.Pos{File: fn.File, Line: fn.Line, Col: fn.Col}}
	d.loc = 0
	d.holders = make(map[*ir.Local]string)
	// Without uwtable, a function need not save its return address for a call that never returns,
	// and the backtrace of a panic would end there.
	return fmt.Sprintf(" uwtable !dbg !%d", d.scope)
}

// endFunction attaches the recorded locations to the instructions of body.
func (d *debugInfo) endFunction(body string) string {
	if d == nil || d.scope == 0 {
		return body
	}
	suffix := fmt.Sprintf(", !dbg !%d", d.location(diag.Pos{File: d.scopeFile}))
	d.scope = 0
	var sb strings.Builder
	sb.Grow(len(body) + len(body)/4)
	for len(body) > 0 {
		line, rest, _ := strings.Cut(body, "\n")
		body = rest
		if id, ok := strings.CutPrefix(line, locDirective); ok {
			suffix = ", !dbg !" + id
			continue
		}
		sb.WriteString(line)
		if strings.HasPrefix(line, "    ") && !strings.HasPrefix(strings.TrimLeft(line, " "), ";") {
			sb.WriteString(suffix)
		}
		sb.WriteByte('\n')
	}
	return sb.String()
}

// wrapper emits a function that only passes a call on, described so that stepping into it goes
// through to the function it calls. define writes it, and calls start at the top of the entry block.
//
// All of it is line 0, code that lldb steps through. But lldb leaves a function at once if all of it
// is line 0, so a block that never runs has a line.
func (d *debugInfo) wrapper(target *sema.FuncInstance, define func(sub string, start func())) {
	if d == nil {
		define("", func() {})
		return
	}
	g := d.g
	outer := g.sb
	g.sb = strings.Builder{}
	// The block that never runs belongs to the line that declares the function called, which already
	// has code.
	file, pos := d.mainFile, diag.Pos{Line: 1}
	if target != nil && target.DeclSpan.Start.Line > 0 && target.DeclSpan.Start.File != "" {
		pos = target.DeclSpan.Start
		file = d.file(pos.File)
	}
	d.scope = d.distinct(`!DISubprogram(name: "wrapper", file: !%d, type: !%d, flags: DIFlagArtificial, spFlags: DISPFlagDefinition, unit: !%d)`,
		file, d.node("!DISubroutineType(types: !%d)", d.node("!{null}")), d.cu)
	d.scopeFile, d.scopeLine, d.scopes, d.base, d.loc = pos.File, 0, nil, ir.InstrLine{}, 0
	define(fmt.Sprintf(" uwtable !dbg !%d", d.scope), func() {
		g.raw("    %_dbg = alloca i8, align 1")
		g.raw("    %_dbg.never = icmp eq ptr %_dbg, null")
		g.raw("    br i1 %_dbg.never, label %_dbg.line, label %_dbg.call")
		g.raw("_dbg.line:")
		d.at(diag.Pos{Line: pos.Line})
		g.raw("    store volatile i8 0, ptr %_dbg, align 1")
		g.raw("    unreachable")
		g.raw("_dbg.call:")
		d.at(diag.Pos{})
	})
	text := d.endFunction(g.sb.String())
	g.sb = outer
	g.sb.WriteString(text)
}

// global returns what follows the definition of gl: the debug info that lets a debugger show it.
// The compile unit lists it too; that refers to no @name, so it keeps no global from being pruned.
func (d *debugInfo) global(gl *ir.Global) string {
	if d == nil || gl.File == "" || gl.Line <= 0 {
		return ""
	}
	name := gl.Name
	if d.isStd(gl.File) {
		name = "std." + name
	}
	file := d.file(gl.File)
	v := d.distinct(`!DIGlobalVariable(name: "%s", scope: !%d, file: !%d, line: %d, type: !%d, isLocal: %t, isDefinition: true)`,
		escapeLLVMMetaString(name), d.cu, file, gl.Line, d.typeNode(gl.Type), d.g.unitMode != UnitLinkMain)
	gve := d.distinct("!DIGlobalVariableExpression(var: !%d, expr: !DIExpression())", v)
	d.globals = append(d.globals, fmt.Sprintf("!%d", gve))
	return fmt.Sprintf(", !dbg !%d", gve)
}

// locDirective starts a line in a function body being built that gives the location of the
// instructions after it. endFunction removes these lines.
const locDirective = "\x01"

// scopeNode returns the lexical block of s. Blocks that declare nothing are left out.
func (d *debugInfo) scopeNode(s *ir.DebugScope) int {
	for s != nil && !s.HasVars {
		s = s.Parent
	}
	if s == nil {
		return d.scope
	}
	if id, ok := d.scopes[s]; ok {
		return id
	}
	file := d.scopeFile
	if s.Pos.File != "" {
		file = s.Pos.File
	}
	id := d.distinct("!DILexicalBlock(scope: !%d, file: !%d, line: %d, column: %d)", d.scopeNode(s.Parent), d.file(file), s.Pos.Line, s.Pos.Col)
	d.scopes[s] = id
	return id
}

func (d *debugInfo) location(pos diag.Pos) int {
	scope := d.scopeNode(d.base.Scope)
	if pos.File != "" && pos.File != d.scopeFile {
		// A default value or an inlined body from another file.
		scope = d.node("!DILexicalBlockFile(scope: !%d, file: !%d, discriminator: 0)", scope, d.file(pos.File))
	}
	return d.node("!DILocation(line: %d, column: %d, scope: !%d)", pos.Line, pos.Col, scope)
}

func (d *debugInfo) active() bool { return d != nil && d.scope != 0 }

func (d *debugInfo) setLoc(loc int) {
	if d.loc != loc {
		d.loc = loc
		d.g.sb.WriteString(locDirective + strconv.Itoa(loc) + "\n")
	}
}

// at makes the following instructions come from pos. Line 0 is code no source line stands for:
// debuggers step over it.
func (d *debugInfo) at(pos diag.Pos) { d.setLoc(d.location(pos)) }

// noLine makes the following instructions, which only connect blocks, belong to no line.
func (d *debugInfo) noLine() {
	if d.active() {
		d.at(diag.Pos{})
	}
}

// branches returns a func that goes back to the current position, where each branch starts.
func (d *debugInfo) branches() func() {
	if !d.active() {
		return func() {}
	}
	base, loc := d.base, d.loc
	return func() {
		d.base = base
		d.setLoc(loc)
	}
}

// startInstr moves to the position of in, which is about to be emitted.
func (d *debugInfo) startInstr(in ir.Instr) {
	if !d.active() {
		return
	}
	if pos, ok := instrPos(d.base, in); ok {
		d.at(pos)
	}
}

// instrPos returns the source position of in, given the last line marker, base. It reports false
// for instructions that emit no code of their own, which keep the position they follow. Line 0 is
// code that no source line stands for.
func instrPos(base ir.InstrLine, in ir.Instr) (diag.Pos, bool) {
	pos := base.Pos
	var value ir.Expr
	switch v := in.(type) {
	case *ir.InstrLine, *ir.InstrBlock, *ir.InstrLabel:
		return pos, false
	case *ir.InstrDrop:
		if v.Type != nil && v.Type.IsPlain() {
			return pos, false
		}
		if base.Resume {
			pos = diag.Pos{}
		}
	case *ir.InstrZero:
		pos = diag.Pos{}
	case *ir.InstrAssign:
		value = v.Expr
	case *ir.InstrExpr:
		value = v.Expr
	case *ir.InstrReturn:
		value = v.Expr
	case *ir.InstrIf:
		value = v.Cond
	}
	if call, ok := value.(*ir.ExprCall); ok && call.Pos.Line > 0 {
		pos = call.Pos
	} else if base.Resume && value != nil && !mayCall(value) {
		pos = diag.Pos{}
	}
	return pos, true
}

// mayCall reports whether evaluating e can run a function or fail, which makes its source line
// worth reporting. Only the shapes lowering uses to move results around are known not to.
func mayCall(e ir.Expr) bool {
	switch v := e.(type) {
	case *ir.ExprLocal, *ir.ExprLitInt, *ir.ExprLitBool, *ir.ExprLitZero, *ir.ExprLitNone:
		return false
	case *ir.ExprUnary:
		return mayCall(v.Operand)
	case *ir.ExprField:
		return mayCall(v.Base)
	case *ir.ExprDeref:
		return mayCall(v.Ptr)
	case *ir.ExprWrapOptional:
		// A boxed optional allocates.
		opt, ok := v.Type().(*types.Optional)
		return !ok || opt.IsBoxed() || mayCall(v.Value)
	}
	return true
}

// endInstr records that in moved a variable or gave it a value.
func (d *debugInfo) endInstr(in ir.Instr) {
	if !d.active() || len(d.holders) == 0 || d.g.isTerminated {
		return
	}
	switch v := in.(type) {
	case *ir.InstrZero:
		if h := d.holders[v.Var]; h != "" {
			d.g.indentLine(1, "store ptr @ll_dbg_moved, ptr %s, align 8", h)
		}
	case *ir.InstrAssign:
		if dst, ok := v.Dst.(*ir.ExprLocal); ok && d.holders[dst.Local] != "" {
			d.g.indentLine(1, "store ptr %s, ptr %s, align 8", d.g.localSlots[dst.Local], d.holders[dst.Local])
		}
	}
}

// startCall moves to the line call is written on; the returned func moves back.
func (d *debugInfo) startCall(call *ir.ExprCall) func() {
	if !d.active() || call.Pos.Line <= 0 {
		return func() {}
	}
	outer := d.loc
	d.at(call.Pos)
	return func() { d.setLoc(outer) }
}

// emitMetadata writes every node, at the end of the module.
func (d *debugInfo) emitMetadata() {
	if d == nil {
		return
	}
	g := d.g
	version := d.node(`!{i32 2, !"Debug Info Version", i32 3}`)
	dwarf := d.node(`!{i32 7, !"Dwarf Version", i32 4}`)
	if len(d.globals) > 0 {
		cu := &d.nodes[d.cu-d.first]
		*cu = strings.TrimSuffix(*cu, ")") + fmt.Sprintf(", globals: !%d)", d.node("!{%s}", strings.Join(d.globals, ", ")))
	}
	g.raw("; Debug Info")
	if d.usesDeclare {
		g.raw("declare void @llvm.dbg.declare(metadata, metadata, metadata)")
	}
	if d.movedSize > 0 {
		g.raw(fmt.Sprintf("@ll_dbg_moved = internal global [%d x i8] zeroinitializer, align 16", d.movedSize))
	}
	g.raw(fmt.Sprintf("!llvm.dbg.cu = !{!%d}", d.cu))
	g.raw(fmt.Sprintf("!llvm.module.flags = !{!%d, !%d}", version, dwarf))
	for i, n := range d.nodes {
		g.raw(fmt.Sprintf("!%d = %s", d.first+i, n))
	}
}
