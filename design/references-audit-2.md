# Post-merge audit: references on `main`

**Date:** 2026-12-26
**Code:** `main` @ `e07d453`
**ptm:** `LOW-914`; the audit before the merge was `LOW-803` ([references-audit.md](references-audit.md))

**State, 2026-12-26:** everything is fixed on the branch `low-915` (`LOW-915`), except

- S6, which waits for a decision (`LOW-933`, then `LOW-920`), and
- P1 to P3, the speed of `lowlight check` (`LOW-902`).

The rest of this report describes `e07d453`, before those fixes. Every finding in sections 1 to 3 was run on this commit unless it is marked *not run*. "UAF" is a heap-use-after-free that AddressSanitizer reports in the C11 output. The programs are in the appendix, under the finding's number.

## Verdict

The design holds, and the ordinary ways to misuse a reference are refused. But safe code can still reach freed memory or a data race in 7 ways that need no `unsafe` (S1 to S7), and 4 kinds of top-level value are ordered wrongly (O1 to O4, with 5 programs). Most have one cause: several walks over the syntax tree each decide for themselves which calls and drops an expression makes, and they disagree.

Speed is good at run time, and on real programs the checks cost a few milliseconds. On a large program with many linked types they grow faster than the program does.

## 1. Memory safety

| # | What goes wrong | Where | Result |
|---|---|---|---|
| S1 | A closure parameter can store a reference to a shorter-lived arena in a field scoped to a sibling: `f(&self.cur[0])` loses the mark that the slot is scoped | `links.go` `homes`, `substitute`; `sibling_fields.go` `checkSlotLeaves` | UAF |
| S2 | The drop-order check only looks at closures written in the same function, and only at what they capture directly. A closure from a helper, or one inside another, gets through | `links.go:1286` `checkCaptureDrops` | UAF, 2 programs |
| S3 | A `drop` that follows a reference isn't noticed if it does so through string interpolation (an implicit `to_string`) or a temporary's own `drop` | `links.go:1183` `usesRefs` | UAF, 2 programs |
| S4 | `xs[reset(&a)] = { found? = a.alloc(..); 1 }`: the right side runs first, but the check compares positions in the source | `link_holds.go:252` `checkHold` | UAF |
| S5 | The by-field rule doesn't see an interface call through `?Ref[Ref[Iface]]`, so the call can change a list that is being looped over. With `?Ref[Iface]` it is refused | `field_rule.go:1337`: one `pointee` step where `followed` is needed | UAF |
| S6 | An arena whose values have a `drop` that follows a `Ref` can go to another thread. That `drop` then changes data the first thread is using | `thread_bound.go` `unsendable` leaves references out on purpose | data race (ThreadSanitizer), crash |
| S7 | The iterators have public fields without a check for a negative index: `ListIterator[int][items: [], idx: -1].next()`. Same for the array, map and set ones | `std/core/list.ll`, `array.ll`, `map.ll`, `set.ll` | reads outside the list, crash |

These need `unsafe` somewhere in the program:

| # | What goes wrong | Where | Result |
|---|---|---|---|
| S8 | A closure in a field's default value isn't checked for values that only their own thread may destroy. Given in the literal, the same closure is refused | `thread_bound.go:152` `boundDefaults` | `drop` on the wrong thread |
| S9 | A pointer type that shares its value (`Rc[N]`) can store a reference to a shorter-lived arena through one handle, and read it through another | `links.go`, `stored_tethers.go:240` | UAF |
| S10 | `mayHideDrops` looks at structs only. If the type that hides a value is an enum, the check doesn't run at all | `thread_bound.go:43` | `drop` on the wrong thread |
| S11 | If a function has `unsafe` anywhere in its body, what links knows about its result is thrown away, without a word, and only the signature counts | `links.go:2142` `callFunc` | `drop` on the wrong thread |
| S12 | `raw.ThreadLocal[T].new` doesn't ask for a `Sendable` closure, but other threads can destroy it | `std/raw/sync.ll:228` | `drop` on the wrong thread |

## 2. Order of top-level values

A value has to exist before the initializers and destructors that use it run. `body_uses.go` and `exit_order.go` miss these uses:

