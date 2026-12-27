package sema_test

import "testing"

const boundDecls = `
import "std/channel"
import "std/process"
import "std/raw"
import "std/sync"
import "std/thread"
define Handle struct [ _p: raw.Ptr[int], ]
bind Handle.new = fn() Handle: Handle[_p: unsafe raw.null[int]()]
bind Handle.drop = fn(&self): println("handle destroyed")
define Job interface [ run: fn(self), ]
define Work struct [ a: Arena, ]
bind Work.run = fn(self): println(self.a.bytes_used())
bind fill = fn(a: Arena): { let _ = a.alloc(Handle.new()) }
bind filled = fn() Arena: { let a = Arena.new(); fill(a); a }
bind twice = fn(f: scoped cl()): { f(); f() }
bind used = fn(): {
	let _ = channel.unbounded[int]()
	let _ = process.keep(1)
	let _ = sync.Mutex[int].new(1)
	thread.spawn(cl(): twice(cl(): {})).detach()
	let j: Job = Work[a: filled()]
	j.run()
}
`

// An arena is Sendable whatever is in it. If that includes a value that only its own thread may destroy, the
// arena can't go to another one, whichever way it takes.
func TestThreadBoundValues(t *testing.T) {
	const bound = "it can hold a value of type Handle, which only the thread that made it may destroy"
	for _, c := range []struct{ name, decls, body, want string }{
		// Allowed.
		{"stays here", "", `
let a = filled()
let xs = [filled(), own a]
xs[0].reset()
`, ""},
		{"stays here, beside a channel", `
define Worker struct [ a: Arena, tx: channel.Sender[int], ]
`, `
let tx, rx = unpack channel.bounded[int](1)
let w = Worker[a: Arena.new(), tx: own tx]
fill(w.a)
let _ = w.tx.send(1)
let m: Map[string, Arena] = Map.new()
m["x"] = own w.a
println(rx.recv() ?? 0)
`, ""},
		{"ordinary values", `
define Node struct [ name: string, next?: ?Ref[Node], ]
`, `
let a = Arena.new()
{ let x = a.alloc(Node[name: "a".copy(), next?: none]); let _ = a.alloc(Node[name: "b".copy(), next?: x]) }
thread.spawn(cl(): { let _ = a.alloc(1) }).join()
`, ""},
		{"a raw pointer without a destructor", `
define Plain struct [ p: raw.Ptr[int], name: string, ]
`, `
let a = Arena.new()
{ let _ = a.alloc(Plain[p: unsafe raw.null[int](), name: "a".copy()]) }
thread.spawn(cl(): println(a.bytes_used())).join()
`, ""},
		{"a type that says it is Sendable", `
@unsafe_guarantee(Sendable)
define Own struct [ p: raw.Ptr[int], ]
bind Own.drop = fn(&self): println("own")
`, `
let a = Arena.new()
{ let _ = a.alloc(Own[p: unsafe raw.null[int]()]) }
thread.spawn(cl(): println(a.bytes_used())).join()
`, ""},
		{"an arena in an arena", "", `
let a = Arena.new()
{ let _ = a.alloc(Arena.new()) }
thread.spawn(cl(): println(a.bytes_used())).join()
`, ""},
		{"made and destroyed by the other thread", "", `
thread.spawn(cl(): { let a = filled(); println(a.bytes_used()) }).join()
`, ""},
		{"put in by the other thread, which destroys it", "", `
let a = Arena.new()
thread.spawn(cl(): { fill(a); twice(cl(): fill(a)) }).join()
`, ""},

		// Threads.
		{"thread", "", `
let a = Arena.new()
{ let _ = a.alloc(Handle.new()) }
thread.spawn(cl(): println(a.bytes_used())).join()
`, bound},
		{"in functions", `
bind go = fn(a: own Arena): thread.spawn(cl(): println(a.bytes_used())).join()
`, `
go(filled())
`, bound},
		{"a closure from a function", `
bind make = fn(a: own Arena) (cl() + Sendable): cl(): println(a.bytes_used())
`, `
thread.spawn(make(filled())).join()
`, bound},
		{"a closure that also runs here", "", `
let a = Arena.new()
let f: cl() + Sendable = cl(): fill(a)
f()
thread.spawn(own f).join()
`, bound},
		{"a closure that a function also runs here", `
bind both = fn(f: own cl() + Sendable): { f(); thread.spawn(own f).join() }
`, `
let a = Arena.new()
both(cl(): fill(a))
`, bound},
		{"the result of a thread", "", `
let a = thread.spawn(cl() Arena: filled()).join()
println(a.bytes_used())
`, bound},
		{"from one thread to the next", "", `
thread.spawn(cl(): { let a = filled(); thread.spawn(cl(): println(a.bytes_used())).join() }).join()
`, bound},
		{"in a nested closure", "", `
let a = filled()
thread.spawn(cl(): twice(cl(): println(a.bytes_used()))).join()
`, bound},
		{"in an interface value", "", `
let j: Job + Sendable = Work[a: filled()]
thread.spawn(cl(): j.run()).join()
`, bound},
		{"in the default of a field", `
define Box struct [ n: int, a: Arena = filled(), ]
`, `
let b = Box[n: 1]
thread.spawn(cl(): println(b.a.bytes_used())).join()
`, bound},
		{"made by a closure in the default of a field", `
define Box struct [ n: int, f: cl() Arena + Sendable = cl() Arena: filled(), ]
`, `
let b = Box[n: 1]
let a = thread.spawn(own b.f).join()
println(a.bytes_used())
`, bound},
		{"a closure in the default of a field that keeps it there", `
define Box struct [ n: int, f: cl() int + Sendable = cl() int: filled().bytes_used(), ]
`, `
let b = Box[n: 1]
println(thread.spawn(own b.f).join())
`, ""},
		{"from a function with unsafe", `
bind risky = fn() Arena: { let a = Arena.new(); let _ = unsafe raw.null[int](); fill(a); a }
`, `
let a = risky()
thread.spawn(cl(): println(a.bytes_used())).join()
`, bound},
		{"a function with unsafe puts it in", `
bind risky = fn(a: Arena): { let _ = unsafe raw.null[int](); fill(a) }
`, `
let a = Arena.new()
risky(a)
thread.spawn(cl(): println(a.bytes_used())).join()
`, bound},
		{"a closure from a function with unsafe", `
bind risky = fn() (cl() int + Sendable): { let _ = unsafe raw.null[int](); let a = filled(); cl() int: a.bytes_used() }
`, `
println(thread.spawn(risky()).join())
`, bound},
		{"a function with unsafe that keeps it here", `
bind risky = fn() int: { let _ = unsafe raw.null[int](); filled().bytes_used() }
`, `
let n = risky()
thread.spawn(cl(): println(n)).join()
`, ""},
		{"a closure in the arena", "", `
let a = Arena.new()
let h = Handle.new()
{ let _ = a.alloc[cl()](cl(): println(unsafe h._p.is_null())) }
thread.spawn(cl(): println(a.bytes_used())).join()
`, bound},
		{"through a reference", "", `
let outer = Arena.new()
{ let a = outer.alloc(Arena.new()); let _ = a.alloc(Handle.new()) }
thread.spawn(cl(): println(outer.bytes_used())).join()
`, bound},

		// Tasks that borrow.
		{"a task resets it", "", `
let a = filled()
let s = thread.Scope.new()
s.spawn(cl(_t: sync.CancelToken): (&a).reset())
`, bound},
		{"a task puts it in", "", `
let a = Arena.new()
let s = thread.Scope.new()
s.spawn(cl(_t: sync.CancelToken): { (&a).reset(); fill(a) })
`, bound},
		{"a task gets one of a list", "", `
let xs = [filled(), filled()]
let l, _r = unpack xs.split_at_mut(1)
let s = thread.Scope.new()
s.spawn(cl(_t: sync.CancelToken): (&l[0]).reset())
`, bound},
		{"a task locks it", "", `
let m = sync.Mutex[Arena].new(filled())
let s = thread.Scope.new()
s.spawn(cl(_t: sync.CancelToken): lock(&a in m): a.reset())
`, bound},

		// Places that threads share.
		{"channel", "", `
let tx, _rx = unpack channel.bounded[Arena](1)
let _ = tx.send(filled())
`, bound},
		{"channel in a function", `
bind put = fn(tx: channel.Sender[Arena], a: own Arena): { let _ = tx.send(own a) }
`, `
let tx, _rx = unpack channel.bounded[Arena](1)
put(tx, filled())
`, bound},
		{"channel of interface values", "", `
let tx, _rx = unpack channel.bounded[Job + Sendable](1)
let _ = tx.send(Work[a: filled()])
`, bound},
		{"process.keep", "", `
let _ = process.keep(sync.Mutex[Arena].new(filled()))
`, bound},
		{"a top-level variable", `
bind store = sync.Mutex[Arena].new(filled())
`, `println(1)`, "stores a value in a top-level variable, which any thread can use, but " + bound},
		{"put in a top-level variable", `
bind store = sync.Mutex[Arena].new(Arena.new())
`, `
lock(&a in store): fill(a)
`, "stores a value in a top-level variable, which any thread can use, but " + bound},
		{"a lazy top-level variable", `
bind store = sync.Lazy[sync.Mutex[Arena]].new(cl(): sync.Mutex[Arena].new(filled()))
`, `println(1)`, bound},
	} {
		runLinkCase(t, c.name, boundDecls+c.decls, c.body, c.want)
	}
}

