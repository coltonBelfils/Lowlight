package tests

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"lowlight/internal/driver"
)

// syncExterns declares the thread runtime the way std does.
const syncExterns = `
import "std/raw"

extern ll_rt_thread_start as thread_start: fn(entry: extern fn(raw.Ptr[u8]), arg: raw.Ptr[u8], name: raw.Ptr[u8]) raw.Ptr[u8]
extern ll_rt_thread_join as thread_join: fn(t: raw.Ptr[u8])
extern ll_rt_thread_detach as thread_detach: fn(t: raw.Ptr[u8])
extern ll_rt_thread_yield as thread_yield: fn()
extern ll_rt_thread_id as thread_id: fn() int
extern ll_rt_mutex_new as mutex_new: fn() raw.Ptr[u8]
extern ll_rt_mutex_free as mutex_free: fn(m: raw.Ptr[u8])
extern ll_rt_mutex_lock as mutex_lock: fn(m: raw.Ptr[u8])
extern ll_rt_mutex_try_lock as mutex_try_lock: fn(m: raw.Ptr[u8]) i32
extern ll_rt_mutex_unlock as mutex_unlock: fn(m: raw.Ptr[u8])
extern ll_rt_rwlock_new as rwlock_new: fn() raw.Ptr[u8]
extern ll_rt_rwlock_free as rwlock_free: fn(l: raw.Ptr[u8])
extern ll_rt_rwlock_read as rwlock_read: fn(l: raw.Ptr[u8])
extern ll_rt_rwlock_try_read as rwlock_try_read: fn(l: raw.Ptr[u8]) i32
extern ll_rt_rwlock_read_unlock as rwlock_read_unlock: fn(l: raw.Ptr[u8])
extern ll_rt_rwlock_write as rwlock_write: fn(l: raw.Ptr[u8])
extern ll_rt_rwlock_try_write as rwlock_try_write: fn(l: raw.Ptr[u8]) i32
extern ll_rt_rwlock_write_unlock as rwlock_write_unlock: fn(l: raw.Ptr[u8])
extern ll_rt_cond_new as cond_new: fn() raw.Ptr[u8]
extern ll_rt_cond_free as cond_free: fn(c: raw.Ptr[u8])
extern ll_rt_cond_wait as cond_wait: fn(c: raw.Ptr[u8], m: raw.Ptr[u8])
extern ll_rt_cond_wait_timeout as cond_wait_timeout: fn(c: raw.Ptr[u8], m: raw.Ptr[u8], nanos: int) i32
extern ll_rt_cond_notify_one as cond_notify_one: fn(c: raw.Ptr[u8])
extern ll_rt_cond_notify_all as cond_notify_all: fn(c: raw.Ptr[u8])
`

