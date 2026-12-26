package sema_test

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"lowlight/internal/diag"
	"lowlight/internal/sema"
)

const orderDecls = `import "std/process"
import "std/sync"
define Log sync.Mutex[[string]]
bind note = fn(s: string): lock(&l in LOG): l.push(s.copy())
define Conn struct [id: int]
bind Conn.drop = fn(&self): note("closed ${self.id}")
define Named interface [name: fn(self) string]
bind Conn.name = fn(self) string: "conn"
`

// The order in which top-level values are initialized, which is the reverse of that in which they are destroyed.
func TestTopLevelOrder(t *testing.T) {
	const log = "\nbind LOG = sync.Mutex[[string]].new([])\n"
	for _, c := range []struct{ name, src, want string }{
		{"declaration order", "bind A = [1]\nbind B = [2]", "A B"},
		{"initializer", "bind A = B.len()\nbind B = [2]", "B A"},

		// What an initializer calls (LOW-904).
		{"function", "bind get = fn() int: B.len()\nbind A = get()\nbind B = [2]", "B A"},
		{"function that calls another", "bind get = fn() int: inner()\nbind inner = fn() int: B.len()\nbind A = get()\nbind B = [2]", "B A"},
		{"closure", "bind get = fn() int: { let k = 1; let f = cl() int: B.len() + k; f() }\nbind A = get()\nbind B = [2]", "B A"},
		{"function as a value", "bind get = fn() int: B.len()\nbind call = fn(f: fn() int) int: f()\nbind A = call(get)\nbind B = [2]", "B A"},
		{"sorting with a function", "import \"std/sort\"\nbind by = fn(a: int, b: int) int: (a - b) * B.len()\nbind sorted = fn() [int]: { let xs = [2, 1]; xs.sort_by(by); xs }\nbind A = sorted()\nbind B = [2]", "B A"},
		{"interface method", "define N interface [n: fn(self) int]\ndefine T struct [k: int]\nbind T.n = fn(self) int: B.len()\nbind ask = fn(v: N) int: v.n()\nbind A = ask(T[k: 1])\nbind B = [2]", "B A"},
		{"interface method behind two references", "define N interface [n: fn(self) int]\ndefine T struct [k: int]\nbind T.n = fn(self) int: B.len()\nbind ask = fn() int: { let a = Arena.new(); let r = a.alloc(N(T[k: 1])); let o?: ?Ref[Ref[N]] = a.alloc(r); o?.n() ?? 0 }\nbind A = ask()\nbind B = [2]", "B A"},
		{"string conversion", "define T struct [k: int]\nbind T.to_string = fn(self) string: \"${B.len()}\"\nbind show = fn(t: T) string: \"${t}\"\nbind A = show(T[k: 1])\nbind B = [2]", "B A"},
		{"operator", "define T struct [k: int]\nbind T.add = fn(self, o: T) T: T[k: B.len()]\nbind sum = fn() T: T[k: 1] + T[k: 2]\nbind A = sum()\nbind B = [2]", "B A"},
		{"field default", "define T struct [k: int = get()]\nbind get = fn() int: B.len()\nbind make = fn() T: T[]\nbind A = make()\nbind B = [2]", "B A"},
		{"destructor of a temporary", orderDecls + "bind probe = fn() int: { let c = Conn[id: 1]; c.id }\nbind A = probe()" + log, "LOG A"},
		{"closure from another value", "bind get = fn() int: B.len()\nbind TABLE = [get]\nbind A = TABLE[0]()\nbind B = [2]", "TABLE B A"},
		{"closure that another initializer stored", `import "std/sync"
bind HOOKS = sync.Mutex[[cl() int + Sendable]].new([])
bind add = fn() int: { let k = 1; lock(&h in HOOKS): h.push(cl() int: B.len() + k); 0 }
bind run = fn() int: { let n = 0; lock(h in HOOKS): { for(f in h): n += f() }; n }
bind ADDED = add()
bind A = run()
bind B = [2]`, "HOOKS ADDED B A"},
		{"test for an optional", "bind f = fn() int: if(B?): 1 else: 0\nbind mk = fn() ?[int]: [2]\nbind A = f()\nbind B?: ?[int] = mk()", "B? A"},
		{"match without subjects", "bind f = fn() int: match: when B.len() == 1: 1 default: 0\nbind A = f()\nbind B = [2]", "B A"},
		{"target of a pointer", "import \"std/raw\"\n@unsafe_guarantee(Pointer)\ndefine P struct [at: raw.Ptr[int]]\nbind P.target = fn(self) raw.Ptr[int]: { println(B.len()); self.at }\nbind f = fn() int: { let p = P[at: unsafe raw.alloc[int](1)]; p + 1 }\nbind A = f()\nbind B = [2]", "B A"},
		{"target of an optional pointer", "import \"std/raw\"\n@unsafe_guarantee(Pointer)\ndefine P struct [at: raw.Ptr[[int]]]\nbind P.target = fn(self) raw.Ptr[[int]]: { println(B.len()); self.at }\nbind f = fn(p?: ?P) int: p?.len() ?? 0\nbind A = f(none)\nbind B = [2]", "B A"},
		{"destructor in a field default", orderDecls + "define T struct [k: int = { let c = Conn[id: 1]; c.id }]\nbind A = T[]" + log, "LOG A"},
		{"destructor of an ignored failure", orderDecls + "define Res result [value: int, err: Conn]\nbind f = fn() Res: Res.err(Conn[id: 1])\nbind A = f() ?? 0" + log, "LOG A"},
		{"destructor of a failure that ends a function", orderDecls + "define Res result [value: int, err: Conn]\nbind f = fn() Res: Res.err(Conn[id: 1])\nbind g = fn() int: { let n = f() ?? func <- 0; n }\nbind A = g()" + log, "LOG A"},
		{"destructor of a failure in an assignment", orderDecls + "define Res result [value: int, err: Conn]\nbind f = fn() Res: Res.err(Conn[id: 1])\nbind g = fn() int: { let n = 1; n = f() ?? func <- 0; n }\nbind A = g()" + log, "LOG A"},

		// What a destructor uses (LOW-854).
		{"destructor", orderDecls + "bind A = Conn[id: 1]" + log, "LOG A"},
		{"destructor of an owning pointer", "import \"std/raw\"\n" + orderDecls + "@unsafe_guarantee(Pointer, Sendable, Shareable)\ndefine P[T] struct [at: raw.Ptr[T]]\nbind P[T].target = fn(self) raw.Ptr[T]: self.at\nbind P[T].drop = fn(&self): unsafe { let _ = self.at.read() }\nbind mk[T] = fn(v: own T) P[T]: unsafe { let p = raw.alloc[T](1); p.write(own v); P[T][at: p] }\nbind A = mk(Conn[id: 1])" + log, "LOG A"},
		{"destructor of a part", orderDecls + "define Pool struct [free: #[string: [?Conn]], n: int]\nbind A = Pool[free: #[], n: 1]" + log, "LOG A"},
		{"destructor behind an interface", orderDecls + "bind A = sync.Mutex[[Named + Sendable]].new([])" + log + "bind fill = fn(): lock(&a in A): a.push(Conn[id: 1])", "LOG A"},
		{"destructor of a capture", orderDecls + "bind A = sync.Mutex[[cl() + Sendable]].new([])" + log + "bind fill = fn(): { let c = Conn[id: 1]; lock(&a in A): a.push(cl(): println(c.id)) }", "LOG A"},
		{"destructor that calls a closure", orderDecls + "define Guard struct [f: cl() + Sendable + Shareable]\nbind Guard.drop = fn(&self): self.f()\nbind make = fn(k: int) Guard: Guard[f: cl(): note(\"${k}\")]\nbind A = make(1)" + log, "LOG A"},
		{"destructor in an arena", orderDecls + "bind A = sync.Mutex[Arena].new(Arena.new())" + log + "bind fill = fn(): lock(a in A): { let _ = a.alloc(Conn[id: 1]) }", "LOG A"},
		{"destructor of a lazy value", orderDecls + "bind A = sync.Lazy[Conn].new(cl(): Conn[id: 1])" + log, "LOG A"},
		{"counter", "import \"std/sync\"\ndefine Tag struct [n: int]\nbind Tag.drop = fn(&self): { let _ = COUNT.add(1) }\nbind A = Tag[n: 3]\nbind COUNT = sync.Atomic[int].new(0)", "COUNT A"},
		{"handle", orderDecls + "bind LOG = sync.Mutex[[string]].new([])\ndefine H struct [k: process.Kept[[int]]]\nbind H.drop = fn(&self): println(KEPT.get().len())\nbind A = H[k: process.keep([1])]\nbind KEPT = process.keep([1])", "LOG KEPT A"},

		// No cycles.
		{"table with a function that uses it", "bind help = fn() int: TABLE.len()\nbind TABLE = [help]\nbind A = TABLE.len()", "TABLE A"},
		{"function returns a closure that uses the value", "bind make = fn(k: int) (cl() int + Sendable + Shareable): cl() int: A() + k\nbind A = make(1)", "A"},
		{"function in a compile-time table", "bind get = fn() int: B.len()\nconst TABLE = [get]\nbind run = fn() int: TABLE[0]()\nbind A = run()\nbind B = [2]", "TABLE B A"},
		{"unrelated function of the same type", "bind once = fn(f: fn()) int: { f(); 1 }\nbind setup = fn(): println(\"set up\")\nbind test = fn(): println(A)\nbind TESTS = [test]\nbind A = once(setup)", "A TESTS"},
		{"number", "import \"std/sync\"\nbind Tag.drop = fn(&self): println(SIZE)\ndefine Tag struct [n: int]\nbind A = Tag[n: 3]\nbind SIZE = A.n + 1", "A SIZE"},
		{"kept while a kept value is destroyed", "import \"std/process\"\ndefine D struct [n: int]\nbind D.drop = fn(&self): if(self.n > 0): { let _ = process.keep(D[n: self.n - 1]) }\nbind A = process.keep(D[n: 1])", "A"},
	} {
		t.Run(c.name, func(t *testing.T) {
			rep := diag.NewReporter()
			root, err := filepath.Abs(filepath.Join("..", ".."))
			if err != nil {
				t.Fatal(err)
			}
			prog := sema.Check("test.ll", c.src+"\nbind main = fn(): {}\n", root, rep)
			if rep.HasErrors() {
				t.Fatalf("unexpected errors:\n%s", rep.Format())
			}
			var got []string
			for _, tv := range prog.TopVars {
				if prog.IsEntryPackageMod(tv.Mod) {
					got = append(got, tv.Sym.Name)
				}
			}
			if want := strings.Fields(c.want); !slices.Equal(got, want) {
				t.Errorf("order %v, want %v", got, want)
			}
		})
	}
}

