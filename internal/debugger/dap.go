package debugger

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// A DAP message. Fields the proxy doesn't know pass through unchanged.
type message map[string]any

func (m message) str(key string) string {
	s, _ := m[key].(string)
	return s
}

func (m message) num(key string) int {
	n, _ := m[key].(float64)
	return int(n)
}

func (m message) obj(key string) message {
	o, _ := m[key].(map[string]any)
	return o
}

// PanicFilter is the exception breakpoint filter that stops the program where it panics.
const PanicFilter = "lowlight_panic"

// Proxy is a debug adapter for editors. It passes the Debug Adapter Protocol through to lldb-dap,
// building Lowlight programs when they are launched and showing Lowlight's panics and frames.
type Proxy struct {
	DAP        string // path of lldb-dap
	Formatters string // path of the lldb module from Formatters
	// Prepare turns the arguments of a launch or attach request into lldb-dap's, building the
	// program first. Build output goes to console.
	Prepare func(command string, args map[string]any, console io.Writer) (map[string]any, error)
	Log     io.Writer // if set, receives every message
}

// origin is where a request sent to lldb-dap came from: the editor's request number, or a
// function that takes the response to a request of the proxy's own.
type origin struct {
	seq  int
	done func(message)
	req  message
}

// varKey names a variable as setVariable does: the reference of its container and its name.
type varKey struct {
	ref  int
	name string
}

// varInfo is what the last variables response said about a variable.
type varInfo struct {
	typ      string
	value    string
	children bool
}

// frameRef is where a frame the editor knows by its id is: a thread and the frame's index in it.
type frameRef struct{ thread, index int }

type proxy struct {
	*Proxy
	toEditor, toAdapter *json.Encoder
	editorW, adapterW   io.Writer
	editorSeq           int
	adapterSeq          int
	adapterReqs         map[int]origin
	editorReqs          map[int]int // reverse requests: our number -> lldb-dap's
	held                []message   // messages for the editor that wait for held == 0
	holds               int
	waiting             []message // editor messages that wait for a build
	building            bool
	panics              map[int]string // panic message by thread
	frames              map[int]frameRef
	bpOptions           map[int][][2]any // conditions and log messages of setBreakpoints requests sent
	varTypes            map[varKey]varInfo
	showRegisters       bool
	builds              chan buildResult
}

type buildResult struct {
	req  message
	args message
	err  error
	out  string
}