// syncProgram uses every primitive. Plain fields are protected only by the locks, so a lock that
// does not exclude loses updates or, under ThreadSanitizer, reports a race.
const syncProgram = syncExterns + `
define Shared struct [
	m: raw.Ptr[u8], rw: raw.Ptr[u8], c: raw.Ptr[u8], total: int, pair_a: int, pair_b: int, torn: int, turn: int, done: int, id: int,
]

bind adder = extern fn(arg: raw.Ptr[u8]): unsafe {
	let s = arg.cast[Shared]()
	for(i in 0..2000): {
		// Allocating on every thread checks the leak counter too.
		let text = "n${i}"
		mutex_lock((*s).m)
		(*s).total += text.len() - text.len() + 1
		mutex_unlock((*s).m)
		if(i % 8 == 0): {
			rwlock_write((*s).rw)
			(*s).pair_a += 1
			(*s).pair_b += 1
			rwlock_write_unlock((*s).rw)
		} else: {
			rwlock_read((*s).rw)
			let same = (*s).pair_a == (*s).pair_b
			rwlock_read_unlock((*s).rw)
			if(not same): { let _ = raw.atomic_add(raw.addr_of((*s).torn), 1, Ordering.relaxed) }
		}
	}
	let _ = sys_tls_available()
}

// Takes the odd turns; main takes the even ones.
bind ponger = extern fn(arg: raw.Ptr[u8]): unsafe {
	let s = arg.cast[Shared]()
	(*s).id = thread_id()
	mutex_lock((*s).m)
	while((*s).turn < 200): {
		if((*s).turn % 2 == 1): {
			(*s).turn += 1
			cond_notify_one((*s).c)
		} else: cond_wait((*s).c, (*s).m)
	}
	mutex_unlock((*s).m)
}

bind holder_probe = extern fn(arg: raw.Ptr[u8]): unsafe {
	let s = arg.cast[Shared]()
	(*s).total = int(mutex_try_lock((*s).m)) * 100 + int(rwlock_try_read((*s).rw)) * 10 + int(rwlock_try_write((*s).rw))
	if((*s).total % 100 >= 10): rwlock_read_unlock((*s).rw)
}

bind quick = extern fn(arg: raw.Ptr[u8]): unsafe {
	let _ = raw.atomic_add(raw.addr_of((*arg.cast[Shared]()).done), 1, Ordering.release)
}

bind main = fn(): unsafe {
	let s = raw.alloc[Shared](1)
	s.write(Shared[m: mutex_new(), rw: rwlock_new(), c: cond_new(), total: 0, pair_a: 0, pair_b: 0, torn: 0, turn: 0, done: 0, id: 0])
	let arg = s.cast[u8]()
	let threads = raw.alloc[raw.Ptr[u8]](4)
	for(i in 0..4): threads.add(i).write(thread_start(adder, arg, raw.null[u8]()))
	for(i in 0..4): thread_join(*threads.add(i))
	println("${(*s).total} ${(*s).pair_a} ${(*s).pair_b} ${(*s).torn}")

	let t = thread_start(ponger, arg, raw.c_str("ponger"))
	mutex_lock((*s).m)
	while((*s).turn < 200): {
		if((*s).turn % 2 == 0): {
			(*s).turn += 1
			cond_notify_all((*s).c)
		} else: cond_wait((*s).c, (*s).m)
	}
	mutex_unlock((*s).m)
	thread_join(t)
	println("${(*s).turn} ${(*s).id != thread_id()} ${thread_id() != 0}")

	// Held by main: the other thread gets neither the mutex nor the write lock, but can read.
	mutex_lock((*s).m)
	rwlock_read((*s).rw)
	thread_join(thread_start(holder_probe, arg, raw.null[u8]()))
	rwlock_read_unlock((*s).rw)
	print("${(*s).total} ")
	rwlock_write((*s).rw)
	thread_join(thread_start(holder_probe, arg, raw.null[u8]()))
	rwlock_write_unlock((*s).rw)
	println("${(*s).total}")

	// Nobody notifies, so waits time out, though a spurious wake-up may come first.
	for(nanos in [5000000, 0, -1]): while(cond_wait_timeout((*s).c, (*s).m, nanos) != i32(0)): {}
	mutex_unlock((*s).m)
	println("${mutex_try_lock((*s).m)} ${rwlock_try_write((*s).rw)}")
	mutex_unlock((*s).m)
	rwlock_write_unlock((*s).rw)

	for(i in 0..50): thread_detach(thread_start(quick, arg, raw.null[u8]()))
	while(raw.atomic_load(raw.addr_of((*s).done), Ordering.acquire) < 50): thread_yield()
	println("${(*s).done}")

	raw.free(threads)
	mutex_free((*s).m)
	rwlock_free((*s).rw)
	cond_free((*s).c)
	raw.free(s)
}
`

const syncWant = "8000 1000 1000 0\n200 true true\n10 0\n1 1\n50"

func TestRuntimeSync(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "runtime_sync", syncProgram, syncWant)
}

var llvmDefineRe = regexp.MustCompile(`(?m)^(define .*) \{$`)