// A type of the program's own that hides what is in it needs no references for that.
func TestThreadBoundInErasedBox(t *testing.T) {
	const decls = `
import "std/raw"
import "std/thread"
define Handle struct [ _p: raw.Ptr[int], ]
bind Handle.drop = fn(&self): println("handle destroyed")
`
	const box = `
bind box[T] = fn(v: own T) Box: unsafe {
	let p = raw.alloc_uninit[T](1)
	p.write(own v)
	let d = fn(q: raw.Ptr[u8]): unsafe { { let _ = q.cast[T]().read() }; raw.free(q) }
	made(p.cast[u8](), d)
}
`
	for _, c := range []struct{ name, decls string }{
		{"struct", `
@unsafe_guarantee(Sendable)
define Box struct [ p: raw.Ptr[u8], d: fn(raw.Ptr[u8]), ]
bind Box.drop = fn(&self): { let d = self.d; d(self.p) }
bind made = fn(p: raw.Ptr[u8], d: fn(raw.Ptr[u8])) Box: Box[p: p, d: d]
bind look = fn(b: Box): println(unsafe b.p.is_null())
`},
		{"enum", `
@unsafe_guarantee(Sendable)
define Box enum [ Held: +[raw.Ptr[u8], fn(raw.Ptr[u8])], Empty, ]
bind Box.drop = fn(&self): match(self): when Box.Held(h): h.1(h.0) default: {}
bind made = fn(p: raw.Ptr[u8], d: fn(raw.Ptr[u8])) Box: Box.Held(+[p, d])
bind look = fn(b: Box): match(b): when Box.Held(_): println("held") default: {}
`},
		{"distinct", `
@unsafe_guarantee(Sendable)
define Box +[raw.Ptr[u8], fn(raw.Ptr[u8])]
bind Box.drop = fn(&self): self.1(self.0)
bind made = fn(p: raw.Ptr[u8], d: fn(raw.Ptr[u8])) Box: Box(+[p, d])
bind look = fn(b: Box): println(unsafe b.0.is_null())
`},
	} {
		runLinkCase(t, c.name+", string", decls+c.decls+box, `
let b = box("a".copy())
thread.spawn(cl(): look(b)).join()
`, "")
		runLinkCase(t, c.name+", handle", decls+c.decls+box, `
let b = box(Handle[_p: unsafe raw.null[int]()])
thread.spawn(cl(): look(b)).join()
`, "it can hold a value of type Handle")
	}
}

