package format_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lowlight/internal/diag"
	"lowlight/internal/driver"
	"lowlight/internal/format"
	"lowlight/internal/parser"
	"lowlight/internal/sema"
)

func mustFormat(t *testing.T, src string, opts format.Options) string {
	t.Helper()
	out, err := format.Format("test.ll", src, opts)
	if err != nil {
		t.Fatalf("format error: %v", err)
	}
	// Assert idempotency!
	out2, err := format.Format("test.ll", out, opts)
	if err != nil {
		t.Fatalf("second format error: %v\nsource was:\n%s", err, out)
	}
	if out != out2 {
		t.Fatalf("formatter not idempotent!\n--- pass 1 ---\n%s--- pass 2 ---\n%s", out, out2)
	}
	return out
}

func TestSingleExpressionUnwrappingAndNextLineMultiline(t *testing.T) {
	src := `bind add = fn(a: int, b: int) int: {
    a + b
}

bind classify = fn(x: int) string: {
    match (x):
        when 0: {
            "zero"
        }
        default: {
            "nonzero"
        }
}

bind clamp = fn(x: int) int: {
    if (x < 0): {
        0
    } else if (x > 10): {
        10
    } else: {
        x
    }
}

bind ptr_read = fn(p: raw.Ptr[int]) int: {
    unsafe {
        *p
    }
}

bind sum_loop = fn(n: int) int: {
    let total = 0
    for (i in 0 .. n): {
        total += i
    }
    total
}

bind keep_void_semi = fn(x: int): {
    add(x, 1);
}

bind keep_labeled = fn() int: {
    outer: {
        outer <- 5
    }
}
`
	want := `bind add = fn(a: int, b: int) int: a + b

bind classify = fn(x: int) string:
	match(x):
		when 0: "zero"
		default: "nonzero"

bind clamp = fn(x: int) int:
	if(x < 0): 0
	else if(x > 10): 10
	else: x

bind ptr_read = fn(p: raw.Ptr[int]) int: unsafe *p

bind sum_loop = fn(n: int) int: {
	let total = 0
	for(i in 0..n): total += i
	total
}

bind keep_void_semi = fn(x: int): {
	add(x, 1);
}

bind keep_labeled = fn() int: outer: {
	outer <- 5
}
`
	got := mustFormat(t, src, format.DefaultOptions())
	if got != want {
		t.Fatalf("mismatch!\n--- got ---\n%s--- want ---\n%s", got, want)
	}
}

func TestControlFlowAndOperatorFormatting(t *testing.T) {
	src := `bind check = fn(a: int, b: int, c: int) bool: {
    let x = (a + b) * c
    let y = a - (b - c)
    let ok = (a < b) and (b < c) or (c == 0)
    while (x > 0): {
        x -= 1
    }
    if (ok): {
        func <- true
    } else: {
        x == y
    }
}
`
	got := mustFormat(t, src, format.DefaultOptions())
	if !strings.Contains(got, "while(x > 0): x -= 1") {
		t.Fatalf("expected unwrapped while without space before (, got:\n%s", got)
	}
	if !strings.Contains(got, "if(ok): func <- true") {
		t.Fatalf("expected unwrapped if unwind without space before (, got:\n%s", got)
	}
	if !strings.Contains(got, "let x = (a + b) * c") || !strings.Contains(got, "let y = a - (b - c)") {
		t.Fatalf("expected preserved necessary parentheses, got:\n%s", got)
	}
	if !strings.Contains(got, "((a < b) and (b < c))") && !strings.Contains(got, "(a < b and b < c)") && !strings.Contains(got, "(a < b) and (b < c)") {
		t.Logf("formatted bool expr:\n%s", got)
	}
}

