---
title: "Memory: arenas and pools"
nav: Memory, arenas, and pools
summary: Building graphs, trees, and other shared structures without a garbage collector.
order: 14
group: Core ideas
---

# Memory: arenas and pools

Ownership gives every value exactly one owner. That fits most data: a list owns its elements, a struct owns its fields. Some structures don't fit that shape: a graph where nodes point at each other, a tree whose children point to their parents, a cache shared by many parts of a program. For these, Lowlight has two tools.

| | `Arena` and `Ref[T]` | `Pool[T]` and `Handle[T]` |
|---|---|---|
| Lifetime | everything is freed together | each value is freed individually |
| Access | direct, like a pointer | a lookup through a handle |
| Stale access | impossible: checked at compile time | detected at run time (`get` returns `none`) |
| Best for | data built in a phase and discarded together: parse trees, graphs, per-request data | long-lived collections of objects that come and go: entities, connections, nodes in an editor |

## Arenas

An `Arena` owns many values. `arena.alloc(v)` moves `v` into the arena and returns a `Ref[T]`, a plain, copyable reference used like the value itself:

```lowlight
define Node struct [
	name: string,
	edges: [Ref[Node]],
]

bind link = fn(from: Ref[Node], to: Ref[Node]): from.edges.push(to)

bind main = fn(): {
	let arena = Arena.new()
	let a = arena.alloc(Node[name: "a", edges: []])
	let b = arena.alloc(Node[name: "b", edges: []])
	link(a, b)
	link(b, a)               // a cycle: fine in an arena
	for(n in a.edges): println("${a.name} -> ${n.name}")
	for(n in b.edges): println("${b.name} -> ${n.name}")
}
```

```output
a -> b
b -> a
```

`link` changes the node that `from` refers to, although `from` is a read-only parameter: read-only means that `from` can't be made to refer to another node. A reference stands for its value wherever that is what's needed: `count + 1`, `count += 1`, `if(done)`, `let n: int = count`. Where the reference itself would fit too, write `*` for the value: `let n = *count` copies the number, `*count = 5` replaces it. Two references are equal (`a == b`) if they refer to the same value.

When the arena is destroyed (or `reset()`), every value in it is destroyed, in reverse order of allocation. Allocation is a pointer bump, so arenas are also the fastest way to create many small values.

### How references stay valid

A `Ref[T]` must never outlive its arena. The word `scoped` in a signature is all the compiler needs for that. `alloc` is declared `fn(self, value: own T) scoped Ref[T]`: the result is borrowed from the arena, so it is **scoped to** it.

1. While a reference may be in use, its arena is borrowed by it. You can keep allocating, which only reads the arena, but you can't reset, reassign, or move it.
2. A reference can't leave the block its arena was declared in: it can't be returned or stored in something that lives longer.
3. A function can take references, store them in its result, and return them without any extra word: `fn(up: Ref[Node]) Node`. A function that allocates in an arena it was given names the arena in its result, because the caller owns it:

```lowlight fragment
bind Node.make = fn(arena: Arena, name: string) scoped(arena) Ref[Node]:
	arena.alloc(Node[name: name.copy(), edges: []])
```

You can also refer to a variable of your own. `&place` makes a `Ref[T]` to it, to one of its fields, or to an element of a list. Until the end of the block, that place can only be used through the reference:

```lowlight
define Pos struct [x: int, y: int]
define Ship struct [name: string, pos: Pos]

bind main = fn(): {
	let ship = Ship[name: "Argo", pos: Pos[x: 0, y: 0]]
	{
		let p = &ship.pos
		p.x = 3
		p.y = 4
	}
	println("${ship.name} is at ${ship.pos.x}, ${ship.pos.y}")
}
```

```output
Argo is at 3, 4
```

`&xs[a..b]` refers to part of a list. It is a `SliceRef[T]`, which can be changed like a list but not grow. A function that only works on it borrows the list for the call:

