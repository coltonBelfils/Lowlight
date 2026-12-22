package tests

import (
	"debug/dwarf"
	"fmt"
	"os/exec"
	"strings"
	"testing"
)

const debugVarsSample = `define Pair[A, B] struct [
	first: A,
	second: B,
]

@packed
define Header struct [
	kind: u8,
	size: u32,
]

define Padded struct [
	a: u8,
	b: int,
	c: u16,
	d: float,
]

define Node struct [
	value: int,
	next?: ?Node,
]

define Color enum [
	red,
	green,
]

define Shape enum [
	circle: float,
	tag: int,
	empty,
]

define Sum result [
	value: int,
	overflow,
]

define Meters float

define Named interface [
	name: fn(self) string,
]

define Dog struct [
	age: int,
]

bind Dog.name = fn(self) string: "dog"

bind simple = fn(n: int, f: float, ok: bool, c: char, small: u8, total: &int, label: own string): {
	total += n
	println(label) // simple
}

bind blocks = fn(): {
	{
		let x = 1
		println("${x}") // first block
	}
	{
		let x = "two"
		println(x) // second block
	}
	for(i in 5..6): {
		let twice = i * 2
		println("${twice}") // loop
	}
	println("end") // after blocks
}

bind all_types = fn(): {
	let pair = Pair[first: 7, second: 2.5]
	let header = Header[kind: 3, size: 900]
	let padded = Padded[a: 1, b: 2, c: 3, d: 4.5]
	let list = Node[value: 1, next?: Node[value: 2, next?: none]]
	let color = Color.green
	let shape = Shape.circle(1.5)
	let far = Meters(8.5)
	let nums: [3: int] = [4, 5, 6]
	let both = +[11, true]
	let some?: ?int = 42
	let nothing?: ?int = none
	let sum! = Sum.value(12)
	if(some? as got): {
		println("${got}") // got
	}
	match(shape):
		when circle(r):
			println("${r}") // radius
		default:
			println("other")
	println("${pair.first}${header.size}${padded.b}${list.value}${int(color)}${far == Meters(1.0)}${nums[0]}${both.0}${nothing? == none}${sum! ?? 0}") // types
}

bind run = fn(f: scoped cl(int)): {
	f(1)
}

bind closures = fn(): {
	let copied = 31
	let moved = "moved"
	let changed = 33
	run(cl(step: int): {
		&changed += step + copied
		println(moved) // in closure
	})
	let keep = cl(step: int) int: {
		step + copied // owned closure
	}
	println("${keep(1)}")
	let pet = Named(Dog[age: 6])
	println(pet.name()) // interface
}

bind main = fn(): {
	let total = 100
	simple(1, 2.5, true, 'A', 200, &total, own "hi")
	blocks()
	all_types()
	closures()
	println("size Header ${type.size_of[Header]()}")
	println("size Padded ${type.size_of[Padded]()}")
	println("size Node ${type.size_of[Node]()}")
	println("size Shape ${type.size_of[Shape]()}")
	println("size Sum ${type.size_of[Sum]()}")
	println("size string ${type.size_of[string]()}")
}
`

// variablesAt runs the setup commands, stops at each line holding a `// mark` comment and returns what `frame variable` prints.
func variablesAt(t *testing.T, bin, src string, setup []string, marks ...string) map[string]string {
	t.Helper()
	cmds := append([]string(nil), setup...)
	for _, m := range marks {
		cmds = append(cmds, fmt.Sprintf("breakpoint set -f app.ll -l %d", lineOf(t, src, "// "+m+"\n")))
	}
	cmds = append(cmds, "run")
	for i, m := range marks {
		if i > 0 {
			cmds = append(cmds, "continue")
		}
		cmds = append(cmds, fmt.Sprintf("script print('BEGIN %s')", m), "frame variable", "script print('END')")
	}
	out := runLLDB(t, bin, cmds...)
	vars := map[string]string{}
	for _, m := range marks {
		_, rest, ok := strings.Cut(out, "\nBEGIN "+m+"\n")
		if !ok {
			t.Fatalf("no output for %q:\n%s", m, out)
		}
		rest, _, _ = strings.Cut(rest, "\nEND\n")
		vars[m] = rest
	}
	return vars
}