func TestImportSortingAndHeaderPinning(t *testing.T) {
	src := `// Module doc summary.
// Multi-line module doc.

import "./zeta.ll"
import "std/strings.ll"
import "./alpha.ll" as a
import "std/fs.ll"

bind x = 1
`
	want := `// Module doc summary.
// Multi-line module doc.

import "std/fs.ll"
import "std/strings.ll"

import "./alpha.ll" as a
import "./zeta.ll"

bind x = 1
`
	got := mustFormat(t, src, format.DefaultOptions())
	if got != want {
		t.Fatalf("import sort mismatch!\n--- got ---\n%s--- want ---\n%s", got, want)
	}
}

func TestConfigurableIndentAndLineWidthAndConfigFile(t *testing.T) {
	src := `bind f = fn(alpha: int, beta: int, gamma: int, delta: int) int: {
    let xs = [alpha, beta, gamma, delta]
    xs[0] + alpha + beta
}
`
	optsSpaces := format.Options{IndentStyle: "spaces", TabWidth: 2, LineWidth: 40}
	got := mustFormat(t, src, optsSpaces)
	if strings.Contains(got, "\t") {
		t.Fatalf("expected spaces indent, got tabs:\n%s", got)
	}
	if !strings.Contains(got, "  let xs = ") {
		t.Fatalf("expected 2-space indent, got:\n%s", got)
	}
	// Narrow width should wrap parameter list with trailing comma.
	if !strings.Contains(got, "alpha: int,\n") {
		t.Fatalf("expected narrow line width parameter wrapping, got:\n%s", got)
	}

	// Verify `.lowlightfmt` loading
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, ".lowlightfmt")
	if err := os.WriteFile(cfgPath, []byte("indent = spaces\ntab_width = 4\nline_width = 0\n"), 0644); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(tmp, "pkg")
	if err := os.MkdirAll(sub, 0755); err != nil {
		t.Fatal(err)
	}
	loaded := format.LoadConfig(sub)
	if loaded.IndentStyle != "spaces" || loaded.TabWidth != 4 || loaded.LineWidth != 0 {
		t.Fatalf("unexpected loaded config: %+v", loaded)
	}
}

func TestRawLiteralsAndCommentPreservation(t *testing.T) {
	src := `// File header.

bind hex = 0xFF_00
bind bin = 0b1010
bind greet = fn(name: string) string: "hi, $name ${name.len()}!"
bind raw = ` + "`" + `hello\n$world` + "`" + `

/*
 * Block doc comment.
 */
define Point struct [
    // X axis.
    x: int,
    y: int, // Y axis.
]

bind keep_comment_block = fn(x: int) int: {
    // Keep braces around internal comment.
    x + 1
}
`
	got := mustFormat(t, src, format.DefaultOptions())
	for _, sub := range []string{
		"0xFF_00",
		"0b1010",
		`"hi, $name ${name.len()}!"`,
		"`hello\\n$world`",
		"// X axis.",
		"y: int, // Y axis.",
		"// Keep braces around internal comment.",
	} {
		if !strings.Contains(got, sub) {
			t.Fatalf("expected %q in formatted output:\n%s", sub, got)
		}
	}
}