// The function that destroys the value can get its pointer inside something else.
func TestThreadBoundInErasedBoxWrapped(t *testing.T) {
	const decls = `
import "std/raw"
import "std/sync"
import "std/thread"
define Handle struct [ _p: raw.Ptr[int], ]
bind Handle.drop = fn(&self): println("handle destroyed")
define At struct [ p: raw.Ptr[u8], tag: string, ]
define Deep struct [ n: int, at: At, ]
define Slot enum [ Full: raw.Ptr[u8], Empty, ]
define Where +[int, raw.Ptr[u8]]
`
	const send = "thread.spawn(cl(): look(b)).join()\n"
	for _, c := range []struct{ name, arg, wrap, ptr string }{
		{"struct", "At", `At[p: p, tag: "a"]`, "q.p"},
		{"two structs", "Deep", `Deep[n: 1, at: At[p: p, tag: "a"]]`, "q.at.p"},
		{"tuple", "+[int, raw.Ptr[u8]]", "+[1, p]", "q.1"},
		{"list", "[raw.Ptr[u8]]", "[p]", "q[0]"},
		{"enum", "Slot", "Slot.Full(p)", "(match(q): when Slot.Full(f): f default: raw.null[u8]())"},
		{"distinct", "Where", "Where(+[1, p])", "q.1"},
	} {
		box := `
@unsafe_guarantee(Sendable)
define Box struct [ p: raw.Ptr[u8], d: fn(` + c.arg + `), ]
bind Box.drop = fn(&self): { let d = self.d; let p = self.p; d(` + c.wrap + `) }
bind look = fn(b: Box): println(unsafe b.p.is_null())
bind box[T] = fn(v: own T) Box: unsafe {
	let p = raw.alloc_uninit[T](1)
	p.write(own v)
	Box[p: p.cast[u8](), d: fn(q: ` + c.arg + `): unsafe { let at = ` + c.ptr + `; { let _ = at.cast[T]().read() }; raw.free(at) }]
}
`
		runLinkCase(t, c.name+", string", decls+box, "let b = box(\"a\".copy())\n"+send, "")
		runLinkCase(t, c.name+", handle", decls+box, "let b = box(Handle[_p: unsafe raw.null[int]()])\n"+send, "it can hold a value of type Handle")
	}
	// These know what their pointer leads to, so nothing is hidden behind such a function.
	for _, arg := range []string{"Ref[int]", "[int]", "string", "SliceRef[int]", "Arena", "raw.Cell[int]", "sync.Mutex[int]", "#[string: int]"} {
		runLinkCase(t, "function of "+arg, decls+`
@unsafe_guarantee(Sendable)
define Box struct [ p: raw.Ptr[u8], d: fn(`+arg+`), ]
bind look = fn(b: Box): println(unsafe b.p.is_null())
bind box[T] = fn(v: own T) Box: unsafe {
	let p = raw.alloc_uninit[T](1)
	p.write(own v)
	Box[p: p.cast[u8](), d: fn(q: `+arg+`): {}]
}
`, "let b = box(Handle[_p: unsafe raw.null[int]()])\n"+send, "")
	}
}

