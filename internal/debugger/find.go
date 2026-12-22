package debugger

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// FindLLDB returns the path of lldb.
func FindLLDB() (string, error) {
	return find(runtime.GOOS, xcrun, "LOWLIGHT_LLDB", "lldb")
}

// FindDAP returns the path of lldb-dap, which lets editors drive lldb.
func FindDAP() (string, error) {
	return find(runtime.GOOS, xcrun, "LOWLIGHT_LLDB_DAP", "lldb-dap", "lldb-vscode")
}

// find looks for the first of names, which are the tool's current name and its older ones.
func find(goos string, xcrun func(tool string) string, env string, names ...string) (string, error) {
	if path := os.Getenv(env); path != "" {
		found, err := exec.LookPath(path)
		if err != nil {
			return "", fmt.Errorf("%s=%s can't be run: %w", env, path, err)
		}
		return found, nil
	}
	for _, name := range names {
		if path, err := exec.LookPath(name); err == nil {
			return path, nil
		}
		if goos == "darwin" {
			// Xcode's lldb-dap is not on PATH.
			if path := xcrun(name); path != "" {
				return path, nil
			}
		}
	}
	// Linux distributions add the version: lldb-18.
	for version := 40; version >= 11; version-- {
		for _, name := range names {
			if path, err := exec.LookPath(fmt.Sprintf("%s-%d", name, version)); err == nil {
				return path, nil
			}
		}
	}
	install := "install LLVM's lldb"
	switch goos {
	case "darwin":
		install = "install it with `xcode-select --install`"
	case "linux":
		install = "install your distribution's lldb package, such as `sudo apt install lldb`"
	}
	return "", fmt.Errorf("%s not found: %s, or set %s to its path", names[0], install, env)
}

func xcrun(tool string) string {
	out, err := exec.Command("xcrun", "-f", tool).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
