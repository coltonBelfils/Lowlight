# References, loans and raw memory

**Status:** tentatively approved by the author on 2026-12-22, without a full read. The author went through the choices in section 15 on 2026-12-24. Built on the branch `references`.
**Date:** 2026-12-21. **ptm:** epic LOW-741, this document is LOW-742.

## 1. Why

Lowlight has too many words for "something that points at something else": `ref`, `view`, `MutView`, `ptr`, `pin`, `scoped`, and in the specification also anchor, pinned, lent and tethered. Several mean nearly the same thing, and two of the overlaps are memory-safety bugs:

- **LOW-715:** a value can be changed through one copy of a `ref` while another copy is still reading it.
- **LOW-743:** a `pin &self` method can free what its earlier results still point to.

There is also a gap. Safe code can't keep `&x` in a variable, and the compiler's hint for that error sends people to `addr_of` in `unsafe`.

### Goals

1. One reference type, `Ref[T]`, that is the safe way to do most of what pointers do.
2. `Ref[T]` is an ordinary type written in Lowlight. Anyone can write an arena, or another structure that hands out references.
3. Arenas keep their purpose: refer to anything in the arena from anywhere, and change it.
4. Raw pointers exist only at the lowest level, in `std/raw`, and only where they are imported.
5. Fewer words, each with one meaning.
6. Both bugs above are closed.

### Not goals

- Lifetime annotations, reference counting or garbage collection.
- Accepting every correct program. Section 7 rejects some, and says how to get around it.
- Replacing `Pool` or `Arena`. A reference points at a value; something still has to own it.

## 2. The result at a glance

| Today | After | What it is |
|---|---|---|
| `ref[T]` | `Ref[T]` | points at one value, which can be changed through it |
| `view[T]` | gone | functions lend values instead (section 6) |
| `MutView[T]` | `SliceRef[T]` | a stretch of a list that can be changed |
| `ptr[T]` | `raw.Ptr[T]` | a raw address, for `unsafe` code |
| `pin` | gone | a read-only `self` with a `scoped` result does the job |
| `scoped` | `scoped` | borrowed from its source, so it can't outlive it |
| anchor, tethered | *scoped to* | in the specification and error messages |
| pinned, lent | *borrowed* | the word parameters already use |

Parameters don't change: `x: T` reads, `x: &T` changes, `x: own T` takes.

## 3. `Ref[T]`

```lowlight
@unsafe_guarantee(Pointer)
define Ref[T] scoped struct [_at: raw.Ptr[T]]

bind Ref[T].target = fn(self) raw.Ptr[T]: self._at
```

A `Ref[T]` always points at a live value. It is plain, so it copies freely. It is neither `Sendable` nor `Shareable`, which follows from its raw pointer field with no special rule. A reference that may be missing is a `?Ref[T]`.

### 3.1 The hook

`Pointer[T]` is a prelude interface with one method, `target: fn(self) raw.Ptr[T]`. A type that implements it can be used like the value it points at. Like `Lockable`, it needs `@unsafe_guarantee(Pointer)`, because the compiler can't check that the address is good. Only the compiler and the type's own package may call `target`.

For a value `r` whose type is a pointer to `T`:

| Written | Means |
|---|---|
| `r.field`, `r.method()`, `r[i]`, `for(x in r)` | the same on the value it points at, both to read and to change |
| `r + 1`, `r < q`, `r += 1`, `xs[r]`, `if(r)`, `r == 1`, `let n: int = r` | the value, as wherever a `T` is needed |
| `*r` | the value itself, where `r` would mean the reference. `let n = *r` copies a plain value, `*r = v` replaces it. No `unsafe` needed |
| `"$r"` | prints the value, if `T` is `Printable` |
| `f(r)` where `f` takes `x: T` | reads the value during the call |
| `f(&r)` where `f` takes `x: &T` | changes the value during the call |
| `f(own r)` where `f` takes `x: own T` | error: a reference doesn't own its value |

- If the pointer type and `T` both have a method with the same name, the pointer type's own method wins. `(*r).name()` reaches the other one. In the same way, `match` on a pointer type that is an enum matches its own variants.
- An exact type match is tried first. `f(&r)` passes the reference itself when `f` takes `x: &Ref[T]`, and a generic `f[U](x: U)` gets `U = Ref[T]`, unless a bound of `U` asks for methods that `Ref[T]` doesn't have (`max(r, 3)`).
- So `*` is only written where both would fit. `r = 5` is an error, not a way to replace the value: `r = q` makes `r` refer to something else, and whether an assignment does one or the other shouldn't depend on the type of the right side.
- A place that takes the value for itself copies it, so the value must be plain. For one that owns something the error suggests `r.copy()`.
- A `Ref[Ref[int]]` goes through as many references as it takes: `rr + 1` reads the number, `rr == r` compares the inner reference with `r`.
- `Ref[T]` has two public methods of its own, `equals` and `hash`. Both go by address, so `a == b` asks "is it the same object?", as today, and references can be set elements and map keys, which is new.
- `r.copy()` copies the value it points at, as today. Copying the reference is `let q = r`.

