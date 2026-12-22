package sema_test

import (
	"strings"
	"testing"
)

const enumShorthandDecls = `
define Color enum [red, green, blue]
define Shape enum [empty, circle: int]
define Lookup result [value: int, missing]

bind paint = fn(c: Color): {}
bind draw = fn(s: Shape): {}
bind look = fn(r!: Lookup): {}
bind id[T] = fn(v: T): {}
bind Color.first = fn() Color: _.red
`

func TestEnumShorthandRejected(t *testing.T) {
	cases := []struct{ name, body, want string }{
		{"no expected type", "let c = _.green", "`_.green` needs a known enum type"},
		{"no expected type, payload", "let c = _.circle(2)", "`_.circle` needs a known enum type"},
		{"both sides", "let c = _.green == _.red", "needs a known enum type"},
		{"expected non-enum", "let n: int = _.green", "`_.green` needs an enum, but int is expected here"},
		{"variable named _", "let _ = \"abc\"\n\tlet n: int = _.len()", "`_.len` needs an enum, but int is expected here"},
		{"generic parameter", "id(_.green)", "cannot infer type parameter T"},
		{"chained", "paint(_.green.copy())", "needs a known enum type"},
		{"unknown variant", "paint(_.gren)", "did you mean `_.green`?"},
		{"unknown payload variant", "draw(_.circel(2))", "did you mean `_.circle`?"},
		{"static method", "paint(_.first())", "enum Color has no variant \"first\""},
		{"missing payload", "draw(_.circle)", "carries a payload of type int; construct with `_.circle(...)`"},
		{"extra payload", "draw(_.empty())", "write `_.empty` without `()`"},
		{"wrong payload", "draw(_.circle(\"a\"))", "`Shape.circle` holds `int`, but this is `string`"},
		{"in a pattern", "match (Color.red):\n\t\twhen _.red: {}\n\t\tdefault: {}", "write `red`"},
		{"in a default pattern", "match (Shape.empty):\n\t\twhen circle(n): {}\n\t\tdefault _.empty: {}", "write `empty`"},
		{"in a payload pattern", "match (Shape.empty):\n\t\twhen _.circle(n): {}\n\t\tdefault: {}", "write `circle`"},
		{"list in a generic parameter", "id([_.green])", "needs a known enum type"},
		{"result member", "look(_.missing)", "write `!.missing`"},
		{"result mark on an enum", "paint(!.green)", "write `_.green`"},
		{"result, no expected type", "let r! = !.missing", "`!.missing` needs a known result type"},
		{"result mark, other type", "let n: int = !.value(1)", "`!.value` needs a result type, but int is expected here"},
		{"unknown member", "look(!.mising)", "did you mean `!.missing`?"},
		{"result mark in a pattern", "let n = Lookup.value(1):\n\t\tdefault !.missing: 0", "write `missing`"},
		{"not negation", "let b = !true", "logical negation in Lowlight uses 'not'"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rep := checkSrc(enumShorthandDecls + "bind main = fn(): {\n\t" + tc.body + "\n}\n")
			out := rep.Format()
			if !rep.HasErrors() || !strings.Contains(out, tc.want) {
				t.Fatalf("expected error containing %q, got:\n%s", tc.want, out)
			}
			if strings.Contains(out, "undeclared identifier") {
				t.Fatalf("`_` reported as undeclared:\n%s", out)
			}
		})
	}
}

// `_` only names the enum; a discarded `_` value in scope is not involved.
func TestEnumShorthandIgnoresDiscardedValue(t *testing.T) {
	rep := checkSrc(enumShorthandDecls + `
define Name struct [text: string]
bind eat = fn(n: own Name): {}
bind main = fn(): {
	let _ = Name[text: "a"]
	eat(own _)
	paint(_.green)
	draw(_.circle(1))
}`)
	if rep.HasErrors() {
		t.Fatal(rep.Format())
	}
}

func TestEnumShorthandUnexportedVariant(t *testing.T) {
	rep := checkSrcInTempDir(t, map[string]string{
		"main.ll":    "import \"paint\"\n\nbind main = fn(): paint.use(_._secret)\n",
		"paint/p.ll": "define Color enum [red, _secret]\n\nbind use = fn(c: Color): {}\n",
	}, "main.ll")
	if !strings.Contains(rep.Format(), "cannot access unexported enum variant `Color._secret`") {
		t.Fatal(rep.Format())
	}
}
