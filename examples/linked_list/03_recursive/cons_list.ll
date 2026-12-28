// cons_list — Pure, recursive value-owned singly linked list (`ConsList[T]`).
//
// Zero `unsafe` and zero imports. Every method is `const`, so [`ConsList`] works both at runtime
// and inside `comptime` expressions. The compiler automatically boxes recursive `?_Node[T]` fields.
//
// Because Lowlight's lexical borrow checker forbids advancing an outer `Ref` to a field borrowed
// inside a loop iteration, all traversals use clean recursion over `_Node` methods — the natural
// idiom for recursive owned algebraic data structures.
//
// # Trade-offs
// - **Supports `Collectable`:** an all-zero [`ConsList`] is a valid empty list. Use
//   [`ConsList.at`]/[`ConsList.must_at`] to lend without copying, and [`ConsList.update`] /
//   [`ConsList.each_mut`] to mutate elements in place (recursive `if(&self.next? as next)` binds
//   a local borrow that cannot return a `Ref[T]` past its `if` branch).
// - **Ownership-first head API (`cons`, `into_head`, `into_tail`):** moving `own self._head?`
//   supports non-`Copyable` resources in O(1) without copying. Mutating `&self` cannot move a
//   single field out without replacing it first (see `LOW-259`), so the consuming methods take
//   `own self` instead.
// - **Recursive depth (`LOW-718`):** both traversal and dropping `?_Node[T]` currently consume one
//   stack frame per node. Use `SlabList`, `PoolList`, `RawLinkedList`, or `UnrolledList` for very
//   long chains.

define _Node[T] struct [
	value: T,
	next?: ?_Node[T],
]

// Extracts the stored value by moving out of an owned node.
const _Node[T].into_value = fn(own self) T: own self.value

// Extracts the tail optional by moving out of an owned node.
const _Node[T].into_next = fn(own self) ?_Node[T]: own self.next?

const _Node[T].push_back = fn(&self, item: own T) void:
	if(&self.next? as next): next.push_back(own item)
	else: self.next? = _Node[T][value: own item, next?: none]

const _Node[T].pop_back_child = fn(&self) ?T: {
	bind is_penult = if(&self.next? as next): next.next? == none else: func <- none
	if(is_penult): {
		bind popped? = if(self.next? as last): last.value.copy() else: none
		self.next? = none
		func <- popped?
	}
	if(&self.next? as next): next.pop_back_child() else: none
}

const _Node[T].at = fn(self, idx: int) scoped ?T: {
	if(idx == 0): func <- self.value
	if(self.next? as next): next.at(idx - 1) else: none
}

const _Node[T].update = fn(&self, idx: int, f: scoped cl(&T)) bool: {
	if(idx == 0): {
		f(&self.value)
		func <- true
	}
	if(&self.next? as next): next.update(idx - 1, f) else: false
}

const _Node[T].each = fn(self, f: scoped cl(T)) void: {
	f(self.value)
	if(self.next? as next): next.each(f)
}

const _Node[T].each_mut = fn(&self, f: scoped cl(&T)) void: {
	f(&self.value)
	if(&self.next? as next): next.each_mut(f)
}

const _Node[T].contains = fn(self, item: T) bool: {
	if(self.value == item): func <- true
	if(self.next? as next): next.contains(item) else: false
}

const _Node[T].collect_into = fn(self, out: &[T]) void: {
	out.push(self.value.copy())
	if(self.next? as next): next.collect_into(&out)
}

const _Node[T].copy_node = fn(self) _Node[T]:
	_Node[T][value: self.value.copy(), next?: if(self.next? as next): next.copy_node() else: none]

const _Node[T].eq_node = fn(self, other: _Node[T]) bool: {
	if(self.value != other.value): func <- false
	if(self.next? as na): {
		if(other.next? as nb): func <- na.eq_node(nb)
		func <- false
	}
	other.next? == none
}

const _Node[T].append_to = fn(self, out: &string, first: bool) void: {
	if(not first): out.push(", ")
	out.push(self.value.to_string())
	if(self.next? as next): next.append_to(&out, false)
}

// A pure, recursive, singly linked list with O(1) owning `cons` / `into_head` / `into_tail`.
//
// # Example
// ```lowlight
// let list = ConsList[int].new().cons(3).cons(2).cons(1)
// assert(list.front_at() == 1 and list.len() == 3)
// let tail = list.into_tail()
// assert(tail.front_at() == 2)
// ```
define ConsList[T] struct [
	_head?: ?_Node[T],
	_len: int,
]

