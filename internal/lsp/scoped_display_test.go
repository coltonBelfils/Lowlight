package lsp_test

import (
	"slices"
	"strings"
	"testing"

	"lowlight/internal/lsp"
)

const scopedSrc = `import "std/thread"
import "std/sync"

define User struct [name: string, age: int]
bind User.eq_age = fn(self, other: User) bool: self.age == other.age

define Dir struct [owner: User, spare?: ?User]
bind Dir.get_owner = fn(self) scoped User: self.owner
bind Dir.pick = fn(self, a: User) scoped(self, a) User: if(a.age > 1): a else: self.owner
bind Dir.other = fn(self, a?: ?User, n: int) scoped(a?) ?User: a?
bind Dir.grow = fn(&self, by: int): { self.owner.age += by }

define Lends interface [
	get_owner: fn(self) scoped User,
	pick: fn(self, a: User) scoped(self, a) User,
	keep: fn(self, task: scoped own cl()),
]

define View scoped struct [first: int]
define Pick scoped enum [one: View, two]

define Held[T] scoped struct [at: ?Ref[T]]
define Maker[T] interface [make: fn(&self, from: T) scoped(from) Ref[T]]

define Node struct [value: int, parent?: ?Ref[Node]]
define Tree struct [
	arena: Arena,
	root?: scoped(arena) ?Ref[Node],
]

bind older = fn(a: User, b: User) scoped(a, b) User: if(a.age > b.age): a else: b
bind hire = fn(crew: thread.Scope, task: scoped(crew) own cl(sync.CancelToken) + Sendable): crew.spawn(own task)
bind each = fn(f: scoped cl(int)): f(1)

bind lends = fn(l: Lends, a: User) int: l.pick(a).age

bind main = fn(): {
	let ada = User[name: "Ada", age: 36]
	let dir = Dir[owner: User[name: "Cy", age: 8], spare?: none]
	let scoped who = older(ada, dir.get_owner())
	println(who.name)
	println(dir.pick(ada).name)
	let choose: fn(a: User, b: User) scoped(a, b) User = older
	println(choose(ada, ada).name)
	let v = View[first: 1]
	let p = Pick.one(v)
	match(p):
		when one(w): println(w.first)
		default two: println("none")
	each(cl(i: int): println(i))
}

define Sack[T] struct [items: [T]]
bind Sack[T].put = fn(&self, item: own T): self.items.push(own item)

bind through = fn(): {
	let dir = Dir[owner: User[name: "Cy", age: 8], spare?: none]
	let r = &dir
	r.grow(2)
	println(r.eq(r))
	let o?: ?Ref[Dir] = r
	o?.grow(3)
	let sack = Sack[int][items: []]
	let s = &sack
	s.put(1)
	let nums = [1, 2]
	let ns = &nums
	ns.push(3)
}
`

func scopedHarness(t *testing.T) *resultHarness { return newResultHarness(t, scopedSrc) }

// The words before a type are part of what a function promises, so every place that shows a signature shows
// them: whom a result is borrowed from, and what keeps a closure.
func TestHoverShowsScoped(t *testing.T) {
	rh := scopedHarness(t)
	for _, tc := range []struct {
		at    string // hovers the second byte of the first occurrence
		want  []string
		never string
	}{
		{"get_owner = fn", []string{"fn(self) scoped User"}, ""},
		{"pick = fn", []string{"fn(self, a: User) scoped(self, a) User"}, ""},
		{"other = fn", []string{"fn(self, a?: ?User, n: int) scoped(a?) ?User"}, ""},
		{"older = fn", []string{"fn(a: User, b: User) scoped(a, b) User"}, ""},
		{"hire = fn", []string{"fn(crew: Scope, task: scoped(crew) own cl(CancelToken) + Sendable)"}, ""},
		{"each = fn", []string{"fn(f: scoped cl(int))"}, ""},
		{"pick(a).age", []string{"pick: fn(self, a: User) scoped(self, a) User"}, ""},
		{"Lends interface", []string{"get_owner: fn(self) scoped User,", "pick: fn(self, a: User) scoped(self, a) User,", "keep: fn(self, task: scoped own cl()),"}, ""},
		{"who = older", []string{"let scoped who: User", "borrowed"}, "owned"},
		{"who.name", []string{"let scoped who: User", "borrowed"}, "owned"},
		{"View scoped", []string{"define View scoped struct [", "may refer to something"}, "Resource"},
		{"Pick scoped", []string{"define Pick scoped enum [", "may refer to something"}, "Resource"},
		{"Held[T] scoped", []string{"define Held[T] scoped struct [", "may refer to something"}, "Resource"},
		{"Maker[T] interface", []string{"make: fn(&self, from: T) scoped(from) Ref[T],"}, ""},
		{"Dir struct", []string{"define Dir struct [", "Resource struct"}, "may refer"},
		{"Tree struct", []string{"define Tree struct [", "root?: scoped(arena) ?Ref[Node],"}, ""},
		{"root?: scoped", []string{"Tree.root?: scoped(arena) ?Ref[Node]"}, ""},
	} {
		got := rh.hover(rh.at(tc.at, 0, 1))
		for _, want := range tc.want {
			if !strings.Contains(got, want) {
				t.Errorf("hover %q: no %q in\n%s", tc.at, want, got)
			}
		}
		if tc.never != "" && strings.Contains(strings.ToLower(got), strings.ToLower(tc.never)) {
			t.Errorf("hover %q: says %q in\n%s", tc.at, tc.never, got)
		}
	}
}

