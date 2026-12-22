package tests

import (
	"path/filepath"
	"strings"
	"testing"

	"lowlight/internal/driver"
)

// 1. Bug 1 & Bug 2: Top-level constants order resolution & cycle detection
func TestTopLevelConstantsOrderAndCycles(t *testing.T) {
	t.Parallel()
	// Out-of-order forward references must initialize correctly in C
	srcOk := `
bind C = B + 1
bind B = A * 2
bind A = 10

bind main = fn(): {
    assert(A == 10)
    assert(B == 20)
    assert(C == 21)
}
`
	runInlineStrict(t, "top_level_out_of_order", srcOk, false)

	// Cyclic dependencies must produce clean compile-time diagnostic error and NEVER crash/segfault
	srcCycle := `
bind A = B + 1
bind B = A + 1

bind main = fn(): {
    println(A)
}
`
	root := projectRoot(t)
	_, _, err := driver.Check(driver.Options{
		EntryPath:   filepath.Join(root, "test_cycle.ll"),
		SrcOverride: srcCycle,
		ProjectRoot: root,
	})
	if err == nil {
		t.Fatal("expected cycle error, but check succeeded")
	}
	if !strings.Contains(err.Error(), "cyclic dependency") {
		t.Fatalf("expected error mentioning cyclic dependency, got: %v", err)
	}
}

// 2. Bug 3: Vector containing non-copyable resource types
func TestVectorNonCopyableResource(t *testing.T) {
	t.Parallel()
	src := `
define NonCopyable struct [
    id: int,
]

bind NonCopyable.drop = fn(&self): {
    self.id = 0
}

bind main = fn(): {
    let v: [NonCopyable] = []
    // Push 10 elements to trigger dynamic reallocations in ll_vec_reserve
    for (i in 0..10): {
        v.push(NonCopyable[id: i])
    }
    assert(v.len() == 10)
    assert(v[0].id == 0)
    assert(v[9].id == 9)
}
`
	runInlineStrict(t, "vec_non_copyable", src, false)
}

// 3. Bug 4: INT64_MIN arithmetic wrap in std/strconv.ll and std/strfmt.ll
func TestInt64MinFormatting(t *testing.T) {
	t.Parallel()
	src := `
import "std/strconv"
import "std/strfmt"

bind main = fn(): {
    let min_i64 = -9223372036854775807 - 1

    // to_radix in base 10
    let s10 = min_i64.to_radix(10)
    assert(s10 == "-9223372036854775808")

    // to_hex
    let shex = min_i64.to_hex(false)
    assert(shex == "-8000000000000000")

    // to_bin
    let sbin = min_i64.to_bin()
    assert(sbin.starts_with("-1000000000000000000000000000000000000000000000000000000000000000"))

    // format_commas
    let scommas = min_i64.format_commas()
    assert(scommas == "-9,223,372,036,854,775,808")

    // parse_int_radix(_, 10) for INT64_MIN
    let parsed? = parse_int_radix("-9223372036854775808", 10)
    assert(parsed? != none)
    assert((parsed? ?? 0) == min_i64)
}
`
	runInlineStrict(t, "int64_min_formatting", src, false)
}

// 4. Security Hole 6: Integer overflow check in std/strconv.ll
func TestParseIntOverflow(t *testing.T) {
	t.Parallel()
	src := `
import "std/strconv"

bind main = fn(): {
    // Exact bounds
    let max_ok? = parse_int_radix("9223372036854775807", 10)
    assert(max_ok? != none)
    assert((max_ok? ?? 0) == 9223372036854775807)

    let min_ok? = parse_int_radix("-9223372036854775808", 10)
    assert(min_ok? != none)

    // Overflows must return none
    let over_pos? = parse_int_radix("9223372036854775808", 10)
    assert(over_pos? == none)

    let over_pos2? = parse_int_radix("99999999999999999999", 10)
    assert(over_pos2? == none)

    let over_neg? = parse_int_radix("-9223372036854775809", 10)
    assert(over_neg? == none)

    let over_neg2? = parse_int_radix("-99999999999999999999", 10)
    assert(over_neg2? == none)
}
`
	runInlineStrict(t, "parse_int_overflow", src, false)
}

