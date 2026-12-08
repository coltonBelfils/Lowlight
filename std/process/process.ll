// std/process — Run programs directly, without a shell.
//
// [`Command`] describes one program run: the program, its arguments, its working directory, and
// its environment. Build one with [`Command.new`] and the setter methods, then run it with
// [`Command.status`], or start it with [`Command.spawn`] and carry on while it runs. Arguments go
// to the program exactly as given: nothing is split on spaces or expanded by a shell, so untrusted
// values are safe to pass.
//
// ```lowlight
// import "std/process"
//
// bind main = fn(): {
// 	let cmd = process.Command.new("git")
// 	cmd.args(["log", "--oneline", "-n", "5"])
// 	cmd.cwd("/path/to/repo")
// 	cmd.env("GIT_PAGER", "cat")
// 	let st = cmd.status() ?? process.ExitStatus[exit_code: -1]
// 	println(st.ok())
// }
// ```

import "std/env"
import "std/fs"
import "std/os"

comptime if(comp.TARGET.os == comp.TargetOs.darwin or comp.TARGET.os == comp.TargetOs.linux): {
	extern fork as _proc_fork: fn() i32
	extern execve as _proc_execve: fn(path: ptr[u8], argv: ptr[ptr[u8]], envp: ptr[ptr[u8]]) i32
	extern _exit as _proc_exit: fn(code: i32)
	extern chdir as _proc_chdir: fn(path: ptr[u8]) i32
	extern pipe as _proc_pipe: fn(fds: ptr[i32]) i32
	extern read as _proc_read: fn(fd: i32, buf: ptr[u8], count: int) int
	extern write as _proc_write: fn(fd: i32, buf: ptr[u8], count: int) int
	extern close as _proc_close: fn(fd: i32) i32
	extern waitpid as _proc_waitpid: fn(pid: i32, status: ptr[i32], options: i32) i32
	extern access as _proc_access: fn(path: ptr[u8], mode: i32) i32
	extern dup2 as _proc_dup2: fn(from: i32, to: i32) i32
	extern kill as _proc_kill: fn(pid: i32, sig: i32) i32
	extern poll as _proc_poll: fn(fds: ptr[_PollFd], count: int, timeout_ms: i32) i32
	extern ll_rt_fcntl as _proc_fcntl: fn(fd: i32, cmd: i32, arg: i32) i32
}

// C's `struct pollfd`.
define _PollFd struct [
	fd: i32,
	events: i16,
	revents: i16,
]

// -----------------------------------------------------------------------------
// Exit status
// -----------------------------------------------------------------------------

// How a finished program ended.
define ExitStatus struct [
	// Exit code (`0` to `255`), or `-1` if the program was killed by a signal.
	exit_code: int,
	// The signal that terminated the program (`9` for `SIGKILL`), or `0` if it exited normally.
	signal: int = 0,
]

// Reports whether the program exited cleanly with status `0`.
bind ExitStatus.ok = fn(self) bool: self.exit_code == 0

// Reports whether the program was terminated by a signal rather than exiting.
bind ExitStatus.signaled = fn(self) bool: self.signal != 0

// Decodes a `waitpid` status word.
bind _exit_status_from_wait = fn(st: int) ExitStatus: {
	let sig = st & 127
	if(sig == 0): ExitStatus[exit_code: st >> 8 & 255] else: ExitStatus[exit_code: -1, signal: sig]
}

// -----------------------------------------------------------------------------
// Command
// -----------------------------------------------------------------------------

// A description of a program to run: the program, its arguments, working directory, and
// environment.
//
// The program inherits this process's standard input, output, and error, unless
// [`Command.capture_output`] redirects the last two. By default it also inherits this process's
// working directory and environment; [`Command.cwd`], [`Command.env`],
// [`Command.env_remove`], and [`Command.clear_env`] change that for the child only.
//
// A program name without a `/` is looked up in the directories of `PATH`: the child's `PATH` if
// the command sets one, otherwise this process's.
define Command struct [
	_program: string,
	_args: [string],
	_cwd?: ?string,
	_env_set: #[string: string],
	_env_unset: [string],
	_clear_env: bool,
	_capture: bool = false,
]

