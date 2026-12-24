package codegen

import (
	"strings"

	"lowlight/internal/manifest"
)

// emitThreadGlobals emits the runtime state shared by all threads and units, plus each thread's name.
func (g *llvmEmitter) emitThreadGlobals() {
	linkage, zero, null := "internal ", " 0", " null"
	switch g.unitMode {
	case UnitPackage:
		linkage, zero, null = "external ", "", ""
	case UnitLinkMain:
		linkage = ""
	}
	g.line("@ll_rt_threads = %sglobal i64%s, align 8", linkage, zero)
	g.line("@ll_rt_running = %sglobal i64%s, align 8", linkage, zero)
	g.line("@ll_rt_panicking = %sglobal i32%s, align 4", linkage, zero)
	g.line("@ll_rt_thread_name = %sthread_local global ptr%s, align 8", linkage, null)
	g.line("@ll_rt_locals = %sthread_local global ptr%s, align 8", linkage, null)
}

// declareThreadFns declares the OS functions the thread runtime calls.
func (g *llvmEmitter) declareThreadFns(tgt manifest.TargetInfo) {
	var sigs []string
	switch {
	case tgt.IsUnix:
		sigs = []string{
			"i32 @pthread_attr_init(ptr)", "i32 @pthread_attr_setstacksize(ptr, i64)", "i32 @pthread_attr_destroy(ptr)",
			"i32 @pthread_create(ptr, ptr, ptr, ptr)", "i32 @pthread_join(i64, ptr)", "i32 @pthread_detach(i64)",
			"i32 @pthread_mutex_init(ptr, ptr)", "i32 @pthread_mutex_destroy(ptr)", "i32 @pthread_mutex_lock(ptr)",
			"i32 @pthread_mutex_trylock(ptr)", "i32 @pthread_mutex_unlock(ptr)",
			"i32 @pthread_rwlock_init(ptr, ptr)", "i32 @pthread_rwlock_destroy(ptr)", "i32 @pthread_rwlock_rdlock(ptr)",
			"i32 @pthread_rwlock_tryrdlock(ptr)", "i32 @pthread_rwlock_wrlock(ptr)", "i32 @pthread_rwlock_trywrlock(ptr)",
			"i32 @pthread_rwlock_unlock(ptr)",
			"i32 @pthread_cond_init(ptr, ptr)", "i32 @pthread_cond_destroy(ptr)", "i32 @pthread_cond_signal(ptr)",
			"i32 @pthread_cond_broadcast(ptr)", "i32 @pthread_cond_wait(ptr, ptr)",
			"i32 @sched_yield()", "i32 @pause()", "void @flockfile(ptr)", "void @funlockfile(ptr)",
		}
		if tgt.OS == "darwin" {
			sigs = append(sigs, "i32 @pthread_cond_timedwait_relative_np(ptr, ptr, ptr)", "i32 @pthread_setname_np(ptr)")
		} else {
			sigs = append(sigs, "i32 @pthread_cond_timedwait(ptr, ptr, ptr)", "i32 @pthread_condattr_init(ptr)",
				"i32 @pthread_condattr_setclock(ptr, i32)", "i32 @pthread_condattr_destroy(ptr)")
		}
		if tgt.OS == "linux" {
			sigs = append(sigs, "i32 @pthread_setname_np(i64, ptr)", "i64 @pthread_self()", "i64 @strnlen(ptr, i64)")
		}
	case tgt.OS == "windows":
		sigs = []string{
			"ptr @CreateThread(ptr, " + g.cSizeType() + ", ptr, ptr, i32, ptr)", "i32 @WaitForSingleObject(ptr, i32)",
			"i32 @CloseHandle(ptr)", "i32 @SwitchToThread()", "void @Sleep(i32)", "i64 @GetTickCount64()",
			"void @AcquireSRWLockExclusive(ptr)", "void @ReleaseSRWLockExclusive(ptr)", "i8 @TryAcquireSRWLockExclusive(ptr)",
			"void @AcquireSRWLockShared(ptr)", "void @ReleaseSRWLockShared(ptr)", "i8 @TryAcquireSRWLockShared(ptr)",
			"i32 @SleepConditionVariableSRW(ptr, ptr, i32, i32)", "void @WakeConditionVariable(ptr)",
			"void @WakeAllConditionVariable(ptr)", "void @_lock_file(ptr)", "void @_unlock_file(ptr)",
		}
	}
	for _, sig := range sigs {
		name := sig[strings.IndexByte(sig, '@')+1 : strings.IndexByte(sig, '(')]
		g.declareBuiltin(name, "declare "+sig)
	}
}

