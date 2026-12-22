package tests

import (
	"path/filepath"
	"strings"
	"testing"

	"lowlight/internal/driver"
)

func TestOptionalChainMutMethod(t *testing.T) {
	t.Parallel()
	src := `
define MutCounter interface [
	bump: fn(&self) int,
]

define Counter struct [
	n: int,
]

bind Counter.bump = fn(&self) int: {
	self.n += 1
	self.n
}

@derive(Copyable)
define Inner struct [
	items: [int],
]

@derive(Copyable)
define Outer struct [
	inner?: ?Inner,
]

define Ticket struct [
	id: int,
]

define NonCopyBox struct [
	items: [Ticket],
]

define NonCopyOuter struct [
	box: NonCopyBox,
]

define Node struct [
	val: int,
	items: [int],
	next?: ?Node,
]

define Holder struct [
	c: Counter,
]

@derive(Copyable)
define OptSlot struct [
	v?: ?[int],
]

bind add_param = fn(xs?: &?[int], v: int): {
	xs?.push(v)
}

bind bump_if_present = fn(c: &int, add: int) int: {
	c += 1
	add
}

const run_ct = fn() string: {
	let x?: ?[int] = [1, 2]
	x?.push(3)
	let empty?: ?[int] = none
	empty?.push(99)
	let popped = x?.pop() ?? -1
	let outer?: ?Outer = Outer[inner?: Inner[items: [7]]]
	outer?.inner?.items.push(8)
	let r?: ?Outer = none
	r?.inner?.items.push(9)
	"${x?.len() ?? -1}:${popped}:${empty?.len() ?? -1}:${outer?.inner?.items.get(1) ?? -1}"
}

const CT_RESULT = run_ct()

bind main = fn(): {
	// Basic list mutation on local optional (some and none)
	let xs?: ?[int] = [1, 2]
	xs?.push(3)
	let empty?: ?[int] = none
	empty?.push(99)
	println("list:${xs?.len() ?? -1}:${xs?.get(2) ?? -1}:${empty?.len() ?? -1}")

	// Short-circuiting: argument is not evaluated when receiver is none
	let calls = 0
	empty?.push(bump_if_present(&calls, 10))
	xs?.push(bump_if_present(&calls, 20))
	println("sc:${calls}:${xs?.len() ?? -1}:${xs?.get(3) ?? -1}")

	// Return values from &self under ?. (optional flattening and wrapping)
	let p1 = xs?.pop() ?? -1
	let p2 = empty?.pop() ?? -1
	let c?: ?Counter = Counter[n: 10]
	let cn?: ?Counter = none
	let r1 = c?.bump() ?? -1
	let r2 = cn?.bump() ?? -1
	println("ret:${p1}:${p2}:${r1}:${c?.n ?? -1}:${r2}")

	// Mutating via &?[int] parameter
	add_param(&xs?, 42)
	add_param(&empty?, 42)
	println("param:${xs?.len() ?? -1}:${xs?.get(3) ?? -1}:${empty?.len() ?? -1}")

	// Nested optional + non-optional struct chains (including non-Copyable structs)
	let out?: ?Outer = Outer[inner?: Inner[items: [10]]]
	out?.inner?.items.push(20)
	let out_none?: ?Outer = Outer[inner?: none]
	out_none?.inner?.items.push(30)
	println("nest:${out?.inner?.items.len() ?? -1}:${out?.inner?.items.get(1) ?? -1}:${out_none?.inner?.items.len() ?? -1}")

	let nc?: ?NonCopyOuter = NonCopyOuter[box: NonCopyBox[items: [Ticket[id: 5]]]]
	nc?.box.items.push(Ticket[id: 6])
	let ncn?: ?NonCopyOuter = none
	ncn?.box.items.push(Ticket[id: 7])
	let nc_len = if(nc?): nc.box.items.len() else: -1
	let nc_id = if(nc?): nc.box.items[1].id else: -1
	println("nc:${nc_len}:${nc_id}")

	// Boxed self-referential struct
	let head = Node[val: 1, items: [1], next?: Node[val: 2, items: [20], next?: none]]
	head.next?.items.push(21)
	head.next?.next?.items.push(31)
	println("box:${head.next?.items.len() ?? -1}:${head.next?.items.get(1) ?? -1}:${head.next?.next?.items.len() ?? -1}")

	// COW list of optionals: mutating list_a[0].v?.push(...) detaches list_a without changing list_b
	let list_a: [OptSlot] = [OptSlot[v?: [1]]]
	let list_b = list_a.copy()
	list_a[0].v?.push(2)
	println("cow:${list_a[0].v?.len() ?? -1}:${list_a[0].v?.get(1) ?? -1}:${list_b[0].v?.len() ?? -1}")

	// Optional arena ref
	let a = Arena.new()
	let ar?: ?Ref[Counter] = a.alloc(Counter[n: 4])
	let arn?: ?Ref[Counter] = none
	let ar_res = ar?.bump() ?? -1
	let arn_res = arn?.bump() ?? -1
	println("arena:${ar_res}:${ar?.n ?? -1}:${arn_res}")

	// Optional arena ref to struct with nested field
	let hr?: ?Ref[Holder] = a.alloc(Holder[c: Counter[n: 7]])
	let hr_res = hr?.c.bump() ?? -1
	println("arena_field:${hr_res}:${hr?.c.n ?? -1}")

	// Optional interface value
	let mc: MutCounter = own Counter[n: 100]
	let mi?: ?MutCounter = own mc
	let min?: ?MutCounter = none
	let mi_r1 = mi?.bump() ?? -1
	let mi_r2 = mi?.bump() ?? -1
	let min_r = min?.bump() ?? -1
	println("ifc:${mi_r1}:${mi_r2}:${min_r}")

	// Comptime parity
	println("ct:${CT_RESULT}:${run_ct()}")
}
`
	want := strings.Join([]string{
		"list:3:3:-1",
		"sc:1:4:20",
		"ret:20:-1:11:11:-1",
		"param:4:42:-1",
		"nest:2:20:-1",
		"nc:2:6",
		"box:2:21:-1",
		"cow:2:2:1",
		"arena:5:5:-1",
		"arena_field:8:8",
		"ifc:101:102:-1",
		"ct:2:3:-1:8:2:3:-1:8",
	}, "\n")

	for _, release := range releaseModes() {
		out := runInlineStrict(t, "opt_chain_mut_method", src, release)
		if got := strings.TrimSpace(out); got != want {
			t.Fatalf("release=%v: got:\n%s\nwant:\n%s", release, got, want)
		}
	}
}

