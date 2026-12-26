package tests

import (
	"strings"
	"testing"
)

// The destructor of a top-level value can use every other top-level value, wherever that is declared: it is
// destroyed later. LOG is declared last in each of these, and used by the destructor of Conn.
func TestTopLevelValuesOutliveTheirUsers(t *testing.T) {
	t.Parallel()
	const decls = `import "std/process"
import "std/sync"
define Named interface [name: fn(self) string]
define Conn struct [id: int, tag: string]
bind conn = fn(id: int) Conn: Conn[id: id, tag: "conn".copy()]
bind Conn.name = fn(self) string: "${self.tag} ${self.id}"
bind Conn.drop = fn(&self): note("closed ${self.name()}")
bind note = fn(s: string): lock(&l in LOG): { l.push(s.copy()); println("${l.len()}: ${s}") }
`
	for _, c := range []struct{ name, src, want string }{
		{"value", `bind A = conn(1)
bind main = fn(): println(A.id)`, "1\n2: closed conn 1"},
		{"interface", `bind A = sync.Mutex[[Named + Sendable]].new([])
bind main = fn(): { lock(&a in A): { a.push(conn(1)); a.push(conn(2)) }; println("end") }`, "end\n2: closed conn 2\n3: closed conn 1"},
		{"closure", `bind A = sync.Mutex[[cl() int + Sendable]].new([])
bind main = fn(): { let c = conn(1); lock(&a in A): a.push(cl() int: c.id); lock(a in A): println(a[0]()) }`, "1\n2: closed conn 1"},
		{"arena", `bind A = sync.Mutex[Arena].new(Arena.new())
bind main = fn(): { lock(a in A): { let _ = a.alloc(conn(1)) }; println("end") }`, "end\n2: closed conn 1"},
		{"lazy", `bind A = sync.Lazy[Conn].new(cl(): conn(1))
bind main = fn(): println(A.get().id)`, "1\n2: closed conn 1"},
		{"closure that a destructor calls", `define Guard struct [f: cl() + Sendable + Shareable]
bind Guard.drop = fn(&self): self.f()
bind guard = fn(k: int) Guard: Guard[f: cl(): note("guard ${k}")]
bind A = guard(3)
bind main = fn(): { A.f(); println("end") }`, "2: guard 3\nend\n3: guard 3"},
		{"kept", `bind A = process.keep(conn(1))
bind main = fn(): { let _ = process.keep(conn(2)); println(A.get().id) }`, "1\n2: closed conn 2\n3: closed conn 1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			runAtomicProgram(t, "outlives", decls+c.src+"\nbind LOG = sync.Mutex[[string]].new([\"start\".copy()])\n", c.want)
		})
	}
}

// What an initializer uses through functions is initialized first.
func TestTopLevelInitThroughFunctions(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "init_order", `bind get = fn() int: { let k = 1; let f = cl() int: B.len() + k; f() }
bind other = fn() string: C.join("")
bind A = get()
bind B = [other(), "y".copy()]
bind C = ["x".copy(), "z".copy()]
bind main = fn(): println("${A} ${B.len()} ${B[0]}")
`, "3 2 xz")
}

// A kept value whose destructor uses one that was kept after it, and is so destroyed already.
func TestKeptValueUsedAfterItsEnd(t *testing.T) {
	t.Parallel()
	runSync(t, `import "std/process"
import "std/sync"
define Name struct [s: string]
bind Name.drop = fn(&self): println("drop ${self.s}")
define User struct [at: sync.Mutex[[process.Kept[Name]]]]
bind User.drop = fn(&self): lock(at in self.at): println("saw ${at[0].get().s}")
bind main = fn(): {
	let user = process.keep(User[at: sync.Mutex[[process.Kept[Name]]].new([])])
	let name = process.keep(Name[s: "ada".copy()])
	lock(&at in user.get().at): at.push(name)
	println(name.get().s)
}
`, 1, func(t *testing.T, stdout, stderr string) {
		if stdout != "ada\ndrop ada\n" || !strings.Contains(stderr, "a value from `process.keep` was used after it was destroyed at exit") || !strings.Contains(stderr, "sync.ll:") {
			t.Errorf("stdout:\n%s\nstderr:\n%s", stdout, stderr)
		}
	})
}

// An initializer that calls a method of an interface value behind an optional reference to a reference.
func TestTopLevelInitThroughInterfaceBehindReferences(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "init_order_refs", `define N interface [n: fn(self) int]
define T struct [k: int]
bind T.n = fn(self) int: B.len() + self.k
bind ask = fn() int: { let a = Arena.new(); let r = a.alloc(N(T[k: 1])); let o?: ?Ref[Ref[N]] = a.alloc(r); o?.n() ?? -1 }
bind A = ask()
bind B = ["x".copy(), "y".copy()]
bind main = fn(): println(A)
`, "3")
}
