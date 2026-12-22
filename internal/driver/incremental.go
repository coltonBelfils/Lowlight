package driver

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"

	"lowlight/internal/codegen"
	"lowlight/internal/ir"
	"lowlight/internal/manifest"
	"lowlight/internal/sema"
)

// BuildStats reports two-phase incremental package compilation metrics (`SPECIFICATION.md §14.7`).
type BuildStats struct {
	TwoPhase       bool
	ObjectCacheDir string
	PackageUnits   int
	CacheHits      int
	CacheMisses    int
}

// maxParallelCompiles bounds concurrent Phase 1 compiler processes. LOWLIGHT_JOBS
// overrides the default of runtime.NumCPU().
func maxParallelCompiles() int {
	if v := strings.TrimSpace(os.Getenv("LOWLIGHT_JOBS")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	if n := runtime.NumCPU(); n > 0 {
		return n
	}
	return 1
}

// publishObjCacheEntry copies tmpObj into the cache at cacheObj through a temp file in
// cacheDir and a rename, so concurrent builds never observe a partial `.o`.
func publishObjCacheEntry(cacheDir, tmpObj, cacheObj string) bool {
	stage, err := os.CreateTemp(cacheDir, ".tmp-obj-*.o")
	if err != nil {
		return false
	}
	stagePath := stage.Name()
	raw, err := os.ReadFile(tmpObj)
	if err == nil {
		_, err = stage.Write(raw)
	}
	if closeErr := stage.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(stagePath, cacheObj)
	}
	if err != nil {
		_ = os.Remove(stagePath)
		return false
	}
	return true
}

func resolveObjCacheDir(opts Options, ctx *manifest.ProjectContext) string {
	if opts.CacheRoot != "" {
		return filepath.Join(opts.CacheRoot, "obj")
	}
	if ctx != nil && ctx.RootDir() != "" {
		return filepath.Join(ctx.RootDir(), ".lowlight", "cache", "obj")
	}
	return filepath.Join(manifest.DefaultCacheRoot(), "obj")
}

// filterCompileFlags strips linker-only flags so `cc -c` compiles cleanly under `-Werror`.
func filterCompileFlags(flags []string) []string {
	var out []string
	skipNext := false
	for _, f := range flags {
		if skipNext {
			skipNext = false
			continue
		}
		if f == "-framework" || f == "-rpath" || f == "-L" || f == "-l" {
			skipNext = true
			continue
		}
		if strings.HasPrefix(f, "-l") || strings.HasPrefix(f, "-L") || strings.HasPrefix(f, "-Wl,") {
			continue
		}
		out = append(out, f)
	}
	return out
}

var (
	ccVersionMu    sync.Mutex
	ccVersionCache = map[string]string{}
)

func ccVersionFingerprint(cc string) string {
	ccVersionMu.Lock()
	if fp, ok := ccVersionCache[cc]; ok {
		ccVersionMu.Unlock()
		return fp
	}
	ccVersionMu.Unlock()

	out, err := exec.Command(cc, "--version").CombinedOutput()
	fp := "unknown"
	if err == nil {
		fp = strings.TrimSpace(string(out))
	}
	ccVersionMu.Lock()
	ccVersionCache[cc] = fp
	ccVersionMu.Unlock()
	return fp
}