### 3.2 Taking a reference

`&x` can be kept, not only passed:

```lowlight
let r = &node.pos          // Ref[Pos]
let same = r
r.x = 3
```

1. The place must be changeable and must not be a temporary value.
2. The place is borrowed until the end of the block. Until then, use `r` and not `node.pos`.
3. `r` is scoped to `node`. It can't leave the block, be returned, or be stored in anything that outlives it.
4. A list element counts as any element, as it does today: `&xs[0]` and `&xs[1]` can't be held together. Use `split_at_mut`.
5. For an optional, check it first: `if(&node.left? as &l): { let r = &l ... }`.
6. A `&self` method may return one: `fn(&self) scoped Ref[Pos]: &self.pos`.

### 3.3 Why it can't be null or stale

- There is no way to make one without a value. Declaring one without a value, leaving one out of a struct literal, assigning `none`, and using a `?Ref[T]` unchecked are all compile errors today, and stay so.
- It can't outlive its value, because it is scoped to the value's owner.
- The value can't be freed while something reads it, because of the by-field rule (section 7).

Only a mistake in `unsafe` code can break this.

## 4. `SliceRef[T]`

`SliceRef[T]` is `MutView[T]` renamed. It is exclusive: it can't be copied, and the list can't be used while it exists. What it gains:

| New | Meaning |
|---|---|
| `&xs[a..b]` | a `SliceRef` of those elements. `xs[a..b]` stays the read-only slice |
| `part[a..b]`, `&part[a..b]` | a smaller read-only slice, or a smaller `SliceRef` |
| `part.copy_from(other)` | copies plain elements; panics if the lengths differ |
| `bytes.read_le[u32](at)`, `read_be`, `write_le`, `write_be` | numbers in a byte slice, bounds-checked |

The byte functions accept integers and floats only. Other plain types are unsafe to build from arbitrary bytes: `bool` and enums have invalid bit patterns, and a `Ref` is plain too. They come in little- and big-endian forms, so the byte order is always written down. The two read functions also work on `[u8]`.

`split_at_mut` and `chunks_mut` keep their names.

## 5. `scoped` means one thing

**`scoped` on a result means "borrowed from the source".** While the result is in use, the source can't be moved, replaced or changed.

| Result | Meaning |
|---|---|
| `fn(self) scoped R` | borrowed from `self`, which can still be read |
| `fn(&self) scoped R` | borrowed from `self`, which can't be used at all |
| `fn(users: [User]) scoped(users) R` | a free function names the parameter |
| `fn(a: T, b: T) scoped(a, b) R` | both are borrowed |
| `fn(n: Ref[Node]) ?Ref[Node]` | no word: nothing new is borrowed. The result is scoped to whatever `n` was |

The last row matters. This is how `view` works today, and `ref` doesn't:

```lowlight
bind Arena.alloc[T] = fn(self, value: own T) scoped Ref[T]   // borrows the arena
bind Node.up = fn(self) ?Ref[Node]: self.parent?             // passes on what it holds
bind leaf = fn(name: string, up: Ref[Node]) Node:
	Node[name: name.copy(), parent?: up, kids: []]
```

Today, a function like `leaf` is an error, because a function whose result contains a `ref` must take the arena too. If `Node.up` were marked `scoped`, calling it would lock the node until the end of the block. Leaving the word out by mistake is caught: "a value borrowed from `self` can't be returned without `scoped`".

`scoped` keeps two other positions, with the same idea:

- `f: scoped cl()`: the closure may borrow the caller's variables, and is only used during the call.
- `define View scoped struct [...]`: values of this type can hold something borrowed.

A method parameter `task: scoped own cl()` is a closure the receiver keeps. What it borrows stays borrowed until the receiver's block ends, and must be declared before the receiver. A free function names the keeper: `task: scoped(scope) own cl()`.

### How long a borrow lasts

| Result | Lasts until |
|---|---|
| A lent value with no name, `greet(dir.get_owner())` | the end of the statement |
| A lent value named by `if ... as`, `match` or `for` | the end of that construct |
| A lent value named by `let scoped` | the end of the block |
| A `Ref`, `SliceRef` or other scoped type | the end of the block |

