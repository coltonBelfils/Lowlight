package codegen

import (
	"fmt"
	"strings"

	"lowlight/internal/ir"
	"lowlight/internal/sema"
	"lowlight/internal/types"
)

// CanEqType reports whether values of type t support equality comparison.
func CanEqType(prog *ir.Program, t types.Type) bool {
	return canEqVisited(prog, t, make(map[types.Type]bool))
}

func canEqVisited(prog *ir.Program, t types.Type, seen map[types.Type]bool) bool {
	if t == nil {
		return false
	}
	if prog.Checked != nil && (prog.Checked.LookupConcreteMethod(t, "eq") != nil || prog.Checked.LookupConcreteMethod(t, "cmp") != nil) {
		return true
	}
	switch v := t.(type) {
	case *types.Primitive:
		return v.Kind != types.PrimVoid
	case *types.Ptr, *types.View:
		return true
	case *types.Distinct:
		return canEqVisited(prog, v.Base, seen)
	case *types.Enum:
		return !v.IsTagged
	default:
		return false
	}
}

// CanCmpType reports whether values of type t support 3-way ordering comparison.
func CanCmpType(prog *ir.Program, t types.Type) bool {
	if t == nil {
		return false
	}
	if prog.Checked != nil && prog.Checked.LookupConcreteMethod(t, "cmp") != nil {
		return true
	}
	if p, isPrim := t.(*types.Primitive); isPrim {
		return p.IsNumeric() || p.Kind == types.PrimBool || p.Kind == types.PrimChar || p.Kind == types.PrimString
	}
	switch v := t.(type) {
	case *types.Distinct:
		return CanCmpType(prog, v.Base)
	case *types.Enum:
		return !v.IsTagged
	}
	return false
}

// CanHashType reports whether values of type t support hashing.
func CanHashType(prog *ir.Program, t types.Type) bool {
	if t == nil {
		return false
	}
	if prog.Checked != nil && prog.Checked.LookupConcreteMethod(t, "hash") != nil {
		return true
	}
	switch v := t.(type) {
	case *types.Primitive:
		return v.IsInteger() || v.Kind == types.PrimBool || v.Kind == types.PrimChar || v.Kind == types.PrimString
	case *types.Ptr:
		return true
	case *types.Enum:
		return !v.IsTagged
	case *types.Distinct:
		return CanHashType(prog, v.Base)
	}
	return false
}

// CanToStringType reports whether values of type t support .to_string() formatting.
func CanToStringType(prog *ir.Program, t types.Type) bool {
	return canToStringVisited(prog, t, make(map[types.Type]bool))
}

func canToStringVisited(prog *ir.Program, t types.Type, seen map[types.Type]bool) bool {
	if t == nil {
		return false
	}
	if prog.Checked != nil && prog.Checked.LookupConcreteMethod(t, "to_string") != nil {
		return true
	}
	switch v := t.(type) {
	case *types.Primitive:
		return v.Kind != types.PrimVoid
	case *types.Ptr, *types.View:
		return true
	case *types.Enum:
		return !v.IsTagged
	case *types.Distinct:
		return canToStringVisited(prog, v.Base, seen)
	case *types.Vector:
		return canToStringVisited(prog, v.Elem, seen)
	case *types.StackArray:
		return canToStringVisited(prog, v.Elem, seen)
	case *types.Interface:
		return prog.Checked != nil && v == prog.Checked.IfacePrintable
	default:
		return false
	}
}

func (g *llvmEmitter) canCopy(t types.Type) bool {
	return CanCopyType(g.prog, t)
}

func (g *llvmEmitter) canToString(t types.Type) bool {
	return CanToStringType(g.prog, t)
}

func (g *llvmEmitter) hasVectorType(v *types.Vector) bool {
	if v == nil || g.prog == nil {
		return false
	}
	target := v.Mangled()
	for _, vec := range g.prog.Vectors {
		if vec.Mangled() == target {
			return true
		}
	}
	return false
}

// -----------------------------------------------------------------------------
// 1. Standalone LLVM IR Runtime & Libc Declarations
// -----------------------------------------------------------------------------

func (g *llvmEmitter) cSizeType() string {
	if targetInfoForProg(g.prog).PtrBits == 32 {
		return "i32"
	}
	return "i64"
}

func (g *llvmEmitter) cCallWithSize(callPrefix, sizeReg, callSuffix string) string {
	if g.cSizeType() == "i32" {
		return "    %%" + sizeReg + "_sz = trunc i64 %%" + sizeReg + " to i32\n" +
			"    " + callPrefix + "i32 %%" + sizeReg + "_sz" + callSuffix
	}
	return "    " + callPrefix + "i64 %%" + sizeReg + callSuffix
}

func (g *llvmEmitter) emitRuntimeAndDeclarations() {
	g.line("; External Libc & Intrinsics Declarations")
	tgt := targetInfoForProg(g.prog)
	isDarwin := tgt.OS == "darwin"
	isWindows := tgt.OS == "windows"
	sizeTy := "i64"
	if tgt.PtrBits == 32 {
		sizeTy = "i32"
	}

	if isDarwin {
		g.line("@__stdoutp = external global ptr")
		g.line("@__stderrp = external global ptr")
	} else if isWindows {
		g.line("declare ptr @__acrt_iob_func(i32)")
		g.declaredFns["__acrt_iob_func"] = true
		g.declaredSigs["__acrt_iob_func"] = "ptr(i32)"
	} else {
		g.line("@stdout = external global ptr")
		g.line("@stderr = external global ptr")
	}

	decls := []struct{ name, sig string }{
		{"malloc", fmt.Sprintf("declare ptr @malloc(%s)", sizeTy)},
		{"calloc", fmt.Sprintf("declare ptr @calloc(%s, %s)", sizeTy, sizeTy)},
		{"realloc", fmt.Sprintf("declare ptr @realloc(ptr, %s)", sizeTy)},
		{"free", "declare void @free(ptr)"},
		{"abort", "declare void @abort()"},
		{"exit", "declare void @exit(i32)"},
		{"_Exit", "declare void @_Exit(i32) noreturn"},
		{"getenv", "declare ptr @getenv(ptr)"},
		{"strcmp", "declare i32 @strcmp(ptr, ptr)"},
		{"strncmp", fmt.Sprintf("declare i32 @strncmp(ptr, ptr, %s)", sizeTy)},
		{"strlen", fmt.Sprintf("declare %s @strlen(ptr)", sizeTy)},
		{"memcmp", fmt.Sprintf("declare i32 @memcmp(ptr, ptr, %s)", sizeTy)},
		{"memmove", fmt.Sprintf("declare ptr @memmove(ptr, ptr, %s)", sizeTy)},
		{"strchr", "declare ptr @strchr(ptr, i32)"},
		{"printf", "declare i32 @printf(ptr, ...)"},
		{"fprintf", "declare i32 @fprintf(ptr, ptr, ...)"},
		{"snprintf", fmt.Sprintf("declare i32 @snprintf(ptr, %s, ptr, ...)", sizeTy)},
		{"puts", "declare i32 @puts(ptr)"},
		{"fputc", "declare i32 @fputc(i32, ptr)"},
		{"fwrite", fmt.Sprintf("declare %s @fwrite(ptr, %s, %s, ptr)", sizeTy, sizeTy, sizeTy)},
		{"fflush", "declare i32 @fflush(ptr)"},
		{"setjmp", "declare i32 @setjmp(ptr) returns_twice"},
		{"longjmp", "declare void @longjmp(ptr, i32) noreturn"},
		{"llvm.memcpy.p0.p0.i64", "declare void @llvm.memcpy.p0.p0.i64(ptr, ptr, i64, i1)"},
		{"llvm.memset.p0.i64", "declare void @llvm.memset.p0.i64(ptr, i8, i64, i1)"},
		{"llvm.bswap.i16", "declare i16 @llvm.bswap.i16(i16)"},
	}
	if tgt.IsUnix {
		decls = append(decls,
			struct{ name, sig string }{"clock_gettime", "declare i32 @clock_gettime(i32, ptr)"},
			struct{ name, sig string }{"fcntl", "declare i32 @fcntl(i32, i32, ...)"},
			struct{ name, sig string }{"ioctl", "declare i32 @ioctl(i32, i64, ...)"},
			struct{ name, sig string }{"setsockopt", "declare i32 @setsockopt(i32, i32, i32, ptr, i32)"},
			struct{ name, sig string }{"dlopen", "declare ptr @dlopen(ptr, i32)"},
			struct{ name, sig string }{"dlsym", "declare ptr @dlsym(ptr, ptr)"},
			struct{ name, sig string }{"dlclose", "declare i32 @dlclose(ptr)"},
			struct{ name, sig string }{"write", "declare i64 @write(i32, ptr, i64)"},
			struct{ name, sig string }{"_exit", "declare void @_exit(i32) noreturn"},
			struct{ name, sig string }{"sigaltstack", "declare i32 @sigaltstack(ptr, ptr)"},
			struct{ name, sig string }{"sigaction", "declare i32 @sigaction(i32, ptr, ptr)"},
		)
	}
	for _, d := range decls {
		g.declareBuiltin(d.name, d.sig)
	}
	g.declareThreadFns(tgt)
	g.line("")

	if len(g.prog.ExternFuncs) > 0 {
		g.line("; User Declared Extern Functions")
		for _, ef := range g.prog.ExternFuncs {
			if strings.HasPrefix(ef.Name, "ll_rt_") || g.declaredFns[ef.Name] || g.funcSet[ef.Name] {
				continue
			}
			var paramTypes, paramDecls []string
			for _, p := range ef.Sig.Params {
				if p.Mode == types.ModeMut {
					paramTypes = append(paramTypes, "ptr")
					paramDecls = append(paramDecls, "ptr")
				} else {
					paramTypes = append(paramTypes, g.llvmType(p.Type))
					paramDecls = append(paramDecls, g.llvmType(p.Type)+cExtAttr(p.Type))
				}
			}
			retTy := g.llvmType(ef.Sig.Ret)
			retAttr := cExtAttr(ef.Sig.Ret)
			if retAttr != "" {
				retAttr = retAttr[1:] + " "
			}
			g.externSigs[ef.Name] = ef.Sig
			g.declareBuiltin(ef.Name, fmt.Sprintf("declare %s%s %s(%s)", retAttr, retTy, llvmGlobalRef(ef.Name), strings.Join(paramDecls, ", ")))
			// declaredSigs compares against call sites' plain types, so record those.
			g.declaredSigs[ef.Name] = retTy + "(" + strings.Join(paramTypes, ", ") + ")"
		}
		g.line("")
	}

	// Runtime Globals
	g.line("; Lowlight Standalone LLVM IR Runtime")
	switch g.unitMode {
	case UnitPackage:
		g.line("@ll_rt_live_allocs = external global i64, align 8")
		g.line("@ll_rt_kept = external global i64, align 8")
		g.line("@ll_rt_argc = external global i32, align 4")
		g.line("@ll_rt_argv = external global ptr, align 8")
		g.line("@ll_test_current_jmp = external thread_local global ptr, align 8")
		g.line("@ll_test_last_panic = external global [65536 x i8], align 1")
		g.line("@ll_ssl_loaded = external global i32, align 4")
		g.line("@ll_ssl_d = external global [19 x ptr], align 8")
	case UnitLinkMain:
		g.line("@ll_rt_live_allocs = global i64 0, align 8")
		g.line("@ll_rt_kept = global i64 0, align 8")
		g.line("@ll_rt_argc = global i32 0, align 4")
		g.line("@ll_rt_argv = global ptr null, align 8")
		g.line("@ll_test_current_jmp = thread_local global ptr null, align 8")
		g.line("@ll_test_last_panic = global [65536 x i8] zeroinitializer, align 1")
		g.line("@ll_ssl_loaded = global i32 -1, align 4")
		g.line("@ll_ssl_d = global [19 x ptr] zeroinitializer, align 8")
	default:
		g.line("@ll_rt_live_allocs = internal global i64 0, align 8")
		g.line("@ll_rt_kept = internal global i64 0, align 8")
		g.line("@ll_rt_argc = internal global i32 0, align 4")
		g.line("@ll_rt_argv = internal global ptr null, align 8")
		g.line("@ll_test_current_jmp = internal thread_local global ptr null, align 8")
		g.line("@ll_test_last_panic = internal global [65536 x i8] zeroinitializer, align 1")
		g.line("@ll_ssl_loaded = internal global i32 -1, align 4")
		g.line("@ll_ssl_d = internal global [19 x ptr] zeroinitializer, align 8")
	}
	g.emitThreadGlobals()
	g.line("")

	// Platform-specific helpers: stdout, stderr
	if isDarwin {
		g.raw(`define internal ptr @ll_rt_stdout() {
entry:
    %p = load ptr, ptr @__stdoutp, align 8
    ret ptr %p
}
define internal ptr @ll_rt_stderr() {
entry:
    %p = load ptr, ptr @__stderrp, align 8
    ret ptr %p
}`)
	} else if isWindows {
		g.raw(`define internal ptr @ll_rt_stdout() {
entry:
    %p = call ptr @__acrt_iob_func(i32 1)
    ret ptr %p
}
define internal ptr @ll_rt_stderr() {
entry:
    %p = call ptr @__acrt_iob_func(i32 2)
    ret ptr %p
}`)
	} else {
		g.raw(`define internal ptr @ll_rt_stdout() {
entry:
    %p = load ptr, ptr @stdout, align 8
    ret ptr %p
}
define internal ptr @ll_rt_stderr() {
entry:
    %p = load ptr, ptr @stderr, align 8
    ret ptr %p
}`)
	}
	g.line("")
	if tgt.IsUnix {
		g.raw(`define internal i32 @ll_rt_fcntl(i32 %fd, i32 %cmd, i32 %arg) {
entry:
    %r = call i32 (i32, i32, ...) @fcntl(i32 %fd, i32 %cmd, i32 %arg)
    ret i32 %r
}`)
	} else {
		g.raw(`define internal i32 @ll_rt_fcntl(i32 %fd, i32 %cmd, i32 %arg) {
entry:
    ret i32 -1
}`)
	}
	g.funcSet["ll_rt_fcntl"] = true
	g.declaredFns["ll_rt_fcntl"] = true
	g.line("")
	if tgt.IsUnix {
		g.raw(`define internal i32 @ll_rt_ioctl_ptr(i32 %fd, i64 %req, ptr %arg) {
entry:
    %r = call i32 (i32, i64, ...) @ioctl(i32 %fd, i64 %req, ptr %arg)
    ret i32 %r
}`)
	} else {
		g.raw(`define internal i32 @ll_rt_ioctl_ptr(i32 %fd, i64 %req, ptr %arg) {
entry:
    ret i32 -1
}`)
	}
	g.funcSet["ll_rt_ioctl_ptr"] = true
	g.declaredFns["ll_rt_ioctl_ptr"] = true
	g.line("")

	if tgt.IsUnix && g.unitMode != UnitPackage {
		stackOverflowMsg := "lowlight panic: stack overflow (or invalid memory access)\n"
		soMsgSym := g.internString(stackOverflowMsg).symbol
		sigSEGV := 11
		sigBUS := 7
		saOnStackSigInfo := 0x08000004
		if tgt.OS == "darwin" {
			sigBUS = 10
			saOnStackSigInfo = 0x45 // SA_ONSTACK | SA_SIGINFO | SA_RESETHAND
		}
		g.raw("@ll_altstack_buf = internal global [65536 x i8] zeroinitializer, align 16\n")
		g.line(`define internal void @ll_sigsegv_handler(i32 %%sig, ptr %%info, ptr %%uctx) {
entry:
    call i64 @write(i32 2, ptr %s, i64 %d)
    call void @_exit(i32 101)
    unreachable
}`, soMsgSym, len(stackOverflowMsg))
		if tgt.OS == "darwin" {
			g.line(`define internal void @ll_install_signal_handlers() {
entry:
    %%ss = alloca [24 x i8], align 8
    call void @llvm.memset.p0.i64(ptr %%ss, i8 0, i64 24, i1 false)
    store ptr @ll_altstack_buf, ptr %%ss, align 8
    %%ss_sz = getelementptr inbounds i8, ptr %%ss, i64 8
    store i64 65536, ptr %%ss_sz, align 8
    call i32 @sigaltstack(ptr %%ss, ptr null)
    %%sa = alloca [16 x i8], align 8
    call void @llvm.memset.p0.i64(ptr %%sa, i8 0, i64 16, i1 false)
    store ptr @ll_sigsegv_handler, ptr %%sa, align 8
    %%sa_flags = getelementptr inbounds i8, ptr %%sa, i64 12
    store i32 %d, ptr %%sa_flags, align 4
    call i32 @sigaction(i32 %d, ptr %%sa, ptr null)
    call i32 @sigaction(i32 %d, ptr %%sa, ptr null)
    ret void
}`, saOnStackSigInfo, sigSEGV, sigBUS)
		} else {
			g.line(`define internal void @ll_install_signal_handlers() {
entry:
    %%ss = alloca [24 x i8], align 8
    call void @llvm.memset.p0.i64(ptr %%ss, i8 0, i64 24, i1 false)
    store ptr @ll_altstack_buf, ptr %%ss, align 8
    %%ss_sz = getelementptr inbounds i8, ptr %%ss, i64 16
    store i64 65536, ptr %%ss_sz, align 8
    call i32 @sigaltstack(ptr %%ss, ptr null)
    %%sa = alloca [160 x i8], align 16
    call void @llvm.memset.p0.i64(ptr %%sa, i8 0, i64 160, i1 false)
    store ptr @ll_sigsegv_handler, ptr %%sa, align 8
    %%sa_flags = getelementptr inbounds i8, ptr %%sa, i64 136
    store i32 %d, ptr %%sa_flags, align 8
    call i32 @sigaction(i32 %d, ptr %%sa, ptr null)
    call i32 @sigaction(i32 %d, ptr %%sa, ptr null)
    ret void
}`, saOnStackSigInfo, sigSEGV, sigBUS)
		}
		g.funcSet["ll_sigsegv_handler"] = true
		g.funcSet["ll_install_signal_handlers"] = true
		g.declaredFns["ll_install_signal_handlers"] = true
		g.line("")
	}

	emptySym := g.internString("").symbol
	unkSym := g.internString("<unknown>").symbol
	oomTextSym := g.internString("out of memory").symbol
	oomSym := g.internString("lowlight panic: out of memory (requested %lld bytes)\n").symbol
	oomReallocSym := g.internString("lowlight panic: out of memory in realloc (%lld bytes)\n").symbol
	leakEnvSym := g.internString("LOWLIGHT_CHECK_LEAKS").symbol
	oneSym := g.internString("1").symbol
	leakMsgSym := g.internString("LOWLIGHT LEAK CHECK FAILED: %lld live heap allocation(s) remaining at exit\n").symbol
	panicCstrJmpFmt := g.internString("%s:%d: %s").symbol
	panicCstrErrFmt := g.internString("lowlight panic%s%s%s at %s:%d: %s\n").symbol
	boundsJmpFmt := g.internString("%s:%lld: index %lld out of bounds for length %lld").symbol
	boundsFmt := g.internString("lowlight panic%s%s%s at %s:%lld: index %lld out of bounds for length %lld\n").symbol
	allocNegSym := g.internString("allocation size is negative").symbol
	allocCountNegSym := g.internString("allocation count is negative").symbol
	allocOverflowSym := g.internString("allocation size overflow").symbol

	g.funcSet["ll_alloc"] = true
	g.funcSet["ll_alloc_size"] = true
	g.funcSet["ll_alloc_uninit"] = true
	g.funcSet["ll_realloc"] = true
	g.funcSet["ll_free"] = true
	g.funcSet["ll_copy_bytes"] = true
	g.funcSet["ll_zero_bytes"] = true
	g.funcSet["ll_fill_bytes"] = true
	g.funcSet["ll_check_leaks_at_exit"] = true
	g.funcSet["ll_exit"] = true
	g.funcSet["ll_panic_cstr"] = true
	g.funcSet["ll_check_bounds"] = true
	g.funcSet["ll_bounds_fail"] = true
	g.funcSet["ll_hash_mix64"] = true
	g.funcSet["ll_hash_combine"] = true

	// std/math functions with a direct instruction (ir.mathRuntimeFunc).
	for _, fn := range []string{"sqrt", "floor", "ceil", "trunc", "round"} {
		g.funcSet["ll_math_"+fn] = true
		g.line("declare double @llvm.%s.f64(double)", fn)
		g.line("define internal double @ll_math_%s(double %%x) alwaysinline {", fn)
		g.line("entry:")
		g.line("    %%r = call double @llvm.%s.f64(double %%x)", fn)
		g.line("    ret double %%r")
		g.line("}")
	}

	// ll_alloc_size: byte size of count elements of elem bytes, panicking instead of
	// passing the allocator a negative or wrapped size.
	g.line(`define internal i64 @ll_alloc_size(i64 %%count, i64 %%elem) {
entry:
    %%neg = icmp slt i64 %%count, 0
    br i1 %%neg, label %%bad_count, label %%chk
chk:
    %%elem_pos = icmp sgt i64 %%elem, 0
    br i1 %%elem_pos, label %%chk_ov, label %%ok
chk_ov:
    %%max = sdiv i64 9223372036854775807, %%elem
    %%ov = icmp sgt i64 %%count, %%max
    br i1 %%ov, label %%bad_ov, label %%ok
ok:
    %%r = mul i64 %%count, %%elem
    ret i64 %%r
bad_count:
    call void @ll_panic_cstr(ptr ` + allocCountNegSym + `, ptr null, i32 0)
    unreachable
bad_ov:
    call void @ll_panic_cstr(ptr ` + allocOverflowSym + `, ptr null, i32 0)
    unreachable
}
`)

	g.line(`define internal ptr @ll_alloc(i64 %%size) {
entry:
    %%neg = icmp slt i64 %%size, 0
    br i1 %%neg, label %%bad_size, label %%sized
bad_size:
    call void @ll_panic_cstr(ptr ` + allocNegSym + `, ptr null, i32 0)
    unreachable
sized:
    %%pos = icmp sgt i64 %%size, 0
    %%n = select i1 %%pos, i64 %%size, i64 1
` + g.cCallWithSize("%%p = call ptr @calloc("+g.cSizeType()+" 1, ", "n", ")") + `
    %%is_null = icmp eq ptr %%p, null
    br i1 %%is_null, label %%oom, label %%ok
oom:
    call { ptr, ptr, ptr } @ll_panic_begin()
    call void @ll_debug_panic(ptr ` + oomTextSym + `)
    %%err = call ptr @ll_rt_stderr()
    call i32 (ptr, ptr, ...) @fprintf(ptr %%err, ptr %s, i64 %%size)
    call void @abort()
    unreachable
ok:
    atomicrmw add ptr @ll_rt_live_allocs, i64 1 monotonic, align 8
    ret ptr %%p
}

define internal ptr @ll_realloc(ptr %%ptr, i64 %%size) {
entry:
    %%is_null = icmp eq ptr %%ptr, null
    br i1 %%is_null, label %%do_alloc, label %%do_realloc
do_alloc:
    %%p0 = call ptr @ll_alloc(i64 %%size)
    ret ptr %%p0
do_realloc:
    %%neg = icmp slt i64 %%size, 0
    br i1 %%neg, label %%bad_size, label %%sized
bad_size:
    call void @ll_panic_cstr(ptr ` + allocNegSym + `, ptr null, i32 0)
    unreachable
sized:
    %%pos = icmp sgt i64 %%size, 0
    %%n = select i1 %%pos, i64 %%size, i64 1
` + g.cCallWithSize("%%p = call ptr @realloc(ptr %%ptr, ", "n", ")") + `
    %%p_null = icmp eq ptr %%p, null
    br i1 %%p_null, label %%oom, label %%ok
oom:
    call { ptr, ptr, ptr } @ll_panic_begin()
    call void @ll_debug_panic(ptr ` + oomTextSym + `)
    %%err = call ptr @ll_rt_stderr()
    call i32 (ptr, ptr, ...) @fprintf(ptr %%err, ptr %s, i64 %%size)
    call void @abort()
    unreachable
ok:
    ret ptr %%p
}

define internal void @ll_free(ptr %%ptr) {
entry:
    %%is_null = icmp eq ptr %%ptr, null
    br i1 %%is_null, label %%done, label %%do_free
do_free:
    atomicrmw sub ptr @ll_rt_live_allocs, i64 1 monotonic, align 8
    call void @free(ptr %%ptr)
    br label %%done
done:
    ret void
}

define internal void @ll_copy_bytes(ptr %%dst, ptr %%src, i64 %%count) {
entry:
    %%c1 = icmp sgt i64 %%count, 0
    %%c2 = icmp ne ptr %%dst, null
    %%c3 = icmp ne ptr %%src, null
    %%ok1 = and i1 %%c1, %%c2
    %%ok = and i1 %%ok1, %%c3
    br i1 %%ok, label %%do_move, label %%done
do_move:
` + g.cCallWithSize("call ptr @memmove(ptr %%dst, ptr %%src, ", "count", ")") + `
    br label %%done
done:
    ret void
}

define internal void @ll_zero_bytes(ptr %%dst, i64 %%count) {
entry:
    %%c1 = icmp sgt i64 %%count, 0
    %%c2 = icmp ne ptr %%dst, null
    %%ok = and i1 %%c1, %%c2
    br i1 %%ok, label %%do_zero, label %%done
do_zero:
    call void @llvm.memset.p0.i64(ptr %%dst, i8 0, i64 %%count, i1 false)
    br label %%done
done:
    ret void
}

define internal void @ll_check_leaks_at_exit() {
entry:
    %%env = call ptr @getenv(ptr %s)
    %%is_null = icmp eq ptr %%env, null
    br i1 %%is_null, label %%done, label %%chk_val
chk_val:
    %%cmp = call i32 @strcmp(ptr %%env, ptr %s)
    %%is_one = icmp eq i32 %%cmp, 0
    br i1 %%is_one, label %%chk_leaks, label %%done
chk_leaks:
    %%live = load atomic i64, ptr @ll_rt_live_allocs acquire, align 8
    %%has_leaks = icmp ne i64 %%live, 0
    br i1 %%has_leaks, label %%fail, label %%done
fail:
    %%ll_flush_out_2 = call ptr @ll_rt_stdout()
    call i32 @fflush(ptr %%ll_flush_out_2)
    %%err = call ptr @ll_rt_stderr()
    call i32 (ptr, ptr, ...) @fprintf(ptr %%err, ptr %s, i64 %%live)
    call void @exit(i32 99)
    unreachable
done:
    ret void
}

define internal void @ll_exit(i64 %%code) {
entry:
    %%c32 = trunc i64 %%code to i32
    %%threads = load atomic i64, ptr @ll_rt_threads monotonic, align 8
    %%single = icmp eq i64 %%threads, 0
    br i1 %%single, label %%plain, label %%threaded
threaded:
    ; Exit handlers must not run beside other threads.
    %%out = call ptr @ll_rt_stdout()
    call i32 @fflush(ptr %%out)
    call void @_Exit(i32 %%c32)
    unreachable
plain:
    call void @exit(i32 %%c32)
    unreachable
}

define internal void @ll_panic_cstr(ptr %%msg, ptr %%file, i32 %%line) {
entry:
    %%f_null = icmp eq ptr %%file, null
    %%f = select i1 %%f_null, ptr %s, ptr %%file
    %%m_null = icmp eq ptr %%msg, null
    %%m = select i1 %%m_null, ptr %s, ptr %%msg
    %%jmp = load ptr, ptr @ll_test_current_jmp, align 8
    %%in_test = icmp ne ptr %%jmp, null
    br i1 %%in_test, label %%test_jmp, label %%fatal
test_jmp:
    call i32 (ptr, `+g.cSizeType()+`, ptr, ...) @snprintf(ptr @ll_test_last_panic, `+g.cSizeType()+` 65536, ptr %s, ptr %%f, i32 %%line, ptr %%m)
    call void @ll_debug_panic(ptr @ll_test_last_panic)
    call void @longjmp(ptr %%jmp, i32 1)
    unreachable
fatal:
    %%in = call { ptr, ptr, ptr } @ll_panic_begin()
    %%in0 = extractvalue { ptr, ptr, ptr } %%in, 0
    %%in1 = extractvalue { ptr, ptr, ptr } %%in, 1
    %%in2 = extractvalue { ptr, ptr, ptr } %%in, 2
    %%err = call ptr @ll_rt_stderr()
    call i32 (ptr, `+g.cSizeType()+`, ptr, ...) @snprintf(ptr @ll_test_last_panic, `+g.cSizeType()+` 65536, ptr `+panicCstrJmpFmt+`, ptr %%f, i32 %%line, ptr %%m)
    call void @ll_debug_panic(ptr @ll_test_last_panic)
    call i32 (ptr, ptr, ...) @fprintf(ptr %%err, ptr %s, ptr %%in0, ptr %%in1, ptr %%in2, ptr %%f, i32 %%line, ptr %%m)
    call void @_Exit(i32 1)
    unreachable
}

declare i1 @llvm.expect.i1(i1, i1)

; Bounds check fast path: one unsigned compare (a negative idx wraps to a huge value, so
; idx <u len also rejects idx < 0), marked unlikely to fail, with the failure out of line.
define internal i64 @ll_check_bounds(i64 %%idx, i64 %%len, ptr %%file, i64 %%line) alwaysinline {
entry:
    %%oob = icmp uge i64 %%idx, %%len
    %%oob.e = call i1 @llvm.expect.i1(i1 %%oob, i1 false)
    br i1 %%oob.e, label %%fail, label %%ok
fail:
    call void @ll_bounds_fail(i64 %%idx, i64 %%len, ptr %%file, i64 %%line)
    unreachable
ok:
    ret i64 %%idx
}

define internal void @ll_bounds_fail(i64 %%idx, i64 %%len, ptr %%file, i64 %%line) cold noinline noreturn nounwind uwtable {
entry:
    %%f_null = icmp eq ptr %%file, null
    %%f = select i1 %%f_null, ptr %s, ptr %%file
    %%jmp = load ptr, ptr @ll_test_current_jmp, align 8
    %%in_test = icmp ne ptr %%jmp, null
    br i1 %%in_test, label %%test_jmp, label %%fatal
test_jmp:
    call i32 (ptr, `+g.cSizeType()+`, ptr, ...) @snprintf(ptr @ll_test_last_panic, `+g.cSizeType()+` 65536, ptr %s, ptr %%f, i64 %%line, i64 %%idx, i64 %%len)
    call void @ll_debug_panic(ptr @ll_test_last_panic)
    call void @longjmp(ptr %%jmp, i32 1)
    unreachable
fatal:
    %%in = call { ptr, ptr, ptr } @ll_panic_begin()
    %%in0 = extractvalue { ptr, ptr, ptr } %%in, 0
    %%in1 = extractvalue { ptr, ptr, ptr } %%in, 1
    %%in2 = extractvalue { ptr, ptr, ptr } %%in, 2
    %%err = call ptr @ll_rt_stderr()
    call i32 (ptr, `+g.cSizeType()+`, ptr, ...) @snprintf(ptr @ll_test_last_panic, `+g.cSizeType()+` 65536, ptr `+boundsJmpFmt+`, ptr %%f, i64 %%line, i64 %%idx, i64 %%len)
    call void @ll_debug_panic(ptr @ll_test_last_panic)
    call i32 (ptr, ptr, ...) @fprintf(ptr %%err, ptr %s, ptr %%in0, ptr %%in1, ptr %%in2, ptr %%f, i64 %%line, i64 %%idx, i64 %%len)
    call void @_Exit(i32 1)
    unreachable
}

define internal i64 @ll_hash_mix64(i64 %%x) {
entry:
    %%s1 = lshr i64 %%x, 30
    %%x1 = xor i64 %%x, %%s1
    %%m1 = mul i64 %%x1, -4658895280553007687
    %%s2 = lshr i64 %%m1, 27
    %%x2 = xor i64 %%m1, %%s2
    %%m2 = mul i64 %%x2, -7723592293110705685
    %%s3 = lshr i64 %%m2, 31
    %%x3 = xor i64 %%m2, %%s3
    ret i64 %%x3
}

define internal i64 @ll_hash_combine(i64 %%seed, i64 %%v) {
entry:
    %%t1 = add i64 %%v, -7046029254386353131
    %%s1 = shl i64 %%seed, 6
    %%s2 = lshr i64 %%seed, 2
    %%t2 = add i64 %%t1, %%s1
    %%t3 = add i64 %%t2, %%s2
    %%res = xor i64 %%seed, %%t3
    ret i64 %%res
}
`, oomSym, oomReallocSym, leakEnvSym, oneSym, leakMsgSym, unkSym, emptySym, panicCstrJmpFmt, panicCstrErrFmt, unkSym, boundsJmpFmt, boundsFmt)

	// Integer-to-char conversion check: panics unless the value is a Unicode scalar value.
	charFmt := g.internString("invalid char code point %lld").symbol
	g.funcSet["ll_check_char"] = true
	g.line(`define internal i64 @ll_check_char(i64 %%v, ptr %%file, i64 %%line) {
entry:
    %%neg = icmp slt i64 %%v, 0
    %%big = icmp sgt i64 %%v, 1114111
    %%lo = icmp sge i64 %%v, 55296
    %%hi = icmp sle i64 %%v, 57343
    %%sur = and i1 %%lo, %%hi
    %%b1 = or i1 %%neg, %%big
    %%bad = or i1 %%b1, %%sur
    br i1 %%bad, label %%fail, label %%ok
fail:
    %%buf = alloca [64 x i8], align 1
    call i32 (ptr, `+g.cSizeType()+`, ptr, ...) @snprintf(ptr %%buf, `+g.cSizeType()+` 64, ptr %s, i64 %%v)
    %%l32 = trunc i64 %%line to i32
    call void @ll_panic_cstr(ptr %%buf, ptr %%file, i32 %%l32)
    unreachable
ok:
    ret i64 %%v
}
`, charFmt)

	g.line(`define internal ptr @ll_alloc_uninit(i64 %%size) {
entry:
    %%neg = icmp slt i64 %%size, 0
    br i1 %%neg, label %%bad_size, label %%sized
bad_size:
    call void @ll_panic_cstr(ptr ` + allocNegSym + `, ptr null, i32 0)
    unreachable
sized:
    %%pos = icmp sgt i64 %%size, 0
    %%n = select i1 %%pos, i64 %%size, i64 1
` + g.cCallWithSize("%%p = call ptr @malloc(", "n", ")") + `
    %%is_null = icmp eq ptr %%p, null
    br i1 %%is_null, label %%oom, label %%ok
oom:
    call { ptr, ptr, ptr } @ll_panic_begin()
    call void @ll_debug_panic(ptr ` + oomTextSym + `)
    %%err = call ptr @ll_rt_stderr()
    call i32 (ptr, ptr, ...) @fprintf(ptr %%err, ptr %s, i64 %%size)
    call void @abort()
    unreachable
ok:
    atomicrmw add ptr @ll_rt_live_allocs, i64 1 monotonic, align 8
    ret ptr %%p
}

define internal void @ll_fill_bytes(ptr %%dst, i8 %%val, i64 %%count) {
entry:
    %%c1 = icmp sgt i64 %%count, 0
    %%c2 = icmp ne ptr %%dst, null
    %%ok = and i1 %%c1, %%c2
    br i1 %%ok, label %%do_fill, label %%done
do_fill:
    call void @llvm.memset.p0.i64(ptr %%dst, i8 %%val, i64 %%count, i1 false)
    br label %%done
done:
    ret void
}
`, oomSym)

	g.emitThreadRuntime()
	g.emitArithmeticAndShiftRuntime()
	g.emitStringAndAssertRuntime()
	g.emitArgsAndSyscallRuntime()
	g.emitTLSRuntime()
	g.emitTestHarnessRuntime()
}
func (g *llvmEmitter) emitArithmeticAndShiftRuntime() {
	divZeroSym := g.internString("integer division by zero").symbol
	modZeroSym := g.internString("integer modulo by zero").symbol
	udivZeroSym := g.internString("unsigned division by zero").symbol
	umodZeroSym := g.internString("unsigned modulo by zero").symbol
	shiftOobSym := g.internString("shift count out of range").symbol

	bitWidths := []struct {
		bits   int
		minVal string
	}{
		{8, "-128"},
		{16, "-32768"},
		{32, "-2147483648"},
		{64, "-9223372036854775808"},
	}

	for _, bw := range bitWidths {
		b := bw.bits
		ty := fmt.Sprintf("i%d", b)
		g.funcSet[fmt.Sprintf("ll_div_i%d", b)] = true
		g.funcSet[fmt.Sprintf("ll_mod_i%d", b)] = true
		g.funcSet[fmt.Sprintf("ll_shl_u%d", b)] = true
		g.funcSet[fmt.Sprintf("ll_shr_u%d", b)] = true
		g.funcSet[fmt.Sprintf("ll_shr_i%d", b)] = true

		g.line(`define internal %s @ll_div_i%d(%s %%a, %s %%b, ptr %%f, i32 %%l) {
entry:
    %%z = icmp eq %s %%b, 0
    br i1 %%z, label %%panic, label %%chk_ovf
panic:
    call void @ll_panic_cstr(ptr %s, ptr %%f, i32 %%l)
    unreachable
chk_ovf:
    %%c1 = icmp eq %s %%a, %s
    %%c2 = icmp eq %s %%b, -1
    %%ovf = and i1 %%c1, %%c2
    br i1 %%ovf, label %%ret_min, label %%do_div
ret_min:
    ret %s %s
do_div:
    %%r = sdiv %s %%a, %%b
    ret %s %%r
}

define internal %s @ll_mod_i%d(%s %%a, %s %%b, ptr %%f, i32 %%l) {
entry:
    %%z = icmp eq %s %%b, 0
    br i1 %%z, label %%panic, label %%chk_ovf
panic:
    call void @ll_panic_cstr(ptr %s, ptr %%f, i32 %%l)
    unreachable
chk_ovf:
    %%c1 = icmp eq %s %%a, %s
    %%c2 = icmp eq %s %%b, -1
    %%ovf = and i1 %%c1, %%c2
    br i1 %%ovf, label %%ret_zero, label %%do_mod
ret_zero:
    ret %s 0
do_mod:
    %%r = srem %s %%a, %%b
    ret %s %%r
}
`, ty, b, ty, ty, ty, divZeroSym, ty, bw.minVal, ty, ty, bw.minVal, ty, ty,
			ty, b, ty, ty, ty, modZeroSym, ty, bw.minVal, ty, ty, ty, ty)

		truncShift := "    %sc = trunc i64 %masked to " + ty
		if b == 64 {
			truncShift = "    %sc = add i64 %masked, 0"
		}
		g.line(`define internal %s @ll_shl_u%d(%s %%a, i64 %%cnt, i32 %%check, ptr %%f, i32 %%l) {
entry:
    %%do_chk = icmp ne i32 %%check, 0
    %%c1 = icmp slt i64 %%cnt, 0
    %%c2 = icmp sge i64 %%cnt, %d
    %%oob = or i1 %%c1, %%c2
    %%bad = and i1 %%do_chk, %%oob
    br i1 %%bad, label %%panic, label %%ok
panic:
    call void @ll_panic_cstr(ptr %s, ptr %%f, i32 %%l)
    unreachable
ok:
    %%masked = and i64 %%cnt, %d
%s
    %%r = shl %s %%a, %%sc
    ret %s %%r
}

define internal %s @ll_shr_u%d(%s %%a, i64 %%cnt, i32 %%check, ptr %%f, i32 %%l) {
entry:
    %%do_chk = icmp ne i32 %%check, 0
    %%c1 = icmp slt i64 %%cnt, 0
    %%c2 = icmp sge i64 %%cnt, %d
    %%oob = or i1 %%c1, %%c2
    %%bad = and i1 %%do_chk, %%oob
    br i1 %%bad, label %%panic, label %%ok
panic:
    call void @ll_panic_cstr(ptr %s, ptr %%f, i32 %%l)
    unreachable
ok:
    %%masked = and i64 %%cnt, %d
%s
    %%r = lshr %s %%a, %%sc
    ret %s %%r
}

define internal %s @ll_shr_i%d(%s %%a, i64 %%cnt, i32 %%check, ptr %%f, i32 %%l) {
entry:
    %%do_chk = icmp ne i32 %%check, 0
    %%c1 = icmp slt i64 %%cnt, 0
    %%c2 = icmp sge i64 %%cnt, %d
    %%oob = or i1 %%c1, %%c2
    %%bad = and i1 %%do_chk, %%oob
    br i1 %%bad, label %%panic, label %%ok
panic:
    call void @ll_panic_cstr(ptr %s, ptr %%f, i32 %%l)
    unreachable
ok:
    %%masked = and i64 %%cnt, %d
%s
    %%r = ashr %s %%a, %%sc
    ret %s %%r
}
`, ty, b, ty, b, shiftOobSym, b-1, truncShift, ty, ty,
			ty, b, ty, b, shiftOobSym, b-1, truncShift, ty, ty,
			ty, b, ty, b, shiftOobSym, b-1, truncShift, ty, ty)
	}

	g.funcSet["ll_div_u64"] = true
	g.funcSet["ll_mod_u64"] = true
	g.line(`define internal i64 @ll_div_u64(i64 %%a, i64 %%b, ptr %%f, i32 %%l) {
entry:
    %%z = icmp eq i64 %%b, 0
    br i1 %%z, label %%panic, label %%ok
panic:
    call void @ll_panic_cstr(ptr %s, ptr %%f, i32 %%l)
    unreachable
ok:
    %%r = udiv i64 %%a, %%b
    ret i64 %%r
}

define internal i64 @ll_mod_u64(i64 %%a, i64 %%b, ptr %%f, i32 %%l) {
entry:
    %%z = icmp eq i64 %%b, 0
    br i1 %%z, label %%panic, label %%ok
panic:
    call void @ll_panic_cstr(ptr %s, ptr %%f, i32 %%l)
    unreachable
ok:
    %%r = urem i64 %%a, %%b
    ret i64 %%r
}
`, udivZeroSym, umodZeroSym)
}

