package tests

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// highlightCases say how the editor plugins highlight the words about references. `at` is the word to look
// at, the first one in the line that is written like that.
var highlightCases = []struct{ line, at, want string }{
	{"let scoped boss = dir.owner()", "scoped", "keyword"},
	{"bind Dir.owner = fn(self) scoped User: self.owner", "scoped", "keyword"},
	{"bind longer = fn(a: string, b: string) scoped(a, b) string: a", "scoped", "keyword"},
	{"bind each = fn(f: scoped cl(int)): f(1)", "scoped", "keyword"},
	{"define View scoped struct [at: int]", "scoped", "keyword"},
	{"	head?: scoped(arena) ?Ref[Node],", "scoped", "keyword"},
	{"bind pick = fn(a: Ref[int], b?: ?Ref[int]) scoped(a, b?) Ref[int]: a", "scoped", "keyword"},
	{"bind Dir.find = fn(self, id: int) scoped(self) ?User: none", "scoped", "keyword"},
	{"bind Dir.shape = fn(self) scoped (Shape + Sendable): self.shape", "scoped", "keyword"},
	{"let n = scoped + 1", "scoped", "other"},
	{"let n = scoped(a, b?)", "scoped", "other"},
	{"lock(&n in count): n += 1", "lock", "keyword"},
	{"let n = lock(n in m) when(n > 0) timeout(soon): n", "timeout", "keyword"},
	{"l.lock()", "lock", "other"},
	{"set.timeout(5)", "timeout", "other"},
	{"for(x in xs): next <-", "next", "keyword"},
	{"for(x in xs): next outer <-", "next", "keyword"},
	{"let x? = it.next()", "next", "other"},
	{"let n = Node[value: 1, next: none]", "next", "other"},
	{"define packed Header struct [n: u32]", "packed", "keyword"},
	{"let packed = 1", "packed", "other"},
	{"let test = 1", "test", "other"},
	{"let r: Ref[Node] = &node", "Ref", "type"},
	{"let part: SliceRef[int] = &xs[1..3]", "SliceRef", "type"},
	{"let p: raw.Ptr[u8] = q", "Ptr", "type"},
	{"@unsafe_guarantee(Pointer)", "unsafe_guarantee", "other"},
	{"let f = fn[P: Pointer](p: P): {}", "Pointer", "type"},
	{"bind Shelf.kept = fn(p: PlaceIndexable[int, Item]): {}", "PlaceIndexable", "type"},
	{"bind f = fn(pin: int) int: pin", "pin", "other"},
	{"let view = xs[1..3]", "view", "other"},
	{"let ref = 1", "ref", "other"},
	{"let ptr = 1", "ptr", "other"},
}

func checkHighlights(t *testing.T, got []string, kind func(string) string) {
	t.Helper()
	if len(got) != len(highlightCases) {
		t.Fatalf("got %d answers for %d lines: %q", len(got), len(highlightCases), got)
	}
	for i, c := range highlightCases {
		if k := kind(got[i]); k != c.want {
			t.Errorf("%q in %q is highlighted as %s (%s), want %s", c.at, c.line, k, got[i], c.want)
		}
	}
}

func highlightInput(t *testing.T, dir string) (lines, words string) {
	t.Helper()
	var ls, ws []string
	for _, c := range highlightCases {
		ls, ws = append(ls, c.line), append(ws, c.at)
	}
	b, err := json.Marshal([][]string{ls, ws})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "cases.json")
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return path, strings.Join(ls, "\n") + "\n"
}

func TestNvimHighlightsReferences(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cases, src := highlightInput(t, dir)
	if err := os.WriteFile(filepath.Join(dir, "app.ll"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	got := runNvim(t, dir, `
vim.cmd('edit app.ll')
vim.cmd('syntax on | syntax clear | unlet! b:current_syntax') -- of a Lowlight plugin installed here
vim.cmd('source ' .. `+luaString(filepath.Join(projectRoot(t), "editors", "nvim", "syntax", "lowlight.vim"))+`)
local cases = vim.json.decode(table.concat(vim.fn.readfile(`+luaString(cases)+`), '\n'))
local names = {}
for i, word in ipairs(cases[2]) do
  local col = vim.fn.match(cases[1][i], '\\<' .. word .. '\\>') + 1
  names[i] = vim.fn.synIDattr(vim.fn.synID(i, col, 1), 'name') .. '.'
end
local f = io.open(out, 'w')
f:write(table.concat(names, '\n'))
f:close()
vim.cmd('qa!')
`)
	checkHighlights(t, strings.Split(got, "\n"), func(name string) string {
		switch name {
		case "lowlightKeyword.":
			return "keyword"
		case "lowlightType.", "lowlightInterface.":
			return "type"
		}
		return "other"
	})
}

func TestVSCodeHighlightsReferences(t *testing.T) {
	t.Parallel()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not found")
	}
	dir := t.TempDir()
	cases, _ := highlightInput(t, dir)
	// Reads a line as VS Code does: the leftmost match wins, and among those the first rule. The lines have
	// no strings or block comments, so rules with a begin and an end don't matter.
	script := filepath.Join(dir, "scopes.js")
	if err := os.WriteFile(script, []byte(`
const fs = require('fs')
const grammar = JSON.parse(fs.readFileSync(process.argv[2]))
const [lines, words] = JSON.parse(fs.readFileSync(process.argv[3]))
const flat = ps => ps.flatMap(p => p.include ? (p.include[0] === '#' ? flat(grammar.repository[p.include.slice(1)].patterns) : []) : [p])
const rules = flat(grammar.patterns).filter(r => r.match).map(r => ({ ...r, re: new RegExp(r.match, 'dg') }))
const scopeAt = (line, col) => {
  for (let pos = 0; pos < line.length;) {
    let best = null, rule = null
    for (const r of rules) {
      r.re.lastIndex = pos
      const m = r.re.exec(line)
      if (m && m[0] && (!best || m.index < best.index)) { best = m; rule = r }
    }
    if (!best) return ''
    const end = best.index + best[0].length
    if (col < best.index) return ''
    if (col < end) {
      for (const [n, c] of Object.entries(rule.captures || {})) {
        const at = best.indices[n]
        if (at && at[0] <= col && col < at[1]) return c.name
      }
      return rule.name || ''
    }
    pos = end
  }
  return ''
}
console.log(lines.map((l, i) => scopeAt(l, l.search(new RegExp('\\b' + words[i] + '\\b')))).join('\n'))
`), 0o644); err != nil {
		t.Fatal(err)
	}
	grammar := filepath.Join(projectRoot(t), "editors", "vscode", "lowlight", "syntaxes", "lowlight.tmLanguage.json")
	b, err := exec.Command(node, script, grammar, cases).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, b)
	}
	checkHighlights(t, strings.Split(strings.TrimSuffix(string(b), "\n"), "\n"), func(scope string) string {
		switch {
		case strings.HasPrefix(scope, "storage.modifier"), strings.HasPrefix(scope, "keyword.control"), strings.HasPrefix(scope, "keyword.declaration"):
			return "keyword"
		case strings.HasPrefix(scope, "storage.type.primitive"), strings.HasPrefix(scope, "entity.name.type"):
			return "type"
		}
		return "other"
	})
}
