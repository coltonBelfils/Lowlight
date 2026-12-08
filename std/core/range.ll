// std/core/range — Half-open (`start..end`) and closed (`start..=end`) interval types.
//
// Backs range literals (`0..10`, `'a'..='z'`), loop iteration (`for(i in 0..10)`),
// and containment tests (`when in 0..=255`).


// Interval from `start` to `end`, either half-open (`..`) or closed (`..=`).
//
// Implements [`Containable`], [`Iterable`], and [`Printable`].
//
// # Example
// ```lowlight
// let total = 0
// for(i in 1..=5): total += i
// assert(total == 15)
// ```
@lang("range")
@derive(Equatable)
define Range[T] struct [
	// Lower bound of the interval (inclusive).
	start: T,
	// Upper bound of the interval (exclusive unless `inclusive` is `true`).
	end: T,
	// Whether `end` itself is included in the interval (`..=`).
	inclusive: bool,
]

// Reports whether `item` falls inside the range bounds.
const Range[T].contains = fn(self, item: T) bool: {
	if(self.inclusive): func <- item >= self.start and item <= self.end
	item >= self.start and item < self.end
}

// Reports whether the range contains zero elements (`start >= end` for `..`, or `start > end` for `..=`).
const Range[T].is_empty = fn(self) bool: {
	if(self.inclusive): func <- self.start > self.end
	self.start >= self.end
}

// Returns the number of discrete steps contained in the range, or `0` if empty.
const Range[T].len = fn(self) int: {
	if(self.inclusive): {
		if(self.start > self.end): func <- 0
		let raw = u64(self.end) - u64(self.start) + u64(1)
		comptime if(comp.type_name[T]() == "char"): {
			if(u64(self.start) < u64(0xD800) and u64(self.end) > u64(0xDFFF)): raw -= u64(2048)
		}
		func <- int(raw)
	}
	if(self.start >= self.end): func <- 0
	let raw = u64(self.end) - u64(self.start)
	comptime if(comp.type_name[T]() == "char"): {
		if(u64(self.start) < u64(0xD800) and u64(self.end) > u64(0xDFFF)): raw -= u64(2048)
	}
	int(raw)
}

// Formats the range using Lowlight literal syntax (`"start..end"` or `"start..=end"`).
const Range[T].to_string = fn(self) string: {
	if(self.inclusive): func <- "${self.start}..=${self.end}"
	"${self.start}..${self.end}"
}

// Forward [`Iterator`] stepping sequentially through values in a [`Range`].
define RangeIterator[T] struct [
	// Next candidate value to yield.
	cur: T,
	// Terminal bound copied from the source range.
	end: T,
	// Whether `end` is inclusive (`..=`).
	inclusive: bool,
	// Whether the iterator has finished yielding elements.
	done: bool,
]

// Advances the iterator and returns the next value in the range, or `none` when finished.
const RangeIterator[T].next = fn(&self) ?T: {
	if(self.done): func <- none
	if(not self.inclusive and self.cur >= self.end): {
		self.done = true
		func <- none
	}
	if(self.inclusive and self.cur > self.end): {
		self.done = true
		func <- none
	}
	let val = self.cur
	if(self.cur == self.end): self.done = true
	else: {
		let next_u = u64(self.cur) + u64(1)
		comptime if(comp.type_name[T]() == "char"): {
			if(next_u == u64(0xD800)): next_u = u64(0xE000)
		}
		self.cur = T(next_u)
	}
	val
}

// Returns a forward [`RangeIterator`] yielding values from `start` toward `end`.
const Range[T].iter = fn(self) Iterator[T]: {
	let done = if(self.inclusive): self.start > self.end else: self.start >= self.end
	RangeIterator[T][
		cur: self.start,
		end: self.end,
		inclusive: self.inclusive,
		done: done,
	]
}