| # | Missed | Where | Result |
|---|---|---|---|
| O1 | `if(OPT?)` on a top-level optional | `body_uses.go`, `IfExpr` | wrong value (0, not 3) |
| O2 | The conditions of a `match:` without subjects | `body_uses.go`, `match` | crash at exit |
| O3 | Destructors in field defaults, and of the failure that `??` throws away | `body_uses.go`, `exit_order.go` `defaults` | crash at start, 2 programs |
| O4 | An interface call through `?Ref[Ref[Iface]]` (as in S5) | `body_uses.go:464` | wrong value (0, not 1) |
| O5 | What an owning pointer type destroys (needs `unsafe`) | `exit_order.go` `end` skips every pointer type | panic at exit |

## 3. Wrong results and code that doesn't compile

| # | What goes wrong | Where |
|---|---|---|
| B1 | A `Ref` in a `@packed` struct: `p.r += 1` and `p.r.b = 99` pass the check, but neither backend can compile them. `match(p.r)` with `&n` changes a copy | `internal/ir` packed places |
| B2 | `if <- d.name` that lends a value to a `?T` passes the check, but neither backend can compile it | `lowerExprOwned` |
| B3 | A struct read through a `Ref` and passed next to a call that changes it: `take(*r, change(r))` gives 1001 with LLVM, 11001 with C11 and at compile time. Numbers, tuples and lists agree everywhere. Related: `LOW-726` | argument lowering |
| B4 | `base()[index()]` runs the index first at run time, and the base first at compile time, if the index is read through a `Ref`. Related: `LOW-726` | `lower_ops.go` `lowerIndexExpr` |
| B5 | C11 never calls the `drop` of a distinct type. LLVM does | `cgen.go` |
| B6 | At compile time, `.copy()` of a distinct list frees it twice | `comptime_temps.go` |
| B7 | At compile time, a plain struct returned through a `Ref` is still the original, not a copy | `comptime_pointer.go` |
| B8 | At compile time, `??` doesn't run the `drop` of the failure | `comptime.go` |
| B9 | A `raw.ThreadLocal` used by `main` and destroyed on another thread leaks main's value (4 allocations) | `std/raw/sync.ll:271` |
| B10 | `ThreadLocal[Arena]` can't be a top-level value, although each thread has its own | `std/raw/sync.ll:228` |
| B11 | `m[k] = v` works on `BTreeMap` and `Deque`, but `m[k]` doesn't: `must_get` is missing | `std/collections` |
| B12 | `&xs[1..=0]` panics, while `xs[1..=0]` is an empty list | `std/core/slice_ref.ll` |

`let r = if(c): &a else: &b` is refused, although both live long enough. The same with references from an arena works. That may be intended.

## 4. Speed

### Compile time

Time of each pass in `lowlight check`, in ms, best of 5. `stress_N` is generated: N struct types, each with a reference to the next.

| Program | Bodies | By-field rule | Links |
|---|---|---|---|
| `examples/arena_graph.ll` | 17 | 1 | 3 |
| `examples/http_server_and_client.ll` | 38 | 0 | not needed |
| `stress_60` | 87 | 15 | 123 |
| `stress_120` | 271 | 63 | 418 |
| `stress_200` | 680 | 240 | 961 |

From 60 to 200 types (3.3 times), links takes 7.8 times as long and the by-field rule 16 times. The number of functions walked grows in step with the program, so it is each walk that gets slower.

- **P1. Type questions are answered again on every call.** `anyPartIn` is 58% of the links pass. It walks everything a type can reach, for `sharesBorrowSlot`, `holdsCellOfBorrowing` and `runsAway`. Remembering those three answers in a trial build took links from 961 to 515 ms on `stress_200`, and from 418 to 235 on `stress_120`. This is the first thing to do for `LOW-902`.
- **P2. Links walks every function again in each round.** Any change to one function repeats all of them, about 4 walks per function here. `field_reach.go` already has a list of only what changed.
- **P3. `dropsOf` and `behind` search all functions and all boxed types** each time, instead of an index. `typeKey` builds its string again on every call. Seen in the code, not measured separately.

### Run time

| Program | LLVM | C11 | The same in C |
|---|---|---|---|
| 20 million `Arena.alloc`, then follow the references (CPU s) | 0.04 | 0.04 | 0.03 |

