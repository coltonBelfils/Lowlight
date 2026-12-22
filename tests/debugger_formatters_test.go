package tests

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"lowlight/internal/debugger"
)

const formatterSample = `define Shape enum [
	circle: float,
	pair: +[int, string],
	empty,
]

define Named interface [
	name: fn(self) string,
]

define Dog struct [
	age: int,
	label: string,
]

bind Dog.name = fn(self) string: self.label.copy()

define Node struct [
	value: int,
	next?: ?Node,
]

define Sum result [
	value: int,
	overflow,
]

define Name string

define Guard struct [
	id: int,
]

bind Guard.drop = fn(&self): {}

bind twice = fn(n: int) int: n * 2

bind take[T] = fn(x: own T): {}

bind scalars = fn(): {
	let name = "bob"
	let escaped = "a\"b\\c\n\té\x01"
	let long = ""
	for(_ in 0..300):
		long += "é"
	let blank = ""
	let named = Name("ann")
	let ch = 'é'
	let quote = '\''
	let small: u8 = 200
	let neg: i8 = -3
	println("${name}${escaped}${long}${blank}${ch}${quote}${small}${neg}") // scalars
}

bind lists = fn(part: [int], r: Ref[Dog], grown: &[int]): {
	let dogs = [Dog[age: 1, label: "a"], Dog[age: 2, label: "b"]]
	let nested = [[1], [2, 3]]
	let fixed: [2: string] = ["p", "q"]
	let none_yet: [int] = []
	println("${dogs.len()}${nested.len()}${fixed[0]}${part.len()}${r.age}${none_yet.len()}${grown.len()}") // lists
}

bind tables = fn(): {
	let m = #["k": 1, "gone": 2, "z": 3]
	m.remove("gone")
	let s = #[4, 5]
	let by_pair = #[+[1, 2]: "v"]
	let big: #[int: int] = #[]
	for(i in 0..100):
		big[i] = i * i
	for(i in 0..98):
		big.remove(i)
	println("${m.len()}${s.len()}${by_pair.len()}${big.len()}") // tables
}

bind choices = fn(): {
	let circle = Shape.circle(1.5)
	let pair = Shape.pair(+[3, "x"])
	let empty = Shape.empty
	let sum! = Sum.value(12)
	let over! = Sum.overflow
	let failed! = Result[int].err(Error.new("bad"))
	let maybe?: ?Result[int] = Result[int].err(Error.new("worse"))
	let some?: ?string = "hi"
	let dog?: ?Dog = Dog[age: 2, label: "o"]
	let nothing?: ?Dog = none
	let node = Node[value: 1, next?: Node[value: 2, next?: none]]
	let e = Error.new("inner").wrap("outer")
	println("${e}") // choices
}

bind holders = fn(): {
	let pet = Named(Dog[age: 6, label: "rex"])
	let f = twice
	let g: cl(int) int = twice
	let k = cl(n: int) int: n + f(n)
	println("${pet.name()}${g(1)}${k(1)}") // holders
}

bind moves = fn(): {
	let s = "text"
	let list = [1, 2]
	let refilled = [1, 2]
	let guard = Guard[id: 4]
	let pair = +[1, "p"]
	let m = #["a": 1]
	let node?: ?Node = Node[value: 1, next?: none]
	let k = cl() string: "a"
	println("before") // live
	take(own s)
	take(own list)
	take(own refilled)
	take(own guard)
	take(own pair)
	take(own m)
	let node2? = own node?
	let k2 = own k
	refilled = [7]
	let later = 1
	println("${later}${k2()}") // moved
}

bind main = fn(): {
	let xs = [1, 2, 3]
	let ys = [1, 2, 3]
	let arena = Arena.new()
	scalars()
	lists(xs, arena.alloc(Dog[age: 8, label: "kept"]), &ys)
	tables()
	choices()
	holders()
	moves()
}
`