// emitThreadRuntime emits the thread, lock, and panic-claiming functions. They match section 1b of
// the C11 runtime, whose comments explain them.
func (g *llvmEmitter) emitThreadRuntime() {
	tgt := targetInfoForProg(g.prog)
	isWindows := tgt.OS == "windows"
	str := func(s string) string { return g.internString(s).symbol }

	lockFile, unlockFile, hang := "", "", "    br label %claimed"
	switch {
	case tgt.IsUnix:
		lockFile, unlockFile = "    call void @flockfile(ptr %f)\n", "    call void @funlockfile(ptr %f)\n"
		hang = "    call i32 @pause()\n    br label %hang"
	case isWindows:
		lockFile, unlockFile = "    call void @_lock_file(ptr %f)\n", "    call void @_unlock_file(ptr %f)\n"
		hang = "    call void @Sleep(i32 -1)\n    br label %hang"
	}
	g.raw(strings.NewReplacer(
		"$LOCK", lockFile, "$UNLOCK", unlockFile, "$HANG", hang,
		"$IN", str(" in thread '"), "$QUOTE", str("'"), "$EMPTY", str(""), "$UNKNOWN", str("unknown"),
	).Replace(`define internal void @ll_lock_stream(ptr %f) {
entry:
$LOCK    ret void
}

define internal void @ll_unlock_stream(ptr %f) {
entry:
$UNLOCK    ret void
}

; Every panic calls this once its message is known. It does nothing: debuggers break here.
define internal void @ll_debug_panic(ptr %msg) cold noinline {
entry:
    call void asm sideeffect "", "r,~{memory}"(ptr %msg)
    ret void
}

; Returns the thread part of the panic message, as the arguments of "lowlight panic%s%s%s".
define internal { ptr, ptr, ptr } @ll_panic_begin() cold noinline {
entry:
    %was = atomicrmw xchg ptr @ll_rt_panicking, i32 1 acq_rel, align 4
    %first = icmp eq i32 %was, 0
    br i1 %first, label %claimed, label %hang
hang:
$HANG
claimed:
    %out = call ptr @ll_rt_stdout()
    call i32 @fflush(ptr %out)
    %n = load atomic i64, ptr @ll_rt_threads monotonic, align 8
    %single = icmp eq i64 %n, 0
    br i1 %single, label %unnamed, label %named
unnamed:
    ret { ptr, ptr, ptr } { ptr $EMPTY, ptr $EMPTY, ptr $EMPTY }
named:
    %own = load ptr, ptr @ll_rt_thread_name, align 8
    %foreign = icmp eq ptr %own, null
    %name = select i1 %foreign, ptr $UNKNOWN, ptr %own
    %r = insertvalue { ptr, ptr, ptr } { ptr $IN, ptr undef, ptr $QUOTE }, ptr %name, 1
    ret { ptr, ptr, ptr } %r
}

define internal void @ll_end_if_running(i32 %code) {
entry:
    %n = load atomic i64, ptr @ll_rt_running acquire, align 8
    %none = icmp eq i64 %n, 0
    br i1 %none, label %done, label %end
end:
    %out = call ptr @ll_rt_stdout()
    call i32 @fflush(ptr %out)
    call void @_Exit(i32 %code)
    unreachable
done:
    ret void
}

define internal i64 @ll_rt_thread_id() {
entry:
    %id = ptrtoint ptr @ll_rt_thread_name to i64
    ret i64 %id
}

define internal ptr @ll_rt_thread_locals() {
entry:
    ret ptr @ll_rt_locals
}

define internal void @ll_rt_note_kept(i64 %by) {
entry:
    atomicrmw add ptr @ll_rt_kept, i64 %by monotonic, align 8
    ret void
}
`))
	// Who std's locks record as their owner: 0 in release builds, which don't check for relocking.
	if g.prog.Release {
		g.sb.WriteString("define internal i64 @ll_rt_lock_owner() { ret i64 0 }\n")
	} else {
		g.sb.WriteString("define internal i64 @ll_rt_lock_owner() {\n    %id = call i64 @ll_rt_thread_id()\n    ret i64 %id\n}\n")
	}

	switch {
	case tgt.IsUnix:
		g.emitThreadLifecycle(tgt)
		g.emitPthreadLocks(tgt)
	case isWindows:
		g.emitThreadLifecycle(tgt)
		g.raw(win32Locks)
	default:
		g.raw(strings.ReplaceAll(noThreadLocks, "$WAIT", str("condition wait on a target without threads")))
	}
	g.emitDeadlines(tgt)
	for _, name := range []string{
		"thread_id", "lock_owner", "note_kept", "thread_locals", "thread_start", "thread_start_service", "thread_join", "thread_detach", "thread_yield",
		"mutex_new", "mutex_free", "mutex_lock", "mutex_try_lock", "mutex_unlock",
		"rwlock_new", "rwlock_free", "rwlock_read", "rwlock_try_read", "rwlock_read_unlock",
		"rwlock_write", "rwlock_try_write", "rwlock_write_unlock",
		"cond_new", "cond_free", "cond_wait", "cond_wait_timeout", "cond_notify_one", "cond_notify_all",
		"monotonic_nanos", "deadline", "time_left",
	} {
		g.funcSet["ll_rt_"+name] = true
		g.declaredFns["ll_rt_"+name] = true
	}
}