`Ref` and `Arena` add little. The clock's step is 0.01 s, so this only shows that nothing is badly wrong. Heap allocations for one value, `--release`:

| Type | Allocations |
|---|---|
| `raw.Cell` | 0 (optimized away) |
| `sync.Atomic` | 1 |
| `sync.Mutex` | 4 |
| `sync.Once`, after one call | 6 |
| `sync.OnceCell`, after `set` | 11 |

- **P4.** Each part of a lock has its own heap cell. One cell for the whole state would do.

## 5. Code quality

- **Q1. Too many walks that must agree.** `field_rule.go`, `links.go`, `body_uses.go` and `usesRefs` each list the calls and drops of an expression. S3, S5 and O1 to O4 are all cases that one walk knows and another doesn't. One shared function that gives them would prevent the next one. This matters more than any single fix.
- **Q2. The same for types.** Seven functions go through the parts of a type, with small differences. O5 and S10 come from those.
- **Q3. The two backends and the compile-time interpreter** each do drops and copies themselves (B5 to B8). A test that runs each program all three ways and compares would find these.
- **Q4. `links.go` has 2,627 lines** for the types, the rounds, the checks and the walk.
- **Q5. Texts with special meanings:** `link.typ` is a type's name, or `""`, `"fn"` or `"drops"`. `thread_bound.go` finds a field's default by comparing `"Struct.field"` with a function's name.
- **Q6. `fieldPlace.key()` uses a parameter's name,** not which parameter it is. Two with the same name could be mixed up. I found no program where that happens.
- **Q7. Dead code:** the `__ref_` helpers in `llvmgen_runtime.go:4201`, and an unused `t` at the end of `base` in `links.go`.

## 6. Suggested order

1. S5 with O4, S7, S10, O1, O2: small and local.
2. S1 to S4, S8, S9, S11, O3, O5. Do Q1 first or along with them.
3. S6 needs a decision: which arenas may still go to another thread.
4. B1, B2, B5 to B8, then P1.

## 7. What was checked

- `go test` of `internal/sema`, `ir`, `types` and `parser`: pass. The suites in `./tests` and of std were not run; no code changed.
- Refused correctly, about 40 programs: storing a reference past its arena in every direct way, changes during a loop, match, lock or call through closures and function values, `==` and guards that change what they compare, a `Ref` captured by a closure for another thread.
- Seen in the code, *not run*: `Once.call` sets `_done` before its last use of `_state`; `compare_exchange_with` compiles pairs of orderings that C11 doesn't allow (clang accepts them, no gcc here); string helpers get unaligned pointers to `@packed` fields with LLVM (the program works on ARM); a prefilled `Stable` arena moved into a struct with sibling-scoped fields (my programs were refused for other reasons).
- Claimed by the first pass of this audit, but wrong: references through `split_at_mut`, a sender's handle, a top-level `OnceCell[Arena]` or a scope's closure are refused, and `const` functions are ordered correctly.

## Appendix: the programs

### S1

```lowlight
define Node struct [ value: string, ]
define One struct [ arena: Arena, cur: scoped(arena) [Ref[Node]], ]
bind One.add = fn(&self): self.cur.push(self.arena.alloc(Node[value: "ok".copy()]))
bind One.with_slot = fn(&self, bad: Ref[Node], f: scoped cl(Ref[Ref[Node]], Ref[Node])): f(&self.cur[0], bad)
bind main = fn(): {
    let out?: ?One = none
    {
        let temp = Arena.new()
        let bad = temp.alloc(Node[value: "hello" + " world long heap string!"])
        let one = One[arena: Arena.new(), cur: []]
        one.add()
        one.with_slot(bad, cl(p: Ref[Ref[Node]], q: Ref[Node]): { *p = q })
        out? = own one
    }
    if(out? as o): println(o.cur[0].value)
}
```

### S2, a closure from a helper

```lowlight
define D struct [ n: int, s: string, r?: ?Ref[D], ]
bind D.drop = fn(&self): {
    if(self.r? as r): println("${self.n} sees ${r.n} ${r.s}")
}
bind wrap = fn(d: own D) cl() int: own cl() int: d.n
bind main = fn(): {
    let out?: ?cl() int = none
    let c = Arena.new()
    let n = c.alloc(D[n: 5, s: "hello" + " world long heap string!", r?: none])
    out? = wrap(D[n: 1, s: "", r?: n])
}
```

