// std/path — Pure POSIX path manipulation helpers.
//
// Provides `path_join`, `path_dirname`, `path_basename`, `path_ext`, `path_is_abs`,
// `path_normalize`, and `path_rel` with const-compatible semantics.

// Reports whether `path` begins with `'/'`.
const path_is_abs = fn(path: string) bool: path.len() > 0 and path[0] == u8(47)

// Joins two path segments with `'/'`, avoiding duplicate boundary slashes and
// ignoring empty segments.
const path_join = fn(a: string, b: string) string: {
	if(a.len() == 0): func <- b.copy()
	if(b.len() == 0): func <- a.copy()

	let a_end = a.len()
	for(a_end > 1 and a[a_end - 1] == u8(47)): a_end -= 1

	let b_start = 0
	for(b_start < b.len() and b[b_start] == u8(47)): b_start += 1

	if(b_start >= b.len()): func <- a[0..a_end]

	let left = a[0..a_end]
	let right = b[b_start..b.len()]
	if(left == "/"): "/${right}" else: "${left}/${right}"
}

// Returns all but the last component of `path`, or `"."` when `path` has no directory separator.
// Trailing slashes are ignored except for `"/"`.
const path_dirname = fn(path: string) string: {
	if(path.len() == 0): func <- "."
	let end = path.len()
	for(end > 0 and path[end - 1] == u8(47)): end -= 1
	if(end == 0): func <- "/"

	let i = end - 1
	while(i >= 0): {
		if(path[i] == u8(47)): {
			let d = i
			for(d > 0 and path[d - 1] == u8(47)): d -= 1
			if(d == 0): func <- "/"
			func <- path[0..d]
		}
		i -= 1
	}
	"."
}

// Returns the final component of `path` (ignoring trailing slashes), `"/"` for root,
// or `""` for an empty path.
const path_basename = fn(path: string) string: {
	if(path.len() == 0): func <- ""
	let end = path.len()
	for(end > 0 and path[end - 1] == u8(47)): end -= 1
	if(end == 0): func <- "/"

	let i = end - 1
	while(i >= 0): {
		if(path[i] == u8(47)): func <- path[i + 1..end]
		i -= 1
	}
	path[0..end]
}

// Returns the file extension (including leading `'.'`) of the final path component,
// or `""` when absent. Leading-dot filenames (such as `".gitignore"`) have no extension.
const path_ext = fn(path: string) string: {
	let base = path_basename(path)
	if(base.len() == 0 or base == "/" or base == "." or base == ".."): func <- ""
	let i = base.len() - 1
	while(i > 0): {
		if(base[i] == u8(46)): func <- base[i..base.len()]
		i -= 1
	}
	""
}

const _path_split_clean = fn(clean: string) [string]: {
	let out: [string] = []
	if(clean.len() == 0 or clean == "." or clean == "/"): func <- out
	let n = clean.len()
	let start = 0
	for(i in 0..(n + 1)): {
		if(i == n or clean[i] == u8(47)): {
			if(i > start): {
				let seg = clean[start..i]
				out.push(own seg)
			}
			start = i + 1
		}
	}
	out
}

// Lexically normalizes `path` by collapsing redundant slashes, removing `.` segments,
// and resolving `..` segments where possible. Returns `"."` when the result is empty.
const path_normalize = fn(path: string) string: {
	if(path.len() == 0): func <- "."
	let is_abs = path_is_abs(path)
	let segs: [string] = []
	let n = path.len()
	let start = 0
	for(i in 0..(n + 1)): {
		if(i == n or path[i] == u8(47)): {
			if(i > start): {
				let seg = path[start..i]
				if(seg == "."): {
					// Skip current-directory markers.
				} else if(seg == ".."): {
					if(segs.len() > 0 and segs[segs.len() - 1] != ".."): {
						let _ = segs.pop()
					} else if(not is_abs): {
						segs.push("..")
					}
				} else: {
					segs.push(own seg)
				}
			}
			start = i + 1
		}
	}
	if(segs.len() == 0): func <- if(is_abs): "/" else: "."
	let out = string.with_capacity(path.len())
	if(is_abs): out.push_byte(u8(47))
	for(idx in 0..segs.len()): {
		if(idx > 0): out.push_byte(u8(47))
		out.push(segs[idx])
	}
	out
}

// Returns a relative path that reaches `target` when interpreted from `base` via lexical comparison.
//
// # Errors
// Returns [`Result.err`] if one path is absolute and the other is relative, or if `target`
// cannot be made lexically relative to `base` (such as when `base` has leading `..` segments
// not shared by `target`).
const path_rel = fn(base: string, target: string) Result[string]: {
	let clean_base = path_normalize(base)
	let clean_target = path_normalize(target)
	if(path_is_abs(clean_base) != path_is_abs(clean_target)):
		func <- !.err(Error.new("path_rel: cannot compute relative path between absolute and relative paths"))
	if(clean_base == clean_target): func <- !.value(".")

	let b_segs = _path_split_clean(clean_base)
	let t_segs = _path_split_clean(clean_target)
	let common = 0
	while(common < b_segs.len() and common < t_segs.len() and b_segs[common] == t_segs[common]):
		common += 1

	if(common < b_segs.len() and b_segs[common] == ".."):
		func <- !.err(Error.new("path_rel: cannot make target relative to base"))

	let parts: [string] = []
	for(_ in common..b_segs.len()): parts.push("..")
	for(i in common..t_segs.len()): {
		let s = t_segs[i].copy()
		parts.push(own s)
	}
	if(parts.len() == 0): func <- !.value(".")

	let out = string.with_capacity(clean_target.len() + 16)
	for(i in 0..parts.len()): {
		if(i > 0): out.push_byte(u8(47))
		out.push(parts[i])
	}
	!.value(own out)
}