// emitDeadlines emits the monotonic clock and the timeout arithmetic built on it.
func (g *llvmEmitter) emitDeadlines(tgt manifest.TargetInfo) {
	now := "    ret i64 0\n"
	switch {
	case tgt.IsUnix:
		clock := "1"
		if tgt.OS == "darwin" {
			clock = "6"
		}
		now = `    %ts = alloca { i64, i64 }, align 8
    call i32 @clock_gettime(i32 ` + clock + `, ptr %ts)
    %p_nsec = getelementptr inbounds { i64, i64 }, ptr %ts, i32 0, i32 1
    %sec = load i64, ptr %ts, align 8
    %nsec = load i64, ptr %p_nsec, align 8
    %sec_ns = mul i64 %sec, 1000000000
    %now = add i64 %sec_ns, %nsec
    ret i64 %now
`
	case tgt.OS == "windows":
		now = `    %ms = call i64 @GetTickCount64()
    %now = mul i64 %ms, 1000000
    ret i64 %now
`
	}
	g.raw("define internal i64 @ll_rt_monotonic_nanos() {\nentry:\n" + now + `}

define internal i64 @ll_rt_deadline(i64 %nanos) {
entry:
    %now = call i64 @ll_rt_monotonic_nanos()
    %neg = icmp slt i64 %nanos, 0
    %ns = select i1 %neg, i64 0, i64 %nanos
    %room = sub i64 9223372036854775807, %now
    %over = icmp sgt i64 %ns, %room
    %sum = add i64 %now, %ns
    %res = select i1 %over, i64 9223372036854775807, i64 %sum
    ret i64 %res
}

define internal i64 @ll_rt_time_left(i64 %deadline) {
entry:
    %now = call i64 @ll_rt_monotonic_nanos()
    %left = sub i64 %deadline, %now
    %pos = icmp sgt i64 %left, 0
    %res = select i1 %pos, i64 %left, i64 0
    ret i64 %res
}
`)
}

