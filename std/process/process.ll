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
import "std/io"
import "std/os"
import "std/raw"
import "std/sync"

comptime if(comp.TARGET.os == comp.TargetOs.darwin or comp.TARGET.os == comp.TargetOs.linux): {
	extern fork as _proc_fork: fn() i32
	extern execve as _proc_execve: fn(path: raw.Ptr[u8], argv: raw.Ptr[raw.Ptr[u8]], envp: raw.Ptr[raw.Ptr[u8]]) i32
	extern _exit as _proc_exit: fn(code: i32)
	extern chdir as _proc_chdir: fn(path: raw.Ptr[u8]) i32
	extern pipe as _proc_pipe: fn(fds: raw.Ptr[i32]) i32
	extern read as _proc_read: fn(fd: i32, buf: raw.Ptr[u8], count: int) int
	extern write as _proc_write: fn(fd: i32, buf: raw.Ptr[u8], count: int) int
	extern close as _proc_close: fn(fd: i32) i32
	extern waitpid as _proc_waitpid: fn(pid: i32, status: raw.Ptr[i32], options: i32) i32
	extern access as _proc_access: fn(path: raw.Ptr[u8], mode: i32) i32
	extern dup2 as _proc_dup2: fn(from: i32, to: i32) i32
	extern kill as _proc_kill: fn(pid: i32, sig: i32) i32
	extern poll as _proc_poll: fn(fds: raw.Ptr[_PollFd], count: int, timeout_ms: i32) i32
	extern signal as _proc_signal: fn(sig: i32, handler: extern fn(i32)) raw.Ptr[u8]
	@test_only
	extern raise as _proc_raise: fn(sig: i32) i32
	extern ll_rt_fcntl as _proc_fcntl: fn(fd: i32, cmd: i32, arg: i32) i32
}

// C's `struct pollfd`.
define _PollFd struct [
	fd: i32,
	events: i16,
	revents: i16,
]

// -----------------------------------------------------------------------------
// Values that live until exit
// -----------------------------------------------------------------------------

extern ll_rt_note_kept as _note_kept: fn(by: int)

// Where a kept value lives. The memory stays until all destructors that could look at it have run.
define _Slot[T] struct [
	value: T,
	// Whether the value was destroyed, or is being destroyed.
	gone: bool,
]

@unsafe_guarantee(Sendable when T: Sendable)
define _KeptSlot[T] struct [_at: raw.Ptr[_Slot[T]]]

bind _KeptSlot[T].new = fn(value: own T) _KeptSlot[T]: unsafe {
	let at = raw.alloc_uninit[_Slot[T]](1)
	at.write(_Slot[T][value: own value, gone: false])
	_KeptSlot[T][_at: at]
}

// Destroys the value.
bind _KeptSlot[T].end = fn(self, ended: _EndedSlots): unsafe {
	(*self._at).gone = true
	(*ended._slots.get()).push(self._at.cast[u8]())
	let _ = raw.addr_of((*self._at).value).read()
}

// The memory of the slots whose value is gone. Only destructors that run at exit use it, one at a time.
@unsafe_guarantee(Sendable, Shareable)
define _EndedSlots struct [_slots: raw.Cell[[raw.Ptr[u8]]]]

@track_caller
bind _EndedSlots.refuse = fn(self): panic("a value from `process.keep` was used after it was destroyed at exit")

bind _EndedSlots.drop = fn(&self): unsafe { for(slot in *self._slots.get()): raw.free(slot) }

bind _ended = _EndedSlots[_slots: raw.Cell[[raw.Ptr[u8]]].new([])]

// The kept values. Each closure destroys one. No other closure has a type like theirs, so the compiler
// knows which destructors this one runs.
define _KeptList struct [
	enders: sync.Mutex[[cl(_EndedSlots) + Sendable]]
]

// Newest first, because a value may refer to ones kept before it. The lock is free while a value is
// destroyed, because its destructor may keep another one.
bind _KeptList.drop = fn(&self):
	while(true): {
		let newest? = lock(&enders in self.enders): enders.pop()
		if(newest?): newest(_ended) else: while <-
	}

bind _kept = _KeptList[enders: sync.Mutex[[cl(_EndedSlots) + Sendable]].new([])]

bind _hold = fn(ender: own cl(_EndedSlots) + Sendable): lock(&enders in _kept.enders): enders.push(own ender)

