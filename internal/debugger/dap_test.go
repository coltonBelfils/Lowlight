package debugger

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

// With FAKE_LLDB_DAP set, the test binary acts as lldb-dap: it answers every request with seq 0,
// as lldb-dap does, and plays a short script.
func TestMain(m *testing.M) {
	if os.Getenv("FAKE_LLDB_DAP") != "" {
		fakeDAP()
		return
	}
	os.Exit(m.Run())
}

func fakeDAP() {
	in := make(chan message)
	errs := make(chan error, 1)
	go readMessages(os.Stdin, in, errs)
	send := func(m message) {
		m["seq"] = 0
		b, _ := json.Marshal(m)
		fmt.Printf("Content-Length: %d\r\n\r\n%s", len(b), b)
	}
	reply := func(req message, body map[string]any) {
		send(message{"type": "response", "request_seq": req.num("seq"), "command": req.str("command"), "success": true, "body": body})
	}
	for {
		var req message
		select {
		case req = <-in:
		case <-errs:
			return
		}
		if req.str("type") == "response" {
			// The editor answered runInTerminal; say what it answered to.
			send(message{"type": "event", "event": "answered", "body": map[string]any{"request_seq": req.num("request_seq")}})
			continue
		}
		args := req.obj("arguments")
		switch req.str("command") {
		case "initialize":
			reply(req, map[string]any{"exceptionBreakpointFilters": []any{map[string]any{"filter": "cpp_throw"}}})
		case "launch":
			// Echo the arguments so the test sees what the proxy made of them.
			reply(req, map[string]any{"args": map[string]any(args)})
			send(message{"type": "event", "event": "initialized"})
		case "evaluate":
			expr := args.str("expression")
			switch {
			case strings.HasPrefix(expr, "breakpoint"):
				// Only takes commands after a backtick, like lldb-dap's variable mode.
				reply(req, map[string]any{"result": "error: no variable named breakpoint"})
			case strings.HasPrefix(expr, "`breakpoint"):
				reply(req, map[string]any{"result": "1 breakpoints changed"})
			case strings.Contains(expr, "GetThreadByID(7)"):
				send(message{"type": "event", "event": "output", "body": map[string]any{"category": "stdout", "output": "lowlight-stop:boom\n"}})
				reply(req, map[string]any{"result": "(lldb) script ...\nlowlight-stop:boom\n"})
			default:
				reply(req, map[string]any{"result": "(lldb) script ...\nlowlight-stop:\n"})
			}
		case "configurationDone":
			reply(req, nil)
			// A breakpoint stop on thread 3, then a panic on thread 7, then a reverse request.
			send(message{"type": "event", "event": "stopped", "body": map[string]any{"reason": "breakpoint", "threadId": 3}})
			send(message{"type": "event", "event": "stopped", "body": map[string]any{"reason": "breakpoint", "threadId": 7}})
			send(message{"type": "request", "command": "runInTerminal", "arguments": map[string]any{}})
		case "scopes":
			reply(req, map[string]any{"scopes": []any{map[string]any{"name": "Locals"}, map[string]any{"name": "Registers"}}})
		case "stackTrace":
			reply(req, map[string]any{"stackFrames": []any{
				map[string]any{"name": "ll_debug_panic", "line": 0},
				map[string]any{"name": "std.sort", "line": 3, "source": map[string]any{"path": "/s/sort.ll"}},
				map[string]any{"name": "main", "line": 3, "source": map[string]any{"path": "/a/app.ll"}},
			}})
		case "disconnect":
			reply(req, nil)
			return
		default:
			reply(req, nil)
		}
	}
}

type editor struct {
	t   *testing.T
	w   io.Writer
	in  chan message
	seq int
}

func (e *editor) send(m message) int {
	e.seq++
	m["seq"] = e.seq
	b, _ := json.Marshal(m)
	fmt.Fprintf(e.w, "Content-Length: %d\r\n\r\n%s", len(b), b)
	return e.seq
}

func (e *editor) request(command string, args map[string]any) int {
	return e.send(message{"type": "request", "command": command, "arguments": args})
}

func (e *editor) next() message {
	e.t.Helper()
	select {
	case m := <-e.in:
		return m
	case <-time.After(10 * time.Second):
		e.t.Fatal("timed out")
		return nil
	}
}