func TestFormatStandardLibraryFilesParseAndSemaAndIdempotent(t *testing.T) {
	root := filepath.Join("..", "..")
	stdDir := filepath.Join(root, "std")
	var files []string
	if err := filepath.Walk(stdDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() && strings.HasSuffix(path, ".ll") && filepath.Base(path) != "json.ll" {
			files = append(files, path)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatalf("no std .ll files found")
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		out1, err := format.Format(f, string(raw), format.DefaultOptions())
		if err != nil {
			t.Fatalf("Format(%s) failed: %v", f, err)
		}
		out2, err := format.Format(f, out1, format.DefaultOptions())
		if err != nil {
			t.Fatalf("Format pass 2(%s) failed: %v\n%s", f, err, out1)
		}
		if out1 != out2 {
			t.Fatalf("Format(%s) not idempotent!\n--- out1 ---\n%s\n--- out2 ---\n%s", f, out1, out2)
		}
		rep := diag.NewReporter()
		_ = parser.ParseFile(f, out1, rep)
		if rep.HasErrors() {
			t.Fatalf("formatted %s failed to re-parse:\n%s\nformatted:\n%s", f, rep.Format(), out1)
		}
		repSema := diag.NewReporter()
		_ = sema.CheckForIDE(f, map[string]string{f: out1}, root, repSema)
		if repSema.HasErrors() {
			t.Fatalf("formatted %s failed sema:\n%s\nformatted:\n%s", f, repSema.Format(), out1)
		}
	}
}

func TestFormatCompileAndRunEquivalence(t *testing.T) {
	src := `
define Point struct [ x: int, y: int ]

bind Point.sum = fn(self) int: { self.x + self.y }

bind main = fn() int: {
    let p = Point[ x: (1 + 2) * 3, y: 10 - (4 - 1) ]
    let acc = 0
    for (i in 0 .. 4): { acc += i }
    let label = match (acc):
        when 6: { "six" }
        default: { "other" }
    let r = if (p.sum() > 10): { p.sum() } else: { 0 }
    println("${label}:${r}")
    0
}
`
	tmp := t.TempDir()
	entry := filepath.Join(tmp, "main.ll")
	if err := os.WriteFile(entry, []byte(src), 0644); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join("..", "..")

	var origOut, origErr bytes.Buffer
	code1, err1 := driver.Run(driver.Options{
		EntryPath:   entry,
		SrcOverride: src,
		ProjectRoot: root,
	}, nil, &origOut, &origErr)
	if err1 != nil || code1 != 0 {
		t.Fatalf("original run failed (%d, %v): %s", code1, err1, origErr.String())
	}

	formatted, err := format.Format(entry, src, format.DefaultOptions())
	if err != nil {
		t.Fatalf("Format failed: %v", err)
	}

	var fmtOut, fmtErr bytes.Buffer
	code2, err2 := driver.Run(driver.Options{
		EntryPath:   entry,
		SrcOverride: formatted,
		ProjectRoot: root,
	}, nil, &fmtOut, &fmtErr)
	if err2 != nil || code2 != 0 {
		t.Fatalf("formatted run failed (%d, %v): %s\nformatted:\n%s", code2, err2, fmtErr.String(), formatted)
	}

	if origOut.String() != fmtOut.String() {
		t.Fatalf("execution output mismatch:\norig: %q\nfmt:  %q", origOut.String(), fmtOut.String())
	}
	if origOut.String() != "six:16\n" {
		t.Fatalf("unexpected program output: %q", origOut.String())
	}
}

func TestCoalesceAssociativityFormatting(t *testing.T) {
	src := `bind check = fn(a?: ?int, b?: ?int) int: {
    let r1 = a? ?? b? ?? 0
    let r2 = a? ?? (b? ?? 0)
    let l1 = (a? ?? b?) ?? 0
    let u1 = a? ?? b? ?? func <- -1
    let u2 = (a? ?? b?) ?? func <- -2
    let e1 = id(a? ?? b? ?? 0)
    r1 + r2 + l1 + u1 + u2 + e1
}
`
	want := `bind check = fn(a?: ?int, b?: ?int) int: {
	let r1 = a? ?? b? ?? 0
	let r2 = a? ?? b? ?? 0
	let l1 = (a? ?? b?) ?? 0
	let u1 = a? ?? b? ?? func <- -1
	let u2 = (a? ?? b?) ?? func <- -2
	let e1 = id(a? ?? b? ?? 0)
	r1 + r2 + l1 + u1 + u2 + e1
}
`
	got := mustFormat(t, src, format.DefaultOptions())
	if got != want {
		t.Fatalf("coalesce formatting mismatch!\n--- got ---\n%s--- want ---\n%s", got, want)
	}
}

func TestNonAssociativeComparisonParensPreserved(t *testing.T) {
	src := `bind check = fn(a: int, b: int, c: int, f: bool) bool: {
    let e1 = (a == b) == f
    let e2 = f == (a != b)
    let r1 = (a < b) <= c
    let r2 = a < (b <= c)
    let m1 = a < b == f
    e1 and e2 and r1 and r2 and m1
}
`
	want := `bind check = fn(a: int, b: int, c: int, f: bool) bool: {
	let e1 = (a == b) == f
	let e2 = f == (a != b)
	let r1 = (a < b) <= c
	let r2 = a < (b <= c)
	let m1 = a < b == f
	e1 and e2 and r1 and r2 and m1
}
`
	got := mustFormat(t, src, format.DefaultOptions())
	if got != want {
		t.Fatalf("comparison parens mismatch!\n--- got ---\n%s--- want ---\n%s", got, want)
	}
}

func TestSingleItemMultilineOmitsTrailingComma(t *testing.T) {
	src := `define Box struct [
    value: int,
]

bind main = fn(): {
    let str = ` + "`\"abc\"`" + `
    println(
        "jsoned: ${match(str.len()):
            when 1: "one"
            default: "other"}",
    )
    println(
        "first",
        "second",
    )
    let single_vec = [
        Box[
            value: 1,
        ],
    ]
}
`
	want := `define Box struct [
	value: int
]

bind main = fn(): {
	let str = ` + "`\"abc\"`" + `
	println(
		"jsoned: ${match(str.len()):
			when 1: "one"
			default: "other"}"
	)
	println(
		"first",
		"second",
	)
	let single_vec = [
		Box[
			value: 1
		]
	]
}
`
	got := mustFormat(t, src, format.DefaultOptions())
	if got != want {
		t.Fatalf("single-item multiline formatting mismatch!\n--- got ---\n%s--- want ---\n%s", got, want)
	}
}

// A single-line `if` body that overflows LineWidth on the header line but fits on its own
// line moves to the next line, indented, instead of wrapping its call arguments.
func TestOverflowingIfBodyMovesToNextLine(t *testing.T) {
	src := `bind check = fn(idx: int, len: int): {
	if(idx < 0 or idx > len): panic("List.insert: index $idx out of bounds for length ${len} and some more text")
	let ok = true
}
`
	want := `bind check = fn(idx: int, len: int): {
	if(idx < 0 or idx > len):
		panic("List.insert: index $idx out of bounds for length $len and some more text")
	let ok = true
}
`
	if got := mustFormat(t, src, format.DefaultOptions()); got != want {
		t.Fatalf("unexpected output:\n%s\nwant:\n%s", got, want)
	}
}

// A body that an earlier formatter version wrapped on the header line is unwrapped onto its
// own line once its flat form fits there; source line breaks in its arguments do not pin it.
func TestWrappedIfBodyUnwrapsToNextLine(t *testing.T) {
	src := `bind parse = fn(str: string, idx: int) Result[int]: {
	let start = idx
	match(idx):
		when 0: {
			if(idx + 3 >= str.len()): func <- Result.fail_msg(
				"Json ended while parsing boolean true value"
			)
			value(1)
		}
		default: value(2)
}
`
	want := `bind parse = fn(str: string, idx: int) Result[int]: {
	let start = idx
	match(idx):
		when 0: {
			if(idx + 3 >= str.len()):
				func <- Result.fail_msg("Json ended while parsing boolean true value")
			value(1)
		}
		default: value(2)
}
`
	if got := mustFormat(t, src, format.DefaultOptions()); got != want {
		t.Fatalf("unexpected output:\n%s\nwant:\n%s", got, want)
	}
}

// A single-line body too long even for its own line stays on the header line and wraps its
// call arguments; the second pass must not then move the (now multiline) call to its own line.
func TestOverlongIfBodyWrapsInlineIdempotently(t *testing.T) {
	src := `bind check = fn(idx: int, len: int): {
	if(idx < 0 or idx > len): panic("List.insert: index $idx out of bounds for length ${len} and quite a lot of extra explanatory text")
	let ok = true
}
`
	want := `bind check = fn(idx: int, len: int): {
	if(idx < 0 or idx > len): panic(
		"List.insert: index $idx out of bounds for length $len and quite a lot of extra explanatory text"
	)
	let ok = true
}
`
	if got := mustFormat(t, src, format.DefaultOptions()); got != want {
		t.Fatalf("unexpected output:\n%s\nwant:\n%s", got, want)
	}
}

// Types defined inside a function body are indented once, like any other statement.
func TestLocalTypeDeclIndent(t *testing.T) {
	src := `bind main = fn(): {
	let before = 1
	define Point struct [
		x: int,
		y: int,
	]
	define Color enum [
		Red,
		Green,
	]
	define Meters float
	let p = Point[x: 1, y: 2]
	println("$p")
}
`
	if got := mustFormat(t, src, format.DefaultOptions()); got != src {
		t.Fatalf("unexpected output:\n%s\nwant:\n%s", got, src)
	}
}

// A call whose single list-literal argument overflows LineWidth must pick the compact
// `f([ ... ])` layout on the first pass, the same layout the second pass chooses. The trial
// render of the argument used to start at column 0, so deep nesting flipped the decision.
func TestOverflowingSingleCompositeArgIsIdempotent(t *testing.T) {
	src := `bind main = fn(): {
	let m = #[
		"key": [
			Json.Object(#[
				"b": Json.Array([Json.Number(Number.Int(1)), Json.Number(Number.Float(2.5)), Json.Bool(true), Json.Null]),
				"c": 1,
			]),
		],
	]
}
`
	want := `bind main = fn(): {
	let m = #[
		"key": [
			Json.Object(#[
				"b": Json.Array([
					Json.Number(Number.Int(1)),
					Json.Number(Number.Float(2.5)),
					Json.Bool(true),
					Json.Null,
				]),
				"c": 1,
			])
		]
	]
}
`
	if got := mustFormat(t, src, format.DefaultOptions()); got != want {
		t.Fatalf("unexpected output:\n%s\nwant:\n%s", got, want)
	}
}

// Result declarations, `!` names, and result chains (including `default panic` on one line and
// as a terminal arm) print back unchanged.
func TestResultDeclarationsAndChainsRoundTrip(t *testing.T) {
	src := `define Lookup result [
	value: string,
	Missing: string,
	Forbidden,
]

bind describe = fn(k: string) string: {
	let r! = find(k)
	let s = r!:
		when Missing(why): "missing:" + why // why it failed
		when Forbidden: func <- "denied"
		default panic
	let t = find(k): default panic
	let u = find(k):
		default Missing(own why): why
	if(r! as v): println(v) else: println("no")
	s + t + u + (find(k) ?? "fallback")
}
`
	if got := mustFormat(t, src, format.DefaultOptions()); got != src {
		t.Fatalf("unexpected output:\n%s\nwant:\n%s", got, src)
	}
}

func TestComptimeAndConstRoundTrip(t *testing.T) {
	src := `comptime if(LINUX): {
	const SEP = '/'

	extern "unistd.h"
} else comptime if(MACOS): {
	const SEP = '/'
} else: {
	const SEP = '\\'
}

comptime if(DEBUG): const LOG_LEVEL = 3
else: const LOG_LEVEL = 1

const LIMIT = 4

define Matrix[T, R: const int, C: const int] struct [
	data: [R: [C: T]]
]

const Matrix[T, R, C].zeros = fn() Matrix[T, R, C]: Matrix[T, R, C][
	data: comptime make_zero()
]

const double_arr[N: const int] = fn(arr: [N: int]) [N: int]: {
	const LOCAL = 2
	comptime for(i in 0..N) [N: int]: arr[i] * LOCAL
}

const demo = fn(v: [int]) int: {
	let sliced = v[0..2].len()
	let z = zeros[8]()
	let x = comptime (1 + 2)
	let y = comptime {
		const A = 10
		A + x
	}
	let picked = comptime if(LIMIT > 2): 100
	else comptime if(LIMIT == 2): 50
	else: 0
	outer: comptime for(i in 0..3): if(i == 1): next outer <-
	let matched = comptime match(LIMIT):
		when 4: 40
		default: 0
	let m: Matrix[int, 2 + 2, 4] = Matrix[int, 2 + 2, 4][data: z]
	sliced + picked + matched + y + m.data.len()
}

extern "opendir\$INODE64" as os_opendir: fn(path: raw.Ptr[u8]) raw.Ptr[u8]

bind mixed_if = fn(flag: bool) int: {
	let a = if(flag): {
		comptime if(LIMIT > 2): 1 else: 2
	} else: {
		comptime if(LIMIT > 2): 3 else: 4
	}
	let b = comptime if(LIMIT > 2): {
		if(flag): 5 else: 6
	} else: 7
	a + b
}
`
	out1 := mustFormat(t, src, format.DefaultOptions())
	out2 := mustFormat(t, out1, format.DefaultOptions())
	if out1 != out2 {
		t.Fatalf("comptime round-trip not idempotent!\n--- out1 ---\n%s--- out2 ---\n%s", out1, out2)
	}
}

func TestFormatDottedAndFieldVariantAttributes(t *testing.T) {
	src := `@derivable(eq: derive.eq, cmp: mod.cmp)
define EqIface interface [
	eq: fn(self, other: Self) bool,
]

@table("users")
define User struct [
	// Primary key
	@json("user_id")
	id: int,
	@skip
	secret?: ?string,
]

define Kind enum [
	// First variant
	@tag("A")
	Alpha,
	@renamed("B")
	Beta: int,
]
`
	out := mustFormat(t, src, format.DefaultOptions())
	for _, want := range []string{
		"@derivable(eq: derive.eq, cmp: mod.cmp)",
		"// Primary key",
		"@json(\"user_id\")",
		"@skip",
		"// First variant",
		"@tag(\"A\")",
		"@renamed(\"B\")",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("formatted output missing %q:\n%s", want, out)
		}
	}
}