// 5. Security Hole 1: Arena escape analysis recursion
func TestArenaEscapeAnalysisRecursion(t *testing.T) {
	t.Parallel()
	root := projectRoot(t)

	// Escape via struct field member expression
	srcMember := `
define Node struct [ val: int ]
define Holder struct [ node: ref[Node] ]

bind main = fn(): {
    let outer_ref: ?ref[Node] = none
    {
        let a = Arena.new()
        let n = a.alloc(Node[val: 42])
        let h = Holder[node: n]
        outer_ref = h.node
    }
}
`
	_, _, err := driver.Check(driver.Options{
		EntryPath:   filepath.Join(root, "arena_member_escape.ll"),
		SrcOverride: srcMember,
		ProjectRoot: root,
	})
	if err == nil {
		t.Fatal("expected arena escape error on struct field, but check succeeded")
	}
	if !strings.Contains(err.Error(), "cannot escape") {
		t.Fatalf("expected error to mention 'cannot escape', got: %v", err)
	}

	// Escape via if-expression
	srcIf := `
define Node struct [ val: int ]

bind main = fn(): {
    let outer_ref: ?ref[Node] = none
    let a1 = Arena.new()
    let n1 = a1.alloc(Node[val: 1])
    {
        let a2 = Arena.new()
        let n2 = a2.alloc(Node[val: 2])
        outer_ref = if (true): n2 else: n1
    }
}
`
	_, _, err2 := driver.Check(driver.Options{
		EntryPath:   filepath.Join(root, "arena_if_escape.ll"),
		SrcOverride: srcIf,
		ProjectRoot: root,
	})
	if err2 == nil {
		t.Fatal("expected arena escape error on if-expr, but check succeeded")
	}
	if !strings.Contains(err2.Error(), "cannot escape") {
		t.Fatalf("expected error to mention 'cannot escape', got: %v", err2)
	}
}

// 6. Security Hole 3: Unbounded Generic Monomorphization Limit
func TestGenericRecursionLimit(t *testing.T) {
	t.Parallel()
	src := `
bind recurse[T] = fn(): {
    recurse[[T]]()
}

bind main = fn(): {
    recurse[int]()
}
`
	root := projectRoot(t)
	_, _, err := driver.Check(driver.Options{
		EntryPath:   filepath.Join(root, "generic_bomb.ll"),
		SrcOverride: src,
		ProjectRoot: root,
	})
	if err == nil {
		t.Fatal("expected generic recursion depth error, but check succeeded")
	}
	if !strings.Contains(err.Error(), "depth limit") {
		t.Fatalf("expected error mentioning depth limit, got: %v", err)
	}
}

// 7. Security Hole 4: Tombstone memory compaction in Maps and Sets
func TestMapAndSetTombstoneCompaction(t *testing.T) {
	t.Parallel()
	src := `
bind main = fn(): {
    let m = #[ "key": 0 ]
    m.clear()

    // Repeated inserts and removes to generate tombstones
    for (i in 0..100): {
        m.insert("k$i", i)
        m.remove("k$i")
    }
    assert(m.len() == 0)

    // Insert 5 active keys
    for (i in 0..5): {
        m.insert("active$i", i)
    }
    assert(m.len() == 5)
    for (i in 0..5): {
        let v?: ?int = m.get("active$i")
        assert(v? != none)
        assert((v? ?? 0) == i)
    }

    let s = #[1]
    s.clear()
    for (i in 0..100): {
        s.insert(i)
        s.remove(i)
    }
    assert(s.len() == 0)
    for (i in 0..5): {
        s.insert(i * 10)
    }
    assert(s.len() == 5)
    for (i in 0..5): {
        assert(s.has(i * 10))
    }
}
`
	runInlineStrict(t, "map_set_compaction", src, false)
}