func TestSignatureHelpThroughPointersAndLoans(t *testing.T) {
	rh := scopedHarness(t)
	for _, tc := range []struct {
		call, label string
		params      []string
	}{
		{"r.grow(", "Dir.grow(by: int)", []string{"by: int"}},
		{"o?.grow(", "Dir.grow(by: int)", []string{"by: int"}},
		{"r.eq(", "Ref[Dir].eq(other: Ref[Dir]) bool", []string{"other: Ref[Dir]"}},
		{"s.put(", "Sack[int].put(item: own int)", []string{"item: own int"}},
		{"ns.push(", "[int].push(item: own int)", []string{"item: own int"}},
		{"dir.pick(", "Dir.pick(a: User) scoped(self, a) User", []string{"a: User"}},
		{"dir.get_owner(", "Dir.get_owner() scoped User", nil},
		{"= older(", "older(a: User, b: User) scoped(a, b) User", []string{"a: User", "b: User"}},
		{"choose(", "choose(a: User, b: User) scoped(a, b) User", []string{"a: User", "b: User"}},
		{"\teach(", "each(f: scoped cl(int))", []string{"f: scoped cl(int)"}},
	} {
		var help lsp.SignatureHelp
		rh.h.request("textDocument/signatureHelp", lsp.TextDocumentPositionParams{
			TextDocument: lsp.TextDocumentIdentifier{URI: rh.uri}, Position: rh.at(tc.call, 0, len(tc.call)),
		}, &help)
		if len(help.Signatures) == 0 {
			t.Errorf("%s: no signature", tc.call)
			continue
		}
		sig := help.Signatures[0]
		var params []string
		for _, p := range sig.Parameters {
			params = append(params, p.Label)
		}
		if sig.Label != tc.label || strings.Join(params, "|") != strings.Join(tc.params, "|") {
			t.Errorf("%s: %q %q, want %q %q", tc.call, sig.Label, params, tc.label, tc.params)
		}
	}
}

// The call that is being typed isn't finished yet, so the program that was checked before doesn't have it.
func TestSignatureHelpThroughPointerWhileTyping(t *testing.T) {
	src := `define Dir struct [size: int]
bind Dir.grow = fn(&self, by: int): { self.size += by }

bind use = fn(r: Ref[Dir]): {
	r.grow(
}
`
	rh := newResultHarness(t, src)
	var help lsp.SignatureHelp
	rh.h.request("textDocument/signatureHelp", lsp.TextDocumentPositionParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: rh.uri}, Position: rh.at("r.grow(", 0, len("r.grow(")),
	}, &help)
	if len(help.Signatures) == 0 || help.Signatures[0].Label != "Dir.grow(by: int)" {
		t.Errorf("got %+v", help.Signatures)
	}
}