func (g *llvmEmitter) emitStringAndAssertRuntime() {
	emptySym := g.internString("").symbol
	unkSym := g.internString("<unknown>").symbol
	panicColJmpFmt := g.internString("%.*s:%lld:%lld: %.*s").symbol
	panicNoColJmpFmt := g.internString("%.*s:%lld: %.*s").symbol
	panicColErrFmt := g.internString("lowlight panic%s%s%s at %.*s:%lld:%lld: %.*s\n").symbol
	panicNoColErrFmt := g.internString("lowlight panic%s%s%s at %.*s:%lld: %.*s\n").symbol
	strOverflowSym := g.internString("out of memory: string length overflow").symbol

	fns := []string{
		"ll_drop__string", "ll_str_free_p", "ll_copy__string", "ll_copy_p__string",
		"ll_str_ensure_owned_cap", "ll_str_push_p",
		"ll_str_push_bytes", "ll_str_eq_p", "ll_str_cmp_p", "ll_str_hash_p",
		"ll_print_str_p", "ll_panic_str_p", "ll_assert_p",
	}
	for _, fn := range fns {
		g.funcSet[fn] = true
	}

	g.line(`define internal void @ll_drop__string(ptr %%s) {
entry:
    %%is_null = icmp eq ptr %%s, null
    br i1 %%is_null, label %%done, label %%chk
chk:
    %%p_data = getelementptr inbounds %%struct.ll_string, ptr %%s, i32 0, i32 0
    %%p_cap = getelementptr inbounds %%struct.ll_string, ptr %%s, i32 0, i32 2
    %%cap = load i64, ptr %%p_cap, align 8
    %%data = load ptr, ptr %%p_data, align 8
    %%c1 = icmp sgt i64 %%cap, 0
    %%c2 = icmp ne ptr %%data, null
    %%owned = and i1 %%c1, %%c2
    br i1 %%owned, label %%do_free, label %%zero
do_free:
    call void @ll_free(ptr %%data)
    br label %%zero
zero:
    store %%struct.ll_string zeroinitializer, ptr %%s, align 8
    br label %%done
done:
    ret void
}

define internal void @ll_str_free_p(ptr %%s) {
entry:
    call void @ll_drop__string(ptr %%s)
    ret void
}

define internal void @ll_copy_p__string(ptr %%dest, ptr %%src) {
entry:
    %%c1 = icmp eq ptr %%dest, null
    %%c2 = icmp eq ptr %%src, null
    %%bad = or i1 %%c1, %%c2
    br i1 %%bad, label %%done, label %%load_src
load_src:
    %%p_data = getelementptr inbounds %%struct.ll_string, ptr %%src, i32 0, i32 0
    %%p_len = getelementptr inbounds %%struct.ll_string, ptr %%src, i32 0, i32 1
    %%data = load ptr, ptr %%p_data, align 8
    %%len = load i64, ptr %%p_len, align 8
    %%empty = icmp sle i64 %%len, 0
    br i1 %%empty, label %%store_empty, label %%alloc_copy
store_empty:
    %%d0 = getelementptr inbounds %%struct.ll_string, ptr %%dest, i32 0, i32 0
    %%d1 = getelementptr inbounds %%struct.ll_string, ptr %%dest, i32 0, i32 1
    %%d2 = getelementptr inbounds %%struct.ll_string, ptr %%dest, i32 0, i32 2
    store ptr %s, ptr %%d0, align 8
    store i64 0, ptr %%d1, align 8
    store i64 0, ptr %%d2, align 8
    br label %%done
alloc_copy:
    %%cap = add i64 %%len, 1
    %%buf = call ptr @ll_alloc(i64 %%cap)
    call void @llvm.memcpy.p0.p0.i64(ptr %%buf, ptr %%data, i64 %%len, i1 false)
    %%term = getelementptr inbounds i8, ptr %%buf, i64 %%len
    store i8 0, ptr %%term, align 1
    %%od0 = getelementptr inbounds %%struct.ll_string, ptr %%dest, i32 0, i32 0
    %%od1 = getelementptr inbounds %%struct.ll_string, ptr %%dest, i32 0, i32 1
    %%od2 = getelementptr inbounds %%struct.ll_string, ptr %%dest, i32 0, i32 2
    store ptr %%buf, ptr %%od0, align 8
    store i64 %%len, ptr %%od1, align 8
    store i64 %%cap, ptr %%od2, align 8
    br label %%done
done:
    ret void
}

define internal %%struct.ll_string @ll_copy__string(%%struct.ll_string %%s) {
entry:
    %%src = alloca %%struct.ll_string, align 8
    %%dst = alloca %%struct.ll_string, align 8
    store %%struct.ll_string %%s, ptr %%src, align 8
    call void @ll_copy_p__string(ptr %%dst, ptr %%src)
    %%r = load %%struct.ll_string, ptr %%dst, align 8
    ret %%struct.ll_string %%r
}

define internal void @ll_str_ensure_owned_cap(ptr %%s, i64 %%needed) {
entry:
    %%nonpos = icmp sle i64 %%needed, 0
    br i1 %%nonpos, label %%done, label %%check
check:
    %%p_data = getelementptr inbounds %%struct.ll_string, ptr %%s, i32 0, i32 0
    %%p_len = getelementptr inbounds %%struct.ll_string, ptr %%s, i32 0, i32 1
    %%p_cap = getelementptr inbounds %%struct.ll_string, ptr %%s, i32 0, i32 2
    %%len0 = load i64, ptr %%p_len, align 8
    %%cap = load i64, ptr %%p_cap, align 8
    %%is_view0 = icmp sle i64 %%cap, 0
    %%min_view = add i64 %%len0, 1
    %%need_small = icmp slt i64 %%needed, %%min_view
    %%clamp = and i1 %%is_view0, %%need_small
    %%eff_needed = select i1 %%clamp, i64 %%min_view, i64 %%needed
    %%ok = icmp sge i64 %%cap, %%eff_needed
    br i1 %%ok, label %%done, label %%grow
grow:
    %%has_cap = icmp sgt i64 %%cap, 0
    %%init_cap = select i1 %%has_cap, i64 %%cap, i64 16
    %%ncap_slot = alloca i64, align 8
    store i64 %%init_cap, ptr %%ncap_slot, align 8
    br label %%loop_cond
loop_cond:
    %%cur_cap = load i64, ptr %%ncap_slot, align 8
    %%more = icmp slt i64 %%cur_cap, %%eff_needed
    br i1 %%more, label %%loop_body, label %%loop_end
loop_body:
    %%cap_big = icmp sge i64 %%cur_cap, 4611686018427387904
    br i1 %%cap_big, label %%cap_clamp, label %%cap_double
cap_double:
    %%dbl = mul i64 %%cur_cap, 2
    store i64 %%dbl, ptr %%ncap_slot, align 8
    br label %%loop_cond
cap_clamp:
    store i64 %%eff_needed, ptr %%ncap_slot, align 8
    br label %%loop_end
loop_end:
    %%new_cap = load i64, ptr %%ncap_slot, align 8
    %%data = load ptr, ptr %%p_data, align 8
    %%len = load i64, ptr %%p_len, align 8
    %%is_view = icmp sle i64 %%cap, 0
    br i1 %%is_view, label %%from_view, label %%from_owned
from_view:
    %%buf = call ptr @ll_alloc(i64 %%new_cap)
    %%c1 = icmp sgt i64 %%len, 0
    %%c2 = icmp ne ptr %%data, null
    %%do_cp = and i1 %%c1, %%c2
    br i1 %%do_cp, label %%cp_view, label %%fin_view
cp_view:
    call void @llvm.memcpy.p0.p0.i64(ptr %%buf, ptr %%data, i64 %%len, i1 false)
    br label %%fin_view
fin_view:
    %%term = getelementptr inbounds i8, ptr %%buf, i64 %%len
    store i8 0, ptr %%term, align 1
    store ptr %%buf, ptr %%p_data, align 8
    store i64 %%new_cap, ptr %%p_cap, align 8
    br label %%done
from_owned:
    %%nbuf = call ptr @ll_realloc(ptr %%data, i64 %%new_cap)
    store ptr %%nbuf, ptr %%p_data, align 8
    store i64 %%new_cap, ptr %%p_cap, align 8
    br label %%done
done:
    ret void
}

define internal void @ll_str_push_p(ptr %%s, ptr %%suffix) {
entry:
    %%ps_data = getelementptr inbounds %%struct.ll_string, ptr %%suffix, i32 0, i32 0
    %%ps_len = getelementptr inbounds %%struct.ll_string, ptr %%suffix, i32 0, i32 1
    %%sdata = load ptr, ptr %%ps_data, align 8
    %%slen = load i64, ptr %%ps_len, align 8
    %%empty = icmp sle i64 %%slen, 0
    br i1 %%empty, label %%done, label %%do_push
do_push:
    %%p_data0 = getelementptr inbounds %%struct.ll_string, ptr %%s, i32 0, i32 0
    %%p_len = getelementptr inbounds %%struct.ll_string, ptr %%s, i32 0, i32 1
    %%p_cap0 = getelementptr inbounds %%struct.ll_string, ptr %%s, i32 0, i32 2
    %%old_data = load ptr, ptr %%p_data0, align 8
    %%len = load i64, ptr %%p_len, align 8
    %%old_cap = load i64, ptr %%p_cap0, align 8
    %%has_old_cap = icmp sgt i64 %%old_cap, 0
    %%span_len = select i1 %%has_old_cap, i64 %%old_cap, i64 %%len
    %%old_int = ptrtoint ptr %%old_data to i64
    %%s_int = ptrtoint ptr %%sdata to i64
    %%old_end = add i64 %%old_int, %%span_len
    %%old_nn = icmp ne ptr %%old_data, null
    %%in_lo = icmp uge i64 %%s_int, %%old_int
    %%in_hi = icmp ult i64 %%s_int, %%old_end
    %%in_range = and i1 %%in_lo, %%in_hi
    %%aliased = and i1 %%old_nn, %%in_range
    %%alias_off = sub i64 %%s_int, %%old_int
    %%room = sub i64 9223372036854775806, %%len
    %%too_long = icmp sgt i64 %%slen, %%room
    br i1 %%too_long, label %%len_overflow, label %%grow
len_overflow:
    call void @ll_panic_cstr(ptr ` + strOverflowSym + `, ptr null, i32 0)
    unreachable
grow:
    %%new_len = add i64 %%len, %%slen
    %%needed = add i64 %%new_len, 1
    call void @ll_str_ensure_owned_cap(ptr %%s, i64 %%needed)
    %%data = load ptr, ptr %%p_data0, align 8
    %%rebased_src = getelementptr inbounds i8, ptr %%data, i64 %%alias_off
    %%src_ptr = select i1 %%aliased, ptr %%rebased_src, ptr %%sdata
    %%dst = getelementptr inbounds i8, ptr %%data, i64 %%len
` + g.cCallWithSize("call ptr @memmove(ptr %%dst, ptr %%src_ptr, ", "slen", ")") + `
    store i64 %%new_len, ptr %%p_len, align 8
    %%term = getelementptr inbounds i8, ptr %%data, i64 %%new_len
    store i8 0, ptr %%term, align 1
    br label %%done
done:
    ret void
}

define internal void @ll_str_push_bytes(ptr %%s, ptr %%bytes, i64 %%count) {
entry:
    %%c1 = icmp eq ptr %%bytes, null
    %%c2 = icmp sle i64 %%count, 0
    %%skip = or i1 %%c1, %%c2
    br i1 %%skip, label %%done, label %%do_push
do_push:
    %%p_data0 = getelementptr inbounds %%struct.ll_string, ptr %%s, i32 0, i32 0
    %%p_len = getelementptr inbounds %%struct.ll_string, ptr %%s, i32 0, i32 1
    %%p_cap0 = getelementptr inbounds %%struct.ll_string, ptr %%s, i32 0, i32 2
    %%old_data = load ptr, ptr %%p_data0, align 8
    %%len = load i64, ptr %%p_len, align 8
    %%old_cap = load i64, ptr %%p_cap0, align 8
    %%has_old_cap = icmp sgt i64 %%old_cap, 0
    %%span_len = select i1 %%has_old_cap, i64 %%old_cap, i64 %%len
    %%old_int = ptrtoint ptr %%old_data to i64
    %%b_int = ptrtoint ptr %%bytes to i64
    %%old_end = add i64 %%old_int, %%span_len
    %%old_nn = icmp ne ptr %%old_data, null
    %%in_lo = icmp uge i64 %%b_int, %%old_int
    %%in_hi = icmp ult i64 %%b_int, %%old_end
    %%in_range = and i1 %%in_lo, %%in_hi
    %%aliased = and i1 %%old_nn, %%in_range
    %%alias_off = sub i64 %%b_int, %%old_int
    %%room = sub i64 9223372036854775806, %%len
    %%too_long = icmp sgt i64 %%count, %%room
    br i1 %%too_long, label %%len_overflow, label %%grow
len_overflow:
    call void @ll_panic_cstr(ptr ` + strOverflowSym + `, ptr null, i32 0)
    unreachable
grow:
    %%new_len = add i64 %%len, %%count
    %%needed = add i64 %%new_len, 1
    call void @ll_str_ensure_owned_cap(ptr %%s, i64 %%needed)
    %%data = load ptr, ptr %%p_data0, align 8
    %%rebased_src = getelementptr inbounds i8, ptr %%data, i64 %%alias_off
    %%src_ptr = select i1 %%aliased, ptr %%rebased_src, ptr %%bytes
    %%dst = getelementptr inbounds i8, ptr %%data, i64 %%len
` + g.cCallWithSize("call ptr @memmove(ptr %%dst, ptr %%src_ptr, ", "count", ")") + `
    store i64 %%new_len, ptr %%p_len, align 8
    %%term = getelementptr inbounds i8, ptr %%data, i64 %%new_len
    store i8 0, ptr %%term, align 1
    br label %%done
done:
    ret void
}

define internal i1 @ll_str_eq_p(ptr %%a, ptr %%b) {
entry:
    %%pa_len = getelementptr inbounds %%struct.ll_string, ptr %%a, i32 0, i32 1
    %%pb_len = getelementptr inbounds %%struct.ll_string, ptr %%b, i32 0, i32 1
    %%la = load i64, ptr %%pa_len, align 8
    %%lb = load i64, ptr %%pb_len, align 8
    %%same_len = icmp eq i64 %%la, %%lb
    br i1 %%same_len, label %%chk_zero, label %%ret_false
chk_zero:
    %%is_zero = icmp sle i64 %%la, 0
    br i1 %%is_zero, label %%ret_true, label %%do_cmp
do_cmp:
    %%pa_data = getelementptr inbounds %%struct.ll_string, ptr %%a, i32 0, i32 0
    %%pb_data = getelementptr inbounds %%struct.ll_string, ptr %%b, i32 0, i32 0
    %%da = load ptr, ptr %%pa_data, align 8
    %%db = load ptr, ptr %%pb_data, align 8
` + g.cCallWithSize("%%c = call i32 @memcmp(ptr %%da, ptr %%db, ", "la", ")") + `
    %%eq = icmp eq i32 %%c, 0
    ret i1 %%eq
ret_true:
    ret i1 true
ret_false:
    ret i1 false
}

define internal i64 @ll_str_cmp_p(ptr %%a, ptr %%b) {
entry:
    %%pa_data = getelementptr inbounds %%struct.ll_string, ptr %%a, i32 0, i32 0
    %%pa_len = getelementptr inbounds %%struct.ll_string, ptr %%a, i32 0, i32 1
    %%pb_data = getelementptr inbounds %%struct.ll_string, ptr %%b, i32 0, i32 0
    %%pb_len = getelementptr inbounds %%struct.ll_string, ptr %%b, i32 0, i32 1
    %%da = load ptr, ptr %%pa_data, align 8
    %%la = load i64, ptr %%pa_len, align 8
    %%db = load ptr, ptr %%pb_data, align 8
    %%lb = load i64, ptr %%pb_len, align 8
    %%lt = icmp slt i64 %%la, %%lb
    %%min = select i1 %%lt, i64 %%la, i64 %%lb
    %%has_min = icmp sgt i64 %%min, 0
    br i1 %%has_min, label %%do_cmp, label %%chk_len
do_cmp:
` + g.cCallWithSize("%%c = call i32 @memcmp(ptr %%da, ptr %%db, ", "min", ")") + `
    %%nz = icmp ne i32 %%c, 0
    br i1 %%nz, label %%ret_cmp, label %%chk_len
ret_cmp:
    %%c_lt = icmp slt i32 %%c, 0
    %%res_c = select i1 %%c_lt, i64 -1, i64 1
    ret i64 %%res_c
chk_len:
    %%eq_len = icmp eq i64 %%la, %%lb
    %%res_l = select i1 %%lt, i64 -1, i64 1
    %%res = select i1 %%eq_len, i64 0, i64 %%res_l
    ret i64 %%res
}

define internal i64 @ll_str_hash_p(ptr %%s) {
entry:
    %%p_data = getelementptr inbounds %%struct.ll_string, ptr %%s, i32 0, i32 0
    %%p_len = getelementptr inbounds %%struct.ll_string, ptr %%s, i32 0, i32 1
    %%data = load ptr, ptr %%p_data, align 8
    %%len = load i64, ptr %%p_len, align 8
    %%h_slot = alloca i64, align 8
    %%i_slot = alloca i64, align 8
    store i64 -3750763034362895579, ptr %%h_slot, align 8
    store i64 0, ptr %%i_slot, align 8
    br label %%cond
cond:
    %%i = load i64, ptr %%i_slot, align 8
    %%more = icmp slt i64 %%i, %%len
    br i1 %%more, label %%body, label %%done
body:
    %%bp = getelementptr inbounds i8, ptr %%data, i64 %%i
    %%b8 = load i8, ptr %%bp, align 1
    %%b64 = zext i8 %%b8 to i64
    %%h = load i64, ptr %%h_slot, align 8
    %%hx = xor i64 %%h, %%b64
    %%hm = mul i64 %%hx, 1099511628211
    store i64 %%hm, ptr %%h_slot, align 8
    %%ni = add i64 %%i, 1
    store i64 %%ni, ptr %%i_slot, align 8
    br label %%cond
done:
    %%res = load i64, ptr %%h_slot, align 8
    ret i64 %%res
}

define internal void @ll_print_str_p(ptr %%s, i32 %%to_err, i32 %%newline) {
entry:
    %%is_err = icmp ne i32 %%to_err, 0
    br i1 %%is_err, label %%use_err, label %%use_out
use_err:
    %%fe = call ptr @ll_rt_stderr()
    br label %%write
use_out:
    %%fo = call ptr @ll_rt_stdout()
    br label %%write
write:
    %%out = phi ptr [ %%fe, %%use_err ], [ %%fo, %%use_out ]
    %%p_data = getelementptr inbounds %%struct.ll_string, ptr %%s, i32 0, i32 0
    %%p_len = getelementptr inbounds %%struct.ll_string, ptr %%s, i32 0, i32 1
    %%data = load ptr, ptr %%p_data, align 8
    %%len = load i64, ptr %%p_len, align 8
    %%c1 = icmp sgt i64 %%len, 0
    %%c2 = icmp ne ptr %%data, null
    %%do_w = and i1 %%c1, %%c2
    ; Keeps a line and its newline together when other threads print too.
    %%do_nl = icmp ne i32 %%newline, 0
    %%threads = load atomic i64, ptr @ll_rt_threads monotonic, align 8
    %%shared = icmp ne i64 %%threads, 0
    %%lock = and i1 %%do_nl, %%shared
    br i1 %%lock, label %%do_lock, label %%text
do_lock:
    call void @ll_lock_stream(ptr %%out)
    br label %%text
text:
    br i1 %%do_w, label %%do_fwrite, label %%chk_nl
do_fwrite:
` + g.cCallWithSize("call "+g.cSizeType()+" @fwrite(ptr %%data, "+g.cSizeType()+" 1, ", "len", ", ptr %%out)") + `
    br label %%chk_nl
chk_nl:
    br i1 %%do_nl, label %%put_nl, label %%done
put_nl:
    call i32 @fputc(i32 10, ptr %%out)
    br i1 %%lock, label %%unlock, label %%done
unlock:
    call void @ll_unlock_stream(ptr %%out)
    br label %%done
done:
    ret void
}

define internal void @ll_panic_str_p(ptr %%msg, ptr %%file, i64 %%line, i64 %%col) {
entry:
    %%m_has = icmp ne ptr %%msg, null
    br i1 %%m_has, label %%load_m, label %%def_m
load_m:
    %%pm_d = getelementptr inbounds %%struct.ll_string, ptr %%msg, i32 0, i32 0
    %%pm_l = getelementptr inbounds %%struct.ll_string, ptr %%msg, i32 0, i32 1
    %%md0 = load ptr, ptr %%pm_d, align 8
    %%ml0 = load i64, ptr %%pm_l, align 8
    %%md_null = icmp eq ptr %%md0, null
    %%md1 = select i1 %%md_null, ptr %s, ptr %%md0
    %%ml1 = trunc i64 %%ml0 to i32
    br label %%chk_f
def_m:
    br label %%chk_f
chk_f:
    %%md = phi ptr [ %%md1, %%load_m ], [ %s, %%def_m ]
    %%ml = phi i32 [ %%ml1, %%load_m ], [ 0, %%def_m ]
    %%f_has = icmp ne ptr %%file, null
    br i1 %%f_has, label %%load_f, label %%def_f
load_f:
    %%pf_d = getelementptr inbounds %%struct.ll_string, ptr %%file, i32 0, i32 0
    %%pf_l = getelementptr inbounds %%struct.ll_string, ptr %%file, i32 0, i32 1
    %%fd0 = load ptr, ptr %%pf_d, align 8
    %%fl0 = load i64, ptr %%pf_l, align 8
    %%fd_null = icmp eq ptr %%fd0, null
    %%fd1 = select i1 %%fd_null, ptr %s, ptr %%fd0
    %%fl0t = trunc i64 %%fl0 to i32
    %%fl1 = select i1 %%fd_null, i32 9, i32 %%fl0t
    br label %%dispatch
def_f:
    br label %%dispatch
dispatch:
    %%fd = phi ptr [ %%fd1, %%load_f ], [ %s, %%def_f ]
    %%fl = phi i32 [ %%fl1, %%load_f ], [ 9, %%def_f ]
    %%has_col = icmp sgt i64 %%col, 0
    %%jmp = load ptr, ptr @ll_test_current_jmp, align 8
    %%in_test = icmp ne ptr %%jmp, null
    br i1 %%in_test, label %%test_jmp, label %%fatal
test_jmp:
    br i1 %%has_col, label %%tj_col, label %%tj_nocol
tj_col:
    call i32 (ptr, `+g.cSizeType()+`, ptr, ...) @snprintf(ptr @ll_test_last_panic, `+g.cSizeType()+` 65536, ptr %s, i32 %%fl, ptr %%fd, i64 %%line, i64 %%col, i32 %%ml, ptr %%md)
    call void @ll_debug_panic(ptr @ll_test_last_panic)
    call void @longjmp(ptr %%jmp, i32 1)
    unreachable
tj_nocol:
    call i32 (ptr, `+g.cSizeType()+`, ptr, ...) @snprintf(ptr @ll_test_last_panic, `+g.cSizeType()+` 65536, ptr %s, i32 %%fl, ptr %%fd, i64 %%line, i32 %%ml, ptr %%md)
    call void @ll_debug_panic(ptr @ll_test_last_panic)
    call void @longjmp(ptr %%jmp, i32 1)
    unreachable
fatal:
    %%in = call { ptr, ptr, ptr } @ll_panic_begin()
    %%in0 = extractvalue { ptr, ptr, ptr } %%in, 0
    %%in1 = extractvalue { ptr, ptr, ptr } %%in, 1
    %%in2 = extractvalue { ptr, ptr, ptr } %%in, 2
    %%err = call ptr @ll_rt_stderr()
    br i1 %%has_col, label %%fa_col, label %%fa_nocol
fa_col:
    call i32 (ptr, `+g.cSizeType()+`, ptr, ...) @snprintf(ptr @ll_test_last_panic, `+g.cSizeType()+` 65536, ptr `+panicColJmpFmt+`, i32 %%fl, ptr %%fd, i64 %%line, i64 %%col, i32 %%ml, ptr %%md)
    call void @ll_debug_panic(ptr @ll_test_last_panic)
    call i32 (ptr, ptr, ...) @fprintf(ptr %%err, ptr %s, ptr %%in0, ptr %%in1, ptr %%in2, i32 %%fl, ptr %%fd, i64 %%line, i64 %%col, i32 %%ml, ptr %%md)
    call void @_Exit(i32 1)
    unreachable
fa_nocol:
    call i32 (ptr, `+g.cSizeType()+`, ptr, ...) @snprintf(ptr @ll_test_last_panic, `+g.cSizeType()+` 65536, ptr `+panicNoColJmpFmt+`, i32 %%fl, ptr %%fd, i64 %%line, i32 %%ml, ptr %%md)
    call void @ll_debug_panic(ptr @ll_test_last_panic)
    call i32 (ptr, ptr, ...) @fprintf(ptr %%err, ptr %s, ptr %%in0, ptr %%in1, ptr %%in2, i32 %%fl, ptr %%fd, i64 %%line, i32 %%ml, ptr %%md)
    call void @_Exit(i32 1)
    unreachable
}

define internal void @ll_assert_p(i1 %%cond, ptr %%msg, ptr %%file, i64 %%line, i64 %%col) {
entry:
    br i1 %%cond, label %%ok, label %%fail
fail:
    call void @ll_panic_str_p(ptr %%msg, ptr %%file, i64 %%line, i64 %%col)
    unreachable
ok:
    ret void
}
`, emptySym, emptySym, emptySym, unkSym, unkSym,
		panicColJmpFmt, panicNoColJmpFmt, panicColErrFmt, panicNoColErrFmt)
}

