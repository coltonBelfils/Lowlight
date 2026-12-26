// std/core/arena — [`Arena`], the region allocator behind most `Ref[T]`s.
//
// The compiler knows nothing about `Arena`. `alloc` has a `scoped` result, and the general rules (§7.6)
// keep every `Ref[T]` from outliving its arena.

// One block of an arena's memory.
define _ArenaChunk struct [
	data: Ptr[u8],
	cap: int,
]

// A value in an arena that has a destructor: where it is, and the function that drops it, given this. No
// other function has such a parameter, so the compiler knows which destructors that one runs.
define _ArenaDrop struct [
	at: Ptr[u8],
	run: fn(Ptr[_ArenaDrop]),
]

// A region allocator: [`Arena.alloc`] moves a value into the arena and returns a `Ref[T]` to it,
// and the arena frees everything at once when it is dropped or [`Arena.reset`]. The checker
// guarantees no `Ref[T]` outlives its arena.
//
// An arena can go to another thread, unless it may hold a value that only its own thread can destroy: one
// with a `drop` whose type isn't `Sendable`.
//
// Values with a destructor are dropped newest first. Memory comes in chunks, each twice the size
// of the last; the first isn't allocated until the first `alloc`.
//
// # Example
// ```lowlight
// let arena = Arena.new()
// let node = arena.alloc(Node[value: 1, next: none])
// println(node.value)
// ```
@unsafe_guarantee(Sendable, Stable)
define Arena struct [
	// In a cell, because `alloc` takes a read-only `self`: it changes nothing that a `Ref[T]` can see.
	_state: Cell[_ArenaState],
]

define _ArenaState struct [
	// Chunks, oldest first. Allocations come from the last one.
	chunks: [_ArenaChunk],
	// Addresses in the last chunk: its start, the next free byte, and its end (all `0` before the
	// first chunk).
	start: u64,
	next: u64,
	end: u64,
	// Bytes handed out from the chunks before the last one.
	done: int,
	// Values to drop, in allocation order.
	drops: [_ArenaDrop],
	// The size of the first chunk.
	first_cap: int,
]

// Constructs an empty [`Arena`]; its first chunk will hold 4096 bytes.
bind Arena.new = fn() Arena: Arena.with_capacity(4096)

// Constructs an empty [`Arena`] whose first chunk will hold `bytes` bytes (at least 256).
bind Arena.with_capacity = fn(bytes: int) Arena: Arena[
	_state: Cell[_ArenaState].new(_ArenaState[
		chunks: [],
		start: 0,
		next: 0,
		end: 0,
		done: 0,
		drops: [],
		first_cap: max(bytes, 256),
	]),
]

// Returns `size` bytes aligned to `align` (a power of two), starting a new chunk if they don't
// fit in the current one.
@inline
bind _ArenaState.bump = fn(&self, size: int, align: int) Ptr[u8]: {
	let low = u64(align - 1)
	let at = self.next + low & ~low
	if(at + u64(size) > self.end): {
		self.new_chunk(size + align)
		at = self.next + low & ~low
	}
	self.next = at + u64(size)
	unsafe from_addr[u8](at)
}

// Starts a chunk with room for at least `need` bytes: twice the last chunk's size, or the first
// chunk's size.
@noinline
bind _ArenaState.new_chunk = fn(&self, need: int): {
	let n = self.chunks.len()
	let cap = max(if(n > 0): self.chunks[n - 1].cap * 2 else: self.first_cap, need * 2)
	let data = unsafe alloc_uninit[u8](cap)
	self.chunks.push(_ArenaChunk[data: data, cap: cap])
	self.done += int(self.next - self.start)
	self.start = unsafe data.addr()
	self.next = self.start
	self.end = self.start + u64(cap)
}

// Moves `value` into the arena and returns a reference to it, valid as long as the arena (and
// until [`Arena.reset`]).
bind Arena.alloc[T] = fn(self, value: own T) scoped Ref[T]: unsafe {
	let state = self._state.get()
	let at = (*state).bump(max(type.size_of[T](), 1), max(type.align_of[T](), 1))
	at.cast[T]().write(own value)
	if(not type.is_plain[T]()):
		(*state).drops.push(_ArenaDrop[
			at: at,
			run: fn(d: Ptr[_ArenaDrop]): unsafe {
				let _ = (*d).at.cast[T]().read()
			},
		])
	Ref[T][_at: at.cast[T]()]
}

// Drops the values that have destructors, newest first, including any that those destructors put in the
// arena.
bind _ArenaState.run_drops = fn(&self): {
	while(true): {
		let d = self.drops.pop() ?? while <-
		let run = d.run
		run(unsafe addr_of(d))
	}
}

// Drops everything in the arena and makes its memory available again, keeping the largest chunk
// for reuse.
//
//! This and `drop` are inlined, and only pass the state on. That way the optimizer sees that nothing else
//! points to the state, and keeps `next` in a register between two `alloc`s in a loop.
@inline
bind Arena.reset = fn(&self): unsafe (*self._state.get()).reset()

@noinline
bind _ArenaState.reset = fn(&self): {
	self.run_drops()
	let n = self.chunks.len()
	if(n == 0): func <-
	for(i in 0..n - 1): unsafe free(self.chunks[i].data)
	let last = self.chunks[n - 1]
	self.chunks.clear()
	self.chunks.push(last)
	self.start = unsafe last.data.addr()
	self.next = self.start
	self.end = self.start + u64(last.cap)
	self.done = 0
}

// Returns the number of bytes handed out since the arena was created or last reset, including
// alignment padding.
bind Arena.bytes_used = fn(self) int: unsafe {
	let state = self._state.get()
	(*state).done + int((*state).next - (*state).start)
}

// Drops everything in the arena and frees its memory.
@inline
bind Arena.drop = fn(&self): unsafe (*self._state.get()).free_all()

@noinline
bind _ArenaState.free_all = fn(&self): {
	self.run_drops()
	for(ch in self.chunks): unsafe free(ch.data)
	self.chunks.clear()
}

@test("Arena allocates, drops values newest first, and resets")
bind test_arena = fn(): {
	let a = Arena.new()
	assert(a.bytes_used() == 0, "a new arena has used nothing")
	{
		let x = a.alloc(_ArenaTestBox[n: 41])
		let s = a.alloc("hello" + " arena")
		assert(x.n + 1 == 42 and s.len() == 11, "refs read their values")
		assert(a.bytes_used() >= 24, "bytes_used counts allocations")
	}
	a.reset()
	assert(a.bytes_used() == 0, "reset frees everything")
	{
		// Many allocations span several chunks.
		let total = 0
		for(i in 0..5000): {
			let r = a.alloc(_ArenaTestBox[n: i])
			total += r.n
		}
		assert(total == 12497500, "values survive chunk growth")
	}
	let small = Arena.with_capacity(16)
	{
		let words: [string] = []
		for(i in 0..100): {
			let w = small.alloc("w$i")
			words.push(w.copy())
		}
		assert(words.len() == 100 and words[99] == "w99", "resource values in many chunks")
	}
}

@test_only
define _ArenaTestBox struct [
	n: int
]
