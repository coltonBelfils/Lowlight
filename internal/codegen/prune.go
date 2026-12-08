package codegen

import "strings"

// PruneLLVM removes the private functions and constants of an LLVM module that nothing in it
// uses. The emitter writes runtime and drop/copy/eq/... helpers for every type it sees, most of
// which a given program never calls, and clang compiles all of them in unoptimized builds.
//
// It works on the emitted text, whose shape it relies on: a function starts with `define` in
// column 0 and ends with a line holding only `}`, and a global is one line starting with `@`.
// An `@name` inside a string literal or comment counts as a use, which only keeps more.
func PruneLLVM(src string) string {
	type chunk struct {
		text string
		name string // "" for text that is always kept
		root bool
	}
	var chunks []chunk
	for rest := src; rest != ""; {
		end := strings.IndexByte(rest, '\n') + 1
		if end == 0 {
			end = len(rest)
		}
		line := rest[:end]
		switch {
		case strings.HasPrefix(line, "define "):
			if i := strings.Index(rest, "\n}\n"); i >= 0 {
				end = i + len("\n}\n")
			} else {
				end = len(rest)
			}
			at := strings.IndexByte(line, '@')
			if at < 0 {
				chunks = append(chunks, chunk{text: rest[:end]})
				break
			}
			name, _ := llvmSymbolAt(line, at)
			chunks = append(chunks, chunk{text: rest[:end], name: name, root: !isPrivateLinkage(line[len("define "):])})
		case line[0] == '@':
			name, after := llvmSymbolAt(line, 0)
			decl, isDef := strings.CutPrefix(line[after:], " = ")
			if !isDef {
				chunks = append(chunks, chunk{text: line})
				break
			}
			chunks = append(chunks, chunk{text: line, name: name, root: !isPrivateLinkage(decl)})
		default:
			chunks = append(chunks, chunk{text: line})
		}
		rest = rest[end:]
	}

	byName := make(map[string]int)
	for i, c := range chunks {
		if c.name != "" {
			byName[c.name] = i
		}
	}
	keep := make([]bool, len(chunks))
	var work []int
	for i, c := range chunks {
		// A `declare` names a function without using it; a name is never both declared and defined.
		if c.name == "" || c.root {
			keep[i] = true
			work = append(work, i)
		}
	}
	for len(work) > 0 {
		text := chunks[work[len(work)-1]].text
		work = work[:len(work)-1]
		for pos := 0; ; {
			at := strings.IndexByte(text[pos:], '@')
			if at < 0 {
				break
			}
			name, next := llvmSymbolAt(text, pos+at)
			pos = next
			if i, ok := byName[name]; ok && !keep[i] {
				keep[i] = true
				work = append(work, i)
			}
		}
	}

	var sb strings.Builder
	for i, c := range chunks {
		if keep[i] {
			sb.WriteString(c.text)
		}
	}
	return sb.String()
}

func isPrivateLinkage(decl string) bool {
	return strings.HasPrefix(decl, "internal ") || strings.HasPrefix(decl, "private ")
}

// llvmSymbolAt returns the symbol whose `@` is at text[at], quotes included, and the offset after it.
func llvmSymbolAt(text string, at int) (string, int) {
	start := at + 1
	if start < len(text) && text[start] == '"' {
		if n := strings.IndexByte(text[start+1:], '"'); n >= 0 {
			end := start + n + 2
			return text[start:end], end
		}
	}
	end := start
	for end < len(text) {
		c := text[end]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '.' || c == '$' || c == '-') {
			break
		}
		end++
	}
	return text[start:end], end
}