### S2, a closure in a closure

```lowlight
define D struct [ n: int, s: string, r?: ?Ref[D], ]
bind D.drop = fn(&self): {
    if(self.r? as r): println("${self.n} sees ${r.n} ${r.s}")
}
bind main = fn(): {
    let out?: ?cl() int = none
    let c = Arena.new()
    let n = c.alloc(D[n: 5, s: "hello" + " world long heap string!", r?: none])
    let d = D[n: 1, s: "", r?: n]
    let f1: cl() int = own cl() int: d.n
    out? = own cl() int: f1()
}
```

### S3, to_string

```lowlight
define Node struct [ s: string, ]
define Wrap struct [ r: Ref[Node], ]
bind Wrap.to_string = fn(self) string: self.r.s.copy()
define BadDrop struct [ w: Wrap, ]
bind BadDrop.drop = fn(&self): println("${self.w}")
bind main = fn(): {
    let bad?: ?BadDrop = none
    let c = Arena.new()
    let n = c.alloc(Node[s: "hello" + " world long heap string!"])
    bad? = BadDrop[w: Wrap[r: n]]
}
```

### S3, a temporary

```lowlight
define Node struct [ s: string, ]
define Inner struct [ r: Ref[Node], ]
bind Inner.drop = fn(&self): println(self.r.s)
define BadDrop2 struct [ r: Ref[Node], ]
bind BadDrop2.drop = fn(&self): { let _ = Inner[r: self.r] }
bind main = fn(): {
    let bad?: ?BadDrop2 = none
    let c = Arena.new()
    let n = c.alloc(Node[s: "hello" + " world long heap string!"])
    bad? = BadDrop2[r: n]
}
```

### S4

```lowlight
define Node struct [ s: string, ]
bind reset_and_idx = fn(a: &Arena) int: { a.reset(); 0 }
bind main = fn(): {
    let a = Arena.new()
    let found?: ?Ref[Node] = none
    let xs = [0]
    xs[reset_and_idx(&a)] = { found? = a.alloc(Node[s: "hello" + " world long heap string!"]); 1 }
    if(found? as n): println(n.s)
}
```

### S5

```lowlight
define Node struct [ kids: [string], ]
define Clearer interface [ wipe: fn(self), ]
define C struct [ n: Ref[Node], ]
bind C.wipe = fn(self): self.n.kids.clear()
bind run = fn(n: Ref[Node], c?: ?Ref[Ref[Clearer]]): {
    for(k in n.kids): { c?.wipe(); println(k) }
}
bind main = fn(): {
    let a = Arena.new()
    let n = a.alloc(Node[kids: ["aaa" + " long long heap string", "bbb" + " long long heap string"]])
    let c1 = a.alloc(Clearer(C[n: n]))
    let c2 = a.alloc(c1)
    run(n, c2)
}
```

### S6

```lowlight
import "std/sync"
import "std/thread"
define Box struct [ xs: [string], ]
define Bomb struct [ b: Ref[Box], ]
bind Bomb.drop = fn(&self): {
    for(i in 0..3000): self.b.xs.push("race" + " long heap string")
}
bind main = fn(): {
    let outer = Arena.new()
    let b = outer.alloc(Box[xs: []])
    let a1 = Arena.new()
    { let _ = a1.alloc(Bomb[b: b]) }
    let m1 = sync.Mutex[Arena].new(own a1)
    let s = thread.Scope.new()
    s.spawn(cl(_t: sync.CancelToken): lock(&a in m1): a.reset())
    for(i in 0..3000): b.xs.push("main" + " long heap string")
}
```

### S7

```lowlight
bind main = fn(): { let it = ArrayIterator[int][items: [], idx: -1]; println(it.next()) }
```

### S8

```lowlight
import "std/raw"
import "std/thread"
define Handle struct [ _p: raw.Ptr[int], ]
bind Handle.new = fn() Handle: Handle[_p: unsafe raw.null[int]()]
bind Handle.drop = fn(&self): println("handle destroyed on main!")
bind filled = fn() Arena: { let a = Arena.new(); { let _ = a.alloc(Handle.new()) }; a }
define Box struct [ n: int, f: cl() Arena + Sendable = cl() Arena: filled(), ]
bind main = fn(): {
    let b = Box[n: 1]
    let a = thread.spawn(own b.f).join()
    println(a.bytes_used())
}
```

