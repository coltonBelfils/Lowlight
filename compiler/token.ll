// compiler/token — The lexical token kinds and reserved keywords of Lowlight.
//
// The self-hosted port of `internal/token`. [`Kind`] variants carry the same integer tags as the
// Go `token.Kind` constants, so `int(kind)` agrees across the two implementations;
// `compiler/testdata/token_golden.txt` holds the shared table of tags, names, keyword lookups,
// and automatic-semicolon flags, checked by `test_token_matches_go_golden` here and by
// `TestTokenTableMatchesLowlightPortGolden` in Go.

// The category of a lexical token. The tag values match the Go `token.Kind` constants.
@derive(Equatable)
define Kind enum i32 [
	// End of input.
	eof = 0,
	// A character or sequence that is not a valid token.
	illegal = 1,
	// An identifier: `foo`, `Point`, `int`.
	ident = 2,
	// An identifier with its mandatory `?` suffix: `user?`, `next?`.
	opt_ident = 3,
	// `42`, `0xFF`, `0b1010`, `1_000`.
	int_lit = 4,
	// `3.14`, `1.5e-3`.
	float_lit = 5,
	// `'a'`, `'\n'`.
	char_lit = 6,
	// A string without interpolation: `"hello"`.
	string_lit = 7,
	// The text of an interpolated string before its first `$`.
	interp_start = 8,
	// The text between two interpolations.
	interp_mid = 9,
	// The text after the last interpolation.
	interp_end = 10,
	l_paren = 11,
	r_paren = 12,
	l_bracket = 13,
	r_bracket = 14,
	hash_brack = 15,
	plus_brack = 16,
	l_brace = 17,
	r_brace = 18,
	comma = 19,
	colon = 20,
	// `;`, written or inserted automatically at a newline.
	semi = 21,
	dot = 22,
	quest_dot = 23,
	dot_dot = 24,
	dot_dot_eq = 25,
	at = 26,
	// `<-`, delimited by whitespace.
	unwind = 27,
	// `?`, the prefix of an optional type `?T`.
	question = 28,
	// `??`, the optional fallback.
	quest_quest = 29,
	assign = 30,
	plus = 31,
	minus = 32,
	star = 33,
	slash = 34,
	percent = 35,
	// `&`: a mutable borrow as a prefix, bitwise AND as an infix.
	amp = 36,
	pipe = 37,
	caret = 38,
	tilde = 39,
	shl = 40,
	shr = 41,
	plus_eq = 42,
	minus_eq = 43,
	star_eq = 44,
	slash_eq = 45,
	percent_eq = 46,
	amp_eq = 47,
	pipe_eq = 48,
	caret_eq = 49,
	shl_eq = 50,
	shr_eq = 51,
	eq = 52,
	neq = 53,
	lt = 54,
	lte = 55,
	gt = 56,
	gte = 57,
	kw_let = 58,
	kw_bind = 59,
	kw_const = 60,
	kw_define = 61,
	kw_struct = 62,
	kw_enum = 63,
	kw_interface = 64,
	kw_if = 65,
	kw_else = 66,
	kw_for = 67,
	kw_while = 68,
	kw_in = 69,
	kw_match = 70,
	kw_when = 71,
	kw_func = 72,
	kw_none = 73,
	kw_true = 74,
	kw_false = 75,
	kw_self = 76,
	kw_self_type = 77,
	kw_own = 78,
	kw_and = 79,
	kw_or = 80,
	kw_not = 81,
	kw_as = 82,
	kw_unsafe = 83,
	kw_extern = 84,
	kw_unpack = 85,
	// `fn`: a function value with no captures.
	kw_fn = 86,
	// `cl`: a closure.
	kw_cl = 87,
	kw_comptime = 88,
	kw_import = 89,
]

// The kind's name in diagnostics: the punctuation itself (`"("`, `"<-"`), the keyword (`"let"`), or
// a description (`"identifier"`, `"string literal"`); `"EOF"` and `"ILLEGAL"` for those two.
bind Kind.to_string = fn(self) string:
	match(self):
		when illegal: "ILLEGAL"
		when ident: "identifier"
		when opt_ident: "optional identifier"
		when int_lit: "integer literal"
		when float_lit: "float literal"
		when char_lit: "char literal"
		when string_lit: "string literal"
		when interp_start: "interpolated string start"
		when interp_mid: "interpolated string middle"
		when interp_end: "interpolated string end"
		when l_paren: "("
		when r_paren: ")"
		when l_bracket: "["
		when r_bracket: "]"
		when hash_brack: "#["
		when plus_brack: "+["
		when l_brace: "{"
		when r_brace: "}"
		when comma: ","
		when colon: ":"
		when semi: ";"
		when dot: "."
		when quest_dot: "?."
		when dot_dot: ".."
		when dot_dot_eq: "..="
		when at: "@"
		when unwind: "<-"
		when question: "?"
		when quest_quest: "??"
		when assign: "="
		when plus: "+"
		when minus: "-"
		when star: "*"
		when slash: "/"
		when percent: "%"
		when amp: "&"
		when pipe: "|"
		when caret: "^"
		when tilde: "~"
		when shl: "<<"
		when shr: ">>"
		when plus_eq: "+="
		when minus_eq: "-="
		when star_eq: "*="
		when slash_eq: "/="
		when percent_eq: "%="
		when amp_eq: "&="
		when pipe_eq: "|="
		when caret_eq: "^="
		when shl_eq: "<<="
		when shr_eq: ">>="
		when eq: "=="
		when neq: "!="
		when lt: "<"
		when lte: "<="
		when gt: ">"
		when gte: ">="
		when kw_let: "let"
		when kw_bind: "bind"
		when kw_const: "const"
		when kw_define: "define"
		when kw_struct: "struct"
		when kw_enum: "enum"
		when kw_interface: "interface"
		when kw_if: "if"
		when kw_else: "else"
		when kw_for: "for"
		when kw_while: "while"
		when kw_in: "in"
		when kw_match: "match"
		when kw_when: "when"
		when kw_func: "func"
		when kw_none: "none"
		when kw_true: "true"
		when kw_false: "false"
		when kw_self: "self"
		when kw_self_type: "Self"
		when kw_own: "own"
		when kw_and: "and"
		when kw_or: "or"
		when kw_not: "not"
		when kw_as: "as"
		when kw_unsafe: "unsafe"
		when kw_extern: "extern"
		when kw_unpack: "unpack"
		when kw_fn: "fn"
		when kw_cl: "cl"
		when kw_comptime: "comptime"
		when kw_import: "import"
		default eof: "EOF"