func (g *llvmEmitter) emitArgsAndSyscallRuntime() {
	emptySym := g.internString("").symbol
	tgt := targetInfoForProg(g.prog)
	clockMono := 1 // Linux CLOCK_MONOTONIC
	if tgt.OS == "darwin" {
		clockMono = 6 // macOS CLOCK_MONOTONIC
	}

	fns := []string{"ll_os_argc", "ll_os_argv_cstr", "ll_test_monotonic_nanos"}
	for _, fn := range fns {
		g.funcSet[fn] = true
	}

	g.line(`define internal i64 @ll_os_argc() {
entry:
    %%c = load i32, ptr @ll_rt_argc, align 4
    %%res = sext i32 %%c to i64
    ret i64 %%res
}

define internal ptr @ll_os_argv_cstr(i64 %%idx) {
entry:
    %%c32 = load i32, ptr @ll_rt_argc, align 4
    %%argc = sext i32 %%c32 to i64
    %%c1 = icmp slt i64 %%idx, 0
    %%c2 = icmp sge i64 %%idx, %%argc
    %%bad = or i1 %%c1, %%c2
    br i1 %%bad, label %%ret_empty, label %%load_arg
ret_empty:
    ret ptr %s
load_arg:
    %%argv = load ptr, ptr @ll_rt_argv, align 8
    %%av_null = icmp eq ptr %%argv, null
    br i1 %%av_null, label %%ret_empty, label %%gep_arg
gep_arg:
    %%p = getelementptr inbounds ptr, ptr %%argv, i64 %%idx
    %%s = load ptr, ptr %%p, align 8
    %%s_null = icmp eq ptr %%s, null
    %%res = select i1 %%s_null, ptr %s, ptr %%s
    ret ptr %%res
}
`, emptySym, emptySym)
	if !tgt.IsUnix {
		g.raw("define internal i64 @ll_test_monotonic_nanos() {\nentry:\n    ret i64 0\n}\n")
	} else {
		g.line(`define internal i64 @ll_test_monotonic_nanos() {
entry:
    %%ts = alloca { i64, i64 }, align 8
    store { i64, i64 } zeroinitializer, ptr %%ts, align 8
    call i32 @clock_gettime(i32 %d, ptr %%ts)
    %%p_sec = getelementptr inbounds { i64, i64 }, ptr %%ts, i32 0, i32 0
    %%p_nsec = getelementptr inbounds { i64, i64 }, ptr %%ts, i32 0, i32 1
    %%sec = load i64, ptr %%p_sec, align 8
    %%nsec = load i64, ptr %%p_nsec, align 8
    %%sec_ns = mul i64 %%sec, 1000000000
    %%tot = add i64 %%sec_ns, %%nsec
    ret i64 %%tot
}
`, clockMono)
	}
	g.emitSyscall()
}