// loadFormatters returns the lldb command that loads the formatters.
func loadFormatters(t *testing.T) string {
	t.Helper()
	path, err := debugger.Formatters(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("command script import %q", path)
}

func TestDebuggerFormatters(t *testing.T) {
	lldbPath(t)
	bin, _ := buildDebug(t, formatterSample)
	line := func(text string) int { return lineOf(t, formatterSample, text) }
	want := []struct{ mark, vars string }{
		{"scalars", `(string) name = "bob"
(string) escaped = "a\"b\\c\n\té\x01"
(string) long = "` + strings.Repeat("é", 100) + `…"
(string) blank = ""
(Name) named = "ann"
(char) ch = U+0x000000e9 'é'
(char) quote = U+0x00000027 '\''
(u8) small = 200
(i8) neg = -3`},
		{"lists", `([int]) part = len 3 {
  [0] = 1
  [1] = 2
  [2] = 3
}
(Ref[Dog]) r = [age: 8, label: "kept"]
([int]) grown = len 3 {
  [0] = 1
  [1] = 2
  [2] = 3
}
([Dog]) dogs = len 2 {
  [0] = (age = 1, label = "a")
  [1] = (age = 2, label = "b")
}
([[int]]) nested = len 2 {
  [0] = len 1 {
    [0] = 1
  }
  [1] = len 2 {
    [0] = 2
    [1] = 3
  }
}
(string[2]) fixed = ([0] = "p", [1] = "q")
([int]) none_yet = len 0 {}`},
		{"tables", `(#[string: int]) m = len 2 {
  ["k"] = 1
  ["z"] = 3
}
(#[int]) s = len 2 {
  [0] = 4
  [1] = 5
}
(#[+[int, int]: string]) by_pair = len 1 {
  [+[1, 2]] = "v"
}
(#[int: int]) big = len 2 {
  [98] = 9604
  [99] = 9801
}`},
		{"choices", `(Shape) circle = circle(1.5)
(Shape) pair = pair(+[3, "x"])
(Shape) empty = empty
(Sum) sum! = value(12)
(Sum) over! = overflow
(Result[int]) failed! = err("bad")
(?Result[int]) maybe? = err("worse")
(?string) some? = "hi"
(?Dog) dog? = [age: 2, label: "o"]
(?Dog) nothing? = none
(Node) node = {
  value = 1
  next? = [value: 2, next?: none]
}
(Error) e = "outer: inner" {
  _message = "outer"
  _code? = none
  _cause? = "inner"
  _frames = len 1 {
    [0] = app.ll:` + fmt.Sprint(line("let e =")) + `
  }
}`},
		{"holders", fmt.Sprintf(`(Named) pet = Dog [age: 6, label: "rex"]
(fn(int) int) f = twice at app.ll:%d
(cl(int) int) g = twice at app.ll:%[1]d
(cl(int) int) k = holders.closure at app.ll:%d`, line("bind twice"), line("let k = cl(n"))},
		{"live", fmt.Sprintf(`(string) s = "text"
([int]) list = len 2 {
  [0] = 1
  [1] = 2
}
([int]) refilled = len 2 {
  [0] = 1
  [1] = 2
}
(Guard) guard = {
  id = 4
}
(+[int, string]) pair = {
  0 = 1
  1 = "p"
}
(#[string: int]) m = len 1 {
  ["a"] = 1
}
(?Node) node? = [value: 1, next?: none]
(cl() string) k = moves.closure at app.ll:%d`, line("let k = cl() "))},
		{"moved", fmt.Sprintf(`(string) s = <moved>
([int]) list = <moved> {}
([int]) refilled = len 1 {
  [0] = 7
}
(Guard) guard = <moved>
(+[int, string]) pair = <moved>
(#[string: int]) m = <moved> {}
(?Node) node? = <moved>
(cl() string) k = <moved>
(?Node) node2? = [value: 1, next?: none]
(cl() string) k2 = moves.closure at app.ll:%d
(int) later = 1`, line("let k = cl() "))},
	}
	var marks []string
	for _, w := range want {
		marks = append(marks, w.mark)
	}
	got := variablesAt(t, bin, formatterSample, []string{loadFormatters(t)}, marks...)
	for _, w := range want {
		shown := got[w.mark]
		if _, rest, ok := strings.Cut(shown, "(lldb) frame variable\n"); ok {
			shown = rest
		}
		shown, _, _ = strings.Cut(shown, "\n(lldb)")
		if strings.TrimSpace(shown) != w.vars {
			t.Errorf("at %q lldb shows\n%s\nwant\n%s", w.mark, shown, w.vars)
		}
	}
}

func TestDebuggerFormattersExpand(t *testing.T) {
	lldbPath(t)
	bin, _ := buildDebug(t, formatterSample)
	out := runLLDB(t, bin, loadFormatters(t),
		fmt.Sprintf("breakpoint set -f app.ll -l %d", lineOf(t, formatterSample, "// choices\n")),
		fmt.Sprintf("breakpoint set -f app.ll -l %d", lineOf(t, formatterSample, "// holders\n")),
		"run",
		`script print([c.GetName() for c in lldb.frame.FindVariable("dog?")])`,
		`script print([c.GetName() for c in lldb.frame.FindVariable("pair")])`,
		"continue",
		`script print([(c.GetName(), c.GetSummary() or c.GetValue()) for c in lldb.frame.FindVariable("pet")])`,
	)
	for _, want := range []string{`['age', 'label']`, `['0', '1']`, `[('age', '6'), ('label', '"rex"')]`} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %s:\n%s", want, out)
		}
	}
}

// TestDebuggerFormattersGarbage gives the formatters values that make no sense, and a huge list.
func TestDebuggerFormattersGarbage(t *testing.T) {
	lldbPath(t)
	src := `bind main = fn(): {
	let s = "text"
	let xs = [1]
	let m = #["a": 1]
	let big: [int] = []
	for(i in 0..1_000_000):
		big.push(i)
	println("${s}${xs.len()}${m.len()}${big.len()}") // stop
}
`
	bin, _ := buildDebug(t, src)
	set := func(name, field string, value uint64) string {
		return fmt.Sprintf("script lldb.frame.FindVariable(%q).GetNonSyntheticValue().GetChildMemberWithName(%q).SetValueFromCString('%d')", name, field, value)
	}
	start := time.Now()
	out := runLLDB(t, bin, loadFormatters(t), fmt.Sprintf("breakpoint set -f app.ll -l %d", lineOf(t, src, "// stop")), "run",
		"frame variable big", "frame variable big[999999]",
		set("s", "len", 1<<50), "frame variable s", set("s", "len", 4), set("s", "data", 16), "frame variable s",
		set("xs", "len", 1<<39), "frame variable xs", set("m", "entries", 16), "frame variable m")
	for _, want := range []string{"big = len 1000000 {", "big[999999] = 999999", "s = <invalid string: len 1125899906842624>", "s = <invalid string: cannot read 0x10>",
		"xs = <invalid list: len 549755813888>", "m = <invalid table: len 1>"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if took := time.Since(start); took > 60*time.Second {
		t.Errorf("took %s", took)
	}
}
