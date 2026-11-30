// std/path — Pure POSIX path manipulation helpers.
//
// Provides `path_join`, `path_dirname`, `path_basename`, `path_ext`, and
// `path_is_abs` with const-compatible semantics.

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