### S9

```lowlight
import "std/raw"
@unsafe_guarantee(Pointer)
define Rc[T] struct [ _at: raw.Ptr[T], _n: raw.Ptr[int], ]
bind Rc[T].new = fn(v: own T) Rc[T]: unsafe {
    let p = raw.alloc[T](1); p.write(own v)
    let n = raw.alloc[int](1); n.write(1)
    Rc[T][_at: p, _n: n]
}
bind Rc[T].target = fn(self) raw.Ptr[T]: self._at
bind Rc[T].share = fn(self) Rc[T]: unsafe { *self._n = *self._n + 1; Rc[T][_at: self._at, _n: self._n] }
bind Rc[T].drop = fn(&self): unsafe {
    *self._n = *self._n - 1
    if(*self._n == 0): { let _ = self._at.read(); raw.free(self._at); raw.free(self._n) }
}
define N struct [ n: int, s: string, r?: ?Ref[N], ]
bind main = fn(): {
    let outer = Rc[N].new(N[n: 1, s: "out".copy(), r?: none])
    {
        let mine = outer.share()
        let c = Arena.new()
        let q = c.alloc(N[n: 5, s: "hello" + " world long heap string!", r?: none])
        mine.r? = q
    }
    if(outer.r? as x): println(x.s)
}
```

### S10

```lowlight
import "std/raw"
import "std/thread"
@unsafe_guarantee(Sendable)
define Any enum [ Held: +[raw.Ptr[u8], fn(raw.Ptr[u8])], Empty, ]
bind Any.drop = fn(&self): match(self): when Any.Held(h): h.1(h.0) default: {}
define Handle struct [ _p: raw.Ptr[int], ]
bind Handle.new = fn() Handle: Handle[_p: unsafe raw.null[int]()]
bind Handle.drop = fn(&self): println("handle destroyed")
bind any[T] = fn(v: own T) Any: unsafe { let p = raw.alloc_uninit[T](1); p.write(own v); Any.Held(+[p.cast[u8](), fn(q: raw.Ptr[u8]): unsafe { let _ = q.cast[T]().read(); raw.free(q) }]) }
bind main = fn(): { let a = any(Handle.new()); let t = thread.spawn(own cl(): match(a): when Any.Held(_): println("in") default: {}); t.join() }
```

### S11

```lowlight
import "std/raw"
import "std/thread"
define Handle struct [ _p: raw.Ptr[int], ]
bind Handle.new = fn() Handle: Handle[_p: unsafe raw.null[int]()]
bind Handle.drop = fn(&self): println("handle destroyed")
bind filled = fn() Arena: { let a = Arena.new(); let _ = unsafe raw.null[int](); a.alloc(Handle.new()); a }
bind main = fn(): { let a = filled(); let t = thread.spawn(own cl() int: a.bytes_used()); let _ = t.join() }
```

### S12

```lowlight
import "std/raw"
import "std/thread"
@unsafe_guarantee(Shareable)
define ThreadBoundShare struct [_p: raw.Ptr[int], tag: int]
bind ThreadBoundShare.drop = fn(&self): { println("dropped on worker!") }
bind main = fn(): {
    let tb = ThreadBoundShare[_p: unsafe raw.null[int](), tag: 7]
    let tl = raw.ThreadLocal[int].new(cl() int: tb.tag)
    let t = thread.spawn(own cl() int: { let _ = unsafe *tl.get(); 0 })
    let _ = t.join()
}
```

### O1

```lowlight
bind make = fn() ?[int]: [1, 2, 3]
bind read_opt = fn() int: if(OPT?): OPT.len() else: 0
bind A = read_opt()
bind OPT?: ?[int] = make()
bind main = fn(): println("A=${A}")
```

### O2

```lowlight
import "std/sync"
define D struct [ n: int, ]
bind D.drop = fn(&self):
    match:
        when (lock(l in LOG): l.len() > 0): println("non-empty")
        default: {}
bind A = D[n: 1]
bind LOG = sync.Mutex[[string]].new(["hi".copy()])
bind main = fn(): println("ok")
```

