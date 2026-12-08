// std/strfmt — Number/currency/byte formatting, string padding, truncation, and case conversions.
//
// Implemented in pure Lowlight for human-readable numbers, aligned tables, and identifier normalization.

// -----------------------------------------------------------------------------
// Number & Data Formatting Methods on Primitive Types (float & int)
// -----------------------------------------------------------------------------

// Formats this [`float`] with `precision` decimal digits (or general format when `precision < 0`).
const float.format_float = fn(self, precision: int) string:
	if(precision < 0): "$self" else: format_float_prec(self, precision)

// Shorthand alias for [`float.format_float`].
const float.format = fn(self, precision: int) string: self.format_float(precision)

// Formats this [`int`] as a base-10 decimal string.
const int.format_int = fn(self) string: "$self"

// Formats this [`int`] with ASCII comma thousands separators (e.g. `"1,234,567"`).
const int.format_commas = fn(self) string: {
	if(self == -9223372036854775807 - 1): func <- "-9,223,372,036,854,775,808"
	let is_neg = self < 0
	let abs_val = if(is_neg): -self else: self
	let s = "$abs_val"
	let n = s.len()
	if(n <= 3):
		if(is_neg): "-$s" else: s
	else: {
		let out = if(is_neg): "-" else: ""
		let rem = n % 3
		if(rem > 0): {
			out.push(s[0..rem])
			if(rem < n): out.push(",")
		}
		let i = rem
		for(i < n): {
			out.push(s[i..i + 3])
			i += 3
			if(i < n): out.push(",")
		}
		out
	}
}

// Alias for [`int.format_commas`].
const int.format_int_commas = fn(self) string: self.format_commas()

// Formats this [`float`] with `precision` fractional digits and comma thousands separators.
const float.format_commas = fn(self, precision: int) string: {
	let s = self.format_float(precision)
	if(not (self == self) or s.contains("e") or s.contains("E") or s.contains("inf") or s.contains("Inf") or s.contains("nan") or s.contains("NaN")):
		func <- s
	let dot_pos? = s.index_of(".")
	if(dot_pos? as dot): {
		let int_part = s[0..dot]
		let frac_part = s[dot..s.len()]
		let is_neg = int_part.starts_with("-")
		let digits = if(is_neg): int_part[1..int_part.len()] else: int_part
		let n = digits.len()
		let out = if(is_neg): "-" else: ""
		let rem = n % 3
		if(rem > 0): {
			out.push(digits[0..rem])
			if(rem < n): out.push(",")
		}
		let i = rem
		for(i < n): {
			out.push(digits[i..i + 3])
			i += 3
			if(i < n): out.push(",")
		}
		out.push(frac_part)
		out
	} else: {
		let is_neg = s.starts_with("-")
		let digits = if(is_neg): s[1..s.len()] else: s
		let n = digits.len()
		let out = if(is_neg): "-" else: ""
		let rem = n % 3
		if(rem > 0): {
			out.push(digits[0..rem])
			if(rem < n): out.push(",")
		}
		let i = rem
		for(i < n): {
			out.push(digits[i..i + 3])
			i += 3
			if(i < n): out.push(",")
		}
		out
	}
}

// Alias for [`float.format_commas`].
const float.format_float_commas = fn(self, precision: int) string: self.format_commas(precision)

// Formats this byte size in human-readable units (`B`, `KB`, `MB`, `GB`, or `TB`).
const int.format_bytes = fn(self) string: {
	let neg = self < 0
	let sign = if(neg): "-" else: ""
	let mag = if(neg): -float(self) else: float(self)
	if(mag < 1024.0): "$self B"
	else if(mag < 1048576.0): {
		let kb = mag / 1024.0
		"$sign${kb.format_float(2)} KB"
	} else if(mag < 1073741824.0): {
		let mb = mag / 1048576.0
		"$sign${mb.format_float(2)} MB"
	} else if(mag < 1099511627776.0): {
		let gb = mag / 1073741824.0
		"$sign${gb.format_float(2)} GB"
	} else: {
		let tb = mag / 1099511627776.0
		"$sign${tb.format_float(2)} TB"
	}
}

// Scales this fraction (`0.25` -> `"25%"`) and formats it as a percentage with `precision` decimals.
const float.format_percent = fn(self, precision: int) string: {
	let pct = self * 100.0
	"${pct.format_float(precision)}%"
}

