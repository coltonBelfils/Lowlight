// std/flag — Command-line flag parsing: bool and value flags with long and short names,
// positional arguments, and a `--` terminator.
//
// Declare the flags a program accepts on a [`FlagSet`], then [`FlagSet.parse`] the arguments.
// Parsing never panics or exits: an unknown flag or a missing value is an error the program can
// print.
//
// ```lowlight
// import "std/flag"
//
// bind main = fn(): {
// 	let fs = flag.FlagSet.new()
// 	fs.bool_flag("release", "", "build with optimizations")
// 	fs.value_flag("output", "o", "where to write the binary")
// 	let args = cli_args()
// 	let f = fs.parse(args[1..args.len()]):
// 		default err(e): {
// 			eprintln(e.message())
// 			exit(2)
// 		}
// 	let out = f.value("output") ?? "a.out"
// 	println("release=${f.has("release")} out=$out files=${f.positionals.len()}")
// }
// ```
//
// Accepted forms:
// - `--name` for a bool flag; `--name value` or `--name=value` for a value flag;
// - `-n` for a bool flag's short name; `-n value`, `-n=value`, or `-nvalue` for a value flag's;
// - `-name`, with one dash, for a long name, as in `-run TestX`, when it is not a short name;
// - `--` ends flag parsing: everything after it goes to [`Flags.rest`] untouched;
// - anything else, including a lone `-`, is a positional argument. Flags and positionals may be
//   mixed in any order.

// One declared flag.
define _Spec struct [
	long: string,
	short: string,
	help: string,
	takes_value: bool,
]

// The key a flag is reported under: its long name, or its short name if it has no long one.
bind _Spec.key = fn(self) string:
	if(self.long.len() > 0): self.long.copy() else: self.short.copy()

// The set of flags a program accepts.
define FlagSet struct [
	_specs: [_Spec]
]

// Returns an empty flag set.
bind FlagSet.new = fn() FlagSet: FlagSet[_specs: []]

// Declares a flag that takes no value: present or not. `long` is its name after `--` (`""` for
// none), `short` its one-character name after `-` (`""` for none), and `help` a description.
//
// # Panics
// Panics if both names are empty, `short` is longer than one character, or a name is already
// declared: these are mistakes in the program, not in its input.
bind FlagSet.bool_flag = fn(&self, long: string, short: string, help: string):
	self._declare(long, short, help, false)

// Declares a flag that takes a value, such as `--output out` or `-o out`. The names are as for
// [`FlagSet.bool_flag`]. The flag may be repeated; [`Flags.values`] returns every value.
//
// # Panics
// Panics if both names are empty, `short` is longer than one character, or a name is already
// declared.
bind FlagSet.value_flag = fn(&self, long: string, short: string, help: string):
	self._declare(long, short, help, true)

bind FlagSet._declare = fn(&self, long: string, short: string, help: string, takes_value: bool): {
	if(long.len() == 0 and short.len() == 0): panic("std/flag: a flag needs a long or a short name")
	if(short.len() > 1): panic("std/flag: short flag name `$short` must be one character")
	if(long.starts_with("-") or short == "-" or long.contains("=") or short == "="):
		panic("std/flag: flag names can't start with `-` or contain `=`")
	for(s in self._specs): {
		if(long.len() > 0 and (s.long == long or s.short == long)):
			panic("std/flag: flag `$long` is declared twice")
		if(short.len() > 0 and (s.short == short or s.long == short)):
			panic("std/flag: flag `$short` is declared twice")
	}
	self._specs.push(_Spec[
		long: long.copy(),
		short: short.copy(),
		help: help.copy(),
		takes_value: takes_value,
	])
}

// The usage lines for every declared flag, one per flag, in declaration order, such as
// `  -o, --output <value>  where to write the binary`.
bind FlagSet.usage = fn(self) string: {
	let heads: [string] = []
	let width = 0
	for(s in self._specs): {
		let h = "  "
		if(s.short.len() > 0): h += "-${s.short}"
		if(s.short.len() > 0 and s.long.len() > 0): h += ", "
		if(s.long.len() > 0): h += "--${s.long}"
		if(s.takes_value): h += " <value>"
		if(h.len() > width): width = h.len()
		heads.push(own h)
	}
	let out = ""
	for(i, s in self._specs): {
		out += heads[i]
		for(_ in heads[i].len()..width + 2): out.push_byte(u8(32))
		out += s.help
		out.push_byte(u8(10))
	}
	out
}

