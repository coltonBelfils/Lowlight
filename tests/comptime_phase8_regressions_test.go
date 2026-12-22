package tests

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"lowlight/internal/driver"
)

func TestPhase8RegressionsDualBackend(t *testing.T) {
	t.Parallel()
	src := `
import "std/json"
import "std/math"
import "std/raw"

// C1 & H2: @packed struct containing Result, Enum, Optional, Tuple, and Resource payloads
@derive(Copyable)
define BoxedRes result [
	value: string,
	err: string,
]

@derive(Copyable)
define TaggedPayload enum [
	Empty,
	Msg: string,
]

define Showable interface [
	show: fn(self) string
]

@derive(Copyable)
define SmallTag struct [
	label: string,
]

bind SmallTag.show = fn(self) string: self.label.copy()

@packed
define PackedHolder struct [
	pad: u8,
	res!: BoxedRes,
	en: TaggedPayload,
	opt?: ?string,
	tup: +[int, string],
	tag: SmallTag,
]

bind show_via_iface = fn(s: Showable) string: s.show()

// C2: List/Array/Tuple with Resource elements
define ResHolder struct [
	name: string,
]

define OptCell struct [
	val?: ?int,
]

// C3: Custom mutable index operator on const-initialized List
@derive(Copyable)
define BoxInt struct [
	val: int,
]

bind BoxInt.must_get = fn(&self, idx: int) int: {
	self.val += idx
	self.val
}

// H1: Short-circuit and/or with custom-Drop temporary on RHS
define DropProbe struct [
	counter: raw.Ptr[int],
	armed: bool,
]

bind DropProbe.drop = fn(&self): {
	if(self.armed): unsafe { *self.counter = *self.counter + 1 }
}

bind make_probe = fn(c: raw.Ptr[int]) DropProbe: DropProbe[counter: c, armed: true]

bind DropProbe.check = fn(self) bool: self.armed

// H5: INT64_MIN enum discriminant in C11 & LLVM
@derive(Equatable)
define ExtremeEnum enum i64 [
	MinVal = -9223372036854775808,
	Zero = 0,
	MaxVal = 9223372036854775807,
]

// M4: Distinct struct field address & mutation
define InnerPt struct [
	x: int,
	y: int,
]

define DistinctPt InnerPt

// H3: Void comptime for ... else
const NON_EMPTY = [1, 2, 3]
const EMPTY_INTS: [int] = []

bind main = fn(): {
	// C1 & H2: @packed Result, Enum, Optional, Tuple, Interface view (zero UAF/double-free)
	let p = PackedHolder[
		pad: u8(7),
		res!: BoxedRes.value("packed_ok".copy()),
		en: TaggedPayload.Msg("packed_msg".copy()),
		opt?: "packed_opt".copy(),
		tup: +[10, "tup_str".copy()],
		tag: SmallTag[label: "iface_ok".copy()],
	]
	let got_res = ""
	if(p.res! as v): got_res = v.copy()
	assert(got_res == "packed_ok", "C1 packed if (p.res! as v)")

	let got_vr = ""
	comptime for(vr in comp.variants_of[TaggedPayload]()): {
		comptime if(vr.name == "Msg"): {
			if(p.en.as_variant(vr) as m): got_vr = m.copy()
		}
	}
	assert(got_vr == "packed_msg", "C1 packed if (p.en.as_variant as m)")

	let got_opt = ""
	if(p.opt? as o): got_opt = o.copy()
	assert(got_opt == "packed_opt", "H2 packed if (p.opt? as o)")

	p.tup.0 = 42
	assert(p.tup.0 == 42 and p.tup.1 == "tup_str", "H2 packed tuple index")

	let match_res = match(p.res!):
		when value(s): s.copy()
		default err(e): e.copy()
	assert(match_res == "packed_ok", "H2 packed match")

	assert(show_via_iface(p.tag) == "iface_ok", "H2 packed interface view")

	// C2: List/Array/Tuple indexing with Resource elements
	let holders: [ResHolder] = [ResHolder[name: "h0".copy()], ResHolder[name: "h1".copy()]]
	let fld_seen = ""
	comptime for(f in comp.fields_of[ResHolder]()): {
		fld_seen = holders[0].field(f).copy()
	}
	assert(fld_seen == "h0", "C2 xs[0].field(f) addressable borrow")

	let opt_cells: [OptCell] = [OptCell[val?: 123], OptCell[val?: none]]
	let opt_seen = 0
	if(opt_cells[0].val? as v): opt_seen = v
	assert(opt_seen == 123, "C2 if (xs[0].val? as v)")

	let res_list: [BoxedRes] = [BoxedRes.value("res_elem".copy())]
	let res_seen = ""
	if(res_list[0] as s): res_seen = s.copy()
	assert(res_seen == "res_elem", "C2 if (xs[0] as s) result")

	let m_seen = match(res_list[0]):
		when value(s): s.copy()
		default err(e): e.copy()
	assert(m_seen == "res_elem", "C2 match (xs[0])")

	let tag_list: [SmallTag] = [SmallTag[label: "list_iface".copy()]]
	assert(show_via_iface(tag_list[0]) == "list_iface", "C2 interface view on list element")

	// C3: Mutating .rodata const List via &xs[0].val? as v, match (&v / own v), custom ModeMut index
	let ro_opts = comptime { [OptCell[val?: 10], OptCell[val?: none]] }
	if(&ro_opts[0].val? as v): v = 99
	assert((ro_opts[0].val? ?? 0) == 99, "C3 if (&xs[0].val? as v) CoW")

	let ro_res = comptime { [BoxedRes.value("init")] }
	match(ro_res[0]):
		when value(&s): s.push("_mut")
		default err(_): {}
	let ro_res_val = match(ro_res[0]):
		when value(s): s.copy()
		default err(e): e.copy()
	assert(ro_res_val == "init_mut", "C3 match (&v) CoW")

	let ro_res2 = comptime { [TaggedPayload.Msg("take_me")] }
	let moved_out = match(ro_res2.remove(0) ?? TaggedPayload.Empty):
		when Msg(own s): s
		default: ""
	assert(moved_out == "take_me", "C3 match (own v) CoW")

	let ro_boxes = comptime { [BoxInt[val: 5]] }
	let got_box = ro_boxes[0][72]
	assert(got_box == 77 and ro_boxes[0].val == 77, "C3 custom ModeMut index CoW")

	// C5: Bool casts on both LLVM and C11 (i1 must zext, not sext to -1)
	let t = true
	let f = false
	assert(int(t) == 1 and int(f) == 0, "C5 int(bool)")
	assert(u8(t) == u8(1) and u8(f) == u8(0), "C5 u8(bool)")
	assert(i8(t) == i8(1) and i8(f) == i8(0), "C5 i8(bool)")
	assert(i32(t) == i32(1) and i32(f) == i32(0), "C5 i32(bool)")
	assert(u64(t) == u64(1) and u64(f) == u64(0), "C5 u64(bool)")

	// H1: Short-circuit and/or must not drop unconstructed RHS custom-Drop temps
	let drops = 0
	let cptr = unsafe raw.addr_of(drops)
	let r1 = false and make_probe(cptr).check()
	assert(not r1 and drops == 0, "H1 false and rhs must not run drop")
	let r2 = true or make_probe(cptr).check()
	assert(r2 and drops == 0, "H1 true or rhs must not run drop")
	let r3 = true and make_probe(cptr).check()
	assert(r3 and drops == 1, "H1 true and rhs must run drop once")
	let r4 = false or make_probe(cptr).check()
	assert(r4 and drops == 2, "H1 false or rhs must run drop once")

	// H3 (per SPEC §6.4): Void comptime for ... else runs else on normal completion (empty or non-empty),
	// and skips else on early "for <-".
	let sum_ne = 0
	let else_ne = 0
	comptime for(x in NON_EMPTY): {
		sum_ne += x
	} else: {
		else_ne += 1
	}
	assert(sum_ne == 6 and else_ne == 1, "H3 normal completion void comptime for runs else")

	let sum_brk = 0
	let else_brk = 0
	comptime for(x in NON_EMPTY): {
		if(x == 2): for <-
		sum_brk += x
	} else: {
		else_brk += 1
	}
	assert(sum_brk == 1 and else_brk == 0, "H3 early break void comptime for skips else")

	let else_empty = 0
	comptime for(x in EMPTY_INTS): {
		let _ = x
		else_empty += 10
	} else: {
		else_empty += 1
	}
	assert(else_empty == 1, "H3 empty void comptime for runs else")

	// H5: INT64_MIN enum discriminant
	let ev = ExtremeEnum.MinVal
	assert(ev == ExtremeEnum.MinVal and i64(ev) == i64(-9223372036854775808), "H5 INT64_MIN enum")

	// M3: StackArray is_empty()
	let sarr: [1: int] = [7]
	assert(not sarr.is_empty() and sarr[0] == 7, "M3 [1: int].is_empty()")

	// M4: Distinct struct underlying value & field access
	let dp = DistinctPt(InnerPt[x: 1, y: 2])
	assert(dp.underlying().x == 1 and dp.underlying().y == 2, "M4 distinct struct underlying")

	// M5: Symmetric NaN propagation for float min/max (runtime & comptime)
	let nan = 0.0 / 0.0
	assert(math.is_nan(min(nan, 1.0)) and math.is_nan(min(1.0, nan)), "M5 min NaN")
	assert(math.is_nan(max(nan, 1.0)) and math.is_nan(max(1.0, nan)), "M5 max NaN")
	const CT_MIN_NAN = comptime { let n = 0.0 / 0.0; min(1.0, n) != min(1.0, n) and max(n, 1.0) != max(n, 1.0) }
	assert(CT_MIN_NAN, "M5 comptime min/max NaN")

	// H17: std/json float and sized int serialization
	assert((3.5).to_json().to_string() == "3.5", "H17 float.to_json")
	assert((0.0 / 0.0).to_json().to_string() == "null", "H17 NaN float.to_json")
	assert((1.0 / 0.0).to_json().to_string() == "null", "H17 Inf float.to_json")
	assert(u8(7).to_json().to_string() == "7", "H17 u8.to_json")
	assert(i16(-12).to_json().to_string() == "-12", "H17 i16.to_json")
	assert(u64(42).to_json().to_string() == "42", "H17 u64.to_json")

	println("PHASE8_E2E_OK")
}
`
	for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
		for _, release := range releaseModes() {
			got := runInlineStrictBackend(t, "phase8_e2e", src, release, backend)
			if got != "PHASE8_E2E_OK\n" {
				t.Fatalf("backend=%s release=%v unexpected stdout: %q", backend, release, got)
			}
		}
	}
}