// Returns a command that runs `program` with no arguments.
bind Command.new = fn(program: string) Command: Command[
	_program: program.copy(),
	_args: [],
	_cwd?: none,
	_env_set: #[],
	_env_unset: [],
	_clear_env: false,
]

// Appends one argument.
bind Command.arg = fn(&self, a: string): self._args.push(a.copy())

// Appends each of `list` as an argument, in order.
bind Command.args = fn(&self, list: [string]): for(a in list): self._args.push(a.copy())

// Runs the program in directory `dir` instead of this process's working directory. A relative
// program path (one containing `/`) is resolved against `dir`.
bind Command.cwd = fn(&self, dir: string): {
	self._cwd? = dir.copy()
}

// Sets environment variable `key` to `val` for the child. This overrides an earlier
// [`Command.env_remove`] of the same key, and survives [`Command.clear_env`].
bind Command.env = fn(&self, key: string, val: string): {
	self._remove_unset(key)
	self._env_set.insert(key.copy(), val.copy())
}

// Removes environment variable `key` from the child's environment, including a value set
// earlier with [`Command.env`].
bind Command.env_remove = fn(&self, key: string): {
	let _ = self._env_set.remove(key)
	self._remove_unset(key)
	self._env_unset.push(key.copy())
}

// Starts the child with an empty environment instead of a copy of this process's. Variables set
// with [`Command.env`], before or after this call, are still passed.
bind Command.clear_env = fn(&self): {
	self._clear_env = true
	self._env_unset.clear()
}

// Captures what the program writes to standard output and standard error, instead of letting it
// write to this process's. Collect it with [`Child.wait_with_output`].
bind Command.capture_output = fn(&self): {
	self._capture = true
}

bind Command._remove_unset = fn(&self, key: string): {
	let kept: [string] = []
	for(k in self._env_unset): if(k != key): kept.push(k.copy())
	self._env_unset = own kept
}

// The program the command runs, as given to [`Command.new`].
bind Command.program = fn(self) string: self._program.copy()

// The full argument vector the child receives: the program followed by its arguments.
bind Command.argv = fn(self) [string]: {
	let out: [string] = [self._program.copy()]
	for(a in self._args): out.push(a.copy())
	out
}

// The working directory set with [`Command.cwd`], or `none` to inherit this process's.
bind Command.dir = fn(self) ?string: self._cwd?.copy()

// The environment the child would start with if run now: this process's environment (unless
// [`Command.clear_env`] was called) with this command's removals and additions applied.
bind Command.child_env = fn(self) #[string: string]: {
	let out: #[string: string] = if(self._clear_env): #[] else: env.list_env()
	for(k in self._env_unset): {
		let _ = out.remove(k)
	}
	for(k, v in self._env_set): out.insert(k.copy(), v.copy())
	out
}

// Finds the executable to pass to `execve`: `program` itself when it contains `/`, otherwise the
// first executable regular file (after following symlinks) in the directories of `path_var`. A
// directory with the program's name is skipped, as shells do.
bind _resolve_program = fn(program: string, path_var: string) ?string: {
	if(program.contains("/")): func <- program.copy()
	comptime if(comp.TARGET.os == comp.TargetOs.darwin or comp.TARGET.os == comp.TargetOs.linux): {
		for(dir in path_var.split(":")): {
			let base = if(dir.len() == 0): "." else: dir.copy()
			let candidate = base + "/" + program
			if(unsafe _proc_access(candidate.c_str(), i32(1)) == i32(0) and fs.is_file(candidate)):
				func <- own candidate
		}
	} else: {
		let _ = path_var.len()
	}
	none
}