// The index of the flag named `name` (long or short), or `-1`.
bind FlagSet._find = fn(self, name: string, short: bool) int: {
	for(i, s in self._specs): {
		if(short and s.short.len() > 0 and s.short == name): func <- i
		if(not short and s.long.len() > 0 and s.long == name): func <- i
	}
	-1
}

// The flags and arguments found by [`FlagSet.parse`].
define Flags struct [
	// The arguments that are not flags or flag values, in order.
	positionals: [string],
	// The arguments after `--`, untouched.
	rest: [string],
	// Each flag seen, by key, with its values (empty for bool flags), in order.
	_seen: #[string: [string]],
]

// Reports whether flag `name` (its long name, or its short name if it has no long one) was given.
bind Flags.has = fn(self, name: string) bool: self._seen.contains(name)

// The last value given for value flag `name`, or `none` if it wasn't given.
bind Flags.value = fn(self, name: string) ?string: {
	let list = self._seen.get(name) ?? []
	if(list.len() == 0): none else: list[list.len() - 1].copy()
}

// Every value given for value flag `name`, in order; empty if it wasn't given.
bind Flags.values = fn(self, name: string) [string]: (self._seen.get(name) ?? []).copy()

// Records one occurrence of flag `key` with `val` (if any).
bind Flags._add = fn(&self, key: string, val?: ?string): {
	let list = self._seen.get(key) ?? []
	if(val? != none): list.push(val?.copy() ?? "")
	self._seen.insert(key.copy(), own list)
}

