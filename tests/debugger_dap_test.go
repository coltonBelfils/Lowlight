package tests

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"lowlight/internal/debugger"
)

var (
	cliOnce sync.Once
	cliBin  string
	cliErr  error
)

// lowlightCLI builds the lowlight command once for all tests.
func lowlightCLI(t *testing.T) string {
	t.Helper()
	cliOnce.Do(func() {
		dir, err := os.MkdirTemp("", "lowlight-cli")
		if err != nil {
			cliErr = err
			return
		}
		cliBin = filepath.Join(dir, "lowlight")
		build := exec.Command("go", "build", "-o", cliBin, "./cmd/lowlight")
		build.Dir = projectRoot(t)
		if out, err := build.CombinedOutput(); err != nil {
			cliErr = fmt.Errorf("go build: %v\n%s", err, out)
		}
	})
	if cliErr != nil {
		t.Fatal(cliErr)
	}
	return cliBin
}

// dapClient drives `lowlight dap` the way an editor does.
type dapClient struct {
	t        *testing.T
	cmd      *exec.Cmd
	in       io.WriteCloser
	seq      int
	messages chan map[string]any
	// responses holds the responses that came while the client waited for something else.
	responses map[int]map[string]any
	log       []string
	pid       int // of the program, from the process event
}

func startDAP(t *testing.T, dir string) *dapClient {
	t.Helper()
	if _, err := debugger.FindDAP(); err != nil {
		t.Skip("lldb-dap not found")
	}
	cmd := exec.Command(lowlightCLI(t), "dap")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "LOWLIGHT_CACHE="+t.TempDir(), "LOWLIGHT_ROOT="+projectRoot(t))
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	c := &dapClient{t: t, cmd: cmd, in: in, messages: make(chan map[string]any, 100), responses: map[int]map[string]any{}}
	go func() {
		defer close(c.messages)
		r := bufio.NewReader(out)
		for {
			length := -1
			for {
				line, err := r.ReadString('\n')
				if err != nil {
					return
				}
				line = strings.TrimSpace(line)
				if line == "" && length >= 0 {
					break
				}
				if v, ok := strings.CutPrefix(line, "Content-Length:"); ok {
					length, _ = strconv.Atoi(strings.TrimSpace(v))
				}
			}
			body := make([]byte, length)
			if _, err := io.ReadFull(r, body); err != nil {
				return
			}
			var m map[string]any
			if err := json.Unmarshal(body, &m); err != nil {
				t.Errorf("bad message %s", body)
				return
			}
			c.messages <- m
		}
	}()
	t.Cleanup(func() {
		_ = in.Close()
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			_ = cmd.Process.Kill()
			t.Errorf("lowlight dap did not exit after its input closed\n%s", stderr.String())
		}
		if c.pid != 0 {
			time.Sleep(200 * time.Millisecond)
			if syscall.Kill(c.pid, 0) == nil {
				_ = syscall.Kill(c.pid, syscall.SIGKILL)
				t.Errorf("the program (pid %d) is still running", c.pid)
			}
		}
		if t.Failed() {
			t.Logf("messages:\n%s\nstderr:\n%s", strings.Join(c.log, "\n"), stderr.String())
		}
	})
	return c
}

func (c *dapClient) send(command string, args map[string]any) int {
	c.t.Helper()
	c.seq++
	body, _ := json.Marshal(map[string]any{"seq": c.seq, "type": "request", "command": command, "arguments": args})
	c.log = append(c.log, "-> "+string(body))
	if _, err := fmt.Fprintf(c.in, "Content-Length: %d\r\n\r\n%s", len(body), body); err != nil {
		c.t.Fatal(err)
	}
	return c.seq
}

