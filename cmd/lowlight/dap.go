package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"

	"lowlight/internal/debugger"
	"lowlight/internal/driver"
	"lowlight/internal/manifest"
)

// runDap implements `lowlight dap`: a debug adapter for editors on stdin and stdout.
func runDap(args []string) int {
	if len(args) > 0 {
		printStderrLine("usage: lowlight dap")
		return 2
	}
	dap, err := debugger.FindDAP()
	if err == nil {
		var formatters string
		if formatters, err = debugger.Formatters(manifest.DefaultCacheRoot()); err == nil {
			// The editor stops the session with a disconnect request, not with a signal.
			signal.Ignore(os.Interrupt)
			p := &debugger.Proxy{DAP: dap, Formatters: formatters, Prepare: prepareDebug}
			if path := os.Getenv("LOWLIGHT_DAP_LOG"); path != "" {
				if f, ferr := os.Create(path); ferr == nil {
					defer f.Close()
					p.Log = f
				}
			}
			err = p.Serve(context.Background(), os.Stdin, os.Stdout)
		}
	}
	if err != nil {
		printStderrLine("error: " + err.Error())
		return 1
	}
	return 0
}

// prepareDebug turns a Lowlight launch or attach configuration into lldb-dap's arguments.
//
// launch: program (a file or package directory, default "."), args, env (an object), cwd,
// release, target, test (debug the tests instead), run (the test filter), and stopOnEntry,
// runInTerminal and other lldb-dap options, which pass through.
// attach: pid, or program and waitFor as lldb-dap takes them.
func prepareDebug(command string, args map[string]any, console io.Writer) (map[string]any, error) {
	out := map[string]any{}
	for k, v := range args {
		out[k] = v
	}
	str := func(key string) string {
		s, _ := args[key].(string)
		delete(out, key)
		return s
	}
	flag := func(key string) bool {
		b, _ := args[key].(bool)
		delete(out, key)
		return b
	}
	cwd := str("cwd")
	if cwd != "" {
		out["cwd"] = cwd
	}
	if env, ok := args["env"].(map[string]any); ok {
		// Every lldb-dap takes a list.
		var list []any
		for k, v := range env {
			list = append(list, fmt.Sprintf("%s=%v", k, v))
		}
		sort.Slice(list, func(i, j int) bool { return list[i].(string) < list[j].(string) })
		out["env"] = list
	}
	if command == "attach" {
		if pid, ok := args["pid"].(float64); ok {
			out["pid"] = int(pid)
		} else if s, ok := args["pid"].(string); ok {
			n, err := strconv.Atoi(s)
			if err != nil {
				return nil, fmt.Errorf("%q is not a process ID", s)
			}
			out["pid"] = n
		}
		init, _ := out["initCommands"].([]any)
		out["initCommands"] = append(init, stdSourceMap(cwd))
		return out, nil
	}

	program := str("program")
	if program == "" {
		program = "."
	}
	if cwd != "" && !filepath.IsAbs(program) {
		program = filepath.Join(cwd, program)
	}
	var flags []string
	if flag("release") {
		flags = append(flags, "--release")
	}
	if target := str("target"); target != "" {
		flags = append(flags, "--target", target)
	}
	test, run := flag("test"), str("run")
	var opts driver.Options
	var err error
	if test {
		if run != "" {
			flags = append(flags, "-run", run)
		}
		opts, err = parseTestFlags(append(flags, program))
	} else {
		opts, _, err = parseCommonFlags(append(flags, program), false, true, false)
	}
	if err != nil {
		return nil, err
	}
	opts.WarnWriter = console
	bin, err := driver.BuildDebug(opts)
	if err != nil {
		return nil, err
	}
	out["program"] = bin
	init, _ := out["initCommands"].([]any)
	out["initCommands"] = append(init, stdSourceMap(opts.EntryPath))
	return out, nil
}