// emitThreadLifecycle emits thread start, join, and detach for POSIX and Windows.
func (g *llvmEmitter) emitThreadLifecycle(tgt manifest.TargetInfo) {
	// A thread record: OS handle, entry, argument, state (0 running, 1 finished, 2 detached),
	// whether it is counted in ll_rt_running, signal stack, name.
	repl := []string{
		"$SIZE_T", g.cSizeType(),
		"$NUMBERED", g.internString("thread-%lld").symbol,
		"$CANNOT_JOIN", g.internString("cannot join thread").symbol,
	}
	strlen := "    %len = call i64 @strlen(ptr %label)\n"
	if g.cSizeType() == "i32" {
		strlen = "    %len32 = call i32 @strlen(ptr %label)\n    %len = zext i32 %len32 to i64\n"
	}
	repl = append(repl, "$STRLEN", strlen)
	if tgt.IsUnix {
		// stack_t is { ss_sp, ss_size, ss_flags } on macOS and { ss_sp, ss_flags, ss_size } on Linux.
		sizeOff, flagsOff, disable := "16", "8", "2"
		if tgt.OS == "darwin" {
			sizeOff, flagsOff, disable = "8", "16", "4"
		}
		// Debuggers show the OS's name of a thread. macOS names only the calling thread; Linux takes
		// 15 bytes at most.
		setName := ""
		switch tgt.OS {
		case "darwin":
			setName = "    call i32 @pthread_setname_np(ptr %p_name)\n"
		case "linux":
			setName = `    %short = alloca [16 x i8], align 1
    %short_len = call i64 @strnlen(ptr %p_name, i64 15)
    call void @llvm.memcpy.p0.p0.i64(ptr %short, ptr %p_name, i64 %short_len, i1 false)
    %short_end = getelementptr inbounds i8, ptr %short, i64 %short_len
    store i8 0, ptr %short_end, align 1
    %self = call i64 @pthread_self()
    call i32 @pthread_setname_np(i64 %self, ptr %short)
`
		}
		repl = append(repl,
			"$ALT", "65536",
			"$MAIN_RET", "ptr null", "$MAIN_TY", "ptr",
			"$SET_STACK", setName+strings.NewReplacer("$SIZE_OFF", sizeOff, "$FLAGS_OFF", flagsOff, "$DISABLE", disable).Replace(`    %ss = alloca [24 x i8], align 8
    call void @llvm.memset.p0.i64(ptr %ss, i8 0, i64 24, i1 false)
    %ss_size = getelementptr inbounds i8, ptr %ss, i64 $SIZE_OFF
    %ss_flags = getelementptr inbounds i8, ptr %ss, i64 $FLAGS_OFF
    %got = call i32 @sigaltstack(ptr null, ptr %ss)
    %flags = load i32, ptr %ss_flags, align 8
    %off = and i32 %flags, $DISABLE
    %is_off = icmp ne i32 %off, 0
    %is_got = icmp eq i32 %got, 0
    %own_stack = and i1 %is_off, %is_got
    br i1 %own_stack, label %set_stack, label %run
set_stack:
    %alt = getelementptr inbounds %ll_thread, ptr %th, i32 0, i32 5
    store ptr %alt, ptr %ss, align 8
    store i64 65536, ptr %ss_size, align 8
    store i32 0, ptr %ss_flags, align 8
    call i32 @sigaltstack(ptr %ss, ptr null)
    br label %run
run:
`),
			"$UNSET_STACK", `    br i1 %own_stack, label %unset_stack, label %finish
unset_stack:
    store i32 `+disable+`, ptr %ss_flags, align 8
    call i32 @sigaltstack(ptr %ss, ptr null)
    br label %finish
finish:
`,
			"$CREATE", `    %attr = alloca [128 x i8], align 16
    %attr_rc = call i32 @pthread_attr_init(ptr %attr)
    %attr_ok = icmp eq i32 %attr_rc, 0
    br i1 %attr_ok, label %create, label %fail
create:
    call i32 @pthread_attr_setstacksize(ptr %attr, i64 8388608)
    %rc = call i32 @pthread_create(ptr %th, ptr %attr, ptr @ll_thread_main, ptr %th)
    call i32 @pthread_attr_destroy(ptr %attr)
    %ok = icmp eq i32 %rc, 0
`,
			"$JOIN", `    %native = load i64, ptr %th, align 8
    %rc = call i32 @pthread_join(i64 %native, ptr null)
`,
			"$DETACH", `    %native = load i64, ptr %th, align 8
    call i32 @pthread_detach(i64 %native)
`,
		)
	} else {
		repl = append(repl,
			"$ALT", "0",
			"$MAIN_RET", "i32 0", "$MAIN_TY", "i32",
			"$SET_STACK", "", "$UNSET_STACK", "",
			"$CREATE", `    %native = call ptr @CreateThread(ptr null, `+g.cSizeType()+` 8388608, ptr @ll_thread_main, ptr %th, i32 65536, ptr null)
    store ptr %native, ptr %th, align 8
    %ok = icmp ne ptr %native, null
`,
			"$JOIN", `    %native = load ptr, ptr %th, align 8
    %rc = call i32 @WaitForSingleObject(ptr %native, i32 -1)
    call i32 @CloseHandle(ptr %native)
`,
			"$DETACH", `    %native = load ptr, ptr %th, align 8
    call i32 @CloseHandle(ptr %native)
`,
		)
	}
	g.raw(strings.NewReplacer(repl...).Replace(`%ll_thread = type { i64, ptr, ptr, i32, i32, [$ALT x i8], [0 x i8] }

define internal $MAIN_TY @ll_thread_main(ptr %th) {
entry:
    %p_name = getelementptr inbounds %ll_thread, ptr %th, i32 0, i32 6
    store ptr %p_name, ptr @ll_rt_thread_name, align 8
$SET_STACK    %p_entry = getelementptr inbounds %ll_thread, ptr %th, i32 0, i32 1
    %p_arg = getelementptr inbounds %ll_thread, ptr %th, i32 0, i32 2
    %fn = load ptr, ptr %p_entry, align 8
    %arg = load ptr, ptr %p_arg, align 8
    call void %fn(ptr %arg)
$UNSET_STACK    store ptr null, ptr @ll_rt_thread_name, align 8
    %p_state = getelementptr inbounds %ll_thread, ptr %th, i32 0, i32 3
    %p_counted = getelementptr inbounds %ll_thread, ptr %th, i32 0, i32 4
    %counted32 = load i32, ptr %p_counted, align 4
    %counted = zext i32 %counted32 to i64
    %old = atomicrmw xchg ptr %p_state, i32 1 acq_rel, align 4
    %detached = icmp eq i32 %old, 2
    br i1 %detached, label %release, label %done
release:
    call void @ll_free(ptr %th)
    br label %done
done:
    atomicrmw sub ptr @ll_rt_running, i64 %counted release, align 8
    ret $MAIN_RET
}

define internal ptr @ll_rt_thread_start(ptr %entry_fn, ptr %arg, ptr %name) {
    %th = call ptr @ll_thread_start(ptr %entry_fn, ptr %arg, ptr %name, i32 1)
    ret ptr %th
}

define internal ptr @ll_rt_thread_start_service(ptr %entry_fn, ptr %arg, ptr %name) {
    %th = call ptr @ll_thread_start(ptr %entry_fn, ptr %arg, ptr %name, i32 0)
    ret ptr %th
}

define internal ptr @ll_thread_start(ptr %entry_fn, ptr %arg, ptr %name, i32 %counted32) {
entry:
    %counted = zext i32 %counted32 to i64
    %numbered = alloca [32 x i8], align 1
    %before = atomicrmw add ptr @ll_rt_threads, i64 1 monotonic, align 8
    %n = add i64 %before, 1
    call i32 (ptr, $SIZE_T, ptr, ...) @snprintf(ptr %numbered, $SIZE_T 32, ptr $NUMBERED, i64 %n)
    %no_name = icmp eq ptr %name, null
    br i1 %no_name, label %build, label %check_name
check_name:
    %c0 = load i8, ptr %name, align 1
    %empty = icmp eq i8 %c0, 0
    %given = select i1 %empty, ptr %numbered, ptr %name
    br label %build
build:
    %label = phi ptr [ %numbered, %entry ], [ %given, %check_name ]
$STRLEN    %label_size = add i64 %len, 1
    %p_end = getelementptr %ll_thread, ptr null, i32 1
    %head = ptrtoint ptr %p_end to i64
    %size = add i64 %head, %label_size
    %th = call ptr @ll_alloc_uninit(i64 %size)
    %p_entry = getelementptr inbounds %ll_thread, ptr %th, i32 0, i32 1
    %p_arg = getelementptr inbounds %ll_thread, ptr %th, i32 0, i32 2
    %p_state = getelementptr inbounds %ll_thread, ptr %th, i32 0, i32 3
    %p_counted = getelementptr inbounds %ll_thread, ptr %th, i32 0, i32 4
    %p_name = getelementptr inbounds %ll_thread, ptr %th, i32 0, i32 6
    store ptr %entry_fn, ptr %p_entry, align 8
    store ptr %arg, ptr %p_arg, align 8
    store i32 0, ptr %p_state, align 4
    store i32 %counted32, ptr %p_counted, align 4
    call void @llvm.memcpy.p0.p0.i64(ptr %p_name, ptr %label, i64 %label_size, i1 false)
    atomicrmw add ptr @ll_rt_running, i64 %counted monotonic, align 8
$CREATE    br i1 %ok, label %started, label %fail
started:
    ret ptr %th
fail:
    atomicrmw sub ptr @ll_rt_running, i64 %counted monotonic, align 8
    call void @ll_free(ptr %th)
    ret ptr null
}

define internal void @ll_rt_thread_join(ptr %th) {
entry:
$JOIN    %ok = icmp eq i32 %rc, 0
    br i1 %ok, label %joined, label %fail
joined:
    call void @ll_free(ptr %th)
    ret void
fail:
    call void @ll_panic_cstr(ptr $CANNOT_JOIN, ptr null, i32 0)
    unreachable
}

define internal void @ll_rt_thread_detach(ptr %th) {
entry:
$DETACH    %p_state = getelementptr inbounds %ll_thread, ptr %th, i32 0, i32 3
    %old = atomicrmw xchg ptr %p_state, i32 2 acq_rel, align 4
    %finished = icmp eq i32 %old, 1
    br i1 %finished, label %release, label %done
release:
    call void @ll_free(ptr %th)
    br label %done
done:
    ret void
}
`))
}