// tsanBuilder returns a function that builds a program under ThreadSanitizer, or skips the test.
func tsanBuilder(t *testing.T) func(t *testing.T, backend driver.BackendKind, src string) string {
	t.Helper()
	clang, err := exec.LookPath("clang")
	if err != nil || runtime.GOOS == "windows" {
		t.Skip("needs clang with ThreadSanitizer")
	}
	probe := filepath.Join(t.TempDir(), "probe")
	cmd := exec.Command(clang, "-fsanitize=thread", "-x", "c", "-", "-o", probe)
	cmd.Stdin = strings.NewReader("int main(void) { return 0; }\n")
	if cmd.Run() != nil || exec.Command(probe).Run() != nil {
		t.Skip("ThreadSanitizer does not work here")
	}
	return func(t *testing.T, backend driver.BackendKind, src string) string {
		t.Helper()
		dir := t.TempDir()
		opts := driver.Options{EntryPath: filepath.Join(dir, "app.ll"), SrcOverride: src, ProjectRoot: projectRoot(t)}
		file, code := filepath.Join(dir, "unit.c"), ""
		var err error
		if backend == driver.BackendLLVM {
			file = filepath.Join(dir, "unit.ll")
			code, _, err = driver.EmitLLVM(opts)
			code = llvmDefineRe.ReplaceAllString(code, "$1 sanitize_thread {")
		} else {
			code, _, err = driver.EmitC(opts)
		}
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(code), 0o644); err != nil {
			t.Fatal(err)
		}
		bin := filepath.Join(dir, "app")
		args := []string{"-g", "-O1", "-fno-strict-aliasing", "-Wno-override-module", "-fsanitize=thread", file, "-o", bin, "-lm", "-ldl", "-lpthread"}
		if out, err := exec.Command(clang, args...).CombinedOutput(); err != nil {
			t.Fatalf("[%s] clang: %v\n%s", backend, err, out)
		}
		return bin
	}
}

// runThreaded runs a program normally (both backends, debug and release) and under ThreadSanitizer.
func runThreaded(t *testing.T, name, src, want string) {
	t.Helper()
	t.Run(name, func(t *testing.T) {
		runAtomicProgram(t, name, src, want)
		t.Run("tsan", func(t *testing.T) {
			build := tsanBuilder(t)
			for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
				cmd := exec.Command(build(t, backend, src))
				cmd.Env = append(os.Environ(), "TSAN_OPTIONS=halt_on_error=1", "LOWLIGHT_CHECK_LEAKS=1")
				out, err := cmd.CombinedOutput()
				if err != nil || strings.TrimSpace(string(out)) != want {
					t.Errorf("[%s] %v\n%s", backend, err, out)
				}
			}
		})
	})
}

// The LLVM backend does not mark functions for ThreadSanitizer, so this adds the attribute itself.
func TestRuntimeSyncThreadSanitizer(t *testing.T) {
	t.Parallel()
	build := tsanBuilder(t)
	for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
		cmd := exec.Command(build(t, backend, syncProgram))
		cmd.Env = append(os.Environ(), "TSAN_OPTIONS=halt_on_error=1", "LOWLIGHT_CHECK_LEAKS=1")
		out, err := cmd.CombinedOutput()
		if err != nil || strings.TrimSpace(string(out)) != syncWant {
			t.Errorf("[%s] %v\n%s", backend, err, out)
		}

		// The same program without its mutex must be caught, or the run above proves nothing.
		racy := strings.ReplaceAll(strings.ReplaceAll(syncProgram, "\t\tmutex_lock((*s).m)\n", ""), "+ 1\n\t\tmutex_unlock((*s).m)\n", "+ 1\n")
		// On macOS ThreadSanitizer can deadlock when it reports a race while another thread is in dlopen.
		racy = strings.ReplaceAll(racy, "\tlet _ = sys_tls_available()\n", "")
		cmd = exec.Command(build(t, backend, racy))
		cmd.Env = append(os.Environ(), "TSAN_OPTIONS=halt_on_error=1")
		if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "data race") {
			t.Errorf("[%s] ThreadSanitizer missed a data race: %v\n%s", backend, err, out)
		}
	}
}