// next waits for a message that match accepts.
func (c *dapClient) next(what string, match func(m map[string]any) bool) map[string]any {
	c.t.Helper()
	timeout := time.After(90 * time.Second)
	for {
		select {
		case m, ok := <-c.messages:
			if !ok {
				c.t.Fatalf("the adapter ended while waiting for %s", what)
			}
			b, _ := json.Marshal(m)
			c.log = append(c.log, "<- "+string(b))
			if m["event"] == "process" {
				c.pid = int(obj(m, "body")["systemProcessId"].(float64))
			}
			if match(m) {
				return m
			}
			if m["type"] == "response" {
				c.responses[int(m["request_seq"].(float64))] = m
			}
		case <-timeout:
			c.t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func (c *dapClient) event(name string) map[string]any {
	c.t.Helper()
	return c.next("event "+name, func(m map[string]any) bool { return m["event"] == name })
}

// request sends a request and returns its response, which must succeed.
func (c *dapClient) request(command string, args map[string]any) map[string]any {
	c.t.Helper()
	r := c.response(c.send(command, args))
	if r["success"] != true {
		c.t.Fatalf("%s failed: %v", command, r["message"])
	}
	return obj(r, "body")
}

func (c *dapClient) response(seq int) map[string]any {
	c.t.Helper()
	if r, ok := c.responses[seq]; ok {
		return r
	}
	return c.next(fmt.Sprintf("response to %d", seq), func(m map[string]any) bool {
		return m["type"] == "response" && int(m["request_seq"].(float64)) == seq
	})
}

func obj(m map[string]any, key string) map[string]any {
	o, _ := m[key].(map[string]any)
	return o
}

func list(m map[string]any, key string) []map[string]any {
	var out []map[string]any
	items, _ := m[key].([]any)
	for _, it := range items {
		if o, ok := it.(map[string]any); ok {
			out = append(out, o)
		}
	}
	return out
}

// begin initializes a session and sends launch or attach with args, breakpoints at lines of
// app.ll and the exception filters; it returns the initialize response's capabilities.
func (c *dapClient) begin(dir, command string, args map[string]any, lines []int, filters []string) map[string]any {
	c.t.Helper()
	caps := c.request("initialize", map[string]any{"adapterID": "lowlight", "linesStartAt1": true, "columnsStartAt1": true, "pathFormat": "path"})
	launch := c.send(command, args)
	c.event("initialized")
	var bps []any
	for _, l := range lines {
		bps = append(bps, map[string]any{"line": l})
	}
	set := c.request("setBreakpoints", map[string]any{"source": map[string]any{"path": filepath.Join(dir, "app.ll")}, "breakpoints": bps})
	for _, bp := range list(set, "breakpoints") {
		if bp["verified"] != true {
			c.t.Errorf("breakpoint not verified: %v", bp)
		}
	}
	c.request("setExceptionBreakpoints", map[string]any{"filters": filters})
	c.request("configurationDone", map[string]any{})
	if r := c.response(launch); r["success"] != true {
		c.t.Fatalf("%s failed: %v", command, r["message"])
	}
	return caps
}

// stop waits for the program to stop and returns the stopped event's body and the top frame
// with source in the program.
func (c *dapClient) stop() (body, frame map[string]any) {
	c.t.Helper()
	body = obj(c.event("stopped"), "body")
	frames := list(c.request("stackTrace", map[string]any{"threadId": body["threadId"]}), "stackFrames")
	for _, f := range frames {
		if f["presentationHint"] != "subtle" {
			return body, f
		}
	}
	c.t.Fatalf("no frame of the program in %v", frames)
	return nil, nil
}

// locals returns the variables of frame as name -> value.
func (c *dapClient) locals(frame map[string]any) map[string]string {
	c.t.Helper()
	vars := map[string]string{}
	for _, scope := range list(c.request("scopes", map[string]any{"frameId": frame["id"]}), "scopes") {
		if scope["name"] == "Registers" {
			c.t.Errorf("the registers are shown")
		}
		if scope["name"] != "Locals" {
			continue
		}
		for _, v := range list(c.request("variables", map[string]any{"variablesReference": scope["variablesReference"]}), "variables") {
			vars[v["name"].(string)] = v["value"].(string)
		}
	}
	return vars
}

const dapSample = `import "std/sort"

bind pick = fn(xs: [int], i: int) int: {
	xs[i]
}

bind main = fn(): {
	let name = "dap"
	let n = name.len()
	let xs = [3, 1, 2]
	xs.sort_by(cl(a: int, b: int) int: {
		a - b
	})
	println("${name} ${n}")
	println("${pick(xs, 4 - args().len())}")
}
`

func dapDir(t *testing.T) string {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeSource(t, dir, "app.ll", dapSample)
	return dir
}

func TestDAPSession(t *testing.T) {
	t.Parallel()
	dir := dapDir(t)
	c := startDAP(t, dir)
	caps := c.begin(dir, "launch", map[string]any{"program": "app.ll", "cwd": dir}, []int{9, 12}, []string{debugger.PanicFilter})
	if filters := list(caps, "exceptionBreakpointFilters"); len(filters) != 1 || filters[0]["filter"] != debugger.PanicFilter {
		t.Errorf("exception filters: %v", filters)
	}

	body, frame := c.stop()
	if body["reason"] != "breakpoint" || frame["line"] != 9.0 || frame["name"] != "main" {
		t.Fatalf("stopped at %v: %v", body, frame)
	}
	if got := c.locals(frame)["name"]; got != `"dap"` {
		t.Errorf("name = %s", got)
	}
	c.request("next", map[string]any{"threadId": body["threadId"]})
	body, frame = c.stop()
	if frame["line"] != 10.0 || c.locals(frame)["n"] != "3" {
		t.Errorf("after next, at %v with %v", frame, c.locals(frame))
	}

	// In the sort callback, std's sort is called from main and calls the closure.
	c.request("continue", map[string]any{"threadId": body["threadId"]})
	body = obj(c.event("stopped"), "body")
	frames := list(c.request("stackTrace", map[string]any{"threadId": body["threadId"]}), "stackFrames")
	var shown []string
	for _, f := range frames {
		if f["presentationHint"] != "subtle" {
			shown = append(shown, fmt.Sprint(f["name"]))
		}
	}
	if len(shown) < 2 || !strings.HasPrefix(shown[0], "main.closure") || shown[len(shown)-1] != "main" {
		t.Errorf("frames shown: %v", shown)
	}
	for _, f := range frames {
		if strings.HasPrefix(fmt.Sprint(f["name"]), "std.") && f["presentationHint"] != "subtle" {
			t.Errorf("std frame not subtle: %v", f)
		}
	}

	// Lowlight expressions in the closure's frame and in main's.
	var closureID, mainID any
	for _, f := range frames {
		switch name := fmt.Sprint(f["name"]); {
		case strings.HasPrefix(name, "main.closure") && closureID == nil:
			closureID = f["id"]
		case name == "main" && mainID == nil: // the program's; the C entry point is also main
			mainID = f["id"]
		}
	}
	eval := func(frameID any, context, expr string) map[string]any {
		return c.response(c.send("evaluate", map[string]any{"expression": expr, "frameId": frameID, "context": context}))
	}
	for _, e := range []struct {
		frame         any
		context, expr string
		want          string
	}{
		{closureID, "watch", "a - b == a + -b", "true"},
		{mainID, "watch", "xs.len() * 10 + n", "33"},
		{mainID, "hover", `name == "dap" and not (n > 3)`, "true"},
		{mainID, "repl", "name", `"dap"`},
	} {
		r := eval(e.frame, e.context, e.expr)
		if r["success"] != true || obj(r, "body")["result"] != e.want {
			t.Errorf("%s: %v", e.expr, r)
		}
	}
	if r := eval(mainID, "watch", "xs[7]"); r["success"] != false || !strings.Contains(fmt.Sprint(r["message"]), "index 7 out of bounds for length 3") {
		t.Errorf("xs[7]: %v", r)
	}
	// A value with parts can be expanded.
	if r := eval(mainID, "watch", "xs"); r["success"] != true || obj(r, "body")["variablesReference"] == 0.0 {
		t.Errorf("xs: %v", r)
	}
	// A backtick runs an lldb command.
	if r := eval(mainID, "repl", "`breakpoint list"); r["success"] != true || !strings.Contains(fmt.Sprint(obj(r, "body")["result"]), "app.ll") {
		t.Errorf("lldb command: %v", r)
	}

	// The breakpoint stops each time the callback runs; the index is then out of bounds.
	c.request("setBreakpoints", map[string]any{"source": map[string]any{"path": filepath.Join(dir, "app.ll")}, "breakpoints": []any{}})
	c.request("continue", map[string]any{"threadId": body["threadId"]})
	body, frame = c.stop()
	if body["reason"] != "exception" || !strings.Contains(fmt.Sprint(body["text"]), "index 3 out of bounds") || frame["name"] != "pick" || frame["line"] != 4.0 {
		t.Errorf("panic stop: %v at %v", body, frame)
	}
	info := c.request("exceptionInfo", map[string]any{"threadId": body["threadId"]})
	if !strings.Contains(fmt.Sprint(info["description"]), "index 3 out of bounds") {
		t.Errorf("exceptionInfo: %v", info)
	}
	c.request("disconnect", map[string]any{"terminateDebuggee": true})
}

func TestDAPPanicFilterOff(t *testing.T) {
	t.Parallel()
	dir := dapDir(t)
	c := startDAP(t, dir)
	c.begin(dir, "launch", map[string]any{"program": filepath.Join(dir, "app.ll")}, nil, []string{})
	exited := obj(c.event("exited"), "body")
	if exited["exitCode"] == 0.0 {
		t.Errorf("exit code 0")
	}
	c.event("terminated")
}

func TestDAPArgsAndTests(t *testing.T) {
	t.Parallel()
	dir := dapDir(t)
	writeSource(t, dir, "app_test.ll", `@test("one")
bind test_one = fn(): {
	let v = 41
	assert(v == 42, "v is off")
}

@test("two")
bind test_two = fn(): {
	assert(false, "two ran")
}
`)
	t.Run("args", func(t *testing.T) {
		c := startDAP(t, dir)
		// With an argument, the index is in bounds.
		c.begin(dir, "launch", map[string]any{"program": "app.ll", "cwd": dir, "args": []any{"-1"}, "env": map[string]any{"X": "1"}}, nil, []string{debugger.PanicFilter})
		c.next("program output", func(m map[string]any) bool {
			return m["event"] == "output" && strings.Contains(fmt.Sprint(obj(m, "body")["output"]), "dap 3")
		})
		if code := obj(c.event("exited"), "body")["exitCode"]; code != 0.0 {
			t.Errorf("exit code %v", code)
		}
	})
	t.Run("test", func(t *testing.T) {
		c := startDAP(t, dir)
		c.begin(dir, "launch", map[string]any{"program": "app_test.ll", "cwd": dir, "test": true, "run": "one"}, nil, []string{debugger.PanicFilter})
		body, frame := c.stop()
		if !strings.Contains(fmt.Sprint(body["text"]), "v is off") || c.locals(frame)["v"] != "41" {
			t.Errorf("stopped: %v at %v", body, frame)
		}
		c.request("disconnect", map[string]any{"terminateDebuggee": true})
	})
	t.Run("type error", func(t *testing.T) {
		writeSource(t, dir, "bad.ll", "bind main = fn(): {\n\tlet x: int = \"no\"\n}\n")
		c := startDAP(t, dir)
		c.request("initialize", map[string]any{"adapterID": "lowlight"})
		r := c.response(c.send("launch", map[string]any{"program": "bad.ll", "cwd": dir}))
		if r["success"] != false {
			t.Fatalf("launch succeeded")
		}
		var console strings.Builder
		for _, line := range c.log {
			console.WriteString(line)
		}
		if !strings.Contains(console.String(), "bad.ll:2") {
			t.Errorf("no diagnostic for bad.ll:2 in the output")
		}
	})
}

func TestDAPAttach(t *testing.T) {
	t.Parallel()
	dir := dapDir(t)
	writeSource(t, dir, "loop.ll", `import "std/time"

bind main = fn(): {
	let n = 0
	while(n < 2000): {
		n += 1
		time.sleep_ms(20)
	}
}
`)
	bin, err := exec.Command(lowlightCLI(t), "build", "-g", "-o", filepath.Join(dir, "loop"), filepath.Join(dir, "loop.ll")).CombinedOutput()
	if err != nil {
		t.Fatalf("build: %v\n%s", err, bin)
	}
	prog := exec.Command(filepath.Join(dir, "loop"))
	if err := prog.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = prog.Process.Kill()
		_ = prog.Wait()
	}()
	c := startDAP(t, dir)
	c.request("initialize", map[string]any{"adapterID": "lowlight"})
	attach := c.send("attach", map[string]any{"pid": prog.Process.Pid})
	c.event("initialized")
	c.request("setBreakpoints", map[string]any{"source": map[string]any{"path": filepath.Join(dir, "loop.ll")}, "breakpoints": []any{map[string]any{"line": 6}}})
	done := c.send("configurationDone", map[string]any{})
	if r := c.response(attach); r["success"] != true {
		if scope, err := os.ReadFile("/proc/sys/kernel/yama/ptrace_scope"); runtime.GOOS == "linux" && (err != nil || strings.TrimSpace(string(scope)) == "0") {
			t.Fatalf("attach failed: %v", r["message"])
		}
		t.Skipf("the system refuses to attach: %v", r["message"])
	}
	if r := c.response(done); r["success"] != true {
		t.Fatalf("configurationDone failed: %v", r["message"])
	}
	_, frame := c.stop()
	if frame["line"] != 6.0 {
		t.Errorf("stopped at %v", frame)
	}
	c.request("disconnect", map[string]any{"terminateDebuggee": false})
	c.pid = 0
}

// An editor that goes away without a disconnect leaves nothing running: the cleanup of startDAP
// closes the adapter's input and checks that the program is gone.
func TestDAPEditorGone(t *testing.T) {
	t.Parallel()
	dir := dapDir(t)
	c := startDAP(t, dir)
	c.begin(dir, "launch", map[string]any{"program": "app.ll", "cwd": dir}, []int{9}, []string{})
	if _, frame := c.stop(); frame["line"] != 9.0 {
		t.Errorf("stopped at %v", frame)
	}
}

func TestDAPConditionsAndLogpoints(t *testing.T) {
	t.Parallel()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeSource(t, dir, "app.ll", `bind main = fn(): {
	let total = 0
	for(i in 0..300): {
		total += i
	}
	println("total ${total}")
}
`)
	source := map[string]any{"path": filepath.Join(dir, "app.ll")}
	c := startDAP(t, dir)
	c.request("initialize", map[string]any{"adapterID": "lowlight"})
	launch := c.send("launch", map[string]any{"program": "app.ll", "cwd": dir})
	c.event("initialized")
	c.request("setBreakpoints", map[string]any{"source": source, "breakpoints": []any{
		map[string]any{"line": 4, "condition": `i == 250 and total > 0`},
	}})
	c.request("configurationDone", map[string]any{})
	if r := c.response(launch); r["success"] != true {
		t.Fatalf("launch: %v", r)
	}
	body, frame := c.stop()
	if got := c.locals(frame)["i"]; got != "250" {
		t.Errorf("stopped with i = %s (%v)", got, body)
	}

	// A logpoint prints and goes on.
	c.request("setBreakpoints", map[string]any{"source": source, "breakpoints": []any{
		map[string]any{"line": 4, "logMessage": `i=$i half=${i / 2} name="${"x"}"`},
	}})
	c.request("continue", map[string]any{"threadId": body["threadId"]})
	var console strings.Builder
	c.next("the program's output", func(m map[string]any) bool {
		out := fmt.Sprint(obj(m, "body")["output"])
		if m["event"] == "output" && obj(m, "body")["category"] == "console" {
			console.WriteString(out)
		}
		if strings.Contains(out, "lowlight-") {
			t.Errorf("marker in the output: %q", out)
		}
		return m["event"] == "output" && strings.Contains(out, "total 44850")
	})
	for _, want := range []string{"i=251 half=125 name=\"x\"\n", "i=299 half=149 name=\"x\"\n"} {
		if !strings.Contains(console.String(), want) {
			t.Errorf("console has no %q:\n%s", want, console.String())
		}
	}
	if strings.Contains(console.String(), "i=250 ") {
		t.Errorf("logged the line it was stopped at")
	}
	c.event("terminated")
}

func TestDAPConditionError(t *testing.T) {
	t.Parallel()
	dir := dapDir(t)
	c := startDAP(t, dir)
	c.request("initialize", map[string]any{"adapterID": "lowlight"})
	launch := c.send("launch", map[string]any{"program": "app.ll", "cwd": dir})
	c.event("initialized")
	c.request("setBreakpoints", map[string]any{"source": map[string]any{"path": filepath.Join(dir, "app.ll")}, "breakpoints": []any{
		map[string]any{"line": 9, "condition": "nope > 1"},
	}})
	c.request("configurationDone", map[string]any{})
	c.response(launch)
	// The breakpoint stops, and the console says why. The two can come in either order.
	var stopped map[string]any
	for said := false; stopped == nil || !said; {
		m := c.next("the condition's error and the stop", func(m map[string]any) bool {
			return m["event"] == "stopped" ||
				m["event"] == "output" && strings.Contains(fmt.Sprint(obj(m, "body")["output"]), "breakpoint condition `nope > 1`: no variable named nope here")
		})
		if m["event"] == "stopped" {
			stopped = m
		} else {
			said = true
		}
	}
	frames := list(c.request("stackTrace", map[string]any{"threadId": obj(stopped, "body")["threadId"]}), "stackFrames")
	if len(frames) == 0 || frames[0]["line"] != 9.0 {
		t.Errorf("stopped at %v", frames)
	}
	c.request("disconnect", map[string]any{"terminateDebuggee": true})
}

func TestDAPSetVariable(t *testing.T) {
	t.Parallel()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeSource(t, dir, "app.ll", `define Color enum [
	red,
	green,
]

bind main = fn(): {
	let n = 1
	let c = 'a'
	let color = Color.red
	let s = "abc"
	let word = match(color):
		when red: "red"
		default green: "green"
	println("n=${n} c=${c} ${word} ${s}")
}
`)
	c := startDAP(t, dir)
	c.begin(dir, "launch", map[string]any{"program": "app.ll", "cwd": dir}, []int{11}, []string{})
	body, frame := c.stop()
	var locals int
	for _, scope := range list(c.request("scopes", map[string]any{"frameId": frame["id"]}), "scopes") {
		if scope["name"] == "Locals" {
			locals = int(scope["variablesReference"].(float64))
		}
	}
	c.request("variables", map[string]any{"variablesReference": locals})
	set := func(name, value string) map[string]any {
		return c.response(c.send("setVariable", map[string]any{"variablesReference": locals, "name": name, "value": value}))
	}
	for name, value := range map[string]string{"n": "4_2", "c": "'z'", "color": "Color.green"} {
		if r := set(name, value); r["success"] != true {
			t.Errorf("setting %s: %v", name, r)
		}
	}
	if r := set("s", `"x"`); r["success"] != false || !strings.Contains(fmt.Sprint(r["message"]), "can't change a string") {
		t.Errorf("setting a string: %v", r)
	}
	c.request("continue", map[string]any{"threadId": body["threadId"]})
	c.next("the program's output", func(m map[string]any) bool {
		return m["event"] == "output" && strings.Contains(fmt.Sprint(obj(m, "body")["output"]), "n=42 c=z green abc")
	})
}

// Only numbers, bool, char and plain enums can be changed: other values own memory, or lead to some.
func TestDAPSetVariableRefusesOtherTypes(t *testing.T) {
	t.Parallel()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeSource(t, dir, "app.ll", `import "std/raw"
define Id int
define Color enum [red, green]
define Shape enum [dot, circle: int]
define Unit struct []
bind main = fn(): {
	let id = Id(1)
	let f = 1.5
	let ok = true
	let color = Color.red
	let shape = Shape.dot
	let unit = Unit[]
	let arena = Arena.new()
	let node = arena.alloc(7)
	let xs: [int] = []
	let m: #[string: int] = #[]
	let part = &xs[..]
	let at = unsafe raw.addr_of(f)
	let nothing = unsafe raw.null[int]()
	let maybe?: ?int = none
	println("${int(id)} ${f} ${ok} ${part.len()}")
}
`)
	c := startDAP(t, dir)
	c.begin(dir, "launch", map[string]any{"program": "app.ll", "cwd": dir}, []int{21}, []string{})
	_, frame := c.stop()
	var locals int
	for _, scope := range list(c.request("scopes", map[string]any{"frameId": frame["id"]}), "scopes") {
		if scope["name"] == "Locals" {
			locals = int(scope["variablesReference"].(float64))
		}
	}
	vars := list(c.request("variables", map[string]any{"variablesReference": locals}), "variables")
	values := map[string]string{"id": "2", "f": "2.5", "ok": "false", "color": "Color.green"}
	seen := 0
	for _, v := range vars {
		name := fmt.Sprint(v["name"])
		value, settable := values[name]
		if settable {
			seen++
		} else {
			value = "0"
		}
		r := c.response(c.send("setVariable", map[string]any{"variablesReference": locals, "name": name, "value": value}))
		if r["success"] != settable || !settable && !strings.Contains(fmt.Sprint(r["message"]), "can't change a") {
			t.Errorf("setting %s to %s: %v", name, value, r)
		}
	}
	for name, value := range map[string]string{"shape": "Shape.circle", "ok": "2", "color": "Color.blue", "id": "x y"} {
		r := c.response(c.send("setVariable", map[string]any{"variablesReference": locals, "name": name, "value": value}))
		if r["success"] != false || fmt.Sprint(r["message"]) == "" || r["message"] == nil {
			t.Errorf("setting %s to %s: %v", name, value, r)
		}
	}
	if seen != len(values) || len(vars) != 14 {
		t.Errorf("got %d variables, %d of them settable", len(vars), seen)
	}
	c.request("disconnect", map[string]any{"terminateDebuggee": true})
}