func TestFormatPhase7ZeroArgMatchAndTopComptimeComments(t *testing.T) {
	src := `const choose = fn(flag: bool) int: match() int:
	when flag: 1
	default: 0

comptime if(true): {
	// kept inside empty block
} else: {
	const B = 2
	// kept trailing comment
}
`
	out, err := format.Format("p7.ll", src, format.DefaultOptions())
	if err != nil {
		t.Fatalf("Format failed: %v", err)
	}
	for _, want := range []string{
		"match() int:",
		"// kept inside empty block",
		"// kept trailing comment",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected %q in formatted output:\n%s", want, out)
		}
	}
	out2, err := format.Format("p7.ll", out, format.DefaultOptions())
	if err != nil {
		t.Fatalf("re-parse/re-format failed: %v\nformatted was:\n%s", err, out)
	}
	if out2 != out {
		t.Fatalf("format not idempotent:\nfirst:\n%s\nsecond:\n%s", out, out2)
	}
}

func TestPhase8FormatReceiverConstParamAttrAndLoopElseComment(t *testing.T) {
	// M12: const receiver type param preserved + numeric @comptime_limit with underscores not quoted.
	// L5: comment before braced loop body keeps else: on a new line.
	src := `define Buf[T, N: const int] struct [
	data: [N: T],
]

const Buf[T, N: const int].size = fn(self) int: N

@comptime_limit(steps: 1_000_000)
const big_loop = fn() int: {
	let acc = 0
	for(i in 0..3):
		// leading comment before loop body
		{
			acc += i
		}
	else: acc
	acc
}
`
	out := mustFormat(t, src, format.DefaultOptions())
	if !strings.Contains(out, "const Buf[T, N: const int].size") {
		t.Fatalf("M12: expected receiver const type param preserved:\n%s", out)
	}
	if !strings.Contains(out, "@comptime_limit(steps: 1_000_000)") {
		t.Fatalf("M12: expected unquoted 1_000_000 in @comptime_limit:\n%s", out)
	}
	if strings.Contains(out, "} else: acc") {
		t.Fatalf("L5: expected else: on a new line after commented braced loop body:\n%s", out)
	}
}

