package ir

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"lowlight/internal/diag"
	"lowlight/internal/sema"
)

const debugLinesSrc = `bind pick = fn(n: int, name: string) int: {
	let total = 0
	for(i in 0..n): {
		let label = "${name}${i}"
		total += label.len()
	}

	if(total > 100): {
		func <- total
	} else:
		total += 1
	let kind = match(total):
		when 1:
			"one"
		default:
			"many"
	let add = cl(x: int) int: {
		x + n
	}
	add(
		kind.len()
	)
}
`

// debugTrace lists the positions marked in ins, with the structure around them.
func debugTrace(ins []Instr) string {
	var sb strings.Builder
	last := 0
	var walk func([]Instr)
	walk = func(list []Instr) {
		for _, in := range list {
			switch v := in.(type) {
			case *InstrLine:
				if v.Resume || v.Pos.Line == last {
					continue
				}
				last = v.Pos.Line
				fmt.Fprintf(&sb, "%d ", v.Pos.Line)
			case *InstrIf:
				sb.WriteString("if( ")
				walk(v.Then)
				if len(v.Else) > 0 {
					sb.WriteString("| ")
					walk(v.Else)
				}
				sb.WriteString(") ")
			case *InstrWhile:
				sb.WriteString("loop( ")
				walk(v.Body)
				sb.WriteString(") ")
			case *InstrBlock:
				walk(v.Body)
			case *InstrDrop:
				if !v.Type.IsPlain() {
					sb.WriteString("drop ")
				}
			case *InstrReturn:
				sb.WriteString("return ")
			}
		}
	}
	walk(ins)
	return strings.TrimSpace(sb.String())
}

func lowerForDebug(t *testing.T, src string, debug bool) *Program {
	t.Helper()
	rep := diag.NewReporter()
	prog := sema.Check("lines.ll", src, "", rep)
	if rep.HasErrors() {
		t.Fatalf("unexpected sema errors:\n%s", rep.Format())
	}
	return LowerWith(prog, LowerOptions{DebugInfo: debug})
}

func TestDebugLineMarkers(t *testing.T) {
	irp := lowerForDebug(t, debugLinesSrc, true)
	var body, closure string
	for _, fn := range irp.Funcs {
		if filepath.Base(fn.File) != "lines.ll" {
			continue
		}
		if fn.Name == "pick" {
			body = debugTrace(fn.Body)
		}
		if fn.LambdaInfo != nil {
			closure = debugTrace(fn.Body)
			if fn.Line != 17 {
				t.Errorf("closure starts at line %d, want 17", fn.Line)
			}
		}
	}
	t.Logf("body: %s\nclosure: %s", body, closure)
	// The loop steps back on its header line, and its string is dropped on the closing brace.
	for _, want := range []string{"1 2 3 loop( 4 ", "5 6 drop 3 )", "8 if( 9 return | 11 )", "12 if( 14 | 16 )", "17 20 ", "23 drop drop return"} {
		if !strings.Contains(body, want) {
			t.Errorf("markers lack %q:\n%s", want, body)
		}
	}
	if !strings.Contains(closure, "18 19 return") {
		t.Errorf("closure markers = %q", closure)
	}
}

func TestNoLineMarkersWithoutDebugInfo(t *testing.T) {
	for _, fn := range lowerForDebug(t, debugLinesSrc, false).Funcs {
		for _, in := range fn.Body {
			if _, ok := in.(*InstrLine); ok {
				t.Fatalf("%s has a line marker", fn.CName)
			}
		}
	}
}
