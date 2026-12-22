package lexer_test

import (
	"strings"
	"testing"

	"lowlight/internal/diag"
	"lowlight/internal/lexer"
	"lowlight/internal/token"
)

func TestLexerUnwindVsLessThanNeg(t *testing.T) {
	src := `
if (x < -5) {
    <- 10
}
if (x<-5) {
    func <-
}
`
	rep := diag.NewReporter()
	toks := lexer.Lex("test.ll", src, rep)
	if rep.HasErrors() {
		t.Fatalf("unexpected lexer errors:\n%s", rep.Format())
	}

	var kinds []token.Kind
	for _, tk := range toks {
		kinds = append(kinds, tk.Kind)
	}

	// Verify first `if (x < -5)` lexes Lt then Minus, while `<- 10` lexes Unwind
	foundLtMinus := false
	unwindCount := 0
	for i := 0; i < len(kinds); i++ {
		if i+1 < len(kinds) && kinds[i] == token.Lt && kinds[i+1] == token.Minus {
			foundLtMinus = true
		}
		if kinds[i] == token.Unwind {
			unwindCount++
		}
	}
	if !foundLtMinus {
		t.Fatalf("expected Lt followed by Minus for `x < -5` / `x<-5`")
	}
	if unwindCount != 2 {
		t.Fatalf("expected 2 Unwind tokens, got %d", unwindCount)
	}
}

func TestLexerStringInterpolationAndOptIdent(t *testing.T) {
	src := `let user? = find_user(id)
let s = "Are you $ready? User: ${user?.name ?? "Guest"}"
`
	rep := diag.NewReporter()
	toks := lexer.Lex("interp.ll", src, rep)
	if rep.HasErrors() {
		t.Fatalf("unexpected lexer errors:\n%s", rep.Format())
	}

	// Verify `user?` is OptIdent, `$ready?` splits into Ident("ready") + "? User: "
	sawOptUser := false
	sawReadyPlain := false
	sawQuestionLiteral := false
	for _, tk := range toks {
		if tk.Kind == token.OptIdent && tk.Text == "user?" {
			sawOptUser = true
		}
		if tk.Kind == token.Ident && tk.Text == "ready" {
			sawReadyPlain = true
		}
		if tk.Kind == token.InterpMid && tk.Text == "? User: " {
			sawQuestionLiteral = true
		}
	}
	if !sawOptUser {
		t.Errorf("expected OptIdent `user?`")
	}
	if !sawReadyPlain {
		t.Errorf("expected `$ready?` to lex `ready` as plain Ident")
	}
	if !sawQuestionLiteral {
		t.Errorf("expected `?` after `$ready` to remain literal text `? User: `")
	}
}

func TestSemicolonInsertionContinuationRules(t *testing.T) {
	src := `let x = if (c == 3) 4
else 3
let m = match (code)
    when 200: "OK"
    when 404: "ERR"
let chain = items
    .copy()
`
	rep := diag.NewReporter()
	toks := lexer.Lex("semi.ll", src, rep)
	if rep.HasErrors() {
		t.Fatalf("unexpected lexer errors:\n%s", rep.Format())
	}

	semiCount := 0
	for _, tk := range toks {
		if tk.Kind == token.Semi {
			semiCount++
		}
	}
	// Exactly 3 top-level statements -> 3 semicolons!
	if semiCount != 3 {
		t.Fatalf("expected 3 semicolons for 3 multiline statements, got %d: %+v", semiCount, toks)
	}
}