// Formats this numeric amount prefixed with `symbol` and comma-grouped to `precision` decimal places.
const float.format_currency = fn(self, symbol: string, precision: int) string: {
	let formatted = self.format_commas(precision)
	"$symbol$formatted"
}

// Deprecated: use `strconv.float_to_str`.
@deprecated("use strconv.float_to_str")
const format_float = fn(v: float, precision: int) string: v.format_float(precision)

// Deprecated: use `strconv.int_to_str`.
@deprecated("use strconv.int_to_str")
const format_int = fn(v: int) string: v.format_int()

// Function form of [`int.format_commas`].
const format_int_commas = fn(v: int) string: v.format_commas()

// Function form of [`float.format_commas`].
const format_float_commas = fn(v: float, precision: int) string: v.format_commas(precision)

// Function form of [`int.format_bytes`].
const format_bytes = fn(bytes: int) string: bytes.format_bytes()

// Function form of [`float.format_percent`].
const format_percent = fn(v: float, precision: int) string: v.format_percent(precision)

// Function form of [`float.format_currency`].
const format_currency = fn(amount: float, symbol: string, precision: int) string:
	amount.format_currency(symbol, precision)

// -----------------------------------------------------------------------------
// Integer Padding Functions & Methods
// -----------------------------------------------------------------------------

// Formats signed integer `val` left-padded with `'0'` to at least `width` characters.
const pad_int_zeros = fn(val: int, width: int) string: {
	let s = "$val"
	// Compare before subtracting: `width - s.len()` would wrap for a very negative width.
	if(width <= s.len()): func <- s
	let diff = width - s.len()
	let out = ""
	if(s.starts_with("-")): {
		out.push("-")
		for(i in 0..diff): out.push("0")
		out.push(s[1..s.len()])
		func <- out
	}
	for(i in 0..diff): out.push("0")
	out.push(s)
	out
}

// Formats signed integer `val` left-padded with spaces to at least `width` characters.
const pad_int_spaces = fn(val: int, width: int) string: {
	let s = "$val"
	if(width <= s.len()): func <- s
	let diff = width - s.len()
	let out = ""
	for(i in 0..diff): out.push(" ")
	out.push(s)
	out
}

// Method form of [`pad_int_zeros`].
const int.pad_zeros = fn(self, width: int) string: pad_int_zeros(self, width)

// Method form of [`pad_int_spaces`].
const int.pad_spaces = fn(self, width: int) string: pad_int_spaces(self, width)

// -----------------------------------------------------------------------------
// String Extension Methods (Uniform Method Call Syntax)
// -----------------------------------------------------------------------------

const _strfmt_char_count = fn(s: string) int: {
	let n = 0
	for(ch in s): n += 1
	n
}

const _strfmt_first_char = fn(fill: string) char: {
	if(fill.len() == 0): func <- ' '
	let next_i = 0
	str_utf8_next(fill, 0, &next_i)
}

const _pad_left_fill = fn(s: string, width: int, fill: string) string: {
	let count = _strfmt_char_count(s)
	if(width <= count): func <- s.copy()
	let diff = width - count
	let fill_unit = _strfmt_first_char(fill).to_string()
	let out = string.with_capacity(s.len() + diff * fill_unit.len())
	for(i in 0..diff): out.push(fill_unit)
	out.push(s)
	out
}

// Deprecated: use `strings`'s [`string.pad_left_char`] (or [`string.pad_left`] for spaces).
@deprecated("use strings.pad_left_char")
const string.pad_left_fill = fn(self, width: int, fill: string) string: _pad_left_fill(self, width, fill)

// Left-pads the string with spaces to at least `width` Unicode codepoints.
const string.pad_left = fn(self, width: int) string: _pad_left_fill(self, width, " ")

const _pad_right_fill = fn(s: string, width: int, fill: string) string: {
	let count = _strfmt_char_count(s)
	if(width <= count): func <- s.copy()
	let diff = width - count
	let fill_unit = _strfmt_first_char(fill).to_string()
	let out = string.with_capacity(s.len() + diff * fill_unit.len())
	out.push(s)
	for(i in 0..diff): out.push(fill_unit)
	out
}

// Deprecated: use `strings`'s [`string.pad_right_char`] (or [`string.pad_right`] for spaces).
@deprecated("use strings.pad_right_char")
const string.pad_right_fill = fn(self, width: int, fill: string) string: _pad_right_fill(self, width, fill)