```lowlight
import "std/sort"

bind fill = fn(part: &SliceRef[int], value: int): for(&x in part): x = value

bind main = fn(): {
	let xs = [5, 4, 3, 2, 1, 0]
	fill(&xs[..2], 9)
	(&xs[2..]).sort()
	for(&x in &xs[4..]): x *= 10
	println("$xs")
}
```

```output
[9, 9, 0, 1, 20, 30]
```

Nothing here is special to `Arena`, which is ordinary Lowlight code. Any method of your own with a `scoped` result follows the same rules.

### Two references to one value

Two references can lead to the same value, and the compiler can't always tell. So there is one more rule: **while a field is being read through a reference, nothing may change that field through a reference**, on any value of the type.

```lowlight fragment
bind adopt = fn(a: Ref[Node], b: Ref[Node]): {
	for(n in a.edges): b.edges.push(n)     // error: `a` and `b` may be the same node
	for(n in a.edges): b.name = "x"        // fine: another field
	for(n in a.edges): println(b.edges.len())   // fine: only reading
}
```

The rule also counts what the functions you call do. To get around it, loop over a copy of the list, which only copies the references: `for(n in a.edges.copy()): b.edges.push(n)`. Or loop by index, `for(i in 0..a.edges.len())`.

### An arena inside a struct

A data structure can own an arena and keep references into it. Say which field they come from:

```lowlight
define Node struct [
	value: int,
	next?: ?Ref[Node],
]

define Stack struct [
	arena: Arena,
	head?: scoped(arena) ?Ref[Node],
]

bind Stack.push = fn(&self, value: int): {
	self.head? = self.arena.alloc(Node[value: value, next?: self.head?])
}

bind main = fn(): {
	let s = Stack[arena: Arena.new(), head?: none]
	s.push(1)
	s.push(2)
	let t = own s            // moves like any other value
	if(t.head? as n): println(n.value)
}
```

The compiler checks that `head?` and the nodes only ever refer to something in that arena. The arena can't be reset or replaced on its own, so to clear the stack, replace all of it.

### Phases

Use nested blocks to delimit phases. After the block that allocated, no reference is left, and the arena can be reset for the next phase.

## Pools

`std/pool` provides `Pool[T]`, a slot array whose values are addressed by **generational handles**. A handle records both a slot and that slot's generation, so a handle to a freed value never accidentally reaches a new value that reused the slot:

```lowlight
import "std/pool"

// `players.get` returns a copy.
@derive(Copyable)
define Player struct [
	name: string,
	score: int,
]

bind main = fn(): {
	let players = pool.Pool[Player].new()
	let ada = players.alloc(Player[name: "Ada", score: 0])
	let bob = players.alloc(Player[name: "Bob", score: 0])
	players[ada].score += 10
	if(players.ref(bob) as p): p.score = 1
	println(players[ada].score)
	players.free(bob)
	println(players.has(bob))
	let cy = players.alloc(Player[name: "Cy", score: 3])   // may reuse Bob's slot
	println(players.get(bob)?.name ?? "stale handle")
	println(players.len())
}
```

```output
10
false
stale handle
2
```

`players[ada]` is the value itself, like an element of a list, and panics if the handle is stale. When it may be, use the methods that give `none` instead:

| | copies the value | reads it in place | changes it in place |
|---|---|---|---|
| panics | `must_get(h)` | `pool[h]` | `pool[h]` |
| gives `none` | `get(h)` | `if(pool.at(h) as v): ...` | `if(pool.ref(h) as v): ...` |

`Map` and `BTreeMap` have `at` and `ref` too, and `must_at` and `must_ref`, which panic. There, `m[k]` is a copy.

Handles are plain values: store them in other structs, put them in maps, copy them freely. That makes pools a good fit for structures with back-references, such as a tree whose nodes store their parent's handle.

## Choosing

- **Most data needs neither.** Lists, maps, and structs that own their parts cover the majority of programs.
- **Building something in one go and throwing it away together?** Use an arena.
- **Objects created and destroyed independently, referenced from many places?** Use a pool.
- **Truly manual control?** `unsafe` and raw pointers are available; see [Unsafe code and C](unsafe-ffi.html).