func TestPhase8SemaRejections(t *testing.T) {
	t.Parallel()
	root := projectRoot(t)

	cases := []struct {
		name    string
		src     string
		wantErr string
	}{
		{
			name: "C4_arena_escape_list_of_ref",
			src: `
bind leak_list = fn() [ref[int]]: {
	let a = Arena.new()
	let r = a.alloc(42)
	[r]
}
bind main = fn(): { let _ = leak_list() }
`,
			wantErr: "ref",
		},
		{
			name: "C4_arena_escape_map_of_ref",
			src: `
bind leak_map = fn() #[int: ref[int]]: {
	let a = Arena.new()
	let r = a.alloc(42)
	#[1: r]
}
bind main = fn(): { let _ = leak_map() }
`,
			wantErr: "ref",
		},
		{
			name: "H6_tagged_enum_explicit_discriminant",
			src: `
define BadTagged enum [
	Empty = 0,
	Payload: string,
]
bind main = fn(): {}
`,
			wantErr: "discriminant",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			entry := filepath.Join(t.TempDir(), tc.name+".ll")
			var stdout, stderr bytes.Buffer
			_, err := driver.Run(driver.Options{
				EntryPath:   entry,
				SrcOverride: tc.src,
				ProjectRoot: root,
			}, nil, &stdout, &stderr)
			if err == nil {
				t.Fatalf("expected compile error containing %q, got success", tc.wantErr)
			}
			msg := strings.ToLower(err.Error() + stderr.String())
			if !strings.Contains(msg, strings.ToLower(tc.wantErr)) {
				t.Fatalf("expected error containing %q, got:\n%s", tc.wantErr, msg)
			}
		})
	}
}