func TestOptionalChainMutMethodErrors(t *testing.T) {
	t.Parallel()
	root := projectRoot(t)
	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "immutable bind",
			src: `
bind main = fn(): {
	bind xs?: ?[int] = [1]
	xs?.push(2)
}`,
			want: "immutable",
		},
		{
			name: "temporary rvalue",
			src: `
bind make = fn() ?[int]: [1]
bind main = fn(): {
	make()?.push(2)
}`,
			want: "temporary",
		},
		{
			name: "read-only view",
			src: `
import "std/raw"

define C struct [c: raw.Cell[[int]]]
bind C.view = fn(pin self) scoped view[[int]]: unsafe raw.view_at(self.c.get())
bind main = fn(): {
	let s = C[c: raw.Cell[[int]].new([1])]
	let v?: ?view[[int]] = s.view()
	v?.push(2)
}`,
			want: "read-only",
		},
		{
			name: "consuming own self method",
			src: `
define Item struct [n: int]
bind Item.consume = fn(own self) int: self.n
bind main = fn(): {
	let x?: ?Item = Item[n: 1]
	let _ = x?.consume()
}`,
			want: "cannot call consuming `own self` method",
		},
		{
			name: "unaligned packed field",
			src: `
define Inner struct [n: int]
bind Inner.bump = fn(&self): { self.n += 1 }
@packed
define Packed struct [tag: u8, inner: Inner]
bind main = fn(): {
	let p?: ?Packed = Packed[tag: u8(1), inner: Inner[n: 2]]
	p?.inner.bump()
}`,
			want: "@packed",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			entry := filepath.Join(t.TempDir(), "err.ll")
			_, diagsStr, err := driver.Check(driver.Options{
				EntryPath:   entry,
				SrcOverride: tc.src,
				ProjectRoot: root,
			})
			if err == nil {
				t.Fatalf("expected compile error containing %q, but succeeded", tc.want)
			}
			if !strings.Contains(diagsStr, tc.want) && !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected error containing %q, got:\ndiags:\n%s\nerr: %v", tc.want, diagsStr, err)
			}
		})
	}
}