func TestLexerBacktickStrings(t *testing.T) {
	t.Run("basic and multiline", func(t *testing.T) {
		src := "let s = `line 1\nline 2\nline 3`\n"
		rep := diag.NewReporter()
		toks := lexer.Lex("test.ll", src, rep)
		if rep.HasErrors() {
			t.Fatalf("unexpected lexer errors:\n%s", rep.Format())
		}
		var strTok *token.Token
		for i := range toks {
			if toks[i].Kind == token.StringLit {
				strTok = &toks[i]
				break
			}
		}
		if strTok == nil {
			t.Fatalf("expected StringLit token, got: %+v", toks)
		}
		expected := "line 1\nline 2\nline 3"
		if strTok.Text != expected {
			t.Errorf("expected text %q, got %q", expected, strTok.Text)
		}
	})

	t.Run("unescaped quotes and escaped backticks", func(t *testing.T) {
		src := "let json = `{\"name\": 'Alice', \\`quoted\\`: 42}`\n"
		rep := diag.NewReporter()
		toks := lexer.Lex("test.ll", src, rep)
		if rep.HasErrors() {
			t.Fatalf("unexpected lexer errors:\n%s", rep.Format())
		}
		var strTok *token.Token
		for i := range toks {
			if toks[i].Kind == token.StringLit {
				strTok = &toks[i]
				break
			}
		}
		if strTok == nil {
			t.Fatalf("expected StringLit token, got: %+v", toks)
		}
		expected := `{"name": 'Alice', ` + "`quoted`" + `: 42}`
		if strTok.Text != expected {
			t.Errorf("expected text %q, got %q", expected, strTok.Text)
		}
	})

	t.Run("backslashes are literal except before a backtick or dollar", func(t *testing.T) {
		src := "let s = `\\\"\\'\\n\\t\\0\\$\\`\\\\\\x41\\u{zz}\\d+\\\\`\\\\$`\n"
		rep := diag.NewReporter()
		toks := lexer.Lex("test.ll", src, rep)
		if rep.HasErrors() {
			t.Fatalf("unexpected lexer errors:\n%s", rep.Format())
		}
		var strTok *token.Token
		for i := range toks {
			if toks[i].Kind == token.StringLit {
				strTok = &toks[i]
				break
			}
		}
		if strTok == nil {
			t.Fatalf("expected StringLit token, got: %+v", toks)
		}
		expected := `\"\'\n\t\0$` + "`" + `\\\x41\u{zz}\d+\` + "`" + `\$`
		if strTok.Text != expected {
			t.Errorf("expected text %q, got %q", expected, strTok.Text)
		}
	})

	t.Run("crlf normalization", func(t *testing.T) {
		src := "let s = `line 1\r\nline 2\r\nline 3`\n"
		rep := diag.NewReporter()
		toks := lexer.Lex("test.ll", src, rep)
		if rep.HasErrors() {
			t.Fatalf("unexpected lexer errors:\n%s", rep.Format())
		}
		var strTok *token.Token
		for i := range toks {
			if toks[i].Kind == token.StringLit {
				strTok = &toks[i]
				break
			}
		}
		if strTok == nil {
			t.Fatalf("expected StringLit token, got: %+v", toks)
		}
		expected := "line 1\nline 2\nline 3"
		if strTok.Text != expected {
			t.Errorf("expected CRLF to be normalized to LF %q, got %q", expected, strTok.Text)
		}
	})

	t.Run("interpolation with ident and expr", func(t *testing.T) {
		src := "`Hello, $name! 1 + 2 = ${1 + 2} done`"
		rep := diag.NewReporter()
		toks := lexer.Lex("test.ll", src, rep)
		if rep.HasErrors() {
			t.Fatalf("unexpected lexer errors:\n%s", rep.Format())
		}
		var kinds []token.Kind
		var texts []string
		for _, tk := range toks {
			if tk.Kind != token.EOF && tk.Kind != token.Semi {
				kinds = append(kinds, tk.Kind)
				texts = append(texts, tk.Text)
			}
		}
		// Expect: InterpStart("Hello, "), Ident("name"), InterpMid("! 1 + 2 = "), IntLit("1"), Plus("+"), IntLit("2"), InterpEnd(" done")
		if len(kinds) != 7 {
			t.Fatalf("unexpected token sequence: kinds=%v texts=%v", kinds, texts)
		}
		if texts[0] != "Hello, " || texts[1] != "name" || texts[2] != "! 1 + 2 = " || texts[6] != " done" {
			t.Errorf("unexpected texts: %v", texts)
		}
	})

	t.Run("nested interpolation backtick inside double quote and vice versa", func(t *testing.T) {
		src := "let s = `outer ${\"double \" + `${10}`} end`\n"
		rep := diag.NewReporter()
		toks := lexer.Lex("test.ll", src, rep)
		if rep.HasErrors() {
			t.Fatalf("unexpected lexer errors:\n%s", rep.Format())
		}
		var interpParts []string
		for _, tk := range toks {
			if tk.Kind == token.InterpStart || tk.Kind == token.InterpMid || tk.Kind == token.InterpEnd || tk.Kind == token.StringLit {
				interpParts = append(interpParts, tk.Text)
			}
		}
		expectedParts := []string{"outer ", "double ", "", "10", "", " end"}
		// outer InterpStart: "outer "
		// "double " StringLit: "double "
		// inner InterpStart: ""
		// inner InterpEnd: ""
		// outer InterpEnd: " end"
		if len(interpParts) != 5 {
			t.Fatalf("expected 5 string parts, got %d: %v", len(interpParts), interpParts)
		}
		if interpParts[0] != "outer " || interpParts[1] != "double " || interpParts[4] != " end" {
			t.Errorf("unexpected string parts: %v vs %v", interpParts, expectedParts)
		}
	})

	t.Run("bare dollar gives error with hint", func(t *testing.T) {
		src := "let s = `cost is $100`\n"
		rep := diag.NewReporter()
		lexer.Lex("test.ll", src, rep)
		if !rep.HasErrors() {
			t.Fatalf("expected error for unescaped bare $ in backtick string")
		}
	})
}