// A value that lives until the process exits, made by [`keep`]. A copy refers to the same value, and
// any thread can use it, including detached ones.
@unsafe_guarantee(Sendable when T: Shareable, Shareable when T: Shareable)
define Kept[T] struct [
	_at: raw.Ptr[_Slot[T]],
]

// Returns the value.
//
// Panics if the value was destroyed already. Only a destructor that runs at exit can find that: the one of
// a kept value that uses one kept after it.
@track_caller
bind Kept[T].get = fn(self) scoped T: unsafe {
	// Everything that can call this is destroyed before `_ended`, which it uses, so the slot is still there.
	if((*self._at).gone): _ended.refuse()
	(*self._at).value
}

// Moves `value` into storage that lives until the process exits. Use it for setup and configuration,
// not for data made per request: nothing frees a kept value earlier. The value can't hold a borrow.
//
// Kept values are destroyed when `main` returns, newest first, unless another thread is still
// running. The program's top-level values are destroyed before all of them, except for those that the
// destructor of a kept value uses. If cleanup must happen, such as flushing a file, do it explicitly.
//
// # Example
// ```lowlight
// define Config struct [port: int]
// bind CONFIG = process.keep(Config[port: 8080])
//
// bind port = fn() int: CONFIG.get().port
// ```
bind keep[T: Sendable + Shareable] = fn(value: own T) Kept[T]: {
	let slot = _KeptSlot[T].new(own value)
	_hold(cl(ended: _EndedSlots): slot.end(ended))
	unsafe _note_kept(1)
	Kept[T][_at: slot._at]
}

// -----------------------------------------------------------------------------
// Interrupts
// -----------------------------------------------------------------------------

// Where the signal handler writes, or -1.
bind _signal_fd = sync.Atomic[int].new(-1)

comptime if(comp.TARGET.os == comp.TargetOs.darwin or comp.TARGET.os == comp.TargetOs.linux): {
	// Runs in a signal handler, so it only writes a byte for the watching thread.
	bind _on_signal = extern fn(sig: i32):
		unsafe {
			let code = os.last_errno()
			let byte = u8(sig)
			let _ = _proc_write(i32(_signal_fd.load()), raw.addr_of(byte), 1)
			os.set_last_errno(code)
		}

	// Makes SIGINT and SIGTERM end the process again.
	bind _default_signals = fn():
		unsafe {
			let default_action = raw.fn_at[extern fn(i32)](raw.null[u8]())
			let _ = _proc_signal(i32(2), default_action)
			let _ = _proc_signal(i32(15), default_action)
		}

	// Waits for a byte in the pipe: a signal, or 0 to stop. It runs beside the destructors of
	// top-level values, so it may only use what it was given.
	bind _watch = extern fn(arg: raw.Ptr[u8]): unsafe {
		let p = arg.cast[_Watch]()
		{
			let w = p.read()
			raw.free(p)
			let sig = u8(0)
			while(_proc_read(w.from, raw.addr_of(sig), 1) < 0): {}
			if(sig != u8(0)): {
				_default_signals()
				w.source.cancel()
			}
		}
		raw.drop_thread_locals()
	}
}

// Starts a thread that doesn't keep top-level values from being destroyed when `main` returns.
extern ll_rt_thread_start_service as _service_start: fn(entry: extern fn(raw.Ptr[u8]), arg: raw.Ptr[u8], name: raw.Ptr[u8]) raw.Ptr[u8]
extern ll_rt_thread_join as _service_join: fn(t: raw.Ptr[u8])

// The thread that turns a signal into a cancelled token. Only the destructor uses its handle.
@unsafe_guarantee(Sendable, Shareable)
define _Watcher struct [
	token: sync.CancelToken,
	// Read end and write end. Empty on targets without signals.
	pipe: [i32],
	// Null on targets without signals.
	thread: raw.Ptr[u8],
]

// What the thread gets: the pipe to read from, and what to cancel.
define _Watch struct [
	from: i32,
	source: sync.CancelSource,
]

