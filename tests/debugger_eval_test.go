package tests

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

const evalSample = `define Color enum [
	red,
	green,
]

define Point struct [
	x: int,
	y: int,
	name: string,
]

define Node struct [
	name: string,
	parent?: ?Ref[Node],
]

bind take = fn(s: own string) int: s.len()

const limits = [4, 8]
bind label = "top ${args().len()}"

bind main = fn(): {
	let n = 7
	let small: i8 = 120
	let below: i8 = -5
	let big = 9223372036854775807
	let f = 2.5
	let ok = true
	let c = 'z'
	let s = "hello"
	let gone = "moved away"
	let xs = [10, 20, 30]
	let empty: [int] = []
	let m = #["a": 1, "b": 2]
	let p = Point[x: 3, y: 4, name: "pt"]
	let t = +[1, "two"]
	let color = Color.green
	let maybe?: ?int = 5
	let nothing?: ?int = none
	let used = take(own gone)
	let arena = Arena.new()
	let root = arena.alloc(Node[name: "root", parent?: none])
	let leaf = arena.alloc(Node[name: "leaf", parent?: root])
	let count = arena.alloc(3)
	let twice = arena.alloc(count)
	println("${n} ${small} ${below} ${big} ${f} ${ok} ${c} ${s} ${xs.len()} ${empty.len()} ${m.len()} ${p.x} ${t.0} ${maybe? ?? 0} ${nothing? ?? 0} ${used} ${limits[0]} ${label} ${leaf.name} ${*count} ${**twice}") //stop
}
`

func TestDebuggerEvaluate(t *testing.T) {
	bin, src := buildDebug(t, evalSample)
	_ = src
	cases := []struct{ expr, want string }{
		{"n", "7"},
		{"n + 1", "8"},
		{"n * 3 - 1", "20"},
		{"n / 2", "3"},
		{"-n / 2", "-3"},
		{"-7 % 3", "-1"},
		{"n % 4", "3"},
		{"(n + 1) * 2", "16"},
		{"big + 1", "-9223372036854775808"},
		{"small + 10", "-126"},
		{"below", "-5"},
		{"below - 1", "-6"},
		{"below < small", "true"},
		{"small + n", "error: mismatched types i8 and i64"},
		{"n / 0", "error: division by zero"},
		{"f * 2.0", "5.0"},
		{"f + n", "error: `+` needs two numbers of the same type, not float and i64"},
		{"n > 5", "true"},
		{"n <= 5", "false"},
		{"n == 7 and ok", "true"},
		{"n == 8 or not ok", "false"},
		{"not ok", "false"},
		{"false and missing_name", "false"},
		{"true or missing_name", "true"},
		{"c", "'z'"},
		{"c == 'z'", "true"},
		{"s", `"hello"`},
		{`s == "hello"`, "true"},
		{`s != "hello"`, "false"},
		{"s.len()", "5"},
		{"s.is_empty()", "false"},
		{"gone", "error: gone was moved"},
		{"gone.len()", "error: gone was moved"},
		{"xs[1]", "20"},
		{"xs[n - 5] + xs[0]", "40"},
		{"xs[3]", "error: index 3 out of bounds for length 3"},
		{"xs.len()", "3"},
		{"empty.is_empty()", "true"},
		{`m["b"]`, "2"},
		{`m["zz"]`, `error: no key "zz" in the map`},
		{"m.len()", "2"},
		{"p.x * p.y", "12"},
		{"p.name", `"pt"`},
		{"p.z", "error: Point has no field z"},
		{"t.0", "1"},
		{"t.1", `"two"`},
		{"leaf.name", `"leaf"`},
		{"leaf.parent?.name", `"root"`},
		{"leaf.parent?.parent?.name ?? \"no one\"", `"no one"`},
		{"leaf.parent? == root", "true"},
		{"leaf == root", "false"},
		{"*count + 1", "4"},
		{"**twice + 1", "4"},
		{"*twice == count", "true"},
		{"***twice", "error: `*` needs a reference, not i64"},
		{"*n", "error: `*` needs a reference, not i64"},
		{"leaf.name.len()", "4"},
		{"color", "green"},
		{"color == Color.green", "true"},
		{"color == Color.red", "false"},
		{"maybe?", "5"},
		{"maybe", "5"},
		{"maybe? ?? 0", "5"},
		{"nothing? ?? 42", "42"},
		{"nothing?", "none"},
		{"nothing? == none", "true"},
		{"0x10 + 0b11", "19"},
		{"1_000 * 2", "2000"},
		{"take(s)", "error: not supported in the debugger: calling functions"},
		{"s.upper()", "error: not supported in the debugger: calling .upper()"},
		{`"a$s"`, "error: not supported in the debugger: string interpolation"},
		{"limits[1] * n", "56"},
		{"label", `"top 1"`},
		{"nope", "error: no variable named nope here"},
		{"n +", "error: the expression ends too early"},
	}
	cmds := []string{fmt.Sprintf("breakpoint set -f app.ll -l %d", lineOf(t, evalSample, "//stop")), "run", loadFormatters(t)}
	for _, c := range cases {
		expr, _ := json.Marshal(c.expr)
		cmds = append(cmds, fmt.Sprintf("script print('EVAL', __import__('json').dumps(lowlight_lldb.evaluate(lldb.frame, %s)))", expr))
	}
	out := runLLDB(t, bin, cmds...)
	var got []string
	for _, line := range strings.Split(out, "\n") {
		if rest, ok := strings.CutPrefix(line, "EVAL "); ok {
			var answer map[string]string
			if err := json.Unmarshal([]byte(rest), &answer); err != nil {
				t.Fatalf("bad answer %q", rest)
			}
			if e, ok := answer["error"]; ok {
				got = append(got, "error: "+e)
			} else {
				got = append(got, answer["result"])
			}
		}
	}
	if len(got) != len(cases) {
		t.Fatalf("got %d answers for %d expressions\n%s", len(got), len(cases), out)
	}
	for i, c := range cases {
		if got[i] != c.want {
			t.Errorf("%s = %s, want %s", c.expr, got[i], c.want)
		}
	}
}
