//go:build unix

package tests

import (
	"bufio"
	"io"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"lowlight/internal/driver"
)

// The thread that waits for signals doesn't keep top-level values from being destroyed at exit.
func TestInterruptTokenAtExit(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "interrupt_exit", `import "std/process"
define R struct [n: int]
bind R.drop = fn(&self): println("drop ${self.n}")
bind TOP = R[n: 1]
bind KEPT = process.keep(R[n: 2])
bind main = fn(): {
	let stop = process.interrupt_token()
	println("${TOP.n} ${KEPT.get().n} ${stop.is_cancelled()}")
}
`, "1 2 false\ndrop 1\ndrop 2")
}

// The first SIGTERM lets the program shut down by itself, destructors included; a second one ends it.
func TestInterruptToken(t *testing.T) {
	t.Parallel()
	const src = `
import "std/io"
import "std/process"
import "std/sync"
import "std/thread"
define R struct [n: int]
bind R.drop = fn(&self): println("drop ${self.n}")
bind KEPT = process.keep(R[n: 1])
bind flush = fn(): { let out = io.stdout(); let _ = out.flush() }
bind main = fn(): {
	let stop = process.interrupt_token()
	let scope = thread.Scope.child_of(stop)
	for(_ in 0..3): scope.spawn(cl(tok: sync.CancelToken): tok.wait())
	println("ready")
	flush()
	scope.wait()
	println("stopping ${KEPT.get().n}")
	if(args().len() > 1): { flush(); while(true): {} }
}
`
	for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
		dir := t.TempDir()
		bin := filepath.Join(dir, "app")
		if _, err := driver.Build(driver.Options{EntryPath: filepath.Join(dir, "app.ll"), SrcOverride: src, ProjectRoot: projectRoot(t), OutPath: bin, Backend: backend}); err != nil {
			t.Fatal(err)
		}
		run := func(args ...string) (string, error) {
			cmd := exec.Command(bin, args...)
			cmd.Env = append(cmd.Environ(), "LOWLIGHT_CHECK_LEAKS=1")
			out, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer time.AfterFunc(30*time.Second, func() { _ = cmd.Process.Kill() }).Stop()
			r := bufio.NewReader(out)
			line, _ := r.ReadString('\n')
			_ = cmd.Process.Signal(syscall.SIGTERM)
			if len(args) > 0 {
				next, _ := r.ReadString('\n')
				line += next
				_ = cmd.Process.Signal(syscall.SIGTERM)
			}
			rest, _ := io.ReadAll(r)
			return line + string(rest), cmd.Wait()
		}
		if out, err := run(); err != nil || out != "ready\nstopping 1\ndrop 1\n" {
			t.Errorf("%s: %v\n%s", backend, err, out)
		}
		if out, err := run("hang"); err == nil || err.Error() != "signal: terminated" || out != "ready\nstopping 1\n" {
			t.Errorf("%s, second signal: %v\n%s", backend, err, out)
		}
	}
}