// Builds a NUL-terminated array of C string pointers into `strs`, which must outlive it. Free
// the result with `free_raw`.
bind _c_string_array = fn(strs: [string]) ptr[ptr[u8]]:
	unsafe {
		let arr = alloc_raw[ptr[u8]](strs.len() + 1)
		for(i, s in strs): ptr_write(ptr_add(arr, i), s.c_str())
		ptr_write(ptr_add(arr, strs.len()), null_ptr[u8]())
		arr
	}

// A pipe whose ends close when a program starts, as `[read end, write end]`, or `none` on failure
// (see `os.last_errno`). Both ends are numbered 3 or higher, so redirecting a child's standard
// streams can't overwrite them.
bind _cloexec_pipe = fn() ?[i32]:
	comptime if(comp.TARGET.os == comp.TargetOs.darwin or comp.TARGET.os == comp.TargetOs.linux): {
		let dupfd_cloexec = comptime if(comp.TARGET.os == comp.TargetOs.darwin): i32(67)
		else: i32(1030)
		unsafe {
			let fds = alloc_raw[i32](2)
			let made = _proc_pipe(fds) == i32(0)
			let ends = if(made): [ptr_read(fds), ptr_read(ptr_add(fds, 1))] else: []
			free_raw(fds)
			if(not made): func <- none
			for(i in 0..2): {
				if(ends[i] > i32(2)): {
					let _ = _proc_fcntl(ends[i], i32(2), i32(1))
					next <-
				}
				let moved = _proc_fcntl(ends[i], dupfd_cloexec, i32(3))
				let code = os.last_errno()
				let _ = _proc_close(ends[i])
				if(moved < i32(0)): {
					let _ = _proc_close(ends[1 - i])
					os.set_last_errno(code)
					func <- none
				}
				ends[i] = moved
			}
			ends
		}
	} else: none

bind _close_fd = fn(fd: i32):
	comptime if(comp.TARGET.os == comp.TargetOs.darwin or comp.TARGET.os == comp.TargetOs.linux): {
		if(fd >= i32(0)): {
			let _ = unsafe _proc_close(fd)
		}
	} else: {
		let _ = fd
	}

// Waits for process `pid` to end and returns its raw status word, or `-errno`.
bind _wait_pid = fn(pid: int) int:
	comptime if(comp.TARGET.os == comp.TargetOs.darwin or comp.TARGET.os == comp.TargetOs.linux): {
		let st = i32(0)
		while(unsafe _proc_waitpid(i32(pid), addr_of(st), i32(0)) < i32(0)): {
			let code = os.last_errno()
			if(code != 4): func <- -code
		}
		int(st)
	} else: -pid

// Runs the command, waits for it to finish, and returns how it ended.
//
// A program that runs and fails is still a value: check [`ExitStatus.ok`].
//
// # Errors
// Fails if the program can't be started, as for [`Command.spawn`].
bind Command.status = fn(self) Result[ExitStatus]: {
	let child = self.spawn(): default err(own e): func <- err(e)
	child.wait()
}