func TestLexerUnwindBeforeRBracket(t *testing.T) {
	src := "let arr = [blk <-]\n"
	rep := diag.NewReporter()
	toks := lexer.Lex("unwind_bracket.ll", src, rep)
	if rep.HasErrors() {
		t.Fatalf("unexpected lexer errors:\n%s", rep.Format())
	}
	foundUnwindRBracket := false
	for i := 0; i+1 < len(toks); i++ {
		if toks[i].Kind == token.Unwind && toks[i+1].Kind == token.RBracket {
			foundUnwindRBracket = true
			break
		}
	}
	if !foundUnwindRBracket {
		t.Fatalf("expected Unwind followed by RBracket in `[blk <-]`")
	}
}

func TestLexerReservedKeywordNotOptIdent(t *testing.T) {
	src := "let a = true?\nlet b = if?\nlet c = next?\n"
	rep := diag.NewReporter()
	toks := lexer.Lex("kw_opt.ll", src, rep)
	if rep.HasErrors() {
		t.Fatalf("unexpected lexer errors:\n%s", rep.Format())
	}
	sawKwTrueQuest := false
	sawKwIfQuest := false
	sawOptNext := false
	for i := 0; i < len(toks); i++ {
		if i+1 < len(toks) && toks[i].Kind == token.KwTrue && toks[i+1].Kind == token.Question {
			sawKwTrueQuest = true
		}
		if i+1 < len(toks) && toks[i].Kind == token.KwIf && toks[i+1].Kind == token.Question {
			sawKwIfQuest = true
		}
		if toks[i].Kind == token.OptIdent && toks[i].Text == "next?" {
			sawOptNext = true
		}
		if toks[i].Kind == token.OptIdent && (toks[i].Text == "true?" || toks[i].Text == "if?") {
			t.Fatalf("reserved keyword must not lex as OptIdent: %+v", toks[i])
		}
	}
	if !sawKwTrueQuest || !sawKwIfQuest || !sawOptNext {
		t.Fatalf("unexpected token results: true?=%v if?=%v next?=%v", sawKwTrueQuest, sawKwIfQuest, sawOptNext)
	}
}

func TestLexerNumericUnderscores(t *testing.T) {
	valid := []string{
		"let a = 1_000_000",
		"let b = 0xFF_FF",
		"let c = 0b1010_0101",
		"let d = 1_000.25_5e+1_0",
	}
	for _, src := range valid {
		rep := diag.NewReporter()
		lexer.Lex("num_ok.ll", src, rep)
		if rep.HasErrors() {
			t.Fatalf("unexpected error for valid numeric literal %q:\n%s", src, rep.Format())
		}
	}

	invalid := []string{
		"let a = 0x_1",
		"let b = 0x1_",
		"let c = 0x1__2",
		"let d = 0b_1",
		"let e = 0b1_",
		"let f = 1__2",
		"let g = 1_",
		"let h = 1.2__3",
		"let i = 1.2_",
		"let j = 1e_2",
		"let k = 1e2_",
	}
	for _, src := range invalid {
		rep := diag.NewReporter()
		lexer.Lex("num_bad.ll", src, rep)
		if !rep.HasErrors() {
			t.Fatalf("expected error for invalid numeric underscore in %q", src)
		}
	}
}

