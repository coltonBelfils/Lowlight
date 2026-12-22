// std/flag — Command-line flag parsing: bool, value, int and float flags with long and short
// names, required flags, subcommands, positional arguments, a `--` terminator, and generated
// `--help` text.
//
// Declare the flags a program accepts on a [`FlagSet`], then [`FlagSet.parse`] the arguments.
// Parsing never panics or exits: an unknown flag, a missing value, a malformed number or a
// missing required flag is an error the program can print, and `-h`/`--help` sets
// [`Flags.help?`] to the help text for the program to print.
//
// ```lowlight
// import "std/flag"
//
// bind main = fn(): {
// 	let build = flag.FlagSet.new()
// 	build.bool_flag("release", "", "build with optimizations")
// 	build.value_flag("output", "o", "where to write the binary")
// 	build.int_flag("jobs", "j", "how many files to compile at once")
//
// 	let fs = flag.FlagSet.new()
// 	fs.describe("tool", "builds things")
// 	fs.bool_flag("verbose", "v", "print more")
// 	fs.command("build", "compile a package", own build)
//
// 	let args = cli_args()
// 	let f = fs.parse(args[1..args.len()]):
// 		default err(e): {
// 			eprintln(e.message())
// 			exit(2)
// 		}
// 	if(f.help? != none): {
// 		print(f.help? ?? "")
// 		exit(0)
// 	}
// 	if(f.command == "build"): {
// 		let b = f.sub() ?? panic("a command always has its flags")
// 		let out = b.value("output") ?? "a.out"
// 		println("jobs=${b.int("jobs") ?? 1} out=$out files=${b.positionals.len()}")
// 	}
// }
// ```
//
// Accepted forms:
// - `--name` for a bool flag; `--name value` or `--name=value` for a value flag;
// - `-n` for a bool flag's short name; `-n value`, `-n=value`, or `-nvalue` for a value flag's;
// - `-name`, with one dash, for a long name, as in `-run TestX`, when it is not a short name;
// - `--` ends flag parsing: everything after it goes to [`Flags.rest`] untouched;
// - `-h` and `--help` ask for help, unless the program declares flags with those names;
// - when the set has commands, the first argument that is not a flag (a lone `-` included) names
//   the command, and the command's own flag set parses everything after it;
// - parsing stops at the first error, so help asked for after a bad argument isn't reached;
// - anything else, including a lone `-`, is a positional argument. Flags and positionals may be
//   mixed in any order.

// What a flag holds.
define _Kind enum [
	toggle,
	text,
	integer,
	decimal,
]

// One declared flag.
define _Spec struct [
	long: string,
	short: string,
	help: string,
	kind: _Kind,
	required: bool,
]

// The key a flag is reported under: its long name, or its short name if it has no long one.
bind _Spec.key = fn(self) string:
	if(self.long.len() > 0): self.long.copy() else: self.short.copy()

// The flag as a user would type it: `--long`, or `-s` if it has no long name.
bind _Spec.display = fn(self) string:
	if(self.long.len() > 0): "--${self.long}" else: "-${self.short}"

// Whether the flag is followed by a value.
bind _Spec.takes_value = fn(self) bool:
	match(self.kind):
		when toggle: false
		when text: true
		when integer: true
		default decimal: true

// The placeholder shown after a value flag in usage lines.
bind _Spec.placeholder = fn(self) string:
	match(self.kind):
		when toggle: ""
		when text: " <value>"
		when integer: " <int>"
		default decimal: " <number>"

// A subcommand: its name, its one-line help, and the flags it accepts.
define _Command struct [
	name: string,
	help: string,
	set: FlagSet,
]

// The set of flags a program or a subcommand accepts.
define FlagSet struct [
	_name: string,
	_about: string,
	_specs: [_Spec],
	_commands: [_Command],
]

// Returns an empty flag set.
bind FlagSet.new = fn() FlagSet: FlagSet[_name: "", _about: "", _specs: [], _commands: []]

// Sets the program name and a one-line description, which [`FlagSet.help`] shows. A command's
// name comes from [`FlagSet.command`] instead.
bind FlagSet.describe = fn(&self, name: string, about: string): {
	self._name = name.copy()
	self._about = about.copy()
}