func TestInterpBangIdent(t *testing.T) {
	src := `bind greet = fn(cfg!: Result[int]) string: {
	"got ${cfg!}"
}
`
	out := mustFormat(t, src, format.DefaultOptions())
	if !strings.Contains(out, `"got ${cfg!}"`) {
		t.Fatalf("expected ${cfg!} braces preserved, got:\n%s", out)
	}
}

func TestResultChainScrutineeParens(t *testing.T) {
	src := `bind f = fn(a?: ?Result[int], fallback!: Result[int]) int: {
	(a? ?? fallback!): default panic
}
`
	out := mustFormat(t, src, format.DefaultOptions())
	if !strings.Contains(out, "(a? ?? fallback!): default panic") {
		t.Fatalf("expected parens preserved on result chain scrutinee, got:\n%s", out)
	}
}

func TestFormatLineWidthZero(t *testing.T) {
	tmpZero := t.TempDir()
	tomlZero := "[package]\nname = \"app\"\nversion = \"0.1.0\"\n\n[format]\nline_width = 0\n"
	if err := os.WriteFile(filepath.Join(tmpZero, "lowlight.toml"), []byte(tomlZero), 0o644); err != nil {
		t.Fatal(err)
	}
	optsZero, found := format.LoadConfigFound(tmpZero)
	if !found || optsZero.LineWidth != 0 {
		t.Fatalf("expected explicit [format].line_width = 0 to produce LineWidth=0, got found=%v LineWidth=%d", found, optsZero.LineWidth)
	}

	tmpOmit := t.TempDir()
	tomlOmit := "[package]\nname = \"app\"\nversion = \"0.1.0\"\n\n[format]\nindent_style = \"spaces\"\n"
	if err := os.WriteFile(filepath.Join(tmpOmit, "lowlight.toml"), []byte(tomlOmit), 0o644); err != nil {
		t.Fatal(err)
	}
	optsOmit, found := format.LoadConfigFound(tmpOmit)
	if !found || optsOmit.LineWidth != 100 {
		t.Fatalf("expected omitted [format].line_width to keep default 100, got found=%v LineWidth=%d", found, optsOmit.LineWidth)
	}
}