bind _Watcher.start = fn() _Watcher: {
	let source = sync.CancelSource.new()
	let token = source.token()
	comptime if(comp.TARGET.os == comp.TargetOs.darwin or comp.TARGET.os == comp.TargetOs.linux): {
		let pipe = _cloexec_pipe() ?? panic("cannot watch for signals: no file descriptors left")
		let running = unsafe {
			let arg = raw.alloc[_Watch](1)
			arg.write(_Watch[from: pipe[0], source: own source])
			_service_start(_watch, arg.cast[u8](), raw.c_str("signals"))
		}
		if(unsafe running.is_null()): panic("cannot watch for signals: the system refused a thread")
		_signal_fd.store(int(pipe[1]))
		unsafe {
			let _ = _proc_signal(i32(2), _on_signal)
			let _ = _proc_signal(i32(15), _on_signal)
		}
		_Watcher[token: own token, pipe: own pipe, thread: running]
	} else: _Watcher[token: own token, pipe: [], thread: unsafe raw.null[u8]()]
}

bind _Watcher.drop = fn(&self):
	comptime if(comp.TARGET.os == comp.TargetOs.darwin or comp.TARGET.os == comp.TargetOs.linux): {
		_default_signals()
		let stop = u8(0)
		let _ = unsafe _proc_write(self.pipe[1], raw.addr_of(stop), 1)
		unsafe _service_join(self.thread)
		for(fd in self.pipe): _close_fd(fd)
	}

bind _watcher = sync.Lazy[_Watcher].new(cl(): _Watcher.start())

// Returns a token that is cancelled when the process is asked to stop: by Ctrl-C (SIGINT) or by
// SIGTERM. Use it to shut down cleanly.
//
// From the first call on, the first such signal only cancels the token. The next one ends the
// process, so a shutdown that hangs can still be interrupted. On targets without signals, the token
// is never cancelled.
//
// # Example
// ```lowlight
// let stop = process.interrupt_token()
// while(not stop.is_cancelled()): serve_one(stop)
// ```
bind interrupt_token = fn() sync.CancelToken: _watcher.get().token.handle()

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
	_pipe_stdin: bool = false,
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

// Connects the program's standard input to a pipe instead of this process's standard input.
// After [`Command.spawn`], [`Child.take_stdin`] returns the writing end.
//
// The first time a program is started this way, this process stops being killed by `SIGPIPE`:
// writing to a pipe or socket whose reader is gone fails with `EPIPE` instead, as it must for
// [`ChildStdin.write`] to report a program that exited early. Programs started afterwards still
// get the default `SIGPIPE` behavior.
bind Command.pipe_stdin = fn(&self): {
	self._pipe_stdin = true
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
			if(unsafe _proc_access(raw.c_str(candidate), i32(1)) == i32(0) and fs.is_file(candidate)):
				func <- own candidate
		}
	} else: {
		let _ = path_var.len()
	}
	none
}