// Declares a flag that takes no value: present or not. `long` is its name after `--` (`""` for
// none), `short` its one-character name after `-` (`""` for none), and `help` a description.
//
// # Panics
// Panics if both names are empty, `short` is longer than one character, or a name is already
// declared: these are mistakes in the program, not in its input.
bind FlagSet.bool_flag = fn(&self, long: string, short: string, help: string):
	self._declare(long, short, help, _Kind.toggle)

// Declares a flag that takes a value, such as `--output out` or `-o out`. The names are as for
// [`FlagSet.bool_flag`]. The flag may be repeated; [`Flags.values`] returns every value.
//
// # Panics
// Panics if both names are empty, `short` is longer than one character, or a name is already
// declared.
bind FlagSet.value_flag = fn(&self, long: string, short: string, help: string):
	self._declare(long, short, help, _Kind.text)

// Declares a flag whose value must be an integer, such as `--jobs 4`; [`FlagSet.parse`] fails on
// any other value, and [`Flags.int`] reads it. The names are as for [`FlagSet.bool_flag`].
//
// # Panics
// Panics if both names are empty, `short` is longer than one character, or a name is already
// declared.
bind FlagSet.int_flag = fn(&self, long: string, short: string, help: string):
	self._declare(long, short, help, _Kind.integer)

// Declares a flag whose value must be a number, such as `--scale 1.5`; [`FlagSet.parse`] fails
// on any other value, and [`Flags.float`] reads it. The names are as for
// [`FlagSet.bool_flag`].
//
// # Panics
// Panics if both names are empty, `short` is longer than one character, or a name is already
// declared.
bind FlagSet.float_flag = fn(&self, long: string, short: string, help: string):
	self._declare(long, short, help, _Kind.decimal)

bind FlagSet._declare = fn(&self, long: string, short: string, help: string, kind: _Kind): {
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
		kind: kind,
		required: false,
	])
}

// Makes the declared flag `name` (its long name, or its short name if it has no long one)
// required: [`FlagSet.parse`] fails if it is missing, unless help was asked for.
//
// # Panics
// Panics if no flag is declared under `name`.
bind FlagSet.require = fn(&self, name: string): {
	let idx = -1
	for(i, s in self._specs): if(s.key() == name): idx = i
	if(idx < 0): panic("std/flag: can't require undeclared flag `$name`")
	self._specs[idx].required = true
}

// Declares a subcommand `name` that accepts the flags in `set`. When a set has commands, the
// first argument that is not a flag must name one of them; everything after it is parsed by that
// command's set, and [`Flags.command`] and [`Flags.sub`] report it. Commands may nest.
//
// # Panics
// Panics if `name` is empty, starts with `-`, or is already a command.
bind FlagSet.command = fn(&self, name: string, help: string, set: own FlagSet): {
	if(name.len() == 0 or name.starts_with("-")):
		panic("std/flag: command name `$name` must be non-empty and not start with `-`")
	if(self._find_command(name) >= 0): panic("std/flag: command `$name` is declared twice")
	set._name = name.copy()
	if(set._about.len() == 0): set._about = help.copy()
	self._commands.push(_Command[name: name.copy(), help: help.copy(), set: own set])
}

// The usage lines for every declared flag, one per flag, in declaration order, such as
// `  -o, --output <value>  where to write the binary`. Required flags end in `(required)`.
bind FlagSet.usage = fn(self) string: self._usage(false)

// `with_help` adds a line for the built-in `-h, --help` (only the names the program left free).
bind FlagSet._usage = fn(self, with_help: bool) string: {
	let heads: [string] = []
	let helps: [string] = []
	let width = 0
	for(s in self._specs): {
		let h = "  "
		if(s.short.len() > 0): h += "-${s.short}"
		if(s.short.len() > 0 and s.long.len() > 0): h += ", "
		if(s.long.len() > 0): h += "--${s.long}"
		h += s.placeholder()
		if(h.len() > width): width = h.len()
		heads.push(own h)
		helps.push(if(s.required): "${s.help} (required)" else: s.help.copy())
	}
	if(with_help): {
		// `-h` also finds a long flag named `h`, as `_parse` does.
		let short_free = self._find("h", true) < 0 and self._find("h", false) < 0
		let long_free = self._find("help", false) < 0
		if(short_free or long_free): {
			let h = "  "
			if(short_free): h += "-h"
			if(short_free and long_free): h += ", "
			if(long_free): h += "--help"
			if(h.len() > width): width = h.len()
			heads.push(own h)
			helps.push("show this help")
		}
	}
	let out = ""
	for(i, head in heads): {
		out += head
		for(_ in head.len()..width + 2): out.push_byte(u8(32))
		out += helps[i]
		out.push_byte(u8(10))
	}
	out
}