### O3, a field default

```lowlight
import "std/sync"
define Conn struct [ id: int, ]
bind Conn.drop = fn(&self): lock(&l in LOG): l.push("closed ${self.id}")
define T struct [
    k: int = {
        let c = Conn[id: 1]
        c.id
    },
]
bind A = T[]
bind LOG = sync.Mutex[[string]].new([])
bind main = fn(): println(A.k)
```

### O3, a failure

```lowlight
import "std/sync"
define Conn struct [ id: int, ]
bind Conn.drop = fn(&self): lock(&l in LOG): l.push("closed ${self.id}")
define Res result [ value: int, err: Conn, ]
bind fail = fn() Res: Res.err(Conn[id: 1])
bind A = fail() ?? 0
bind LOG = sync.Mutex[[string]].new([])
bind main = fn(): println(A)
```

### O4

```lowlight
define N interface [ go: fn(self) int, ]
define S struct [ n: int, ]
bind S.go = fn(self) int: LOG.len()
bind mk = fn() int: {
    let a = Arena.new()
    let s: N = S[n: 1]
    let r = a.alloc(own s)
    let rr = a.alloc(r)
    let o?: ?Ref[Ref[N]] = rr
    o?.go() ?? -1
}
bind A = mk()
bind LOG = ["alive".copy()]
bind main = fn(): println(A)
```

### O5

```lowlight
import "std/raw"
@unsafe_guarantee(Pointer, Sendable, Shareable)
define OwnedBox[T] struct [_at: raw.Ptr[T]]
bind OwnedBox[T].new = fn(v: own T) OwnedBox[T]: unsafe { let p = raw.alloc[T](1); p.write(own v); OwnedBox[T][_at: p] }
bind OwnedBox[T].target = fn(self) raw.Ptr[T]: self._at
bind OwnedBox[T].drop = fn(&self): unsafe { let _ = self._at.read(); raw.free(self._at) }
define Conn struct [ id: int, ]
bind Conn.drop = fn(&self): println("closed, log has ${LOG.len()} ${LOG[0]}")
bind BOX = OwnedBox[Conn].new(Conn[id: 1])
bind LOG = ["alive long heap string for asan".copy()]
bind main = fn(): println("main")
```

### B1, `+=`

```lowlight
@packed
define P struct [tag: u8, r: Ref[int]]
bind main = fn(): {
    let a = Arena.new()
    let x = a.alloc(10)
    let p = P[tag: u8(1), r: x]
    p.r += 1
    println(x)
}
```

### B1, a field

```lowlight
@packed
define Inner struct [a: u8, b: int]
@packed
define Outer struct [tag: u8, r: Ref[Inner]]
bind main = fn(): {
    let a = Arena.new()
    let inn = a.alloc(Inner[a: u8(1), b: 10])
    let out = Outer[tag: u8(2), r: inn]
    out.r.b = 99
    println(inn.b)
}
```

### B1, `match`

```lowlight
define E enum [One: int, Two]
@packed
define P struct [tag: u8, r: Ref[E]]
bind main = fn(): {
    let a = Arena.new()
    let e = a.alloc(E.One(10))
    let p = P[tag: u8(1), r: e]
    match(p.r):
        when E.One(&n): n = 99
        when E.Two: {}
        default: {}
    match(e):
        when E.One(n): println(n)
        when E.Two: {}
        default: {}
}
```

### B2

```lowlight
define Dir struct [name: string]
bind main = fn(): {
    let d = Dir[name: "hi".copy()]
    let c = true
    let scoped x? = if(c): {
        let _ = 1
        if <- d.name
    }
    if(x?): println(x)
}
```

### B3

