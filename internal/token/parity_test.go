package token_test

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lowlight/internal/token"
)

var updateGolden = flag.Bool("update", false, "rewrite compiler/testdata/token_golden.txt from the Go output")

// parityWords are looked up with LookupKeyword after every keyword. compiler/token.ll's
// test_token_matches_go_golden uses the same list: keep the two in step.
var parityWords = []string{"", "Let", "SELF", "self_", "lets", "fn2", "_", "x", "None", "True", "Import", "IF"}

// renderTokenTable renders what compiler/token.ll's _render_token_table renders: every Kind's
// tag, name, and automatic-semicolon flags, then keyword lookups.
func renderTokenTable() string {
	var sb strings.Builder
	sb.WriteString("=== kinds\n")
	var keywords []string
	for k := token.EOF; k <= token.KwImport; k++ {
		fmt.Fprintf(&sb, "%d\t%s\t%t\t%t\n", int(k), k.String(), k.TriggersAutoSemi(), k.SuppressesAutoSemiOnNextLine())
		if k >= token.KwLet {
			keywords = append(keywords, k.String())
		}
	}
	sb.WriteString("=== keywords\n")
	for _, w := range append(keywords, parityWords...) {
		fmt.Fprintf(&sb, "%q\t%d\n", w, int(token.LookupKeyword(w)))
	}
	return sb.String()
}

// TestTokenTableMatchesLowlightPortGolden keeps compiler/token.ll in step with this package. Run
// with -update after changing the token set, then update compiler/token.ll to match.
func TestTokenTableMatchesLowlightPortGolden(t *testing.T) {
	path := filepath.Join("..", "..", "compiler", "testdata", "token_golden.txt")
	got := renderTokenTable()
	if *updateGolden {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden (run with -update to create it): %v", err)
	}
	if got != string(want) {
		t.Fatalf("token table differs from %s; run `go test ./internal/token -update` and update compiler/token.ll\ngot:\n%s", path, got)
	}
}
