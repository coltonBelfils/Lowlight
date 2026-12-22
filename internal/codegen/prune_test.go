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
define internal void @unused_stub() { ret void }
define internal void @used_stub() { ret void }
define i32 @main() {
entry:
    call void @used_stub()
    call void @puts(ptr @.str.0)
    %f = load ptr, ptr @table
    ret i32 0
}
`
	out := PruneLLVM(src)
	for _, want := range []string{"target triple", "%struct.s", "@.str.0 =", "@table =", "@ext =", "declare void @puts", "@via_table() {", `@"odd name"() {`, "@used_stub() {", "@main() {"} {
		if !strings.Contains(out, want) {
			t.Errorf("pruned %q", want)
		}
	}
	for _, gone := range []string{"@unused", "@only_unused", "@unused_stub", "@.str.1"} {
		if strings.Contains(out, gone) {
			t.Errorf("kept %q", gone)
		}
	}
	if again := PruneLLVM(out); again != out {
		t.Error("pruning twice changes the output")
	}
}

func TestPruneLLVMDropsDebugInfoOfRemovedFunctions(t *testing.T) {
	src := `define internal void @unused() !dbg !4 {
entry:
    ret void, !dbg !5
}
define i32 @main() !dbg !6 {
entry:
    ret i32 0, !dbg !7
}
!llvm.dbg.cu = !{!1}
!llvm.module.flags = !{!2, !3}
!0 = !DIFile(filename: "a!5.ll", directory: "/")
!1 = distinct !DICompileUnit(language: DW_LANG_C11, file: !0, emissionKind: FullDebug)
!2 = !{i32 2, !"Debug Info Version", i32 3}
!3 = !{i32 7, !"Dwarf Version", i32 4}
!4 = distinct !DISubprogram(name: "unused", file: !0, line: 1, unit: !1)
!8 = !DILocation(line: 1, column: 1, scope: !4)
!6 = distinct !DISubprogram(name: "main", file: !0, line: 2, unit: !1)
!7 = !DILocation(line: 2, column: 1, scope: !6)
!5 = !{}
`
	out := PruneLLVM(src)
	for _, want := range []string{"!llvm.dbg.cu", "!llvm.module.flags", "\n!0 =", "\n!1 =", "\n!2 =", "\n!3 =", "\n!6 =", "\n!7 ="} {
		if !strings.Contains(out, want) {
			t.Errorf("pruned %q", want)
		}
	}
	for _, gone := range []string{"\n!4 =", "\n!8 ="} {
		if strings.Contains(out, gone) {
			t.Errorf("kept %q", gone)
		}
	}
}