// emitPthreadLocks emits the POSIX mutex, rwlock, and condition variable functions.
func (g *llvmEmitter) emitPthreadLocks(tgt manifest.TargetInfo) {
	str := func(s string) string { return g.internString(s).symbol }
	ebusy, etimedout := "16", "110"
	if tgt.OS == "darwin" {
		etimedout = "60"
	}
	g.raw(strings.ReplaceAll(`define internal void @ll_rt_thread_yield() {
entry:
    call i32 @sched_yield()
    ret void
}

define internal void @ll_sync_check(i32 %rc, ptr %msg) alwaysinline {
entry:
    %ok = icmp eq i32 %rc, 0
    %ok.e = call i1 @llvm.expect.i1(i1 %ok, i1 true)
    br i1 %ok.e, label %done, label %fail
fail:
    call void @ll_panic_cstr(ptr %msg, ptr null, i32 0)
    unreachable
done:
    ret void
}

define internal i32 @ll_sync_try(i32 %rc, ptr %msg) alwaysinline {
entry:
    %busy = icmp eq i32 %rc, $EBUSY
    br i1 %busy, label %held, label %check
held:
    ret i32 0
check:
    call void @ll_sync_check(i32 %rc, ptr %msg)
    ret i32 1
}
`, "$EBUSY", ebusy))

	// The sizes cover every supported libc: macOS has the largest mutex (64) and rwlock (200), and
	// condition variables are 48 bytes everywhere.
	create := func(name, size, init, what string) {
		g.raw(`define internal ptr @ll_rt_` + name + `_new() {
entry:
    %p = call ptr @ll_alloc(i64 ` + size + `)
` + init + `    call void @ll_sync_check(i32 %rc, ptr ` + str("cannot create "+what) + `)
    ret ptr %p
}

define internal void @ll_rt_` + name + `_free(ptr %p) {
entry:
    %rc = call i32 @pthread_` + name + `_destroy(ptr %p)
    call void @ll_sync_check(i32 %rc, ptr ` + str(what+" destroyed while in use") + `)
    call void @ll_free(ptr %p)
    ret void
}
`)
	}
	create("mutex", "64", "    %rc = call i32 @pthread_mutex_init(ptr %p, ptr null)\n", "mutex")
	create("rwlock", "208", "    %rc = call i32 @pthread_rwlock_init(ptr %p, ptr null)\n", "rwlock")
	condInit := "    %rc = call i32 @pthread_cond_init(ptr %p, ptr null)\n"
	if tgt.OS != "darwin" {
		condInit = `    %attr = alloca [16 x i8], align 8
    %rc_a = call i32 @pthread_condattr_init(ptr %attr)
    %rc_s = call i32 @pthread_condattr_setclock(ptr %attr, i32 1)
    %rc_i = call i32 @pthread_cond_init(ptr %p, ptr %attr)
    call i32 @pthread_condattr_destroy(ptr %attr)
    %rc_as = or i32 %rc_a, %rc_s
    %rc = or i32 %rc_as, %rc_i
`
	}
	create("cond", "64", condInit, "condition variable")

	for _, f := range []struct{ name, fn, msg string }{
		{"mutex_lock", "mutex_lock", "cannot lock mutex"},
		{"mutex_unlock", "mutex_unlock", "cannot unlock mutex"},
		{"rwlock_read", "rwlock_rdlock", "cannot lock rwlock"},
		{"rwlock_write", "rwlock_wrlock", "cannot lock rwlock"},
		{"rwlock_read_unlock", "rwlock_unlock", "cannot unlock rwlock"},
		{"rwlock_write_unlock", "rwlock_unlock", "cannot unlock rwlock"},
	} {
		g.raw(`define internal void @ll_rt_` + f.name + `(ptr %p) {
entry:
    %rc = call i32 @pthread_` + f.fn + `(ptr %p)
    call void @ll_sync_check(i32 %rc, ptr ` + str(f.msg) + `)
    ret void
}
`)
	}
	for _, f := range []struct{ name, fn, msg string }{
		{"mutex_try_lock", "mutex_trylock", "cannot lock mutex"},
		{"rwlock_try_read", "rwlock_tryrdlock", "cannot lock rwlock"},
		{"rwlock_try_write", "rwlock_trywrlock", "cannot lock rwlock"},
	} {
		g.raw(`define internal i32 @ll_rt_` + f.name + `(ptr %p) {
entry:
    %rc = call i32 @pthread_` + f.fn + `(ptr %p)
    %r = call i32 @ll_sync_try(i32 %rc, ptr ` + str(f.msg) + `)
    ret i32 %r
}
`)
	}

	deadline := `    %sec = sdiv i64 %ns, 1000000000
    %nsec = srem i64 %ns, 1000000000
`
	timedwait := "pthread_cond_timedwait_relative_np"
	if tgt.OS != "darwin" {
		deadline = `    call i32 @clock_gettime(i32 1, ptr %ts)
    %now_sec = load i64, ptr %ts, align 8
    %now_nsec = load i64, ptr %p_nsec, align 8
    %total = add i64 %ns, %now_nsec
    %add_sec = sdiv i64 %total, 1000000000
    %sec = add i64 %now_sec, %add_sec
    %nsec = srem i64 %total, 1000000000
`
		timedwait = "pthread_cond_timedwait"
	}
	g.raw(strings.NewReplacer(
		"$DEADLINE", deadline, "$TIMEDWAIT", timedwait, "$ETIMEDOUT", etimedout,
		"$MSG", str("cannot wait on condition variable"),
	).Replace(`define internal void @ll_rt_cond_notify_one(ptr %c) {
entry:
    call i32 @pthread_cond_signal(ptr %c)
    ret void
}

define internal void @ll_rt_cond_notify_all(ptr %c) {
entry:
    call i32 @pthread_cond_broadcast(ptr %c)
    ret void
}

define internal void @ll_rt_cond_wait(ptr %c, ptr %m) {
entry:
    %rc = call i32 @pthread_cond_wait(ptr %c, ptr %m)
    call void @ll_sync_check(i32 %rc, ptr $MSG)
    ret void
}

define internal i32 @ll_rt_cond_wait_timeout(ptr %c, ptr %m, i64 %nanos) {
entry:
    %ts = alloca { i64, i64 }, align 8
    %p_nsec = getelementptr inbounds { i64, i64 }, ptr %ts, i32 0, i32 1
    %neg = icmp slt i64 %nanos, 0
    %ns0 = select i1 %neg, i64 0, i64 %nanos
    %big = icmp sgt i64 %ns0, 1000000000000000000
    %ns = select i1 %big, i64 1000000000000000000, i64 %ns0
$DEADLINE    store i64 %sec, ptr %ts, align 8
    store i64 %nsec, ptr %p_nsec, align 8
    %rc = call i32 @$TIMEDWAIT(ptr %c, ptr %m, ptr %ts)
    %timed_out = icmp eq i32 %rc, $ETIMEDOUT
    br i1 %timed_out, label %expired, label %woken
expired:
    ret i32 0
woken:
    call void @ll_sync_check(i32 %rc, ptr $MSG)
    ret i32 1
}
`))
}

