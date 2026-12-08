package tests

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"lowlight/internal/driver"
)

// emitLLVMFunc compiles src to LLVM IR and returns the body of the function whose name ends in name.
func emitLLVMFunc(t *testing.T, src, name string) string {
	t.Helper()
	ir, _, err := driver.EmitLLVM(driver.Options{
		EntryPath:   filepath.Join(t.TempDir(), "main.ll"),
		SrcOverride: src,
		ProjectRoot: projectRoot(t),
	})
	if err != nil {
		t.Fatal(err)
	}
	body := regexp.MustCompile(`(?ms)^define [^\n]*@ll_fn_` + name + `\(.*?^}`).FindString(string(ir))
	if body == "" {
		t.Fatalf("no function %s in the IR", name)
	}
	return body
}

// LOW-156: a range written in a loop header becomes a counted loop, with no state flags.
func TestRangeLoopCounted(t *testing.T) {
	t.Parallel()
	src := `
bind sum = fn(n: int) int: {
	let t = 0
	for(i in 0..n): t += i
	for(i in 1..=n): t += i
	t
}
bind bump = fn(n: &int) int: {
	n += 1
	n
}
bind main = fn(): {
	println("${sum(4)} ${sum(0)} ${sum(-3)}")
	// The last value is the type's largest.
	let seen = 0
	for(b in u8(250)..=u8(255)): seen += int(b)
	for(b in i8(125)..=i8(127)): seen += int(b)
	println("$seen")
	// Char ranges skip the surrogate gap, also when the end comes right after it.
	let chars = 0
	for(c in char(0xD7FE)..=char(0xE001)): chars += 1
	for(c in char(0xD7FE)..char(0xE000)): chars += 1
	println("$chars")
	// Bounds are evaluated once, and changing them in the body has no effect.
	let calls = 0
	let hi = 3
	let turns = 0
	for(i in 0..hi): {
		hi = 10
		turns += 1
	}
	for(i in 0..=bump(&calls)): turns += 1
	println("$calls $turns")
	// Skipping and leaving, with owned values alive in the body.
	let out = ""
	for(i in 0..=9): {
		let s = "x$i"
		if(i % 2 == 0): next <-
		if(i == 7): for <-
		out.push(s)
	}
	println(out)
	let squares = for(i in 1..=4) [int]: i * i
	println(squares.to_string())
	let r = 2..=4
	for(i in r): println("$i")
}
`
	if out := runInlineStrict(t, "counted_range", src, false); out != "16 0 0\n1893\n6\n1 5\nx1x3x5\n[1, 4, 9, 16]\n2\n3\n4\n" {
		t.Fatalf("got %q", out)
	}
	body := emitLLVMFunc(t, src, "sum")
	if strings.Contains(body, "_ll_rdone") || strings.Contains(body, "_ll_rinc") {
		t.Fatalf("range loop still uses state flags:\n%s", body)
	}
}

// LOW-165: indexing an array reads the element in place, without copying the array first.
func TestArrayReadIndexNoCopy(t *testing.T) {
	t.Parallel()
	src := `
define Grid struct [cells: [1000: int], names: [1000: string]]
bind read = fn(g: own Grid, i: int) int: g.cells[i] + g.names[i].len()
bind main = fn(): println("${read(Grid[cells: [1000: 2], names: [1000: "abc"]], 7)}")
`
	if out := runInlineStrict(t, "array_read_index", src, false); out != "5\n" {
		t.Fatalf("got %q", out)
	}
	if body := emitLLVMFunc(t, src, "read"); strings.Contains(body, "load %struct.ll_arr") || strings.Contains(body, "load %struct.ll_s_Grid") {
		t.Fatalf("the array is copied before indexing:\n%s", body)
	}
}