func (g *llvmEmitter) emitTLSRuntime() {
	tgt := targetInfoForProg(g.prog)
	fns := []string{
		"ll_tls_set_nosigpipe", "ll_tls_poll", "ll_tls_errno",
		"ll_tls_init", "ll_tls_available", "ll_tls_client_handshake",
		"ll_tls_send_all", "ll_tls_recv", "ll_tls_close",
		"ll_tls_server_ctx_new", "ll_tls_server_ctx_free", "ll_tls_server_handshake",
	}
	for _, fn := range fns {
		g.funcSet[fn] = true
	}
	if !tgt.IsUnix {
		g.raw(`define internal void @ll_tls_set_nosigpipe(i32 %fd) { ret void }
define internal i32 @ll_tls_poll(i32 %fd, i16 %events, i64 %timeout_ms) { ret i32 -1 }
define internal i32 @ll_tls_errno() { ret i32 0 }
define internal void @ll_tls_init() { ret void }
define internal i64 @ll_tls_available() { ret i64 0 }
define internal ptr @ll_tls_client_handshake(i64 %fd, ptr %hostname) { ret ptr null }
define internal i64 @ll_tls_send_all(ptr %raw_sess, ptr %buf, i64 %len) { ret i64 -1 }
define internal i64 @ll_tls_recv(ptr %raw_sess, ptr %buf, i64 %max_len, i64 %timeout_ms) { ret i64 -1 }
define internal void @ll_tls_close(ptr %raw_sess) { ret void }
define internal ptr @ll_tls_server_ctx_new(ptr %cert_pem, ptr %key_pem) { ret ptr null }
define internal void @ll_tls_server_ctx_free(ptr %raw_ctx) { ret void }
define internal ptr @ll_tls_server_handshake(ptr %raw_ctx, i64 %client_fd) { ret ptr null }
`)
		return
	}

	// SO_NOSIGPIPE exists only on Darwin/BSD (C11 guards it with #ifdef); elsewhere the
	// helper is a no-op, matching ll_tls_set_nosigpipe in runtime_h.go.
	nosigpipeBody := "    ret void"
	errnoFn := "__errno_location"
	if tgt.OS == "darwin" {
		nosigpipeBody = `    %opt = alloca i32, align 4
    store i32 1, ptr %opt, align 4
    call i32 @setsockopt(i32 %fd, i32 65535, i32 4130, ptr %opt, i32 4)
    ret void`
		errnoFn = "__error"
	}
	g.declareBuiltin("poll", "declare i32 @poll(ptr, i32, i32)")
	g.declareBuiltin(errnoFn, fmt.Sprintf("declare ptr @%s()", errnoFn))

	// Same candidates, in the same order, as the C11 runtime's ll_tls_init.
	libPaths := []string{
		"/opt/homebrew/opt/openssl@3/lib/libssl.dylib",
		"/opt/homebrew/opt/openssl/lib/libssl.dylib",
		"/usr/local/opt/openssl@3/lib/libssl.dylib",
		"/usr/local/opt/openssl/lib/libssl.dylib",
		"libssl.3.dylib",
		"libssl.dylib",
		"libssl.so.3",
		"libssl.so",
		"/usr/lib/x86_64-linux-gnu/libssl.so.3",
		"/usr/lib/aarch64-linux-gnu/libssl.so.3",
		"/usr/lib/libssl.so",
	}
	var candStores strings.Builder
	fmt.Fprintf(&candStores, "    %%%%cands = alloca [%d x ptr], align 8\n", len(libPaths))
	for i, lp := range libPaths {
		fmt.Fprintf(&candStores, "    %%%%cp%d = getelementptr inbounds ptr, ptr %%%%cands, i64 %d\n", i, i)
		fmt.Fprintf(&candStores, "    store ptr %s, ptr %%%%cp%d, align 8\n", g.internString(lp).symbol, i)
	}

	symInitSsl := g.internString("OPENSSL_init_ssl").symbol
	symTlsClient := g.internString("TLS_client_method").symbol
	symSsl23Client := g.internString("SSLv23_client_method").symbol
	symTlsServer := g.internString("TLS_server_method").symbol
	symSsl23Server := g.internString("SSLv23_server_method").symbol
	symCtxNew := g.internString("SSL_CTX_new").symbol
	symCtxFree := g.internString("SSL_CTX_free").symbol
	symCtxDefVerify := g.internString("SSL_CTX_set_default_verify_paths").symbol
	symCtxSetVerify := g.internString("SSL_CTX_set_verify").symbol
	symSslSet1Host := g.internString("SSL_set1_host").symbol
	symSslGetVerifyRes := g.internString("SSL_get_verify_result").symbol
	symCtxCert := g.internString("SSL_CTX_use_certificate_chain_file").symbol
	symCtxKey := g.internString("SSL_CTX_use_PrivateKey_file").symbol
	symSslNew := g.internString("SSL_new").symbol
	symSslFree := g.internString("SSL_free").symbol
	symSslSetFd := g.internString("SSL_set_fd").symbol
	symSslCtrl := g.internString("SSL_ctrl").symbol
	symSslConnect := g.internString("SSL_connect").symbol
	symSslAccept := g.internString("SSL_accept").symbol
	symSslRead := g.internString("SSL_read").symbol
	symSslWrite := g.internString("SSL_write").symbol
	symSslShutdown := g.internString("SSL_shutdown").symbol
	symSslGetError := g.internString("SSL_get_error").symbol
	symSslPending := g.internString("SSL_pending").symbol

	switch g.unitMode {
	case UnitPackage:
		g.raw(`@ll_tls_init_done = external global i32, align 4
@ll_tls_is_avail = external global i32, align 4
@ll_fn_OPENSSL_init_ssl = external global ptr, align 8
@ll_fn_TLS_client_method = external global ptr, align 8
@ll_fn_TLS_server_method = external global ptr, align 8
@ll_fn_SSL_CTX_new = external global ptr, align 8
@ll_fn_SSL_CTX_free = external global ptr, align 8
@ll_fn_SSL_CTX_set_default_verify_paths = external global ptr, align 8
@ll_fn_SSL_CTX_set_verify = external global ptr, align 8
@ll_fn_SSL_set1_host = external global ptr, align 8
@ll_fn_SSL_get_verify_result = external global ptr, align 8
@ll_fn_SSL_CTX_use_certificate_chain_file = external global ptr, align 8
@ll_fn_SSL_CTX_use_PrivateKey_file = external global ptr, align 8
@ll_fn_SSL_new = external global ptr, align 8
@ll_fn_SSL_free = external global ptr, align 8
@ll_fn_SSL_set_fd = external global ptr, align 8
@ll_fn_SSL_ctrl = external global ptr, align 8
@ll_fn_SSL_connect = external global ptr, align 8
@ll_fn_SSL_accept = external global ptr, align 8
@ll_fn_SSL_read = external global ptr, align 8
@ll_fn_SSL_write = external global ptr, align 8
@ll_fn_SSL_shutdown = external global ptr, align 8
@ll_fn_SSL_get_error = external global ptr, align 8
@ll_fn_SSL_pending = external global ptr, align 8
`)
	case UnitLinkMain:
		g.raw(`@ll_tls_init_done = global i32 0, align 4
@ll_tls_is_avail = global i32 0, align 4
@ll_fn_OPENSSL_init_ssl = global ptr null, align 8
@ll_fn_TLS_client_method = global ptr null, align 8
@ll_fn_TLS_server_method = global ptr null, align 8
@ll_fn_SSL_CTX_new = global ptr null, align 8
@ll_fn_SSL_CTX_free = global ptr null, align 8
@ll_fn_SSL_CTX_set_default_verify_paths = global ptr null, align 8
@ll_fn_SSL_CTX_set_verify = global ptr null, align 8
@ll_fn_SSL_set1_host = global ptr null, align 8
@ll_fn_SSL_get_verify_result = global ptr null, align 8
@ll_fn_SSL_CTX_use_certificate_chain_file = global ptr null, align 8
@ll_fn_SSL_CTX_use_PrivateKey_file = global ptr null, align 8
@ll_fn_SSL_new = global ptr null, align 8
@ll_fn_SSL_free = global ptr null, align 8
@ll_fn_SSL_set_fd = global ptr null, align 8
@ll_fn_SSL_ctrl = global ptr null, align 8
@ll_fn_SSL_connect = global ptr null, align 8
@ll_fn_SSL_accept = global ptr null, align 8
@ll_fn_SSL_read = global ptr null, align 8
@ll_fn_SSL_write = global ptr null, align 8
@ll_fn_SSL_shutdown = global ptr null, align 8
@ll_fn_SSL_get_error = global ptr null, align 8
@ll_fn_SSL_pending = global ptr null, align 8
`)
	default:
		g.raw(`@ll_tls_init_done = internal global i32 0, align 4
@ll_tls_is_avail = internal global i32 0, align 4
@ll_fn_OPENSSL_init_ssl = internal global ptr null, align 8
@ll_fn_TLS_client_method = internal global ptr null, align 8
@ll_fn_TLS_server_method = internal global ptr null, align 8
@ll_fn_SSL_CTX_new = internal global ptr null, align 8
@ll_fn_SSL_CTX_free = internal global ptr null, align 8
@ll_fn_SSL_CTX_set_default_verify_paths = internal global ptr null, align 8
@ll_fn_SSL_CTX_set_verify = internal global ptr null, align 8
@ll_fn_SSL_set1_host = internal global ptr null, align 8
@ll_fn_SSL_get_verify_result = internal global ptr null, align 8
@ll_fn_SSL_CTX_use_certificate_chain_file = internal global ptr null, align 8
@ll_fn_SSL_CTX_use_PrivateKey_file = internal global ptr null, align 8
@ll_fn_SSL_new = internal global ptr null, align 8
@ll_fn_SSL_free = internal global ptr null, align 8
@ll_fn_SSL_set_fd = internal global ptr null, align 8
@ll_fn_SSL_ctrl = internal global ptr null, align 8
@ll_fn_SSL_connect = internal global ptr null, align 8
@ll_fn_SSL_accept = internal global ptr null, align 8
@ll_fn_SSL_read = internal global ptr null, align 8
@ll_fn_SSL_write = internal global ptr null, align 8
@ll_fn_SSL_shutdown = internal global ptr null, align 8
@ll_fn_SSL_get_error = internal global ptr null, align 8
@ll_fn_SSL_pending = internal global ptr null, align 8
`)
	}
	g.raw(fmt.Sprintf(`define internal void @ll_tls_set_nosigpipe(i32 %%fd) {
entry:
%s
}

define internal i32 @ll_tls_poll(i32 %%fd, i16 %%events, i64 %%timeout_ms) {
entry:
    %%pfd = alloca { i32, i16, i16 }, align 4
    %%p_fd = getelementptr inbounds { i32, i16, i16 }, ptr %%pfd, i32 0, i32 0
    %%p_ev = getelementptr inbounds { i32, i16, i16 }, ptr %%pfd, i32 0, i32 1
    %%p_rev = getelementptr inbounds { i32, i16, i16 }, ptr %%pfd, i32 0, i32 2
    store i32 %%fd, ptr %%p_fd, align 4
    store i16 %%events, ptr %%p_ev, align 4
    ; A negative timeout blocks; larger than INT_MAX is clamped instead of truncated.
    %%neg = icmp slt i64 %%timeout_ms, 0
    %%big = icmp sgt i64 %%timeout_ms, 2147483647
    %%t_c = select i1 %%big, i64 2147483647, i64 %%timeout_ms
    %%t_n = select i1 %%neg, i64 -1, i64 %%t_c
    %%t32 = trunc i64 %%t_n to i32
    br label %%again
again:
    store i16 0, ptr %%p_rev, align 2
    %%rc = call i32 @poll(ptr %%pfd, i32 1, i32 %%t32)
    %%rc_neg = icmp slt i32 %%rc, 0
    br i1 %%rc_neg, label %%chk_intr, label %%chk_rev
chk_intr:
    %%en = call i32 @ll_tls_errno()
    %%intr = icmp eq i32 %%en, 4
    br i1 %%intr, label %%again, label %%fail
chk_rev:
    %%rc_pos = icmp sgt i32 %%rc, 0
    br i1 %%rc_pos, label %%rev, label %%done
rev:
    ; POLLERR (0x8) or POLLNVAL (0x20) on the socket is an error, not readiness.
    %%rv = load i16, ptr %%p_rev, align 2
    %%rv_bad = and i16 %%rv, 40
    %%is_bad = icmp ne i16 %%rv_bad, 0
    br i1 %%is_bad, label %%fail, label %%done
done:
    ret i32 %%rc
fail:
    ret i32 -1
}

define internal i32 @ll_tls_errno() {
entry:
    %%p = call ptr @%s()
    %%e = load i32, ptr %%p, align 4
    ret i32 %%e
}
`, nosigpipeBody, errnoFn))
	g.line(`define internal void @ll_tls_init() {
entry:
    ; 0: not tried, 1: a thread is loading it, 2: done.
    %%claim = cmpxchg ptr @ll_tls_init_done, i32 0, i32 1 acquire acquire, align 4
    %%claimed = extractvalue { i32, i1 } %%claim, 1
    br i1 %%claimed, label %%start, label %%wait
wait:
    %%state = load atomic i32, ptr @ll_tls_init_done acquire, align 4
    %%loaded = icmp eq i32 %%state, 2
    br i1 %%loaded, label %%ret, label %%yield
yield:
    call void @ll_rt_thread_yield()
    br label %%wait
finish:
    store atomic i32 2, ptr @ll_tls_init_done release, align 4
    br label %%ret
ret:
    ret void
start:
` + candStores.String() + `    %%idx = alloca i64, align 8
    store i64 0, ptr %%idx, align 8
    br label %%loop
loop:
    %%i = load i64, ptr %%idx, align 8
    %%more = icmp slt i64 %%i, ` + fmt.Sprint(len(libPaths)) + `
    br i1 %%more, label %%try_dl, label %%finish
try_dl:
    %%cp = getelementptr inbounds ptr, ptr %%cands, i64 %%i
    %%cname = load ptr, ptr %%cp, align 8
    %%lib = call ptr @dlopen(ptr %%cname, i32 2)
    %%ni = add i64 %%i, 1
    store i64 %%ni, ptr %%idx, align 8
    %%lib_null = icmp eq ptr %%lib, null
    br i1 %%lib_null, label %%loop, label %%load_syms
load_syms:
    %%f_init = call ptr @dlsym(ptr %%lib, ptr %s)
    %%f_cm1 = call ptr @dlsym(ptr %%lib, ptr %s)
    %%cm1_null = icmp eq ptr %%f_cm1, null
    %%f_cm2 = call ptr @dlsym(ptr %%lib, ptr %s)
    %%f_cm = select i1 %%cm1_null, ptr %%f_cm2, ptr %%f_cm1
    %%f_sm1 = call ptr @dlsym(ptr %%lib, ptr %s)
    %%sm1_null = icmp eq ptr %%f_sm1, null
    %%f_sm2 = call ptr @dlsym(ptr %%lib, ptr %s)
    %%f_sm = select i1 %%sm1_null, ptr %%f_sm2, ptr %%f_sm1
    %%f_cn = call ptr @dlsym(ptr %%lib, ptr %s)
    %%f_cf = call ptr @dlsym(ptr %%lib, ptr %s)
    %%f_cv = call ptr @dlsym(ptr %%lib, ptr %s)
    %%f_csv = call ptr @dlsym(ptr %%lib, ptr %s)
    %%f_s1h = call ptr @dlsym(ptr %%lib, ptr %s)
    %%f_gvr = call ptr @dlsym(ptr %%lib, ptr %s)
    %%f_cc = call ptr @dlsym(ptr %%lib, ptr %s)
    %%f_ck = call ptr @dlsym(ptr %%lib, ptr %s)
    %%f_sn = call ptr @dlsym(ptr %%lib, ptr %s)
    %%f_sf = call ptr @dlsym(ptr %%lib, ptr %s)
    %%f_sfd = call ptr @dlsym(ptr %%lib, ptr %s)
    %%f_sc = call ptr @dlsym(ptr %%lib, ptr %s)
    %%f_conn = call ptr @dlsym(ptr %%lib, ptr %s)
    %%f_acc = call ptr @dlsym(ptr %%lib, ptr %s)
    %%f_rd = call ptr @dlsym(ptr %%lib, ptr %s)
    %%f_wr = call ptr @dlsym(ptr %%lib, ptr %s)
    %%f_sh = call ptr @dlsym(ptr %%lib, ptr %s)
    %%f_ge = call ptr @dlsym(ptr %%lib, ptr %s)
    %%f_pd = call ptr @dlsym(ptr %%lib, ptr %s)
    %%has_cm = icmp ne ptr %%f_cm, null
    %%has_cn = icmp ne ptr %%f_cn, null
    %%has_cf = icmp ne ptr %%f_cf, null
    %%has_sn = icmp ne ptr %%f_sn, null
    %%has_sf = icmp ne ptr %%f_sf, null
    %%has_sfd = icmp ne ptr %%f_sfd, null
    %%has_conn = icmp ne ptr %%f_conn, null
    %%has_rd = icmp ne ptr %%f_rd, null
    %%has_wr = icmp ne ptr %%f_wr, null
    %%has_csv = icmp ne ptr %%f_csv, null
    %%has_s1h = icmp ne ptr %%f_s1h, null
    %%has_gvr = icmp ne ptr %%f_gvr, null
    %%has_ge = icmp ne ptr %%f_ge, null
    %%has_pd = icmp ne ptr %%f_pd, null
    %%a1 = and i1 %%has_cm, %%has_cn
    %%a2 = and i1 %%has_cf, %%has_sn
    %%a3 = and i1 %%has_sf, %%has_sfd
    %%a4 = and i1 %%has_conn, %%has_rd
    %%a5 = and i1 %%a1, %%a2
    %%a6 = and i1 %%a3, %%a4
    %%a7 = and i1 %%a5, %%a6
    %%a8 = and i1 %%a7, %%has_wr
    %%a9 = and i1 %%has_csv, %%has_s1h
    %%a10 = and i1 %%a8, %%a9
    %%a11 = and i1 %%a10, %%has_gvr
    %%a12 = and i1 %%has_ge, %%has_pd
    %%all_ok = and i1 %%a11, %%a12
    br i1 %%all_ok, label %%mark_avail, label %%fail_close
fail_close:
    ; An older libssl missing a symbol: try the next candidate.
    call i32 @dlclose(ptr %%lib)
    br label %%loop
mark_avail:
    store ptr %%f_init, ptr @ll_fn_OPENSSL_init_ssl, align 8
    store ptr %%f_cm, ptr @ll_fn_TLS_client_method, align 8
    store ptr %%f_sm, ptr @ll_fn_TLS_server_method, align 8
    store ptr %%f_cn, ptr @ll_fn_SSL_CTX_new, align 8
    store ptr %%f_cf, ptr @ll_fn_SSL_CTX_free, align 8
    store ptr %%f_cv, ptr @ll_fn_SSL_CTX_set_default_verify_paths, align 8
    store ptr %%f_csv, ptr @ll_fn_SSL_CTX_set_verify, align 8
    store ptr %%f_s1h, ptr @ll_fn_SSL_set1_host, align 8
    store ptr %%f_gvr, ptr @ll_fn_SSL_get_verify_result, align 8
    store ptr %%f_cc, ptr @ll_fn_SSL_CTX_use_certificate_chain_file, align 8
    store ptr %%f_ck, ptr @ll_fn_SSL_CTX_use_PrivateKey_file, align 8
    store ptr %%f_sn, ptr @ll_fn_SSL_new, align 8
    store ptr %%f_sf, ptr @ll_fn_SSL_free, align 8
    store ptr %%f_sfd, ptr @ll_fn_SSL_set_fd, align 8
    store ptr %%f_sc, ptr @ll_fn_SSL_ctrl, align 8
    store ptr %%f_conn, ptr @ll_fn_SSL_connect, align 8
    store ptr %%f_acc, ptr @ll_fn_SSL_accept, align 8
    store ptr %%f_rd, ptr @ll_fn_SSL_read, align 8
    store ptr %%f_wr, ptr @ll_fn_SSL_write, align 8
    store ptr %%f_sh, ptr @ll_fn_SSL_shutdown, align 8
    store ptr %%f_ge, ptr @ll_fn_SSL_get_error, align 8
    store ptr %%f_pd, ptr @ll_fn_SSL_pending, align 8
    %%has_init = icmp ne ptr %%f_init, null
    br i1 %%has_init, label %%call_init, label %%set_flag
call_init:
    call i32 %%f_init(i64 0, ptr null)
    br label %%set_flag
set_flag:
    store i32 1, ptr @ll_tls_is_avail, align 4
    br label %%finish
}

define internal i64 @ll_tls_available() {
entry:
    call void @ll_tls_init()
    %%av = load i32, ptr @ll_tls_is_avail, align 4
    %%res = sext i32 %%av to i64
    ret i64 %%res
}

define internal ptr @ll_tls_client_handshake(i64 %%fd, ptr %%hostname) {
entry:
    call void @ll_tls_init()
    %%av = load i32, ptr @ll_tls_is_avail, align 4
    %%c1 = icmp eq i32 %%av, 0
    %%c2 = icmp slt i64 %%fd, 0
    %%bad = or i1 %%c1, %%c2
    br i1 %%bad, label %%ret_null, label %%create_ctx
ret_null:
    ret ptr null
create_ctx:
    %%fd_ns = trunc i64 %%fd to i32
    call void @ll_tls_set_nosigpipe(i32 %%fd_ns)
    %%fn_cm = load ptr, ptr @ll_fn_TLS_client_method, align 8
    %%meth = call ptr %%fn_cm()
    %%m_null = icmp eq ptr %%meth, null
    br i1 %%m_null, label %%ret_null, label %%new_ctx
new_ctx:
    %%fn_cn = load ptr, ptr @ll_fn_SSL_CTX_new, align 8
    %%ctx = call ptr %%fn_cn(ptr %%meth)
    %%ctx_null = icmp eq ptr %%ctx, null
    br i1 %%ctx_null, label %%ret_null, label %%verify_paths
verify_paths:
    %%fn_cv = load ptr, ptr @ll_fn_SSL_CTX_set_default_verify_paths, align 8
    %%has_cv = icmp ne ptr %%fn_cv, null
    br i1 %%has_cv, label %%call_cv, label %%verify_peer
call_cv:
    call i32 %%fn_cv(ptr %%ctx)
    br label %%verify_peer
verify_peer:
    %%fn_csv = load ptr, ptr @ll_fn_SSL_CTX_set_verify, align 8
    %%has_csv = icmp ne ptr %%fn_csv, null
    br i1 %%has_csv, label %%call_csv, label %%new_ssl
call_csv:
    call void %%fn_csv(ptr %%ctx, i32 1, ptr null)
    br label %%new_ssl
new_ssl:
    %%fn_sn = load ptr, ptr @ll_fn_SSL_new, align 8
    %%ssl = call ptr %%fn_sn(ptr %%ctx)
    %%ssl_null = icmp eq ptr %%ssl, null
    br i1 %%ssl_null, label %%free_ctx_err, label %%set_fd
free_ctx_err:
    %%fn_cf0 = load ptr, ptr @ll_fn_SSL_CTX_free, align 8
    call void %%fn_cf0(ptr %%ctx)
    ret ptr null
set_fd:
    %%fd32 = trunc i64 %%fd to i32
    %%fn_sfd = load ptr, ptr @ll_fn_SSL_set_fd, align 8
    %%sfd_rc = call i32 %%fn_sfd(ptr %%ssl, i32 %%fd32)
    %%sfd_ok = icmp eq i32 %%sfd_rc, 1
    br i1 %%sfd_ok, label %%after_sfd, label %%conn_err
after_sfd:
    %%fn_sc = load ptr, ptr @ll_fn_SSL_ctrl, align 8
    %%has_sc = icmp ne ptr %%fn_sc, null
    %%has_host = icmp ne ptr %%hostname, null
    %%do_sni = and i1 %%has_sc, %%has_host
    br i1 %%do_sni, label %%chk_host_nonempty, label %%do_conn
chk_host_nonempty:
    %%hc0 = load i8, ptr %%hostname, align 1
    %%h_nonempty = icmp ne i8 %%hc0, 0
    br i1 %%h_nonempty, label %%call_sni, label %%do_conn
call_sni:
    call i64 %%fn_sc(ptr %%ssl, i32 55, i64 0, ptr %%hostname)
    %%fn_s1h = load ptr, ptr @ll_fn_SSL_set1_host, align 8
    %%has_s1h = icmp ne ptr %%fn_s1h, null
    br i1 %%has_s1h, label %%call_s1h, label %%do_conn
call_s1h:
    %%s1h_ok = call i32 %%fn_s1h(ptr %%ssl, ptr %%hostname)
    %%s1h_valid = icmp eq i32 %%s1h_ok, 1
    br i1 %%s1h_valid, label %%do_conn, label %%conn_err
do_conn:
    %%fn_conn = load ptr, ptr @ll_fn_SSL_connect, align 8
    %%rc = call i32 %%fn_conn(ptr %%ssl)
    %%ok = icmp eq i32 %%rc, 1
    br i1 %%ok, label %%chk_verify, label %%conn_err
chk_verify:
    %%fn_gvr = load ptr, ptr @ll_fn_SSL_get_verify_result, align 8
    %%has_gvr = icmp ne ptr %%fn_gvr, null
    br i1 %%has_gvr, label %%call_gvr, label %%conn_err
call_gvr:
    %%vr = call i64 %%fn_gvr(ptr %%ssl)
    %%vr_ok = icmp eq i64 %%vr, 0
    br i1 %%vr_ok, label %%alloc_sess, label %%conn_err
conn_err:
    %%fn_sf0 = load ptr, ptr @ll_fn_SSL_free, align 8
    %%fn_cf1 = load ptr, ptr @ll_fn_SSL_CTX_free, align 8
    call void %%fn_sf0(ptr %%ssl)
    call void %%fn_cf1(ptr %%ctx)
    ret ptr null
alloc_sess:
    %%sess = call ptr @ll_alloc(i64 24)
    %%p_ssl = getelementptr inbounds { ptr, ptr, i32 }, ptr %%sess, i32 0, i32 0
    %%p_ctx = getelementptr inbounds { ptr, ptr, i32 }, ptr %%sess, i32 0, i32 1
    %%p_fd = getelementptr inbounds { ptr, ptr, i32 }, ptr %%sess, i32 0, i32 2
    store ptr %%ssl, ptr %%p_ssl, align 8
    store ptr %%ctx, ptr %%p_ctx, align 8
    store i32 %%fd32, ptr %%p_fd, align 8
    ret ptr %%sess
}

define internal i64 @ll_tls_send_all(ptr %%raw_sess, ptr %%buf, i64 %%len) {
entry:
    %%sent = alloca i64, align 8
    %%is_null = icmp eq ptr %%raw_sess, null
    br i1 %%is_null, label %%ret_err, label %%chk_ssl
ret_err:
    ret i64 -1
chk_ssl:
    %%p_ssl = getelementptr inbounds { ptr, ptr, i32 }, ptr %%raw_sess, i32 0, i32 0
    %%p_fd = getelementptr inbounds { ptr, ptr, i32 }, ptr %%raw_sess, i32 0, i32 2
    %%ssl = load ptr, ptr %%p_ssl, align 8
    %%fd32 = load i32, ptr %%p_fd, align 8
    %%ssl_null = icmp eq ptr %%ssl, null
    br i1 %%ssl_null, label %%ret_err, label %%chk_neg
chk_neg:
    %%neg = icmp slt i64 %%len, 0
    br i1 %%neg, label %%ret_err, label %%chk_len
chk_len:
    %%empty = icmp eq i64 %%len, 0
    br i1 %%empty, label %%ret_ok, label %%chk_buf
ret_ok:
    ret i64 0
chk_buf:
    %%b_null = icmp eq ptr %%buf, null
    br i1 %%b_null, label %%ret_err, label %%loop_init
loop_init:
    store i64 0, ptr %%sent, align 8
    %%fn_wr = load ptr, ptr @ll_fn_SSL_write, align 8
    %%fn_ge = load ptr, ptr @ll_fn_SSL_get_error, align 8
    br label %%loop_cond
loop_cond:
    %%s = load i64, ptr %%sent, align 8
    %%more = icmp slt i64 %%s, %%len
    br i1 %%more, label %%loop_body, label %%ret_ok
loop_body:
    %%rem = sub i64 %%len, %%s
    %%gt_max = icmp sgt i64 %%rem, 1073741824
    %%chunk64 = select i1 %%gt_max, i64 1073741824, i64 %%rem
    %%chunk32 = trunc i64 %%chunk64 to i32
    %%ptr_cur = getelementptr inbounds i8, ptr %%buf, i64 %%s
    %%n32 = call i32 %%fn_wr(ptr %%ssl, ptr %%ptr_cur, i32 %%chunk32)
    %%ok = icmp sgt i32 %%n32, 0
    br i1 %%ok, label %%advance, label %%chk_err
chk_err:
    %%err = call i32 %%fn_ge(ptr %%ssl, i32 %%n32)
    %%w_rd = icmp eq i32 %%err, 2
    %%w_wr = icmp eq i32 %%err, 3
    %%retry = or i1 %%w_rd, %%w_wr
    br i1 %%retry, label %%wait, label %%ret_err
wait:
    ; No progress for 5s, or a poll error, fails the send instead of spinning.
    %%ev = select i1 %%w_rd, i16 1, i16 4
    %%pr = call i32 @ll_tls_poll(i32 %%fd32, i16 %%ev, i64 5000)
    %%pr_ok = icmp sgt i32 %%pr, 0
    br i1 %%pr_ok, label %%loop_cond, label %%ret_err
advance:
    %%n64 = sext i32 %%n32 to i64
    %%ns = add i64 %%s, %%n64
    store i64 %%ns, ptr %%sent, align 8
    br label %%loop_cond
}

define internal i64 @ll_tls_recv(ptr %%raw_sess, ptr %%buf, i64 %%max_len, i64 %%timeout_ms) {
entry:
    %%c1 = icmp eq ptr %%raw_sess, null
    %%c2 = icmp eq ptr %%buf, null
    %%c3 = icmp sle i64 %%max_len, 0
    %%b1 = or i1 %%c1, %%c2
    %%bad = or i1 %%b1, %%c3
    br i1 %%bad, label %%ret_err, label %%load_sess
ret_err:
    ret i64 -1
ret_tmo:
    ret i64 -2
ret_eof:
    ret i64 0
load_sess:
    %%p_ssl = getelementptr inbounds { ptr, ptr, i32 }, ptr %%raw_sess, i32 0, i32 0
    %%p_fd = getelementptr inbounds { ptr, ptr, i32 }, ptr %%raw_sess, i32 0, i32 2
    %%ssl = load ptr, ptr %%p_ssl, align 8
    %%fd32 = load i32, ptr %%p_fd, align 8
    %%fn_rd = load ptr, ptr @ll_fn_SSL_read, align 8
    %%fn_ge = load ptr, ptr @ll_fn_SSL_get_error, align 8
    %%gt_max = icmp sgt i64 %%max_len, 1073741824
    %%lim64 = select i1 %%gt_max, i64 1073741824, i64 %%max_len
    %%lim32 = trunc i64 %%lim64 to i32
    %%has_tmo = icmp sge i64 %%timeout_ms, 0
    %%ssl_null = icmp eq ptr %%ssl, null
    br i1 %%ssl_null, label %%ret_err, label %%chk_tmo
chk_tmo:
    br i1 %%has_tmo, label %%chk_pend, label %%do_read
chk_pend:
    %%fn_pd = load ptr, ptr @ll_fn_SSL_pending, align 8
    %%pend = call i32 %%fn_pd(ptr %%ssl)
    %%no_pend = icmp eq i32 %%pend, 0
    br i1 %%no_pend, label %%wait0, label %%do_read
wait0:
    %%w0 = call i32 @ll_tls_poll(i32 %%fd32, i16 1, i64 %%timeout_ms)
    %%w0_to = icmp eq i32 %%w0, 0
    br i1 %%w0_to, label %%ret_tmo, label %%w0_chk
w0_chk:
    %%w0_neg = icmp slt i32 %%w0, 0
    br i1 %%w0_neg, label %%ret_err, label %%do_read
do_read:
    %%n32 = call i32 %%fn_rd(ptr %%ssl, ptr %%buf, i32 %%lim32)
    %%pos = icmp sgt i32 %%n32, 0
    br i1 %%pos, label %%ret_n, label %%chk_err
ret_n:
    %%n64 = sext i32 %%n32 to i64
    ret i64 %%n64
chk_err:
    %%err = call i32 %%fn_ge(ptr %%ssl, i32 %%n32)
    %%is_zr = icmp eq i32 %%err, 6
    %%is_sys = icmp eq i32 %%err, 5
    %%n_zero = icmp eq i32 %%n32, 0
    %%sys_eof = and i1 %%is_sys, %%n_zero
    %%eof = or i1 %%is_zr, %%sys_eof
    br i1 %%eof, label %%ret_eof, label %%chk_want
chk_want:
    ; WANT_READ waits for input, WANT_WRITE (renegotiation) for output; a negative
    ; timeout blocks in poll rather than spinning on SSL_read.
    %%is_wr = icmp eq i32 %%err, 2
    %%is_ww = icmp eq i32 %%err, 3
    %%is_want = or i1 %%is_wr, %%is_ww
    br i1 %%is_want, label %%wait1, label %%chk_intr
wait1:
    %%w1_ev = select i1 %%is_wr, i16 1, i16 4
    %%w1 = call i32 @ll_tls_poll(i32 %%fd32, i16 %%w1_ev, i64 %%timeout_ms)
    %%w1_to = icmp eq i32 %%w1, 0
    br i1 %%w1_to, label %%ret_tmo, label %%w1_chk
w1_chk:
    %%w1_neg = icmp slt i32 %%w1, 0
    br i1 %%w1_neg, label %%ret_err, label %%do_read
chk_intr:
    br i1 %%is_sys, label %%chk_errno, label %%ret_err
chk_errno:
    %%en = call i32 @ll_tls_errno()
    %%intr = icmp eq i32 %%en, 4
    br i1 %%intr, label %%do_read, label %%ret_err
}

define internal void @ll_tls_close(ptr %%raw_sess) {
entry:
    %%is_null = icmp eq ptr %%raw_sess, null
    br i1 %%is_null, label %%done, label %%cleanup
cleanup:
    %%p_ssl = getelementptr inbounds { ptr, ptr, i32 }, ptr %%raw_sess, i32 0, i32 0
    %%p_ctx = getelementptr inbounds { ptr, ptr, i32 }, ptr %%raw_sess, i32 0, i32 1
    %%ssl = load ptr, ptr %%p_ssl, align 8
    %%ctx = load ptr, ptr %%p_ctx, align 8
    %%has_ssl = icmp ne ptr %%ssl, null
    br i1 %%has_ssl, label %%free_ssl, label %%chk_ctx
free_ssl:
    %%fn_sh = load ptr, ptr @ll_fn_SSL_shutdown, align 8
    %%has_sh = icmp ne ptr %%fn_sh, null
    br i1 %%has_sh, label %%call_sh, label %%do_sf
call_sh:
    call i32 %%fn_sh(ptr %%ssl)
    br label %%do_sf
do_sf:
    %%fn_sf = load ptr, ptr @ll_fn_SSL_free, align 8
    call void %%fn_sf(ptr %%ssl)
    store ptr null, ptr %%p_ssl, align 8
    br label %%chk_ctx
chk_ctx:
    %%has_ctx = icmp ne ptr %%ctx, null
    br i1 %%has_ctx, label %%free_ctx, label %%free_struct
free_ctx:
    %%fn_cf = load ptr, ptr @ll_fn_SSL_CTX_free, align 8
    call void %%fn_cf(ptr %%ctx)
    store ptr null, ptr %%p_ctx, align 8
    br label %%free_struct
free_struct:
    call void @ll_free(ptr %%raw_sess)
    br label %%done
done:
    ret void
}

define internal ptr @ll_tls_server_ctx_new(ptr %%cert_pem, ptr %%key_pem) {
entry:
    call void @ll_tls_init()
    %%av = load i32, ptr @ll_tls_is_avail, align 4
    %%c1 = icmp eq i32 %%av, 0
    %%c2 = icmp eq ptr %%cert_pem, null
    %%c3 = icmp eq ptr %%key_pem, null
    %%b1 = or i1 %%c1, %%c2
    %%bad = or i1 %%b1, %%c3
    br i1 %%bad, label %%ret_null, label %%chk_fns
ret_null:
    ret ptr null
chk_fns:
    %%fn_sm = load ptr, ptr @ll_fn_TLS_server_method, align 8
    %%fn_cc = load ptr, ptr @ll_fn_SSL_CTX_use_certificate_chain_file, align 8
    %%fn_ck = load ptr, ptr @ll_fn_SSL_CTX_use_PrivateKey_file, align 8
    %%h1 = icmp eq ptr %%fn_sm, null
    %%h2 = icmp eq ptr %%fn_cc, null
    %%h3 = icmp eq ptr %%fn_ck, null
    %%hb1 = or i1 %%h1, %%h2
    %%hbad = or i1 %%hb1, %%h3
    br i1 %%hbad, label %%ret_null, label %%create_ctx
create_ctx:
    %%meth = call ptr %%fn_sm()
    %%m_null = icmp eq ptr %%meth, null
    br i1 %%m_null, label %%ret_null, label %%new_ctx
new_ctx:
    %%fn_cn = load ptr, ptr @ll_fn_SSL_CTX_new, align 8
    %%ctx = call ptr %%fn_cn(ptr %%meth)
    %%ctx_null = icmp eq ptr %%ctx, null
    br i1 %%ctx_null, label %%ret_null, label %%load_cert
load_cert:
    %%rc1 = call i32 %%fn_cc(ptr %%ctx, ptr %%cert_pem)
    %%ok1 = icmp eq i32 %%rc1, 1
    br i1 %%ok1, label %%load_key, label %%err_ctx
load_key:
    %%rc2 = call i32 %%fn_ck(ptr %%ctx, ptr %%key_pem, i32 1)
    %%ok2 = icmp eq i32 %%rc2, 1
    br i1 %%ok2, label %%done, label %%err_ctx
err_ctx:
    %%fn_cf = load ptr, ptr @ll_fn_SSL_CTX_free, align 8
    call void %%fn_cf(ptr %%ctx)
    ret ptr null
done:
    ret ptr %%ctx
}

define internal void @ll_tls_server_ctx_free(ptr %%raw_ctx) {
entry:
    %%is_null = icmp eq ptr %%raw_ctx, null
    br i1 %%is_null, label %%done, label %%do_free
do_free:
    %%fn_cf = load ptr, ptr @ll_fn_SSL_CTX_free, align 8
    %%has_cf = icmp ne ptr %%fn_cf, null
    br i1 %%has_cf, label %%call_cf, label %%done
call_cf:
    call void %%fn_cf(ptr %%raw_ctx)
    br label %%done
done:
    ret void
}

define internal ptr @ll_tls_server_handshake(ptr %%raw_ctx, i64 %%client_fd) {
entry:
    call void @ll_tls_init()
    %%av = load i32, ptr @ll_tls_is_avail, align 4
    %%fn_acc = load ptr, ptr @ll_fn_SSL_accept, align 8
    %%c1 = icmp eq i32 %%av, 0
    %%c2 = icmp eq ptr %%raw_ctx, null
    %%c3 = icmp slt i64 %%client_fd, 0
    %%c4 = icmp eq ptr %%fn_acc, null
    %%b1 = or i1 %%c1, %%c2
    %%b2 = or i1 %%c3, %%c4
    %%bad = or i1 %%b1, %%b2
    br i1 %%bad, label %%ret_null, label %%new_ssl
ret_null:
    ret ptr null
new_ssl:
    %%fn_sn = load ptr, ptr @ll_fn_SSL_new, align 8
    %%ssl = call ptr %%fn_sn(ptr %%raw_ctx)
    %%ssl_null = icmp eq ptr %%ssl, null
    br i1 %%ssl_null, label %%ret_null, label %%do_acc
do_acc:
    %%fd32 = trunc i64 %%client_fd to i32
    call void @ll_tls_set_nosigpipe(i32 %%fd32)
    %%fn_sfd = load ptr, ptr @ll_fn_SSL_set_fd, align 8
    %%sfd_rc = call i32 %%fn_sfd(ptr %%ssl, i32 %%fd32)
    %%sfd_ok = icmp eq i32 %%sfd_rc, 1
    br i1 %%sfd_ok, label %%call_acc, label %%err_ssl
call_acc:
    %%rc = call i32 %%fn_acc(ptr %%ssl)
    %%ok = icmp eq i32 %%rc, 1
    br i1 %%ok, label %%alloc_sess, label %%err_ssl
err_ssl:
    %%fn_sf = load ptr, ptr @ll_fn_SSL_free, align 8
    call void %%fn_sf(ptr %%ssl)
    ret ptr null
alloc_sess:
    %%sess = call ptr @ll_alloc(i64 24)
    %%p_ssl = getelementptr inbounds { ptr, ptr, i32 }, ptr %%sess, i32 0, i32 0
    %%p_ctx = getelementptr inbounds { ptr, ptr, i32 }, ptr %%sess, i32 0, i32 1
    %%p_fd = getelementptr inbounds { ptr, ptr, i32 }, ptr %%sess, i32 0, i32 2
    store ptr %%ssl, ptr %%p_ssl, align 8
    store ptr null, ptr %%p_ctx, align 8
    store i32 %%fd32, ptr %%p_fd, align 8
    ret ptr %%sess
}
`,
		symInitSsl, symTlsClient, symSsl23Client, symTlsServer, symSsl23Server,
		symCtxNew, symCtxFree, symCtxDefVerify, symCtxSetVerify, symSslSet1Host, symSslGetVerifyRes, symCtxCert, symCtxKey,
		symSslNew, symSslFree, symSslSetFd, symSslCtrl, symSslConnect,
		symSslAccept, symSslRead, symSslWrite, symSslShutdown, symSslGetError, symSslPending)
}