// Right-pads the string with spaces to at least `width` Unicode codepoints.
const string.pad_right = fn(self, width: int) string: _pad_right_fill(self, width, " ")

const _center_fill = fn(s: string, width: int, fill: string) string: {
	let count = _strfmt_char_count(s)
	if(width <= count): func <- s.copy()
	let diff = width - count
	let left_pad = diff / 2
	let right_pad = diff - left_pad
	let fill_unit = _strfmt_first_char(fill).to_string()
	let out = string.with_capacity(s.len() + diff * fill_unit.len())
	for(i in 0..left_pad): out.push(fill_unit)
	out.push(s)
	for(i in 0..right_pad): out.push(fill_unit)
	out
}

// Deprecated: use `strings`'s [`string.center_char`] (or [`string.center`] for spaces).
@deprecated("use strings.center_char")
const string.center_fill = fn(self, width: int, fill: string) string: _center_fill(self, width, fill)

// Centers the string with spaces within `width` Unicode codepoints.
const string.center = fn(self, width: int) string: _center_fill(self, width, " ")

const _utf8_floor_boundary = fn(s: string, idx: int) int: {
	if(idx <= 0): func <- 0
	if(idx >= s.len()): func <- s.len()
	let i = idx
	for(i > 0 and (s.byte_at(i) & u8(0xc0)) == u8(0x80)): i -= 1
	i
}

// Truncates the string to at most `max_len` bytes on a UTF-8 boundary, appending `ellipsis` when shortened.
const string.truncate_with = fn(self, max_len: int, ellipsis: string) string:
	if(max_len <= 0): ""
	else if(self.len() <= max_len): self.copy()
	else if(max_len <= ellipsis.len()): self[0.._utf8_floor_boundary(self, max_len)]
	else: {
		let keep = _utf8_floor_boundary(self, max_len - ellipsis.len())
		let out = self[0..keep]
		out.push(ellipsis)
		out
	}

// Truncates the string to `max_len` bytes using `"..."` as the ellipsis.
const string.truncate = fn(self, max_len: int) string: self.truncate_with(max_len, "...")

// Converts words delimited by whitespace, `'_'`, or `'-'` to Title Case.
// (For sentence case on the first byte only, use `strings`'s [`string.capitalize`].)
const string.to_title = fn(self) string: {
	let out = ""
	let capitalize_next = true
	for(ch in self):
		if(ch == ' ' or ch == '\t' or ch == '\n' or ch == '_' or ch == '-'): {
			capitalize_next = true
			out.push_char(ch)
		} else if(capitalize_next): {
			capitalize_next = false
			let c = if(ch >= 'a' and ch <= 'z'): char(int(ch) - 32) else: ch
			out.push_char(c)
		} else: {
			let c = if(ch >= 'A' and ch <= 'Z'): char(int(ch) + 32) else: ch
			out.push_char(c)
		}
	out
}

// Converts camelCase, spaces, or hyphens into `snake_case`.
const string.to_snake_case = fn(self) string: {
	let out = ""
	let prev_was_sep = true
	for(i, ch in self):
		if(ch == ' ' or ch == '-' or ch == '_'): {
			if(not prev_was_sep and out.len() > 0): out.push("_")
			prev_was_sep = true
		} else if(ch >= 'A' and ch <= 'Z'): {
			if(not prev_was_sep and out.len() > 0): out.push("_")
			out.push_char(char(int(ch) + 32))
			prev_was_sep = false
		} else: {
			out.push_char(ch)
			prev_was_sep = false
		}
	out
}

// Converts camelCase, spaces, or underscores into `kebab-case`.
const string.to_kebab_case = fn(self) string: {
	let s = self.to_snake_case()
	s.replace_all("_", "-")
}

// Converts snake_case, kebab-case, or spaced words into `camelCase`.
const string.to_camel_case = fn(self) string: {
	let out = ""
	let upper_next = false
	let is_first = true
	for(ch in self):
		if(ch == ' ' or ch == '_' or ch == '-'): upper_next = true
		else if(is_first): {
			is_first = false
			upper_next = false
			let c = if(ch >= 'A' and ch <= 'Z'): char(int(ch) + 32) else: ch
			out.push_char(c)
		} else if(upper_next): {
			upper_next = false
			let c = if(ch >= 'a' and ch <= 'z'): char(int(ch) - 32) else: ch
			out.push_char(c)
		} else: out.push_char(ch)
	out
}