The first two rows are new. Today every `scoped` result holds its source until the end of the block, so `println(dir.get_owner().name)` stops the next line from changing `dir`. Ending the loan early is safe because a lent value can't be stored anywhere (section 6).

## 6. Loans: lending a value from a function

A result `scoped T`, where `T` is an ordinary type, lends the value. It is what a parameter `x: T` already is, in the other direction.

```lowlight
define Directory struct [ owner: User, users: #[string: User], ]

bind Directory.get_owner = fn(self) scoped User: self.owner
bind Directory.find = fn(self, id: string) scoped ?User: self.users.at(id)

bind main = fn(): {
	let dir = load_directory()

	greet(dir.get_owner())                   // loan ends with the statement
	if(dir.find("ada") as u): greet(u)       // loan ends with the `if`
	dir.users.insert("cy", new_user("Cy"))   // fine

	let scoped boss = dir.get_owner()        // loan lasts until the block ends
	greet(boss)
	let mine = boss.copy()                   // an ordinary User
}
```

### 6.1 What you can do with a loan

Read it, call read-only methods on it, pass it wherever a parameter is `x: T`, compare it, print it, copy it, and lend part of it on (`scoped string: self.owner.name`).

You can't change it, move it, pass it as `own` or `&`, store it in a variable without `scoped`, a field or a collection, return it without `scoped`, or capture it in a closure that isn't `scoped`. A lent value of a plain type, such as an `int`, is copied in these places, as a field is.

### 6.2 `let scoped`

- `let` with a loan must be `let scoped`, and `let scoped` must have a loan. The compiler checks both.
- **Plain values are copied.** `let n = m.must_at(k)` gives an `int` of your own when `V` is `int`, just as `let n = dir.count` does, and `m` stays free. `let scoped n` still borrows it. `get` and `m[k]` still give copies of any value.
- It also works on a place: `let scoped boss = dir.owner` gives a read-only name to a field, which is an error today because it would move the field.
- A loan variable can't be reassigned.
- A `Ref[T]` or `SliceRef[T]` doesn't take the word. Its type already says it.

### 6.3 What a lending function may return

A place inside the source (`self.owner`, `self.items[i]`), another loan from the source, `none`, or an `if` or `match` that gives one of these. A value made inside the function is an error, since nothing would own it. In `unsafe` code, `*p` is a place, so a cell can lend its contents.

`scoped T` and `scoped ?T` are allowed. Lending a result type (`scoped Result[T]`) is left out for now.

### 6.4 What uses it

| Function | Today | After |
|---|---|---|
| `Lazy.get`, `OnceCell.get_or_init` | `scoped view[T]` | `scoped T` |
| `OnceCell.get` | `scoped ?view[T]` | `scoped ?T` |
| `process.keep(v)` | `view[T]` | `process.Kept[T]`, a small copyable handle that can go to any thread, with `get: fn(self) scoped T` |
| `Map`, `BTreeMap`, `Pool` | `with` and a closure, or a copy | also `at(k)`, `scoped ?V`, and `must_at(k)`, `scoped V` |

### 6.5 Messages

> `boss` is lent by `dir`, so it can't be changed. Use `boss.copy()` to get your own.
>
> `dir` can't be changed here: it is borrowed by `boss` until the end of the block.
>
> `dir.get_owner()` is lent, not given. Write `let scoped boss = ...` to borrow it, or `.copy()` it.

## 7. The by-field rule

Two references can point at the same value, and the compiler can't always tell:

```lowlight
for(k in a.kids): b.kids.clear()    // if a and b are the same node, the loop reads freed memory
```

**While a field is being read through a reference, nothing may change that same field on any value of that type through a reference.**

A field is "being read" during a `for` loop over it, an `if ... as` or `match` that binds part of it, a call that gets it as an argument, and for as long as a loan or `SliceRef` of it lasts. `a.kids.len()` is finished at once and holds nothing.

| While looping over `a.kids` | |
|---|---|
| `b.depth = 1` | fine, another field |
| `println(b.kids.len())` | fine, only reading |
| `b.kids.push(x)`, or `*b = other` | error |
| calling a function that does either, however deep | error |

### 7.1 The parts that are easy to get wrong

1. **Whole values.** Replacing a value changes all its fields. Reading a field also reads everything stored inside it by value: while looping over `a.items`, an `Item` can't have its `name` changed through a reference. What a field only refers to doesn't count, so a loop over `kids: [Ref[Node]]` doesn't stop `depth` from changing.
2. **Parameters count as references.** In a function that can also reach a `T` through a reference, a parameter `x: T`, `x: &T` or `self` may be that same value. This one must be rejected, because `x.add_all(x)` never ends:

   ```lowlight
   bind Node.add_all = fn(&self, other: Ref[Node]):
   	for(k in other.kids): self.kids.push(k)
   ```

