package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strconv"
	"strings"

	"lowlight/internal/debugger"
	"lowlight/internal/driver"
	"lowlight/internal/manifest"
	"lowlight/internal/sema"
)

// runDebug implements `lowlight debug`: it builds the program or a package's tests and starts lldb.
func runDebug(args []string) int {
	lldb, err := debugger.FindLLDB()
	if err == nil {
		var target []string
		var entry string
		if target, entry, err = debugTarget(args); err == nil {
			return startLLDB(lldb, target, entry)
		}
	}
	msg := err.Error()
	var compileErr *driver.CompileError
	if !errors.As(err, &compileErr) {
		msg = "error: " + msg
	}
	printStderrLine(msg)
	return 1
}

// debugTarget returns the lldb arguments that select what to debug, and the program's entry
// path, which decides the std/ directory its debug info refers to.
func debugTarget(args []string) ([]string, string, error) {
	if len(args) > 0 {
		switch args[0] {
		case "--test":
			opts, err := parseTestFlags(args[1:])
			if err != nil {
				return nil, "", err
			}
			bin, err := driver.BuildDebug(opts)
			return []string{"--", bin}, opts.EntryPath, err
		case "--attach":
			if len(args) != 2 {
				return nil, "", fmt.Errorf("usage: lowlight debug --attach <pid>")
			}
			if _, err := strconv.Atoi(args[1]); err != nil {
				return nil, "", fmt.Errorf("%q is not a process ID", args[1])
			}
			return []string{"-p", args[1]}, "", nil
		case "--core":
			if len(args) != 3 {
				return nil, "", fmt.Errorf("usage: lowlight debug --core <file> <binary>")
			}
			return []string{"-c", args[1], "--", args[2]}, "", nil
		}
	}
	opts, progArgs, err := parseCommonFlags(args, false, true, false)
	if err != nil {
		return nil, "", err
	}
	bin, err := driver.BuildDebug(opts)
	return append([]string{"--", bin}, progArgs...), opts.EntryPath, err
}

// stdSourceMap returns the lldb command that finds std sources, which debug info records under
// driver.StdPrefix, in the std/ directory a program at entry (or the current directory) uses.
func stdSourceMap(entry string) string {
	if entry == "" {
		entry = "."
	}
	dir, _ := sema.ResolveStd(entry)
	return fmt.Sprintf("settings append target.source-map %s %q", driver.StdPrefix, dir)
}

func startLLDB(lldb string, target []string, entry string) int {
	formatters, err := debugger.Formatters(manifest.DefaultCacheRoot())
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	if target[0] == "-p" {
		switch runtime.GOOS {
		case "darwin":
			if out, _ := exec.Command("DevToolsSecurity", "-status").CombinedOutput(); strings.Contains(string(out), "disabled") {
				fmt.Fprintln(os.Stderr, "note: if macOS refuses to attach, run `sudo DevToolsSecurity -enable`")
			}
		case "linux":
			// Ubuntu's default lets a debugger attach only to programs it started.
			if scope, err := os.ReadFile("/proc/sys/kernel/yama/ptrace_scope"); err == nil && strings.TrimSpace(string(scope)) != "0" && os.Geteuid() != 0 {
				fmt.Fprintln(os.Stderr, "note: if Linux refuses to attach, run `sudo sysctl kernel.yama.ptrace_scope=0`")
			}
		}
	}
	args := []string{"-o", fmt.Sprintf("command script import %q", formatters), "-o", stdSourceMap(entry)}
	if in, err := os.Stdin.Stat(); err == nil && in.Mode()&os.ModeCharDevice == 0 && runtime.GOOS != "windows" {
		// lldb would pass piped commands on to the program once it runs.
		args = append(args, "-s", "/dev/stdin")
	}
	cmd := exec.Command(lldb, append(args, target...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	// Ctrl-C is for lldb, which stops the program.
	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt)
	defer signal.Stop(interrupts)
	err = cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	return 0
}