// Wraps the string in double quotes and escapes `\"`, `\\`, `\n`, `\t`, `\r`, `\0`, `\b`, `\f`, and other ASCII control characters as `\u00XX`.
const string.quote = fn(self) string: {
	let hex = "0123456789abcdef"
	let out = "\""
	for(ch in self): {
		let code = int(ch)
		if(ch == '"'): out.push("\\\"")
		else if(ch == '\\'): out.push("\\\\")
		else if(ch == '\n'): out.push("\\n")
		else if(ch == '\t'): out.push("\\t")
		else if(ch == '\r'): out.push("\\r")
		else if(code == 0): out.push("\\0")
		else if(code == 8): out.push("\\b")
		else if(code == 12): out.push("\\f")
		else if(code < 32 or code == 127): {
			let hi = hex.byte_at((code >> 4) & 0x0f)
			let lo = hex.byte_at(code & 0x0f)
			out.push("\\u00")
			out.push_byte(hi)
			out.push_byte(lo)
		} else: out.push_char(ch)
	}
	out.push("\"")
	out
}

const _strfmt_hex_digit = fn(b: u8) int: {
	let v = int(b)
	if(v >= 48 and v <= 57): func <- v - 48
	if(v >= 65 and v <= 70): func <- v - 65 + 10
	if(v >= 97 and v <= 102): func <- v - 97 + 10
	-1
}

const _strfmt_parse_hex4 = fn(s: string, pos: int) int: {
	if(pos + 4 > s.len()): func <- -1
	let d0 = _strfmt_hex_digit(s.byte_at(pos))
	let d1 = _strfmt_hex_digit(s.byte_at(pos + 1))
	let d2 = _strfmt_hex_digit(s.byte_at(pos + 2))
	let d3 = _strfmt_hex_digit(s.byte_at(pos + 3))
	if(d0 < 0 or d1 < 0 or d2 < 0 or d3 < 0): func <- -1
	(d0 << 12) | (d1 << 8) | (d2 << 4) | d3
}

// Unquotes a trimmed double-quoted string and decodes escape sequences (`\n`, `\t`, `\r`, `\"`, `\\`, `\/`, `\b`, `\f`, `\0`, `\'`, and `\uXXXX` including UTF-16 surrogate pairs), returning `none` if unquoted or malformed.
const string.unquote = fn(self) ?string: {
	let trimmed = self.trim()
	let tlen = trimmed.len()
	if(tlen < 2): func <- none
	if(trimmed.byte_at(0) != u8(34) or trimmed.byte_at(tlen - 1) != u8(34)): func <- none
	let inner = trimmed[1..tlen - 1]
	let n = inner.len()
	let out = ""
	let i = 0
	while(i < n): {
		let b = inner.byte_at(i)
		if(b == u8(34)): func <- none
		if(b == u8(92)): {
			i += 1
			if(i >= n): func <- none
			let esc = char(int(inner.byte_at(i)))
			i += 1
			if(esc == 'n'): out.push_byte(u8(10))
			else if(esc == 't'): out.push_byte(u8(9))
			else if(esc == 'r'): out.push_byte(u8(13))
			else if(esc == '"'): out.push_byte(u8(34))
			else if(esc == '\\'): out.push_byte(u8(92))
			else if(esc == '/'): out.push_byte(u8(47))
			else if(esc == 'b'): out.push_byte(u8(8))
			else if(esc == 'f'): out.push_byte(u8(12))
			else if(esc == '0'): out.push_byte(u8(0))
			else if(esc == '\''): out.push_byte(u8(39))
			else if(esc == 'u'): {
				let u1 = _strfmt_parse_hex4(inner, i)
				if(u1 < 0): func <- none
				i += 4
				if(u1 >= 0xD800 and u1 <= 0xDBFF): {
					if(i + 6 > n or inner.byte_at(i) != u8(92) or inner.byte_at(i + 1) != u8(117)):
						func <- none
					let u2 = _strfmt_parse_hex4(inner, i + 2)
					if(u2 < 0xDC00 or u2 > 0xDFFF): func <- none
					i += 6
					let cp = 0x10000 + ((u1 - 0xD800) << 10) + (u2 - 0xDC00)
					out.push_char(char(cp))
				} else if(u1 >= 0xDC00 and u1 <= 0xDFFF): func <- none
				else: out.push_char(char(u1))
			} else: func <- none
		} else: {
			out.push_byte(b)
			i += 1
		}
	}
	out
}