// Starts the program and returns without waiting for it to finish.
//
// # Errors
// Fails, with the OS's description and errno name as the error code, if the program can't be
// started: it isn't found on `PATH` (`ENOENT`), isn't executable (`EACCES`), the working
// directory doesn't exist, or a value contains a NUL byte (`EINVAL`).
bind Command.spawn = fn(self) Result[Child]: {
	let argv = self.argv()
	for(a in argv): if(a.contains_byte(u8(0))):
		func <- err(os.error_from_errno(22, "invalid argument: interior NUL byte"))
	let child_env = self.child_env()
	let env_strs: [string] = []
	for(k, v in child_env): {
		if(k.contains_byte(u8(0)) or v.contains_byte(u8(0)) or k.contains("=") or k.len() == 0):
			func <- err(os.error_from_errno(22, "invalid environment variable `$k`"))
		env_strs.push(k + "=" + v)
	}
	let cwd = self.dir() ?? ""
	if(cwd.contains_byte(u8(0))):
		func <- err(os.error_from_errno(22, "invalid working directory: interior NUL byte"))
	if(self._program.len() == 0): func <- err(os.error_from_errno(2, "failed to run ``"))

	comptime if(comp.TARGET.os == comp.TargetOs.darwin or comp.TARGET.os == comp.TargetOs.linux): {
		let path_var = child_env.get("PATH") ?? env.get_env("PATH") ?? "/usr/bin:/bin"
		let resolved = _resolve_program(self._program, path_var) ?? ""
		if(resolved.len() == 0): func <- err(
			os.error_from_errno(2, "failed to run `${self._program}`: not found on PATH")
		)

		// Copies are NUL-terminated owned buffers, so their c_str() pointers are C strings.
		let path_c = resolved.copy()
		let cwd_c = cwd.copy()
		let argv_c: [string] = []
		for(a in argv): argv_c.push(a.copy())
		let env_c: [string] = []
		for(e in env_strs): env_c.push(e.copy())
		let has_cwd = cwd.len() > 0
		let what = if(has_cwd): "failed to run `${self._program}` in `$cwd`"
		else: "failed to run `${self._program}`"

		// The child reports a failed chdir or execve by writing its errno to `report`; a
		// successful execve closes it (close-on-exec), so the parent reads end-of-file.
		let report = _cloexec_pipe() ?? []
		let out = if(self._capture and report.len() == 2): _cloexec_pipe() ?? []
		else: [i32(-1), i32(-1)]
		let errs = if(self._capture and out.len() == 2): _cloexec_pipe() ?? []
		else: [i32(-1), i32(-1)]
		if(report.len() == 0 or out.len() == 0 or errs.len() == 0): {
			let code = os.last_errno()
			for(p in [own report, own out, own errs]): for(fd in p): _close_fd(fd)
			func <- err(os.error_from_errno(code, own what))
		}
		let report_w = report[1]
		let out_w = out[1]
		let errs_w = errs[1]
		unsafe {
			let argv_arr = _c_string_array(argv_c)
			let envp_arr = _c_string_array(env_c)
			let errbuf = alloc_raw[i32](1)
			ptr_write(errbuf, i32(0))
			let pid = _proc_fork()
			if(pid == i32(0)): {
				// Child: only async-signal-safe calls from here on. dup2 clears close-on-exec.
				let ready = (out_w < i32(0) or _proc_dup2(out_w, i32(1)) >= i32(0)) and (errs_w < i32(
					0
				) or _proc_dup2(errs_w, i32(2)) >= i32(0)) and (not has_cwd or _proc_chdir(
					cwd_c.c_str()
				) == i32(0))
				if(ready): {
					let _ = _proc_execve(path_c.c_str(), argv_arr, envp_arr)
				}
				ptr_write(errbuf, i32(os.last_errno()))
				let _ = _proc_write(report_w, ptr_cast[u8](errbuf), 4)
				_proc_exit(i32(127))
			}
			let fork_errno = os.last_errno()
			free_raw(argv_arr)
			free_raw(envp_arr)
			_close_fd(report_w)
			_close_fd(out_w)
			_close_fd(errs_w)
			let n = 0
			if(pid > i32(0)):
				for(true): {
					n = _proc_read(report[0], ptr_cast[u8](errbuf), 4)
					if(n < 0 and os.last_errno() == 4): next <-
					for <-
				}
			let child_errno = int(ptr_read(errbuf))
			free_raw(errbuf)
			_close_fd(report[0])
			if(pid < i32(0) or n == 4): {
				_close_fd(out[0])
				_close_fd(errs[0])
				if(pid < i32(0)): func <- err(os.error_from_errno(fork_errno, own what))
				let _ = _wait_pid(int(pid))
				func <- err(os.error_from_errno(child_errno, own what))
			}
			value(
				Child[_program: self._program.copy(), _pid: int(pid), _out: out[0], _err: errs[0]]
			)
		}
	} else: err(Error.new("process execution is unsupported on this target"))
}