// Builds a NUL-terminated array of C string pointers into `strs`, which must outlive it. Free
// the result with `raw.free`.
bind _c_string_array = fn(strs: [string]) raw.Ptr[raw.Ptr[u8]]:
	unsafe {
		let arr = raw.alloc[raw.Ptr[u8]](strs.len() + 1)
		for(i, s in strs): arr.add(i).write(raw.c_str(s))
		arr.add(strs.len()).write(raw.null[u8]())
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
			let fds = raw.alloc[i32](2)
			let made = _proc_pipe(fds) == i32(0)
			let ends = if(made): [fds.read(), fds.add(1).read()] else: []
			raw.free(fds)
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
		while(unsafe _proc_waitpid(i32(pid), raw.addr_of(st), i32(0)) < i32(0)): {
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
	let child = self.spawn():
		default err(own e): func <- !.err(e)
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
		func <- !.err(os.error_from_errno(22, "invalid argument: interior NUL byte"))
	let child_env = self.child_env()
	let env_strs: [string] = []
	for(k, v in child_env): {
		if(k.contains_byte(u8(0)) or v.contains_byte(u8(0)) or k.contains("=") or k.len() == 0):
			func <- !.err(os.error_from_errno(22, "invalid environment variable `$k`"))
		env_strs.push(k + "=" + v)
	}
	let cwd = self.dir() ?? ""
	if(cwd.contains_byte(u8(0))):
		func <- !.err(os.error_from_errno(22, "invalid working directory: interior NUL byte"))
	if(self._program.len() == 0): func <- !.err(os.error_from_errno(2, "failed to run ``"))

	comptime if(comp.TARGET.os == comp.TargetOs.darwin or comp.TARGET.os == comp.TargetOs.linux): {
		let path_var = child_env.get("PATH") ?? env.get_env("PATH") ?? "/usr/bin:/bin"
		let resolved = _resolve_program(self._program, path_var) ?? ""
		if(resolved.len() == 0): func <- !.err(
			os.error_from_errno(2, "failed to run `${self._program}`: not found on PATH")
		)

		// Copies are NUL-terminated owned buffers, so `raw.c_str` of them gives C strings.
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
		let inp = if(self._pipe_stdin and errs.len() == 2): _cloexec_pipe() ?? []
		else: [i32(-1), i32(-1)]
		if(report.len() == 0 or out.len() == 0 or errs.len() == 0 or inp.len() == 0): {
			let code = os.last_errno()
			for(p in [own report, own out, own errs, own inp]): for(fd in p): _close_fd(fd)
			func <- !.err(os.error_from_errno(code, own what))
		}
		if(self._pipe_stdin): _ignore_sigpipe()
		let reset_sigpipe = _sigpipe_ignored.load() != 0
		let report_w = report[1]
		let out_w = out[1]
		let errs_w = errs[1]
		let in_r = inp[0]
		unsafe {
			let argv_arr = _c_string_array(argv_c)
			let envp_arr = _c_string_array(env_c)
			let errbuf = raw.alloc[i32](1)
			errbuf.write(i32(0))
			let pid = _proc_fork()
			if(pid == i32(0)): {
				// Child: only async-signal-safe calls from here on. dup2 clears close-on-exec.
				if(reset_sigpipe): {
					let _ = _proc_signal(i32(13), raw.fn_at[extern fn(i32)](raw.null[u8]()))
				}
				let ready = (in_r < i32(0) or _proc_dup2(in_r, i32(0)) >= i32(0)) and (out_w < i32(
					0
				) or _proc_dup2(out_w, i32(1)) >= i32(0)) and (errs_w < i32(
					0
				) or _proc_dup2(errs_w, i32(2)) >= i32(0)) and (not has_cwd or _proc_chdir(
					raw.c_str(cwd_c)
				) == i32(0))
				if(ready): {
					let _ = _proc_execve(raw.c_str(path_c), argv_arr, envp_arr)
				}
				errbuf.write(i32(os.last_errno()))
				let _ = _proc_write(report_w, errbuf.cast[u8](), 4)
				_proc_exit(i32(127))
			}
			let fork_errno = os.last_errno()
			raw.free(argv_arr)
			raw.free(envp_arr)
			_close_fd(report_w)
			_close_fd(out_w)
			_close_fd(errs_w)
			_close_fd(in_r)
			let n = 0
			if(pid > i32(0)):
				for(true): {
					n = _proc_read(report[0], errbuf.cast[u8](), 4)
					if(n < 0 and os.last_errno() == 4): next <-
					for <-
				}
			let child_errno = int(errbuf.read())
			raw.free(errbuf)
			_close_fd(report[0])
			if(pid < i32(0) or n == 4): {
				_close_fd(out[0])
				_close_fd(errs[0])
				_close_fd(inp[1])
				if(pid < i32(0)): func <- !.err(os.error_from_errno(fork_errno, own what))
				let _ = _wait_pid(int(pid))
				func <- !.err(os.error_from_errno(child_errno, own what))
			}
			!.value(Child[
				_program: self._program.copy(),
				_pid: int(pid),
				_in: inp[1],
				_out: out[0],
				_err: errs[0],
			])
		}
	} else: !.err(Error.new("process execution is unsupported on this target"))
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
	// Write end of the piped standard input, or `-1`.
	_in: i32,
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

// The writing end of the program's standard input, if [`Command.pipe_stdin`] was set and it
// hasn't been taken yet; `none` otherwise. The program sees end of input once the returned
// [`ChildStdin`] is closed or dropped. [`Child.wait`] closes it if it was never taken.
bind Child.take_stdin = fn(&self) ?ChildStdin: {
	if(self._in < i32(0)): func <- none
	let w = ChildStdin[_fd: self._in, _program: self._program.copy()]
	self._in = i32(-1)
	w
}

// The program's process id.
bind Child.id = fn(self) int: self._pid

// Waits for the program to finish and returns how it ended. Captured output is discarded; use
// [`Child.wait_with_output`] to keep it. Calling it again returns the same status.
//
// # Errors
// Fails if the system can't report how the program ended, with the OS's description.
bind Child.wait = fn(&self) Result[ExitStatus]: {
	let out = self.wait_with_output():
		default err(own e): func <- !.err(e)
	!.value(out.status)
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
	// A program reading its input to the end would otherwise never finish.
	_close_fd(self._in)
	self._in = i32(-1)
	let out = ""
	let errs = ""
	let read_errno = 0
	comptime if(comp.TARGET.os == comp.TargetOs.darwin or comp.TARGET.os == comp.TargetOs.linux):
		unsafe {
			let size = 32768
			let buf = raw.alloc[u8](size)
			let polls = raw.alloc[_PollFd](2)
			while(read_errno == 0 and (self._out >= i32(0) or self._err >= i32(0))): {
				// A negative descriptor is skipped by poll.
				polls.write(_PollFd[fd: self._out, events: i16(1), revents: i16(0)])
				polls.add(1).write(_PollFd[fd: self._err, events: i16(1), revents: i16(0)])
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
						if(i == 0): raw.push_bytes(&out, buf, n) else: raw.push_bytes(&errs, buf, n)
					else: {
						let code = if(n < 0): os.last_errno() else: 0
						if(code == 4): next <-
						if(code != 0): read_errno = code
						_close_fd(ready.fd)
						if(i == 0): self._out = i32(-1) else: self._err = i32(-1)
					}
				}
			}
			raw.free(polls)
			raw.free(buf)
		}
	self._close_streams()
	if(self._status? == none): {
		let st = _wait_pid(self._pid)
		if(st < 0): func <- !.err(os.error_from_errno(-st, "failed to wait for `${self._program}`"))
		self._status? = _exit_status_from_wait(st)
	}
	if(read_errno != 0): func <- !.err(
		os.error_from_errno(read_errno, "failed reading output from `${self._program}`")
	)
	let status = self._status? ?? ExitStatus[exit_code: -1]
	!.value(Output[status: status, stdout: own out, stderr: own errs])
}

// Stops the program immediately (`SIGKILL`). Does nothing if it was already waited for. Call
// [`Child.wait`] afterwards.
//
// # Errors
// Fails if the system refuses to stop the program, with the OS's description.
bind Child.kill = fn(&self) Status: {
	if(self._status? != none): func <- !.value
	comptime if(comp.TARGET.os == comp.TargetOs.darwin or comp.TARGET.os == comp.TargetOs.linux): {
		if(unsafe _proc_kill(i32(self._pid), i32(9)) != i32(0)):
			func <- !.err(os.error_from_errno(os.last_errno(), "failed to stop `${self._program}`"))
		!.value
	} else: !.err(Error.new("process execution is unsupported on this target"))
}

bind Child._close_streams = fn(&self): {
	_close_fd(self._in)
	self._in = i32(-1)
	_close_fd(self._out)
	_close_fd(self._err)
	self._out = i32(-1)
	self._err = i32(-1)
}

// Closes the piped standard input and the captured output streams. The program keeps running.
bind Child.drop = fn(&self): self._close_streams()

// -----------------------------------------------------------------------------
// ChildStdin
// -----------------------------------------------------------------------------

// The writing end of a program's standard input, from [`Child.take_stdin`]. It is an
// `io.Writer` and an `io.Closer`; dropping it closes it too.
define ChildStdin struct [
	_fd: i32,
	_program: string,
]

// Writes all of `data` to the program and returns the byte count, waiting while the pipe is full.
//
// # Errors
// Fails if the stream is closed, or if the program has exited or closed its input (`EPIPE`), with
// the OS's description.
bind ChildStdin.write = fn(&self, data: [u8]) Result[int]: {
	if(self._fd < i32(0)):
		func <- !.err(Error.new("standard input of `${self._program}` is closed"))
	comptime if(comp.TARGET.os == comp.TargetOs.darwin or comp.TARGET.os == comp.TargetOs.linux):
		unsafe {
			let off = 0
			while(off < data.len()): {
				let n = _proc_write(self._fd, data.data.add(off), data.len() - off)
				if(n < 0): {
					let code = os.last_errno()
					if(code == 4): next <-
					func <- !.err(
						os.error_from_errno(
							code,
							"failed writing to `${self._program}` after $off bytes",
						)
					)
				}
				off += n
			}
			!.value(off)
		}
	else: !.err(Error.new("process execution is unsupported on this target"))
}

// Writes all of `s` to the program and returns the byte count, as [`ChildStdin.write`].
//
// # Errors
// Fails as [`ChildStdin.write`] does.
bind ChildStdin.write_string = fn(&self, s: string) Result[int]: self.write(s.bytes())

// Closes the stream, so the program sees end of input.
//
// # Errors
// Fails if the stream is already closed.
bind ChildStdin.close = fn(&self) Status: {
	if(self._fd < i32(0)):
		func <- !.err(Error.new("standard input of `${self._program}` is closed"))
	_close_fd(self._fd)
	self._fd = i32(-1)
	!.value
}

// Closes the stream if it is still open.
bind ChildStdin.drop = fn(&self): {
	_close_fd(self._fd)
	self._fd = i32(-1)
}

// Whether this process ignores `SIGPIPE` because of [`Command.pipe_stdin`] (1) or not (0).
bind _sigpipe_ignored = sync.Atomic[int].new(0)

// Stops `SIGPIPE` from killing this process, once.
bind _ignore_sigpipe = fn():
	comptime if(comp.TARGET.os == comp.TargetOs.darwin or comp.TARGET.os == comp.TargetOs.linux): {
		if(_sigpipe_ignored.load() != 0): func <-
		unsafe {
			let _ = _proc_signal(i32(13), raw.fn_at[extern fn(i32)](raw.from_addr[u8](1)))
		}
		_sigpipe_ignored.store(1)
	}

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

@test("process pipe_stdin feeds a program's standard input")
bind test_process_pipe_stdin = fn(): {
	let cat = Command.new("cat")
	cat.capture_output()
	cat.pipe_stdin()
	let child = cat.spawn() ?? panic("spawn cat")
	let w = child.take_stdin() ?? panic("no stdin")
	assert(child.take_stdin() == none, "stdin is taken once")
	io.write_all(&w, "hello ".bytes()): default panic
	assert((w.write_string("world\n") ?? panic("write")) == 6)
	w.close(): default panic
	match(w.write_string("late")):
		when value(_): assert(false, "writing after close fails")
		default err(_): {}
	let out = child.wait_with_output() ?? panic("wait cat")
	assert(out.stdout == "hello world\n" and out.status.ok())

	// More than a pipe holds, while the program writes it back.
	let big = Command.new("wc")
	big.arg("-c")
	big.capture_output()
	big.pipe_stdin()
	let big_child = big.spawn() ?? panic("spawn wc")
	let bw = big_child.take_stdin() ?? panic("no stdin")
	let chunk: [u8] = []
	for(_ in 0..65536): chunk.push(u8(120))
	for(_ in 0..8): io.write_all(&bw, chunk): default panic
	bw.close(): default panic
	let counted = big_child.wait_with_output() ?? panic("wait wc")
	assert(counted.stdout.trim() == "524288")

	// An untaken stdin is closed by wait, so a program reading to the end finishes.
	let untaken = Command.new("cat")
	untaken.pipe_stdin()
	assert((untaken.status() ?? panic("status")).ok())

	// Writing to a program that has exited fails with EPIPE instead of killing this process.
	let gone = Command.new("true")
	gone.pipe_stdin()
	let gone_child = gone.spawn() ?? panic("spawn true")
	let gw = gone_child.take_stdin() ?? panic("no stdin")
	let _ = gone_child.wait() ?? panic("wait true")
	match(io.write_all(&gw, chunk)):
		when value: assert(false, "the reader is gone")
		default err(e): assert(e.has_code("EPIPE"))

	// Without pipe_stdin there is nothing to take.
	let plain = Command.new("true")
	let plain_child = plain.spawn() ?? panic("spawn")
	assert(plain_child.take_stdin() == none)
	let _ = plain_child.wait()
}

@test("keep returns a reference that outlives the block")
bind test_keep = fn(): {
	let list = {
		let words = ["a", "b"]
		keep(own words)
	}
	let n = keep(list.get().len())
	assert(list.get()[1] == "b" and n.get() == 2)
}

@test("interrupt_token is cancelled by a signal")
bind test_interrupt_token = fn(): {
	let tok = interrupt_token()
	assert(not tok.is_cancelled())
	comptime if(comp.TARGET.os == comp.TargetOs.darwin or comp.TARGET.os == comp.TargetOs.linux): {
		assert(unsafe _proc_raise(i32(15)) == i32(0))
		tok.wait()
		assert(interrupt_token().is_cancelled())
	}
}