// Constructs an empty [`ConsList`].
const ConsList[T].new = fn() ConsList[T]: ConsList[T][_head?: none, _len: 0]

// Returns the number of elements in the list.
const ConsList[T].len = fn(self) int: self._len

// Reports whether the list contains no elements.
const ConsList[T].is_empty = fn(self) bool: self._len == 0

// Prepends `item` in O(1) time, consuming `self` and returning the extended list.
//
// # Ownership
// Moves both `self` and `item` with zero copying.
const ConsList[T].cons = fn(own self, item: own T) ConsList[T]: {
	bind n = self._len
	bind old_head? = own self._head?
	ConsList[T][
		_head?: _Node[T][value: own item, next?: own old_head?],
		_len: n + 1,
	]
}

// Consumes the list and returns its front element without copying, or `none` if empty.
//
// # Ownership
// Moves the head value out and drops the remaining tail.
const ConsList[T].into_head = fn(own self) ?T: {
	bind node = own self._head? ?? func <- none
	node.into_value()
}

// Consumes the list and returns everything after the front element in O(1) time.
//
// # Ownership
// Drops the front value and reuses the remaining nodes without copying.
const ConsList[T].into_tail = fn(own self) ConsList[T]: {
	bind n = self._len
	bind node = own self._head? ?? func <- ConsList[T].new()
	ConsList[T][_head?: node.into_next(), _len: n - 1]
}

// Appends `item` at the back in O(n) time.
//
// # Ownership
// Takes ownership of `item`.
const ConsList[T].push_back = fn(&self, item: own T): {
	if(&self._head? as head): head.push_back(own item)
	else: self._head? = _Node[T][value: own item, next?: none]
	self._len += 1
}

// Appends `item` at the back (satisfies [`Collectable`], for comprehensions).
//
// # Ownership
// Takes ownership of `item`.
const ConsList[T].push = fn(&self, item: own T): self.push_back(own item)

// Removes and returns a copy of the back element in O(n) time, or `none` if empty.
const ConsList[T].pop_back = fn(&self) ?T: {
	if(self._len == 0): func <- none
	if(self._len == 1): {
		bind out? = if(self._head? as head): head.value.copy() else: none
		self._head? = none
		self._len = 0
		func <- out?
	}
	bind out? = if(&self._head? as head): head.pop_back_child() else: none
	self._len -= 1
	out?
}

// Returns a copy of the front element, or `none` if empty.
const ConsList[T].front = fn(self) ?T:
	if(self._head? as head): head.value.copy() else: none

// Returns a copy of the back element, or `none` if empty.
const ConsList[T].back = fn(self) ?T:
	if(self.at(self._len - 1) as v): v.copy() else: none

// Lends the front element without copying, or `none` if empty.
const ConsList[T].front_at = fn(self) scoped ?T: self.at(0)

// Lends the element at `idx` without copying, or `none` if out of bounds.
const ConsList[T].at = fn(self, idx: int) scoped ?T: {
	if(idx < 0 or idx >= self._len): func <- none
	if(self._head? as head): head.at(idx) else: none
}

// Lends the element at `idx` without copying.
//
// # Panics
// If `idx < 0` or `idx >= len` (attributed to the caller).
@track_caller
const ConsList[T].must_at = fn(self, idx: int) scoped T: {
	if(self.at(idx) as v): func <- v
	panic("ConsList.must_at: index $idx out of bounds for length ${self._len}")
}

// Invokes `f` with a mutable borrow of the element at `idx`, returning `false` if out of bounds.
const ConsList[T].update = fn(&self, idx: int, f: scoped cl(&T)) bool: {
	if(idx < 0 or idx >= self._len): func <- false
	if(&self._head? as head): head.update(idx, f) else: false
}

// Visits every element front to back without copying.
const ConsList[T].each = fn(self, f: scoped cl(T)): if(self._head? as head): head.each(f)

// Visits every element front to back with a mutable borrow.
const ConsList[T].each_mut = fn(&self, f: scoped cl(&T)): if(&self._head? as head): head.each_mut(f)

