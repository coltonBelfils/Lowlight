// compiler/diag — Source positions, spans, and formatted compiler diagnostics.
//
// The self-hosted port of `internal/diag`. [`Reporter.format`] renders byte for byte what the Go
// implementation renders; `compiler/testdata/diag_golden.txt` holds the shared expected output,
// checked by `test_diag_matches_go_golden` here and by `TestFormatMatchesLowlightPortGolden` in
// Go. Message formatting is done by the caller with string interpolation, so the Go
// `Errorf(span, format, args...)` family takes a finished message here.

// A 1-based line and column location inside a source file.
@derive(Copyable, Equatable)
define Pos struct [
	// The file's path, or `""` for a position not tied to a file.
	file: string = "",
	// 0-based byte offset in the source.
	offset: int = 0,
	// 1-based line number, or `0` when unknown.
	line: int = 0,
	// 1-based column (in characters), or `0` when unknown.
	col: int = 0,
]

// The position as `file:line:col`, `line:col` without a file, or `""` when it is unknown.
bind Pos.to_string = fn(self) string: {
	if(self.file.len() == 0): {
		if(self.line <= 0 and self.col <= 0): func <- ""
		func <- "${self.line}:${self.col}"
	}
	"${self.file}:${self.line}:${self.col}"
}

// A half-open range `[start, end)` in a source file.
@derive(Copyable, Equatable)
define Span struct [
	start: Pos = Pos[],
	end: Pos = Pos[],
]

// The span's start position.
bind Span.pos = fn(self) Pos: self.start.copy()

// The span's start, as [`Pos.to_string`] writes it.
bind Span.to_string = fn(self) string: self.start.to_string()

// Whether a diagnostic is an error, a warning, or an informational note.
@derive(Equatable)
define Severity enum [
	error,
	warning,
	note,
]

// `"error"`, `"warning"`, or `"note"`.
bind Severity.to_string = fn(self) string:
	match(self):
		when warning: "warning"
		when note: "note"
		default error: "error"

// A secondary source location and message attached to a [`Diagnostic`].
@derive(Copyable)
define RelatedInfo struct [
	span: Span = Span[],
	message: string,
]

// One compiler error, warning, or note with its source location.
@derive(Copyable)
define Diagnostic struct [
	// An error code such as `"E0001"`, or `""`.
	code: string = "",
	severity: Severity = Severity.error,
	// What is underlined.
	span: Span = Span[],
	message: string,
	// An actionable suggestion, or `""`.
	hint: string = "",
	related: [RelatedInfo] = [],
	// The whole construct the diagnostic is about when `span` underlines only part of it (a
	// mismatched call underlines its name; `full` covers the call), for quick fixes.
	full: Span = Span[],
	// Machine-readable details for editor quick fixes (for example `"fix": "to_string"`).
	data: #[string: string] = #[],
]

// Collects diagnostics and formats them with source snippets.
define Reporter struct [
	_sources: #[string: [string]],
	_diags: [Diagnostic],
]