func collectObjCacheInputs(checked *sema.CheckedProgram, compileFlags []string) []string {
	if checked == nil {
		return nil
	}
	var inputs []string

	// Include hashes of all comptime-embedded files.
	embeds := append([]sema.EmbeddedFileInfo(nil), checked.EmbeddedFiles...)
	sort.Slice(embeds, func(i, j int) bool {
		return embeds[i].Path < embeds[j].Path
	})
	for _, ef := range embeds {
		inputs = append(inputs, fmt.Sprintf("embed:%s=%s", ef.Path, ef.SHA256))
	}

	// Include resolved external header hashes for local headers (and names for system headers).
	searchDirs := make([]string, 0, len(checked.Modules)+4)
	seenDir := map[string]bool{}
	addDir := func(d string) {
		if d == "" {
			return
		}
		clean := filepath.Clean(d)
		if !seenDir[clean] {
			seenDir[clean] = true
			searchDirs = append(searchDirs, clean)
		}
	}
	for _, m := range checked.Modules {
		if m != nil && m.Path != "" {
			addDir(filepath.Dir(m.Path))
		}
	}
	for i := 0; i < len(compileFlags); i++ {
		f := compileFlags[i]
		switch {
		case (f == "-I" || f == "-isystem" || f == "-iquote") && i+1 < len(compileFlags):
			addDir(compileFlags[i+1])
			i++
		case strings.HasPrefix(f, "-I") && len(f) > 2:
			addDir(f[2:])
		case strings.HasPrefix(f, "-isystem") && len(f) > len("-isystem"):
			addDir(f[len("-isystem"):])
		case strings.HasPrefix(f, "-iquote") && len(f) > len("-iquote"):
			addDir(f[len("-iquote"):])
		}
	}
	hdrs := append([]string(nil), checked.ExternHeaders...)
	sort.Strings(hdrs)
	seenHdr := map[string]bool{}
	var hashHeader func(hdr string, baseDir string)
	hashHeader = func(hdr string, baseDir string) {
		if hdr == "" {
			return
		}
		var resolved string
		var data []byte
		if filepath.IsAbs(hdr) {
			if b, err := os.ReadFile(hdr); err == nil {
				resolved = filepath.Clean(hdr)
				data = b
			}
		} else {
			tryDirs := searchDirs
			if baseDir != "" {
				tryDirs = append([]string{baseDir}, searchDirs...)
			}
			for _, d := range tryDirs {
				cand := filepath.Join(d, hdr)
				if b, err := os.ReadFile(cand); err == nil {
					resolved = filepath.Clean(cand)
					data = b
					break
				}
			}
		}
		key := resolved
		if key == "" {
			key = hdr
		}
		if seenHdr[key] {
			return
		}
		seenHdr[key] = true
		if data != nil {
			sum := sha256.Sum256(data)
			inputs = append(inputs, fmt.Sprintf("hdr:%s=%s", key, hex.EncodeToString(sum[:])))
			hdrDir := filepath.Dir(resolved)
			for _, line := range strings.Split(string(data), "\n") {
				trimmed := strings.TrimSpace(line)
				if !strings.HasPrefix(trimmed, "#") {
					continue
				}
				rest := strings.TrimSpace(trimmed[1:])
				if !strings.HasPrefix(rest, "include") {
					continue
				}
				rest = strings.TrimSpace(rest[len("include"):])
				if len(rest) >= 2 && rest[0] == '"' {
					if end := strings.IndexByte(rest[1:], '"'); end > 0 {
						hashHeader(rest[1:1+end], hdrDir)
					}
				}
			}
		} else {
			inputs = append(inputs, "hdr:"+hdr)
		}
	}
	for _, hdr := range hdrs {
		hashHeader(hdr, "")
	}
	return inputs
}

func computeObjCacheKey(backend BackendKind, cc, ccVer, targetTriple string, release bool, optLevel string, testMode bool, compileFlags, extraInputs []string, pu codegen.PackageUnit) string {
	h := sha256.New()
	fmt.Fprintf(h, "lowlight-obj-v2\ncompiler=%s\nbackend=%s\ncc=%s\nccver=%s\ntarget=%s\nrelease=%v\nopt=%s\ntest=%v\npkg=%s\n",
		Version, backend, cc, ccVer, targetTriple, release, optLevel, testMode, pu.PkgID)
	for _, f := range compileFlags {
		h.Write([]byte("flag="))
		h.Write([]byte(f))
		h.Write([]byte{'\n'})
	}
	for _, in := range extraInputs {
		h.Write([]byte("input="))
		h.Write([]byte(in))
		h.Write([]byte{'\n'})
	}
	h.Write([]byte("---\n"))
	h.Write([]byte(pu.Source))
	return hex.EncodeToString(h.Sum(nil))
}