// Reports whether any element equals `item` (satisfies [`Containable`]).
const ConsList[T].contains = fn(self, item: T) bool:
	if(self._head? as head): head.contains(item) else: false

// Drops every node in the list.
const ConsList[T].clear = fn(&self): {
	self._head? = none
	self._len = 0
}

// Returns copies of all elements from front to back.
const ConsList[T].to_list = fn(self) [T]: {
	let out = List[T].with_capacity(self._len)
	if(self._head? as head): head.collect_into(&out)
	out
}

// Returns an iterator over copies of the elements from front to back (satisfies [`Iterable`]).
const ConsList[T].iter = fn(self) Iterator[T]: self.to_list().iter()

// Returns an independent deep copy of the list.
const ConsList[T].copy = fn(self) ConsList[T]:
	ConsList[T][_head?: if(self._head? as head): head.copy_node() else: none, _len: self._len]

// Reports whether both lists hold equal elements in the same order (satisfies [`Equatable`]).
const ConsList[T].eq = fn(self, other: ConsList[T]) bool: {
	if(self._len != other._len): func <- false
	if(self._head? as ha): {
		if(other._head? as hb): func <- ha.eq_node(hb)
		func <- false
	}
	other._head? == none
}

// Formats the list as `ConsList[a, b, ...]`, front to back (satisfies [`Printable`]).
const ConsList[T].to_string = fn(self) string: {
	let out = "ConsList["
	if(self._head? as head): head.append_to(&out, true)
	out + "]"
}

@test_only
define _Tracked struct [
	id: int,
	drops: Ref[int],
]

@test_only
bind _Tracked.drop = fn(&self): {
	*self.drops += 1
}

const COMPTIME_CONS_SUM: int = comptime {
	let list = ConsList[int].new()
	for(i in 1..=5): list.push_back(i * 10)
	let sum = 0
	for(i in 0..list.len()): sum += list.must_at(i)
	sum
}

@test("ConsList supports cons, into_head, into_tail, comprehension, and comptime")
bind test_cons_list_basic = fn(): {
	assert(COMPTIME_CONS_SUM == 150, "pure const ConsList runs at compile time")

	let built = for(i in 1..=4) ConsList[int]: i * 10
	assert(built.to_string() == "ConsList[10, 20, 30, 40]", "Collectable comprehension")

	let list = ConsList[string].new().cons("c" + "").cons("b" + "").cons("a" + "")
	assert(list.len() == 3 and list.to_string() == "ConsList[a, b, c]", "cons builds front to back")
	assert(list.front_at() == "a" and list.back() == "c", "front_at and back")
	assert(list.must_at(1) == "b", "must_at read")
	assert(list.update(1, cl(s: &string): s.push("!")), "update mutates in place")
	assert(list.to_string() == "ConsList[a, b!, c]", "update result")

	let copy = list.copy()
	assert(list == copy, "eq matches copy")
	assert(copy.pop_back() == "c" and list != copy, "pop_back leaves original intact")
	assert(copy.contains("b!") and not copy.contains("c"), "contains")
	bind hit = match("a"):
		when in copy: true
		default: false
	assert(hit, "when in uses Containable")

	let head? = list.into_head()
	assert(head? == "a", "into_head extracts front")
	let tail = copy.into_tail()
	assert(tail.to_string() == "ConsList[b!]", "into_tail drops only front")
	let it = tail.iter()
	assert(it.next() == "b!", "iter")
}

@test("ConsList moves non-Copyable resources and tracks exact drops")
bind test_cons_list_drops = fn(): {
	let drops = 0
	{
		let d = &drops
		let list = ConsList[_Tracked].new()
		list = list.cons(_Tracked[id: 3, drops: d])
		list = list.cons(_Tracked[id: 2, drops: d])
		list = list.cons(_Tracked[id: 1, drops: d])
		list.each_mut(cl(x: &_Tracked): {
			x.id += 10
		})
		let sum = 0
		list.each(cl(x: _Tracked): {
			&sum += x.id
		})
		assert(sum == 36, "each and each_mut on non-copyable items")
		let tail = list.into_tail()
		assert(*d == 1, "into_tail dropped exactly the front node")
		let front? = tail.into_head()
		assert(*d == 2 and front?.id == 12, "into_head kept front alive and dropped tail")
	}
	assert(drops == 3, "every tracked node dropped exactly once")
}