// Prefixes every non-empty line in the string with `spaces` ASCII spaces.
const string.indent = fn(self, spaces: int) string: {
	if(spaces <= 0): func <- self.copy()
	let prefix = ""
	for(i in 0..spaces): prefix.push(" ")
	let lines = self.split("\n")
	let out_lines: [string] = []
	for(line in lines):
		if(line.len() > 0): out_lines.push("$prefix$line") else: out_lines.push("")
	out_lines.join("\n")
}

const _str_matches_at = fn(s: string, pos: int, sub: string) bool: {
	let j = 0
	let n = sub.len()
	for(j < n): {
		if(s.byte_at(pos + j) != sub.byte_at(j)): func <- false
		j += 1
	}
	true
}

// Deprecated: use `strings`'s [`string.count`].
@deprecated("use strings.count")
const string.count_occurrences = fn(self, sub: string) int: {
	let sub_len = sub.len()
	if(sub_len == 0 or self.len() < sub_len): func <- 0
	let count = 0
	let i = 0
	let limit = self.len() - sub_len
	while(i <= limit):
		if(_str_matches_at(self, i, sub)): {
			count += 1
			i += sub_len
		} else: i += 1
	count
}

// -----------------------------------------------------------------------------
// Inline Unit Tests
// -----------------------------------------------------------------------------

@test("strfmt numeric formatting: commas, bytes, percent, currency")
bind test_strfmt_numeric_formatting = fn(): {
	assert(1000000.format_commas() == "1,000,000", "1,000,000 commas")
	assert((-1234567).format_commas() == "-1,234,567", "negative commas")
	assert(123.format_commas() == "123", "short number commas")

	assert(500.format_bytes() == "500 B", "format bytes B")
	assert(1048576.format_bytes() == "1.00 MB", "format bytes MB")

	assert(0.125.format_percent(1) == "12.5%", "format percent")
	assert(49.99.format_currency("\$", 2) == "\$49.99", "format currency")
}

@test("strfmt padding, alignment, and truncation")
bind test_strfmt_padding_and_truncation = fn(): {
	assert(pad_int_zeros(42, 5) == "00042", "pad_int_zeros")
	assert(pad_int_spaces(42, 5) == "   42", "pad_int_spaces")

	assert("hello".pad_left(8) == "   hello", "pad_left")
	assert("hello".pad_right(8) == "hello   ", "pad_right")
	assert("hello".center(9) == "  hello  ", "center")

	assert("café".pad_left(6) == "  café", "pad_left utf8")
	assert("café".pad_right(6) == "café  ", "pad_right utf8")
	assert("😀".center(5) == "  😀  ", "center emoji")
	assert("αβ".pad_left_fill(5, "·") == "···αβ", "pad_left_fill utf8")
	assert("αβ".pad_right_fill(5, "★☆") == "αβ★★★", "pad_right_fill utf8 first codepoint")
	assert("αβ".center_fill(5, "—") == "—αβ——", "center_fill utf8")
	assert("αβ".pad_left_fill(4, "") == "  αβ", "pad_left_fill empty fill defaults to space")
	assert("café".pad_left(4) == "café", "pad_left utf8 exact")
	assert("café".pad_left(-1) == "café", "pad_left utf8 negative")

	assert("very long string here".truncate(10) == "very lo...", "truncate long")
	assert("short".truncate(10) == "short", "truncate short")
	assert("hello".truncate(0) == "", "truncate zero")
	assert("hello".truncate(-5) == "", "truncate negative")
	assert("".truncate(-1) == "", "truncate empty negative")
	assert("hello".truncate_with(2, "...") == "he", "truncate smaller than ellipsis")
	assert("hello".truncate_with(-3, "") == "", "truncate empty ellipsis negative")
}

@test("strfmt case conversions: title, snake, kebab, camel")
bind test_strfmt_casing_and_transforms = fn(): {
	assert("hello world".to_title() == "Hello World", "to_title")
	assert("helloWorld".to_snake_case() == "hello_world", "to_snake_case")
	assert("helloWorld".to_kebab_case() == "hello-world", "to_kebab_case")
	assert("hello_world".to_camel_case() == "helloWorld", "to_camel_case")
}

@test("strfmt quote, unquote, and indentation")
bind test_strfmt_quote_and_indent = fn(): {
	let quoted = "hello\nworld".quote()
	assert(quoted == "\"hello\\nworld\"", "quote")

	let unquoted? = quoted.unquote()
	assert(unquoted? == "hello\nworld", "unquote")

	let indented = "line1\nline2".indent(2)
	assert(indented == "  line1\n  line2", "indent")
}