3. **Arguments.** An argument that borrows a field through a reference is held for the whole call. `y.rename_parent(x.name)` is an error if `rename_parent` can change any `Node.name`. Two references to the same type can't fill two such parameters of one call when either is `&`: with `merge = fn(&self, from: Node)`, `a.merge(b)` is an error, because `a` and `b` may be the same node. A parameter of type `Ref[Node]` is fine, since point 2 covers it inside the function.
4. **Calls the compiler can't see through.** For an interface method, it assumes every type the program uses as that interface. For a closure value, it assumes every closure of that type.
5. **Every pointer type.** The rule applies to anything with the `Pointer` hook, not to the name `Ref`.

### 7.2 Getting around it

- Loop by index: `for(i in 0..a.kids.len()): { let k = a.kids[i] ... }`. Elements that are references are copied out, so nothing is held.
- Copy first: `for(k in a.kids.copy()): ...`.

### 7.3 How the compiler does it

For each function, compute which fields it changes through references and `&` parameters, including in the functions it calls. Repeat until nothing changes, since functions can be recursive. At each change and each call, compare that with what is being read. The compiler already has a whole-program analysis of this shape for closures that keep their parameters (`internal/sema/kept_params.go`).

There is no cost at run time.

## 8. `Arena`, `Scope` and your own structures

### 8.1 `pin` goes away

`Arena.alloc` becomes `fn(self, value: own T) scoped Ref[T]`. Allocating only needs to read the arena, so many references can exist at once. `reset`, moving and reassigning need more, so they are refused while a reference is in use. That is what `pin` did, and it closes LOW-743, because a method with a read-only `self` can't call `reset`.

- The state an arena changes while allocating moves into a `raw.Cell`. That is one more heap allocation per arena and one more memory read per `alloc`.
- A cell isn't `Shareable`, so two threads still can't allocate from one arena.
- `Scope.spawn`, `Scope.wait` and the `TryScope` versions take `self`. `spawn` keeps its closure (`scoped own cl(...)`, section 5).
- The compiler stops knowing the name `Arena`. Today it is special in the borrow checker, the closure re-entry check, compile-time evaluation and the language server.

### 8.2 An arena anyone can write

This works today with the old spellings, on both backends. The compiler refuses to let the arena move or a reference escape:

```lowlight
import "std/raw"

define Slot struct [ at: raw.Ptr[u8], destroy: fn(raw.Ptr[u8]), ]
define Region struct [ _slots: raw.Cell[[Slot]], ]

bind Region.add[T] = fn(self, value: own T) scoped Ref[T]: unsafe {
	let p = raw.alloc[T](1)
	p.write(own value)
	(*self._slots.get()).push(Slot[at: p.cast[u8](), destroy: fn(q: raw.Ptr[u8]): unsafe {
		let _ = q.cast[T]().read()
		raw.free(q)
	}])
	raw.ref_at(p)
}

bind Region.drop = fn(&self): unsafe {
	for(s in *self._slots.get()): { let destroy = s.destroy; destroy(s.at) }
}
```

### 8.3 Structures that keep references to themselves

A linked list wants to own an arena and also remember its first node. Storing that reference needs `unsafe` today. A field can name the field it is scoped to:

```lowlight
define Stack[T] struct [
	arena: Arena,
	head?: scoped(arena) ?Ref[_Node[T]],
]
```

1. The named field comes first in the same struct, and its type is marked `@unsafe_guarantee(Stable)`: what it hands out stays put when it moves. `Arena` is.
2. Methods may store references from `self.arena` in `head?`, and nothing else that is scoped.
3. `arena` can't be reset, replaced or moved out on its own. Replace the whole struct.
4. Read from outside, `s.head?` is scoped to `s`.

This is the least certain part, so it comes last and can be dropped without affecting the rest.

As built, it has these limits:

- What is in `arena` can't refer to anything outside it, not only what is in `head?`. Otherwise a reference read from `head?` would be scoped to more than `s`. So a `Stack[Ref[User]]` can be made, but calling `push` on it is an error, and the same goes for closures that may hold a borrow.
- A `Stable` type can't be Plain or have public fields, since those move with it.
- `head?` can be set directly only where the compiler can tell which struct it belongs to. For an element of a list, or a struct behind a `Ref`, call a method.

## 9. Changing `Pool` elements in place

```lowlight
pool[h].name = "b"                          // panics if h was freed
if(pool.ref(h) as n): n.name = "b"          // does nothing if h was freed
if(pool.at(h) as n): println(n.name)        // reads without copying
```

