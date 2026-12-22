package debugger

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFind(t *testing.T) {
	const env = "LOWLIGHT_LLDB_DAP"
	names := []string{"lldb-dap", "lldb-vscode"}
	noXcrun := func(string) string { return "" }
	for _, tc := range []struct {
		name, goos string
		tools      []string // on PATH
		override   string
		xcrun      func(string) string
		want, err  string
	}{
		{name: "on PATH", goos: "linux", tools: []string{"lldb-dap", "lldb-dap-18"}, want: "lldb-dap"},
		{name: "newest version", goos: "linux", tools: []string{"lldb-dap-18", "lldb-dap-20", "lldb-vscode-14"}, want: "lldb-dap-20"},
		{name: "older name", goos: "linux", tools: []string{"lldb-vscode-14"}, want: "lldb-vscode-14"},
		{name: "override", goos: "linux", tools: []string{"lldb-dap", "mine"}, override: "mine", want: "mine"},
		{name: "bad override", goos: "linux", tools: []string{"lldb-dap"}, override: "absent", err: "LOWLIGHT_LLDB_DAP=absent can't be run"},
		{name: "xcrun", goos: "darwin", xcrun: func(tool string) string { return "/xcode/" + tool }, want: "/xcode/lldb-dap"},
		{name: "no xcrun on linux", goos: "linux", xcrun: func(tool string) string { return "/xcode/" + tool }, err: "apt install lldb"},
		{name: "missing on macOS", goos: "darwin", err: "lldb-dap not found: install it with `xcode-select --install`, or set LOWLIGHT_LLDB_DAP"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, tool := range tc.tools {
				if err := os.WriteFile(filepath.Join(dir, tool), []byte("#!/bin/sh\n"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("PATH", dir)
			t.Setenv(env, tc.override)
			if tc.xcrun == nil {
				tc.xcrun = noXcrun
			}
			got, err := find(tc.goos, tc.xcrun, env, names...)
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("got %q, %v; want error %q", got, err, tc.err)
				}
				return
			}
			want := tc.want
			if !filepath.IsAbs(want) {
				want = filepath.Join(dir, want)
			}
			if err != nil || got != want {
				t.Errorf("got %q, %v; want %q", got, err, want)
			}
		})
	}
}