// 8. Security Hole 5: POSIX mkdir_p and remove_all
func TestPosixDirectoryOperations(t *testing.T) {
	t.Parallel()
	src := `
import "std/os"

bind main = fn(): {
    let test_dir = "/tmp/ll_test_mkdir_p/nested/dir/level3"
    os.mkdir_p(test_dir): default panic
    assert(os.file_exists(test_dir))

    os.remove_all("/tmp/ll_test_mkdir_p"): default panic
    assert(not os.file_exists("/tmp/ll_test_mkdir_p"))
}
`
	runInlineStrict(t, "posix_dir_ops", src, false)
}

// 9. Security Hole 7: Raw pointer assignment without dropping uninitialized memory
func TestRawPointerAssignmentNoPriorDrop(t *testing.T) {
	t.Parallel()
	src := `
import "std/raw"

define Res struct [
    name: string,
]

bind Res.drop = fn(&self): {
    self.name = ""
}

bind main = fn(): {
    unsafe {
        let p = raw.alloc[Res](1)
        // Assigning to raw uninitialized memory *p must NOT attempt to drop uninitialized *p!
        *p = Res[name: "hello from raw memory"]
        assert((*p).name == "hello from raw memory")
        // Manual cleanup
        raw.free(p)
    }
}
`
	runInlineStrict(t, "raw_ptr_assign_no_drop", src, false)
}

// 10. Item 6: Result[T] and Error in prelude without import
func TestResultInPrelude(t *testing.T) {
	t.Parallel()
	src := `
bind divide = fn(a: int, b: int) Result[int]: {
    if (b == 0): {
        !.err(Error.coded("div_zero", "division by zero"))
    } else: {
        !.value(a / b)
    }
}

bind main = fn(): {
    let ok_res! = divide(10, 2)
    assert(ok_res!.is_ok())
    assert(not ok_res!.is_err())
    assert(ok_res!.unwrap() == 5)

    let err_res! = divide(10, 0)
    assert(err_res!.is_err())
    let wrapped! = err_res!.wrap_err("computing quotient")
    assert(wrapped!.copy().unwrap_err().has_code("div_zero"))
    assert((wrapped! ?? 42) == 42)
}
`
	runInlineStrict(t, "result_in_prelude", src, false)
}

// 11. Item 7: Attributes (@inline, @noinline, @must_use, @nodiscard, @deprecated, @packed)
func TestAttributesSupport(t *testing.T) {
	t.Parallel()
	src := `
// 2D packed coordinate
@packed
define Coord struct [
    x: i32,
    y: i32,
]

@must_use
bind compute_val = fn(x: int) int: {
    x * 2
}

@inline
bind fast_add = fn(a: int, b: int) int: {
    a + b
}

@noinline
bind slow_add = fn(a: int, b: int) int: {
    a + b
}

@deprecated("use compute_val instead")
bind old_calc = fn(x: int) int: {
    x * 2
}

bind main = fn(): {
    let c = Coord[x: i32(10), y: i32(20)]
    assert(int(c.x) == 10)
    assert(int(c.y) == 20)

    let v1 = fast_add(5, 10)
    assert(v1 == 15)

    let v2 = slow_add(5, 10)
    assert(v2 == 15)

    let v3 = compute_val(21)
    assert(v3 == 42)
}
`
	runInlineStrict(t, "attributes_support", src, false)

	// Conflicting @inline and @noinline must fail check
	srcConflict := `
@inline
@noinline
bind bad_fn = fn(): {}
bind main = fn(): {}
`
	root := projectRoot(t)
	_, _, err := driver.Check(driver.Options{
		EntryPath:   filepath.Join(root, "attr_conflict.ll"),
		SrcOverride: srcConflict,
		ProjectRoot: root,
	})
	if err == nil {
		t.Fatal("expected conflict error for @inline and @noinline, but check succeeded")
	}
	if !strings.Contains(err.Error(), "both @inline and @noinline") {
		t.Fatalf("expected error mentioning both @inline and @noinline, got: %v", err)
	}
}

// 12. Item 8: Drop interface return signature drop: (&self)
func TestDropSignatureVerification(t *testing.T) {
	t.Parallel()
	src := `
define CustomFile struct [
    fd: int,
]

bind CustomFile.drop = fn(&self): {
    self.fd = -1
}

bind test_drop[T: Drop] = fn(item: own T): {
    // item is dropped at the end of this scope
}

bind main = fn(): {
    let f = CustomFile[fd: 10]
    test_drop[CustomFile](own f)
}
`
	runInlineStrict(t, "drop_signature_check", src, false)
}