func buildTwoPhase(
	backend BackendKind,
	opts Options,
	ctx *manifest.ProjectContext,
	checked *sema.CheckedProgram,
	mirProg *ir.Program,
	absOut string,
) (BuildStats, error) {
	var stats BuildStats

	var split codegen.SplitUnits
	if backend == BackendLLVM {
		split = codegen.EmitLLVMSplit(mirProg)
	} else {
		split = codegen.EmitCSplit(mirProg)
	}
	if len(split.PackageUnits) == 0 {
		return stats, nil
	}

	cc := ResolveCC(opts.CC)
	if cc == "cc" {
		if clangPath, err := exec.LookPath("clang"); err == nil && clangPath != "" {
			cc = clangPath
		}
	}
	if backend == BackendC11 && opts.TargetTriple != "" {
		baseCC := strings.ToLower(filepath.Base(cc))
		if strings.Contains(baseCC, "gcc") && !strings.Contains(baseCC, "clang") {
			return stats, fmt.Errorf("--target=%s requires clang (current C compiler is %s; pass --cc=clang)", opts.TargetTriple, cc)
		}
	}

	tmpDir, err := os.MkdirTemp("", "lowlight-split-build-*")
	if err != nil {
		return stats, fmt.Errorf("failed to create temp build directory: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	mFlags, mLibs := collectManifestLinkFlags(ctx, checked.ResolvedDeps, checked.Target)
	allFlags := make([]string, 0, len(mFlags)+len(opts.ExtraCFlags))
	allFlags = append(allFlags, mFlags...)
	allFlags = append(allFlags, opts.ExtraCFlags...)
	compileFlags := filterCompileFlags(allFlags)

	cacheDir := resolveObjCacheDir(opts, ctx)
	cacheWritable := os.MkdirAll(cacheDir, 0o755) == nil

	stats.TwoPhase = true
	stats.ObjectCacheDir = cacheDir
	stats.PackageUnits = len(split.PackageUnits)

	baseCompileArgs := func() []string {
		var a []string
		if backend == BackendLLVM {
			a = append(a, "-Wno-override-module")
		} else {
			a = append(a, "-std=c11", "-fno-strict-aliasing") // see buildC11
		}
		if opts.TargetTriple != "" {
			a = append(a, "--target="+opts.TargetTriple)
		}
		a = append(a, opts.optArgs()...)
		return append(a, opts.debugMapArgs(tmpDir)...)
	}

	srcExt := ".ll"
	if backend == BackendC11 {
		srcExt = ".c"
	}

	targetKey := opts.TargetTriple
	if checked != nil && checked.Target.Triple != "" {
		targetKey = checked.Target.Triple
	}
	ccVer := ccVersionFingerprint(cc)
	extraInputs := collectObjCacheInputs(checked, compileFlags)
	// Phase 1: look up every package unit, then compile the misses in parallel (bounded
	// by maxParallelCompiles). Results keep package order, so the link line and any
	// reported error are the same as a serial build's.
	objFiles := make([]string, len(split.PackageUnits))
	type missJob struct {
		idx      int
		pu       codegen.PackageUnit
		cacheObj string
	}
	var misses []missJob
	for idx, pu := range split.PackageUnits {
		key := computeObjCacheKey(backend, cc, ccVer, targetKey, opts.Release, opts.objCacheOptKey(), opts.TestMode, compileFlags, extraInputs, pu)
		cacheObj := filepath.Join(cacheDir, fmt.Sprintf("%s-%s.o", pu.PkgTag, key[:32]))
		if cacheWritable {
			if st, statErr := os.Stat(cacheObj); statErr == nil && !st.IsDir() && st.Size() > 0 {
				stats.CacheHits++
				touchObjCacheEntry(cacheObj)
				objFiles[idx] = cacheObj
				continue
			}
		}
		stats.CacheMisses++
		misses = append(misses, missJob{idx: idx, pu: pu, cacheObj: cacheObj})
	}

	compileUnit := func(job missJob) (string, error) {
		idx, pu := job.idx, job.pu
		unitSrcPath := filepath.Join(tmpDir, fmt.Sprintf("pkg_%d_%s%s", idx, pu.PkgTag, srcExt))
		if err := os.WriteFile(unitSrcPath, []byte(pu.Source), 0o644); err != nil {
			return "", fmt.Errorf("failed to write Phase 1 unit %s: %w", pu.PkgID, err)
		}

		tmpObj := filepath.Join(tmpDir, fmt.Sprintf("pkg_%d_%s.o", idx, pu.PkgTag))
		args := baseCompileArgs()
		args = append(args, "-c", "-o", tmpObj, unitSrcPath)
		args = append(args, compileFlags...)

		var ccStderr bytes.Buffer
		cmd := exec.Command(cc, args...)
		cmd.Stderr = &ccStderr
		cmd.Stdout = &ccStderr
		acquireCCSlot()
		runErr := cmd.Run()
		releaseCCSlot()
		if runErr != nil {
			return "", fmt.Errorf("%s Phase 1 compilation failed for package %q (%s %s):\n%s\n%w",
				strings.ToUpper(string(backend)), pu.PkgID, cc, strings.Join(args, " "), strings.TrimSpace(ccStderr.String()), runErr)
		}
		if cacheWritable && publishObjCacheEntry(cacheDir, tmpObj, job.cacheObj) {
			return job.cacheObj, nil
		}
		return tmpObj, nil
	}

	errs := make([]error, len(split.PackageUnits))
	sem := make(chan struct{}, maxParallelCompiles())
	var wg sync.WaitGroup
	for _, job := range misses {
		wg.Add(1)
		sem <- struct{}{}
		go func(job missJob) {
			defer wg.Done()
			defer func() { <-sem }()
			objFiles[job.idx], errs[job.idx] = compileUnit(job)
		}(job)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return stats, err
		}
	}
	if cacheWritable {
		evictObjCache(cacheDir, objCacheBudget(opts), objFiles)
	}

	// Phase 2: Compile shared specialization/runtime/entry link unit and link with cached Phase 1 `.o` objects.
	linkSrcPath := filepath.Join(tmpDir, "program_link"+srcExt)
	if err := os.WriteFile(linkSrcPath, []byte(split.LinkUnit), 0o644); err != nil {
		return stats, fmt.Errorf("failed to write Phase 2 link unit: %w", err)
	}

	linkArgs := baseCompileArgs()
	linkArgs = append(linkArgs, "-o", absOut, linkSrcPath)
	linkArgs = append(linkArgs, objFiles...)
	linkArgs = append(linkArgs, allFlags...)
	linkArgs = append(linkArgs, mLibs...)
	linkArgs = append(linkArgs, targetSystemLibs(checked.Target)...)

	var linkStderr bytes.Buffer
	cmd := exec.Command(cc, linkArgs...)
	cmd.Stderr = &linkStderr
	cmd.Stdout = &linkStderr
	if runErr := cmd.Run(); runErr != nil {
		return stats, fmt.Errorf("%s Phase 2 link failed (%s %s):\n%s\n%w",
			strings.ToUpper(string(backend)), cc, strings.Join(linkArgs, " "), strings.TrimSpace(linkStderr.String()), runErr)
	}
	return stats, opts.finishDebugMap(absOut, checked.Target)
}
