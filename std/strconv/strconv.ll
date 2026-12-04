// std/strconv — Parsing and formatting conversions between strings and primitive scalar types.
//
// Provides optional-safe parsing (`to_int`, `to_float`, `to_bool`, [`parse_bool`]) and
// configurable radix formatting (`to_hex`, `to_bin`, `to_oct`, `to_radix`) in pure Lowlight.

// -----------------------------------------------------------------------------
// Parsing Functions (String -> Value)
// -----------------------------------------------------------------------------

// Parses a base-10 integer string into `?int`, returning `none` on invalid syntax or overflow.
//
// Deprecated: the prelude's `parse_int_radix(s, 10)` does the same; `parse_int(s)` also accepts
// `0x`, `0o`, and `0b` prefixes.
@deprecated("use parse_int_radix(s, 10), or parse_int(s) to also accept 0x/0o/0b prefixes")
const parse_int_safe = fn(s: string) ?int: parse_int_radix(s, 10)

// Parses a floating-point number string into `?float`, returning `none` on invalid input.
//
// Deprecated: the prelude's `parse_float(s)` is the same function.
@deprecated("use parse_float(s)")
const parse_float_safe = fn(s: string) ?float: parse_float(s)

// Parses a case-sensitive boolean string (`"true"`/`"1"`/`"yes"`/`"on"` or `"false"`/`"0"`/`"no"`/`"off"`),
// returning `none` if unrecognized.
const parse_bool = fn(s: string) ?bool: {
	let trimmed = s.trim()
	if(trimmed == "true" or trimmed == "1" or trimmed == "yes" or trimmed == "on"): true
	else if(trimmed == "false" or trimmed == "0" or trimmed == "no" or trimmed == "off"): false
	else: none
}

// -----------------------------------------------------------------------------
// Formatting Methods on Primitive Types (int, float, bool)
// -----------------------------------------------------------------------------

const _int_to_radix_with_case = fn(v: int, radix: int, upper: bool) string: {
	if(radix < 2 or radix > 36): func <- ""
	if(v == 0): func <- "0"
	let is_neg = v < 0
	let mag: u64 = if(is_neg): u64(0) - u64(v) else: u64(v)
	let r: u64 = u64(radix)
	let chars = if(upper): "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	else: "0123456789abcdefghijklmnopqrstuvwxyz"
	let rev = ""
	for(mag > u64(0)): {
		let rem = int(mag % r)
		rev.push_byte(chars.byte_at(rem))
		mag /= r
	}
	if(is_neg): rev.push("-")
	let out = ""
	let n_rev = rev.len()
	let i = n_rev - 1
	for(i >= 0): {
		out.push(rev[i..i + 1])
		i -= 1
	}
	out
}

// Formats this [`int`] as lowercase digits in base `radix` (`2..=36`), returning `""` if invalid.
const int.to_radix = fn(self, radix: int) string: _int_to_radix_with_case(self, radix, false)

// Formats this [`int`] as uppercase digits in base `radix` (`2..=36`), returning `""` if invalid.
const int.to_radix_upper = fn(self, radix: int) string: _int_to_radix_with_case(self, radix, true)

// Formats this [`int`] in hexadecimal (uppercase when `upper` is `true`).
const int.to_hex = fn(self, upper: bool) string: _int_to_radix_with_case(self, 16, upper)

// Formats this [`int`] in base-2 binary without a `"0b"` prefix.
const int.to_bin = fn(self) string: _int_to_radix_with_case(self, 2, false)

// Formats this [`int`] in base-8 octal without a `"0o"` prefix.
const int.to_oct = fn(self) string: _int_to_radix_with_case(self, 8, false)

// Formats signed integer `v` in base 10.
const int_to_str = fn(v: int) string: "$v"

// Function form of [`int.to_radix`].
const int_to_radix = fn(v: int, radix: int) string: v.to_radix(radix)

// Function form of [`int.to_radix_upper`].
const int_to_radix_upper = fn(v: int, radix: int) string: v.to_radix_upper(radix)

// Function form of [`int.to_hex`].
const int_to_hex = fn(v: int, upper: bool) string: v.to_hex(upper)

// Function form of [`int.to_bin`].
const int_to_bin = fn(v: int) string: v.to_bin()

// Function form of [`int.to_oct`].
const int_to_oct = fn(v: int) string: v.to_oct()

// Formats float `v` with `precision` fractional digits (or compact general format if `< 0`).
const float_to_str = fn(v: float, precision: int) string:
	if(precision < 0): "$v" else: format_float_prec(v, precision)