// Serve proxies one debugging session between the editor and a new lldb-dap. It returns when
// either side closes the connection, and leaves no lldb-dap or program running.
func (p *Proxy) Serve(ctx context.Context, editorIn io.Reader, editorOut io.Writer) error {
	cmd := exec.Command(p.DAP)
	adapterIn, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	adapterOut, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	ownProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("starting %s: %w", p.DAP, err)
	}
	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exited)
	}()
	defer func() {
		// lldb-dap ends the session when its input closes; after that, nothing it started may stay.
		_ = adapterIn.Close()
		select {
		case <-exited:
		case <-time.After(3 * time.Second):
		}
		killProcessGroup(cmd)
		<-exited
	}()

	fromEditor, fromAdapter := make(chan message), make(chan message)
	editorErr, adapterErr := make(chan error, 1), make(chan error, 1)
	go readMessages(editorIn, fromEditor, editorErr)
	go readMessages(adapterOut, fromAdapter, adapterErr)

	s := &proxy{
		Proxy: p, editorW: editorOut, adapterW: adapterIn,
		adapterReqs: map[int]origin{}, editorReqs: map[int]int{}, panics: map[int]string{}, frames: map[int]frameRef{}, bpOptions: map[int][][2]any{}, varTypes: map[varKey]varInfo{},
		builds: make(chan buildResult, 1),
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case m := <-fromEditor:
			if s.building {
				s.waiting = append(s.waiting, m)
			} else if err := s.fromEditor(m); err != nil {
				return err
			}
		case m := <-fromAdapter:
			if err := s.fromAdapter(m); err != nil {
				return err
			}
		case r := <-s.builds:
			if err := s.built(r); err != nil {
				return err
			}
		case err := <-editorErr:
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		case err := <-adapterErr:
			// lldb-dap ended. The editor still gets what was held back.
			s.holds = 0
			_ = s.flush()
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

func readMessages(r io.Reader, out chan<- message, errs chan<- error) {
	br := bufio.NewReaderSize(r, 64*1024)
	for {
		length := -1
		for {
			line, err := br.ReadString('\n')
			if err != nil {
				errs <- err
				return
			}
			line = strings.TrimRight(line, "\r\n")
			if line == "" {
				if length >= 0 {
					break
				}
				continue
			}
			if k, v, ok := strings.Cut(line, ":"); ok && strings.EqualFold(strings.TrimSpace(k), "Content-Length") {
				if length, err = strconv.Atoi(strings.TrimSpace(v)); err != nil {
					errs <- fmt.Errorf("bad Content-Length %q", v)
					return
				}
			}
		}
		body := make([]byte, length)
		if _, err := io.ReadFull(br, body); err != nil {
			errs <- err
			return
		}
		var m message
		if err := json.Unmarshal(body, &m); err != nil {
			errs <- fmt.Errorf("bad message: %w", err)
			return
		}
		out <- m
	}
}

func (s *proxy) write(w io.Writer, m message) error {
	body, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if s.Log != nil {
		dir := "<-"
		if w == s.adapterW {
			dir = "->"
		}
		fmt.Fprintf(s.Log, "%s %s\n", dir, body)
	}
	_, err = fmt.Fprintf(w, "Content-Length: %d\r\n\r\n%s", len(body), body)
	return err
}

// toEditor sends m to the editor, or holds it back while the proxy waits for lldb-dap.
func (s *proxy) sendEditor(m message) error {
	if s.holds > 0 {
		s.held = append(s.held, m)
		return nil
	}
	s.editorSeq++
	m["seq"] = s.editorSeq
	if m.str("type") == "request" {
		s.editorReqs[s.editorSeq] = m.num("adapterSeq")
		delete(m, "adapterSeq")
	}
	return s.write(s.editorW, m)
}

func (s *proxy) flush() error {
	held := s.held
	s.held = nil
	for i, m := range held {
		if s.holds > 0 {
			s.held = append(s.held, held[i:]...)
			return nil
		}
		if err := s.sendEditor(m); err != nil {
			return err
		}
	}
	return nil
}

func (s *proxy) release() error {
	s.holds--
	return s.flush()
}

// sendAdapter sends a request or a response to lldb-dap. done takes the response to a request of
// the proxy's own; for the editor's requests it is nil.
func (s *proxy) sendAdapter(m message, done func(message)) error {
	s.adapterSeq++
	if m.str("type") == "request" {
		s.adapterReqs[s.adapterSeq] = origin{seq: m.num("seq"), done: done, req: m}
	}
	m["seq"] = s.adapterSeq
	return s.write(s.adapterW, m)
}

// command sends a request of the proxy's own to lldb-dap.
func (s *proxy) command(name string, args message, done func(message)) error {
	return s.sendAdapter(message{"type": "request", "command": name, "arguments": map[string]any(args)}, done)
}

// lldbCommand runs an lldb command in lldb-dap and gives done its output, if the command worked.
// lldb-dap's console takes commands as they are or, in its variable mode, after a backtick.
func (s *proxy) lldbCommand(text string, done func(output string, ok bool)) error {
	var try func(prefix string) error
	try = func(prefix string) error {
		return s.command("evaluate", message{"expression": prefix + text, "context": "repl"}, func(r message) {
			out := r.obj("body").str("result")
			if r["success"] == true && !strings.Contains(out, "error: ") {
				done(out, true)
			} else if prefix == "" {
				_ = try("`")
			} else {
				done(out, false)
			}
		})
	}
	return try("")
}

// stopMarker starts the line in which the lldb module answers the proxy.
const stopMarker = "lowlight-stop:"

// logMarker starts a line the lldb module writes for the console: logpoints and condition errors.
const logMarker = "lowlight-log:"

// markerText returns the lldb module's answer in the output of a command.
func markerText(out string) string {
	var text string
	for _, line := range strings.Split(out, "\n") {
		if t, found := strings.CutPrefix(strings.TrimSpace(line), stopMarker); found {
			text = strings.TrimSpace(t)
		}
	}
	return text
}

// evaluate answers an evaluate request with the lldb module's evaluator, which reads Lowlight
// expressions. A value with parts goes to lldb-dap as a variable path, so the editor can expand it.
// An expression that starts with a backtick is an lldb command.
func (s *proxy) evaluate(m message) error {
	args := m.obj("arguments")
	expr := args.str("expression")
	if command, ok := strings.CutPrefix(expr, "`"); ok {
		args["expression"] = command
		args["context"] = "repl"
		return s.sendAdapter(m, nil)
	}
	where := frameRef{}
	if id, ok := args["frameId"]; ok {
		ref, known := s.frames[message(args).num("frameId")]
		if !known {
			return s.sendEditor(response(m, false, nil, fmt.Sprintf("unknown frame %v", id)))
		}
		where = ref
	}
	quoted, err := json.Marshal(expr)
	if err != nil {
		return err
	}
	command := fmt.Sprintf("script %s.dap_evaluate(%d, %d, %s)", moduleName, where.thread, where.index, quoted)
	return s.lldbCommand(command, func(out string, ok bool) {
		var answer struct{ Result, Type, Path, Error string }
		if text := markerText(out); !ok || json.Unmarshal([]byte(text), &answer) != nil {
			answer.Error = "the debugger couldn't evaluate this: " + firstLine(out)
		}
		switch {
		case answer.Error != "":
			_ = s.sendEditor(response(m, false, nil, answer.Error))
		case answer.Path != "":
			args["expression"] = answer.Path
			args["context"] = "watch"
			_ = s.sendAdapter(m, nil)
		default:
			_ = s.sendEditor(response(m, true, message{"result": answer.Result, "type": answer.Type, "variablesReference": 0}, ""))
		}
	})
}

func response(req message, success bool, body message, errText string) message {
	m := message{"type": "response", "request_seq": req.num("seq"), "command": req.str("command"), "success": success}
	if body != nil {
		m["body"] = map[string]any(body)
	}
	if !success {
		m["message"] = errText
		m["body"] = map[string]any{"error": map[string]any{"id": 1, "format": errText, "showUser": true}}
	}
	return m
}

func (s *proxy) output(category, text string) error {
	return s.sendEditor(message{"type": "event", "event": "output", "body": map[string]any{"category": category, "output": text}})
}

func (s *proxy) fromEditor(m message) error {
	if m.str("type") == "response" {
		// To a request of lldb-dap's, such as runInTerminal.
		if seq, ok := s.editorReqs[m.num("request_seq")]; ok {
			delete(s.editorReqs, m.num("request_seq"))
			m["request_seq"] = seq
		}
		return s.sendAdapter(m, nil)
	}
	args := m.obj("arguments")
	switch m.str("command") {
	case "initialize":
		// Optional in the protocol, but lldb-dap 21 refuses a request without it.
		if args == nil {
			args = message{}
			m["arguments"] = map[string]any(args)
		}
		if args.str("pathFormat") == "" {
			args["pathFormat"] = "path"
		}
	case "launch", "attach":
		if args == nil {
			args = message{}
		}
		s.showRegisters, _ = args["showRegisters"].(bool)
		s.building = true
		go func() {
			var out strings.Builder
			r := buildResult{req: m}
			if s.Prepare != nil {
				var prepared map[string]any
				prepared, r.err = s.Prepare(m.str("command"), args, &out)
				r.args = prepared
			} else {
				r.args = args
			}
			r.out = out.String()
			s.builds <- r
		}()
		return nil
	case "setExceptionBreakpoints":
		panics := false
		var rest []any
		filters, _ := args["filters"].([]any)
		for _, f := range filters {
			if f == PanicFilter {
				panics = true
			} else {
				rest = append(rest, f)
			}
		}
		args["filters"] = append([]any{}, rest...)
		toggle := "disable"
		if panics {
			toggle = "enable"
		}
		if err := s.lldbCommand("breakpoint "+toggle+" "+PanicFilter, func(string, bool) {}); err != nil {
			return err
		}
	case "evaluate":
		switch args.str("context") {
		case "watch", "hover", "repl", "clipboard", "":
			return s.evaluate(m)
		}
	case "setBreakpoints", "setFunctionBreakpoints":
		// Conditions and log messages are Lowlight, which the lldb module evaluates; lldb-dap
		// would read them as C. Hit conditions stay with lldb-dap.
		var options [][2]any
		bps, _ := args["breakpoints"].([]any)
		for _, b := range bps {
			bp, _ := b.(map[string]any)
			var condition, log any
			if c, ok := bp["condition"].(string); ok && strings.TrimSpace(c) != "" {
				condition = c
			}
			if l, ok := bp["logMessage"].(string); ok {
				log = l
			}
			delete(bp, "condition")
			delete(bp, "logMessage")
			options = append(options, [2]any{condition, log})
		}
		if err := s.sendAdapter(m, nil); err != nil {
			return err
		}
		s.bpOptions[s.adapterSeq] = options
		return nil
	case "setVariable":
		info, known := s.varTypes[varKey{args.num("variablesReference"), args.str("name")}]
		refuse := func() error { return s.sendEditor(response(m, false, nil, cantChange(info.typ))) }
		if known && !settable(info) {
			return refuse()
		}
		value := lldbValue(args.str("value"))
		if isBool := info.value == "true" || info.value == "false"; isBool || !known {
			// lldb takes a bool as a number.
			switch {
			case value == "true":
				value = "1"
			case value == "false":
				value = "0"
			case isBool:
				return s.sendEditor(response(m, false, nil, fmt.Sprintf("a %s is true or false, not %s", info.typ, value)))
			}
		}
		args["value"] = value
		if known && regexp.MustCompile(`^[A-Za-z_]\w*$`).MatchString(value) {
			// A variant of a plain enum; lldb takes only its number.
			command := fmt.Sprintf("script %s.enum_value(%s, %s)", moduleName, pyString(info.typ), pyString(value))
			return s.lldbCommand(command, func(out string, ok bool) {
				number := markerText(out)
				if number == "none" {
					_ = refuse()
					return
				}
				if number == "" {
					_ = s.sendEditor(response(m, false, nil, fmt.Sprintf("%s has no variant %s", info.typ, value)))
					return
				}
				args["value"] = number
				_ = s.sendAdapter(m, nil)
			})
		}
	case "exceptionInfo":
		if text, ok := s.panics[args.num("threadId")]; ok {
			return s.sendEditor(response(m, true, message{"exceptionId": "panic", "description": text, "breakMode": "always"}, ""))
		}
	}
	return s.sendAdapter(m, nil)
}

func (s *proxy) built(r buildResult) error {
	s.building = false
	if r.out != "" {
		if err := s.output("console", r.out); err != nil {
			return err
		}
	}
	if r.err != nil {
		text := r.err.Error()
		if err := s.output("stderr", text+"\n"); err != nil {
			return err
		}
		if err := s.sendEditor(response(r.req, false, nil, firstLine(text))); err != nil {
			return err
		}
	} else {
		args := r.args
		init, _ := args["initCommands"].([]any)
		args["initCommands"] = append([]any{fmt.Sprintf("command script import %q", s.Formatters)}, init...)
		delete(args, "showRegisters")
		r.req["arguments"] = map[string]any(args)
		if err := s.sendAdapter(r.req, nil); err != nil {
			return err
		}
	}
	waiting := s.waiting
	s.waiting = nil
	for i, m := range waiting {
		if s.building {
			s.waiting = append(s.waiting, waiting[i:]...)
			break
		}
		if err := s.fromEditor(m); err != nil {
			return err
		}
	}
	return nil
}

// setBreakpointOptions gives the lldb module the conditions and log messages of the breakpoints in
// a setBreakpoints response, before the editor hears that they are set.
func (s *proxy) setBreakpointOptions(r message, options [][2]any) error {
	bps, _ := r.obj("body")["breakpoints"].([]any)
	var list []string
	for i, b := range bps {
		bp, _ := b.(map[string]any)
		id, ok := bp["id"].(float64)
		if !ok || i >= len(options) {
			continue
		}
		list = append(list, fmt.Sprintf("(%d, %s, %s)", int(id), pyString(options[i][0]), pyString(options[i][1])))
	}
	if len(list) == 0 {
		return nil
	}
	command := fmt.Sprintf("script %s.set_breakpoint_options([%s])", moduleName, strings.Join(list, ", "))
	return s.lldbCommand(command, func(string, bool) {})
}

// pyString writes a string, or nil, as Python source. A JSON string is a Python string literal.
func pyString(v any) string {
	text, ok := v.(string)
	if !ok {
		return "None"
	}
	data, _ := json.Marshal(text)
	return string(data)
}

func cantChange(typ string) string {
	return fmt.Sprintf("can't change a %s while debugging: only numbers, bool, char and plain enums can be changed", typ)
}

// settable reports values that can be overwritten: they own no memory, so nothing leaks or is
// freed twice. It can't tell an enum whose variants have payloads from a plain one; lldb refuses
// to change the former.
func settable(v varInfo) bool {
	if v.children || v.typ == "" {
		return false
	}
	switch v.typ {
	case "string", "Error", "ErrorFrame", "Arena":
		return false
	}
	return !strings.ContainsAny(v.typ[:1], "?[#+(") && !strings.HasPrefix(v.typ, "Ref[") &&
		!strings.HasPrefix(v.typ, "fn(") && !strings.HasPrefix(v.typ, "cl(") && !strings.HasPrefix(v.typ, "scoped ")
}

// lldbValue turns a Lowlight literal into what lldb reads: 'c' is a code point, 1_000 loses its
// underscores and Color.red is red.
func lldbValue(text string) string {
	text = strings.TrimSpace(text)
	if r := []rune(text); len(r) == 3 && r[0] == '\'' && r[2] == '\'' {
		return strconv.Itoa(int(r[1]))
	}
	if len(text) > 0 && (text[0] >= '0' && text[0] <= '9' || text[0] == '-') {
		return strings.ReplaceAll(text, "_", "")
	}
	if dot := strings.LastIndexByte(text, '.'); dot > 0 && !strings.ContainsAny(text, " \"'") {
		return text[dot+1:]
	}
	return text
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return line
}

func (s *proxy) fromAdapter(m message) error {
	switch m.str("type") {
	case "response":
		if options, ok := s.bpOptions[m.num("request_seq")]; ok {
			delete(s.bpOptions, m.num("request_seq"))
			if err := s.setBreakpointOptions(m, options); err != nil {
				return err
			}
		}
		o, ok := s.adapterReqs[m.num("request_seq")]
		delete(s.adapterReqs, m.num("request_seq"))
		if ok && o.done != nil {
			o.done(m)
			return nil
		}
		if ok {
			m["request_seq"] = o.seq
		}
		if m.str("command") == "stackTrace" {
			return s.findSources(m, o.req, func() error {
				s.tidy(m, o.req)
				return s.sendEditor(m)
			})
		}
		s.tidy(m, o.req)
	case "request":
		m["adapterSeq"] = m["seq"]
	case "event":
		switch m.str("event") {
		case "output":
			// The lldb module's answers are for the proxy only; its log lines go to the console.
			body := m.obj("body")
			text := body.str("output")
			if strings.Contains(text, stopMarker) || strings.Contains(text, logMarker) {
				var kept, logged []string
				for _, line := range strings.SplitAfter(text, "\n") {
					if l, ok := strings.CutPrefix(line, logMarker); ok {
						logged = append(logged, l)
					} else if !strings.HasPrefix(line, stopMarker) {
						kept = append(kept, line)
					}
				}
				if len(logged) > 0 {
					if err := s.output("console", strings.Join(logged, "")); err != nil {
						return err
					}
				}
				if text = strings.Join(kept, ""); text == "" {
					return nil
				}
				body["output"] = text
			}
		case "stopped":
			return s.stopped(m)
		case "continued":
			s.frames = map[int]frameRef{}
			s.varTypes = map[varKey]varInfo{}
			if m.obj("body")["allThreadsContinued"] == true {
				s.panics = map[int]string{}
			}
			delete(s.panics, m.obj("body").num("threadId"))
		}
	}
	return s.sendEditor(m)
}

// stopped asks the lldb module why the program stopped before the editor hears of it: a panic or a
// stack overflow becomes an exception with its message.
func (s *proxy) stopped(m message) error {
	body := m.obj("body")
	if reason := body.str("reason"); reason != "breakpoint" && reason != "exception" {
		return s.sendEditor(m)
	}
	thread := body.num("threadId")
	s.holds++
	if err := s.sendEditor(m); err != nil {
		return err
	}
	command := fmt.Sprintf("script print(%q + (%s.stop_message(lldb.process.GetThreadByID(%d)) or ''))", stopMarker, moduleName, thread)
	return s.lldbCommand(command, func(out string, ok bool) {
		text := markerText(out)
		if ok && text != "" {
			s.panics[thread] = text
			body["reason"] = "exception"
			body["description"] = "panic"
			body["text"] = text
		}
		_ = s.release()
	})
}

const moduleName = "lowlight_lldb"

// findSources gives the frames of a stackTrace response their place in the source where lldb-dap
// shows disassembly instead, then calls next. lldb-dap 21 does that if the code a frame returns to
// has no line, although the call itself has one: often so after a call that ends in a panic.
func (s *proxy) findSources(m, req message, next func() error) error {
	args := req.obj("arguments")
	list, _ := m.obj("body")["stackFrames"].([]any)
	var frames []message
	var indexes []string
	for i, f := range list {
		frame, _ := f.(map[string]any)
		if message(frame).obj("source").num("sourceReference") != 0 && !strings.HasPrefix(message(frame).str("name"), "ll_") {
			frames = append(frames, frame)
			indexes = append(indexes, strconv.Itoa(args.num("startFrame")+i))
		}
	}
	if len(frames) == 0 {
		return next()
	}
	command := fmt.Sprintf("script %s.frame_sources(%d, [%s])", moduleName, args.num("threadId"), strings.Join(indexes, ", "))
	return s.lldbCommand(command, func(out string, ok bool) {
		var sources []*struct {
			Path         string
			Line, Column float64 // as in any other message
		}
		if ok && json.Unmarshal([]byte(markerText(out)), &sources) == nil && len(sources) == len(frames) {
			for i, src := range sources {
				if src != nil {
					frames[i]["source"] = map[string]any{"name": filepath.Base(src.Path), "path": src.Path}
					frames[i]["line"], frames[i]["column"] = src.Line, src.Column
				}
			}
		}
		_ = next()
	})
}

// tidy changes lldb-dap's answers to show Lowlight's view of the program.
func (s *proxy) tidy(m message, req message) {
	body := m.obj("body")
	if body == nil {
		return
	}
	if reason := body.obj("error").str("format"); m["success"] != true && m.str("message") == "" && reason != "" {
		m["message"] = reason // lldb-dap 21 leaves it out
	}
	switch m.str("command") {
	case "initialize":
		body["exceptionBreakpointFilters"] = []any{map[string]any{
			"filter": PanicFilter, "label": "Panics", "default": true,
			"description": "Stop where the program panics, before it ends.",
		}}
		body["supportsExceptionInfoRequest"] = true
	case "stackTrace":
		args := req.obj("arguments")
		frames, _ := body["stackFrames"].([]any)
		for i, f := range frames {
			frame, ok := f.(map[string]any)
			if !ok {
				continue
			}
			if generatedFrame(frame) {
				frame["presentationHint"] = "subtle"
			}
			s.frames[message(frame).num("id")] = frameRef{args.num("threadId"), args.num("startFrame") + i}
		}
	case "variables":
		ref := req.obj("arguments").num("variablesReference")
		vars, _ := body["variables"].([]any)
		for _, v := range vars {
			if variable, ok := v.(map[string]any); ok {
				m := message(variable)
				s.varTypes[varKey{ref, m.str("name")}] = varInfo{m.str("type"), m.str("value"), m.num("variablesReference") != 0}
			}
		}
	case "setVariable":
		// Before 21, lldb-dap puts its reason in the body, where editors don't look for it.
		reason := body.str("message")
		if reason == "" && m["success"] != true {
			reason = m.str("message")
		}
		if reason != "" {
			args := req.obj("arguments")
			if info, ok := s.varTypes[varKey{args.num("variablesReference"), args.str("name")}]; ok && reason == "Invalid encoding." {
				reason = cantChange(info.typ)
			}
			failed := response(req, false, nil, reason)
			m["message"], m["body"] = failed["message"], failed["body"]
		}
	case "scopes":
		if s.showRegisters {
			return
		}
		scopes, _ := body["scopes"].([]any)
		kept := []any{}
		for _, sc := range scopes {
			if scope, ok := sc.(map[string]any); !ok || scope["name"] != "Registers" {
				kept = append(kept, sc)
			}
		}
		body["scopes"] = kept
	}
}

// generatedFrame reports frames of the runtime, std and code the compiler generates.
func generatedFrame(frame message) bool {
	name := frame.str("name")
	if strings.HasPrefix(name, "ll_") || strings.HasPrefix(name, "std.") || name == "wrapper" || frame.num("line") == 0 {
		return true
	}
	path := frame.obj("source").str("path")
	return path == "" || !strings.HasSuffix(path, ".ll")
}
