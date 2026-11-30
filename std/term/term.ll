// std/term — ANSI color and text style helpers.
//
// Provides pure ANSI formatting wrappers (`ansi_style`, `ansi_strip`) alongside
// environment-aware helpers (`bold`, `dim`, `underline`, `red`, `green`, `yellow`,
// `blue`, `magenta`, `cyan`, `white`, `gray`, `reset`) that respect `NO_COLOR`,
// `CLICOLOR`, `CLICOLOR_FORCE`, `TERM=dumb`, and TTY detection on stdout.

import "std/env"

comptime if(comp.TARGET.os == comp.TargetOs.darwin or comp.TARGET.os == comp.TargetOs.linux): {
	extern isatty as _term_isatty: fn(fd: i32) i32
}

// ANSI SGR reset sequence.
const ANSI_RESET: string = "\x1b[0m"

// Returns the SGR reset escape sequence (`"\x1b[0m"`), or `""` when colors are disabled.
bind reset = fn() string: if(colors_enabled()): ANSI_RESET.copy() else: ""

// Reports whether standard output (`fd 1`) is attached to an interactive terminal.
bind is_stdout_tty = fn() bool: {
	comptime if(comp.TARGET.os == comp.TargetOs.darwin or comp.TARGET.os == comp.TargetOs.linux): {
		func <- unsafe _term_isatty(i32(1)) == i32(1)
	} else: {
		func <- false
	}
}

// Reports whether ANSI colors/styles should be emitted.
// Honors `NO_COLOR` (non-empty disables even if forced), `TERM=dumb`,
// `CLICOLOR_FORCE` (non-empty and not `"0"` enables), `CLICOLOR=0`, and TTY status.
bind colors_enabled = fn() bool: {
	let no_color = env.get_env("NO_COLOR") ?? ""
	if(no_color.len() > 0): func <- false

	let term = env.get_env("TERM") ?? ""
	if(term == "dumb"): func <- false

	let force = env.get_env("CLICOLOR_FORCE") ?? ""
	if(force.len() > 0 and force != "0"): func <- true

	let clicolor = env.get_env("CLICOLOR") ?? ""
	if(clicolor == "0"): func <- false

	is_stdout_tty()
}

// Unconditionally wraps `s` in `\x1b[<code>m...\x1b[0m` ANSI SGR sequences.
const ansi_style = fn(code: string, s: string) string: "\x1b[${code}m${s}\x1b[0m"

// Conditionally wraps `s` with `\x1b[<code>m...\x1b[0m` when `colors_enabled()` is `true`.
bind style = fn(code: string, s: string) string:
	if(colors_enabled()): ansi_style(code, s) else: s.copy()

// Removes ANSI CSI escape sequences (`\x1b[...<letter>`) from `s`.
const ansi_strip = fn(s: string) string: {
	let out = string.with_capacity(s.len())
	let i = 0
	let n = s.len()
	for(i < n): {
		let b = s.byte_at(i)
		if(b == u8(27) and i + 1 < n and s.byte_at(i + 1) == u8(91)): {
			let j = i + 2
			for(j < n): {
				let c = s.byte_at(j)
				if(c >= u8(64) and c <= u8(126)): {
					j += 1
					for <-
				}
				j += 1
			}
			i = j
		} else: {
			out.push_byte(b)
			i += 1
		}
	}
	out
}

// Formats `s` as bold text when terminal styling is enabled.
bind bold = fn(s: string) string: style("1", s)

// Formats `s` as dim/faint text when terminal styling is enabled.
bind dim = fn(s: string) string: style("2", s)

// Formats `s` as underlined text when terminal styling is enabled.
bind underline = fn(s: string) string: style("4", s)

// Formats `s` in ANSI red (`31`) when terminal styling is enabled.
bind red = fn(s: string) string: style("31", s)

// Formats `s` in ANSI green (`32`) when terminal styling is enabled.
bind green = fn(s: string) string: style("32", s)

