package diag_test

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lowlight/internal/diag"
)

var updateGolden = flag.Bool("update", false, "rewrite compiler/testdata/diag_golden.txt from the Go output")

// paritySpan is a same-file span from (l1, c1) to (l2, c2).
func paritySpan(file string, l1, c1, l2, c2 int) diag.Span {
	return diag.Span{Start: diag.Pos{File: file, Line: l1, Col: c1}, End: diag.Pos{File: file, Line: l2, Col: c2}}
}

// renderParityCases renders the cases that compiler/diag.ll's test_diag_matches_go_golden
// renders too. Keep the two in step: both must reproduce compiler/testdata/diag_golden.txt.
func renderParityCases() string {
	var sb strings.Builder
	section := func(name, body string) {
		sb.WriteString("=== " + name + "\n")
		sb.WriteString(body)
		sb.WriteString("\n")
	}

	section("pos_strings", strings.Join([]string{
		diag.Pos{}.String(),
		diag.Pos{Line: 3, Col: 4}.String(),
		diag.Pos{File: "a.ll", Line: 1, Col: 2}.String(),
		diag.Pos{Col: 5}.String(),
	}, "|"))

	r := diag.NewReporter()
	r.AddSource("utf8.ll", "let x = \"é\" + \tbad")
	r.Errorf(paritySpan("utf8.ll", 1, 16, 1, 19), "bad token")
	section("utf8_tab", r.Format())

	r = diag.NewReporter()
	r.AddSource("ml.ll", "let s = \"unterminated\nnext_line")
	r.Errorf(paritySpan("ml.ll", 1, 9, 2, 5), "unterminated string")
	section("multiline", r.Format())

	r = diag.NewReporter()
	r.AddSource("a.ll", "const X = 1\nconst Y = 2\n")
	r.Report(diag.Diagnostic{Severity: diag.Error, Message: "global target error"})
	r.Report(diag.Diagnostic{
		Severity: diag.Error,
		Span:     paritySpan("a.ll", 2, 7, 2, 8),
		Message:  "redefined symbol",
		Related: []diag.RelatedInfo{
			{Span: paritySpan("a.ll", 1, 7, 1, 8), Message: "previous definition here"},
			{Message: "declared in a generated file"},
			{Span: diag.Span{Start: diag.Pos{Line: 9, Col: 1}}, Message: "position without a file"},
		},
	})
	section("zero_and_related", r.Format())

	r = diag.NewReporter()
	r.AddSource("crlf.ll", "bind f = fn():\r\n\tlet y = 1\r\n")
	r.ErrorCodeWithHint(paritySpan("crlf.ll", 2, 6, 2, 7), "E0042", "unused variable `y`", "prefix it with `_`")
	r.Warnf(paritySpan("crlf.ll", 1, 1, 1, 5), "shadowed binding")
	r.Notef(paritySpan("crlf.ll", 2, 10, 2, 10), "comp.log: hi")
	r.ErrorCode(paritySpan("crlf.ll", 7, 1, 7, 2), "E0001", "past the last line")
	r.ErrorWithHint(paritySpan("crlf.ll", 1, 0, 1, 3), "column zero", "check the lexer")
	r.Errorf(paritySpan("crlf.ll", 1, 14, 1, 14), "at end of line")
	r.Errorf(paritySpan("crlf.ll", 1, 6, 1, 2), "end before start")
	r.Errorf(paritySpan("other.ll", 1, 1, 1, 2), "file without source")
	section("codes_hints_severities", r.Format())

	return sb.String()
}

func TestFormatMatchesLowlightPortGolden(t *testing.T) {
	golden := filepath.Join("..", "..", "compiler", "testdata", "diag_golden.txt")
	got := renderParityCases()
	if *updateGolden {
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("reading golden (run with -update to create it): %v", err)
	}
	if got != string(want) {
		t.Fatalf("Go diagnostics no longer match %s; if the change is intended, update compiler/diag.ll to match and rerun with -update.\ngot:\n%s", golden, got)
	}
}