func TestDebuggerVariables(t *testing.T) {
	lldbPath(t)
	bin, _ := buildDebug(t, debugVarsSample)
	// Everything listed at a mark, in order.
	want := []struct {
		mark string
		vars []string
	}{
		{"simple", []string{"(int) n = 1", "(float) f = 2.5", "(bool) ok = true", "(char) c = U+0x00000041", "(u8) small = '\\xc8'",
			"(int) total = 101", `(string) label = (data = "hi", len = 2`}},
		{"first block", []string{"(int) x = 1"}},
		{"second block", []string{`(string) x = (data = "two"`}},
		{"loop", []string{"(int) i = 5", "(int) twice = 10"}},
		{"after blocks", nil},
		{"got", append(allTypesVars, "(int) got = 42")},
		{"radius", append(allTypesVars, "(float) r = 1.5")},
		{"types", allTypesVars},
		{"in closure", []string{"(int) step = 1", "(int) changed = 65", "(int) copied = 31", `(string) moved = (data = "moved"`}},
		{"owned closure", []string{"(int) step = 1", "(int) copied = 31"}},
		{"interface", []string{"(int) copied = 31", "(string) moved", "(int) changed = 65", "(cl(int) int) keep = (fn = 0x", "(Named) pet = (data = 0x"}},
	}
	var marks []string
	for _, w := range want {
		marks = append(marks, w.mark)
	}
	got := variablesAt(t, bin, debugVarsSample, nil, marks...)
	for _, w := range want {
		var lines []string
		for _, l := range strings.Split(got[w.mark], "\n") {
			// Continuation lines of a struct are indented.
			if strings.HasPrefix(l, "(") && !strings.HasPrefix(l, "(lldb)") {
				lines = append(lines, l)
			} else if len(lines) > 0 && !strings.HasPrefix(l, "(lldb)") {
				lines[len(lines)-1] += " " + strings.TrimSpace(l)
			}
		}
		ok := len(lines) == len(w.vars)
		for i := 0; ok && i < len(lines); i++ {
			ok = strings.HasPrefix(lines[i], w.vars[i])
		}
		if !ok {
			t.Errorf("at %q lldb shows\n%s\nwant\n%s", w.mark, strings.Join(lines, "\n"), strings.Join(w.vars, "\n"))
		}
	}
}

var allTypesVars = []string{
	"(Pair[int, float]) pair = (first = 7, second = 2.5)",
	"(Header) header = (kind = '\\x03', size = 900)",
	"(Padded) padded = (a = '\\x01', b = 2, c = 3, d = 4.5)",
	"(Node) list = { value = 1 next? = { value = 0x",
	"(Color) color = green",
	"(Shape) shape = { tag = circle data = (circle = 1.5",
	"(Meters) far = 8.5",
	"(int[3]) nums = ([0] = 4, [1] = 5, [2] = 6)",
	"(+[int, bool]) both = (0 = 11, 1 = true)",
	"(?int) some? = (has_value = true, value = 42)",
	"(?int) nothing? = (has_value = false, value = 0)",
	"(Sum) sum! = { tag = value data = (value = 12",
}

func TestDebuggerExpandsRecursiveOptional(t *testing.T) {
	lldbPath(t)
	bin, _ := buildDebug(t, debugVarsSample)
	out := runLLDB(t, bin, fmt.Sprintf("breakpoint set -f app.ll -l %d", lineOf(t, debugVarsSample, "// types\n")), "run", "frame variable -P 3 list", "expression far + 1")
	for _, want := range []string{"value = 2", "= 9.5"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

// TestDebugTypeSizes compares the sizes in the debug info with size_of.
func TestDebugTypeSizes(t *testing.T) {
	bin, _ := buildDebug(t, debugVarsSample)
	out, err := exec.Command(bin).Output()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int64{}
	for _, l := range strings.Split(string(out), "\n") {
		var name string
		var size int64
		if n, _ := fmt.Sscanf(l, "size %s %d", &name, &size); n == 2 {
			want[name] = size
		}
	}
	if len(want) != 6 {
		t.Fatalf("sizes printed: %v", want)
	}
	data := readDWARF(t, bin)
	for r := data.Reader(); ; {
		e, err := r.Next()
		if err != nil {
			t.Fatal(err)
		}
		if e == nil {
			break
		}
		name, _ := e.Val(dwarf.AttrName).(string)
		if size, ok := want[name]; ok && e.Tag == dwarf.TagStructType {
			if got, _ := e.Val(dwarf.AttrByteSize).(int64); got != size {
				t.Errorf("%s has size %d in the debug info, want %d", name, got, size)
			}
			delete(want, name)
		}
	}
	if len(want) > 0 {
		t.Errorf("no debug info for %v", want)
	}
}