func TestImportAttributes(t *testing.T) {
	src := `import "std/os"
@test_only
import "std/test"

bind main = fn(): {
	println("ok")
}
`
	out := mustFormat(t, src, format.DefaultOptions())
	if !strings.Contains(out, "@test_only\nimport \"std/test\"") {
		t.Fatalf("expected @test_only attribute preserved on import, got:\n%s", out)
	}
	out2 := mustFormat(t, out, format.DefaultOptions())
	if out != out2 {
		t.Fatalf("expected idempotent formatting with import attributes:\nfirst:\n%s\nsecond:\n%s", out, out2)
	}
}

func TestWrappedGenericMethodChain(t *testing.T) {
	src := `bind main = fn(): {
	let x = Pool[Node].new_with_capacity(128).build()
}
`
	opts := format.Options{IndentStyle: "tabs", TabWidth: 4, LineWidth: 35}
	out := mustFormat(t, src, opts)
	if strings.Contains(out, "Pool\n\t") || strings.Contains(out, "\n\t[Node]") {
		t.Fatalf("generic type args wrapped onto new line, causing ASI:\n%s", out)
	}
	if !strings.Contains(out, "Pool[Node]\n") {
		t.Fatalf("expected Pool[Node] kept together before .new_with_capacity:\n%s", out)
	}
	out2 := mustFormat(t, out, opts)
	if out != out2 {
		t.Fatalf("expected idempotent wrapped generic chain:\nfirst:\n%s\nsecond:\n%s", out, out2)
	}
}