// runSync runs a program on both backends without sanitizers and checks its exit code.
func runSync(t *testing.T, src string, wantCode int, check func(t *testing.T, stdout, stderr string)) {
	t.Helper()
	for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
		t.Run(string(backend), func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code, err := driver.Run(driver.Options{
				EntryPath:   filepath.Join(t.TempDir(), "sync.ll"),
				SrcOverride: syncExterns + src,
				ProjectRoot: projectRoot(t),
				Backend:     backend,
				Env:         []string{"LOWLIGHT_CHECK_LEAKS=1"},
			}, nil, &stdout, &stderr)
			if err != nil || code != wantCode {
				t.Fatalf("exit code %d, want %d, err %v\nstdout:\n%s\nstderr:\n%s", code, wantCode, err, stdout.String(), stderr.String())
			}
			check(t, stdout.String(), stderr.String())
		})
	}
}

// Eight threads panic together: one message, naming its thread, and earlier output is kept.
func TestRuntimeSyncOnePanicMessage(t *testing.T) {
	t.Parallel()
	runSync(t, `
bind boom = extern fn(arg: raw.Ptr[u8]): unsafe {
	let go = arg.cast[int]()
	let _ = raw.atomic_add(go, 1, Ordering.seq_cst)
	while(raw.atomic_load(go, Ordering.seq_cst) < 8): thread_yield()
	panic("boom")
}

bind main = fn(): unsafe {
	print("before")
	let go = raw.alloc[int](1)
	let last = raw.null[u8]()
	for(_ in 0..8): last = thread_start(boom, go.cast[u8](), raw.c_str("worker"))
	thread_join(last)
	while(true): thread_yield()
}
`, 1, func(t *testing.T, stdout, stderr string) {
		if stdout != "before" || strings.Count(stderr, "lowlight panic") != 1 || !strings.HasPrefix(stderr, "lowlight panic in thread 'worker' at ") || !strings.HasSuffix(stderr, ": boom\n") {
			t.Errorf("stdout %q, stderr %q", stdout, stderr)
		}
	})
}

// Unnamed threads are numbered, main is "main" once there are threads, and traps name theirs too.
func TestRuntimeSyncPanicThreadNames(t *testing.T) {
	t.Parallel()
	runSync(t, `
bind trap = extern fn(arg: raw.Ptr[u8]): {
	let xs = [1, 2]
	println("${xs[unsafe *arg.cast[int]()]}")
}

bind main = fn(): unsafe {
	let i = 5
	thread_join(thread_start(trap, raw.addr_of(i).cast[u8](), raw.null[u8]()))
}
`, 1, func(t *testing.T, _, stderr string) {
		if !strings.HasPrefix(stderr, "lowlight panic in thread 'thread-1' at ") || !strings.Contains(stderr, "index 5 out of bounds for length 2") {
			t.Errorf("stderr %q", stderr)
		}
	})
	runSync(t, `
bind idle = extern fn(arg: raw.Ptr[u8]): {}

bind main = fn(): unsafe {
	thread_join(thread_start(idle, raw.null[u8](), raw.null[u8]()))
	panic("late")
}
`, 1, func(t *testing.T, _, stderr string) {
		if !strings.HasPrefix(stderr, "lowlight panic in thread 'main' at ") {
			t.Errorf("stderr %q", stderr)
		}
	})
}

