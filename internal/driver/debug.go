package driver

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"lowlight/internal/manifest"
)

// BuildDebug builds the program or, in test mode, the tests of one package for a debugger, and
// returns the path of the executable. It stays there after the debugging session, so that a running
// session and the next build can share its cached parts.
func BuildDebug(opts Options) (string, error) {
	opts.DebugInfo = true
	var err error
	if opts.TestMode {
		opts, err = oneTestPackage(opts)
	} else {
		opts, _, err = ResolveOptions(opts)
	}
	if err != nil {
		return "", err
	}
	if t, host := manifest.ParseTarget(opts.TargetTriple), manifest.ParseTarget(""); t.OS != host.OS || t.Arch != host.Arch {
		return "", fmt.Errorf("can't debug a program built for another target (%s)", opts.TargetTriple)
	}

	entry, err := filepath.Abs(opts.EntryPath)
	if err != nil {
		return "", err
	}
	// Programs with the same name must not replace each other.
	sum := sha256.Sum256([]byte(entry))
	root := manifest.DefaultCacheRoot()
	if opts.CacheRoot != "" {
		root = opts.CacheRoot
	} else if ctx := opts.ManifestCtx; ctx != nil && ctx.RootDir() != "" {
		root = filepath.Join(ctx.RootDir(), ".lowlight")
	}
	dir := filepath.Join(root, "debug", hex.EncodeToString(sum[:6]))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	name := defaultOutputBinWithManifest(opts.EntryPath, opts.ManifestCtx)
	if opts.TestMode {
		name += "_test"
	}
	opts.OutPath = filepath.Join(dir, filepath.Base(name))
	return Build(opts)
}

// oneTestPackage narrows opts to the one package or file whose tests match its filter.
func oneTestPackage(opts Options) (Options, error) {
	opts, _, candidates, err := testCandidates(opts)
	if err != nil {
		return opts, err
	}
	filter, err := compileTestFilterRegex(opts)
	if err != nil {
		return opts, err
	}
	var found []testListTarget
	var names []string
	for _, cand := range candidates {
		if len(discoverTestsInCandidate(opts, cand, manifest.ParseTarget(opts.TargetTriple), "", filter)) > 0 {
			found = append(found, cand)
			names = append(names, cand.path)
		}
	}
	if len(found) == 0 && len(candidates) == 1 {
		found = candidates // it may have a `test_main`
	}
	switch len(found) {
	case 0:
		return opts, ErrNoTests
	case 1:
	default:
		return opts, fmt.Errorf("only one package can be debugged at a time, and these have matching tests: %s", strings.Join(names, ", "))
	}
	opts.EntryPath = found[0].path
	opts.Targets = nil
	opts.Package = ""
	opts.Workspace = false
	opts.ManifestCtx = nil
	opts, _, err = ResolveOptions(opts)
	return opts, err
}
