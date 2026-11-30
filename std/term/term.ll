// std/term — ANSI color, text style, and terminal capability helpers.
//
// Provides pure ANSI formatting wrappers (`ansi_style`, `ansi_strip`),
// environment-aware styling (`bold`, `dim`, `underline`, `red`, `green`, `yellow`,
// `blue`, `magenta`, `cyan`, `white`, `gray`, `reset`), and terminal queries
// (`is_tty`, `is_fd_tty`, `TermSize`, `term_size`, `term_size_fd`, `term_width`, `term_height`).

import "std/env"

comptime if(comp.TARGET.os == comp.TargetOs.darwin or comp.TARGET.os == comp.TargetOs.linux): {
	extern isatty as _term_isatty: fn(fd: i32) i32
	extern ll_rt_ioctl_ptr as _term_ioctl_ptr: fn(fd: i32, req: u64, arg: ptr[u8]) i32
	extern pipe as _term_pipe: fn(fds: ptr[i32]) i32
	extern close as _term_close: fn(fd: i32) i32
} else comptime if(comp.TARGET.os == comp.TargetOs.windows): {
	extern GetStdHandle as _term_get_std_handle: fn(std_handle: i32) ptr[u8]
	extern GetConsoleMode as _term_get_console_mode: fn(handle: ptr[u8], mode: ptr[u32]) i32
	extern GetConsoleScreenBufferInfo as _term_get_console_screen_buffer_info: fn(handle: ptr[u8], info: ptr[u8]) i32
}

// Terminal window dimensions in character cells.
define TermSize struct [
	width: int,
	height: int,
]

// ANSI SGR reset sequence.
const ANSI_RESET: string = "\x1b[0m"

// Returns the SGR reset escape sequence (`"\x1b[0m"`), or `""` when colors are disabled.
bind reset = fn() string: if(colors_enabled()): ANSI_RESET.copy() else: ""

// Reports whether file descriptor `fd` (`0` stdin, `1` stdout, `2` stderr) refers to an interactive terminal.
bind is_fd_tty = fn(fd: int) bool: {
	if(fd < 0): func <- false
	comptime if(comp.TARGET.os == comp.TargetOs.darwin or comp.TARGET.os == comp.TargetOs.linux): {
		func <- unsafe _term_isatty(i32(fd)) == i32(1)
	} else comptime if(comp.TARGET.os == comp.TargetOs.windows): {
		let std_id = if(fd == 0): i32(-10) else if(fd == 1): i32(-11) else if(fd == 2): i32(-12) else: i32(0)
		if(std_id == i32(0)): func <- false
		let h = unsafe _term_get_std_handle(std_id)
		if(unsafe is_null(h) or int(unsafe ptr_addr(h)) == -1): func <- false
		let mode = unsafe alloc_raw[u32](1)
		let ok = unsafe _term_get_console_mode(h, mode) != i32(0)
		unsafe free_raw(mode)
		func <- ok
	} else: {
		func <- false
	}
}

// Reports whether standard output (`fd 1`) is attached to an interactive terminal.
bind is_tty = fn() bool: is_fd_tty(1)

// Reports whether standard output (`fd 1`) is attached to an interactive terminal.
bind is_stdout_tty = fn() bool: is_tty()

