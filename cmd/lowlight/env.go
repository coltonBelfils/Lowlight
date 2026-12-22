package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"lowlight/internal/debugger"
	"lowlight/internal/driver"
	"lowlight/internal/manifest"
	"lowlight/internal/sema"
	"lowlight/internal/stdembed"
)

// envInfo is what `lowlight env` reports: the toolchain, and which std/ a build of <path>
// would use and why (LOW-271).
type envInfo struct {
	Version       string `json:"version"`
	Backend       string `json:"backend"`
	StdDir        string `json:"std_dir"`
	StdSource     string `json:"std_source"`
	EmbeddedHash  string `json:"embedded_std_hash"`
	EmbeddedFiles int    `json:"embedded_std_files"`
	// StdMatchesEmbedded is set when a std/ on disk is used: whether it is identical to the
	// embedded std (false while editing std, or with a toolchain/std version mismatch).
	StdMatchesEmbedded *bool             `json:"std_matches_embedded,omitempty"`
	CacheDir           string            `json:"cache_dir"`
	LLDB               string            `json:"lldb,omitempty"`     // for `lowlight debug`
	LLDBDAP            string            `json:"lldb_dap,omitempty"` // for debugging in an editor
	Env                map[string]string `json:"env"`
	Warnings           []string          `json:"warnings,omitempty"`
	lldbErr, dapErr    error
}

var envVarNames = []string{"LOWLIGHT_STD", "LOWLIGHT_ROOT", "LOWLIGHT_CACHE", "LOWLIGHT_LLDB", "LOWLIGHT_LLDB_DAP"}

func collectEnvInfo(path string) envInfo {
	info := envInfo{
		Version:  driver.Version,
		Backend:  string((driver.Options{}).EffectiveBackend()),
		CacheDir: manifest.DefaultCacheRoot(),
		Env:      map[string]string{},
	}
	info.LLDB, info.lldbErr = debugger.FindLLDB()
	info.LLDBDAP, info.dapErr = debugger.FindDAP()
	dir, src := sema.ResolveStd(path)
	info.StdDir, info.StdSource = dir, string(src)
	if src == manifest.StdNotFound {
		info.Warnings = append(info.Warnings, "no std/ found and the embedded std could not be extracted to "+info.CacheDir)
	}
	if h, err := stdembed.Hash(); err == nil {
		info.EmbeddedHash = h
		info.EmbeddedFiles = len(stdembed.Files())
	}
	if src != manifest.StdFromEmbedded && src != manifest.StdNotFound && info.EmbeddedHash != "" {
		if h, err := stdembed.HashDir(dir); err == nil {
			same := h == info.EmbeddedHash
			info.StdMatchesEmbedded = &same
		}
	}
	for _, name := range envVarNames {
		info.Env[name] = os.Getenv(name)
	}
	// A set but unusable variable is skipped silently by the lookup; say so here.
	if v := info.Env["LOWLIGHT_STD"]; v != "" && !manifest.IsStdDir(v) {
		info.Warnings = append(info.Warnings, fmt.Sprintf("LOWLIGHT_STD=%s is ignored: it has no core/core.ll", v))
	}
	if v := info.Env["LOWLIGHT_ROOT"]; v != "" && !manifest.IsStdDir(v+string(os.PathSeparator)+"std") {
		info.Warnings = append(info.Warnings, fmt.Sprintf("LOWLIGHT_ROOT=%s is ignored: it has no std/core/core.ll", v))
	}
	return info
}

func writeEnvInfo(w io.Writer, info envInfo) {
	line := func(label, value string) { fmt.Fprintf(w, "%-19s%s\n", label+":", value) }
	line("version", info.Version)
	line("backend", info.Backend)
	line("std", info.StdDir)
	line("std source", info.StdSource)
	if info.StdMatchesEmbedded != nil {
		if *info.StdMatchesEmbedded {
			line("std contents", "identical to the embedded std")
		} else {
			line("std contents", "differs from the embedded std (edited, or another toolchain version)")
		}
	}
	if info.EmbeddedHash != "" {
		line("embedded std", fmt.Sprintf("sha256:%s (%d files)", info.EmbeddedHash, info.EmbeddedFiles))
	}
	line("cache", info.CacheDir)
	line("lldb", foundOr(info.LLDB, info.lldbErr))
	line("lldb-dap", foundOr(info.LLDBDAP, info.dapErr))
	for _, name := range envVarNames {
		v := info.Env[name]
		if v == "" {
			v = "(unset)"
		}
		line(name, v)
	}
	for _, warn := range info.Warnings {
		fmt.Fprintf(w, "warning: %s\n", warn)
	}
}

// foundOr returns path, or why there is none.
func foundOr(path string, err error) string {
	if err != nil {
		return "(" + err.Error() + ")"
	}
	return path
}

// runEnv implements `lowlight env [--json] [<path>]`.
func runEnv(args []string, stdout, stderr io.Writer) int {
	asJSON := false
	path := "."
	for _, a := range args {
		switch {
		case a == "--json":
			asJSON = true
		case strings.HasPrefix(a, "-"):
			fmt.Fprintf(stderr, "error: unknown flag %q for `lowlight env`\n", a)
			return 1
		default:
			path = a
		}
	}
	info := collectEnvInfo(path)
	if asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(info); err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
	} else {
		writeEnvInfo(stdout, info)
	}
	if info.StdSource == string(manifest.StdNotFound) {
		return 1
	}
	return 0
}
