package main

import (
	"fmt"
	"os"
	"strings"

	"lowlight/internal/docgen"
	"lowlight/internal/site"
)

func runDoc(args []string) int {
	opts, err := parseDocFlags(args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}

	// Markdown output and link checking are handled by docgen; HTML by the shared site builder.
	format := strings.ToLower(opts.Format)
	htmlOut := ""
	if (format == "" || format == "html") && opts.OutputDir != "" {
		htmlOut = opts.OutputDir
		opts.OutputDir = ""
	}
	if htmlOut != "" {
		ld, lerr := docgen.Load(opts.Paths, opts.ProjectRoot)
		if lerr != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", lerr)
			return 1
		}
		requestedSet := make(map[string]bool, len(ld.Files))
		for _, f := range ld.Files {
			requestedSet[f] = true
		}
		broken := ld.Index.ValidateLinks(requestedSet)
		for _, bl := range broken {
			fmt.Fprintln(os.Stderr, bl.String())
		}
		if opts.CheckLinks && len(broken) > 0 {
			fmt.Fprintf(os.Stderr, "error: found %d unresolved intra-doc link(s)\n", len(broken))
			return 1
		}
		if opts.CheckPanics {
			missing := ld.Index.LintPanics(requestedSet)
			for _, m := range missing {
				fmt.Fprintln(os.Stderr, m.String())
			}
			if len(missing) > 0 {
				fmt.Fprintf(os.Stderr, "error: found %d public function(s) that can panic without a `# Panics` doc section\n", len(missing))
				return 1
			}
		}
		s, probs, berr := site.BuildAPIDocs(site.APIDocsConfig{Loaded: ld, OutDir: htmlOut})
		if berr != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", berr)
			return 1
		}
		for _, p := range probs {
			fmt.Fprintln(os.Stderr, "warning:", p)
		}
		pkgs := 0
		for _, p := range s.Pages {
			if p.Layout == "api" {
				pkgs++
			}
		}
		fmt.Fprintf(os.Stdout, "Generated documentation for %d package(s) (%d symbols) in %s\n", pkgs, len(ld.Index.SortedEntries()), htmlOut)
		return 0
	}
	res, err := docgen.Generate(opts)
	if res != nil {
		for _, bl := range res.BrokenLinks {
			fmt.Fprintln(os.Stderr, bl.String())
		}
		for _, m := range res.MissingPanics {
			fmt.Fprintln(os.Stderr, m.String())
		}
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	if opts.OutputDir != "" {
		fmt.Fprintf(os.Stdout, "Generated %s documentation for %d module(s) (%d symbols) in %s\n",
			opts.Format, res.ModulesCount, res.SymbolsCount, opts.OutputDir)
	} else {
		fmt.Fprintf(os.Stdout, "Verified doc links across %d module(s) (%d symbols): all links valid\n",
			res.ModulesCount, res.SymbolsCount)
		if opts.CheckPanics {
			fmt.Fprintln(os.Stdout, "Every public function that can panic documents it in a `# Panics` section")
		}
	}
	return 0
}

func parseDocFlags(args []string) (docgen.Options, error) {
	opts := docgen.Options{
		OutputDir: "docs",
		Format:    "html",
	}

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-o" || arg == "--out" || arg == "--output":
			if i+1 >= len(args) {
				return opts, fmt.Errorf("-o expects an output directory path")
			}
			i++
			opts.OutputDir = args[i]
		case strings.HasPrefix(arg, "-o="):
			opts.OutputDir = strings.TrimPrefix(arg, "-o=")
		case strings.HasPrefix(arg, "--out="):
			opts.OutputDir = strings.TrimPrefix(arg, "--out=")
		case strings.HasPrefix(arg, "--output="):
			opts.OutputDir = strings.TrimPrefix(arg, "--output=")
		case arg == "--format":
			if i+1 >= len(args) {
				return opts, fmt.Errorf("--format expects \"html\" or \"md\"")
			}
			i++
			opts.Format = args[i]
		case strings.HasPrefix(arg, "--format="):
			opts.Format = strings.TrimPrefix(arg, "--format=")
		case arg == "--check-links":
			opts.CheckLinks = true
		case arg == "--check-panics":
			opts.CheckPanics = true
		case arg == "--project-root":
			if i+1 >= len(args) {
				return opts, fmt.Errorf("--project-root expects a directory path")
			}
			i++
			opts.ProjectRoot = args[i]
		case strings.HasPrefix(arg, "--project-root="):
			opts.ProjectRoot = strings.TrimPrefix(arg, "--project-root=")
		default:
			if strings.HasPrefix(arg, "-") {
				return opts, fmt.Errorf("unknown doc flag %q", arg)
			}
			opts.Paths = append(opts.Paths, arg)
		}
	}

	if (opts.CheckLinks || opts.CheckPanics) && !hasOutFlag(args) {
		// Allow the checks to run cleanly without polluting the workspace unless `-o` was passed.
		opts.OutputDir = ""
	}
	return opts, nil
}

func hasOutFlag(args []string) bool {
	for _, a := range args {
		if a == "-o" || a == "--out" || a == "--output" ||
			strings.HasPrefix(a, "-o=") || strings.HasPrefix(a, "--out=") || strings.HasPrefix(a, "--output=") {
			return true
		}
	}
	return false
}