// 13. Item 9: string.push_bytes(raw.Ptr[u8], int)
func TestStringPushBytes(t *testing.T) {
	t.Parallel()
	src := `
import "std/raw"

bind main = fn(): {
    let s = "Hello"
    unsafe {
        let raw = raw.alloc[u8](7)
        *raw.add(0) = u8(44)  // ','
        *raw.add(1) = u8(32)  // ' '
        *raw.add(2) = u8(87)  // 'W'
        *raw.add(3) = u8(111) // 'o'
        *raw.add(4) = u8(114) // 'r'
        *raw.add(5) = u8(108) // 'l'
        *raw.add(6) = u8(100) // 'd'
        s.push_bytes(raw, 7)
        raw.free(raw)
    }
    assert(s == "Hello, World")
    assert(s.len() == 12)
}
`
	runInlineStrict(t, "string_push_bytes", src, false)
}

// 12. Top-level complex constants (e.g., vector literals) requiring temporary local slots
func TestTopLevelComplexConstants(t *testing.T) {
	t.Parallel()
	src := `
bind l = [1, 2, 3, 4, 5, 6]

bind main = fn(): {
    let ll? = while (i in l): i + 1
    if (ll?): {
        assert(ll == 7)
    }
}
`
	runInlineStrict(t, "top_level_vector_constant", src, false)
}

func TestResultAndGoStyleErrorChain(t *testing.T) {
	t.Parallel()
	src := `
import "std/fs"

bind ERR_NOT_FOUND = Error.coded("not_found", "resource not found")

bind step1 = fn(path: string) Result[string]: {
    let text = fs.read_file(path):
        when not_found(own e): func <- !.err(e.with_code("not_found").wrap("step1 failed"))
        default err(own e): func <- !.err(e.wrap("step1 failed"))
    !.value(own text)
}

bind step2 = fn(path: string) Result[int]: {
    let r! = step1(path)
    if (r!.is_err()): {
        let e = r!.unwrap_err().trace()
        func <- !.err(e.wrap("step2 failed"))
    }
    !.value(r!.unwrap().len())
}

bind main = fn(): {
    let r! = step2("/tmp/definitely_missing_lowlight_error_test_file_12345.txt").wrap_err("top-level load")
    assert(r!.is_err())
    assert(r!.peek_err() != none)

    let err = r!.unwrap_err()
    assert(err.message() == "top-level load")
    assert(err.summary().starts_with("top-level load: step2 failed: step1 failed: "))
    assert(err.is(ERR_NOT_FOUND))
    assert(err.has_code("not_found"))
    assert(err.code() == "not_found")
    assert(err.root().message().contains("failed to open"))

    let c1? = err.cause()
    assert(c1? != none)
    let c2? = err.cause()
    assert(c1? == c2?)

    let formatted = err.to_string()
    assert(formatted.contains("[not_found]"))
    assert(formatted.contains("trace:"))
    assert(formatted.contains("step2 failed"))
    assert(formatted.contains("step1 failed"))
}
`
	runInlineStrict(t, "result_error_chain_debug", src, false)
	runInlineStrict(t, "result_error_chain_release", src, true)

	// Verify @must_use compile error when discarding a Result[T]
	mustUseErrSrc := `
bind make_ok = fn() Result[int]: {
    !.value(1)
}
bind main = fn(): {
    make_ok();
}
`
	root := projectRoot(t)
	_, diagsStr, err := driver.Check(driver.Options{
		EntryPath:   filepath.Join(root, "must_use_result.ll"),
		SrcOverride: mustUseErrSrc,
		ProjectRoot: root,
	})
	if err == nil {
		t.Fatalf("expected compile error for discarded @must_use Result[int], got nil (diags=%q)", diagsStr)
	}
	if !strings.Contains(err.Error()+diagsStr, "@must_use") {
		t.Fatalf("expected @must_use error when discarding Result[int], got err=%v diags:\n%s", err, diagsStr)
	}
}