func TestCompletionShowsScoped(t *testing.T) {
	src := `define User struct [name: string]
define Dir struct [owner: User]
bind Dir.get_owner = fn(self) scoped User: self.owner
bind Dir.task = fn(self) (cl() + Sendable): cl(): {}

define Shelf[T] struct [items: [T]]
bind Shelf[T].first = fn(self) scoped T: self.items[0]
bind Shelf[T].last = fn(self) scoped T: self.items[0]
bind Shelf[T].pick = fn(self, a: T) scoped(self, a) T: a
bind Shelf[T].task = fn(self) (cl(T) + Sendable): cl(x: T): {}
bind Shelf[T].spare = fn(self, f?: ?(cl(T) + Sendable), g: fn(a: T, b: T) scoped(a) T): {}

bind use = fn(d: Dir, od?: ?Dir, s: Shelf[User], os?: ?Shelf[User]): {
	d.get_owner()
	od?.get_owner()
	s.first()
	os?.first()
}
`
	rh := newResultHarness(t, src)
	for _, tc := range []struct {
		at   string
		want map[string]string
	}{
		{"\td.", map[string]string{"get_owner": "fn(self) scoped User", "task": "fn(self) (cl() + Sendable)"}},
		{"od?.", map[string]string{"get_owner": "fn(self) scoped ?User", "task": "fn(self) ?(cl() + Sendable)"}},
		{"\ts.", map[string]string{
			"first": "fn(self) scoped User",
			"pick":  "fn(self, a: User) scoped(self, a) User",
			"task":  "fn(self) (cl(User) + Sendable)",
			"spare": "fn(self, f?: ?(cl(User) + Sendable), g: fn(a: User, b: User) scoped(a) User)",
		}},
		{"os?.", map[string]string{"first": "fn(self) scoped ?User", "last": "fn(self) scoped ?User", "task": "fn(self) ?(cl(User) + Sendable)"}},
	} {
		var list lsp.CompletionList
		rh.h.request("textDocument/completion", lsp.CompletionParams{
			TextDocument: lsp.TextDocumentIdentifier{URI: rh.uri}, Position: rh.at(tc.at, 0, len(tc.at)),
		}, &list)
		got := map[string]string{}
		for _, it := range list.Items {
			got[it.Label] = it.Detail
		}
		for name, want := range tc.want {
			if !strings.Contains(got[name], want) {
				t.Errorf("%s%s: %q, want %q", tc.at, name, got[name], want)
			}
		}
	}
}

// "Implement Lends for Dir" writes methods with the signatures that Lends asks for.
func TestImplementInterfaceKeepsScoped(t *testing.T) {
	src := `define User struct [name: string]
define Lends interface [
	get_owner: fn(self) scoped User,
	pick: fn(self, a: User, b?: ?User) scoped(self, a) User,
	keep: fn(self, task: scoped own cl()),
	made: fn(self, near: Ref[User]) (cl(Self) + Sendable),
]
define Dir struct [owner: User]
`
	rh := newResultHarness(t, src)
	pos := rh.at("Dir struct", 0, 0)
	var actions []lsp.CodeAction
	rh.h.request("textDocument/codeAction", lsp.CodeActionParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: rh.uri}, Range: lsp.Range{Start: pos, End: pos},
	}, &actions)
	var text string
	for _, act := range actions {
		if act.Title == "Implement Lends for Dir" {
			text = applyTextEdits(src, act.Edit.Changes[rh.uri])
		}
	}
	for _, want := range []string{
		"bind Dir.get_owner = fn(self) scoped User:",
		"bind Dir.pick = fn(self, a: User, b?: ?User) scoped(self, a) User:",
		"bind Dir.keep = fn(self, task: scoped own cl()):",
		"bind Dir.made = fn(self, near: Ref[User]) (cl(Dir) + Sendable):",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in\n%s", want, text)
		}
	}
	after := newResultHarness(t, text)
	for _, d := range after.h.waitDiagnostics(after.uri) {
		if d.Severity == 1 {
			t.Errorf("the methods don't check: %+v\n%s", d, text)
		}
	}
}

// The fields of the prelude's collections are private to std, so only the methods are offered.
func TestCompletionLeavesOutCollectionFields(t *testing.T) {
	src := `define Doc struct [data: string, len: int]
bind use = fn(xs: [int], m: #[string: int], s: #[int], a: [2: int], d: Doc): {
	xs.len()
	m.len()
	s.len()
	a.len()
	d.len
}
`
	rh := newResultHarness(t, src)
	for _, at := range []string{"\txs.", "\tm.", "\ts.", "\ta.", "\td."} {
		var list lsp.CompletionList
		rh.h.request("textDocument/completion", lsp.CompletionParams{
			TextDocument: lsp.TextDocumentIdentifier{URI: rh.uri}, Position: rh.at(at, 0, len(at)),
		}, &list)
		var fields []string
		methods := map[string]bool{}
		for _, it := range list.Items {
			if it.Kind == lsp.KindField {
				fields = append(fields, it.Label)
			} else {
				methods[it.Label] = true
			}
		}
		slices.Sort(fields)
		if at == "\td." {
			if !slices.Equal(fields, []string{"data", "len"}) {
				t.Errorf("%q offers the fields %v", at, fields)
			}
		} else if len(fields) > 0 || !methods["len"] {
			t.Errorf("%q offers the fields %v, and the method len: %v", at, fields, methods["len"])
		}
	}
}