// Formats float `v` in exponential scientific notation with `precision` fractional digits.
const float_to_exp = fn(v: float, precision: int) string: v.to_exp(precision)

// Formats boolean `v` as `"true"` or `"false"`.
const bool_to_str = fn(v: bool) string:
	if(v): "true" else: "false"

// -----------------------------------------------------------------------------
// String Extension Methods (Uniform Method Call Syntax)
// -----------------------------------------------------------------------------

// Parses this string as a base-10 signed integer, returning `none` if invalid or out of range.
const string.to_int = fn(self) ?int: parse_int_radix(self, 10)

// Parses this string as a signed integer in base `radix` (`2..=36`), or returns `none`.
const string.to_int_radix = fn(self, radix: int) ?int: parse_int_radix(self, radix)

// Parses this string as a floating-point number, returning `none` on invalid syntax.
const string.to_float = fn(self) ?float: parse_float(self)

// Parses this string as a boolean token using [`parse_bool`].
const string.to_bool = fn(self) ?bool: parse_bool(self)

// Reports whether this string parses cleanly as a floating-point number.
const string.is_numeric = fn(self) bool: {
	let f? = parse_float(self)
	if(f?): true else: false
}

// Reports whether this string parses cleanly as a base-10 integer.
const string.is_int = fn(self) bool: {
	let n? = parse_int_radix(self, 10)
	if(n?): true else: false
}

// Reports whether this string parses cleanly as a float (alias for [`string.is_numeric`]).
const string.is_float = fn(self) bool: {
	let f? = parse_float(self)
	if(f?): true else: false
}

// Reports whether this string parses cleanly as a base-16 hexadecimal integer.
const string.is_hex = fn(self) bool: {
	let h? = parse_int_radix(self, 16)
	if(h?): true else: false
}

// Reports whether this string parses cleanly as a base-2 binary integer.
const string.is_bin = fn(self) bool: {
	let b? = parse_int_radix(self, 2)
	if(b?): true else: false
}

// Reports whether this string parses cleanly as a base-8 octal integer.
const string.is_oct = fn(self) bool: {
	let o? = parse_int_radix(self, 8)
	if(o?): true else: false
}

// -----------------------------------------------------------------------------
// Inline Unit Tests
// -----------------------------------------------------------------------------

@test("strconv integer parsing (decimal and boundaries)")
bind test_strconv_parse_int = fn(): {
	let n0? = "0".to_int()
	assert(n0? == 0, "0 to_int")

	let n1? = "42".to_int()
	assert(n1? == 42, "42 to_int")

	let n2? = "-123".to_int()
	assert(n2? == -123, "-123 to_int")

	let n3? = "+77".to_int()
	assert(n3? == 77, "+77 to_int")

	let n4? = "   999 \t".to_int()
	assert(n4? == none, "surrounding whitespace is rejected")
	assert("   999 \t".trim().to_int() == 999, "trim first to accept whitespace")
	assert(" 1.5".is_float() == " 1.5".is_numeric() and not " 7".is_int(), "predicates agree with the parsers")

	let bad1? = "".to_int()
	assert(bad1? == none, "empty is none")

	let bad2? = "abc".to_int()
	assert(bad2? == none, "alpha is none")

	let bad3? = "12a34".to_int()
	assert(bad3? == none, "mixed is none")

	let max_int? = "9223372036854775807".to_int()
	assert(max_int? == 9223372036854775807, "INT64_MAX to_int")

	let min_int? = "-9223372036854775808".to_int()
	assert(min_int? == -9223372036854775807 - 1, "INT64_MIN to_int")
}

@test("strconv radix parsing (binary, octal, hex, base36)")
bind test_strconv_radix = fn(): {
	let b1? = "1011".to_int_radix(2)
	assert(b1? == 11, "bin 1011")

	let b2? = "0b1011".to_int_radix(2)
	assert(b2? == 11, "bin 0b1011")

	let o1? = "77".to_int_radix(8)
	assert(o1? == 63, "oct 77")

	let o2? = "0o77".to_int_radix(8)
	assert(o2? == 63, "oct 0o77")

	let h1? = "FF".to_int_radix(16)
	assert(h1? == 255, "hex FF")

	let h2? = "0x1A".to_int_radix(16)
	assert(h2? == 26, "hex 0x1A")

	let h3? = "-0xff".to_int_radix(16)
	assert(h3? == -255, "hex -0xff")

	let z? = "z".to_int_radix(36)
	assert(z? == 35, "base36 z")

	let inv1? = "10".to_int_radix(1)
	assert(inv1? == none, "radix 1 is none")

	let inv2? = "10".to_int_radix(37)
	assert(inv2? == none, "radix 37 is none")
}