// Generated help text: a usage line, the description, every flag (with `-h, --help`), and every
// command, such as:
//
// ```text
// Usage: tool [flags] <command> [args]
//
// builds things
//
// Flags:
//   -v, --verbose  print more
//   -h, --help     show this help
//
// Commands:
//   build  compile a package
// ```
bind FlagSet.help = fn(self) string: self._help(self._name)

// `path` is the program name followed by the commands that led here, such as `tool build`.
bind FlagSet._help = fn(self, path: string) string: {
	let out = "Usage: "
	if(path.len() > 0): out += "$path "
	out += "[flags]"
	out += if(self._commands.len() > 0): " <command> [args]\n" else: " [args]\n"
	if(self._about.len() > 0): out += "\n${self._about}\n"
	out += "\nFlags:\n"
	out += self._usage(true)
	if(self._commands.len() > 0): {
		out += "\nCommands:\n"
		let width = 0
		for(c in self._commands): if(c.name.len() > width): width = c.name.len()
		for(c in self._commands): {
			out += "  ${c.name}"
			for(_ in c.name.len()..width + 2): out.push_byte(u8(32))
			out += c.help
			out.push_byte(u8(10))
		}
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

// The index of command `name`, or `-1`.
bind FlagSet._find_command = fn(self, name: string) int: {
	for(i, c in self._commands): if(c.name == name): func <- i
	-1
}

// The flags and arguments found by [`FlagSet.parse`].
@derive(Copyable)
define Flags struct [
	// The arguments that are not flags or flag values, in order.
	positionals: [string],
	// The arguments after `--`, untouched.
	rest: [string],
	// The command given, or `""` if none was. Its flags are in [`Flags.sub`].
	command: string,
	// The help text for the program, or for the command it was asked about, when `-h` or
	// `--help` was given; `none` otherwise. Required flags are not checked when it is set.
	help?: ?string,
	// Each flag seen, by key, with its values (empty for bool flags), in order.
	_seen: #[string: [string]],
	// The command's flags: empty, or one element.
	_sub: [Flags],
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

// The last value given for int flag `name`, or `none` if it wasn't given (or isn't an int flag
// and its value isn't an integer).
bind Flags.int = fn(self, name: string) ?int: parse_int(self.value(name) ?? "")

// The last value given for float flag `name`, or `none` if it wasn't given (or isn't a float
// flag and its value isn't a number).
bind Flags.float = fn(self, name: string) ?float: parse_float(self.value(name) ?? "")

// The flags given to [`Flags.command`], or `none` if no command was given.
bind Flags.sub = fn(self) ?Flags:
	if(self._sub.len() == 0): none else: self._sub[0].copy()

// Records one occurrence of flag `key` with `val` (if any).
bind Flags._add = fn(&self, key: string, val?: ?string): {
	let list = self._seen.get(key) ?? []
	if(val? != none): list.push(val?.copy() ?? "")
	self._seen.insert(key.copy(), own list)
}

// Parses `args` (without the program name) against the declared flags.
//
// # Errors
// Fails with a message naming the argument for an unknown flag or command, a value flag with no
// value, a value given to a bool flag (`--release=yes`), an int or float flag whose value isn't
// one, or a required flag that is missing.
bind FlagSet.parse = fn(self, args: [string]) Result[Flags]: self._parse(args, 0, self._name)

bind FlagSet._parse = fn(self, args: [string], start: int, path: string) Result[Flags]: {
	let out = Flags[positionals: [], rest: [], command: "", help?: none, _seen: #[], _sub: []]
	let i = start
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
			if(self._commands.len() == 0): {
				out.positionals.push(own a)
				next <-
			}
			let ci = self._find_command(a)
			if(ci < 0): func <- !.err(Error.new("unknown command `$a`"))
			let sub_path = if(path.len() > 0): "$path $a" else: a.copy()
			let sub = self._commands[ci].set._parse(args, i, sub_path):
				default err(own e): func <- !.err(e)
			out.command = own a
			if(sub.help? != none): {
				out.help? = sub.help?.copy()
				out._sub.push(own sub)
				func <- !.value(own out)
			}
			out._sub.push(own sub)
			while <-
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
				if(j >= 0 and self._specs[j].takes_value()): {
					let v = body[1..body.len()].copy()
					let bad? = self._specs[j]._check(v)
					if(bad? != none): func <- !.err(Error.new(bad? ?? ""))
					out._add(self._specs[j].key(), own v)
					next <-
				}
			}
		}
		if(idx < 0): {
			// The built-in help flag, when the program didn't take the name for itself.
			if(inline_val? == none and (a == "--help" or a == "-help" or a == "-h")): {
				out.help? = self._help(path)
				func <- !.value(own out)
			}
			func <- !.err(Error.new("unknown flag `$a`"))
		}
		let key = self._specs[idx].key()
		if(not self._specs[idx].takes_value()): {
			if(inline_val? != none):
				func <- !.err(Error.new("flag `$name` takes no value, got `$a`"))
			out._add(key, none)
			next <-
		}
		let v = ""
		if(inline_val? != none): v = inline_val? ?? ""
		else: {
			if(i >= args.len()): func <- !.err(Error.new("missing value for flag `$a`"))
			v = args[i].copy()
			i += 1
		}
		let bad? = self._specs[idx]._check(v)
		if(bad? != none): func <- !.err(Error.new(bad? ?? ""))
		out._add(key, own v)
	}
	for(s in self._specs): if(s.required and not out._seen.contains(s.key())):
		func <- !.err(Error.new("missing required flag `${s.display()}`"))
	!.value(own out)
}

// The error message for `v` as this flag's value, or `none` if it is acceptable.
bind _Spec._check = fn(self, v: string) ?string:
	match(self.kind):
		when integer:
			if(parse_int(v) == none): "flag `${self.display()}` expects an integer, got `$v`"
			else: none
		when decimal:
			if(parse_float(v) == none): "flag `${self.display()}` expects a number, got `$v`"
			else: none
		default: none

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

@test("flag validates int and float flags")
bind test_flag_typed = fn(): {
	let fs = FlagSet.new()
	fs.int_flag("jobs", "j", "parallel jobs")
	fs.float_flag("scale", "", "scale factor")
	fs.value_flag("name", "", "a name")
	let f = _parse_ok(fs, ["--jobs", "4", "--scale=1.5", "--name", "x"])
	assert(f.int("jobs") == 4)
	assert(f.float("scale") == 1.5)
	assert(f.int("name") == none and f.int("missing") == none and f.float("missing") == none)
	assert(_parse_ok(fs, ["-j8"]).int("jobs") == 8)
	assert(_parse_ok(fs, ["-j=-3"]).int("jobs") == -3)
	assert(_parse_err(fs, ["--jobs", "four"]) == "flag `--jobs` expects an integer, got `four`")
	assert(_parse_err(fs, ["-jx"]) == "flag `--jobs` expects an integer, got `x`")
	assert(_parse_err(fs, ["--jobs="]) == "flag `--jobs` expects an integer, got ``")
	assert(_parse_err(fs, ["--jobs", " 4"]) == "flag `--jobs` expects an integer, got ` 4`")
	assert(_parse_err(fs, ["--scale", "big"]) == "flag `--scale` expects a number, got `big`")
}

@test("flag reports missing required flags unless help is asked for")
bind test_flag_required = fn(): {
	let fs = FlagSet.new()
	fs.value_flag("output", "o", "output path")
	fs.bool_flag("", "q", "quiet")
	fs.require("output")
	fs.require("q")
	assert(_parse_err(fs, ["-q"]) == "missing required flag `--output`")
	assert(_parse_err(fs, ["-o", "x"]) == "missing required flag `-q`")
	let f = _parse_ok(fs, ["-q", "--output=x"])
	assert(f.value("output") == "x" and f.help? == none)
	let h = _parse_ok(fs, ["--help"])
	assert(h.help? != none)
	assert(fs.usage().split("\n")[0] == "  -o, --output <value>  output path (required)")
}

@test("flag dispatches subcommands and keeps their flags apart")
bind test_flag_commands = fn(): {
	let remote_add = FlagSet.new()
	remote_add.bool_flag("fetch", "f", "fetch after adding")
	let remote = FlagSet.new()
	remote.command("add", "add a remote", own remote_add)
	let build = FlagSet.new()
	build.bool_flag("release", "", "optimize")
	build.int_flag("jobs", "j", "parallel jobs")
	build.require("jobs")
	let fs = FlagSet.new()
	fs.describe("tool", "builds things")
	fs.bool_flag("verbose", "v", "print more")
	fs.command("build", "compile a package", own build)
	fs.command("remote", "manage remotes", own remote)

	let f = _parse_ok(fs, ["-v", "build", "--release", "-j", "2", "main.ll", "--", "-x"])
	assert(f.has("verbose") and f.command == "build" and f.positionals.len() == 0)
	assert(not f.has("release") and f.rest.len() == 0)
	let b = f.sub() ?? panic("no sub")
	assert(b.has("release") and b.int("jobs") == 2 and b.command == "")
	assert(join_strings(b.positionals, "|") == "main.ll" and join_strings(b.rest, "|") == "-x")

	// Nested commands, and a parent flag after the command is the command's to reject.
	let r = _parse_ok(fs, ["remote", "add", "-f", "origin"])
	let ra = (r.sub() ?? panic("no sub")).sub() ?? panic("no nested sub")
	assert(ra.has("fetch") and join_strings(ra.positionals, "|") == "origin")
	assert(_parse_err(fs, ["build", "-v", "-j", "1"]) == "unknown flag `-v`")

	let none_given = _parse_ok(fs, ["-v"])
	assert(none_given.command == "" and none_given.sub() == none)
	assert(_parse_err(fs, ["bulid"]) == "unknown command `bulid`")
	assert(_parse_err(fs, ["build"]) == "missing required flag `--jobs`")
	assert(_parse_err(fs, ["build", "--jobs"]) == "missing value for flag `--jobs`")
}

@test("flag generates --help text for programs and commands")
bind test_flag_help = fn(): {
	let build = FlagSet.new()
	build.bool_flag("release", "", "optimize")
	let fs = FlagSet.new()
	fs.describe("tool", "builds things")
	fs.bool_flag("verbose", "v", "print more")
	fs.command("build", "compile a package", own build)
	fs.command("version", "print the version", FlagSet.new())

	let top = fs.help()
	let want = "Usage: tool [flags] <command> [args]\n\nbuilds things\n\nFlags:\n"
	want += "  -v, --verbose  print more\n  -h, --help     show this help\n\nCommands:\n"
	want += "  build    compile a package\n  version  print the version\n"
	assert(top == want)
	assert(_parse_ok(fs, ["-h"]).help? == top)
	assert(_parse_ok(fs, ["--help", "--nope"]).help? == top)

	// Help for a command bubbles up, and names the command path.
	let f = _parse_ok(fs, ["build", "-help"])
	assert(f.command == "build" and (f.sub() ?? panic("no sub")).help? == f.help?)
	let want_build = "Usage: tool build [flags] [args]\n\ncompile a package\n\nFlags:\n"
	want_build += "  --release   optimize\n  -h, --help  show this help\n"
	assert(f.help? == want_build)

	// A program that declares -h for itself keeps it, and help is only --help.
	let own_h = FlagSet.new()
	own_h.bool_flag("human", "h", "human-readable sizes")
	assert(_parse_ok(own_h, ["-h"]).has("human"))
	assert(_parse_ok(own_h, ["-h"]).help? == none)
	let want_h = "Usage: [flags] [args]\n\nFlags:\n"
	want_h += "  -h, --human  human-readable sizes\n  --help       show this help\n"
	assert(own_h.help() == want_h)
	assert(_parse_err(own_h, ["--help=x"]) == "unknown flag `--help=x`")
	let long_h = FlagSet.new()
	long_h.bool_flag("h", "", "a long flag named h")
	assert(_parse_ok(long_h, ["-h"]).has("h"))
	assert(long_h.help().ends_with("  --h     a long flag named h\n  --help  show this help\n"))
}