// Queries the character dimensions (`TermSize`) of the terminal attached to `fd`,
// or returns `none` if `fd` is not a TTY or size lookup fails.
bind term_size_fd = fn(fd: int) ?TermSize: {
	if(fd < 0): func <- none
	comptime if(comp.TARGET.os == comp.TargetOs.darwin or comp.TARGET.os == comp.TargetOs.linux): {
		let req = comptime if(comp.TARGET.os == comp.TargetOs.darwin): u64(0x40087468) else: u64(0x5413)
		let ws = unsafe alloc_raw[u16](4)
		for(i in 0..4): unsafe ptr_write(ptr_add(ws, i), u16(0))
		let rc = unsafe _term_ioctl_ptr(i32(fd), req, unsafe ptr_cast[u8](ws))
		let rows = int(unsafe ptr_read(ws))
		let cols = int(unsafe ptr_read(ptr_add(ws, 1)))
		unsafe free_raw(ws)
		if(rc != i32(0) or cols <= 0 or rows <= 0): func <- none
		func <- TermSize[width: cols, height: rows]
	} else comptime if(comp.TARGET.os == comp.TargetOs.windows): {
		let std_id = if(fd == 0): i32(-10) else if(fd == 1): i32(-11) else if(fd == 2): i32(-12) else: i32(0)
		if(std_id == i32(0)): func <- none
		let h = unsafe _term_get_std_handle(std_id)
		if(unsafe is_null(h) or int(unsafe ptr_addr(h)) == -1): func <- none
		let info = unsafe alloc_raw[u8](22)
		for(i in 0..22): unsafe ptr_write(ptr_add(info, i), u8(0))
		let ok = unsafe _term_get_console_screen_buffer_info(h, info) != i32(0)
		if(not ok): {
			unsafe free_raw(info)
			func <- none
		}
		let left = int(unsafe ptr_read(unsafe ptr_cast[i16](ptr_add(info, 10))))
		let top = int(unsafe ptr_read(unsafe ptr_cast[i16](ptr_add(info, 12))))
		let right = int(unsafe ptr_read(unsafe ptr_cast[i16](ptr_add(info, 14))))
		let bottom = int(unsafe ptr_read(unsafe ptr_cast[i16](ptr_add(info, 16))))
		unsafe free_raw(info)
		let w = right - left + 1
		let h_rows = bottom - top + 1
		if(w <= 0 or h_rows <= 0): func <- none
		func <- TermSize[width: w, height: h_rows]
	} else: {
		func <- none
	}
}

// Queries the character dimensions (`TermSize`) of the terminal on standard output (`fd 1`).
bind term_size = fn() ?TermSize: term_size_fd(1)

// Returns the terminal width in columns for standard output, or `none` if unavailable.
bind term_width = fn() ?int: {
	let sz? = term_size()
	if(sz? == none): func <- none
	let sz = sz? ?? TermSize[width: 0, height: 0]
	sz.width
}

// Returns the terminal height in rows for standard output, or `none` if unavailable.
bind term_height = fn() ?int: {
	let sz? = term_size()
	if(sz? == none): func <- none
	let sz = sz? ?? TermSize[width: 0, height: 0]
	sz.height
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

@test("term: is_tty and terminal dimension queries")
bind test_term_tty_and_size = fn(): {
	assert(is_tty() == is_stdout_tty(), "is_tty matches is_stdout_tty")
	assert(not is_fd_tty(-1), "negative fd is never a tty")
	assert(term_size_fd(-1) == none, "negative fd has no terminal dimensions")

	comptime if(comp.TARGET.os == comp.TargetOs.darwin or comp.TARGET.os == comp.TargetOs.linux): {
		let fds = unsafe alloc_raw[i32](2)
		let rc = unsafe _term_pipe(fds)
		assert(rc == i32(0), "pipe allocation succeeds")
		let rfd = int(unsafe ptr_read(fds))
		let wfd = int(unsafe ptr_read(ptr_add(fds, 1)))
		assert(not is_fd_tty(rfd), "pipe read fd is not a tty")
		assert(not is_fd_tty(wfd), "pipe write fd is not a tty")
		assert(term_size_fd(rfd) == none, "pipe read fd returns none for term_size_fd")
		assert(term_size_fd(wfd) == none, "pipe write fd returns none for term_size_fd")
		let _ = unsafe _term_close(i32(rfd))
		let _ = unsafe _term_close(i32(wfd))
		unsafe free_raw(fds)
	}

	let sz? = term_size()
	let w? = term_width()
	let h? = term_height()
	if(not is_tty()): {
		assert(sz? == none, "non-tty stdout reports none for term_size")
		assert(w? == none, "non-tty stdout reports none for term_width")
		assert(h? == none, "non-tty stdout reports none for term_height")
	} else if(sz? != none): {
		let sz = sz? ?? TermSize[width: 0, height: 0]
		assert(sz.width > 0 and sz.height > 0, "tty terminal dimensions are positive")
		assert(w? == sz.width, "term_width matches term_size().width")
		assert(h? == sz.height, "term_height matches term_size().height")
	}
}