func TestFormatScoped(t *testing.T) {
	src := `define Pool struct [
	n: int,
]

bind Pool.take = fn(self) scoped int: self.n

bind Pool.keep = fn(self, other: Pool, f: scoped( self,other )  own cl()): f()

bind take_from = fn(p: Pool, q: Pool) scoped( p,q ) int: p.take()

bind as_value = fn(f: fn(p: Pool) scoped(p) int) int: 0
`
	out := mustFormat(t, src, format.Options{})
	for _, want := range []string{"fn(self) scoped int", "f: scoped(self, other) own cl())", "fn(p: Pool, q: Pool) scoped(p, q) int", "fn(f: fn(p: Pool) scoped(p) int) int"} {
		if !strings.Contains(out, want) {
			t.Fatalf("formatted output lost %q:\n%s", want, out)
		}
	}
}

func TestScopedTypeMarkerRoundTrips(t *testing.T) {
	src := `define View scoped struct [
	first: int
]

define Pair[T] scoped struct [
	a: T
]

define Wrap scoped enum [
	held: View,
	empty,
]

define Pick[T] scoped result [
	value: T,
	missing,
]
`
	got := mustFormat(t, src, format.DefaultOptions())
	if got != src {
		t.Fatalf("scoped marker mismatch!\n--- got ---\n%s--- want ---\n%s", got, src)
	}
}

