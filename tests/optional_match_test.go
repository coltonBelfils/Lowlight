package tests

import "testing"

// LOW-39: patterns on a `?T` subject (SPECIFICATION.md §6.5). A `T` value pattern matches
// when the optional holds an equal value (before: never matched on LLVM, C11 compile error
// from a double `T -> ?T` wrap); a `?T` pattern still compares whole optionals; `in`
// patterns accept containers of `T`.
func TestOptionalSubjectPatterns(t *testing.T) {
	t.Parallel()
	cases := []struct{ name, src, want string }{
		{"literals", `
bind classify = fn(o?: ?int) string:
    match(o?):
        when none: "none"
        when 3: "three"
        when 4, 5: "four-or-five"
        default: "other"

bind sclass = fn(o?: ?string) string:
    match(o?):
        when none: "none"
        when "hi": "greeting"
        default: "other"

bind main = fn(): {
    println("${classify(none)} ${classify(3)} ${classify(5)} ${classify(9)}")
    println("${sclass(none)} ${sclass("hi")} ${sclass("yo")}")
}
`, "none three four-or-five other\nnone greeting other\n"},
		{"boxed_dynamic_optional_pattern", `
@derive(Equatable)
define Point struct [
    x: int,
    y: int,
]

const ORIGIN = Point[x: 0, y: 0]

bind pclass = fn(p?: ?Point) string:
    match(p?):
        when none: "none"
        when ORIGIN: "origin"
        default: "elsewhere"

bind dyn = fn(o?: ?string, n: int) string:
    match(o?):
        when "k${n}": "dynamic"
        default: "nope"

bind same = fn(o?: ?int, want?: ?int) string:
    match(o?):
        when want?: "same"
        default: "diff"

bind main = fn(): {
    println("${pclass(none)} ${pclass(Point[x: 0, y: 0])} ${pclass(Point[x: 1, y: 0])}")
    println("${dyn("k7", 7)} ${dyn("k7", 8)} ${dyn(none, 7)}")
    println("${same(none, none)} ${same(3, 3)} ${same(3, none)} ${same(none, 3)}")
}
`, "none origin elsewhere\ndynamic nope nope\nsame same diff diff\n"},
		{"in_patterns", `
bind inclass = fn(o?: ?int) string:
    match(o?):
        when none: "none"
        when in 1..=3: "small"
        when in [10, 20]: "listed"
        when in #[7]: "set"
        default: "other"

bind sin = fn(o?: ?string) string:
    match(o?):
        when in ["a", "b"]: "ab"
        when in "hello world": "substr"
        default: "other"

bind main = fn(): {
    println("${inclass(none)} ${inclass(2)} ${inclass(20)} ${inclass(7)} ${inclass(99)}")
    println("${sin(none)} ${sin("b")} ${sin("lo w")} ${sin("zz")}")
}
`, "none small listed set other\nother ab substr other\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if out := runInlineStrict(t, "opt_match_"+tc.name, tc.src, false); out != tc.want {
				t.Fatalf("got %q, want %q", out, tc.want)
			}
		})
	}
}