func TestProxy(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_LLDB_DAP", "1")
	editorR, proxyW := io.Pipe()
	proxyR, editorW := io.Pipe()
	p := &Proxy{DAP: exe, Formatters: "/f/lowlight_lldb.py", Prepare: func(command string, args map[string]any, console io.Writer) (map[string]any, error) {
		if args["program"] == "bad.ll" {
			fmt.Fprintln(console, "warning: something")
			return nil, errors.New("bad.ll:2:3: error: mismatched types\n  details")
		}
		args["program"] = "/bin/app"
		return args, nil
	}}
	served := make(chan error, 1)
	go func() { served <- p.Serve(context.Background(), proxyR, proxyW) }()
	e := &editor{t: t, w: editorW, in: make(chan message, 100)}
	go readMessages(editorR, e.in, make(chan error, 1))

	lastSeq := 0
	next := func() message {
		t.Helper()
		m := e.next()
		if m.num("seq") <= lastSeq {
			t.Errorf("seq %d after %d: %v", m.num("seq"), lastSeq, m)
		}
		lastSeq = m.num("seq")
		return m
	}

	init := e.request("initialize", map[string]any{})
	r := next()
	filters, _ := r.obj("body")["exceptionBreakpointFilters"].([]any)
	if r.num("request_seq") != init || len(filters) != 1 || filters[0].(map[string]any)["filter"] != PanicFilter {
		t.Fatalf("initialize: %v", r)
	}

	bad := e.request("launch", map[string]any{"program": "bad.ll"})
	if m := next(); m.str("event") != "output" || !strings.Contains(m.obj("body").str("output"), "warning: something") {
		t.Errorf("build output: %v", m)
	}
	if m := next(); m.str("event") != "output" || !strings.Contains(m.obj("body").str("output"), "details") {
		t.Errorf("build error: %v", m)
	}
	if m := next(); m.num("request_seq") != bad || m["success"] != false || m.str("message") != "bad.ll:2:3: error: mismatched types" {
		t.Errorf("failed launch: %v", m)
	}

	launch := e.request("launch", map[string]any{"program": "app.ll", "showRegisters": false, "initCommands": []any{"x"}})
	// Sent before the build finishes; it must reach lldb-dap after the launch.
	exc := e.request("setExceptionBreakpoints", map[string]any{"filters": []any{PanicFilter, "other"}})
	m := next()
	got := m.obj("body").obj("args")
	if m.num("request_seq") != launch || got.str("program") != "/bin/app" || fmt.Sprint(got["initCommands"]) != `[command script import "/f/lowlight_lldb.py" x]` || got["showRegisters"] != nil {
		t.Errorf("launch: %v", m)
	}
	if m := next(); m.str("event") != "initialized" {
		t.Errorf("want initialized: %v", m)
	}
	if m := next(); m.num("request_seq") != exc {
		t.Errorf("setExceptionBreakpoints: %v", m)
	}

	e.request("configurationDone", nil)
	next()
	if m := next(); m.str("event") != "stopped" || m.obj("body").str("reason") != "breakpoint" {
		t.Errorf("breakpoint stop: %v", m)
	}
	if m := next(); m.str("event") != "stopped" || m.obj("body").str("reason") != "exception" || m.obj("body").str("text") != "boom" {
		t.Errorf("panic stop: %v", m)
	}
	rit := next()
	if rit.str("command") != "runInTerminal" || rit.str("type") != "request" {
		t.Fatalf("runInTerminal: %v", rit)
	}
	e.send(message{"type": "response", "request_seq": rit.num("seq"), "command": "runInTerminal", "success": true})
	if m := next(); m.str("event") != "answered" || m.obj("body").num("request_seq") != 0 {
		t.Errorf("the runInTerminal response went to %v", m)
	}

	info := e.request("exceptionInfo", map[string]any{"threadId": 7})
	if m := next(); m.num("request_seq") != info || m.obj("body").str("description") != "boom" {
		t.Errorf("exceptionInfo: %v", m)
	}
	e.request("scopes", map[string]any{"frameId": 1})
	if m := next(); fmt.Sprint(m.obj("body")["scopes"]) != "[map[name:Locals]]" {
		t.Errorf("scopes: %v", m)
	}
	e.request("stackTrace", map[string]any{"threadId": 7})
	var hints []string
	for _, f := range next().obj("body")["stackFrames"].([]any) {
		hints = append(hints, fmt.Sprint(f.(map[string]any)["presentationHint"]))
	}
	if strings.Join(hints, " ") != "subtle subtle <nil>" {
		t.Errorf("hints: %v", hints)
	}

	e.request("disconnect", nil)
	next()
	if err := <-served; err != nil {
		t.Errorf("Serve: %v", err)
	}
}