// -----------------------------------------------------------------------------
// Child
// -----------------------------------------------------------------------------

// A program started by [`Command.spawn`].
//
// Dropping a `Child` doesn't stop the program or wait for it. Call [`Child.wait`] or
// [`Child.wait_with_output`] in a long-running process, so the system can forget the program
// once it ends.
define Child struct [
	_program: string,
	_pid: int,
	// Read ends of the captured streams, or `-1`.
	_out: i32,
	_err: i32,
	_status?: ?ExitStatus = none,
]

// What a finished program wrote, and how it ended.
define Output struct [
	status: ExitStatus,
	// Bytes written to standard output, if [`Command.capture_output`] was set.
	stdout: string,
	// Bytes written to standard error, if [`Command.capture_output`] was set.
	stderr: string,
]

// The program's process id.
bind Child.id = fn(self) int: self._pid

// Waits for the program to finish and returns how it ended. Captured output is discarded; use
// [`Child.wait_with_output`] to keep it. Calling it again returns the same status.
//
// # Errors
// Fails if the system can't report how the program ended, with the OS's description.
bind Child.wait = fn(&self) Result[ExitStatus]: {
	let out = self.wait_with_output(): default err(own e): func <- err(e)
	value(out.status)
}

// Waits for the program to finish and returns its captured output along with how it ended. The
// two streams are read together, so a program that writes a lot to both can't get stuck.
//
// This returns once the program has ended and its output streams are closed. If it started other
// programs that still hold them open, that is when those finish. The output is returned once:
// a second call gives empty strings.
//
// # Errors
// Fails if reading the output or waiting for the program fails, with the OS's description.
bind Child.wait_with_output = fn(&self) Result[Output]: {
	let out = ""
	let errs = ""
	let read_errno = 0
	comptime if(comp.TARGET.os == comp.TargetOs.darwin or comp.TARGET.os == comp.TargetOs.linux):
		unsafe {
			let size = 32768
			let buf = alloc_raw[u8](size)
			let polls = alloc_raw[_PollFd](2)
			while(read_errno == 0 and (self._out >= i32(0) or self._err >= i32(0))): {
				// A negative descriptor is skipped by poll.
				ptr_write(polls, _PollFd[fd: self._out, events: i16(1), revents: i16(0)])
				ptr_write(
					ptr_add(polls, 1),
					_PollFd[fd: self._err, events: i16(1), revents: i16(0)],
				)
				if(_proc_poll(polls, 2, i32(-1)) < i32(0)): {
					let code = os.last_errno()
					if(code != 4): read_errno = code
					next <-
				}
				for(i in 0..2): {
					let ready = polls[i]
					if(ready.revents == i16(0)): next <-
					let n = _proc_read(ready.fd, buf, size)
					if(n > 0):
						if(i == 0): out.push_bytes(buf, n) else: errs.push_bytes(buf, n)
					else: {
						let code = if(n < 0): os.last_errno() else: 0
						if(code == 4): next <-
						if(code != 0): read_errno = code
						_close_fd(ready.fd)
						if(i == 0): self._out = i32(-1) else: self._err = i32(-1)
					}
				}
			}
			free_raw(polls)
			free_raw(buf)
		}
	self._close_streams()
	if(self._status? == none): {
		let st = _wait_pid(self._pid)
		if(st < 0): func <- err(os.error_from_errno(-st, "failed to wait for `${self._program}`"))
		self._status? = _exit_status_from_wait(st)
	}
	if(read_errno != 0): func <- err(
		os.error_from_errno(read_errno, "failed reading output from `${self._program}`")
	)
	let status = self._status? ?? ExitStatus[exit_code: -1]
	value(Output[status: status, stdout: own out, stderr: own errs])
}