func (g *llvmEmitter) emitTestHarnessRuntime() {
	runFmt := g.internString("=== RUN   %s\n").symbol
	passFmt := g.internString("--- PASS: %s (%lld\xc2\xb5s, 0 leaks)\n").symbol
	leakFmt := g.internString("--- FAIL: %s (leaked %lld heap allocation(s))\n").symbol
	failMultiHeaderFmt := g.internString("--- FAIL: %s\n").symbol
	indentLineFmt := g.internString("    %.*s\n").symbol
	emptyLineFmt := g.internString("\n").symbol
	failSingleFmt := g.internString("--- FAIL: %s (%s)\n").symbol
	summaryFmt := g.internString("\nTest results: %d passed, %d failed (total %d)\n").symbol

	g.funcSet["ll_print_indented_panic"] = true
	g.funcSet["ll_run_test_case"] = true
	g.funcSet["ll_report_test_summary"] = true

	lenNlIR := `    %%nl_i = ptrtoint ptr %%nl to i64
    %%p_i = ptrtoint ptr %%p to i64
    %%len1 = sub i64 %%nl_i, %%p_i`
	lenEndIR := `    %%len2 = call i64 @strlen(ptr %%p)`
	if targetInfoForProg(g.prog).PtrBits == 32 {
		lenNlIR = `    %%nl_i = ptrtoint ptr %%nl to i32
    %%p_i = ptrtoint ptr %%p to i32
    %%len1_32 = sub i32 %%nl_i, %%p_i
    %%len1 = zext i32 %%len1_32 to i64`
		lenEndIR = `    %%len2_32 = call i32 @strlen(ptr %%p)
    %%len2 = zext i32 %%len2_32 to i64`
	}
	g.line(`define internal void @ll_print_indented_panic(ptr %%msg) {
entry:
    br label %%loop
loop:
    %%p = phi ptr [ %%msg, %%entry ], [ %%next_p, %%advance ]
    %%first = load i8, ptr %%p, align 1
    %%is_end = icmp eq i8 %%first, 0
    br i1 %%is_end, label %%done, label %%body
body:
    %%nl = call ptr @strchr(ptr %%p, i32 10)
    %%has_nl = icmp ne ptr %%nl, null
    br i1 %%has_nl, label %%len_nl, label %%len_end
len_nl:
` + lenNlIR + `
    br label %%check_empty
len_end:
` + lenEndIR + `
    br label %%check_empty
check_empty:
    %%len = phi i64 [ %%len1, %%len_nl ], [ %%len2, %%len_end ]
    %%is_empty = icmp eq i64 %%len, 0
    br i1 %%is_empty, label %%emit_empty, label %%emit_indent
emit_empty:
    call i32 (ptr, ...) @printf(ptr %s)
    br label %%loop_next
emit_indent:
    %%len32 = trunc i64 %%len to i32
    call i32 (ptr, ...) @printf(ptr %s, i32 %%len32, ptr %%p)
    br label %%loop_next
loop_next:
    br i1 %%has_nl, label %%advance, label %%done
advance:
    %%next_p = getelementptr i8, ptr %%nl, i64 1
    br label %%loop
done:
    ret void
}

define internal i32 @ll_run_test_case(ptr %%test_fn, ptr %%desc) {
entry:
    %%jmp_buf = alloca [512 x i8], align 16
    call void @llvm.memset.p0.i64(ptr %%jmp_buf, i8 0, i64 512, i1 false)
    call i32 (ptr, ...) @printf(ptr %s, ptr %%desc)
    %%out_f = call ptr @ll_rt_stdout()
    call i32 @fflush(ptr %%out_f)
    %%allocs_before = load atomic i64, ptr @ll_rt_live_allocs acquire, align 8
    %%kept_before = load atomic i64, ptr @ll_rt_kept monotonic, align 8
    %%t0 = call i64 @ll_test_monotonic_nanos()
    store ptr %%jmp_buf, ptr @ll_test_current_jmp, align 8
    store i8 0, ptr @ll_test_last_panic, align 1
    %%jb = call i32 @setjmp(ptr %%jmp_buf) returns_twice
    %%is_zero = icmp eq i32 %%jb, 0
    br i1 %%is_zero, label %%run_test, label %%on_panic
run_test:
    call void %%test_fn()
    store ptr null, ptr @ll_test_current_jmp, align 8
    %%t1 = call i64 @ll_test_monotonic_nanos()
    %%dt_ns = sub i64 %%t1, %%t0
    %%elapsed_us = sdiv i64 %%dt_ns, 1000
    %%detached = load atomic i64, ptr @ll_rt_detached acquire, align 8
    %%allocs_after = load atomic i64, ptr @ll_rt_live_allocs acquire, align 8
    %%leaked = sub i64 %%allocs_after, %%allocs_before
    %%kept_after = load atomic i64, ptr @ll_rt_kept monotonic, align 8
    %%none_kept = icmp eq i64 %%kept_after, %%kept_before
    %%grew = icmp sgt i64 %%leaked, 0
    %%none_detached = icmp eq i64 %%detached, 0
    %%none_held = and i1 %%none_kept, %%none_detached
    %%has_leak = and i1 %%grew, %%none_held
    br i1 %%has_leak, label %%on_leak, label %%on_pass
on_leak:
    call i32 (ptr, ...) @printf(ptr %s, ptr %%desc, i64 %%leaked)
    %%out_f2 = call ptr @ll_rt_stdout()
    call i32 @fflush(ptr %%out_f2)
    ret i32 1
on_pass:
    call i32 (ptr, ...) @printf(ptr %s, ptr %%desc, i64 %%elapsed_us)
    %%out_f3 = call ptr @ll_rt_stdout()
    call i32 @fflush(ptr %%out_f3)
    ret i32 0
on_panic:
    store ptr null, ptr @ll_test_current_jmp, align 8
    %%nl = call ptr @strchr(ptr @ll_test_last_panic, i32 10)
    %%has_nl = icmp ne ptr %%nl, null
    br i1 %%has_nl, label %%print_multi, label %%print_single
print_multi:
    call i32 (ptr, ...) @printf(ptr %s, ptr %%desc)
    call void @ll_print_indented_panic(ptr @ll_test_last_panic)
    br label %%ret_fail
print_single:
    call i32 (ptr, ...) @printf(ptr %s, ptr %%desc, ptr @ll_test_last_panic)
    br label %%ret_fail
ret_fail:
    %%out_f4 = call ptr @ll_rt_stdout()
    call i32 @fflush(ptr %%out_f4)
    ret i32 1
}

define internal void @ll_report_test_summary(i32 %%pass_count, i32 %%fail_count, i32 %%total_count) {
entry:
    call i32 (ptr, ...) @printf(ptr %s, i32 %%pass_count, i32 %%fail_count, i32 %%total_count)
    ret void
}
`, emptyLineFmt, indentLineFmt, runFmt, leakFmt, passFmt, failMultiHeaderFmt, failSingleFmt, summaryFmt)
}

// -----------------------------------------------------------------------------
// Synthesized Composite & Collection Helpers in Pure LLVM IR
// -----------------------------------------------------------------------------

func (g *llvmEmitter) emitSynthesizedHelpersLLVM() {
	g.line("; Synthesized Runtime Helpers for Primitives, Composites, and Collections")
	g.emitPrimitiveHelpersLLVM()

	for _, en := range g.prog.Enums {
		if !en.IsTagged {
			g.emitSimpleEnumHelpersLLVM(en)
		}
	}

	for _, t := range g.prog.OrderedTypes {
		switch v := t.(type) {
		case *types.Distinct:
			g.emitDistinctHelpersLLVM(v)
		case *types.Struct:
			g.emitStructHelpersLLVM(v)
			if v.BoxedOptional {
				g.emitOptionalHelpersLLVM(types.NewOptional(v))
			}
		case *types.Enum:
			if v.IsTagged {
				g.emitTaggedEnumHelpersLLVM(v)
			}
		case *types.Optional:
			g.emitOptionalHelpersLLVM(v)
		case *types.Vector:
			g.emitVectorHelpersLLVM(v)
		case *types.StackArray:
			g.emitStackArrayHelpersLLVM(v)
		case *types.Tuple:
			g.emitTupleHelpersLLVM(v)
		case *types.Func:
			if v.Closure {
				g.emitClosureHelpersLLVM(v)
			}
		case *types.Interface:
			g.emitInterfaceHelpersLLVM(v)
		}
	}

	for _, arr := range g.prog.Arrays {
		g.emitStackArrayMethodsLLVM(arr)
	}

	if g.prog.Checked != nil {
		for _, li := range g.prog.Checked.Lambdas {
			if len(li.Captures) > 0 && g.funcSet[li.CName] {
				g.emitLambdaEnvHelpersLLVM(li)
			}
		}
	}

	g.emitPointerHelpersFromDeclsLLVM()
}

func (g *llvmEmitter) emitValueDropInline(ptrReg string, t types.Type) {
	if t == nil || t.IsPlain() {
		return
	}
	if d, ok := t.(*types.Distinct); ok {
		g.emitValueDropInline(ptrReg, d.Base)
		return
	}
	fn := ir.DropFnName(t)
	g.indentLine(1, "call void @%s(ptr %s)", fn, ptrReg)
}

func (g *llvmEmitter) emitValueCopyInline(dstPtr, srcPtr string, t types.Type) {
	if t == nil {
		return
	}
	if _, isPtr := t.(*types.Ptr); isPtr {
		r := g.newReg()
		g.indentLine(1, "%s = load ptr, ptr %s, align 8", r, srcPtr)
		g.indentLine(1, "store ptr %s, ptr %s, align 8", r, dstPtr)
		return
	}
	if _, isRef := t.(*types.View); isRef {
		r := g.newReg()
		g.indentLine(1, "%s = load ptr, ptr %s, align 8", r, srcPtr)
		g.indentLine(1, "store ptr %s, ptr %s, align 8", r, dstPtr)
		return
	}
	if custom := g.prog.Checked.LookupConcreteMethod(t, "copy"); custom != nil {
		tyStr := g.llvmType(t)
		al := g.typeAlign(t)
		v := g.newReg()
		res := g.newReg()
		g.indentLine(1, "%s = load %s, ptr %s, align %d", v, tyStr, srcPtr, al)
		g.indentLine(1, "%s = call %s @%s(%s %s)", res, tyStr, custom.CName, tyStr, v)
		g.indentLine(1, "store %s %s, ptr %s, align %d", tyStr, res, dstPtr, al)
		return
	}
	if t.IsPlain() {
		tyStr := g.llvmType(t)
		al := g.typeAlign(t)
		r := g.newReg()
		g.indentLine(1, "%s = load %s, ptr %s, align %d", r, tyStr, srcPtr, al)
		g.indentLine(1, "store %s %s, ptr %s, align %d", tyStr, r, dstPtr, al)
		return
	}
	if d, isDist := t.(*types.Distinct); isDist {
		g.emitValueCopyInline(dstPtr, srcPtr, d.Base)
		return
	}
	switch v := t.(type) {
	case *types.Primitive:
		if v.Kind != types.PrimString {
			panic(fmt.Sprintf("ICE: no LLVM copy implementation for %s", t.String()))
		}
	case *types.Vector, *types.StackArray:
	case *types.Interface:
		if v.UsesSelf {
			panic(fmt.Sprintf("ICE: cannot copy Self-using interface %s", t.String()))
		}
	case *types.Func:
		if !v.Closure {
			panic(fmt.Sprintf("ICE: non-closure func %s is plain", t.String()))
		}
	default:
		panic(fmt.Sprintf("ICE: no LLVM copy implementation for %s", t.String()))
	}
	fn := "ll_copy_p__" + types.Rep(t).Mangled()
	g.declareHelper(fn, "void", "ptr, ptr")
	g.indentLine(1, "call void @%s(ptr %s, ptr %s)", fn, dstPtr, srcPtr)
}

func (g *llvmEmitter) emitValueCmpInline(ptrA, ptrB string, t types.Type) string {
	if customCmp := g.prog.Checked.LookupConcreteMethod(t, "cmp"); customCmp != nil {
		tyStr := g.llvmType(t)
		al := g.typeAlign(t)
		a := g.newReg()
		b := g.newReg()
		c := g.newReg()
		g.indentLine(1, "%s = load %s, ptr %s, align %d", a, tyStr, ptrA, al)
		g.indentLine(1, "%s = load %s, ptr %s, align %d", b, tyStr, ptrB, al)
		g.indentLine(1, "%s = call i64 @%s(%s %s, %s %s)", c, customCmp.CName, tyStr, a, tyStr, b)
		return c
	}
	if p, isPrim := t.(*types.Primitive); isPrim {
		if p.Kind == types.PrimString {
			g.declareHelper("ll_str_cmp_p", "i64", "ptr, ptr")
			r := g.newReg()
			g.indentLine(1, "%s = call i64 @ll_str_cmp_p(ptr %s, ptr %s)", r, ptrA, ptrB)
			return r
		}
		tyStr := g.llvmType(p)
		al := g.typeAlign(p)
		a := g.newReg()
		b := g.newReg()
		g.indentLine(1, "%s = load %s, ptr %s, align %d", a, tyStr, ptrA, al)
		g.indentLine(1, "%s = load %s, ptr %s, align %d", b, tyStr, ptrB, al)
		lt := g.newReg()
		gt := g.newReg()
		extLt := g.newReg()
		extGt := g.newReg()
		diff := g.newReg()
		if p.IsFloat() {
			g.indentLine(1, "%s = fcmp olt %s %s, %s", lt, tyStr, a, b)
			g.indentLine(1, "%s = fcmp ogt %s %s, %s", gt, tyStr, a, b)
		} else if g.isUnsigned(p) {
			// bool and char compare unsigned too: as a signed i1, true is -1 and sorts below false.
			g.indentLine(1, "%s = icmp ult %s %s, %s", lt, tyStr, a, b)
			g.indentLine(1, "%s = icmp ugt %s %s, %s", gt, tyStr, a, b)
		} else {
			g.indentLine(1, "%s = icmp slt %s %s, %s", lt, tyStr, a, b)
			g.indentLine(1, "%s = icmp sgt %s %s, %s", gt, tyStr, a, b)
		}
		g.indentLine(1, "%s = zext i1 %s to i64", extLt, lt)
		g.indentLine(1, "%s = zext i1 %s to i64", extGt, gt)
		g.indentLine(1, "%s = sub i64 %s, %s", diff, extGt, extLt)
		return diff
	}
	if d, isDist := t.(*types.Distinct); isDist {
		return g.emitValueCmpInline(ptrA, ptrB, d.Base)
	}
	if en, isEn := t.(*types.Enum); isEn && !en.IsTagged {
		tyStr := g.llvmType(en)
		al := g.typeAlign(en)
		a := g.newReg()
		b := g.newReg()
		lt := g.newReg()
		gt := g.newReg()
		extLt := g.newReg()
		extGt := g.newReg()
		diff := g.newReg()
		g.indentLine(1, "%s = load %s, ptr %s, align %d", a, tyStr, ptrA, al)
		g.indentLine(1, "%s = load %s, ptr %s, align %d", b, tyStr, ptrB, al)
		pred := "s"
		if en.Underlying != nil && g.isUnsigned(en.Underlying) {
			pred = "u"
		}
		g.indentLine(1, "%s = icmp %slt %s %s, %s", lt, pred, tyStr, a, b)
		g.indentLine(1, "%s = icmp %sgt %s %s, %s", gt, pred, tyStr, a, b)
		g.indentLine(1, "%s = zext i1 %s to i64", extLt, lt)
		g.indentLine(1, "%s = zext i1 %s to i64", extGt, gt)
		g.indentLine(1, "%s = sub i64 %s, %s", diff, extGt, extLt)
		return diff
	}
	panic(fmt.Sprintf("ICE: no LLVM cmp implementation for %s", t.String()))
}

func (g *llvmEmitter) emitValueEqInline(ptrA, ptrB string, t types.Type) string {
	if _, isPtr := t.(*types.Ptr); isPtr {
		a := g.newReg()
		b := g.newReg()
		r := g.newReg()
		g.indentLine(1, "%s = load ptr, ptr %s, align 8", a, ptrA)
		g.indentLine(1, "%s = load ptr, ptr %s, align 8", b, ptrB)
		g.indentLine(1, "%s = icmp eq ptr %s, %s", r, a, b)
		return r
	}
	if _, isRef := t.(*types.View); isRef {
		a := g.newReg()
		b := g.newReg()
		r := g.newReg()
		g.indentLine(1, "%s = load ptr, ptr %s, align 8", a, ptrA)
		g.indentLine(1, "%s = load ptr, ptr %s, align 8", b, ptrB)
		g.indentLine(1, "%s = icmp eq ptr %s, %s", r, a, b)
		return r
	}
	if custom := g.prog.Checked.LookupConcreteMethod(t, "eq"); custom != nil {
		tyStr := g.llvmType(t)
		al := g.typeAlign(t)
		a := g.newReg()
		b := g.newReg()
		r := g.newReg()
		g.indentLine(1, "%s = load %s, ptr %s, align %d", a, tyStr, ptrA, al)
		g.indentLine(1, "%s = load %s, ptr %s, align %d", b, tyStr, ptrB, al)
		g.indentLine(1, "%s = call i1 @%s(%s %s, %s %s)", r, custom.CName, tyStr, a, tyStr, b)
		return r
	}
	if customCmp := g.prog.Checked.LookupConcreteMethod(t, "cmp"); customCmp != nil {
		tyStr := g.llvmType(t)
		al := g.typeAlign(t)
		a := g.newReg()
		b := g.newReg()
		c := g.newReg()
		r := g.newReg()
		g.indentLine(1, "%s = load %s, ptr %s, align %d", a, tyStr, ptrA, al)
		g.indentLine(1, "%s = load %s, ptr %s, align %d", b, tyStr, ptrB, al)
		g.indentLine(1, "%s = call i64 @%s(%s %s, %s %s)", c, customCmp.CName, tyStr, a, tyStr, b)
		g.indentLine(1, "%s = icmp eq i64 %s, 0", r, c)
		return r
	}
	if d, isDist := t.(*types.Distinct); isDist {
		return g.emitValueEqInline(ptrA, ptrB, d.Base)
	}
	switch v := t.(type) {
	case *types.Primitive:
		if v.Kind == types.PrimVoid || v.Kind == types.PrimNever {
			panic(fmt.Sprintf("ICE: no LLVM eq implementation for %s", t.String()))
		}
	case *types.Enum:
		if v.IsTagged {
			panic(fmt.Sprintf("ICE: no LLVM eq implementation for tagged enum %s", t.String()))
		}
	default:
		panic(fmt.Sprintf("ICE: no LLVM eq implementation for %s", t.String()))
	}
	fn := "ll_eq_p__" + types.Rep(t).Mangled()
	g.declareHelper(fn, "i1", "ptr, ptr")
	r := g.newReg()
	g.indentLine(1, "%s = call i1 @%s(ptr %s, ptr %s)", r, fn, ptrA, ptrB)
	return r
}

func (g *llvmEmitter) emitValueEqByVal(lVal, rVal string, t types.Type) string {
	tyStr := g.llvmType(t)
	al := g.typeAlign(t)
	slotL := g.allocaEntry(tyStr, al)
	g.indentLine(1, "store %s %s, ptr %s, align %d", tyStr, lVal, slotL, al)
	slotR := g.allocaEntry(tyStr, al)
	g.indentLine(1, "store %s %s, ptr %s, align %d", tyStr, rVal, slotR, al)
	return g.emitValueEqInline(slotL, slotR, t)
}

func (g *llvmEmitter) emitValueHashInline(ptrVal string, t types.Type) string {
	if _, isPtr := t.(*types.Ptr); isPtr {
		v := g.newReg()
		i := g.newReg()
		r := g.newReg()
		g.indentLine(1, "%s = load ptr, ptr %s, align 8", v, ptrVal)
		g.indentLine(1, "%s = ptrtoint ptr %s to i64", i, v)
		g.indentLine(1, "%s = call i64 @ll_hash_mix64(i64 %s)", r, i)
		return r
	}
	if _, isRef := t.(*types.View); isRef {
		v := g.newReg()
		i := g.newReg()
		r := g.newReg()
		g.indentLine(1, "%s = load ptr, ptr %s, align 8", v, ptrVal)
		g.indentLine(1, "%s = ptrtoint ptr %s to i64", i, v)
		g.indentLine(1, "%s = call i64 @ll_hash_mix64(i64 %s)", r, i)
		return r
	}
	if custom := g.prog.Checked.LookupConcreteMethod(t, "hash"); custom != nil {
		tyStr := g.llvmType(t)
		al := g.typeAlign(t)
		v := g.newReg()
		r := g.newReg()
		g.indentLine(1, "%s = load %s, ptr %s, align %d", v, tyStr, ptrVal, al)
		g.indentLine(1, "%s = call i64 @%s(%s %s)", r, custom.CName, tyStr, v)
		return r
	}
	if d, isDist := t.(*types.Distinct); isDist {
		return g.emitValueHashInline(ptrVal, d.Base)
	}
	switch v := t.(type) {
	case *types.Primitive:
		if !v.IsInteger() && v.Kind != types.PrimBool && v.Kind != types.PrimChar && v.Kind != types.PrimString {
			panic(fmt.Sprintf("ICE: no LLVM hash implementation for %s", t.String()))
		}
	case *types.Enum:
		if v.IsTagged {
			panic(fmt.Sprintf("ICE: no LLVM hash implementation for tagged enum %s", t.String()))
		}
	default:
		panic(fmt.Sprintf("ICE: no LLVM hash implementation for %s", t.String()))
	}
	fn := "ll_hash_p__" + types.Rep(t).Mangled()
	g.declareHelper(fn, "i64", "ptr")
	r := g.newReg()
	g.indentLine(1, "%s = call i64 @%s(ptr %s)", r, fn, ptrVal)
	return r
}

func (g *llvmEmitter) emitValueToStrInline(outStrPtr, valPtr string, t types.Type) {
	if _, isPtr := t.(*types.Ptr); isPtr {
		v := g.newReg()
		g.indentLine(1, "%s = load ptr, ptr %s, align 8", v, valPtr)
		g.indentLine(1, "call void @ll_tostr_ptr_p(ptr %s, ptr %s)", outStrPtr, v)
		return
	}
	if _, isRef := t.(*types.View); isRef {
		v := g.newReg()
		g.indentLine(1, "%s = load ptr, ptr %s, align 8", v, valPtr)
		g.indentLine(1, "call void @ll_tostr_ptr_p(ptr %s, ptr %s)", outStrPtr, v)
		return
	}
	if custom := g.prog.Checked.LookupConcreteMethod(t, "to_string"); custom != nil {
		tyStr := g.llvmType(t)
		al := g.typeAlign(t)
		v := g.newReg()
		s := g.newReg()
		g.indentLine(1, "%s = load %s, ptr %s, align %d", v, tyStr, valPtr, al)
		g.indentLine(1, "%s = call %%struct.ll_string @%s(%s %s)", s, custom.CName, tyStr, v)
		g.indentLine(1, "store %%struct.ll_string %s, ptr %s, align 8", s, outStrPtr)
		return
	}
	if d, isDist := t.(*types.Distinct); isDist {
		g.emitValueToStrInline(outStrPtr, valPtr, d.Base)
		return
	}
	switch v := t.(type) {
	case *types.Primitive:
		if v.Kind == types.PrimVoid || v.Kind == types.PrimNever {
			panic(fmt.Sprintf("ICE: no LLVM to_string implementation for %s", t.String()))
		}
	case *types.Vector, *types.StackArray:
	case *types.Enum:
		if v.IsTagged {
			panic(fmt.Sprintf("ICE: no LLVM to_string implementation for tagged enum %s", t.String()))
		}
	case *types.Interface:
		if g.prog.Checked == nil || v != g.prog.Checked.IfacePrintable {
			panic(fmt.Sprintf("ICE: no LLVM to_string implementation for %s", t.String()))
		}
	default:
		panic(fmt.Sprintf("ICE: no LLVM to_string implementation for %s", t.String()))
	}
	fn := "ll_tostr_p__" + types.Rep(t).Mangled()
	g.declareHelper(fn, "void", "ptr, ptr")
	g.indentLine(1, "call void @%s(ptr %s, ptr %s)", fn, outStrPtr, valPtr)
}

func (g *llvmEmitter) emitPushLitToStrInline(outStrPtr, lit string) {
	if len(lit) == 0 {
		return
	}
	sym := g.internString(lit).symbol
	g.indentLine(1, "call void @ll_str_push_bytes(ptr %s, ptr %s, i64 %d)", outStrPtr, sym, len(lit))
}