// The closure takes the arena along, and with it what follows its references when it is destroyed.
func TestDropFollowsArenaInReturnedClosure(t *testing.T) {
	const decls = `
import "std/thread"
define Counter struct [ n: int, ]
define Guard struct [ c: Ref[Counter], ]
bind Guard.drop = fn(&self): { self.c.n += 1 }
bind make = fn(a: own Arena) (cl() + Sendable): cl(): println(a.bytes_used())
bind add = fn(fs: &[cl() + Sendable], a: own Arena): fs.push(cl(): println(a.bytes_used()))
bind start = fn(fs: own [cl() + Sendable]): thread.spawn(cl(): { for(f in fs): f() }).detach()
`
	const guarded = `
let outer = Arena.new()
let c = outer.alloc(Counter[n: 0])
let a = Arena.new()
{ let _ = a.alloc(Guard[c: c]) }
`
	const want = "hands a value to another thread or handle"
	runLinkCase(t, "returned", decls, guarded+"thread.spawn(make(own a)).detach()\n", want)
	runLinkCase(t, "stored", decls, guarded+"let fs: [cl() + Sendable] = []\nadd(&fs, own a)\nstart(own fs)\n", want)
	runLinkCase(t, "nothing follows", decls, `
let a = Arena.new()
{ let _ = a.alloc(Counter[n: 0]) }
thread.spawn(make(own a)).detach()
`, "")
}