// Stops the program immediately (`SIGKILL`). Does nothing if it was already waited for. Call
// [`Child.wait`] afterwards.
//
// # Errors
// Fails if the system refuses to stop the program, with the OS's description.
bind Child.kill = fn(&self) Status: {
	if(self._status? != none): func <- value
	comptime if(comp.TARGET.os == comp.TargetOs.darwin or comp.TARGET.os == comp.TargetOs.linux): {
		if(unsafe _proc_kill(i32(self._pid), i32(9)) != i32(0)):
			func <- err(os.error_from_errno(os.last_errno(), "failed to stop `${self._program}`"))
		value
	} else: err(Error.new("process execution is unsupported on this target"))
}

bind Child._close_streams = fn(&self): {
	_close_fd(self._out)
	_close_fd(self._err)
	self._out = i32(-1)
	self._err = i32(-1)
}

// Closes the captured output streams. The program keeps running.
bind Child.drop = fn(&self): self._close_streams()

// -----------------------------------------------------------------------------
// Tests
// -----------------------------------------------------------------------------

@test("process PATH lookup skips a directory named like the program")
bind test_process_resolve_skips_dirs = fn(): {
	let root = "${os.temp_dir()}/lowlight_proc_path_${os.pid()}"
	let _ = os.remove_all(root)
	os.mkdir_p("$root/first/lowlight_fake_tool"): default panic
	os.mkdir_p("$root/second"): default panic
	let tool = "$root/second/lowlight_fake_tool"
	fs.symlink("/bin/sh", tool): default panic
	let found = _resolve_program("lowlight_fake_tool", "$root/first:$root/second") ?? ""
	assert(found == tool, "found the executable after the directory, got `$found`")
	let _ = os.remove_all(root)
}

@test("process Command builder records program, args, cwd, and environment edits")
bind test_process_command_builder = fn(): {
	let cmd = Command.new("echo")
	assert(cmd.program() == "echo")
	assert(join_strings(cmd.argv(), "|") == "echo")
	assert(cmd.dir() == none)
	cmd.arg("a b")
	cmd.args(["c", "", "d"])
	assert(join_strings(cmd.argv(), "|") == "echo|a b|c||d")
	cmd.cwd("/tmp")
	assert(cmd.dir() == "/tmp")

	cmd.clear_env()
	cmd.env("ONE", "1")
	cmd.env("TWO", "2")
	cmd.env("ONE", "uno")
	let e = cmd.child_env()
	assert(e.len() == 2)
	assert(e.get("ONE") == "uno")
	assert(e.get("TWO") == "2")
	cmd.env_remove("TWO")
	assert(cmd.child_env().len() == 1)
	assert(cmd.child_env().get("TWO") == none)

	// A later env() undoes an earlier env_remove().
	cmd.env("TWO", "again")
	assert(cmd.child_env().get("TWO") == "again")
}

@test("process Command inherits the parent environment unless cleared")
bind test_process_command_inherits_env = fn(): {
	let _ = env.set_env("LL_PROCESS_TEST_VAR", "inherited")
	let cmd = Command.new("true")
	assert(cmd.child_env().get("LL_PROCESS_TEST_VAR") == "inherited")
	cmd.env_remove("LL_PROCESS_TEST_VAR")
	assert(cmd.child_env().get("LL_PROCESS_TEST_VAR") == none)
	cmd.env("LL_PROCESS_TEST_VAR", "overridden")
	assert(cmd.child_env().get("LL_PROCESS_TEST_VAR") == "overridden")
	let cleared = Command.new("true")
	cleared.clear_env()
	assert(cleared.child_env().get("LL_PROCESS_TEST_VAR") == none)
	let _ = env.unset_env("LL_PROCESS_TEST_VAR")
}