func (g *llvmEmitter) emitAppendValueToStrInline(outStrPtr, valPtr string, t types.Type) {
	tmp := g.newReg()
	g.indentLine(1, "%s = alloca %%struct.ll_string, align 8", tmp)
	g.emitValueToStrInline(tmp, valPtr, t)
	g.indentLine(1, "call void @ll_str_push_p(ptr %s, ptr %s)", outStrPtr, tmp)
	g.indentLine(1, "call void @ll_drop__string(ptr %s)", tmp)
}

func (g *llvmEmitter) emitPrimitiveHelpersLLVM() {
	ptrFmtSym := g.internString("%p").symbol
	nullPtrSym := g.internString("0x0").symbol
	lldFmtSym := g.internString("%lld").symbol
	lluFmtSym := g.internString("%llu").symbol
	gFmtSym := g.internString("%g").symbol
	trueLitSym := g.internString("true").symbol
	falseLitSym := g.internString("false").symbol

	g.funcSet["ll_tostr_ptr_p"] = true
	g.funcSet["ll_tostr__string"] = true
	g.funcSet["ll_tostr_p__string"] = true
	g.funcSet["ll_eq__string"] = true
	g.funcSet["ll_eq_p__string"] = true
	g.funcSet["ll_cmp_p__string"] = true
	g.funcSet["ll_hash__string"] = true
	g.funcSet["ll_hash_p__string"] = true

	sizeTyPtr := g.cSizeType()
	g.line(`define internal void @ll_tostr_ptr_p(ptr %%out, ptr %%val) {
entry:
    %%is_null = icmp eq ptr %%val, null
    br i1 %%is_null, label %%store_null, label %%fmt_ptr
store_null:
    store %%struct.ll_string zeroinitializer, ptr %%out, align 8
    call void @ll_str_push_bytes(ptr %%out, ptr %s, i64 3)
    ret void
fmt_ptr:
    %%buf = alloca [32 x i8], align 1
    %%n32 = call i32 (ptr, `+sizeTyPtr+`, ptr, ...) @snprintf(ptr %%buf, `+sizeTyPtr+` 32, ptr %s, ptr %%val)
    %%n64 = sext i32 %%n32 to i64
    store %%struct.ll_string zeroinitializer, ptr %%out, align 8
    call void @ll_str_push_bytes(ptr %%out, ptr %%buf, i64 %%n64)
    ret void
}

define internal %%struct.ll_string @ll_tostr__string(%%struct.ll_string %%s) {
entry:
    %%r = call %%struct.ll_string @ll_copy__string(%%struct.ll_string %%s)
    ret %%struct.ll_string %%r
}

define internal void @ll_tostr_p__string(ptr %%out, ptr %%s) {
entry:
    call void @ll_copy_p__string(ptr %%out, ptr %%s)
    ret void
}

define internal i1 @ll_eq__string(%%struct.ll_string %%a, %%struct.ll_string %%b) {
entry:
    %%pa = alloca %%struct.ll_string, align 8
    %%pb = alloca %%struct.ll_string, align 8
    store %%struct.ll_string %%a, ptr %%pa, align 8
    store %%struct.ll_string %%b, ptr %%pb, align 8
    %%r = call i1 @ll_str_eq_p(ptr %%pa, ptr %%pb)
    ret i1 %%r
}

define internal i1 @ll_eq_p__string(ptr %%a, ptr %%b) {
entry:
    %%r = call i1 @ll_str_eq_p(ptr %%a, ptr %%b)
    ret i1 %%r
}

define internal i64 @ll_cmp_p__string(ptr %%a, ptr %%b) {
entry:
    %%r = call i64 @ll_str_cmp_p(ptr %%a, ptr %%b)
    ret i64 %%r
}

define internal i64 @ll_hash__string(%%struct.ll_string %%s) {
entry:
    %%ps = alloca %%struct.ll_string, align 8
    store %%struct.ll_string %%s, ptr %%ps, align 8
    %%r = call i64 @ll_str_hash_p(ptr %%ps)
    ret i64 %%r
}

define internal i64 @ll_hash_p__string(ptr %%s) {
entry:
    %%r = call i64 @ll_str_hash_p(ptr %%s)
    ret i64 %%r
}
`, nullPtrSym, ptrFmtSym)

	type primSpec struct {
		mangled  string
		ty       types.Type
		llvmTy   string
		align    int
		isSigned bool
		isFloat  bool
	}
	prims := []primSpec{
		{"i8", types.TypeI8, "i8", 1, true, false},
		{"i16", types.TypeI16, "i16", 2, true, false},
		{"i32", types.TypeI32, "i32", 4, true, false},
		{"i64", types.TypeInt, "i64", 8, true, false},
		{"u8", types.TypeU8, "i8", 1, false, false},
		{"u16", types.TypeU16, "i16", 2, false, false},
		{"u32", types.TypeU32, "i32", 4, false, false},
		{"u64", types.TypeU64, "i64", 8, false, false},
		{"bool", types.TypeBool, "i1", 1, false, false},
		{"char", types.TypeChar, "i32", 4, false, false},
		{"f32", types.TypeF32, "float", 4, false, true},
		{"f64", types.TypeFloat, "double", 8, false, true},
	}

	for _, p := range prims {
		for _, prefix := range []string{"ll_drop__", "ll_copy__", "ll_copy_p__", "ll_eq__", "ll_eq_p__", "ll_hash__", "ll_hash_p__", "ll_tostr__", "ll_tostr_p__"} {
			g.funcSet[prefix+p.mangled] = true
		}

		g.line("define internal void @ll_drop__%s(ptr %%p) { ret void }", p.mangled)
		g.line("define internal %s @ll_copy__%s(%s %%v) { ret %s %%v }", p.llvmTy, p.mangled, p.llvmTy, p.llvmTy)
		g.line(`define internal void @ll_copy_p__%s(ptr %%dst, ptr %%src) {
entry:
    %%v = load %s, ptr %%src, align %d
    store %s %%v, ptr %%dst, align %d
    ret void
}`, p.mangled, p.llvmTy, p.align, p.llvmTy, p.align)

		if p.isFloat {
			// IEEE equality (NaN != NaN), matching a direct `==` on floats
			// and the C11 backend's `((a) == (b))`.
			g.line(`define internal i1 @ll_eq__%s(%s %%a, %s %%b) {
entry:
    %%eq = fcmp oeq %s %%a, %%b
    ret i1 %%eq
}`, p.mangled, p.llvmTy, p.llvmTy, p.llvmTy)
		} else {
			g.line(`define internal i1 @ll_eq__%s(%s %%a, %s %%b) {
entry:
    %%res = icmp eq %s %%a, %%b
    ret i1 %%res
}`, p.mangled, p.llvmTy, p.llvmTy, p.llvmTy)
		}

		g.line(`define internal i1 @ll_eq_p__%s(ptr %%a, ptr %%b) {
entry:
    %%va = load %s, ptr %%a, align %d
    %%vb = load %s, ptr %%b, align %d
    %%res = call i1 @ll_eq__%s(%s %%va, %s %%vb)
    ret i1 %%res
}`, p.mangled, p.llvmTy, p.align, p.llvmTy, p.align, p.mangled, p.llvmTy, p.llvmTy)

		if p.isFloat {
			if p.mangled == "f32" {
				g.line(`define internal i64 @ll_hash__f32(float %%v) {
entry:
    %%is_zero = fcmp oeq float %%v, 0.0
    %%is_nan = fcmp uno float %%v, %%v
    %%bits32 = bitcast float %%v to i32
    %%bits64 = zext i32 %%bits32 to i64
    %%s1 = select i1 %%is_nan, i64 2143289344, i64 %%bits64
    %%s2 = select i1 %%is_zero, i64 0, i64 %%s1
    %%h = call i64 @ll_hash_mix64(i64 %%s2)
    ret i64 %%h
}`)
			} else {
				g.line(`define internal i64 @ll_hash__f64(double %%v) {
entry:
    %%is_zero = fcmp oeq double %%v, 0.0
    %%is_nan = fcmp uno double %%v, %%v
    %%bits64 = bitcast double %%v to i64
    %%s1 = select i1 %%is_nan, i64 9221120237041090560, i64 %%bits64
    %%s2 = select i1 %%is_zero, i64 0, i64 %%s1
    %%h = call i64 @ll_hash_mix64(i64 %%s2)
    ret i64 %%h
}`)
			}
		} else if p.llvmTy == "i64" {
			g.line(`define internal i64 @ll_hash__%s(i64 %%v) {
entry:
    %%h = call i64 @ll_hash_mix64(i64 %%v)
    ret i64 %%h
}`, p.mangled)
		} else {
			castOp := "zext"
			if p.isSigned {
				castOp = "sext"
			}
			g.line(`define internal i64 @ll_hash__%s(%s %%v) {
entry:
    %%v64 = %s %s %%v to i64
    %%h = call i64 @ll_hash_mix64(i64 %%v64)
    ret i64 %%h
}`, p.mangled, p.llvmTy, castOp, p.llvmTy)
		}

		g.line(`define internal i64 @ll_hash_p__%s(ptr %%p) {
entry:
    %%v = load %s, ptr %%p, align %d
    %%h = call i64 @ll_hash__%s(%s %%v)
    ret i64 %%h
}`, p.mangled, p.llvmTy, p.align, p.mangled, p.llvmTy)

		var toStrM *sema.FuncInstance
		if g.prog.Checked != nil {
			toStrM = g.prog.Checked.LookupConcreteMethod(p.ty, "to_string")
		}
		if toStrM != nil {
			g.line(`define internal %%struct.ll_string @ll_tostr__%s(%s %%v) {
entry:
    %%s = call %%struct.ll_string @%s(%s %%v)
    ret %%struct.ll_string %%s
}
define internal void @ll_tostr_p__%s(ptr %%out, ptr %%p) {
entry:
    %%v = load %s, ptr %%p, align %d
    %%s = call %%struct.ll_string @%s(%s %%v)
    store %%struct.ll_string %%s, ptr %%out, align 8
    ret void
}`, p.mangled, p.llvmTy, toStrM.CName, p.llvmTy, p.mangled, p.llvmTy, p.align, toStrM.CName, p.llvmTy)
		} else {
			g.emitPrimitiveToStringFallback(p.mangled, p.llvmTy, p.align, p.isSigned, p.isFloat, sizeTyPtr, lldFmtSym, lluFmtSym, gFmtSym, trueLitSym, falseLitSym)
		}
	}
}

func (g *llvmEmitter) emitPrimitiveToStringFallback(mangled, llvmTy string, align int, isSigned, isFloat bool, sizeTyPtr, lldFmtSym, lluFmtSym, gFmtSym, trueLitSym, falseLitSym string) {
	switch mangled {
	case "bool":
		g.line(`define internal void @ll_tostr_p__bool(ptr %%out, ptr %%p) {
entry:
    store %%struct.ll_string zeroinitializer, ptr %%out, align 8
    %%v = load i1, ptr %%p, align 1
    br i1 %%v, label %%is_true, label %%is_false
is_true:
    call void @ll_str_push_bytes(ptr %%out, ptr %s, i64 4)
    ret void
is_false:
    call void @ll_str_push_bytes(ptr %%out, ptr %s, i64 5)
    ret void
}`, trueLitSym, falseLitSym)
	case "char":
		g.line(`define internal void @ll_tostr_p__char(ptr %%out, ptr %%p) {
entry:
    store %%struct.ll_string zeroinitializer, ptr %%out, align 8
    %%cp = load i32, ptr %%p, align 4
    %%buf = alloca [4 x i8], align 1
    %%is1 = icmp ult i32 %%cp, 128
    br i1 %%is1, label %%len1, label %%chk2
len1:
    %%b0_1 = trunc i32 %%cp to i8
    store i8 %%b0_1, ptr %%buf, align 1
    call void @ll_str_push_bytes(ptr %%out, ptr %%buf, i64 1)
    ret void
chk2:
    %%is2 = icmp ult i32 %%cp, 2048
    br i1 %%is2, label %%len2, label %%chk3
len2:
    %%hi2 = lshr i32 %%cp, 6
    %%hi2m = or i32 %%hi2, 192
    %%b0_2 = trunc i32 %%hi2m to i8
    %%lo2 = and i32 %%cp, 63
    %%lo2m = or i32 %%lo2, 128
    %%b1_2 = trunc i32 %%lo2m to i8
    %%p0_2 = getelementptr inbounds [4 x i8], ptr %%buf, i64 0, i64 0
    %%p1_2 = getelementptr inbounds [4 x i8], ptr %%buf, i64 0, i64 1
    store i8 %%b0_2, ptr %%p0_2, align 1
    store i8 %%b1_2, ptr %%p1_2, align 1
    call void @ll_str_push_bytes(ptr %%out, ptr %%buf, i64 2)
    ret void
chk3:
    %%is3 = icmp ult i32 %%cp, 65536
    br i1 %%is3, label %%len3, label %%len4
len3:
    %%s3_0 = lshr i32 %%cp, 12
    %%m3_0 = or i32 %%s3_0, 224
    %%b0_3 = trunc i32 %%m3_0 to i8
    %%s3_1 = lshr i32 %%cp, 6
    %%a3_1 = and i32 %%s3_1, 63
    %%m3_1 = or i32 %%a3_1, 128
    %%b1_3 = trunc i32 %%m3_1 to i8
    %%a3_2 = and i32 %%cp, 63
    %%m3_2 = or i32 %%a3_2, 128
    %%b2_3 = trunc i32 %%m3_2 to i8
    %%p0_3 = getelementptr inbounds [4 x i8], ptr %%buf, i64 0, i64 0
    %%p1_3 = getelementptr inbounds [4 x i8], ptr %%buf, i64 0, i64 1
    %%p2_3 = getelementptr inbounds [4 x i8], ptr %%buf, i64 0, i64 2
    store i8 %%b0_3, ptr %%p0_3, align 1
    store i8 %%b1_3, ptr %%p1_3, align 1
    store i8 %%b2_3, ptr %%p2_3, align 1
    call void @ll_str_push_bytes(ptr %%out, ptr %%buf, i64 3)
    ret void
len4:
    %%s4_0 = lshr i32 %%cp, 18
    %%a4_0 = and i32 %%s4_0, 7
    %%m4_0 = or i32 %%a4_0, 240
    %%b0_4 = trunc i32 %%m4_0 to i8
    %%s4_1 = lshr i32 %%cp, 12
    %%a4_1 = and i32 %%s4_1, 63
    %%m4_1 = or i32 %%a4_1, 128
    %%b1_4 = trunc i32 %%m4_1 to i8
    %%s4_2 = lshr i32 %%cp, 6
    %%a4_2 = and i32 %%s4_2, 63
    %%m4_2 = or i32 %%a4_2, 128
    %%b2_4 = trunc i32 %%m4_2 to i8
    %%a4_3 = and i32 %%cp, 63
    %%m4_3 = or i32 %%a4_3, 128
    %%b3_4 = trunc i32 %%m4_3 to i8
    %%p0_4 = getelementptr inbounds [4 x i8], ptr %%buf, i64 0, i64 0
    %%p1_4 = getelementptr inbounds [4 x i8], ptr %%buf, i64 0, i64 1
    %%p2_4 = getelementptr inbounds [4 x i8], ptr %%buf, i64 0, i64 2
    %%p3_4 = getelementptr inbounds [4 x i8], ptr %%buf, i64 0, i64 3
    store i8 %%b0_4, ptr %%p0_4, align 1
    store i8 %%b1_4, ptr %%p1_4, align 1
    store i8 %%b2_4, ptr %%p2_4, align 1
    store i8 %%b3_4, ptr %%p3_4, align 1
    call void @ll_str_push_bytes(ptr %%out, ptr %%buf, i64 4)
    ret void
}`)
	default:
		if isFloat {
			extLine := ""
			argVal := "%v"
			if llvmTy == "float" {
				extLine = "\n    %vd = fpext float %v to double"
				argVal = "%vd"
			}
			g.line(`define internal void @ll_tostr_p__%s(ptr %%out, ptr %%p) {
entry:
    store %%struct.ll_string zeroinitializer, ptr %%out, align 8
    %%v = load %s, ptr %%p, align %d%s
    %%buf = alloca [64 x i8], align 1
    %%n32 = call i32 (ptr, %s, ptr, ...) @snprintf(ptr %%buf, %s 64, ptr %s, double %s)
    %%n64 = sext i32 %%n32 to i64
    call void @ll_str_push_bytes(ptr %%out, ptr %%buf, i64 %%n64)
    ret void
}`, mangled, llvmTy, align, extLine, sizeTyPtr, sizeTyPtr, gFmtSym, argVal)
		} else {
			extLine := ""
			argVal := "%v"
			fmtSym := lluFmtSym
			extOp := "zext"
			if isSigned {
				fmtSym = lldFmtSym
				extOp = "sext"
			}
			if llvmTy != "i64" {
				extLine = fmt.Sprintf("\n    %%v64 = %s %s %%v to i64", extOp, llvmTy)
				argVal = "%v64"
			}
			g.line(`define internal void @ll_tostr_p__%s(ptr %%out, ptr %%p) {
entry:
    store %%struct.ll_string zeroinitializer, ptr %%out, align 8
    %%v = load %s, ptr %%p, align %d%s
    %%buf = alloca [32 x i8], align 1
    %%n32 = call i32 (ptr, %s, ptr, ...) @snprintf(ptr %%buf, %s 32, ptr %s, i64 %s)
    %%n64 = sext i32 %%n32 to i64
    call void @ll_str_push_bytes(ptr %%out, ptr %%buf, i64 %%n64)
    ret void
}`, mangled, llvmTy, align, extLine, sizeTyPtr, sizeTyPtr, fmtSym, argVal)
		}
	}
	g.line(`define internal %%struct.ll_string @ll_tostr__%s(%s %%v) {
entry:
    %%slot = alloca %s, align %d
    store %s %%v, ptr %%slot, align %d
    %%out = alloca %%struct.ll_string, align 8
    call void @ll_tostr_p__%s(ptr %%out, ptr %%slot)
    %%res = load %%struct.ll_string, ptr %%out, align 8
    ret %%struct.ll_string %%res
}`, mangled, llvmTy, llvmTy, align, llvmTy, align, mangled)
}

func (g *llvmEmitter) emitSimpleEnumHelpersLLVM(en *types.Enum) {
	mangled := en.Mangled()
	tyStr := g.llvmType(en)
	al := g.typeAlign(en)

	for _, prefix := range []string{"ll_drop__", "ll_copy__", "ll_copy_p__", "ll_eq__", "ll_eq_p__", "ll_hash__", "ll_hash_p__", "ll_tostr__", "ll_tostr_p__"} {
		g.funcSet[prefix+mangled] = true
	}

	g.line("define internal void @ll_drop__%s(ptr %%p) { ret void }", mangled)
	g.line("define internal %s @ll_copy__%s(%s %%v) { ret %s %%v }", tyStr, mangled, tyStr, tyStr)
	g.line(`define internal void @ll_copy_p__%s(ptr %%dst, ptr %%src) {
entry:
    %%v = load %s, ptr %%src, align %d
    store %s %%v, ptr %%dst, align %d
    ret void
}
define internal i1 @ll_eq__%s(%s %%a, %s %%b) {
entry:
    %%r = icmp eq %s %%a, %%b
    ret i1 %%r
}
define internal i1 @ll_eq_p__%s(ptr %%a, ptr %%b) {
entry:
    %%va = load %s, ptr %%a, align %d
    %%vb = load %s, ptr %%b, align %d
    %%r = icmp eq %s %%va, %%vb
    ret i1 %%r
}`, mangled, tyStr, al, tyStr, al, mangled, tyStr, tyStr, tyStr, mangled, tyStr, al, tyStr, al, tyStr)

	extOp := "sext"
	if g.isUnsigned(en.Underlying) {
		extOp = "zext"
	}
	if tyStr == "i64" {
		g.line(`define internal i64 @ll_hash__%s(i64 %%v) {
entry:
    %%h = call i64 @ll_hash_mix64(i64 %%v)
    ret i64 %%h
}`, mangled)
	} else {
		g.line(`define internal i64 @ll_hash__%s(%s %%v) {
entry:
    %%v64 = %s %s %%v to i64
    %%h = call i64 @ll_hash_mix64(i64 %%v64)
    ret i64 %%h
}`, mangled, tyStr, extOp, tyStr)
	}
	g.line(`define internal i64 @ll_hash_p__%s(ptr %%p) {
entry:
    %%v = load %s, ptr %%p, align %d
    %%h = call i64 @ll_hash__%s(%s %%v)
    ret i64 %%h
}`, mangled, tyStr, al, mangled, tyStr)

	g.nextRegID = 0
	g.line("define internal void @ll_tostr_p__%s(ptr %%out, ptr %%p) {", mangled)
	g.line("entry:")
	if custom := g.prog.Checked.LookupConcreteMethod(en, "to_string"); custom != nil {
		g.indentLine(1, "%%v = load %s, ptr %%p, align %d", tyStr, al)
		g.indentLine(1, "%%s = call %%struct.ll_string @%s(%s %%v)", custom.CName, tyStr)
		g.indentLine(1, "store %%struct.ll_string %%s, ptr %%out, align 8")
		g.indentLine(1, "ret void")
	} else {
		g.indentLine(1, "%%v = load %s, ptr %%p, align %d", tyStr, al)
		for i, vr := range en.Variants {
			chkLbl := fmt.Sprintf("chk.%d", i)
			hitLbl := fmt.Sprintf("hit.%d", i)
			nxtChk := "def_label"
			if i+1 < len(en.Variants) {
				nxtChk = fmt.Sprintf("chk.%d", i+1)
			}
			if i == 0 {
				g.indentLine(1, "br label %%%s", chkLbl)
			}
			g.line("%s:", chkLbl)
			g.indentLine(1, "%%c.%d = icmp eq %s %%v, %d", i, tyStr, vr.Value)
			g.indentLine(1, "br i1 %%c.%d, label %%%s, label %%%s", i, hitLbl, nxtChk)
			g.line("%s:", hitLbl)
			label := en.Name + "." + vr.Name
			sym := g.internString(label).symbol
			g.indentLine(1, "store %%struct.ll_string zeroinitializer, ptr %%out, align 8")
			g.indentLine(1, "call void @ll_str_push_bytes(ptr %%out, ptr %s, i64 %d)", sym, len(label))
			g.indentLine(1, "ret void")
		}
		g.line("def_label:")
		defLabel := en.Name + "(?)"
		defSym := g.internString(defLabel).symbol
		g.indentLine(1, "store %%struct.ll_string zeroinitializer, ptr %%out, align 8")
		g.indentLine(1, "call void @ll_str_push_bytes(ptr %%out, ptr %s, i64 %d)", defSym, len(defLabel))
		g.indentLine(1, "ret void")
	}
	g.line("}")
	g.line(`define internal %%struct.ll_string @ll_tostr__%s(%s %%v) {
entry:
    %%p = alloca %s, align %d
    %%out = alloca %%struct.ll_string, align 8
    store %s %%v, ptr %%p, align %d
    call void @ll_tostr_p__%s(ptr %%out, ptr %%p)
    %%r = load %%struct.ll_string, ptr %%out, align 8
    ret %%struct.ll_string %%r
}`, mangled, tyStr, tyStr, al, tyStr, al, mangled)
}

func (g *llvmEmitter) emitDistinctHelpersLLVM(d *types.Distinct) {
	mangled := d.Mangled()
	baseMangled := types.Rep(d.Base).Mangled()
	tyStr := g.llvmType(d)
	al := g.typeAlign(d)

	g.funcSet["ll_drop__"+mangled] = true
	g.line("define internal void @ll_drop__%s(ptr %%p) {", mangled)
	g.line("entry:")
	if customDrop := g.prog.Checked.LookupConcreteMethod(d, "drop"); customDrop != nil {
		g.indentLine(1, "call void @%s(ptr %%p)", customDrop.CName)
	}
	if !d.Base.IsPlain() {
		g.emitValueDropInline("%p", d.Base)
	}
	g.indentLine(1, "ret void")
	g.line("}")

	if CanCopyType(g.prog, d) {
		g.funcSet["ll_copy_p__"+mangled] = true
		g.funcSet["ll_copy__"+mangled] = true
		g.nextRegID = 0
		g.line("define internal void @ll_copy_p__%s(ptr %%dst, ptr %%src) {", mangled)
		g.line("entry:")
		if customCopy := g.prog.Checked.LookupConcreteMethod(d, "copy"); customCopy != nil {
			g.indentLine(1, "%%v = load %s, ptr %%src, align %d", tyStr, al)
			g.indentLine(1, "%%r = call %s @%s(%s %%v)", tyStr, customCopy.CName, tyStr)
			g.indentLine(1, "store %s %%r, ptr %%dst, align %d", tyStr, al)
		} else {
			g.emitValueCopyInline("%dst", "%src", d.Base)
		}
		g.indentLine(1, "ret void")
		g.line("}")
		g.line(`define internal %s @ll_copy__%s(%s %%v) {
entry:
    %%src = alloca %s, align %d
    %%dst = alloca %s, align %d
    store %s %%v, ptr %%src, align %d
    call void @ll_copy_p__%s(ptr %%dst, ptr %%src)
    %%r = load %s, ptr %%dst, align %d
    ret %s %%r
}`, tyStr, mangled, tyStr, tyStr, al, tyStr, al, tyStr, al, mangled, tyStr, al, tyStr)
	}

	if CanEqType(g.prog, d) {
		g.funcSet["ll_eq_p__"+mangled] = true
		g.funcSet["ll_eq__"+mangled] = true
		g.nextRegID = 0
		g.line("define internal i1 @ll_eq_p__%s(ptr %%a, ptr %%b) {", mangled)
		g.line("entry:")
		if custom := g.prog.Checked.LookupConcreteMethod(d, "eq"); custom != nil {
			g.indentLine(1, "%%va = load %s, ptr %%a, align %d", tyStr, al)
			g.indentLine(1, "%%vb = load %s, ptr %%b, align %d", tyStr, al)
			g.indentLine(1, "%%r = call i1 @%s(%s %%va, %s %%vb)", custom.CName, tyStr, tyStr)
			g.indentLine(1, "ret i1 %%r")
		} else if customCmp := g.prog.Checked.LookupConcreteMethod(d, "cmp"); customCmp != nil {
			g.indentLine(1, "%%va = load %s, ptr %%a, align %d", tyStr, al)
			g.indentLine(1, "%%vb = load %s, ptr %%b, align %d", tyStr, al)
			g.indentLine(1, "%%c = call i64 @%s(%s %%va, %s %%vb)", customCmp.CName, tyStr, tyStr)
			g.indentLine(1, "%%r = icmp eq i64 %%c, 0")
			g.indentLine(1, "ret i1 %%r")
		} else {
			r := g.emitValueEqInline("%a", "%b", d.Base)
			g.indentLine(1, "ret i1 %s", r)
		}
		g.line("}")
		g.line(`define internal i1 @ll_eq__%s(%s %%a, %s %%b) {
entry:
    %%pa = alloca %s, align %d
    %%pb = alloca %s, align %d
    store %s %%a, ptr %%pa, align %d
    store %s %%b, ptr %%pb, align %d
    %%r = call i1 @ll_eq_p__%s(ptr %%pa, ptr %%pb)
    ret i1 %%r
}`, mangled, tyStr, tyStr, tyStr, al, tyStr, al, tyStr, al, tyStr, al, mangled)
	}

	if CanCmpType(g.prog, d) {
		g.funcSet["ll_cmp_p__"+mangled] = true
		g.funcSet["ll_cmp__"+mangled] = true
		g.nextRegID = 0
		g.line("define internal i64 @ll_cmp_p__%s(ptr %%a, ptr %%b) {", mangled)
		g.line("entry:")
		if customCmp := g.prog.Checked.LookupConcreteMethod(d, "cmp"); customCmp != nil {
			g.indentLine(1, "%%va = load %s, ptr %%a, align %d", tyStr, al)
			g.indentLine(1, "%%vb = load %s, ptr %%b, align %d", tyStr, al)
			g.indentLine(1, "%%c = call i64 @%s(%s %%va, %s %%vb)", customCmp.CName, tyStr, tyStr)
			g.indentLine(1, "ret i64 %%c")
		} else {
			r := g.emitValueCmpInline("%a", "%b", d.Base)
			g.indentLine(1, "ret i64 %s", r)
		}
		g.line("}")
		g.line(`define internal i64 @ll_cmp__%s(%s %%a, %s %%b) {
entry:
    %%pa = alloca %s, align %d
    %%pb = alloca %s, align %d
    store %s %%a, ptr %%pa, align %d
    store %s %%b, ptr %%pb, align %d
    %%r = call i64 @ll_cmp_p__%s(ptr %%pa, ptr %%pb)
    ret i64 %%r
}`, mangled, tyStr, tyStr, tyStr, al, tyStr, al, tyStr, al, tyStr, al, mangled)
	}

	if CanHashType(g.prog, d) {
		g.funcSet["ll_hash_p__"+mangled] = true
		g.funcSet["ll_hash__"+mangled] = true
		g.nextRegID = 0
		g.line("define internal i64 @ll_hash_p__%s(ptr %%p) {", mangled)
		g.line("entry:")
		if customHash := g.prog.Checked.LookupConcreteMethod(d, "hash"); customHash != nil {
			g.indentLine(1, "%%v = load %s, ptr %%p, align %d", tyStr, al)
			g.indentLine(1, "%%h = call i64 @%s(%s %%v)", customHash.CName, tyStr)
			g.indentLine(1, "ret i64 %%h")
		} else {
			h := g.emitValueHashInline("%p", d.Base)
			g.indentLine(1, "ret i64 %s", h)
		}
		g.line("}")
		g.line(`define internal i64 @ll_hash__%s(%s %%v) {
entry:
    %%p = alloca %s, align %d
    store %s %%v, ptr %%p, align %d
    %%h = call i64 @ll_hash_p__%s(ptr %%p)
    ret i64 %%h
}`, mangled, tyStr, tyStr, al, tyStr, al, mangled)
	}

	if CanToStringType(g.prog, d) {
		g.funcSet["ll_tostr_p__"+mangled] = true
		g.funcSet["ll_tostr__"+mangled] = true
		g.nextRegID = 0
		g.line("define internal void @ll_tostr_p__%s(ptr %%out, ptr %%p) {", mangled)
		g.line("entry:")
		if customToStr := g.prog.Checked.LookupConcreteMethod(d, "to_string"); customToStr != nil {
			g.indentLine(1, "%%v = load %s, ptr %%p, align %d", tyStr, al)
			g.indentLine(1, "%%s = call %%struct.ll_string @%s(%s %%v)", customToStr.CName, tyStr)
			g.indentLine(1, "store %%struct.ll_string %%s, ptr %%out, align 8")
		} else {
			g.emitValueToStrInline("%out", "%p", d.Base)
		}
		g.indentLine(1, "ret void")
		g.line("}")
		g.line(`define internal %%struct.ll_string @ll_tostr__%s(%s %%v) {
entry:
    %%p = alloca %s, align %d
    %%out = alloca %%struct.ll_string, align 8
    store %s %%v, ptr %%p, align %d
    call void @ll_tostr_p__%s(ptr %%out, ptr %%p)
    %%r = load %%struct.ll_string, ptr %%out, align 8
    ret %%struct.ll_string %%r
}`, mangled, tyStr, tyStr, al, tyStr, al, mangled)
	}
	_ = baseMangled
}

