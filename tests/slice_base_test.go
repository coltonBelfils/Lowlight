package tests

import "testing"

// The base of a slice runs once and before the bounds, also if the length of what it lends is needed too.
func TestSliceBaseRunsOnce(t *testing.T) {
	t.Parallel()
	comptimeAgrees(t, "slice_base", `define Dir struct [xs: [int], name: string, arr: [4: int]]
const say = fn(l: Ref[[int]], n: int) int: { l.push(n); n }
const Dir.items = fn(self, l: Ref[[int]]) scoped(self) [int]: { l.push(100); self.xs }
const Dir.text = fn(self, l: Ref[[int]]) scoped(self) string: { l.push(100); self.name }
const Dir.array = fn(self, l: Ref[[int]]) scoped(self) [4: int]: { l.push(100); self.arr }
define Pool struct [xs: [[int]]]
const Pool.must_at = fn(self, i: int) scoped(self) [int]: self.xs[i]
const Pool.must_ref = fn(&self, i: int) scoped(self) Ref[[int]]: &self.xs[i]
const list = fn(l: Ref[[int]]) [int]: { l.push(100); [5, 6, 7, 8] }
const sum = fn(xs: [int]) int: { let t = 0; for(x in xs): { t += x }; t }
const logged = fn(f: fn(d: Dir, l: Ref[[int]])) string: {
	let log: [int] = []
	let d = Dir[xs: [1, 2, 3, 4], name: "abcd", arr: [4: 1, 2, 3, 4]]
	{ f(d, &log) }
	"$log"
}
`, []comptimeCase{
		{`logged(fn(d: Dir, l: Ref[[int]]): l.push(sum(d.items(l)[1..])))`, "[100, 9]"},
		{`logged(fn(d: Dir, l: Ref[[int]]): l.push(sum(d.items(l)[say(l, 1)..])))`, "[100, 1, 9]"},
		{`logged(fn(d: Dir, l: Ref[[int]]): l.push(sum(d.items(l)[say(l, 1)..say(l, 3)])))`, "[100, 1, 3, 5]"},
		{`logged(fn(d: Dir, l: Ref[[int]]): l.push(d.text(l)[1..].len()))`, "[100, 3]"},
		{`logged(fn(d: Dir, l: Ref[[int]]): l.push(sum(d.array(l)[say(l, 1)..])))`, "[100, 1, 9]"},
		{`logged(fn(d: Dir, l: Ref[[int]]): l.push(sum(list(l)[say(l, 1)..])))`, "[100, 1, 21]"},
		{`logged(fn(_d: Dir, l: Ref[[int]]): { let p = Pool[xs: [[1], [3, 4, 5]]]; l.push(sum(p[say(l, 1)][1..])) })`, "[1, 9]"},
		{`logged(fn(_d: Dir, l: Ref[[int]]): { let xs = [[1], [3, 4, 5]]; l.push(sum(xs[say(l, 1)][1..])) })`, "[1, 9]"},
	})
}