@test("strconv integer formatting: to_bin, to_oct, to_hex, to_radix")
bind test_strconv_format_int = fn(): {
	assert(42.to_bin() == "101010", "42 to_bin")
	assert(63.to_oct() == "77", "63 to_oct")
	assert(255.to_hex(false) == "ff", "255 to_hex lower")
	assert(255.to_hex(true) == "FF", "255 to_hex upper")
	assert((-255).to_hex(true) == "-FF", "-255 to_hex upper")
	assert(35.to_radix(36) == "z", "35 to_radix 36")
	assert(0.to_bin() == "0", "0 to_bin")
	assert(0.to_hex(false) == "0", "0 to_hex")
}

@test("strconv float and boolean parsing/formatting")
bind test_strconv_float_and_bool = fn(): {
	let f? = "3.1415".to_float()
	assert(f? != none, "parse valid float")

	let bad_f? = "not_a_float".to_float()
	assert(bad_f? == none, "parse invalid float is none")

	assert(float_to_str(3.14159, 2) == "3.14", "float_to_str precision 2")

	let b_true? = "true".to_bool()
	assert(b_true? == true, "parse true")

	let b_yes? = "yes".to_bool()
	assert(b_yes? == true, "parse yes")

	let b_one? = "1".to_bool()
	assert(b_one? == true, "parse 1")

	let b_false? = "false".to_bool()
	assert(b_false? == false, "parse false")

	let b_no? = "no".to_bool()
	assert(b_no? == false, "parse no")

	let b_zero? = "0".to_bool()
	assert(b_zero? == false, "parse 0")

	let b_invalid? = "maybe".to_bool()
	assert(b_invalid? == none, "parse maybe is none")
}

@test("strconv string type check predicates")
bind test_strconv_predicates = fn(): {
	assert("12345".is_int(), "12345 is_int")
	assert(not "123.45".is_int(), "123.45 is not is_int")

	assert("123.45".is_float(), "123.45 is_float")
	assert(not "abc".is_float(), "abc is not is_float")

	assert("10101".is_bin(), "10101 is_bin")
	assert(not "10201".is_bin(), "10201 is not is_bin")

	assert("1a2f".is_hex(), "1a2f is_hex")
	assert(not "1a2g".is_hex(), "1a2g is not is_hex")

	assert("77".is_oct(), "77 is_oct")
	assert(not "88".is_oct(), "88 is not is_oct")
}

@test("strconv returns none or empty strings, never panics, on hostile input")
bind test_strconv_hostile_input_never_panics = fn(): {
	let bad = ""
	bad.push_byte(u8(255))
	for(s in [
		"",
		"-",
		"+",
		"0x",
		"-0x",
		"0b2",
		"99999999999999999999",
		"-9223372036854775809",
		"1e400",
		"nan",
		"-inf",
		"1e-400",
		".",
		"e5",
		"1e",
		"1e+",
		bad,
		"  ",
		"1_000",
	]): {
		let _? = s.to_int()
		let _2? = s.to_float()
		let _3? = s.to_bool()
		let _4 = s.is_numeric() or s.is_int()
		for(r in [-1, 0, 1, 2, 16, 36, 37, 1000]): {
			let _5? = s.to_int_radix(r)
		}
	}
	for(v in [0, -1, 9223372036854775807, -9223372036854775807 - 1]):
		for(r in [-1, 0, 1, 2, 16, 36, 37]): {
			let _ = v.to_radix(r) + v.to_radix_upper(r) + v.to_hex(true) + v.to_bin() + v.to_oct()
		}
	for(f in [0.0, 1.0 / 0.0, 0.0 / 0.0, 1e308, -1e-308]):
		for(p in [-5, -1, 0, 1, 17, 400]): {
			let _ = float_to_str(f, p) + float_to_exp(f, p)
		}
	assert(
		"99999999999999999999".to_int() == none and "-9223372036854775809".to_int() == none,
		"out of range ints are none",
	)
	assert("-9223372036854775808".to_int() == -9223372036854775807 - 1, "int minimum parses")
	assert("ff".to_int_radix(37) == none and "1".to_int_radix(1) == none, "bad radix is none")
	assert((-9223372036854775807 - 1).to_radix(16) == "-8000000000000000", "int minimum formats")
	assert(5.to_radix(37).is_empty() and 5.to_radix(1).is_empty(), "bad radix formats as empty")
}