func TestCaptureMarksRoundTrip(t *testing.T) {
	src := `bind run = fn(f: scoped cl()): f()

bind main = fn(): {
	let total = 0
	let items = [1]
	let msg = "x"
	run(cl(): {
		&total += 1
		&total = 2
		(&items).push(3)
		(&items).clear()
		println((own msg).len())
	})
}
`
	got := mustFormat(t, src, format.DefaultOptions())
	if got != src {
		t.Fatalf("capture marks mismatch!\n--- got ---\n%s--- want ---\n%s", got, src)
	}
}

func TestFormatTopComptimeAssert(t *testing.T) {
	src := "comptime   assert( N==4 )\ncomptime assert(N > 3,\"big\")\nconst N = 4\n"
	want := "comptime assert(N == 4)\ncomptime assert(N > 3, \"big\")\n\nconst N = 4\n"
	for _, in := range []string{src, want} {
		got, err := format.Format("test.ll", in, format.DefaultOptions())
		if err != nil || got != want {
			t.Fatalf("got %q, %v", got, err)
		}
	}
}

func TestEnumShorthandRoundTrip(t *testing.T) {
	src := `bind main = fn(): {
	let c: Color = _.green
	paint(_.red)
	draw(_.circle(2 + 1))
	if(c == _.blue): func <- _.empty
	if(c == _.red): func <- !.err(Error.new("red"))
	!.value
}
`
	if got := mustFormat(t, src, format.DefaultOptions()); got != src {
		t.Fatalf("got:\n%s\nwant:\n%s", got, src)
	}
}

// A backslash in a backtick string is literal, so formatting must not add or decode any.
func TestFormatBacktickBackslashes(t *testing.T) {
	src := "bind f = fn(n: int) string: `\\\"\\n\\\\\t\\`\\$ $n\\\\d\\` ${n + 1}\\x41`\n"
	if out := mustFormat(t, src, format.DefaultOptions()); out != src {
		t.Fatalf("got %q", out)
	}
}

func TestResultSourcesRoundTrip(t *testing.T) {
	src := `define Pick interface [
	pick: fn(self, other: string) scoped(self, other) string
]

bind longest = fn(a: string, b: string) scoped(a, b) string:
	if(a.len() >= b.len()): a else: b

bind or_else = fn(a?: ?string, b: string) scoped(a?, b) string: a? ?? b

bind via = fn(f: fn(a: string, b: string) scoped(a, b) string) (cl() + Sendable): cl(): println("x")
`
	in := strings.NewReplacer("scoped(a, b)", "scoped ( a,b )", "scoped(self, other)", "scoped(self,\n\t\tother,\n\t)").Replace(src)
	for _, s := range []string{in, src} {
		got := mustFormat(t, s, format.DefaultOptions())
		if got != src {
			t.Fatalf("got:\n%s\nwant:\n%s", got, src)
		}
	}
}