// While another thread runs, detached or not, the end of main skips destruction and leak checking,
// and keeps both buffered output and the exit code.
func TestRuntimeSyncRunningAtExit(t *testing.T) {
	t.Parallel()
	const src = `
define Noisy struct [tag: string]
bind Noisy.drop = fn(&self): println("dropped ${self.tag}")
bind make_noisy = fn() Noisy: Noisy[tag: "top".copy()]
bind top = make_noisy()

bind forever = extern fn(arg: raw.Ptr[u8]): while(true): unsafe thread_yield()
bind brief = extern fn(arg: raw.Ptr[u8]): {}

bind main = fn() int: unsafe {
	println("end ${top.tag}")
	let t = thread_start(WHICH, raw.null[u8](), raw.null[u8]())
	FINISH(t)
	RC
}
`
	program := func(which, finish, rc string) string {
		return strings.NewReplacer("WHICH", which, "FINISH", finish, "RC", rc).Replace(src)
	}
	for _, finish := range []string{"thread_detach", "let _ = "} {
		runSync(t, program("forever", finish, "7"), 7, func(t *testing.T, stdout, _ string) {
			if stdout != "end top\n" {
				t.Errorf("%s: stdout %q", finish, stdout)
			}
		})
	}
	runSync(t, program("brief", "thread_join", "0"), 0, func(t *testing.T, stdout, _ string) {
		if stdout != "end top\ndropped top\n" {
			t.Errorf("stdout %q", stdout)
		}
	})
}

// A stack overflow is reported on any thread, and threads get a main-sized stack.
func TestRuntimeSyncThreadStack(t *testing.T) {
	t.Parallel()
	const src = `
bind deep = fn(n: int) int: if(n == 0): 0 else: deep(n - 1) + n % 3
bind recurse = extern fn(arg: raw.Ptr[u8]): println("${deep(unsafe *arg.cast[int]()) > 0}")

bind main = fn(): unsafe {
	let n = DEPTH
	thread_join(thread_start(recurse, raw.addr_of(n).cast[u8](), raw.null[u8]()))
}
`
	runSync(t, strings.Replace(src, "DEPTH", "20000", 1), 0, func(t *testing.T, stdout, _ string) {
		if stdout != "true\n" {
			t.Errorf("stdout %q", stdout)
		}
	})
	runSync(t, strings.Replace(src, "DEPTH", "1000000000", 1), 101, func(t *testing.T, _, stderr string) {
		if !strings.Contains(stderr, "stack overflow") {
			t.Errorf("stderr %q", stderr)
		}
	})
}

// println writes a line and its newline together.
func TestRuntimeSyncWholeLines(t *testing.T) {
	t.Parallel()
	runSync(t, `
bind talk = extern fn(arg: raw.Ptr[u8]): for(_ in 0..2000): println("abcdefgh")

bind main = fn(): unsafe {
	let threads = raw.alloc[raw.Ptr[u8]](4)
	for(i in 0..4): threads.add(i).write(thread_start(talk, raw.null[u8](), raw.null[u8]()))
	for(i in 0..4): thread_join(*threads.add(i))
	raw.free(threads)
}
`, 0, func(t *testing.T, stdout, _ string) {
		if stdout != strings.Repeat("abcdefgh\n", 8000) {
			t.Errorf("torn lines in %d bytes of output", len(stdout))
		}
	})
}

// A panic on a thread the test started ends the run instead of jumping to the test's frame.
func TestRuntimeSyncWorkerPanicEndsTestRun(t *testing.T) {
	t.Parallel()
	src := syncExterns + `
bind boom = extern fn(arg: raw.Ptr[u8]): panic("boom")

@test("own panic")
bind test_a = fn(): panic("mine")

@test("worker panic")
bind test_b = fn(): unsafe thread_join(thread_start(boom, raw.null[u8](), raw.c_str("worker")))

@test("never reached")
bind test_c = fn(): {}
`
	for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
		entry := filepath.Join(t.TempDir(), "worker_test.ll")
		if err := os.WriteFile(entry, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		code, err := driver.Test(driver.Options{EntryPath: entry, ProjectRoot: projectRoot(t), Backend: backend, TestMode: true}, &stdout, &stderr)
		out := stdout.String() + stderr.String()
		if err != nil || code == 0 || !strings.Contains(out, "--- FAIL: own panic") ||
			!strings.Contains(out, "lowlight panic in thread 'worker' at ") || strings.Contains(out, "RUN   never reached") {
			t.Errorf("[%s] code %d, err %v:\n%s", backend, code, err, out)
		}
	}
}