// Top-level values that would have to be initialized or destroyed before each other.
func TestTopLevelCycles(t *testing.T) {
	for _, c := range []struct {
		name, src string
		want      []string
	}{
		{"functions", "bind get = fn() int: B\nbind A = get()\nbind B = A + 1", []string{
			`declaration "A" (A -> B -> A)`, "`B` is used here when `A` is initialized through `get`", "`A` is used here when `B` is initialized", "sync.Lazy"}},
		{"itself", "bind get = fn() int: A + 1\nbind A = get()", []string{`declaration "A" (A -> A)`, "`A` is used here when `A` is initialized through `get`"}},
		{"destructor and initializer", orderDecls + "define Sink struct [c: Conn, l: Log]\nbind first = fn() string: \"${C.id}\"\nbind C = Conn[id: 1]\nbind LOG = sync.Mutex[[string]].new([first()])", []string{
			`declaration "C" (C -> LOG -> C)`, "`C` is used here when `LOG` is initialized through `first`", "`LOG` is used here when `C` is destroyed through `Conn.drop -> note`", "destroyed in the reverse of the order"}},
		{"two destructors", "define P struct [n: [int]]\ndefine Q struct [n: [int]]\nbind P.drop = fn(&self): println(B.n.len())\nbind Q.drop = fn(&self): println(A.n.len())\nbind A = P[n: []]\nbind B = Q[n: []]", []string{
			"(A -> B -> A)", "`B` is used here when `A` is destroyed through `P.drop`", "`A` is used here when `B` is destroyed through `Q.drop`"}},
		{"its own destructor", "define P struct [n: [int]]\nbind P.drop = fn(&self): println(A.n.len())\nbind A = P[n: []]", []string{"(A -> A)", "when `A` is destroyed through `P.drop`"}},
		{"behind an interface", orderDecls + "bind LOG = sync.Mutex[[string]].new([])\nbind ALL = sync.Mutex[[Named + Sendable]].new([])\nbind main2 = fn(): { lock(&a in ALL): a.push(Conn[id: 1]); lock(&a in ALL): a.push(Peek[n: 1]) }\ndefine Peek struct [n: int]\nbind Peek.name = fn(self) string: \"peek\"\nbind Peek.drop = fn(&self): lock(a in ALL): println(a.len())", []string{
			"(ALL -> ALL)", "when `ALL` is destroyed through `Cell[_Locked[[Named + Sendable]]].drop -> Peek.drop`"}},
		{"kept", orderDecls + "bind CONFIG = process.keep([1])\nbind LOG = sync.Mutex[[string]].new([\"${CONFIG.get().len()}\"])\nbind SERVER = process.keep(Conn[id: 1])", []string{
			"(LOG -> CONFIG -> process._kept -> LOG)", "`LOG` is used here when `process._kept` is destroyed through", "don't keep a value in an initializer"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := checkSrcWithStd(t, c.src+"\nbind main = fn(): {}\n").Format()
			if n := strings.Count(got, "error:"); n != 1 {
				t.Errorf("%d errors, want 1", n)
			}
			for _, want := range c.want {
				if !strings.Contains(got, want) {
					t.Errorf("missing %q", want)
				}
			}
			if t.Failed() {
				t.Log(got)
			}
		})
	}
}
