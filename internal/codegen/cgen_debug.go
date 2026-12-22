package codegen

import (
	"fmt"
	"strings"

	"lowlight/internal/diag"
	"lowlight/internal/ir"
)

// cLines places the code of a Lowlight function at its source lines, in builds with debug info:
// every line of code in the function follows a `#line` directive. Line 0 is code no source line
// stands for, which debuggers step over. Variables and functions keep their C names and types.
//
// The runtime and the generated helpers are nodebug, as the LLVM backend leaves them without debug
// info, so debuggers step over them.
type cLines struct {
	file string // the file of the function being emitted; "" outside one with debug info
	base ir.InstrLine
	pos  diag.Pos
	cont bool // the last line written ends in a backslash
}

// cNoDebugMacro defines LL_NODEBUG, which keeps a function out of the debug info.
const cNoDebugMacro = "#if defined(__clang__)\n#define LL_NODEBUG __attribute__((nodebug))\n#else\n#define LL_NODEBUG\n#endif"

// noDebug emits what emit writes with each function definition nodebug, in a build with debug info.
func (g *cEmitter) noDebug(emit func()) {
	if !g.prog.DebugInfo {
		emit()
		return
	}
	outer := g.sb
	g.sb = strings.Builder{}
	emit()
	text := g.sb.String()
	g.sb = outer
	g.sb.WriteString(noDebugDefs(text))
}

// noDebugDefs marks the function definitions in C text nodebug. It relies on the shape of the
// generated code and the runtime: a definition starts in column 0, and its first line holds the
// parameters and ends with `{`. A definition of any other shape keeps its debug info.
func noDebugDefs(text string) string {
	var sb strings.Builder
	sb.Grow(len(text) + len(text)/16)
	for text != "" {
		line, rest, _ := strings.Cut(text, "\n")
		if line != "" && line[0] != ' ' && line[0] != '\t' && line[0] != '#' && line[0] != '/' && line[0] != '}' &&
			strings.HasSuffix(strings.TrimRight(line, " "), "{") && strings.Contains(line, "(") &&
			!strings.HasPrefix(line, "typedef") && !strings.HasPrefix(line, "struct") && !strings.HasPrefix(line, "union") && !strings.HasPrefix(line, "enum") {
			sb.WriteString("LL_NODEBUG ")
		}
		sb.WriteString(line)
		if len(rest) > 0 || strings.HasSuffix(text, "\n") {
			sb.WriteByte('\n')
		}
		text = rest
	}
	return sb.String()
}

// startLines starts placing the lines of fn, if it has a position.
func (g *cEmitter) startLines(fn *ir.Function) bool {
	if !g.prog.DebugInfo || fn.File == "" || fn.Line <= 0 {
		return false
	}
	pos := diag.Pos{File: fn.File, Line: fn.Line}
	g.lines = cLines{file: fn.File, base: ir.InstrLine{Pos: pos}, pos: pos}
	return true
}

// writeCode writes text, a line or more of C, each line of code at the current position.
func (g *cEmitter) writeCode(text string) {
	for {
		part, rest, more := strings.Cut(text, "\n")
		trimmed := strings.TrimSpace(part)
		if !g.lines.cont && trimmed != "" && !strings.HasPrefix(trimmed, "#") {
			file := g.lines.pos.File
			if file == "" {
				file = g.lines.file
			}
			fmt.Fprintf(&g.sb, "#line %d %s\n", max(g.lines.pos.Line, 0), cQuotePath(debugPath(g.prog, file)))
		}
		g.lines.cont = strings.HasSuffix(part, "\\")
		g.sb.WriteString(part)
		g.sb.WriteByte('\n')
		if !more {
			return
		}
		text = rest
	}
}

// cQuotePath writes path as a C string literal.
func cQuotePath(path string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(path) + `"`
}

// startInstrLine moves to the position of in, which is about to be emitted. It reports false for a
// line marker, which only sets the position the next instructions start from.
func (g *cEmitter) startInstrLine(in ir.Instr) bool {
	if g.lines.file == "" {
		return true
	}
	if l, ok := in.(*ir.InstrLine); ok {
		g.lines.base = *l
		return false
	}
	if pos, ok := instrPos(g.lines.base, in); ok {
		g.lines.pos = pos
	}
	return true
}

// branches returns a func that goes back to the current position, where each branch starts.
func (g *cEmitter) branches() func() {
	base, pos := g.lines.base, g.lines.pos
	return func() {
		if g.lines.file != "" {
			g.lines.base, g.lines.pos = base, pos
		}
	}
}

// noLine makes the following code, which only connects branches, belong to no line.
func (g *cEmitter) noLine() {
	g.lines.pos = diag.Pos{}
}