// Returns an empty reporter.
bind Reporter.new = fn() Reporter: Reporter[_sources: #[], _diags: []]

// Registers the text of `filename` so diagnostics in it are rendered with a source snippet.
// `\r\n` line endings are treated as `\n`.
bind Reporter.add_source = fn(&self, filename: string, content: string): {
	let normalized = content.replace_all("\r\n", "\n")
	self._sources.insert(filename.copy(), normalized.split("\n"))
}

// Appends a fully specified diagnostic.
bind Reporter.report = fn(&self, d: own Diagnostic): self._diags.push(own d)

// The byte length of 1-based line `line` of a registered file, or `none` if the file isn't
// registered or has no such line.
bind Reporter.line_len = fn(self, file: string, line: int) ?int: {
	let lines = self._sources.get(file) ?? []
	if(line < 1 or line > lines.len()): func <- none
	lines[line - 1].len()
}

// Records an error at `span`.
bind Reporter.error = fn(&self, span: Span, message: string):
	self.report(Diagnostic[span: span.copy(), message: message.copy()])

// Records an error with error code `code`.
bind Reporter.error_code = fn(&self, span: Span, code: string, message: string):
	self.report(Diagnostic[code: code.copy(), span: span.copy(), message: message.copy()])

// Records an error with an actionable hint.
bind Reporter.error_with_hint = fn(&self, span: Span, message: string, hint: string):
	self.report(Diagnostic[span: span.copy(), message: message.copy(), hint: hint.copy()])

// Records an error with an error code and an actionable hint.
bind Reporter.error_code_with_hint = fn(
	&self,
	span: Span,
	code: string,
	message: string,
	hint: string,
): self.report(Diagnostic[
	code: code.copy(),
	span: span.copy(),
	message: message.copy(),
	hint: hint.copy(),
])

// Records a warning, which doesn't fail compilation.
bind Reporter.warn = fn(&self, span: Span, message: string):
	self.report(Diagnostic[severity: Severity.warning, span: span.copy(), message: message.copy()])

// Records an informational note (for example from `comp.log`).
bind Reporter.note = fn(&self, span: Span, message: string):
	self.report(Diagnostic[severity: Severity.note, span: span.copy(), message: message.copy()])

// Reports whether at least one error has been recorded.
bind Reporter.has_errors = fn(self) bool: self.has_error_since(0)

// Every recorded diagnostic, in order.
bind Reporter.diagnostics = fn(self) [Diagnostic]: self._diags.copy()

// The number of recorded diagnostics, warnings and notes included.
bind Reporter.len = fn(self) int: self._diags.len()

// Reports whether an error was recorded at index `start` or later.
bind Reporter.has_error_since = fn(self, start: int) bool: {
	let i = if(start < 0): 0 else: start
	while(i < self._diags.len()): {
		if(self._diags[i].severity == Severity.error): func <- true
		i += 1
	}
	false
}

// Replaces every error recorded at index `start` or later with `f` applied to it.
bind Reporter.rewrite_errors_since = fn(&self, start: int, f: cl(d: Diagnostic) Diagnostic): {
	let i = if(start < 0): 0 else: start
	while(i < self._diags.len()): {
		if(self._diags[i].severity == Severity.error): self._diags[i] = f(self._diags[i])
		i += 1
	}
}

// Renders every recorded diagnostic, separated by blank lines.
bind Reporter.format = fn(self) string: {
	let out = ""
	for(i, d in self._diags): {
		if(i > 0): out.push_byte(u8(10))
		out += self.format_one(d)
	}
	out
}

// `n` right-aligned in a field of `width` spaces, like Go's `%4d`.
bind _pad_int = fn(n: int, width: int) string: {
	let digits = "$n"
	let out = ""
	for(_ in digits.len()..width): out.push_byte(u8(32))
	out + digits
}

// `n` copies of the single-byte string `unit`.
bind _repeat = fn(unit: string, n: int) string: {
	let out = ""
	for(_ in 0..n): out += unit
	out
}

// Appends the source line of `sp` and a caret line underlining it, each line starting with
// `prefix`. Appends nothing if the file isn't registered or has no such line.
bind Reporter._format_source_snippet = fn(self, out: &string, sp: Span, prefix: string): {
	let lines = self._sources.get(sp.start.file) ?? []
	let line_idx = sp.start.line - 1
	if(line_idx < 0 or line_idx >= lines.len()): func <-
	let src_line = lines[line_idx].copy()
	let expanded = src_line.replace_all("\t", "    ")
	out += "$prefix  ${_pad_int(sp.start.line, 4)} | $expanded\n"

	// Caret alignment counts characters, with a tab four columns wide.
	let col = if(sp.start.col - 1 < 0): 0 else: sp.start.col - 1
	let visual_col = 0
	let caret_len = 0
	let has_end_col = sp.end.line == sp.start.line
	let end_col = if(has_end_col): sp.end.col - 1 else: -1
	for(rune_idx, ch in src_line.chars()): {
		let w = if(ch == '\t'): 4 else: 1
		if(rune_idx < col): visual_col += w
		else if(not has_end_col or rune_idx < end_col): caret_len += w
		else: for <-
	}
	if(caret_len < 1): caret_len = 1
	out += "$prefix       | ${_repeat(" ", visual_col)}^${_repeat("~", caret_len - 1)}\n"
}

// Renders one diagnostic: its position, severity, and message, the source snippet, the hint,
// and each related note with its own snippet.
bind Reporter.format_one = fn(self, d: Diagnostic) string: {
	let out = ""
	let pos_str = d.span.start.to_string()
	let prefix = if(pos_str.len() > 0): pos_str + ": " else: ""
	if(d.code.len() > 0): out += "$prefix[${d.code}] ${d.severity.to_string()}: ${d.message}\n"
	else: out += "$prefix${d.severity.to_string()}: ${d.message}\n"
	self._format_source_snippet(&out, d.span, "")
	if(d.hint.len() > 0): out += "       = hint: ${d.hint}\n"
	for(rel in d.related): {
		let rel_pos = rel.span.start.to_string()
		if(rel_pos.len() > 0): {
			out += "       = note: $rel_pos: ${rel.message}\n"
			if(rel.span.start.file.len() > 0):
				self._format_source_snippet(&out, rel.span, "       ")
		} else: out += "       = note: ${rel.message}\n"
	}
	out
}

// -----------------------------------------------------------------------------
// Tests
// -----------------------------------------------------------------------------

@test_only
bind _span = fn(file: string, l1: int, c1: int, l2: int, c2: int) Span: Span[
	start: Pos[file: file.copy(), line: l1, col: c1],
	end: Pos[file: file.copy(), line: l2, col: c2],
]

// Renders the same cases as `renderParityCases` in internal/diag/parity_test.go.
@test_only
bind _render_parity_cases = fn() string: {
	let out = ""
	let section = fn(name: string, body: string) string: "=== $name\n$body\n"

	let pos_strs = [
		Pos[].to_string(),
		Pos[line: 3, col: 4].to_string(),
		Pos[file: "a.ll", line: 1, col: 2].to_string(),
		Pos[col: 5].to_string(),
	]
	out += section("pos_strings", join_strings(pos_strs, "|"))

	let r = Reporter.new()
	r.add_source("utf8.ll", "let x = \"é\" + \tbad")
	r.error(_span("utf8.ll", 1, 16, 1, 19), "bad token")
	out += section("utf8_tab", r.format())

	let r2 = Reporter.new()
	r2.add_source("ml.ll", "let s = \"unterminated\nnext_line")
	r2.error(_span("ml.ll", 1, 9, 2, 5), "unterminated string")
	out += section("multiline", r2.format())

	let r3 = Reporter.new()
	r3.add_source("a.ll", "const X = 1\nconst Y = 2\n")
	r3.report(Diagnostic[message: "global target error"])
	r3.report(Diagnostic[
		span: _span("a.ll", 2, 7, 2, 8),
		message: "redefined symbol",
		related: [
			RelatedInfo[span: _span("a.ll", 1, 7, 1, 8), message: "previous definition here"],
			RelatedInfo[message: "declared in a generated file"],
			RelatedInfo[span: Span[start: Pos[line: 9, col: 1]], message: "position without a file"],
		],
	])
	out += section("zero_and_related", r3.format())

	let r4 = Reporter.new()
	r4.add_source("crlf.ll", "bind f = fn():\r\n\tlet y = 1\r\n")
	r4.error_code_with_hint(
		_span("crlf.ll", 2, 6, 2, 7),
		"E0042",
		"unused variable `y`",
		"prefix it with `_`",
	)
	r4.warn(_span("crlf.ll", 1, 1, 1, 5), "shadowed binding")
	r4.note(_span("crlf.ll", 2, 10, 2, 10), "comp.log: hi")
	r4.error_code(_span("crlf.ll", 7, 1, 7, 2), "E0001", "past the last line")
	r4.error_with_hint(_span("crlf.ll", 1, 0, 1, 3), "column zero", "check the lexer")
	r4.error(_span("crlf.ll", 1, 14, 1, 14), "at end of line")
	r4.error(_span("crlf.ll", 1, 6, 1, 2), "end before start")
	r4.error(_span("other.ll", 1, 1, 1, 2), "file without source")
	out += section("codes_hints_severities", r4.format())
	out
}

@test_only
const _GOLDEN = comp.embed_str("testdata/diag_golden.txt")

@test("diag formatting matches the Go implementation's golden output")
bind test_diag_matches_go_golden = fn(): {
	let want = _GOLDEN.copy()
	let got = _render_parity_cases()
	if(got != want): {
		eprintln("got:\n$got")
		assert(false, "compiler/diag output differs from compiler/testdata/diag_golden.txt")
	}
}

@test("diag Reporter counts, filters, and rewrites diagnostics")
bind test_diag_reporter_bookkeeping = fn(): {
	let r = Reporter.new()
	assert(r.len() == 0 and not r.has_errors())
	r.add_source("f.ll", "a\r\nbcd\n")
	assert(r.line_len("f.ll", 1) == 1)
	assert(r.line_len("f.ll", 2) == 3)
	assert(r.line_len("f.ll", 3) == 0)
	assert(r.line_len("f.ll", 4) == none)
	assert(r.line_len("f.ll", 0) == none)
	assert(r.line_len("g.ll", 1) == none)

	r.warn(Span[], "w")
	assert(r.len() == 1 and not r.has_errors() and not r.has_error_since(-5))
	r.error(Span[], "e1")
	r.note(Span[], "n")
	r.error(Span[], "e2")
	assert(r.has_errors() and r.has_error_since(3) and not r.has_error_since(4))
	r.rewrite_errors_since(
		2,
		cl(d: Diagnostic) Diagnostic: {
			let c = d.copy()
			c.message = "rewritten " + d.message
			c
		},
	)
	let ds = r.diagnostics()
	assert(ds.len() == 4)
	assert(ds[0].message == "w" and ds[1].message == "e1" and ds[2].message == "n")
	assert(ds[3].message == "rewritten e2")
	assert(Span[start: Pos[line: 2, col: 3]].pos().line == 2)
	assert(Severity.warning.to_string() == "warning")
}