@test("strfmt unquote escapes and validation")
bind test_strfmt_unquote_escapes = fn(): {
	assert("\"\"".unquote() == "", "unquote empty quoted")
	assert("  \"hi\"  ".unquote() == "hi", "unquote trimmed")
	assert("\"héllo 🌍\"".unquote() == "héllo 🌍", "unquote utf8 passthrough")

	let std_esc? = "\"\\n\\t\\r\\\"\\\\\\/\\b\\f\\0\\'\"".unquote()
	assert(std_esc? == "\n\t\r\"\\/\x08\x0c\0'", "unquote standard escapes")

	// Trailing backslash validation
	assert("\"abc\\\"".unquote() == none, "unquote trailing backslash after chars")
	assert("\"\\\"".unquote() == none, "unquote lone backslash")
	assert("\"\\\\\"".unquote() == "\\", "unquote escaped backslash")
	assert("\"\\\\\\\"".unquote() == none, "unquote odd trailing backslashes")

	// Missing quotes, unescaped inner quotes, and unknown escapes
	assert("".unquote() == none, "unquote empty")
	assert("\"".unquote() == none, "unquote single quote")
	assert("hello".unquote() == none, "unquote no quotes")
	assert("\"hello".unquote() == none, "unquote missing closing quote")
	assert("hello\"".unquote() == none, "unquote missing opening quote")
	assert("\"a\"b\"".unquote() == none, "unquote unescaped inner quote")
	assert("\"\\q\"".unquote() == none, "unquote unknown escape")
	assert("\"prefix\\z\"".unquote() == none, "unquote unknown escape after prefix")

	// Valid \uXXXX BMP escapes
	assert("\"\\u0041\"".unquote() == "A", "unquote u0041")
	assert("\"\\u00e9\"".unquote() == "é", "unquote u00e9 lowercase")
	assert("\"\\u03B1\"".unquote() == "α", "unquote u03B1")
	assert("\"\\u4E2D\"".unquote() == "中", "unquote u4E2D")
	assert("\"a\\u0041b\\u0042c\"".unquote() == "aAbBc", "unquote mixed uXXXX")
	let nul? = "\"\\u0000\"".unquote()
	if(nul? as n): {
		assert(n.len() == 1 and n.byte_at(0) == u8(0), "unquote u0000 byte")
	} else: assert(false, "unquote u0000 should not be none")
	assert(nul? == "\0", "unquote u0000")
	assert("\"\\uD7FF\"".unquote() == char(0xD7FF).to_string(), "unquote uD7FF")
	assert("\"\\uE000\"".unquote() == char(0xE000).to_string(), "unquote uE000")

	// Valid UTF-16 surrogate pairs
	assert("\"\\uD83D\\uDE00\"".unquote() == "😀", "unquote emoji surrogate pair")
	assert("\"\\ud83d\\ude00\"".unquote() == "😀", "unquote lowercase surrogate pair")
	assert("\"\\uD800\\uDC00\"".unquote() == char(0x10000).to_string(), "unquote min surrogate pair")
	assert("\"\\uDBFF\\uDFFF\"".unquote() == char(0x10FFFF).to_string(), "unquote max surrogate pair")

	// Invalid \uXXXX escapes: truncated, non-hex, lone/mismatched surrogates
	assert("\"\\u\"".unquote() == none, "unquote truncated u")
	assert("\"\\u1\"".unquote() == none, "unquote truncated u1")
	assert("\"\\u12\"".unquote() == none, "unquote truncated u12")
	assert("\"\\u123\"".unquote() == none, "unquote truncated u123")
	assert("\"abc\\u12\"".unquote() == none, "unquote truncated u after prefix")
	assert("\"\\u004G\"".unquote() == none, "unquote non-hex G")
	assert("\"\\uZZZZ\"".unquote() == none, "unquote non-hex ZZZZ")
	assert("\"\\u12 4\"".unquote() == none, "unquote space in hex")
	assert("\"\\u{41}\"".unquote() == none, "unquote braced unicode escape")
	assert("\"\\uD83D\"".unquote() == none, "unquote lone high surrogate")
	assert("\"\\uD83Dabc\"".unquote() == none, "unquote high surrogate followed by text")
	assert("\"\\uD83D\\n\"".unquote() == none, "unquote high surrogate followed by \\n")
	assert("\"\\uD83D\\uDE0\"".unquote() == none, "unquote high surrogate short low")
	assert("\"\\uD83D\\uDE0G\"".unquote() == none, "unquote high surrogate invalid hex low")
	assert("\"\\uD83D\\u0041\"".unquote() == none, "unquote high surrogate followed by BMP")
	assert("\"\\uD83D\\uD83D\"".unquote() == none, "unquote two high surrogates")
	assert("\"\\uDC00\"".unquote() == none, "unquote lone low surrogate")
	assert("\"\\uDE00\\uD83D\"".unquote() == none, "unquote reversed surrogate pair")
}