```lowlight
define V struct [ x: int, y: int, ]
const bump = fn(r: Ref[int]) int: { *r = *r + 10; 1 }
const bumpv = fn(r: Ref[V]) int: { r.x = r.x + 10; 1 }
const two = fn(a: int, b: int) int: a * 1000 + b
const take = fn(v: V, n: int) int: v.x * 1000 + n
define N struct [ v: V, k: int, ]
const bumpn = fn(r: Ref[N]) int: { r.k = r.k + 10; r.v.x = r.v.x + 10; 1 }
const t1 = fn() int: { let x = 1; let r = &x; two(*r, bump(r)) }
const t2 = fn() int: { let v = V[x: 1, y: 2]; let r = &v; take(*r, bumpv(r)) }
const t3 = fn() int: { let n = N[v: V[x: 1, y: 2], k: 1]; let r = &n; take(r.v, bumpn(r)) + two(r.k, bumpn(r)) }
const t4 = fn() int: { let v = V[x: 1, y: 2]; let r = &v; let t = +[*r, bumpv(r)]; t.0.x * 1000 + t.1 }
const t5 = fn() int: { let v = V[x: 1, y: 2]; let r = &v; let t = [*r, V[x: bumpv(r), y: 0]]; t[0].x }
bind main = fn(): {
    println("rt ${t1()} ${t2()} ${t3()} ${t4()} ${t5()}")
    println("ct ${comptime t1()} ${comptime t2()} ${comptime t3()} ${comptime t4()} ${comptime t5()}")
}
```

### B4

```lowlight
const get_vec = fn(xs: &[int], log: &string) scoped(xs) Ref[[int]]: { log.push("B"); &xs }
const get_idx = fn(n: &int, log: &string) scoped(n) Ref[int]: { log.push("I"); &n }
const run = fn() string: {
    let xs = [10, 20, 30]
    let i = 1
    let log = ""
    let _ = get_vec(&xs, &log)[get_idx(&i, &log)]
    log
}
bind main = fn(): {
    println("rt=" + run())
    println("ct=" + (comptime run()))
}
```

### B5

```lowlight
define Inner struct [x: int]
bind Inner.drop = fn(&self): println("inner")
define Outer Inner
bind Outer.drop = fn(&self): println("outer")
bind main = fn(): { let o = Outer(Inner[x: 7]); let _ = o.underlying().x }
```

### B6

```lowlight
define Nums [int]
const f = fn() int: {
    let a = Nums([1, 2, 3])
    let b = a.copy()
    b.underlying().len()
}
const N = comptime f()
bind main = fn(): println(N)
```

### B7

```lowlight
define V2 struct [x: int, y: int]
const V2.eq = fn(self, o: V2) bool: self.x == o.x and self.y == o.y
const read_v2 = fn(r: Ref[V2]) V2: r
const mutate = fn(v: &V2) V2: { v.x = 99; V2[x: 1, y: 2] }
const test = fn() bool: {
    let v = V2[x: 1, y: 2]
    read_v2(&v) == mutate(&v)
}
bind main = fn(): {
    println("rt=${test()}")
    println("ct=${comptime test()}")
}
```

### B8

```lowlight
define ErrBox struct [flag: Ref[int]]
const ErrBox.drop = fn(&self): { *self.flag += 1 }
define R result [value: int, fail: ErrBox]
const test = fn() int: {
    let dropped = 0
    {
        let r! = R.fail(ErrBox[flag: &dropped])
        let _ = r! ?? 0
    }
    dropped
}
bind main = fn(): {
    println("rt=${test()}")
    println("ct=${comptime test()}")
}
```

### B9

```lowlight
import "std/raw"
import "std/thread"
bind main = fn(): {
    let tl = raw.ThreadLocal[string].new(cl() string: "leaked_long_string_payload".copy())
    println(unsafe (*tl.get()).len())
    let t = thread.spawn(own cl() int: unsafe (*tl.get()).len())
    println(t.join())
}
```

### B10

```lowlight
import "std/raw"
bind SCRATCH = raw.ThreadLocal[Arena].new(cl(): Arena.new())
bind main = fn(): { let _ = unsafe SCRATCH.get() }
```

### B11

```lowlight
import "std/collections"
bind main = fn(): {
    let m = collections.BTreeMap[string, int].new()
    m["a"] = 1
    println(m["a"])
    let d = collections.Deque[int].new()
    d.push_back(1)
    d[0] = 2
    println(d[0])
}
```

### B12

```lowlight
bind main = fn(): {
    let xs = [10, 20, 30]
    assert(xs[1..=0].len() == 0, "empty slice")
    let p = &xs[1..=0]
    println(p.len())
}
```