// Formats `s` in ANSI yellow (`33`) when terminal styling is enabled.
bind yellow = fn(s: string) string: style("33", s)

// Formats `s` in ANSI blue (`34`) when terminal styling is enabled.
bind blue = fn(s: string) string: style("34", s)

// Formats `s` in ANSI magenta (`35`) when terminal styling is enabled.
bind magenta = fn(s: string) string: style("35", s)

// Formats `s` in ANSI cyan (`36`) when terminal styling is enabled.
bind cyan = fn(s: string) string: style("36", s)

// Formats `s` in ANSI white (`37`) when terminal styling is enabled.
bind white = fn(s: string) string: style("37", s)

// Formats `s` in ANSI bright black / gray (`90`) when terminal styling is enabled.
bind gray = fn(s: string) string: style("90", s)

// -----------------------------------------------------------------------------
// Inline Unit Tests
// -----------------------------------------------------------------------------

@test("term: ANSI styling, CLICOLOR_FORCE, NO_COLOR, and ansi_strip")
bind test_term_styling = fn(): {
	let prev_no_color? = env.get_env("NO_COLOR")
	let prev_force? = env.get_env("CLICOLOR_FORCE")
	let prev_term? = env.get_env("TERM")

	let _ = env.unset_env("NO_COLOR")
	let _ = env.unset_env("TERM")
	let _ = env.set_env("CLICOLOR_FORCE", "1")
	assert(colors_enabled(), "CLICOLOR_FORCE=1 enables colors")
	assert(bold("hi") == "\x1b[1mhi\x1b[0m", "bold wraps with SGR 1")
	assert(dim("hi") == "\x1b[2mhi\x1b[0m", "dim wraps with SGR 2")
	assert(underline("hi") == "\x1b[4mhi\x1b[0m", "underline wraps with SGR 4")
	assert(red("err") == "\x1b[31merr\x1b[0m", "red wraps with SGR 31")
	assert(green("ok") == "\x1b[32mok\x1b[0m", "green wraps with SGR 32")
	assert(yellow("warn") == "\x1b[33mwarn\x1b[0m", "yellow wraps with SGR 33")
	assert(blue("info") == "\x1b[34minfo\x1b[0m", "blue wraps with SGR 34")
	assert(magenta("tag") == "\x1b[35mtag\x1b[0m", "magenta wraps with SGR 35")
	assert(cyan("link") == "\x1b[36mlink\x1b[0m", "cyan wraps with SGR 36")
	assert(gray("note") == "\x1b[90mnote\x1b[0m", "gray wraps with SGR 90")
	assert(reset() == "\x1b[0m", "reset returns SGR 0 when enabled")

	let combined = "${bold(red("error"))}: ${cyan("main.ll")}"
	assert(ansi_strip(combined) == "error: main.ll", "ansi_strip removes all SGR codes")

	let _ = env.set_env("NO_COLOR", "1")
	assert(not colors_enabled(), "NO_COLOR overrides CLICOLOR_FORCE")
	assert(red("err") == "err", "red returns plain text when NO_COLOR is set")
	assert(bold("hi") == "hi", "bold returns plain text when NO_COLOR is set")
	assert(reset() == "", "reset returns empty string when NO_COLOR is set")
	assert(ansi_style("31", "forced") == "\x1b[31mforced\x1b[0m", "ansi_style always emits ANSI")

	if(prev_no_color? != none): {
		let _ = env.set_env("NO_COLOR", prev_no_color? ?? "")
	} else: {
		let _ = env.unset_env("NO_COLOR")
	}
	if(prev_force? != none): {
		let _ = env.set_env("CLICOLOR_FORCE", prev_force? ?? "")
	} else: {
		let _ = env.unset_env("CLICOLOR_FORCE")
	}
	if(prev_term? != none): {
		let _ = env.set_env("TERM", prev_term? ?? "")
	} else: {
		let _ = env.unset_env("TERM")
	}
}