// The keyword [`Kind`] that `s` spells, or [`Kind.ident`] when `s` is not a reserved keyword.
// Keywords are case-sensitive: `Self` is a keyword and `SELF` is not.
bind lookup_keyword = fn(s: string) Kind:
	match(s):
		when "let": Kind.kw_let
		when "bind": Kind.kw_bind
		when "const": Kind.kw_const
		when "define": Kind.kw_define
		when "struct": Kind.kw_struct
		when "enum": Kind.kw_enum
		when "interface": Kind.kw_interface
		when "if": Kind.kw_if
		when "else": Kind.kw_else
		when "for": Kind.kw_for
		when "while": Kind.kw_while
		when "in": Kind.kw_in
		when "match": Kind.kw_match
		when "when": Kind.kw_when
		when "func": Kind.kw_func
		when "none": Kind.kw_none
		when "true": Kind.kw_true
		when "false": Kind.kw_false
		when "self": Kind.kw_self
		when "Self": Kind.kw_self_type
		when "own": Kind.kw_own
		when "and": Kind.kw_and
		when "or": Kind.kw_or
		when "not": Kind.kw_not
		when "as": Kind.kw_as
		when "unsafe": Kind.kw_unsafe
		when "extern": Kind.kw_extern
		when "unpack": Kind.kw_unpack
		when "fn": Kind.kw_fn
		when "cl": Kind.kw_cl
		when "comptime": Kind.kw_comptime
		when "import": Kind.kw_import
		default: Kind.ident

// A single lexed item with its source span and decoded or raw text.
@derive(Copyable)
define Token struct [
	kind: Kind,
	// The decoded text for string and char segments, or the raw source text otherwise.
	text: string = "",
	span: Span = Span[],
	// Whether this [`Kind.semi`] token was synthesized from a newline.
	auto_semi: bool = false,
]

// Whether a newline after a token of this kind may insert an automatic semicolon (Spec §2.3
// rule 2).
bind Kind.triggers_auto_semi = fn(self) bool:
	match(self):
		when ident, opt_ident, int_lit, float_lit, char_lit, string_lit, interp_end: true
		when r_paren, r_bracket, r_brace: true
		when kw_true, kw_false, kw_none, kw_self, kw_self_type, unwind: true
		default: false

// Whether a token of this kind starting the next line suppresses an automatic semicolon from the
// previous line (Spec §2.3 rule 3).
bind Kind.suppresses_auto_semi_on_next_line = fn(self) bool:
	match(self):
		when kw_else, kw_when, dot, quest_dot: true
		default: false

// -----------------------------------------------------------------------------
// Tests
// -----------------------------------------------------------------------------

// Renders the same table as `renderTokenTable` in internal/token/parity_test.go.
@test_only
bind _render_token_table = fn() string: {
	let out = "=== kinds\n"
	let keywords: [string] = []
	comptime for(vr in comp.variants_of[Kind]()): {
		let k = make_variant[Kind](vr)
		out += "${int(k)}\t${k.to_string()}\t${k.triggers_auto_semi()}\t${k.suppresses_auto_semi_on_next_line()}\n"
		if(int(k) >= int(Kind.kw_let)): keywords.push(k.to_string())
	}

	// Keep in step with `parityWords` in the Go test.
	let extra = [
		"",
		"Let",
		"SELF",
		"self_",
		"lets",
		"fn2",
		"_",
		"x",
		"None",
		"True",
		"Import",
		"IF",
	]
	for(w in extra): keywords.push(w.copy())
	out += "=== keywords\n"
	for(w in keywords): out += "\"$w\"\t${int(lookup_keyword(w))}\n"
	out
}

@test_only
const _TOKEN_GOLDEN = comp.embed_str("testdata/token_golden.txt")

@test("token kinds, names, and keywords match the Go implementation's golden table")
bind test_token_matches_go_golden = fn(): {
	let want = _TOKEN_GOLDEN.copy()
	let got = _render_token_table()
	if(got != want): {
		eprintln("got:\n$got")
		assert(false, "compiler/token output differs from compiler/testdata/token_golden.txt")
	}
}

@test("token lookup, flags, and Token defaults")
bind test_token_basics = fn(): {
	assert(lookup_keyword("match") == Kind.kw_match)
	assert(lookup_keyword("Self") == Kind.kw_self_type)
	assert(lookup_keyword("matches") == Kind.ident)
	assert(Kind.r_brace.triggers_auto_semi())
	assert(not Kind.plus.triggers_auto_semi())
	assert(Kind.quest_dot.suppresses_auto_semi_on_next_line())
	assert(not Kind.semi.suppresses_auto_semi_on_next_line())
	assert(Kind.dot_dot_eq.to_string() == "..=")
	let t = Token[kind: Kind.semi, auto_semi: true]
	let u = t.copy()
	assert(u.kind == Kind.semi and u.auto_semi and u.text == "")
	assert(u.span.start.line == 0)
}
