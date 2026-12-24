package sema_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The message for an unknown lang item lists the ones there are, so it has to name every one that the
// standard library uses, and no others.
func TestUnknownLangItemListsTheKnownOnes(t *testing.T) {
	kinds := map[string]string{
		"struct":            "@lang(\"nope\")\ndefine X struct [n: int]\n",
		"enum":              "@lang(\"nope\")\ndefine X enum [a]\n",
		"interface":         "@lang(\"nope\")\ndefine X interface [f: fn(self)]\n",
		"generic interface": "@lang(\"nope\")\ndefine X[T] interface [f: fn(self) T]\n",
		"function":          "@lang(\"nope\")\nbind x = fn(): {}\n",
	}
	listed := map[string]map[string]bool{}
	quoted := regexp.MustCompile(`"([a-z_]+)"`)
	for kind, src := range kinds {
		msg := checkSrc(src + "bind main = fn(): {}\n").Format()
		_, list, found := strings.Cut(msg, "supported")
		if !found {
			t.Fatalf("%s: no list of lang items in:\n%s", kind, msg)
		}
		list, _, _ = strings.Cut(list, "\n")
		listed[kind] = map[string]bool{}
		for _, m := range quoted.FindAllStringSubmatch(list, -1) {
			listed[kind][m[1]] = true
		}
	}

	decl := regexp.MustCompile(`(?m)^@lang\("([a-z_]+)"\)\n(?:@.*\n)*(define|bind|const) \w+(?:\.\w+)?(\[.*?\])?(?: scoped)?(?: (struct|enum|interface))?`)
	used := map[string]map[string]bool{"struct": {}, "enum": {}, "interface": {}, "generic interface": {}, "function": {}}
	err := filepath.WalkDir("../../std", func(path string, d fs.DirEntry, err error) error {
		if err != nil || filepath.Ext(path) != ".ll" {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range decl.FindAllStringSubmatch(string(src), -1) {
			kind := m[4]
			switch {
			case m[2] != "define":
				kind = "function"
			case kind == "interface" && m[3] != "":
				kind = "generic interface"
			}
			used[kind][m[1]] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for kind := range kinds {
		if len(used[kind]) < 2 {
			t.Errorf("found only %d lang items for a %s in std", len(used[kind]), kind)
		}
		for item := range used[kind] {
			if !listed[kind][item] {
				t.Errorf("the list for a %s lacks %q", kind, item)
			}
		}
		for item := range listed[kind] {
			if !used[kind][item] {
				t.Errorf("the list for a %s has %q, which std doesn't use", kind, item)
			}
		}
	}
}