// -----------------------------------------------------------------------------
// Inline Unit Tests
// -----------------------------------------------------------------------------

@test("path: is_abs, join, dirname, basename, ext edge cases")
bind test_path_helpers = fn(): {
	assert(path_is_abs("/"), "root is absolute")
	assert(path_is_abs("/usr/bin"), "/usr/bin is absolute")
	assert(not path_is_abs(""), "empty path is not absolute")
	assert(not path_is_abs("foo/bar"), "relative path is not absolute")

	assert(path_join("", "bar") == "bar", "join empty left")
	assert(path_join("foo", "") == "foo", "join empty right")
	assert(path_join("", "") == "", "join both empty")
	assert(path_join("/", "etc") == "/etc", "join root and child")
	assert(path_join("/usr/local/", "bin") == "/usr/local/bin", "join strips trailing slash")
	assert(path_join("a/", "/b") == "a/b", "join collapses boundary slashes")
	assert(path_join("a", "/") == "a", "join slash-only right segment")

	assert(path_dirname("") == ".", "dirname empty")
	assert(path_dirname("/") == "/", "dirname root")
	assert(path_dirname("///") == "/", "dirname repeated root slashes")
	assert(path_dirname("/foo") == "/", "dirname single top-level entry")
	assert(path_dirname("/foo/bar/") == "/foo", "dirname ignores trailing slash")
	assert(path_dirname("foo") == ".", "dirname bare filename")
	assert(path_dirname(".gitignore") == ".", "dirname dotfile")

	assert(path_basename("") == "", "basename empty")
	assert(path_basename("/") == "/", "basename root")
	assert(path_basename("/foo/bar/") == "bar", "basename trailing slash")
	assert(path_basename("foo") == "foo", "basename bare filename")
	assert(path_basename("/.env") == ".env", "basename dotfile")

	assert(path_ext("") == "", "ext empty")
	assert(path_ext("/") == "", "ext root")
	assert(path_ext(".") == "", "ext dot")
	assert(path_ext("..") == "", "ext dotdot")
	assert(path_ext(".gitignore") == "", "ext dotfile without second dot")
	assert(path_ext(".env.local") == ".local", "ext dotfile with extension")
	assert(path_ext("/dir.v1/file") == "", "ext ignores dots in parent dirs")
	assert(path_ext("/dir/archive.tar.gz") == ".gz", "ext returns final extension")
	assert(path_ext("main.ll/") == ".ll", "ext handles trailing slash")
}

@test("path: normalize collapses slashes, dots, and dot-dots")
bind test_path_normalize = fn(): {
	assert(path_normalize("") == ".", "empty normalizes to '.'")
	assert(path_normalize(".") == ".", "'.' stays '.'")
	assert(path_normalize("./") == ".", "'./' normalizes to '.'")
	assert(path_normalize("/") == "/", "'/' stays '/'")
	assert(path_normalize("///") == "/", "'///' normalizes to '/'")
	assert(path_normalize("/..") == "/", "'/..' clamps at root")
	assert(path_normalize("/../..") == "/", "'/../..' clamps at root")
	assert(path_normalize("/a/b/../c/./d/") == "/a/c/d", "normalizes mixed segments")
	assert(path_normalize("a/b/../c") == "a/c", "normalizes relative '..'")
	assert(path_normalize("a/..") == ".", "single segment cancelled to '.'")
	assert(path_normalize("a/../..") == "..", "excess '..' retained for relative path")
	assert(path_normalize("../a/b/..") == "../a", "preserves leading '..' in relative path")
	assert(path_normalize("../../a") == "../../a", "preserves multiple leading '..'")
	assert(path_normalize("a//b///c") == "a/b/c", "collapses repeated inner slashes")
}

@test("path: path_rel computes relative paths and rejects incompatible roots")
bind test_path_rel = fn(): {
	assert((path_rel("/a/b", "/a/b"): default panic) == ".", "identical absolute paths")
	assert((path_rel("a/b", "a/b"): default panic) == ".", "identical relative paths")
	assert((path_rel("/a/b", "/a/b/c/d"): default panic) == "c/d", "descendant path")
	assert((path_rel("/a/b/c", "/a/d/e"): default panic) == "../../d/e", "sibling branch")
	assert((path_rel("/", "/a/b"): default panic) == "a/b", "from root to path")
	assert((path_rel("/a/b", "/"): default panic) == "../..", "from path to root")
	assert((path_rel(".", "a/b"): default panic) == "a/b", "from dot to relative child")
	assert((path_rel("a/b", "."): default panic) == "../..", "from relative child to dot")
	assert((path_rel("a", "../b"): default panic) == "../../b", "from child to parent sibling")
	assert((path_rel("../a", "../b"): default panic) == "../b", "shared leading '..'")

	assert(path_rel("/a", "b").is_err(), "rejects abs base with rel target")
	assert(path_rel("a", "/b").is_err(), "rejects rel base with abs target")
	assert(path_rel("../a", "b").is_err(), "rejects leading '..' in base not in target")
}