const win32Locks = `define internal void @ll_rt_thread_yield() {
entry:
    call i32 @SwitchToThread()
    ret void
}

define internal ptr @ll_rt_mutex_new() {
entry:
    %p = call ptr @ll_alloc(i64 8)
    ret ptr %p
}

define internal void @ll_rt_mutex_free(ptr %p) {
entry:
    call void @ll_free(ptr %p)
    ret void
}

define internal void @ll_rt_mutex_lock(ptr %p) {
entry:
    call void @AcquireSRWLockExclusive(ptr %p)
    ret void
}

define internal i32 @ll_rt_mutex_try_lock(ptr %p) {
entry:
    %got = call i8 @TryAcquireSRWLockExclusive(ptr %p)
    %ok = icmp ne i8 %got, 0
    %r = zext i1 %ok to i32
    ret i32 %r
}

define internal void @ll_rt_mutex_unlock(ptr %p) {
entry:
    call void @ReleaseSRWLockExclusive(ptr %p)
    ret void
}

define internal ptr @ll_rt_rwlock_new() {
entry:
    %p = call ptr @ll_alloc(i64 8)
    ret ptr %p
}

define internal void @ll_rt_rwlock_free(ptr %p) {
entry:
    call void @ll_free(ptr %p)
    ret void
}

define internal void @ll_rt_rwlock_read(ptr %p) {
entry:
    call void @AcquireSRWLockShared(ptr %p)
    ret void
}

define internal i32 @ll_rt_rwlock_try_read(ptr %p) {
entry:
    %got = call i8 @TryAcquireSRWLockShared(ptr %p)
    %ok = icmp ne i8 %got, 0
    %r = zext i1 %ok to i32
    ret i32 %r
}

define internal void @ll_rt_rwlock_read_unlock(ptr %p) {
entry:
    call void @ReleaseSRWLockShared(ptr %p)
    ret void
}

define internal void @ll_rt_rwlock_write(ptr %p) {
entry:
    call void @AcquireSRWLockExclusive(ptr %p)
    ret void
}

define internal i32 @ll_rt_rwlock_try_write(ptr %p) {
entry:
    %r = call i32 @ll_rt_mutex_try_lock(ptr %p)
    ret i32 %r
}

define internal void @ll_rt_rwlock_write_unlock(ptr %p) {
entry:
    call void @ReleaseSRWLockExclusive(ptr %p)
    ret void
}

define internal ptr @ll_rt_cond_new() {
entry:
    %p = call ptr @ll_alloc(i64 8)
    ret ptr %p
}

define internal void @ll_rt_cond_free(ptr %p) {
entry:
    call void @ll_free(ptr %p)
    ret void
}

define internal void @ll_rt_cond_notify_one(ptr %c) {
entry:
    call void @WakeConditionVariable(ptr %c)
    ret void
}

define internal void @ll_rt_cond_notify_all(ptr %c) {
entry:
    call void @WakeAllConditionVariable(ptr %c)
    ret void
}

define internal void @ll_rt_cond_wait(ptr %c, ptr %m) {
entry:
    call i32 @SleepConditionVariableSRW(ptr %c, ptr %m, i32 -1, i32 0)
    ret void
}

define internal i32 @ll_rt_cond_wait_timeout(ptr %c, ptr %m, i64 %nanos) {
entry:
    %pos = icmp sgt i64 %nanos, 0
    %less = sub i64 %nanos, 1
    %whole = sdiv i64 %less, 1000000
    %up = add i64 %whole, 1
    %ms0 = select i1 %pos, i64 %up, i64 0
    %capped = icmp sgt i64 %ms0, 2147483647
    %ms = select i1 %capped, i64 2147483647, i64 %ms0
    %ms32 = trunc i64 %ms to i32
    %rc = call i32 @SleepConditionVariableSRW(ptr %c, ptr %m, i32 %ms32, i32 0)
    %woken = icmp ne i32 %rc, 0
    %res = or i1 %woken, %capped
    %r = zext i1 %res to i32
    ret i32 %r
}
`