// Parses `args` (without the program name) against the declared flags.
//
// # Errors
// Fails with a message naming the argument for an unknown flag, a value flag with no value, or
// a value given to a bool flag (`--release=yes`).
bind FlagSet.parse = fn(self, args: [string]) Result[Flags]: {
	let out = Flags[positionals: [], rest: [], _seen: #[]]
	let i = 0
	while(i < args.len()): {
		let a = args[i].copy()
		i += 1
		if(a == "--"): {
			while(i < args.len()): {
				out.rest.push(args[i].copy())
				i += 1
			}
			while <-
		}
		if(a.len() < 2 or not a.starts_with("-")): {
			out.positionals.push(own a)
			next <-
		}

		// Split `--name=value` / `-n=value`.
		let long_form = a.starts_with("--")
		let body = if(long_form): a[2..a.len()].copy() else: a[1..a.len()].copy()
		let eq = body.index_of("=") ?? -1
		let name = if(eq >= 0): body[0..eq].copy() else: body.copy()
		let inline_val?: ?string = if(eq >= 0): body[eq + 1..body.len()].copy() else: none

		let idx = -1
		if(long_form): idx = self._find(name, false)
		else: {
			idx = self._find(name, true)
			if(idx < 0): idx = self._find(name, false)

			// `-ovalue`: a value flag's short name followed directly by its value, which may itself
			// contain `=` (`-oa=b` is `a=b`); `-o=b` was split above.
			if(idx < 0 and eq != 1 and body.len() > 1): {
				let first = body[0..1].copy()
				let j = self._find(first, true)
				if(j >= 0 and self._specs[j].takes_value): {
					out._add(self._specs[j].key(), body[1..body.len()].copy())
					next <-
				}
			}
		}
		if(idx < 0): func <- err(Error.new("unknown flag `$a`"))
		let key = self._specs[idx].key()
		if(not self._specs[idx].takes_value): {
			if(inline_val? != none): func <- err(Error.new("flag `$name` takes no value, got `$a`"))
			out._add(key, none)
			next <-
		}
		if(inline_val? != none): {
			out._add(key, inline_val?)
			next <-
		}
		if(i >= args.len()): func <- err(Error.new("missing value for flag `$a`"))
		out._add(key, args[i].copy())
		i += 1
	}
	value(own out)
}

// -----------------------------------------------------------------------------
// Tests
// -----------------------------------------------------------------------------

@test_only
bind _cli_flags = fn() FlagSet: {
	let fs = FlagSet.new()
	fs.bool_flag("release", "", "build with optimizations")
	fs.bool_flag("verbose", "v", "print more")
	fs.value_flag("output", "o", "where to write the binary")
	fs.value_flag("backend", "", "llvm or c11")
	fs.value_flag("run", "", "only run matching tests")
	fs.value_flag("", "p", "package")
	fs
}

@test_only
bind _parse_ok = fn(fs: FlagSet, args: [string]) Flags:
	fs.parse(args):
		default err(e): panic("unexpected parse error: ${e.message()}")

@test_only
bind _parse_err = fn(fs: FlagSet, args: [string]) string:
	match(fs.parse(args)):
		when value(_): "parsed"
		default err(e): e.message()

@test("flag parses long, short, and inline forms, positionals, and the -- terminator")
bind test_flag_parse_forms = fn(): {
	let fs = _cli_flags()
	let f = _parse_ok(
		fs,
		[
			"build",
			"--release",
			"-o",
			"out",
			"main.ll",
			"--backend=c11",
			"-v",
			"--",
			"-x",
			"--release",
		],
	)
	assert(f.has("release") and f.has("verbose") and f.has("output") and f.has("backend"))
	assert(not f.has("run") and not f.has("p"))
	assert(f.value("output") == "out")
	assert(f.value("backend") == "c11")
	assert(f.value("release") == none)
	assert(join_strings(f.positionals, "|") == "build|main.ll")
	assert(join_strings(f.rest, "|") == "-x|--release")

	let g = _parse_ok(
		fs,
		[
			"-oa.out",
			"-o=b.out",
			"--output",
			"c.out",
			"-run",
			"TestX",
			"-p",
			"pkg",
			"-",
			"--backend=",
		],
	)
	assert(join_strings(g.values("output"), "|") == "a.out|b.out|c.out")
	assert(g.value("output") == "c.out")
	assert(g.value("run") == "TestX")
	assert(g.value("p") == "pkg")
	assert(g.value("backend") == "")
	assert(join_strings(g.positionals, "|") == "-")
	assert(g.values("verbose").len() == 0)

	// An attached short value may contain `=`.
	let k = _parse_ok(fs, ["-oa=b", "-o=c=d"])
	assert(join_strings(k.values("output"), "|") == "a=b|c=d")
	assert(_parse_err(fs, ["-vx=1"]) == "unknown flag `-vx=1`")

	// A value that looks like a flag is still taken as the value.
	let h = _parse_ok(fs, ["--output", "--release"])
	assert(h.value("output") == "--release" and not h.has("release"))

	let empty_args: [string] = []
	let e = _parse_ok(fs, empty_args)
	assert(e.positionals.len() == 0 and e.rest.len() == 0 and not e.has("release"))
}

@test("flag reports unknown flags, missing values, and values on bool flags")
bind test_flag_parse_errors = fn(): {
	let fs = _cli_flags()
	assert(_parse_err(fs, ["--nope"]) == "unknown flag `--nope`")
	assert(_parse_err(fs, ["-x"]) == "unknown flag `-x`")
	assert(_parse_err(fs, ["--o", "x"]) == "unknown flag `--o`")
	assert(_parse_err(fs, ["-vx"]) == "unknown flag `-vx`")
	assert(_parse_err(fs, ["--output"]) == "missing value for flag `--output`")
	assert(_parse_err(fs, ["main.ll", "-o"]) == "missing value for flag `-o`")
	assert(
		_parse_err(fs, ["--release=yes"]) == "flag `release` takes no value, got `--release=yes`"
	)
	assert(_parse_err(fs, ["-v=1"]) == "flag `v` takes no value, got `-v=1`")

	// Hostile input never panics.
	for(a in [
		"",
		"-",
		"--",
		"---",
		"--=",
		"-=",
		"=",
		"--\x00",
		"-\u{1F600}",
		"--release=",
		"-o\u{1F600}",
	]): {
		let _ = fs.parse([a.copy()])
		let _ = fs.parse([a.copy(), a.copy()])
	}
}

@test("flag usage lists each flag with its names and help")
bind test_flag_usage = fn(): {
	let fs = FlagSet.new()
	fs.bool_flag("release", "", "optimize")
	fs.value_flag("output", "o", "output path")
	fs.bool_flag("", "v", "verbose")
	let lines = fs.usage().split("\n")
	assert(lines.len() == 4 and lines[3] == "")
	assert(lines[0] == "  --release             optimize")
	assert(lines[1] == "  -o, --output <value>  output path")
	assert(lines[2] == "  -v                    verbose")
}