@test("strfmt count_occurrences edge cases and large input")
bind test_strfmt_count_occurrences = fn(): {
	assert("banana".count_occurrences("an") == 2, "count_occurrences an")
	assert("banana".count_occurrences("na") == 2, "count_occurrences na")
	assert("aaa".count_occurrences("aa") == 1, "count_occurrences non-overlapping")
	assert("aaaa".count_occurrences("aa") == 2, "count_occurrences even non-overlapping")
	assert("abc".count_occurrences("") == 0, "count_occurrences empty needle")
	assert("".count_occurrences("a") == 0, "count_occurrences empty haystack")
	assert("ab".count_occurrences("abcd") == 0, "count_occurrences longer needle")
	assert("αβγαβ".count_occurrences("αβ") == 2, "count_occurrences utf8")

	let large = ""
	for(i in 0..10000): large.push_byte(u8(97))
	assert(large.count_occurrences("a") == 10000, "count_occurrences 10k single-byte")
	assert(large.count_occurrences("aa") == 5000, "count_occurrences 10k pair")
	assert(large.count_occurrences("b") == 0, "count_occurrences 10k absent")
}

@test("format_float honors precision beyond 15 digits exactly")
bind test_strfmt_high_precision = fn(): {
	assert((0.1).format_float(20) == "0.10000000000000000555", "0.1 to 20 places")
	assert((1.0 / 3.0).format_float(25) == "0.3333333333333333148296163", "1/3 to 25 places")
	assert((2.5).format_float(17) == "2.50000000000000000", "exact value padded")
	assert((-0.000123).format_float(20) == "-0.00012300000000000001", "negative")
	assert((1e22).format_float(16) == "10000000000000000000000.0000000000000000", "large integer")
	assert((0.1).format_float(2) == "0.10", "short precisions unchanged")
}

@test("strfmt pad_int_zeros negative, format_commas scientific/non-finite, and UTF-8 truncate_with")
bind test_strfmt_phase8_fixes = fn(): {
	assert(pad_int_zeros(-5, 4) == "-005", "H19 negative pad_int_zeros sign before zeros")
	assert(pad_int_zeros(-12345, 4) == "-12345", "H19 negative pad_int_zeros already wider")
	assert(pad_int_zeros(5, 4) == "0005", "positive pad_int_zeros unchanged")

	let sci = (1e25).format_commas(-1)
	assert(not sci.contains(","), "M22 scientific notation not corrupted with commas")
	assert((1e6).format_commas(-1) == "1e+06", "1e+06 format_commas keeps scientific notation")
	assert((1e6).format_currency("\$", -1) == "\$1e+06", "1e+06 format_currency keeps scientific notation")
	assert((1e25).format_currency("\$", -1) == "\$$sci", "1e+25 format_currency keeps scientific notation")
	assert((12345.67).format_commas(2) == "12,345.67", "M22 normal float format_commas")
	assert((0.0 / 0.0).format_commas(2) == "nan", "M22 NaN format_commas")
	assert((1.0 / 0.0).format_commas(2) == "inf", "M22 Inf format_commas")

	let utf = "héllo🚀world".truncate_with(6, "…")
	assert(utf.ends_with("…") and utf.len() <= 6, "L13 truncate_with respects UTF-8 boundaries")
}