const noThreadLocks = `define internal void @ll_rt_thread_yield() { ret void }
define internal ptr @ll_rt_thread_start(ptr %entry_fn, ptr %arg, ptr %name) { ret ptr null }
define internal ptr @ll_rt_thread_start_service(ptr %entry_fn, ptr %arg, ptr %name) { ret ptr null }
define internal void @ll_rt_thread_join(ptr %th) { ret void }
define internal void @ll_rt_thread_detach(ptr %th) { ret void }
define internal ptr @ll_rt_mutex_new() {
    %p = call ptr @ll_alloc(i64 1)
    ret ptr %p
}
define internal void @ll_rt_mutex_free(ptr %p) {
    call void @ll_free(ptr %p)
    ret void
}
define internal void @ll_rt_mutex_lock(ptr %p) { ret void }
define internal i32 @ll_rt_mutex_try_lock(ptr %p) { ret i32 1 }
define internal void @ll_rt_mutex_unlock(ptr %p) { ret void }
define internal ptr @ll_rt_rwlock_new() {
    %p = call ptr @ll_alloc(i64 1)
    ret ptr %p
}
define internal void @ll_rt_rwlock_free(ptr %p) {
    call void @ll_free(ptr %p)
    ret void
}
define internal void @ll_rt_rwlock_read(ptr %p) { ret void }
define internal i32 @ll_rt_rwlock_try_read(ptr %p) { ret i32 1 }
define internal void @ll_rt_rwlock_read_unlock(ptr %p) { ret void }
define internal void @ll_rt_rwlock_write(ptr %p) { ret void }
define internal i32 @ll_rt_rwlock_try_write(ptr %p) { ret i32 1 }
define internal void @ll_rt_rwlock_write_unlock(ptr %p) { ret void }
define internal ptr @ll_rt_cond_new() {
    %p = call ptr @ll_alloc(i64 1)
    ret ptr %p
}
define internal void @ll_rt_cond_free(ptr %p) {
    call void @ll_free(ptr %p)
    ret void
}
define internal void @ll_rt_cond_notify_one(ptr %c) { ret void }
define internal void @ll_rt_cond_notify_all(ptr %c) { ret void }
define internal void @ll_rt_cond_wait(ptr %c, ptr %m) {
    call void @ll_panic_cstr(ptr $WAIT, ptr null, i32 0)
    unreachable
}
define internal i32 @ll_rt_cond_wait_timeout(ptr %c, ptr %m, i64 %nanos) { ret i32 0 }
`
