package main

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"lowlight/internal/format"
	"lowlight/internal/manifest"
)

type fmtFlags struct {
	writeBack bool
	checkOnly bool
	indent    string
	tabWidth  int
	lineWidth int
	paths     []string
}

func parseFmtFlags(args []string) (fmtFlags, error) {
	f := fmtFlags{lineWidth: -1}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-w" || arg == "--write":
			f.writeBack = true
		case arg == "--check" || arg == "-l" || arg == "--list":
			f.checkOnly = true
		case arg == "--indent":
			if i+1 >= len(args) {
				return f, fmt.Errorf("--indent expects `tabs` or `spaces`")
			}
			i++
			f.indent = args[i]
		case strings.HasPrefix(arg, "--indent="):
			f.indent = strings.TrimPrefix(arg, "--indent=")
		case arg == "--tab-width":
			if i+1 >= len(args) {
				return f, fmt.Errorf("--tab-width expects a positive integer")
			}
			i++
			n, err := strconv.Atoi(args[i])
			if err != nil || n <= 0 {
				return f, fmt.Errorf("invalid --tab-width %q", args[i])
			}
			f.tabWidth = n
		case strings.HasPrefix(arg, "--tab-width="):
			val := strings.TrimPrefix(arg, "--tab-width=")
			n, err := strconv.Atoi(val)
			if err != nil || n <= 0 {
				return f, fmt.Errorf("invalid --tab-width %q", val)
			}
			f.tabWidth = n
		case arg == "--line-width":
			if i+1 >= len(args) {
				return f, fmt.Errorf("--line-width expects an integer (0 disables wrapping)")
			}
			i++
			n, err := strconv.Atoi(args[i])
			if err != nil || n < 0 {
				return f, fmt.Errorf("invalid --line-width %q", args[i])
			}
			f.lineWidth = n
		case strings.HasPrefix(arg, "--line-width="):
			val := strings.TrimPrefix(arg, "--line-width=")
			n, err := strconv.Atoi(val)
			if err != nil || n < 0 {
				return f, fmt.Errorf("invalid --line-width %q", val)
			}
			f.lineWidth = n
		default:
			if strings.HasPrefix(arg, "-") && arg != "-" {
				return f, fmt.Errorf("unknown fmt flag %q", arg)
			}
			f.paths = append(f.paths, arg)
		}
	}
	return f, nil
}

func runFmt(args []string) int {
	flags, err := parseFmtFlags(args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	writeBack := flags.writeBack
	checkOnly := flags.checkOnly
	indentOverride := flags.indent
	tabWidthOverride := flags.tabWidth
	lineWidthOverride := flags.lineWidth
	paths := flags.paths

	applyOverrides := func(opts format.Options) format.Options {
		if indentOverride != "" {
			opts.IndentStyle = indentOverride
		}
		if tabWidthOverride > 0 {
			opts.TabWidth = tabWidthOverride
		}
		if lineWidthOverride >= 0 {
			opts.LineWidth = lineWidthOverride
		}
		return opts.Normalized()
	}

	if len(paths) == 1 && paths[0] == "-" {
		raw, err := io.ReadAll(os.Stdin)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error reading stdin: %v\n", err)
			return 1
		}
		cwd, _ := os.Getwd()
		opts := applyOverrides(format.LoadConfig(cwd))
		out, err := format.Format("<stdin>", string(raw), opts)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		if checkOnly {
			if out != string(raw) {
				fmt.Fprintln(os.Stdout, "<stdin>")
				return 1
			}
			return 0
		}
		fmt.Fprint(os.Stdout, out)
		return 0
	}

	if len(paths) == 0 {
		paths = []string{"."}
	}

	var files []string
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		if !info.IsDir() {
			files = append(files, p)
			continue
		}
		rootClean := filepath.Clean(p)
		err = filepath.WalkDir(p, func(fp string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				if filepath.Clean(fp) == rootClean {
					return nil
				}
				base := d.Name()
				if strings.HasPrefix(base, ".") || base == "vendor" || base == "editors" || base == "node_modules" {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasSuffix(d.Name(), ".ll") {
				files = append(files, fp)
			}
			return nil
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "error walking %s: %v\n", p, err)
			return 1
		}
	}

	unformatted := 0
	hadErr := false
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			hadErr = true
			continue
		}
		var out string
		if filepath.Base(file) == manifest.ManifestFilename {
			out, err = manifest.FormatManifestSource(string(raw))
		} else {
			opts := applyOverrides(format.LoadConfig(filepath.Dir(file)))
			out, err = format.Format(file, string(raw), opts)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			hadErr = true
			continue
		}
		changed := out != string(raw)
		if checkOnly {
			if changed {
				fmt.Fprintln(os.Stdout, file)
				unformatted++
			}
			continue
		}
		if writeBack {
			if changed {
				if err := os.WriteFile(file, []byte(out), 0644); err != nil {
					fmt.Fprintf(os.Stderr, "error writing %s: %v\n", file, err)
					hadErr = true
				}
			}
			continue
		}
		fmt.Fprint(os.Stdout, out)
	}

	if hadErr || (checkOnly && unformatted > 0) {
		return 1
	}
	return 0
}