func TestLexerRejectsRawNewlineInDoubleQuotedString(t *testing.T) {
	cases := []string{
		"let s = \"hello\nworld\"",
		"let s = \"hello\r\nworld\"",
		"let s = \"hi ${name}\nbye\"",
	}
	for _, src := range cases {
		rep := diag.NewReporter()
		lexer.Lex("str_nl.ll", src, rep)
		if !rep.HasErrors() {
			t.Fatalf("expected unterminated string error for %q", src)
		}
	}
}

// A `!` directly after an identifier names a result value (`cfg!`), except when it begins `!=`.
// Simple string interpolation keeps a trailing `!` as literal text.
func TestLexerResultIdentifiers(t *testing.T) {
	src := "let cfg! = load()\nif(cfg!.is_ok() and a!=b and c! != d): x\nlet s = \"Hello $name!\"\n"
	rep := diag.NewReporter()
	toks := lexer.Lex("res.ll", src, rep)
	if rep.HasErrors() {
		t.Fatalf("unexpected lexer errors:\n%s", rep.Format())
	}
	var got []string
	for _, tk := range toks {
		switch tk.Kind {
		case token.Ident, token.Neq, token.InterpMid, token.InterpEnd:
			got = append(got, tk.Kind.String()+":"+tk.Text)
		}
	}
	want := []string{
		"identifier:cfg!", "identifier:load", "identifier:cfg!", "identifier:is_ok",
		"identifier:a", "!=:!=", "identifier:b", "identifier:c!", "!=:!=", "identifier:d", "identifier:x",
		"identifier:s", "identifier:name",
	}
	joined := strings.Join(got, " ")
	for _, w := range want {
		if !strings.Contains(joined, w) {
			t.Fatalf("missing token %q in %s", w, joined)
		}
	}
	if strings.Contains(joined, "identifier:name!") {
		t.Fatalf("`$name!` in a string must not lex as a result identifier: %s", joined)
	}
}

// A string literal's span covers its quotes, so tools that slice source by span (code actions,
// refactorings) keep the literal intact.
func TestLexerStringLiteralSpanIncludesQuotes(t *testing.T) {
	src := `let s = "a:b"` + "\n"
	rep := diag.NewReporter()
	for _, tk := range lexer.Lex("str.ll", src, rep) {
		if tk.Kind == token.StringLit {
			if got := src[tk.Span.Start.Offset:tk.Span.End.Offset]; got != `"a:b"` {
				t.Fatalf("string literal span = %q, want %q", got, `"a:b"`)
			}
			return
		}
	}
	t.Fatal("no string literal token")
}

func TestLexerConstAndComptimeKeywordsAndASI(t *testing.T) {
	src := "const X = comptime\n    1 + 2\ncomptime if (ok) a\nelse b\n"
	rep := diag.NewReporter()
	toks := lexer.Lex("comptime.ll", src, rep)
	if rep.HasErrors() {
		t.Fatalf("unexpected lexer errors:\n%s", rep.Format())
	}

	var kinds []token.Kind
	for _, tk := range toks {
		if tk.Kind == token.EOF {
			continue
		}
		kinds = append(kinds, tk.Kind)
	}
	want := []token.Kind{
		token.KwConst, token.Ident, token.Assign, token.KwComptime,
		token.IntLit, token.Plus, token.IntLit, token.Semi,
		token.KwComptime, token.KwIf, token.LParen, token.Ident, token.RParen, token.Ident,
		token.KwElse, token.Ident, token.Semi,
	}
	if len(kinds) != len(want) {
		t.Fatalf("got %d tokens %v, want %d %v", len(kinds), kinds, len(want), want)
	}
	for i := range want {
		if kinds[i] != want[i] {
			t.Fatalf("token %d = %v, want %v (all: %v)", i, kinds[i], want[i], kinds)
		}
	}
}

func TestPhase8LexerStrayCloseDelimRecovery(t *testing.T) {
	// L4: Stray ')' inside a block must not pop the enclosing '{' and disable ASI inside the block.
	src := "bind main = fn(): {\n\tlet a = 1)\n\tlet b = 2\n}\n"
	rep := diag.NewReporter()
	toks := lexer.Lex("stray.ll", src, rep)
	semiCount := 0
	for _, tk := range toks {
		if tk.Kind == token.Semi {
			semiCount++
		}
	}
	if semiCount < 2 {
		t.Fatalf("L4: expected ASI semicolons to continue after stray ')', got %d semis (tokens: %v)", semiCount, toks)
	}
}
