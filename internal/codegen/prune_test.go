package codegen

import (
	"strings"
	"testing"
)

func TestSplitPruneLLVM(t *testing.T) {
	src := `target triple = "x"
%struct.s = type { i64 }
@.str.0 = private unnamed_addr constant [2 x i8] c"a\00"
@.str.1 = private unnamed_addr constant [2 x i8] c"b\00"
@table = internal constant [1 x ptr] [ptr @via_table]
@ext = external global ptr
declare void @puts(ptr)
define internal void @unused() {
entry:
    call void @only_unused()
    ret void
}

define internal void @only_unused() {
entry:
    call void @puts(ptr @.str.1)
    ret void
}
define internal void @via_table() {
entry:
    call void @"odd name"()
    ret void
}
define internal void @"odd name"() {
entry:
    ret void
}
define i32 @main() {
entry:
    call void @puts(ptr @.str.0)
    %f = load ptr, ptr @table
    ret i32 0
}
`
	out := PruneLLVM(src)
	for _, want := range []string{"target triple", "%struct.s", "@.str.0 =", "@table =", "@ext =", "declare void @puts", "@via_table() {", `@"odd name"() {`, "@main() {"} {
		if !strings.Contains(out, want) {
			t.Errorf("pruned %q", want)
		}
	}
	for _, gone := range []string{"@unused", "@only_unused", "@.str.1"} {
		if strings.Contains(out, gone) {
			t.Errorf("kept %q", gone)
		}
	}
	if again := PruneLLVM(out); again != out {
		t.Error("pruning twice changes the output")
	}
}