@test("strfmt format_bytes negative/TB and quote/unquote ASCII control round-trips")
bind test_strfmt_bytes_and_quote_controls = fn(): {
	assert((-512).format_bytes() == "-512 B", "negative bytes")
	assert((-2048).format_bytes() == "-2.00 KB", "negative kilobytes")
	assert((-1048576).format_bytes() == "-1.00 MB", "negative megabytes")
	assert((1099511627776).format_bytes() == "1.00 TB", "one terabyte")
	assert((-2199023255552).format_bytes() == "-2.00 TB", "negative two terabytes")

	for(c in 0..32): {
		let s = ""
		s.push_byte(u8(c))
		let q = s.quote()
		let u? = q.unquote()
		assert(u? == s, "quote/unquote round-trip control byte $c: $q")
	}
	let del_s = ""
	del_s.push_byte(u8(127))
	let del_q = del_s.quote()
	assert(del_q == "\"\\u007f\"", "DEL quote escaping")
	assert(del_q.unquote() == del_s, "DEL unquote round-trip")
}

// Strings that are not valid UTF-8, or sit at awkward boundaries.
const _hostile_strings = fn() [string]: {
	let out: [string] = [
		"",
		" ",
		"a",
		"\t\n",
		"é",
		"日本",
		"😀",
		"ß",
		"Σ",
		"ΑΣ",
		"Σ'",
		"İ",
		"\"",
		"\"\"",
		"\"\\",
		"\"\\u\"",
		"\"\\uD800\"",
		"\"\\uD800\\u0041\"",
		"\"\\uDC00\"",
		"\"\\uZZZZ\"",
		"\"\\u12\"",
		"\"\\x\"",
		"\"a\"b\"",
		"\\",
		"a_b-c d",
		"__",
		"--",
		"  a  ",
		"\r\n\r\n",
		"a\n\nb\n",
	]
	for(bytes in [
		[255],
		[128],
		[192],
		[224, 128],
		[240, 159, 152],
		[237, 160, 128],
		[192, 128],
		[244, 144, 128, 128],
		[97, 255, 98],
		[206],
		[195, 255],
	]): {
		let s = ""
		for(b in bytes): s.push_byte(u8(b))
		out.push(s.copy())
		out.push("x${s}y")
		out.push("\"$s\"")
		out.push("Σ$s")
	}
	out
}

@test("strfmt functions never panic on invalid UTF-8 or out-of-range arguments")
bind test_strfmt_hostile_input_never_panics = fn(): {
	let nums = [-9223372036854775807 - 1, -5, -1, 0, 1, 2, 3, 7, 100]
	for(s in _hostile_strings()): {
		for(n in nums): {
			let _ = s.pad_left(n) + s.pad_right_fill(n, "é") + s.center_fill(n, "") + s.pad_left_fill(
				n,
				s.copy(),
			)
			let _2 = s.truncate(n) + s.truncate_with(n, "…") + s.truncate_with(n, "") + s.indent(n)
		}
		let _3 = s.to_title() + s.to_snake_case() + s.to_kebab_case() + s.to_camel_case() + s.quote()
		let _4? = s.unquote()
		let _5 = s.count_occurrences("") + s.count_occurrences("a") + s.count_occurrences(s.copy())
	}
	for(n in [-9223372036854775807 - 1, -1234567, -1, 0, 999, 1024, 9223372036854775807]): {
		let _ = n.format_commas() + n.format_bytes() + pad_int_zeros(n, 5) + pad_int_spaces(n, -3) + n.pad_zeros(
			30
		)
	}
	for(f in [0.0, -0.0, 1.0 / 0.0, -1.0 / 0.0, 0.0 / 0.0, 1e308, -1e-308, 123456.789]):
		for(p in [-5, -1, 0, 3, 40]): {
			let _ = f.format_float(p) + f.format_commas(p) + f.format_percent(p) + f.format_currency(
				"€",
				p,
			)
		}
	assert(
		"\"\\uD800\"".unquote() == none and "\"\\uDC00\"".unquote() == none,
		"lone surrogates are none",
	)
	assert(
		"\"\\u12\"".unquote() == none and "\"a\"b\"".unquote() == none,
		"short escape or inner quote is none",
	)
	assert("\"\\uD83D\\uDE00\"".unquote() == "😀", "surrogate pair decodes")
	assert("日本語".truncate_with(4, "") == "日", "truncation lands on a character boundary")
	let min = -9223372036854775807 - 1
	assert(
		"ab".pad_left(min) == "ab" and "ab".pad_right(min) == "ab" and "ab".center(min) == "ab",
		"int-minimum width does not wrap",
	)
	assert(
		pad_int_zeros(7, min) == "7" and pad_int_spaces(7, min) == "7",
		"int-minimum numeric width does not wrap",
	)
	for(n in [min, -1, 0, 5]): assert(pad_int_zeros(-42, n).len() < 10, "small padding only")
}