// Sending an arena whose values' `drop` follows a reference is refused only when that reference leads
// outside what is sent (LOW-920, LOW-933 option 2).
func TestDropFollowsRefAcrossThreads(t *testing.T) {
	const decls = `
import "std/raw"
import "std/sync"
import "std/thread"

define Box struct [ xs: [string], ]
define Bomb struct [ b: Ref[Box], ]
bind Bomb.drop = fn(&self): { self.b.xs.push("race") }

define D struct [ n: int, r?: ?Ref[D], ]
bind D.drop = fn(&self): { if(self.r? as r): println(r.n) }

define Quiet struct [ n: int, b: Ref[Box], ]
bind Quiet.drop = fn(&self): println(self.n)

define NoDrop struct [ b: Ref[Box], ]

define Node struct [ n: int, next?: ?Ref[Node], ]
@unsafe_guarantee(Sendable)
define Graph struct [ arena: Arena, head?: scoped(arena) ?Ref[Node], ]
bind Graph.drop = fn(&self): { if(self.head? as h): println(h.n) }

define Job interface [ run: fn(self), ]
bind Bomb.run = fn(self): println(self.b.xs.len())
define Work struct [ a: Arena, ]
bind Work.run = fn(self): println(self.a.bytes_used())

define FnDrop struct [ f: fn(), ]
bind FnDrop.drop = fn(&self): {
	let tmp = Arena.new()
	let r = tmp.alloc(1)
	println(*r)
	let f = self.f
	f()
}

@unsafe_guarantee(Sendable)
define Erased struct [ p: raw.Ptr[u8], d: fn(raw.Ptr[u8]), ]
bind Erased.drop = fn(&self): { let d = self.d; d(self.p) }
bind box_erased[T] = fn(v: own T) Erased: unsafe {
	let p = raw.alloc_uninit[T](1)
	p.write(own v)
	let d = fn(q: raw.Ptr[u8]): unsafe { { let _ = q.cast[T]().read() }; raw.free(q) }
	Erased[p: p.cast[u8](), d: d]
}

bind fill_bomb = fn(a1: Arena, outer: Arena): {
	let b = outer.alloc(Box[xs: []])
	{ let _ = a1.alloc(Bomb[b: b]) }
}
bind go_scope = fn(a: own Arena): {
	let m = sync.Mutex[Arena].new(own a)
	let s = thread.Scope.new()
	s.spawn(cl(_t: sync.CancelToken): lock(&x in m): x.reset())
}
bind risky_make = fn(b: Ref[Box]) Arena: {
	let a1 = Arena.new()
	let _ = unsafe raw.null[int]()
	{ let _ = a1.alloc(Bomb[b: b]) }
	a1
}
bind run_with = fn(f: scoped cl(Arena)): {
	let outer = Arena.new()
	f(outer)
}
bind top_store = sync.Mutex[Arena].new(Arena.new())
bind top_lazy = sync.Lazy[sync.Mutex[Arena]].new(cl(): sync.Mutex[Arena].new(Arena.new()))
bind used_decls = fn(): {
	lock(a in top_store): println(a.bytes_used())
	lock(a in top_lazy.get()): println(a.bytes_used())
	let j: Job = Work[a: Arena.new()]
	j.run()
	let _ = box_erased(1)
}
`
	const setup = `
let outer = Arena.new()
let b = outer.alloc(Box[xs: []])
let a1 = Arena.new()
{ let _ = a1.alloc(Bomb[b: b]) }
`
	const wantRef = "follows a reference to"
	for _, c := range []struct{ name, body, want string }{
		// Refused.
		{"exact S6", setup + `
let m1 = sync.Mutex[Arena].new(own a1)
let s = thread.Scope.new()
s.spawn(cl(_t: sync.CancelToken): lock(&a in m1): a.reset())
b.xs.push("main")
`, wantRef},
		{"scoped task resets arena directly", setup + `
let s = thread.Scope.new()
s.spawn(cl(_t: sync.CancelToken): (&a1).reset())
`, wantRef},
		{"scoped task moves arena", setup + `
let s = thread.Scope.new()
s.spawn(cl(_t: sync.CancelToken): println((own a1).bytes_used()))
`, wantRef},
		{"scoped task via SliceRef", setup + `
let xs = [own a1, Arena.new()]
let l, _r = unpack xs.split_at_mut(1)
let s = thread.Scope.new()
s.spawn(cl(_t: sync.CancelToken): (&l[0]).reset())
`, wantRef},
		{"mutex filled after creation", `
let outer = Arena.new()
let b = outer.alloc(Box[xs: []])
let m1 = sync.Mutex[Arena].new(Arena.new())
lock(&a in m1): { let _ = a.alloc(Bomb[b: b]) }
let s = thread.Scope.new()
s.spawn(cl(_t: sync.CancelToken): lock(&a in m1): a.reset())
`, wantRef},
		{"two scoped tasks fill and reset", `
let outer = Arena.new()
let m1 = sync.Mutex[Arena].new(Arena.new())
let s = thread.Scope.new()
s.spawn(cl(_t: sync.CancelToken): { (&outer).reset(); let b = outer.alloc(Box[xs: []]); lock(&a in m1): { let _ = a.alloc(Bomb[b: b]) } })
s.spawn(cl(_t: sync.CancelToken): lock(&a in m1): a.reset())
`, wantRef},
		{"through fill helper", `
let outer = Arena.new()
let a1 = Arena.new()
fill_bomb(a1, outer)
let s = thread.Scope.new()
s.spawn(cl(_t: sync.CancelToken): (&a1).reset())
`, wantRef},
		{"through go helper", setup + `
go_scope(own a1)
`, wantRef},
		{"through unsafe helper", `
let outer = Arena.new()
let b = outer.alloc(Box[xs: []])
let a1 = risky_make(b)
let s = thread.Scope.new()
s.spawn(cl(_t: sync.CancelToken): (&a1).reset())
`, wantRef},
		{"through closure parameter", `
run_with(cl(outer: Arena): {
	let b = outer.alloc(Box[xs: []])
	let a1 = Arena.new()
	{ let _ = a1.alloc(Bomb[b: b]) }
	let m1 = sync.Mutex[Arena].new(own a1)
	let s = thread.Scope.new()
	s.spawn(cl(_t: sync.CancelToken): lock(&a in m1): a.reset())
})
`, "follows a reference to something borrowed"},
		{"nested arena", `
let outer = Arena.new()
let b = outer.alloc(Box[xs: []])
let holder = Arena.new()
{ let a1 = holder.alloc(Arena.new()); { let _ = a1.alloc(Bomb[b: b]) } }
let s = thread.Scope.new()
s.spawn(cl(_t: sync.CancelToken): (&holder).reset())
`, wantRef},
		{"boxed in Job + Sendable", setup + `
let j: Job + Sendable = Work[a: own a1]
let s = thread.Scope.new()
s.spawn(cl(_t: sync.CancelToken): (own j).run())
`, wantRef},
		{"hidden behind non-Sendable interface", `
let outer = Arena.new()
let b = outer.alloc(Box[xs: []])
let a1 = Arena.new()
let j: Job = Bomb[b: b]
{ let _ = a1.alloc(own j) }
let s = thread.Scope.new()
s.spawn(cl(_t: sync.CancelToken): (&a1).reset())
`, wantRef},
		{"hidden behind closure in arena", `
let outer = Arena.new()
let b = outer.alloc(Box[xs: []])
let a1 = Arena.new()
let bomb = Bomb[b: b]
{ let _ = a1.alloc[cl()](own cl(): println(bomb.b.xs.len())) }
let s = thread.Scope.new()
s.spawn(cl(_t: sync.CancelToken): (&a1).reset())
`, wantRef},
		{"top-level mutex", setup + `
lock(&dst in top_store): dst = own a1
`, "stores a value in a top-level variable, which any thread can use, but something in it follows a reference to "},
		{"custom erased box", `
let outer = Arena.new()
let b = outer.alloc(Box[xs: []])
let e = box_erased(Bomb[b: b])
let s = thread.Scope.new()
s.spawn(cl(_t: sync.CancelToken): println(unsafe (own e).p.is_null()))
`, wantRef},
		{"OnceCell holding mutex arena", setup + `
let cell = sync.OnceCell[sync.Mutex[Arena]].new()
let _ = cell.set(sync.Mutex[Arena].new(own a1))
if(cell.get() as m): {
	let s = thread.Scope.new()
	s.spawn(cl(_t: sync.CancelToken): lock(&a in m): a.reset())
}
`, wantRef},
		{"Ref to local variable", `
let x = Box[xs: []]
let r = &x
let a1 = Arena.new()
{ let _ = a1.alloc(Bomb[b: r]) }
let s = thread.Scope.new()
s.spawn(cl(_t: sync.CancelToken): (&a1).reset())
`, `follows a reference to something in "x"`},

		// Allowed.
		{"D with r? none, thread.spawn", `
let a = Arena.new()
{ let _ = a.alloc(D[n: 1, r?: none]) }
thread.spawn(cl(): println(a.bytes_used())).join()
`, ""},
		{"D with r? none, Scope.spawn", `
let a = Arena.new()
{ let _ = a.alloc(D[n: 1, r?: none]) }
let s = thread.Scope.new()
s.spawn(cl(_t: sync.CancelToken): (&a).reset())
`, ""},
		{"drop ignores ref, Scope.spawn", `
let outer = Arena.new()
let b = outer.alloc(Box[xs: []])
let a = Arena.new()
{ let _ = a.alloc(Quiet[n: 1, b: b]) }
let s = thread.Scope.new()
s.spawn(cl(_t: sync.CancelToken): (&a).reset())
`, ""},
		{"drop ignores ref, thread.spawn", `
let a = Arena.new()
{ let _ = a.alloc(Quiet[n: 1, b: a.alloc(Box[xs: []])]) }
thread.spawn(cl(): println(a.bytes_used())).join()
`, ""},
		{"no drop, Scope.spawn", `
let outer = Arena.new()
let b = outer.alloc(Box[xs: []])
let a = Arena.new()
{ let _ = a.alloc(NoDrop[b: b]) }
let s = thread.Scope.new()
s.spawn(cl(_t: sync.CancelToken): (&a).reset())
`, ""},
		{"self-contained sibling graph, thread.spawn", `
let g = Graph[arena: Arena.new(), head?: none]
g.head? = g.arena.alloc(Node[n: 1, next?: none])
let a = Arena.new()
{ let _ = a.alloc(own g) }
thread.spawn(cl(): println(a.bytes_used())).join()
`, ""},
		{"self-contained sibling graph, Scope.spawn", `
let g = Graph[arena: Arena.new(), head?: none]
g.head? = g.arena.alloc(Node[n: 1, next?: none])
let a = Arena.new()
{ let _ = a.alloc(own g) }
let s = thread.Scope.new()
s.spawn(cl(_t: sync.CancelToken): (&a).reset())
`, ""},
		{"both arenas inside thread.spawn", `
thread.spawn(cl(): {
	let outer = Arena.new()
	let b = outer.alloc(Box[xs: []])
	let a1 = Arena.new()
	{ let _ = a1.alloc(Bomb[b: b]) }
	println(a1.bytes_used())
}).join()
`, ""},
		{"local arena inside Scope.spawn with exclusive outer", `
let outer = Arena.new()
let s = thread.Scope.new()
s.spawn(cl(_t: sync.CancelToken): {
	(&outer).reset()
	let b = outer.alloc(Box[xs: []])
	let a1 = Arena.new()
	{ let _ = a1.alloc(Bomb[b: b]) }
	println(a1.bytes_used())
})
`, ""},
		{"stays on same thread in mutex", setup + `
let m1 = sync.Mutex[Arena].new(own a1)
lock(&a in m1): a.reset()
`, ""},
		{"empty arena in OnceCell", `
let cell = sync.OnceCell[sync.Mutex[Arena]].new()
let _ = cell.set(sync.Mutex[Arena].new(Arena.new()))
if(cell.get() as m): {
	let s = thread.Scope.new()
	s.spawn(cl(_t: sync.CancelToken): lock(&a in m): a.reset())
}
`, ""},
		{"empty arena in top-level Lazy", `
let scoped m = top_lazy.get()
let s = thread.Scope.new()
s.spawn(cl(_t: sync.CancelToken): lock(&a in m): a.reset())
`, ""},
		{"fn field with local temp ref in drop", `
let a = Arena.new()
{ let _ = a.alloc(FnDrop[f: fn(): println("ok")]) }
let s = thread.Scope.new()
s.spawn(cl(_t: sync.CancelToken): (&a).reset())
`, ""},
	} {
		runLinkCase(t, c.name, decls, c.body, c.want)
	}
}
