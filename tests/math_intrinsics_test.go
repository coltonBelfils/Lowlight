package tests

import (
	"fmt"
	"math"
	"math/rand"
	"strings"
	"testing"
)

// LOW-168: std/math rounding and sqrt compile to instructions at run time, and the Lowlight bodies
// that run at compile time give the same bits.
func TestMathIntrinsicsParity(t *testing.T) {
	t.Parallel()
	inputs := []float64{0, math.Copysign(0, -1), 0.5, -0.5, 0.49999999999999994, -0.3, 1.5, -1.5, 2.5, -2.5,
		1, 2, 3, 4, math.Nextafter(1, 0), math.Nextafter(1, 2), math.Nextafter(4, 0), math.Nextafter(2, 0),
		5e-324, 2.2250738585072014e-308, math.MaxFloat64, 4503599627370495.5, 4503599627370497, 9007199254740993}
	rng := rand.New(rand.NewSource(1))
	for len(inputs) < 400 {
		f := math.Float64frombits(rng.Uint64() >> 1)
		if len(inputs)%2 == 0 {
			f = 1 + 3*rng.Float64()
		}
		if !math.IsNaN(f) && !math.IsInf(f, 0) {
			inputs = append(inputs, f)
		}
	}
	var lits []string
	var results strings.Builder
	for _, f := range inputs {
		lits = append(lits, strings.Replace(fmt.Sprintf("%.17e", f), "e+", "e", 1))
		for _, r := range []float64{math.Sqrt(math.Abs(f)), math.Floor(f), math.Ceil(f), math.Trunc(f), math.Round(f)} {
			fmt.Fprintf(&results, "%d\n", math.Float64bits(r))
		}
	}
	want := results.String() + results.String() + "true\n3\n"
	src := `
import "std/math"
const INPUTS: [float] = [` + strings.Join(lits, ", ") + `import "std/raw"

]
const results = fn(inputs: [float]) [float]: {
	let out: [float] = []
	for(x in inputs):
		for(r in [math.sqrt(math.abs_float(x)), math.floor(x), math.ceil(x), math.trunc(x), math.round(x)]): out.push(r)
	out
}
@comptime_limit(steps: 20000000)
const AT_COMPTIME = results(INPUTS)
bind show = fn(xs: [float]): {
	for(x in xs): println("${unsafe *raw.addr_of(x).cast[u64]()}")
}
bind apply = fn(f: fn(float) float, x: float) float: f(x)
bind main = fn(): {
	show(AT_COMPTIME)
	show(results(INPUTS))
	println("${math.is_nan(math.sqrt(-1.0))}")
	println("${int(apply(math.sqrt, 9.0))}")
}
`
	for _, release := range []bool{false, true} {
		if out := runInlineStrict(t, "math_intrinsics", src, release); out != want {
			got, exp := strings.Split(out, "\n"), strings.Split(want, "\n")
			for i := range min(len(got), len(exp)) {
				if n := 5 * len(inputs); got[i] != exp[i] && i < 2*n {
					t.Errorf("release=%v comptime=%v: function %d of %v: got bits %s, want %s", release, i < n, i%5, inputs[i%n/5], got[i], exp[i])
				}
			}
			t.Fatalf("release=%v: %d lines, want %d", release, len(got), len(exp))
		}
	}
	call := "import \"std/math\"\nbind root = fn(x: float) float: math.sqrt(x)\nbind main = fn(): println(\"${root(4.0)}\")\n"
	if body := emitLLVMFunc(t, call, "root"); !strings.Contains(body, "@ll_math_sqrt(") {
		t.Fatalf("math.sqrt is not a direct instruction:\n%s", body)
	}
}