- `ref: fn(&self, h: Handle[T]) scoped ?Ref[T]`, and `must_ref` without the `?`.
- `pool[h]` becomes a place, like `xs[i]` on a list: reading uses `must_at` and changing uses `must_ref`. An unnamed `pool[h]` borrows the pool for one statement.
- The compiler gets this from a prelude interface, `PlaceIndexable[K, T]`, so user types can do the same.
- The normal borrow rules cover it: `for(k in pool[a].kids): pool[k].depth = 1` is an error, because the pool is being read.

`Map` and `BTreeMap` get `at`, `must_at`, `ref` and `must_ref`, but `m[k]` keeps giving a copy. Changing that would break working code, so it is a separate decision. `with`, `with_mut` and `update` stay for now.

## 10. `std/raw`

Nothing in it can be used without `import "std/raw"`. Unsafe operations still need `unsafe`.

| File | Contents (today's name) |
|---|---|
| `ptr.ll` | `Ptr[T]` (`ptr[T]`) with `add`, `cast[U]`, `addr`, `is_null`, `read`, `write`, `*p`, `p[i]`; `null[T]()`; `addr_of(x)`; `ref_at(p)` (`ref_from_ptr`) |
| `memory.ll` | `alloc[T](n)`, `alloc_uninit[T](n)`, `realloc(p, n)`, `free(p)`, `copy_bytes`, `zero_bytes`, `fill_bytes` |
| `buffer.ll` | `Buffer[T]`, new: `new(n)`, `cap`, `ptr`, `resize(n)`. Frees its memory when it is dropped, but not the values in it |
| `cell.ll` | `Cell[T]` (`RawCell[T]`) |
| `sync.ll` | `Lock` (`RawLock`), `Condvar`, `ThreadLocal[T]`, `Parker` and `WaitList` (from `std/sync`) |
| `atomic.ll` | the `atomic_*` functions, same names |
| `c.ll` | `c_str(s)` (`s.c_str()`), `string_at(p)` (`str_from_cstr`), `string_from(p, n)` (`str_from_raw`), `strlen(p)` (`raw_strlen`), `compare_bytes` (`raw_memcmp`), `fn_at` (`fn_from_ptr`), `syscall` |

- `p.read()` moves the value out. `p.write(v)` fills an empty slot and destroys nothing.
- `*p = v` and `p[i] = v` are ordinary assignments that destroy the old value. Today only `p[i] = v` does (LOW-746), so every `*p = v` in std must be checked and most become `p.write(v)`.
- `view_from_ptr` goes away: a lending function returns `*p`.
- Staying outside: `unsafe`, `extern`, `extern fn`, `type.size_of` and its relatives, and the `Ordering` enum. A C declaration can take `x: &T` without importing anything. That works today, and the specification will say so.
- Old names are removed, not deprecated, since there has been no release.

**Where it sits.** `std/core` is imported into every file and is itself built on raw memory, so an ordinary `std/raw` package would be an import cycle, which is an error. The two are therefore compiled as one unit: `core` uses the raw names directly, the raw files may use prelude types such as `string`, and everyone else sees the raw names only after importing them. This is the one special case in the package loader. `Ptr[T]` itself stays built into the compiler; only its name moves.

`std/raw` may not import any other package, which changes two types:

- `Condvar` waits on a `raw.Lock` and takes nanoseconds. Today it takes a pointer to a `sync.Mutex` and a `time.Duration`, which live above it. Safe code uses `lock ... when(cond)`, which doesn't change.
- `ThreadLocal` gets its ids from the raw atomics instead of `sync.Atomic`.

**Pointers in public functions.** 22 public std functions take or return a pointer today:

- 3 are the lock hooks `acquire` (on `Mutex` and `RwLock`) and `acquire_shared`. They stay, as `target` does for `Pointer`.
- 10 move into `std/raw` with the types and helpers above.
- 9 change: `net.raw_send_all`, `raw_send_all_timeout` and `raw_recv` take byte slices; `string.push_bytes` and `MutView.as_ptr` move behind `std/raw`; `add_waiter` and `remove_waiter` on `Receiver` and `CancelToken` take a `Parker` handle.

## 11. What was considered

**Merging `ref` and `view`**

| Approach | Why not |
|---|---|
| **Functions lend values; `Ref` is always changeable** | *chosen by the author* |
| `ref[T]` to read, `ref[&T]` to change | clutters every arena type; the author found it unsatisfying |
| `ref[const T]` for the rare read-only case | still two kinds of reference; the fallback if loans don't work out |
| A `Frozen[T]` wrapper on the value | the wrapper spreads through signatures |
| The compiler tracks where each reference came from | signatures don't say, and errors appear far from the cause |
| Reading only inside a block, like `lock` | more nesting, and the wrong word |
| Changing only through the arena, `arena[n].x = 1` | `&x` has no arena to go through. Chosen for `Pool` |

**Keeping references safe**

| Approach | Why not |
|---|---|
| **Compile-time, by field** | *chosen by the author* |
| Compile-time, by type | stops a tree walk from setting `depth` while looping over `kids` |
| A borrow counter in each value | costs time, and mistakes only show up when the program runs |
| Checked pointers that can be freed by hand | the same; `Pool` covers this need |

**Marking a loan**

| Approach | Why not |
|---|---|
| **`let scoped x = ...`** | *chosen by the author* |
| A suffix, `boss~` | `?` and `!` follow the type and a loan doesn't change it; every read-only parameter would need it |
| No mark | nothing on the line says that the source is now locked |

## 12. Order of work

Each step leaves the test suite passing and updates the specification for what it changes.

**Step 0: throwaway prototypes.** Four ideas are unproven, and each has a question to answer before the real work starts:

| Prototype | Question | If the answer is no |
|---|---|---|
| By-field rule | Do std, the examples and the test programs still compile, and are all the programs in LOW-715 rejected? | Bring the author the rejected programs before going on |
| Loans that end early | Does the section 6 example behave as written on both backends, with no leak or double free? | Fall back to `ref[const T]` |
| The `Pointer` hook | Can `Ref` be written in std and give the same machine code as the built-in `ref` in a release build? | Keep `Ref` built in, with the hook for other types |
| Arena state in a cell | Is `alloc` at most 5% slower in a benchmark that builds and walks a large tree? | Bring the author the numbers. Storing cells inline (LOW-478) is the likely answer |

There is no arena benchmark yet, so the last one starts by adding it.

**Then:**

1. `std/raw`. Mostly mechanical and independent of the rest. It is also the largest change: about 650 lines of std and examples use the pointer functions, 370 name `ptr[...]`, and 300 allocate or copy raw memory.
2. `Ref[T]` in std with the hook, using `view`'s rules for passing references through functions. Fixes LOW-749.
3. The by-field rule. Fixes LOW-715.
4. Loans and `let scoped`. `view` goes away.
5. `Arena`, `Scope` and `TryScope` without `pin`. `pin` goes away. Fixes LOW-743.
6. `&x` in a variable, and `SliceRef` with its new methods.
7. `Pool` in place, and `at` and `ref` on the maps.
8. Fields scoped to another field (section 8.3).
9. Editors, website, and the wording of the specification and the error messages.

Step 6 must come after step 3: more references without the by-field rule would widen LOW-715.

`std/json/json.ll` and the hand-written files in `std/collections` are not touched. None of them uses anything that changes.

LOW-715, LOW-743 and LOW-749 belong to the audit epic (LOW-588), which stays off `main` until the author approves LOW-597. This work contains their fixes, so it stays on its own branch until then, unless the author says otherwise.

## 13. How we know it's right

- **Soundness:** every program in LOW-715 and LOW-743, plus one for each row and numbered point in section 7, is a test that must be rejected. The accepted versions run under AddressSanitizer on both backends.
- **Loans:** a test for every item in 6.1, both lists, and for every row of the "how long a borrow lasts" table.
- **An outside arena:** the arena in 8.2 lives in `tests/`, not in std, and passes the same tests as `Arena`.
- **Nothing special-cased:** the compiler contains no check for the names `Arena`, `Ref` or `SliceRef`, apart from what `&x` and `&xs[a..b]` create.
- **Words:** `pin`, `view[T]`, "anchor", "pinned" and "tethered" don't appear in the specification or in any error message.
- **Speed:** the existing benchmarks don't get slower, and the arena benchmark stays within 5%.

## 14. Limits and risks

- **Correct programs are rejected** when two values of one type really are different. Section 7.2 has the ways around it.
- **Changing a function's body can break its callers**, if it starts changing a field somebody holds. That is fine inside one repository, but a compatibility risk for published packages. It is the same question as LOW-662, and this rule makes that decision more pressing.
- **`let x = f()` no longer always means you own `x`** for the reader of a signature, but forgetting `scoped` is a compile error, so it can't go unnoticed.
- **Taking `&x` locks `x` until the block ends**, even after the last use of the reference. An inner block ends it sooner.
- **Loans rely on cells living on the heap**, because a loan may be a bitwise copy of the value. LOW-478 (inline cells) has to keep this in mind.

## 15. Choices

I made these while writing this document. The author went through them on 2026-12-24.

1. **`Arena.alloc` keeps the word `scoped`.** Kept, with a better hint for a missing one (LOW-895). I had suggested dropping it from methods that return a `Ref`. But then `Node.up`, which only passes on a reference it holds, couldn't be told apart from `alloc`, and every call to it would lock the node.
2. **Changing a pool element is `pool.ref(h)`, not `pool.at(h)`.** Kept. `at` lends for reading, as on `Map`.
3. **Reading numbers from bytes is `read_le` and `read_be`, for integers and floats only.** Kept. I had written `bytes.read[u32](at)` for all plain types, which isn't safe.
4. **`raw.ref_at` has one form.** Kept. The read-only one isn't needed now that functions lend.
5. **`raw.Condvar` works with `raw.Lock`, not with a `Mutex`,** and `std/raw` is compiled together with `std/core`. Kept. The approved layout would otherwise be an import cycle.
6. **A reference goes through to its value wherever a `T` is needed.** Changed (LOW-896). `*r` was needed for `n + 1` and `let q: int = n` too; now it is only written where the reference would fit as well. It needs no `unsafe`.
7. **Names:** `Pointer` and `target` for the hook, `PlaceIndexable` for `pool[h]` (it was `Places`, LOW-900), `Stable`, `process.Kept`, `at` / `must_at`, `ref` / `must_ref`.
8. **A lent value of a plain type is copied** without `let scoped`. Changed (LOW-901): it was needed even for a lent `int`.
9. **References can be set elements and map keys**, compared by address. Kept. `a == b` on two references also compares the addresses, and `*a == *b` the values.
10. **5%** was the slowdown I'd accept for `Arena.alloc` before asking, and it stayed below that ([section 18](#18-measured)). What did get slower is compiling: `lowlight check` takes 5 to 10 ms longer on a small program, and a build 2 to 5%. Accepted; making it faster is LOW-902.

## 16. Left to the builder

Whether a loan is passed as a copy or an address; how the by-field summaries are stored and reported; exact error wording beyond section 6.5; whether a `Ref` argument can release its source before the block ends when it clearly can't have been stored.

## 17. As built

The implementation follows the sections above, except for what is listed here. Section 8.3 has the limits of sibling-scoped fields.

**Less strict than designed**

- **3.2, point 2.** `f(&p)` and `f(&xs[a..b])` borrow only for the call when `f` can't keep the reference. More generally, a borrow by a result that isn't kept ends with the statement, or with the `if`, `match` or `for` that uses it.
- **7.** A `&` binding (`for(&x in a.items)`) or a reference to an element only stops the field from being replaced, added to or removed from. What is in its elements can still change.
- An `if`, `match` or loop over something behind a reference doesn't lock the variable that holds the reference, so `for(k in m.kids): m = k` works.
- A function can return a reference to a binding of its loop, `if` or `match`, if that is part of a parameter that the result is scoped to.
- **6.3.** Constants and literals can be lent too. Result types can be lent, but not unwrapped while they are.
- **5.** `scoped(self, other)` also works on methods, interface methods, closures and function types. A function type has to name its parameters for that, and the sources are part of the type.

**Stricter than designed**

- A reference made from something that was itself reached through a reference can't leave its block. A plain field path is the exception: `&n.name` lasts as long as `n`.
- `a ?? b` with a lent value needs `let scoped`, or a result that lends. With a plain value it gives a new one and works anywhere.
- `unpack` and a loop's value can't be lent. `let _ = lent()` is an error.
- `Ref[?T]` can't be made: check the optional first and refer to what is in it.
- **7.** While a `scoped` result of a `&self` method that isn't a plain reference is in use, such as a `SliceRef`, nothing else may even read that field through a reference.
- **Between arenas.** A reference to something in a shorter-lived arena can't be stored behind a reference into a longer-lived one, in whatever way the place is reached (LOW-772). `b.reset()` is refused if something in `a` referred to `b`, even after `a.reset()`.
- **7.1, point 4.** A function value that can't be traced counts as every function and closure of its type. Methods that the compiler calls by itself, such as `to_string` for `"${x}"`, `eq` for `==` and `hash` for a map key, count like written calls (LOW-794, LOW-796).
- **`drop` methods.** A `drop` that follows a reference must run before what it refers to is destroyed. That is checked for variables, fields, and arenas that move or are shared (LOW-773, LOW-784, LOW-785).
- **7.1, what a `drop` changes** counts wherever a value is destroyed: also for literals and other temporaries, `own` parameters, replaced values, and what closures own. A temporary in the header of an `if`, `match` or `for` counts as destroyed before the body, although it may live longer (LOW-809).
- **7.1, closures.** A closure that changes a captured `&` parameter can't be called with something that overlaps it. A function records what it calls its closure parameters with, and the caller, who knows both, checks it (LOW-812).
- A `match` borrows its subjects until an arm is found, so a later subject or a pattern can't change them (LOW-810).
- `a ?? b` where `a` is a lent `result` is an error, since the failure belongs to someone else (LOW-807).
- **Arenas and threads.** An arena that can hold a value which only its own thread may destroy (one with a `drop` whose type isn't `Sendable`) can't go to another thread. `Arena` stays `Sendable`, and `alloc` still takes any type; the error is where the arena leaves (LOW-857, LOW-833). `main` allows this.
- An assignment runs its right side before its target. A target that uses what the right side moves or borrows is an error (LOW-838, LOW-839).
- `let scoped _ = ...` is an error (LOW-822).
- `target` of a pointer type, the hooks of a lock, and the unsafe methods of `std/raw` can't be reached through an interface (LOW-814).

**Different**

- `Ref[T]`'s equality method is `eq`, as on every other type, not `equals`.
- `SliceRef[T]` is an ordinary std struct, but indexing and slicing it is built into the compiler (`@lang("slice_ref")`), as for `List[T]`.
- **9.** A type has `PlaceIndexable` by having its methods. One that also has `insert`, such as a map, keeps copying for `x[k]`. If its `must_get` lends, `x[k]` is an error that suggests `must_at` and `must_ref`.
- **Methods the compiler calls by itself**, such as `to_string`, `copy`, `eq`, `cmp`, `hash` and `must_get`, are used only if they have the signature of the interface in std. Any other method with such a name is an ordinary one (LOW-836).
- **Copies in generic code.** Where a type parameter stands for a `Ref[X]`, `v.copy()` copies the reference. Written on a `Ref[X]` itself, `r.copy()` copies the `X`. `[Ref[Node]].get` needs the first.
- **The fields of lists, arrays, sets and maps** are private to std: `xs.len()`, not `xs.len`. Safe code could change `len` and read past the end (LOW-832).
- **10.** Every function of `std/raw` that takes a pointer needs `unsafe`. New there: `raw.from_addr`, `raw.fn_addr`, `raw.push_bytes`, `raw.drop_thread_locals` and `Parker.handle`. `raw.Lock.lock` and `unlock`, and `raw.Condvar.wait` and `wait_timeout`, need `unsafe` too.
- **12.** The hand-written files of `std/collections` and `std/json/json.ll` are untouched, as planned. `deque.ll` and `btree_map.ll` in the same directory, which the author didn't write, changed: the first uses `raw.Ptr[T]`, and the second has `at`, `must_at`, `ref` and `must_ref`.
- `x[i] op= f()` now runs `f()` before it takes the address of `x[i]` (LOW-782). It wrote to freed memory if `f` changed `x`.
- `sync.Atomic[raw.Ptr[T]]` can be shared between threads, like every other atomic (LOW-834).
- A pointer type that isn't `scoped`, such as a reference-counted `Rc[T]`, owns what it points at. What is made from it is scoped to it.

## 18. Measured

Branch `references` against `main`, on an Apple M1 Pro, 2026-12-23. Best of 3 to 20 runs, `--release`. Measured again after the fixes of the audit ([references-audit.md](references-audit.md)), except for the three rows marked with *.

| Program | LLVM | C11 |
|---|---|---|
| `benchmarks/lowlight/fib.ll` | 0.0% | 0.0% |
| `benchmarks/lowlight/mandelbrot.ll` | 0.0% | 0.0% |
| `benchmarks/lowlight/matmul.ll` | +0.4% | +0.1% |
| `benchmarks/lowlight/sieve.ll` | +0.1% | -0.2% |
| `benchmarks/lowlight/arena.ll` | -1.0% | +0.8% |
| `Arena.alloc` in a loop, own arena (CPU cycles)* | +0.1% | -4.2% |
| `Arena.alloc` in a loop, arena as a parameter (CPU cycles)* | +0.5% | +0.4% |
| 100 trees in one arena (CPU cycles)* | -2.0% | -1.2% |

Everything is within the 5% of section 13; differences below about 3% are noise.

`lowlight check` takes longer, which section 13 doesn't mention:

| Program | Instructions | CPU cycles |
|---|---|---|
| `examples/hello.ll` | +14.6% | +13.0% |
| `examples/arena_graph.ll` | +23.4% | +26.3% |
| `examples/generics_and_pool.ll` | +17.3% | +15.3% |
| `std/collections/btree_map.ll` | +21.8% | +20.2% |
| `std/http/http.ll` | +11.6% | +12.3% |

About 15% is there even for an empty program, because `std/core` and `std/raw`, which every program loads, are about 880 lines longer together. The rest is the by-field rule and the links between arenas, which only programs with references pay for.