func (g *llvmEmitter) emitStructHelpersLLVM(st *types.Struct) {
	mangled := st.Mangled()
	tyStr := g.llvmType(st)
	al := g.typeAlign(st)

	// 1. Drop
	g.funcSet["ll_drop__"+mangled] = true
	g.nextRegID = 0
	g.line("define internal void @ll_drop__%s(ptr %%p) {", mangled)
	g.line("entry:")
	var packedFieldTmps map[int]string
	if st.Packed {
		packedFieldTmps = make(map[int]string)
		for i := len(st.Fields) - 1; i >= 0; i-- {
			f := st.Fields[i]
			if !f.Type.IsPlain() {
				tmp := fmt.Sprintf("%%_ptmp_%d", i)
				packedFieldTmps[i] = tmp
				g.indentLine(1, "%s = alloca %s, align %d", tmp, g.llvmType(f.Type), g.typeAlign(f.Type))
			}
		}
	}
	g.indentLine(1, "%%is_null = icmp eq ptr %%p, null")
	g.indentLine(1, "br i1 %%is_null, label %%done, label %%do_drop")
	g.line("do_drop:")
	if st.HasCustomDrop {
		if dropM := g.prog.Checked.LookupConcreteMethod(st, "drop"); dropM != nil {
			g.indentLine(1, "call void @%s(ptr %%p)", dropM.CName)
		}
	}
	for i := len(st.Fields) - 1; i >= 0; i-- {
		f := st.Fields[i]
		if !f.Type.IsPlain() {
			fp := g.newReg()
			g.indentLine(1, "%s = getelementptr inbounds %s, ptr %%p, i32 0, i32 %d", fp, tyStr, i)
			if st.Packed {
				fTyStr := g.llvmType(f.Type)
				fAl := g.typeAlign(f.Type)
				fv := g.newReg()
				g.indentLine(1, "%s = load %s, ptr %s, align 1", fv, fTyStr, fp)
				g.indentLine(1, "store %s zeroinitializer, ptr %s, align 1", fTyStr, fp)
				g.indentLine(1, "store %s %s, ptr %s, align %d", fTyStr, fv, packedFieldTmps[i], fAl)
				g.emitValueDropInline(packedFieldTmps[i], f.Type)
			} else {
				g.emitValueDropInline(fp, f.Type)
			}
		}
	}
	g.indentLine(1, "store %s zeroinitializer, ptr %%p, align %d", tyStr, al)
	g.indentLine(1, "br label %%done")
	g.line("done:")
	g.indentLine(1, "ret void")
	g.line("}")
}

func (g *llvmEmitter) emitTaggedEnumHelpersLLVM(en *types.Enum) {
	mangled := en.Mangled()
	tyStr := g.llvmType(en)
	al := g.typeAlign(en)

	// 1. Drop
	g.funcSet["ll_drop__"+mangled] = true
	g.nextRegID = 0
	g.line("define internal void @ll_drop__%s(ptr %%p) {", mangled)
	g.line("entry:")
	g.indentLine(1, "%%is_null = icmp eq ptr %%p, null")
	g.indentLine(1, "br i1 %%is_null, label %%done, label %%do_drop")
	g.line("do_drop:")
	g.indentLine(1, "%%p_tag = getelementptr inbounds %s, ptr %%p, i32 0, i32 0", tyStr)
	g.indentLine(1, "%%tag = load i32, ptr %%p_tag, align 4")
	g.indentLine(1, "%%tag_zero = icmp eq i32 %%tag, 0")
	g.indentLine(1, "br i1 %%tag_zero, label %%done, label %%drop_live")
	g.line("drop_live:")
	if customDrop := g.prog.Checked.LookupConcreteMethod(en, "drop"); customDrop != nil {
		g.indentLine(1, "call void @%s(ptr %%p)", customDrop.CName)
	}
	g.indentLine(1, "%%p_data = getelementptr inbounds %s, ptr %%p, i32 0, i32 1", tyStr)
	for i, vr := range en.Variants {
		chkLbl := fmt.Sprintf("drop.chk.%d", i)
		hitLbl := fmt.Sprintf("drop.hit.%d", i)
		nxtChk := "zero_out"
		if i+1 < len(en.Variants) {
			nxtChk = fmt.Sprintf("drop.chk.%d", i+1)
		}
		if i == 0 {
			g.indentLine(1, "br label %%%s", chkLbl)
		}
		g.line("%s:", chkLbl)
		g.indentLine(1, "%%c.%d = icmp eq i32 %%tag, %d", i, vr.Value)
		g.indentLine(1, "br i1 %%c.%d, label %%%s, label %%%s", i, hitLbl, nxtChk)
		g.line("%s:", hitLbl)
		if vr.Kind == types.VariantTuple && !vr.Payload.IsPlain() {
			g.emitValueDropInline("%p_data", vr.Payload)
		}
		g.indentLine(1, "br label %%zero_out")
	}
	g.line("zero_out:")
	g.indentLine(1, "store %s zeroinitializer, ptr %%p, align %d", tyStr, al)
	g.indentLine(1, "br label %%done")
	g.line("done:")
	g.indentLine(1, "ret void")
	g.line("}")
}

func (g *llvmEmitter) emitOptionalHelpersLLVM(opt *types.Optional) {
	mangled := opt.Mangled()
	tyStr := g.llvmType(opt)
	al := g.typeAlign(opt)
	elem := opt.Elem
	boxed := opt.IsBoxed()

	// 1. Drop
	g.funcSet["ll_drop__"+mangled] = true
	g.nextRegID = 0
	g.line("define internal void @ll_drop__%s(ptr %%p) {", mangled)
	g.line("entry:")
	g.indentLine(1, "%%is_null = icmp eq ptr %%p, null")
	g.indentLine(1, "br i1 %%is_null, label %%done, label %%chk")
	g.line("chk:")
	if boxed {
		g.indentLine(1, "%%box = load ptr, ptr %%p, align 8")
		g.indentLine(1, "%%has = icmp ne ptr %%box, null")
		g.indentLine(1, "br i1 %%has, label %%do_drop, label %%done")
		g.line("do_drop:")
		if !elem.IsPlain() {
			g.emitValueDropInline("%box", elem)
		}
		g.indentLine(1, "call void @ll_free(ptr %%box)")
		g.indentLine(1, "store ptr null, ptr %%p, align 8")
		g.indentLine(1, "br label %%done")
	} else {
		g.indentLine(1, "%%p_has = getelementptr inbounds %s, ptr %%p, i32 0, i32 0", tyStr)
		g.indentLine(1, "%%has = load i1, ptr %%p_has, align 1")
		g.indentLine(1, "br i1 %%has, label %%do_drop, label %%zero")
		g.line("do_drop:")
		if !elem.IsPlain() {
			g.indentLine(1, "%%p_val = getelementptr inbounds %s, ptr %%p, i32 0, i32 1", tyStr)
			g.emitValueDropInline("%p_val", elem)
		}
		g.indentLine(1, "br label %%zero")
		g.line("zero:")
		g.indentLine(1, "store %s zeroinitializer, ptr %%p, align %d", tyStr, al)
		g.indentLine(1, "br label %%done")
	}
	g.line("done:")
	g.indentLine(1, "ret void")
	g.line("}")
}

func (g *llvmEmitter) emitClosureHelpersLLVM(fn *types.Func) {
	mangled := fn.Mangled()
	fnLitSym := g.internString("<fn>").symbol

	if !g.funcSet["ll_closure_drop"] {
		g.funcSet["ll_closure_drop"] = true
		g.funcSet["ll_closure_copy_p"] = true
		g.line(`define internal void @ll_closure_drop(ptr %%c) {
entry:
    %%is_null = icmp eq ptr %%c, null
    br i1 %%is_null, label %%done, label %%chk
chk:
    %%p_env = getelementptr inbounds %%struct.ll_closure, ptr %%c, i32 0, i32 1
    %%p_drop = getelementptr inbounds %%struct.ll_closure, ptr %%c, i32 0, i32 3
    %%env = load ptr, ptr %%p_env, align 8
    %%drop_fn = load ptr, ptr %%p_drop, align 8
    %%c1 = icmp ne ptr %%env, null
    %%c2 = icmp ne ptr %%drop_fn, null
    %%do_it = and i1 %%c1, %%c2
    br i1 %%do_it, label %%call_drop, label %%zero
call_drop:
    call void %%drop_fn(ptr %%env)
    br label %%zero
zero:
    store %%struct.ll_closure zeroinitializer, ptr %%c, align 8
    br label %%done
done:
    ret void
}

define internal void @ll_closure_copy_p(ptr %%dst, ptr %%src) {
entry:
    %%v = load %%struct.ll_closure, ptr %%src, align 8
    store %%struct.ll_closure %%v, ptr %%dst, align 8
    %%p_env = getelementptr inbounds %%struct.ll_closure, ptr %%src, i32 0, i32 1
    %%p_copy = getelementptr inbounds %%struct.ll_closure, ptr %%src, i32 0, i32 2
    %%env = load ptr, ptr %%p_env, align 8
    %%copy_fn = load ptr, ptr %%p_copy, align 8
    %%c1 = icmp ne ptr %%env, null
    %%c2 = icmp ne ptr %%copy_fn, null
    %%do_it = and i1 %%c1, %%c2
    br i1 %%do_it, label %%call_copy, label %%done
call_copy:
    %%new_env = call ptr %%copy_fn(ptr %%env)
    %%d_env = getelementptr inbounds %%struct.ll_closure, ptr %%dst, i32 0, i32 1
    store ptr %%new_env, ptr %%d_env, align 8
    br label %%done
done:
    ret void
}
`)
	}

	for _, prefix := range []string{"ll_drop__", "ll_copy__", "ll_copy_p__", "ll_tostr__", "ll_tostr_p__"} {
		g.funcSet[prefix+mangled] = true
	}

	g.line(`define internal void @ll_drop__%s(ptr %%p) {
entry:
    call void @ll_closure_drop(ptr %%p)
    ret void
}
define internal void @ll_copy_p__%s(ptr %%dst, ptr %%src) {
entry:
    call void @ll_closure_copy_p(ptr %%dst, ptr %%src)
    ret void
}
define internal %%struct.ll_closure @ll_copy__%s(%%struct.ll_closure %%v) {
entry:
    %%src = alloca %%struct.ll_closure, align 8
    %%dst = alloca %%struct.ll_closure, align 8
    store %%struct.ll_closure %%v, ptr %%src, align 8
    call void @ll_closure_copy_p(ptr %%dst, ptr %%src)
    %%r = load %%struct.ll_closure, ptr %%dst, align 8
    ret %%struct.ll_closure %%r
}
define internal void @ll_tostr_p__%s(ptr %%out, ptr %%p) {
entry:
    store %%struct.ll_string zeroinitializer, ptr %%out, align 8
    call void @ll_str_push_bytes(ptr %%out, ptr %s, i64 4)
    ret void
}
define internal %%struct.ll_string @ll_tostr__%s(%%struct.ll_closure %%v) {
entry:
    %%out = alloca %%struct.ll_string, align 8
    store %%struct.ll_string zeroinitializer, ptr %%out, align 8
    call void @ll_str_push_bytes(ptr %%out, ptr %s, i64 4)
    %%r = load %%struct.ll_string, ptr %%out, align 8
    ret %%struct.ll_string %%r
}`, mangled, mangled, mangled, mangled, fnLitSym, mangled, fnLitSym)
}

func (g *llvmEmitter) emitInterfaceHelpersLLVM(ifc *types.Interface) {
	mangled := ifc.Mangled()
	tyStr := g.llvmType(ifc)
	ifcLitSym := g.internString("<" + ifc.Name + ">").symbol

	for _, prefix := range []string{"ll_drop__", "ll_copy__", "ll_copy_p__", "ll_tostr__", "ll_tostr_p__"} {
		g.funcSet[prefix+mangled] = true
	}

	g.line(`define internal void @ll_drop__%s(ptr %%p) {
entry:
    %%is_null = icmp eq ptr %%p, null
    br i1 %%is_null, label %%done, label %%chk
chk:
    %%p_data = getelementptr inbounds %s, ptr %%p, i32 0, i32 0
    %%p_vt = getelementptr inbounds %s, ptr %%p, i32 0, i32 1
    %%p_own = getelementptr inbounds %s, ptr %%p, i32 0, i32 2
    %%own = load i1, ptr %%p_own, align 1
    %%data = load ptr, ptr %%p_data, align 8
    %%vt = load ptr, ptr %%p_vt, align 8
    %%c1 = icmp ne ptr %%data, null
    %%c2 = icmp ne ptr %%vt, null
    %%c3 = and i1 %%own, %%c1
    %%do_it = and i1 %%c3, %%c2
    br i1 %%do_it, label %%call_drop, label %%zero
call_drop:
    %%p_drop = getelementptr inbounds ptr, ptr %%vt, i64 0
    %%drop_fn = load ptr, ptr %%p_drop, align 8
    %%has_fn = icmp ne ptr %%drop_fn, null
    br i1 %%has_fn, label %%do_call, label %%zero
do_call:
    call void %%drop_fn(ptr %%data)
    br label %%zero
zero:
    store %s zeroinitializer, ptr %%p, align 8
    br label %%done
done:
    ret void
}

define internal void @ll_copy_p__%s(ptr %%dst, ptr %%src) {
entry:
    store %s zeroinitializer, ptr %%dst, align 8
    %%s_data_p = getelementptr inbounds %s, ptr %%src, i32 0, i32 0
    %%s_vt_p = getelementptr inbounds %s, ptr %%src, i32 0, i32 1
    %%data = load ptr, ptr %%s_data_p, align 8
    %%vt = load ptr, ptr %%s_vt_p, align 8
    %%c1 = icmp ne ptr %%data, null
    %%c2 = icmp ne ptr %%vt, null
    %%do_it = and i1 %%c1, %%c2
    br i1 %%do_it, label %%check_clone, label %%done
check_clone:
    %%p_clone = getelementptr inbounds ptr, ptr %%vt, i64 1
    %%clone_fn = load ptr, ptr %%p_clone, align 8
    %%has_fn = icmp ne ptr %%clone_fn, null
    br i1 %%has_fn, label %%clone_box, label %%done
clone_box:
    %%nd = call ptr %%clone_fn(ptr %%data)
    %%d_data_p = getelementptr inbounds %s, ptr %%dst, i32 0, i32 0
    %%d_vt_p = getelementptr inbounds %s, ptr %%dst, i32 0, i32 1
    %%d_own_p = getelementptr inbounds %s, ptr %%dst, i32 0, i32 2
    store ptr %%nd, ptr %%d_data_p, align 8
    store ptr %%vt, ptr %%d_vt_p, align 8
    store i1 true, ptr %%d_own_p, align 1
    br label %%done
done:
    ret void
}

define internal %s @ll_copy__%s(%s %%v) {
entry:
    %%src = alloca %s, align 8
    %%dst = alloca %s, align 8
    store %s %%v, ptr %%src, align 8
    call void @ll_copy_p__%s(ptr %%dst, ptr %%src)
    %%r = load %s, ptr %%dst, align 8
    ret %s %%r
}
`, mangled, tyStr, tyStr, tyStr, tyStr,
		mangled, tyStr, tyStr, tyStr, tyStr, tyStr, tyStr,
		tyStr, mangled, tyStr, tyStr, tyStr, tyStr, mangled, tyStr, tyStr)

	toStrMethodIdx := -1
	for idx, m := range ifc.Methods {
		if m.Name == "to_string" && len(m.Params) == 0 && m.ABIRet() != nil && m.ABIRet().Equals(types.TypeString) {
			toStrMethodIdx = idx + 2 // after drop_box, clone_box
			break
		}
	}
	g.line("define internal void @ll_tostr_p__%s(ptr %%out, ptr %%p) {", mangled)
	g.line("entry:")
	if toStrMethodIdx >= 0 {
		g.indentLine(1, "%%p_data = getelementptr inbounds %s, ptr %%p, i32 0, i32 0", tyStr)
		g.indentLine(1, "%%p_vt = getelementptr inbounds %s, ptr %%p, i32 0, i32 1", tyStr)
		g.indentLine(1, "%%data = load ptr, ptr %%p_data, align 8")
		g.indentLine(1, "%%vt = load ptr, ptr %%p_vt, align 8")
		g.indentLine(1, "%%has_vt = icmp ne ptr %%vt, null")
		g.indentLine(1, "br i1 %%has_vt, label %%call_m, label %%fallback")
		g.line("call_m:")
		g.indentLine(1, "%%p_fn = getelementptr inbounds ptr, ptr %%vt, i64 %d", toStrMethodIdx)
		g.indentLine(1, "%%fn = load ptr, ptr %%p_fn, align 8")
		g.indentLine(1, "%%s = call %%struct.ll_string %%fn(ptr %%data)")
		g.indentLine(1, "store %%struct.ll_string %%s, ptr %%out, align 8")
		g.indentLine(1, "ret void")
		g.line("fallback:")
	}
	g.indentLine(1, "store %%struct.ll_string zeroinitializer, ptr %%out, align 8")
	g.indentLine(1, "call void @ll_str_push_bytes(ptr %%out, ptr %s, i64 %d)", ifcLitSym, len(ifc.Name)+2)
	g.indentLine(1, "ret void")
	g.line("}")
	g.line(`define internal %%struct.ll_string @ll_tostr__%s(%s %%v) {
entry:
    %%p = alloca %s, align 8
    %%out = alloca %%struct.ll_string, align 8
    store %s %%v, ptr %%p, align 8
    call void @ll_tostr_p__%s(ptr %%out, ptr %%p)
    %%r = load %%struct.ll_string, ptr %%out, align 8
    ret %%struct.ll_string %%r
}`, mangled, tyStr, tyStr, tyStr, mangled)
}

func (g *llvmEmitter) emitLambdaEnvHelpersLLVM(li *sema.LambdaInfo) {
	envTy := "%struct." + li.EnvCName
	dropFn := li.EnvCName + "_drop"
	copyFn := li.EnvCName + "_copy"
	g.funcSet[dropFn] = true
	g.funcSet[copyFn] = true

	g.nextRegID = 0
	g.line("define internal void @%s(ptr %%raw) {", dropFn)
	g.line("entry:")
	g.indentLine(1, "%%is_null = icmp eq ptr %%raw, null")
	g.indentLine(1, "br i1 %%is_null, label %%done, label %%do_drop")
	g.line("do_drop:")
	for i := len(li.Captures) - 1; i >= 0; i-- {
		c := li.Captures[i]
		if !c.Type.IsPlain() {
			fp := g.newReg()
			g.indentLine(1, "%s = getelementptr inbounds %s, ptr %%raw, i32 0, i32 %d", fp, envTy, i)
			g.emitValueDropInline(fp, c.Type)
		}
	}
	g.indentLine(1, "call void @ll_free(ptr %%raw)")
	g.indentLine(1, "br label %%done")
	g.line("done:")
	g.indentLine(1, "ret void")
	g.line("}")

	canCopyAll := true
	for _, c := range li.Captures {
		if !CanCopyType(g.prog, c.Type) {
			canCopyAll = false
			break
		}
	}

	g.nextRegID = 0
	g.line("define internal ptr @%s(ptr %%raw) {", copyFn)
	g.line("entry:")
	if text := "cannot copy closure capturing non-copyable resource"; !canCopyAll || li.CopyPanics() {
		if li.CopyPanics() {
			text = sema.CopyChangingClosureMsg
		}
		msg := g.internString(text).symbol
		g.indentLine(1, "call void @ll_panic_cstr(ptr %s, ptr null, i32 0)", msg)
		g.indentLine(1, "unreachable")
	} else {
		g.indentLine(1, "%%is_null = icmp eq ptr %%raw, null")
		g.indentLine(1, "br i1 %%is_null, label %%ret_null, label %%do_copy")
		g.line("ret_null:")
		g.indentLine(1, "ret ptr null")
		g.line("do_copy:")
		g.indentLine(1, "%%sz_p = getelementptr %s, ptr null, i64 1", envTy)
		g.indentLine(1, "%%sz = ptrtoint ptr %%sz_p to i64")
		g.indentLine(1, "%%dst = call ptr @ll_alloc(i64 %%sz)")
		for i, c := range li.Captures {
			sf := g.newReg()
			df := g.newReg()
			g.indentLine(1, "%s = getelementptr inbounds %s, ptr %%raw, i32 0, i32 %d", sf, envTy, i)
			g.indentLine(1, "%s = getelementptr inbounds %s, ptr %%dst, i32 0, i32 %d", df, envTy, i)
			g.emitValueCopyInline(df, sf, c.Type)
		}
		g.indentLine(1, "ret ptr %%dst")
	}
	g.line("}")
}