@test("process Command.status runs programs and reports exit codes and start failures")
bind test_process_command_status = fn(): {
	let ok = Command.new("true").status() ?? ExitStatus[exit_code: -100]
	assert(ok.ok())
	let fail = Command.new("false").status() ?? ExitStatus[exit_code: -100]
	assert(fail.exit_code == 1)
	assert(not fail.ok())

	// Arguments reach the program verbatim, with no shell in between.
	let sh = Command.new("/bin/sh")
	sh.args(["-c", "exit \$1", "sh", "7"])
	assert((sh.status() ?? ExitStatus[exit_code: -100]).exit_code == 7)

	// The environment and working directory apply to the child only.
	let check_env = Command.new("sh")
	check_env.clear_env()
	check_env.env("PATH", "/usr/bin:/bin")
	check_env.env("LL_PROC_X", "yes")
	check_env.args(["-c", "test \"\$LL_PROC_X\" = yes && test -z \"\$HOME\""])
	assert((check_env.status() ?? ExitStatus[exit_code: -100]).exit_code == 0)
	let check_cwd = Command.new("sh")
	check_cwd.cwd("/")
	check_cwd.args(["-c", "test \"\$(pwd)\" = /"])
	assert((check_cwd.status() ?? ExitStatus[exit_code: -100]).exit_code == 0)

	let killed = Command.new("sh")
	killed.args(["-c", "kill -9 \$\$"])
	let ks = killed.status() ?? ExitStatus[exit_code: -100]
	assert(ks.signaled() and ks.signal == 9 and ks.exit_code == -1)

	match(Command.new("ll-no-such-program-xyz").status()):
		when value(_): assert(false)
		default err(e): assert(e.has_code("ENOENT"))
	let bad_dir = Command.new("true")
	bad_dir.cwd("/nonexistent/ll-process-test")
	match(bad_dir.status()):
		when value(_): assert(false)
		default err(e): assert(e.has_code("ENOENT"))
	match(Command.new("/etc/hosts").status()):
		when value(_): assert(false)
		default err(e): assert(e.has_code("EACCES"))
	let nul = Command.new("true")
	nul.arg("a\x00b")
	match(nul.status()):
		when value(_): assert(false)
		default err(e): assert(e.has_code("EINVAL"))
	match(Command.new("").status()):
		when value(_): assert(false)
		default err(e): assert(e.has_code("ENOENT"))
}

@test("process Command.spawn runs alongside, captures both streams, and reports signals")
bind test_process_spawn = fn(): {
	let sh = Command.new("sh")
	sh.capture_output()
	sh.args(["-c", "printf out; printf err >&2; exit 3"])
	let child = sh.spawn() ?? panic("spawn")
	assert(child.id() > 0)
	let out = child.wait_with_output() ?? panic("wait_with_output")
	assert(out.stdout == "out" and out.stderr == "err" and out.status.exit_code == 3)
	assert((child.wait() ?? panic("wait")).exit_code == 3, "waiting again gives the same status")
	assert((child.wait_with_output() ?? panic("again")).stdout == "", "output is returned once")

	// Far more than a pipe holds, on both streams.
	let big = Command.new("sh")
	big.capture_output()
	big.args([
		"-c",
		"i=0; while [ \$i -lt 3000 ]; do printf %0100d 1; printf %0100d 2 >&2; i=\$((i+1)); done",
	])
	let big_child = big.spawn() ?? panic("spawn big")
	let big_out = big_child.wait_with_output() ?? panic("big output")
	assert(big_out.stdout.len() == 300000 and big_out.stderr.len() == 300000)
	let quiet = big.status() ?? panic("status")
	assert(quiet.ok(), "status discards captured output without getting stuck")

	let sleeper = Command.new("sleep")
	sleeper.arg("30")
	let asleep = sleeper.spawn() ?? panic("spawn sleep")
	asleep.kill(): default panic
	let ended = asleep.wait() ?? panic("wait sleep")
	assert(ended.signaled() and ended.signal == 9 and ended.exit_code == -1)
	asleep.kill(): default panic

	let missing = Command.new("ll-no-such-program-xyz")
	missing.capture_output()
	match(missing.spawn()):
		when value(_): assert(false)
		default err(e): assert(e.has_code("ENOENT"))
}
