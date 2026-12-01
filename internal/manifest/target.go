package manifest

import (
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// TargetInfo identifies the normalized OS, architecture, endianness, pointer width, and triple for a compilation target.
type TargetInfo struct {
	OS      string // "linux", "darwin", "windows", "freebsd", "openbsd", "netbsd", "wasm", "unknown"
	Arch    string // "amd64", "arm64", "riscv64", "x86", "wasm32", "wasm64", "unknown"
	Endian  string // "little" or "big"
	Triple  string // Target triple (explicit or canonical host default)
	IsUnix  bool
	PtrSize int // 4 or 8
	PtrBits int // 32 or 64
}

var knownOS = map[string]bool{
	"linux":   true,
	"darwin":  true,
	"windows": true,
	"freebsd": true,
	"openbsd": true,
	"netbsd":  true,
	"wasm":    true,
}

var knownOSGroups = map[string]bool{
	"unix": true,
}

var knownArch = map[string]bool{
	"amd64":   true,
	"x86_64":  true,
	"arm64":   true,
	"aarch64": true,
	"riscv64": true,
	"x86":     true,
	"386":     true,
	"wasm32":  true,
	"wasm64":  true,
}

// ParseTarget converts an optional target triple (or empty for host defaults) into canonical TargetInfo.
func ParseTarget(triple string) TargetInfo {
	t := strings.TrimSpace(triple)
	osName := NormalizeOS(runtime.GOOS)
	if osName == "" {
		osName = "unknown"
	}
	archName := NormalizeArch(runtime.GOARCH)
	if archName == "" {
		archName = "unknown"
	}
	rawArch := strings.ToLower(runtime.GOARCH)
	endian := "little"
	if isBigEndianArch(rawArch) {
		endian = "big"
	}
	if t != "" {
		lower := strings.ToLower(t)
		parts := strings.Split(lower, "-")
		foundArch := false
		foundOS := false
		rawArch = ""
		for _, part := range parts {
			if !foundArch {
				if a := NormalizeArch(part); a != "" {
					archName = a
					rawArch = part
					foundArch = true
				}
			}
			if !foundOS {
				if o := NormalizeOS(part); o != "" {
					osName = o
					foundOS = true
				}
			}
		}
		if !foundArch {
			// Single-token OS specifiers like ParseTarget("linux") preserve host arch; full triples mark unknown.
			if len(parts) > 1 || !foundOS {
				archName = "unknown"
				rawArch = parts[0]
			} else {
				rawArch = strings.ToLower(runtime.GOARCH)
			}
		}
		if !foundOS {
			if archName == "wasm32" || archName == "wasm64" {
				osName = "wasm"
			} else if len(parts) > 1 || !foundArch {
				osName = "unknown"
			}
		}
		if isBigEndianArch(rawArch) {
			endian = "big"
		} else {
			endian = "little"
		}
	}
	if t == "" {
		t = canonicalTriple(osName, archName)
	}
	ptrSize := 8
	if is32BitArch(archName, rawArch) {
		ptrSize = 4
	}
	return TargetInfo{
		OS:      osName,
		Arch:    archName,
		Endian:  endian,
		Triple:  t,
		IsUnix:  isUnixOS(osName),
		PtrSize: ptrSize,
		PtrBits: ptrSize * 8,
	}
}

// OSArch returns the normalized `<os>/<arch>` pair for the target.
func (ti TargetInfo) OSArch() string {
	return ti.OS + "/" + ti.Arch
}

// CSymbolPrefix returns the leading prefix the target C ABI adds to symbol names (`_` on Darwin).
func (ti TargetInfo) CSymbolPrefix() string {
	if ti.OS == "darwin" {
		return "_"
	}
	return ""
}

// CanonicalTriple returns the canonical target triple derived from the normalized OS and architecture.
func (ti TargetInfo) CanonicalTriple() string {
	return canonicalTriple(ti.OS, ti.Arch)
}

// LLVMTriple returns the target triple to emit in LLVM IR headers, preserving an explicit
// 3+ component triple and falling back to CanonicalTriple() for shorthand or empty specs.
func (ti TargetInfo) LLVMTriple() string {
	if ti.Triple != "" && strings.Count(ti.Triple, "-") >= 2 {
		return ti.Triple
	}
	return ti.CanonicalTriple()
}

// LLVMDataLayout returns the LLVM target datalayout string for the normalized OS and architecture.
func (ti TargetInfo) LLVMDataLayout() string {
	if ti.Arch == "wasm32" {
		return "e-m:e-p:32:32-p10:8:8-p20:8:8-i64:64-n32:64-S128-ni:1:10:20"
	}
	if ti.Arch == "wasm64" {
		return "e-m:e-p:64:64-p10:8:8-p20:8:8-i64:64-n32:64-S128-ni:1:10:20"
	}
	switch ti.OS {
	case "windows":
		switch ti.Arch {
		case "arm64":
			return "e-m:w-p:64:64-i32:32-i64:64-i128:128-n32:64-S128"
		case "x86":
			return "e-m:x-p:32:32-p270:32:32-p271:32:32-p272:64:64-i64:64-f80:32-n8:16:32-a:0:32-S32"
		default:
			return "e-m:w-p270:32:32-p271:32:32-p272:64:64-i64:64-f80:128-n8:16:32:64-S128"
		}
	case "darwin":
		switch ti.Arch {
		case "arm64":
			return "e-m:o-i64:64-i128:128-n32:64-S128"
		default:
			return "e-m:o-p270:32:32-p271:32:32-p272:64:64-i64:64-f80:128-n8:16:32:64-S128"
		}
	default:
		switch ti.Arch {
		case "arm64":
			return "e-m:e-i8:8:32-i16:16:32-i64:64-i128:128-n32:64-S128"
		case "riscv64":
			return "e-m:e-p:64:64-i64:64-i128:128-n32:64-S128"
		case "x86":
			return "e-m:e-p:32:32-p270:32:32-p271:32:32-p272:64:64-f64:32:64-f80:32-n8:16:32-S128"
		default:
			return "e-m:e-p270:32:32-p271:32:32-p272:64:64-i64:64-f80:128-n8:16:32:64-S128"
		}
	}
}

func canonicalTriple(osName, archName string) string {
	arch := archName
	switch archName {
	case "amd64":
		arch = "x86_64"
	case "arm64":
		arch = "aarch64"
	case "x86":
		arch = "i686"
	}
	switch osName {
	case "darwin":
		return arch + "-apple-darwin"
	case "linux":
		return arch + "-unknown-linux-gnu"
	case "windows":
		return arch + "-pc-windows-msvc"
	case "freebsd":
		return arch + "-unknown-freebsd"
	case "openbsd":
		return arch + "-unknown-openbsd"
	case "netbsd":
		return arch + "-unknown-netbsd"
	case "wasm":
		return arch + "-unknown-wasi"
	default:
		return arch + "-unknown-" + osName
	}
}

func isBigEndianArch(arch string) bool {
	p := strings.ToLower(strings.TrimSpace(arch))
	if p == "" || strings.HasSuffix(p, "le") || strings.HasSuffix(p, "el") {
		return false
	}
	switch p {
	case "s390x", "mips", "mips64", "powerpc", "ppc", "ppc64", "powerpc64", "sparc", "sparc64",
		"armeb", "arm64be", "aarch64_be", "mipsbe", "mipseb", "mips64be", "mips64eb":
		return true
	}
	return strings.HasSuffix(p, "_be")
}

func is32BitArch(normArch, rawArch string) bool {
	if normArch == "x86" || normArch == "wasm32" {
		return true
	}
	p := strings.ToLower(strings.TrimSpace(rawArch))
	switch p {
	case "x86", "386", "i386", "i486", "i586", "i686", "wasm32",
		"arm", "armeb", "mips", "mipsle", "mipsel", "mipsbe", "mipseb",
		"riscv32", "ppc", "powerpc", "sparc":
		return true
	}
	return strings.HasPrefix(p, "armv")
}

// NormalizeOS maps an OS name or triple component to Lowlight's canonical OS identifier.
func NormalizeOS(s string) string {
	lower := strings.ToLower(strings.TrimSpace(s))
	switch {
	case strings.HasPrefix(lower, "darwin"), strings.HasPrefix(lower, "macos"), strings.HasPrefix(lower, "macosx"):
		return "darwin"
	case strings.HasPrefix(lower, "linux"):
		return "linux"
	case strings.HasPrefix(lower, "win"), strings.HasPrefix(lower, "mingw"), strings.HasPrefix(lower, "msvc"):
		return "windows"
	case strings.HasPrefix(lower, "freebsd"):
		return "freebsd"
	case strings.HasPrefix(lower, "openbsd"):
		return "openbsd"
	case strings.HasPrefix(lower, "netbsd"):
		return "netbsd"
	case strings.HasPrefix(lower, "wasi"), lower == "wasm":
		return "wasm"
	default:
		return ""
	}
}

// NormalizeArch maps an architecture name or triple component to Lowlight's canonical arch identifier.
func NormalizeArch(s string) string {
	lower := strings.ToLower(strings.TrimSpace(s))
	switch lower {
	case "amd64", "x86_64", "x64":
		return "amd64"
	case "arm64", "aarch64":
		return "arm64"
	case "riscv64":
		return "riscv64"
	case "x86", "386", "i386", "i486", "i586", "i686":
		return "x86"
	case "wasm32":
		return "wasm32"
	case "wasm64":
		return "wasm64"
	default:
		return ""
	}
}

func isUnixOS(osName string) bool {
	switch osName {
	case "linux", "darwin", "freebsd", "openbsd", "netbsd":
		return true
	default:
		return false
	}
}

// TargetSelectorSpecificity ranks target selectors from broadest (0/1) to most
// specific (5) so more specific `[target.<selector>]` entries override broader ones.
func TargetSelectorSpecificity(selector string) int {
	sel := strings.ToLower(strings.TrimSpace(selector))
	if sel == "" {
		return 0
	}
	if sel == "unix" {
		return 1
	}
	if !strings.Contains(sel, "-") {
		if NormalizeArch(sel) != "" {
			return 2
		}
		if NormalizeOS(sel) != "" {
			return 3
		}
		if osPart, archPart, ok := splitOSArchSelector(sel); ok && (osPart == "unix" || NormalizeOS(osPart) != "") && NormalizeArch(archPart) != "" {
			return 4
		}
		return 0
	}
	parts := strings.Split(sel, "-")
	if len(parts) >= 3 {
		return 5
	}
	return 4
}

func splitOSArchSelector(sel string) (string, string, bool) {
	if idx := strings.IndexByte(sel, '-'); idx > 0 && idx < len(sel)-1 && !strings.Contains(sel[idx+1:], "-") {
		return sel[:idx], sel[idx+1:], true
	}
	// Support underscore pairs like `linux_amd64`, `unix_arm64`, `macos_aarch64`, `linux_x86_64`.
	if idx := strings.IndexByte(sel, '_'); idx > 0 && idx < len(sel)-1 {
		left, right := sel[:idx], sel[idx+1:]
		if (left == "unix" || NormalizeOS(left) != "") && NormalizeArch(right) != "" {
			return left, right, true
		}
	}
	return "", "", false
}

// SortTargetSelectors orders selectors from least specific to most specific
// (breaking ties lexicographically) so later entries override earlier ones cleanly.
func SortTargetSelectors(selectors []string) {
	sort.Slice(selectors, func(i, j int) bool {
		si := TargetSelectorSpecificity(selectors[i])
		sj := TargetSelectorSpecificity(selectors[j])
		if si != sj {
			return si < sj
		}
		return selectors[i] < selectors[j]
	})
}

// MatchesSelector checks whether a `[target.<selector>]` selector matches target.
func (ti TargetInfo) MatchesSelector(selector string) bool {
	sel := strings.ToLower(strings.TrimSpace(selector))
	if sel == "" || sel == "unknown" {
		return false
	}
	if sel == "unix" {
		return ti.IsUnix
	}
	if normOS := NormalizeOS(sel); normOS != "" && ti.OS != "" && ti.OS != "unknown" && normOS == ti.OS {
		return true
	}
	if normArch := NormalizeArch(sel); normArch != "" && ti.Arch != "" && ti.Arch != "unknown" && normArch == ti.Arch {
		return true
	}
	if ti.Triple != "" && strings.EqualFold(sel, ti.Triple) {
		return true
	}
	// Support `os-arch`, `os_arch`, `unix-arch`, `unix_arch` pairs (including aliases like `macos-aarch64` / `linux_x86_64`).
	if left, right, ok := splitOSArchSelector(sel); ok {
		osMatch := false
		if left == "unix" {
			osMatch = ti.IsUnix
		} else if normOS := NormalizeOS(left); normOS != "" && ti.OS != "" && ti.OS != "unknown" {
			osMatch = normOS == ti.OS
		}
		normArch := NormalizeArch(right)
		if osMatch && normArch != "" && ti.Arch != "" && ti.Arch != "unknown" && normArch == ti.Arch {
			return true
		}
		// Also support reversed `arch-os` pairs like `amd64-linux`.
		if normA := NormalizeArch(left); normA != "" && ti.Arch != "" && ti.Arch != "unknown" && normA == ti.Arch {
			if right == "unix" && ti.IsUnix {
				return true
			}
			if normO := NormalizeOS(right); normO != "" && ti.OS != "" && ti.OS != "unknown" && normO == ti.OS {
				return true
			}
		}
	}
	// Full target triple selector (e.g. `aarch64-unknown-linux-gnu`).
	if strings.Contains(sel, "-") {
		parsed := ParseTarget(sel)
		if parsed.OS != "" && parsed.OS != "unknown" && parsed.Arch != "" && parsed.Arch != "unknown" &&
			parsed.OS == ti.OS && parsed.Arch == ti.Arch {
			return true
		}
	}
	return false
}

// IsTestFile reports whether filename is a package-scoped test file (`*_test.ll`) per SPECIFICATION.md §4.1.
func IsTestFile(filename string) bool {
	base := filepath.Base(filename)
	return strings.HasSuffix(base, "_test.ll")
}

// MatchesTargetSuffix checks Go-style OS/arch filename suffixes per SPECIFICATION.md §4.1:
//   - `<stem>_<os>.ll` (e.g. `fs_linux.ll`, `fs_darwin.ll`, `fs_windows.ll`)
//   - `<stem>_<osgroup>.ll` (e.g. `fs_unix.ll`)
//   - `<stem>_<arch>.ll` (e.g. `asm_arm64.ll`, `asm_amd64.ll`)
//   - `<stem>_<os>_<arch>.ll` (e.g. `sys_linux_amd64.ll`)
// Test suffix `_test.ll` is stripped before checking platform tags (`fs_unix_test.ll`).
// Files without recognized platform suffixes match all targets unconditionally.
func MatchesTargetSuffix(filename string, target TargetInfo) bool {
	base := filepath.Base(filename)
	if !strings.HasSuffix(base, ".ll") {
		return false
	}
	stem := strings.TrimSuffix(base, ".ll")
	stem = strings.TrimSuffix(stem, "_test")
	parts := strings.Split(stem, "_")
	if len(parts) < 2 {
		return true
	}

	last := strings.ToLower(parts[len(parts)-1])
	prev := ""
	if len(parts) >= 3 {
		prev = strings.ToLower(parts[len(parts)-2])
	}

	// Check `<stem>_<os>_<arch>` or `<stem>_<osgroup>_<arch>`.
	if knownArch[last] {
		if !archMatches(last, target.Arch) {
			return false
		}
		if prev != "" && (knownOS[prev] || knownOSGroups[prev]) {
			return osOrGroupMatches(prev, target)
		}
		return true
	}
	// Check `<stem>_<os>` or `<stem>_<osgroup>`.
	if knownOS[last] || knownOSGroups[last] {
		return osOrGroupMatches(last, target)
	}
	return true
}

func archMatches(tag, targetArch string) bool {
	if norm := NormalizeArch(tag); norm != "" {
		tag = norm
	}
	return tag != "" && tag != "unknown" && tag == targetArch
}

func osOrGroupMatches(tag string, target TargetInfo) bool {
	if tag == "unix" {
		return target.IsUnix
	}
	return tag == target.OS
}