func (g *llvmEmitter) emitVectorHelpersLLVM(vec *types.Vector) {
	mangled := vec.Mangled()
	tyStr := g.llvmType(vec)
	elem := vec.Elem
	elemTyStr := g.llvmType(elem)

	// 1. Drop
	g.funcSet["ll_drop__"+mangled] = true
	g.nextRegID = 0
	g.line("define internal void @ll_drop__%s(ptr %%v) {", mangled)
	g.line("entry:")
	g.indentLine(1, "%%is_null = icmp eq ptr %%v, null")
	g.indentLine(1, "br i1 %%is_null, label %%done, label %%chk")
	g.line("chk:")
	g.indentLine(1, "%%p_data = getelementptr inbounds %s, ptr %%v, i32 0, i32 0", tyStr)
	g.indentLine(1, "%%p_len = getelementptr inbounds %s, ptr %%v, i32 0, i32 1", tyStr)
	g.indentLine(1, "%%p_cap = getelementptr inbounds %s, ptr %%v, i32 0, i32 2", tyStr)
	g.indentLine(1, "%%data = load ptr, ptr %%p_data, align 8")
	g.indentLine(1, "%%len = load i64, ptr %%p_len, align 8")
	g.indentLine(1, "%%cap = load i64, ptr %%p_cap, align 8")
	g.indentLine(1, "%%c1 = icmp sgt i64 %%cap, 0")
	g.indentLine(1, "%%c2 = icmp ne ptr %%data, null")
	g.indentLine(1, "%%owned = and i1 %%c1, %%c2")
	g.indentLine(1, "br i1 %%owned, label %%drop_elems, label %%zero")
	g.line("drop_elems:")
	if !elem.IsPlain() {
		g.indentLine(1, "%%idx = alloca i64, align 8")
		g.indentLine(1, "store i64 %%len, ptr %%idx, align 8")
		g.indentLine(1, "br label %%loop_cond")
		g.line("loop_cond:")
		g.indentLine(1, "%%i = load i64, ptr %%idx, align 8")
		g.indentLine(1, "%%more = icmp sgt i64 %%i, 0")
		g.indentLine(1, "br i1 %%more, label %%loop_body, label %%free_buf")
		g.line("loop_body:")
		g.indentLine(1, "%%ni = sub i64 %%i, 1")
		g.indentLine(1, "store i64 %%ni, ptr %%idx, align 8")
		g.indentLine(1, "%%ep = getelementptr inbounds %s, ptr %%data, i64 %%ni", elemTyStr)
		g.emitValueDropInline("%ep", elem)
		g.indentLine(1, "br label %%loop_cond")
		g.line("free_buf:")
	}
	g.indentLine(1, "call void @ll_free(ptr %%data)")
	g.indentLine(1, "br label %%zero")
	g.line("zero:")
	g.indentLine(1, "store %s zeroinitializer, ptr %%v, align 8", tyStr)
	g.indentLine(1, "br label %%done")
	g.line("done:")
	g.indentLine(1, "ret void")
	g.line("}")

	// 2. Copy
	if CanCopyType(g.prog, vec) {
		g.funcSet["ll_copy_p__"+mangled] = true
		g.funcSet["ll_copy__"+mangled] = true
		g.nextRegID = 0
		g.line("define internal void @ll_copy_p__%s(ptr %%dst, ptr %%src) {", mangled)
		g.line("entry:")
		g.indentLine(1, "store %s zeroinitializer, ptr %%dst, align 8", tyStr)
		g.indentLine(1, "%%s_data_p = getelementptr inbounds %s, ptr %%src, i32 0, i32 0", tyStr)
		g.indentLine(1, "%%s_len_p = getelementptr inbounds %s, ptr %%src, i32 0, i32 1", tyStr)
		g.indentLine(1, "%%s_data = load ptr, ptr %%s_data_p, align 8")
		g.indentLine(1, "%%s_len = load i64, ptr %%s_len_p, align 8")
		g.indentLine(1, "%%nonempty = icmp sgt i64 %%s_len, 0")
		g.indentLine(1, "br i1 %%nonempty, label %%alloc, label %%done")
		g.line("alloc:")
		g.indentLine(1, "%%sz_p = getelementptr %s, ptr null, i64 %%s_len", elemTyStr)
		g.indentLine(1, "%%tot = ptrtoint ptr %%sz_p to i64")
		g.indentLine(1, "%%nd = call ptr @ll_alloc(i64 %%tot)")
		g.indentLine(1, "%%d_data_p = getelementptr inbounds %s, ptr %%dst, i32 0, i32 0", tyStr)
		g.indentLine(1, "%%d_len_p = getelementptr inbounds %s, ptr %%dst, i32 0, i32 1", tyStr)
		g.indentLine(1, "%%d_cap_p = getelementptr inbounds %s, ptr %%dst, i32 0, i32 2", tyStr)
		g.indentLine(1, "store ptr %%nd, ptr %%d_data_p, align 8")
		g.indentLine(1, "store i64 %%s_len, ptr %%d_len_p, align 8")
		g.indentLine(1, "store i64 %%s_len, ptr %%d_cap_p, align 8")
		g.indentLine(1, "%%idx = alloca i64, align 8")
		g.indentLine(1, "store i64 0, ptr %%idx, align 8")
		g.indentLine(1, "br label %%loop_cond")
		g.line("loop_cond:")
		g.indentLine(1, "%%i = load i64, ptr %%idx, align 8")
		g.indentLine(1, "%%more = icmp slt i64 %%i, %%s_len")
		g.indentLine(1, "br i1 %%more, label %%loop_body, label %%done")
		g.line("loop_body:")
		g.indentLine(1, "%%sp = getelementptr inbounds %s, ptr %%s_data, i64 %%i", elemTyStr)
		g.indentLine(1, "%%dp = getelementptr inbounds %s, ptr %%nd, i64 %%i", elemTyStr)
		g.emitValueCopyInline("%dp", "%sp", elem)
		g.indentLine(1, "%%ni = add i64 %%i, 1")
		g.indentLine(1, "store i64 %%ni, ptr %%idx, align 8")
		g.indentLine(1, "br label %%loop_cond")
		g.line("done:")
		g.indentLine(1, "ret void")
		g.line("}")
		g.line(`define internal %s @ll_copy__%s(%s %%v) {
entry:
    %%src = alloca %s, align 8
    %%dst = alloca %s, align 8
    store %s %%v, ptr %%src, align 8
    call void @ll_copy_p__%s(ptr %%dst, ptr %%src)
    %%r = load %s, ptr %%dst, align 8
    ret %s %%r
}`, tyStr, mangled, tyStr, tyStr, tyStr, tyStr, mangled, tyStr, tyStr)
	}

	// 3. ToString
	if CanToStringType(g.prog, vec) {
		g.funcSet["ll_tostr_p__"+mangled] = true
		g.funcSet["ll_tostr__"+mangled] = true
		g.nextRegID = 0
		g.line("define internal void @ll_tostr_p__%s(ptr %%out, ptr %%v) {", mangled)
		g.line("entry:")
		g.indentLine(1, "store %%struct.ll_string zeroinitializer, ptr %%out, align 8")
		g.emitPushLitToStrInline("%out", "[")
		g.indentLine(1, "%%p_data = getelementptr inbounds %s, ptr %%v, i32 0, i32 0", tyStr)
		g.indentLine(1, "%%p_len = getelementptr inbounds %s, ptr %%v, i32 0, i32 1", tyStr)
		g.indentLine(1, "%%data = load ptr, ptr %%p_data, align 8")
		g.indentLine(1, "%%len = load i64, ptr %%p_len, align 8")
		g.indentLine(1, "%%idx = alloca i64, align 8")
		g.indentLine(1, "store i64 0, ptr %%idx, align 8")
		g.indentLine(1, "br label %%loop_cond")
		g.line("loop_cond:")
		g.indentLine(1, "%%i = load i64, ptr %%idx, align 8")
		g.indentLine(1, "%%more = icmp slt i64 %%i, %%len")
		g.indentLine(1, "br i1 %%more, label %%loop_body, label %%done")
		g.line("loop_body:")
		g.indentLine(1, "%%gt0 = icmp sgt i64 %%i, 0")
		g.indentLine(1, "br i1 %%gt0, label %%add_sep, label %%add_elem")
		g.line("add_sep:")
		g.emitPushLitToStrInline("%out", ", ")
		g.indentLine(1, "br label %%add_elem")
		g.line("add_elem:")
		g.indentLine(1, "%%ep = getelementptr inbounds %s, ptr %%data, i64 %%i", elemTyStr)
		g.emitAppendValueToStrInline("%out", "%ep", elem)
		g.indentLine(1, "%%ni = add i64 %%i, 1")
		g.indentLine(1, "store i64 %%ni, ptr %%idx, align 8")
		g.indentLine(1, "br label %%loop_cond")
		g.line("done:")
		g.emitPushLitToStrInline("%out", "]")
		g.indentLine(1, "ret void")
		g.line("}")
		g.line(`define internal %%struct.ll_string @ll_tostr__%s(%s %%v) {
entry:
    %%p = alloca %s, align 8
    %%out = alloca %%struct.ll_string, align 8
    store %s %%v, ptr %%p, align 8
    call void @ll_tostr_p__%s(ptr %%out, ptr %%p)
    %%r = load %%struct.ll_string, ptr %%out, align 8
    ret %%struct.ll_string %%r
}`, mangled, tyStr, tyStr, tyStr, mangled)
	}
}

func (g *llvmEmitter) emitStoreOptSome(outPtr, src string, srcIsPtr bool, elem types.Type, opt *types.Optional) {
	elemTyStr := g.llvmType(elem)
	elemAlign := g.typeAlign(elem)
	optTyStr := g.llvmType(opt)
	storeInto := func(dstPtr string) {
		if srcIsPtr {
			g.emitValueCopyInline(dstPtr, src, elem)
		} else {
			g.indentLine(1, "store %s %s, ptr %s, align %d", elemTyStr, src, dstPtr, elemAlign)
		}
	}
	// Nested optionals flatten (`?(?T) -> ?T`), so an `?T` element is stored directly.
	if _, elemIsOpt := elem.(*types.Optional); elemIsOpt {
		storeInto(outPtr)
		return
	}
	if opt.IsBoxed() {
		szP := g.newReg()
		sz := g.newReg()
		box := g.newReg()
		g.indentLine(1, "%s = getelementptr %s, ptr null, i64 1", szP, elemTyStr)
		g.indentLine(1, "%s = ptrtoint ptr %s to i64", sz, szP)
		g.indentLine(1, "%s = call ptr @ll_alloc(i64 %s)", box, sz)
		storeInto(box)
		g.indentLine(1, "store ptr %s, ptr %s, align 8", box, outPtr)
		return
	}
	oHas := g.newReg()
	oVal := g.newReg()
	g.indentLine(1, "store %s zeroinitializer, ptr %s, align 8", optTyStr, outPtr)
	g.indentLine(1, "%s = getelementptr inbounds %s, ptr %s, i32 0, i32 0", oHas, optTyStr, outPtr)
	g.indentLine(1, "%s = getelementptr inbounds %s, ptr %s, i32 0, i32 1", oVal, optTyStr, outPtr)
	g.indentLine(1, "store i1 true, ptr %s, align 1", oHas)
	storeInto(oVal)
}

func (g *llvmEmitter) emitStackArrayHelpersLLVM(arr *types.StackArray) {
	mangled := arr.Mangled()
	tyStr := g.llvmType(arr)
	al := g.typeAlign(arr)
	elem := arr.Elem
	elemTyStr := g.llvmType(elem)

	// 1. Drop
	g.funcSet["ll_drop__"+mangled] = true
	g.nextRegID = 0
	g.line("define internal void @ll_drop__%s(ptr %%a) {", mangled)
	g.line("entry:")
	g.indentLine(1, "%%is_null = icmp eq ptr %%a, null")
	g.indentLine(1, "br i1 %%is_null, label %%done, label %%do_drop")
	g.line("do_drop:")
	if !elem.IsPlain() && arr.Size > 0 {
		g.indentLine(1, "%%p_elems = getelementptr inbounds %s, ptr %%a, i32 0, i32 0", tyStr)
		g.indentLine(1, "%%idx = alloca i64, align 8")
		g.indentLine(1, "store i64 %d, ptr %%idx, align 8", arr.Size)
		g.indentLine(1, "br label %%loop_cond")
		g.line("loop_cond:")
		g.indentLine(1, "%%i = load i64, ptr %%idx, align 8")
		g.indentLine(1, "%%more = icmp sgt i64 %%i, 0")
		g.indentLine(1, "br i1 %%more, label %%loop_body, label %%zero")
		g.line("loop_body:")
		g.indentLine(1, "%%ni = sub i64 %%i, 1")
		g.indentLine(1, "store i64 %%ni, ptr %%idx, align 8")
		g.indentLine(1, "%%ep = getelementptr inbounds [%d x %s], ptr %%p_elems, i64 0, i64 %%ni", arr.Size, elemTyStr)
		g.emitValueDropInline("%ep", elem)
		g.indentLine(1, "br label %%loop_cond")
		g.line("zero:")
	}
	g.indentLine(1, "store %s zeroinitializer, ptr %%a, align %d", tyStr, al)
	g.indentLine(1, "br label %%done")
	g.line("done:")
	g.indentLine(1, "ret void")
	g.line("}")

	// 2. Copy
	if CanCopyType(g.prog, arr) {
		g.funcSet["ll_copy_p__"+mangled] = true
		g.funcSet["ll_copy__"+mangled] = true
		g.nextRegID = 0
		g.line("define internal void @ll_copy_p__%s(ptr %%dst, ptr %%src) {", mangled)
		g.line("entry:")
		g.indentLine(1, "store %s zeroinitializer, ptr %%dst, align %d", tyStr, al)
		if arr.Size > 0 {
			g.indentLine(1, "%%s_elems = getelementptr inbounds %s, ptr %%src, i32 0, i32 0", tyStr)
			g.indentLine(1, "%%d_elems = getelementptr inbounds %s, ptr %%dst, i32 0, i32 0", tyStr)
			g.indentLine(1, "%%idx = alloca i64, align 8")
			g.indentLine(1, "store i64 0, ptr %%idx, align 8")
			g.indentLine(1, "br label %%loop_cond")
			g.line("loop_cond:")
			g.indentLine(1, "%%i = load i64, ptr %%idx, align 8")
			g.indentLine(1, "%%more = icmp slt i64 %%i, %d", arr.Size)
			g.indentLine(1, "br i1 %%more, label %%loop_body, label %%done")
			g.line("loop_body:")
			g.indentLine(1, "%%sp = getelementptr inbounds [%d x %s], ptr %%s_elems, i64 0, i64 %%i", arr.Size, elemTyStr)
			g.indentLine(1, "%%dp = getelementptr inbounds [%d x %s], ptr %%d_elems, i64 0, i64 %%i", arr.Size, elemTyStr)
			g.emitValueCopyInline("%dp", "%sp", elem)
			g.indentLine(1, "%%ni = add i64 %%i, 1")
			g.indentLine(1, "store i64 %%ni, ptr %%idx, align 8")
			g.indentLine(1, "br label %%loop_cond")
			g.line("done:")
		}
		g.indentLine(1, "ret void")
		g.line("}")
		g.line(`define internal %s @ll_copy__%s(%s %%v) {
entry:
    %%src = alloca %s, align %d
    %%dst = alloca %s, align %d
    store %s %%v, ptr %%src, align %d
    call void @ll_copy_p__%s(ptr %%dst, ptr %%src)
    %%r = load %s, ptr %%dst, align %d
    ret %s %%r
}`, tyStr, mangled, tyStr, tyStr, al, tyStr, al, tyStr, al, mangled, tyStr, al, tyStr)
	}

	// 3. ToString
	if CanToStringType(g.prog, arr) {
		g.funcSet["ll_tostr_p__"+mangled] = true
		g.funcSet["ll_tostr__"+mangled] = true
		g.nextRegID = 0
		g.line("define internal void @ll_tostr_p__%s(ptr %%out, ptr %%a) {", mangled)
		g.line("entry:")
		g.indentLine(1, "store %%struct.ll_string zeroinitializer, ptr %%out, align 8")
		g.emitPushLitToStrInline("%out", "[")
		if arr.Size > 0 {
			g.indentLine(1, "%%p_elems = getelementptr inbounds %s, ptr %%a, i32 0, i32 0", tyStr)
			g.indentLine(1, "%%idx = alloca i64, align 8")
			g.indentLine(1, "store i64 0, ptr %%idx, align 8")
			g.indentLine(1, "br label %%loop_cond")
			g.line("loop_cond:")
			g.indentLine(1, "%%i = load i64, ptr %%idx, align 8")
			g.indentLine(1, "%%more = icmp slt i64 %%i, %d", arr.Size)
			g.indentLine(1, "br i1 %%more, label %%loop_body, label %%done")
			g.line("loop_body:")
			g.indentLine(1, "%%gt0 = icmp sgt i64 %%i, 0")
			g.indentLine(1, "br i1 %%gt0, label %%add_sep, label %%add_elem")
			g.line("add_sep:")
			g.emitPushLitToStrInline("%out", ", ")
			g.indentLine(1, "br label %%add_elem")
			g.line("add_elem:")
			g.indentLine(1, "%%ep = getelementptr inbounds [%d x %s], ptr %%p_elems, i64 0, i64 %%i", arr.Size, elemTyStr)
			g.emitAppendValueToStrInline("%out", "%ep", elem)
			g.indentLine(1, "%%ni = add i64 %%i, 1")
			g.indentLine(1, "store i64 %%ni, ptr %%idx, align 8")
			g.indentLine(1, "br label %%loop_cond")
			g.line("done:")
		}
		g.emitPushLitToStrInline("%out", "]")
		g.indentLine(1, "ret void")
		g.line("}")
		g.line(`define internal %%struct.ll_string @ll_tostr__%s(%s %%v) {
entry:
    %%p = alloca %s, align %d
    %%out = alloca %%struct.ll_string, align 8
    store %s %%v, ptr %%p, align %d
    call void @ll_tostr_p__%s(ptr %%out, ptr %%p)
    %%r = load %%struct.ll_string, ptr %%out, align 8
    ret %%struct.ll_string %%r
}`, mangled, tyStr, tyStr, al, tyStr, al, mangled)
	}
}

func (g *llvmEmitter) emitStackArrayMethodsLLVM(arr *types.StackArray) {
	mangled := arr.Mangled()
	tyStr := g.llvmType(arr)
	al := g.typeAlign(arr)
	elem := arr.Elem
	elemTyStr := g.llvmType(elem)
	elemAlign := g.typeAlign(elem)

	if CanEqType(g.prog, elem) {
		g.funcSet["ll_arr_contains_p__"+mangled] = true
		g.funcSet["ll_arr_contains__"+mangled] = true
		g.nextRegID = 0
		g.line("define internal i1 @ll_arr_contains_p__%s(ptr %%a, ptr %%target) {", mangled)
		g.line("entry:")
		if arr.Size <= 0 {
			g.indentLine(1, "ret i1 false")
		} else {
			g.indentLine(1, "%%p_elems = getelementptr inbounds %s, ptr %%a, i32 0, i32 0", tyStr)
			g.indentLine(1, "%%idx = alloca i64, align 8")
			g.indentLine(1, "store i64 0, ptr %%idx, align 8")
			g.indentLine(1, "br label %%loop_cond")
			g.line("loop_cond:")
			g.indentLine(1, "%%i = load i64, ptr %%idx, align 8")
			g.indentLine(1, "%%more = icmp slt i64 %%i, %d", arr.Size)
			g.indentLine(1, "br i1 %%more, label %%loop_body, label %%ret_false")
			g.line("loop_body:")
			g.indentLine(1, "%%ep = getelementptr inbounds [%d x %s], ptr %%p_elems, i64 0, i64 %%i", arr.Size, elemTyStr)
			eq := g.emitValueEqInline("%ep", "%target", elem)
			g.indentLine(1, "br i1 %s, label %%ret_true, label %%next_iter", eq)
			g.line("next_iter:")
			g.indentLine(1, "%%ni = add i64 %%i, 1")
			g.indentLine(1, "store i64 %%ni, ptr %%idx, align 8")
			g.indentLine(1, "br label %%loop_cond")
			g.line("ret_true:")
			g.indentLine(1, "ret i1 true")
			g.line("ret_false:")
			g.indentLine(1, "ret i1 false")
		}
		g.line("}")
		g.line(`define internal i1 @ll_arr_contains__%s(%s %%a, %s %%target) {
entry:
    %%pa = alloca %s, align %d
    %%pt = alloca %s, align %d
    store %s %%a, ptr %%pa, align %d
    store %s %%target, ptr %%pt, align %d
    %%r = call i1 @ll_arr_contains_p__%s(ptr %%pa, ptr %%pt)
    ret i1 %%r
}`, mangled, tyStr, elemTyStr, tyStr, al, elemTyStr, elemAlign, tyStr, al, elemTyStr, elemAlign, mangled)
	}

	if CanCopyType(g.prog, elem) {
		g.funcSet["ll_arr_get__"+mangled] = true
		optElem := types.NewOptional(elem)
		optTyStr := g.llvmType(optElem)
		g.nextRegID = 0
		g.line("define internal %s @ll_arr_get__%s(%s %%a, i64 %%idx) {", optTyStr, mangled, tyStr)
		g.line("entry:")
		g.indentLine(1, "%%res = alloca %s, align 8", optTyStr)
		g.indentLine(1, "%%a_slot = alloca %s, align %d", tyStr, al)
		g.indentLine(1, "store %s %%a, ptr %%a_slot, align %d", tyStr, al)
		g.indentLine(1, "%%c1 = icmp slt i64 %%idx, 0")
		g.indentLine(1, "%%c2 = icmp sge i64 %%idx, %d", arr.Size)
		g.indentLine(1, "%%oob = or i1 %%c1, %%c2")
		g.indentLine(1, "br i1 %%oob, label %%ret_none, label %%ret_some")
		g.line("ret_none:")
		if optElem.IsBoxed() {
			g.indentLine(1, "store ptr null, ptr %%res, align 8")
		} else {
			g.indentLine(1, "store %s zeroinitializer, ptr %%res, align 8", optTyStr)
		}
		g.indentLine(1, "br label %%finish")
		g.line("ret_some:")
		g.indentLine(1, "%%p_data = getelementptr inbounds %s, ptr %%a_slot, i32 0, i32 0", tyStr)
		g.indentLine(1, "%%ep = getelementptr inbounds [%d x %s], ptr %%p_data, i64 0, i64 %%idx", arr.Size, elemTyStr)
		g.emitStoreOptSome("%res", "%ep", true, elem, optElem)
		g.indentLine(1, "br label %%finish")
		g.line("finish:")
		g.indentLine(1, "%%out = load %s, ptr %%res, align 8", optTyStr)
		g.indentLine(1, "ret %s %%out", optTyStr)
		g.line("}")
	}
}

func (g *llvmEmitter) emitTupleHelpersLLVM(tup *types.Tuple) {
	mangled := tup.Mangled()
	tyStr := g.llvmType(tup)
	al := g.typeAlign(tup)

	// 1. Drop
	if !tup.IsPlain() {
		g.funcSet["ll_drop__"+mangled] = true
		g.nextRegID = 0
		g.line("define internal void @ll_drop__%s(ptr %%p) {", mangled)
		g.line("entry:")
		g.indentLine(1, "%%is_null = icmp eq ptr %%p, null")
		g.indentLine(1, "br i1 %%is_null, label %%done, label %%do_drop")
		g.line("do_drop:")
		for i := len(tup.Elems) - 1; i >= 0; i-- {
			el := tup.Elems[i]
			if !el.IsPlain() {
				fp := g.newReg()
				g.indentLine(1, "%s = getelementptr inbounds %s, ptr %%p, i32 0, i32 %d", fp, tyStr, i)
				g.emitValueDropInline(fp, el)
			}
		}
		g.indentLine(1, "store %s zeroinitializer, ptr %%p, align %d", tyStr, al)
		g.indentLine(1, "br label %%done")
	g.line("done:")
	g.indentLine(1, "ret void")
	g.line("}")
	}
}

func (g *llvmEmitter) emitPointerHelpersFromDeclsLLVM() {
	for _, cd := range g.helperDecls {
		if g.funcSet[cd.fn] {
			continue
		}
		if strings.HasPrefix(cd.fn, "ll_drop__ptr_") || strings.HasPrefix(cd.fn, "ll_drop__ref_") {
			g.funcSet[cd.fn] = true
			g.line("define internal void @%s(ptr %%p) { ret void }", cd.fn)
		} else if strings.HasPrefix(cd.fn, "ll_copy_p__ptr_") || strings.HasPrefix(cd.fn, "ll_copy_p__ref_") {
			g.funcSet[cd.fn] = true
			g.line(`define internal void @%s(ptr %%dst, ptr %%src) {
entry:
    %%v = load ptr, ptr %%src, align 8
    store ptr %%v, ptr %%dst, align 8
    ret void
}`, cd.fn)
		} else if strings.HasPrefix(cd.fn, "ll_copy__ptr_") || strings.HasPrefix(cd.fn, "ll_copy__ref_") {
			g.funcSet[cd.fn] = true
			g.line("define internal ptr @%s(ptr %%v) { ret ptr %%v }", cd.fn)
		} else if strings.HasPrefix(cd.fn, "ll_eq_p__ptr_") || strings.HasPrefix(cd.fn, "ll_eq_p__ref_") {
			g.funcSet[cd.fn] = true
			g.line(`define internal i1 @%s(ptr %%a, ptr %%b) {
entry:
    %%va = load ptr, ptr %%a, align 8
    %%vb = load ptr, ptr %%b, align 8
    %%r = icmp eq ptr %%va, %%vb
    ret i1 %%r
}`, cd.fn)
		} else if strings.HasPrefix(cd.fn, "ll_eq__ptr_") || strings.HasPrefix(cd.fn, "ll_eq__ref_") {
			g.funcSet[cd.fn] = true
			g.line(`define internal i1 @%s(ptr %%a, ptr %%b) {
entry:
    %%r = icmp eq ptr %%a, %%b
    ret i1 %%r
}`, cd.fn)
		} else if strings.HasPrefix(cd.fn, "ll_hash_p__ptr_") || strings.HasPrefix(cd.fn, "ll_hash_p__ref_") {
			g.funcSet[cd.fn] = true
			g.line(`define internal i64 @%s(ptr %%p) {
entry:
    %%v = load ptr, ptr %%p, align 8
    %%i = ptrtoint ptr %%v to i64
    %%h = call i64 @ll_hash_mix64(i64 %%i)
    ret i64 %%h
}`, cd.fn)
		} else if strings.HasPrefix(cd.fn, "ll_hash__ptr_") || strings.HasPrefix(cd.fn, "ll_hash__ref_") {
			g.funcSet[cd.fn] = true
			g.line(`define internal i64 @%s(ptr %%v) {
entry:
    %%i = ptrtoint ptr %%v to i64
    %%h = call i64 @ll_hash_mix64(i64 %%i)
    ret i64 %%h
}`, cd.fn)
		} else if strings.HasPrefix(cd.fn, "ll_tostr_p__ptr_") || strings.HasPrefix(cd.fn, "ll_tostr_p__ref_") {
			g.funcSet[cd.fn] = true
			g.line(`define internal void @%s(ptr %%out, ptr %%p) {
entry:
    %%v = load ptr, ptr %%p, align 8
    call void @ll_tostr_ptr_p(ptr %%out, ptr %%v)
    ret void
}`, cd.fn)
		} else if strings.HasPrefix(cd.fn, "ll_tostr__ptr_") || strings.HasPrefix(cd.fn, "ll_tostr__ref_") {
			g.funcSet[cd.fn] = true
			g.line(`define internal %%struct.ll_string @%s(ptr %%v) {
entry:
    %%out = alloca %%struct.ll_string, align 8
    call void @ll_tostr_ptr_p(ptr %%out, ptr %%v)
    %%r = load %%struct.ll_string, ptr %%out, align 8
    ret %%struct.ll_string %%r
}`, cd.fn)
		}
	}
}

// emitSyscall emits ll_syscall6 for the target architecture/OS. It returns the result, or -errno
// on failure on every platform: macOS reports failure with the carry flag and a positive errno,
// which is negated here to match Linux.
func (g *llvmEmitter) emitSyscall() {
	g.funcSet["ll_syscall6"] = true
	params := "i64 %n, i64 %a1, i64 %a2, i64 %a3, i64 %a4, i64 %a5, i64 %a6"
	args := "i64 %n, i64 %a1, i64 %a2, i64 %a3, i64 %a4, i64 %a5, i64 %a6"
	var asm, constraints, pre string
	tgt := targetInfoForProg(g.prog)
	switch tgt.OSArch() {
	case "darwin/arm64":
		asm = `svc #0x80\0Ab.cc 1f\0Aneg x0, x0\0A1:`
		constraints = "={x0},{x16},{x0},{x1},{x2},{x3},{x4},{x5},~{x1},~{memory},~{cc}"
	case "linux/arm64":
		asm = "svc #0"
		constraints = "={x0},{x8},{x0},{x1},{x2},{x3},{x4},{x5},~{memory},~{cc}"
	case "linux/amd64":
		asm = "syscall"
		constraints = "={rax},{rax},{rdi},{rsi},{rdx},{r10},{r8},{r9},~{rcx},~{r11},~{memory},~{dirflag},~{fpsr},~{flags}"
	case "darwin/amd64":
		pre = "    %num = add i64 %n, 33554432\n"
		args = "i64 %num, i64 %a1, i64 %a2, i64 %a3, i64 %a4, i64 %a5, i64 %a6"
		asm = `syscall\0Ajnc 1f\0Anegq %rax\0A1:`
		constraints = "={rax},{rax},{rdi},{rsi},{rdx},{r10},{r8},{r9},~{rcx},~{r11},~{memory},~{dirflag},~{fpsr},~{flags}"
	default:
		g.raw("define internal i64 @ll_syscall6(" + params + ") {\nentry:\n    ret i64 -38\n}\n")
		return
	}
	g.raw("define internal i64 @ll_syscall6(" + params + ") {\nentry:\n" + pre +
		"    %r = call i64 asm sideeffect \"" + asm + "\", \"" + constraints + "\"(" + args + ")\n" +
		"    ret i64 %r\n}\n")
}
