// std/fs — RAII file stream I/O ([`File`]) and whole-file filesystem helpers.
//
// Provides [`File`] with automatic [`Drop`] descriptor cleanup along with
// convenience wrappers ([`read_file`], [`write_file`], [`read_bytes`], [`copy_file`]).
//
// Every failure carries the OS's description of what went wrong, and its errno name as the
// error's code (`e.has_code("EACCES")`). Failures callers commonly handle on their own, such as a
// missing file, are separate members of the result.

import "std/io"
import "std/os"
import "std/raw"
import "std/sort"

comptime if(comp.TARGET.os == comp.TargetOs.darwin): {
	extern fopen as _fs_fopen: fn(path: raw.Ptr[u8], mode: raw.Ptr[u8]) raw.Ptr[u8]
	extern fclose as _fs_fclose: fn(fp: raw.Ptr[u8]) i32
	extern fread as _fs_fread: fn(buf: raw.Ptr[u8], size: int, count: int, fp: raw.Ptr[u8]) int
	extern fwrite as _fs_fwrite: fn(buf: raw.Ptr[u8], size: int, count: int, fp: raw.Ptr[u8]) int
	extern fseek as _fs_fseek: fn(fp: raw.Ptr[u8], offset: int, whence: i32) i32
	extern ftell as _fs_ftell: fn(fp: raw.Ptr[u8]) int
	extern fflush as _fs_fflush: fn(fp: raw.Ptr[u8]) i32
	extern ferror as _fs_ferror: fn(fp: raw.Ptr[u8]) i32
	extern clearerr as _fs_clearerr: fn(fp: raw.Ptr[u8])
	extern fileno as _fs_fileno: fn(fp: raw.Ptr[u8]) i32
	extern ll_rt_fcntl as _fs_fcntl: fn(fd: i32, cmd: i32, arg: i32) i32
	extern remove as _fs_remove: fn(path: raw.Ptr[u8]) i32
	extern rename as _fs_rename: fn(old_path: raw.Ptr[u8], new_path: raw.Ptr[u8]) i32
	extern symlink as _fs_symlink: fn(target: raw.Ptr[u8], linkpath: raw.Ptr[u8]) i32
	extern readlink as _fs_readlink: fn(path: raw.Ptr[u8], buf: raw.Ptr[u8], bufsize: int) int
	extern closedir as _fs_closedir: fn(dir: raw.Ptr[u8]) i32
	extern mkstemp as _fs_mkstemp: fn(template: raw.Ptr[u8]) i32
	extern fdopen as _fs_fdopen: fn(fd: i32, mode: raw.Ptr[u8]) raw.Ptr[u8]
	extern close as _fs_close: fn(fd: i32) i32
	extern access as _fs_access: fn(path: raw.Ptr[u8], mode: i32) i32
	comptime if(comp.TARGET.arch == comp.TargetArch.amd64): {
		extern "stat\$INODE64" as _fs_stat: fn(path: raw.Ptr[u8], buf: raw.Ptr[u8]) i32
		extern "fstat\$INODE64" as _fs_fstat: fn(fd: i32, buf: raw.Ptr[u8]) i32
		extern "lstat\$INODE64" as _fs_lstat: fn(path: raw.Ptr[u8], buf: raw.Ptr[u8]) i32
		extern "opendir\$INODE64" as _fs_opendir: fn(path: raw.Ptr[u8]) raw.Ptr[u8]
		extern "readdir\$INODE64" as _fs_readdir: fn(dir: raw.Ptr[u8]) raw.Ptr[u8]
	} else comptime if(comp.TARGET.arch == comp.TargetArch.arm64): {
		extern stat as _fs_stat: fn(path: raw.Ptr[u8], buf: raw.Ptr[u8]) i32
		extern fstat as _fs_fstat: fn(fd: i32, buf: raw.Ptr[u8]) i32
		extern lstat as _fs_lstat: fn(path: raw.Ptr[u8], buf: raw.Ptr[u8]) i32
		extern opendir as _fs_opendir: fn(path: raw.Ptr[u8]) raw.Ptr[u8]
		extern readdir as _fs_readdir: fn(dir: raw.Ptr[u8]) raw.Ptr[u8]
	} else: {
		const _fs_unsupported_darwin_arch = comp.compile_error("std/fs: unsupported Darwin architecture")
	}
}

// -----------------------------------------------------------------------------
// Seek Constants
// -----------------------------------------------------------------------------

// Seek origin from the start of the file (`0`), used with [`File.seek`].
const SEEK_SET: i32 = 0

// Seek origin relative to the current cursor offset (`1`), used with [`File.seek`].
const SEEK_CUR: i32 = 1

// Seek origin relative to the end of the file (`2`), used with [`File.seek`].
const SEEK_END: i32 = 2

// -----------------------------------------------------------------------------
// Results
// -----------------------------------------------------------------------------

// The result of opening a file by path ([`File.open`]) and of the functions built on it
// ([`read_file`], [`read_bytes`], [`file_size`], [`copy_file`]).
//
// ```lowlight
// let text = fs.read_file("settings.toml"):
// 	when not_found(_): ""
// 	default err(own e): func <- !.err(e)
// ```
@must_use
define FileResult[T] result [
	// The opened file, or what was read from it.
	value: T,
	// Nothing exists at the path (or a directory on the way to it doesn't).
	not_found: Error,
	// Any other failure, with the OS's description (permission denied, a directory, ...).
	err: Error,
]

// The result of [`File.read_bytes`], which reads a file a piece at a time.
@must_use
define ReadResult[T] result [
	// The bytes read: at least one, and at most the number asked for.
	value: T,
	// The end of the file was already reached; nothing was read.
	eof: Error,
	// A read error, with the OS's description.
	err: Error,
]

// The result of [`remove_file`].
@must_use
define RemoveResult result [
	// The file was removed.
	value,
	// Nothing exists at the path (or a directory on the way to it doesn't).
	not_found: Error,
	// Any other failure, with the OS's description (permission denied, a directory, ...).
	err: Error,
]

// The result of [`rename_file`].
@must_use
define RenameResult result [
	// The file was renamed.
	value,
	// Nothing exists at the old path.
	not_found: Error,
	// Any other failure, with the OS's description (permission denied, a missing destination
	// directory, a move across filesystems, ...).
	err: Error,
]

// -----------------------------------------------------------------------------
// File Stream Type with RAII Drop
// -----------------------------------------------------------------------------

// Buffered OS file stream supporting binary/text reads, writes, and seeking.
//
// Implements [`Drop`] to automatically close the file descriptor at scope exit.
//
// # Example
// ```lowlight
// let f = File.open_write("/tmp/hello.txt"): default panic
// f.write_string("hello"): default panic
// ```
@unsafe_guarantee(Sendable, Shareable)
define File struct [
	_handle: raw.Ptr[u8],
	_fd: int,
	_is_open: bool,
	_has_err: bool,
	_wbuf: raw.Ptr[u8],
	_wlen: int,
	_wcap: int,
]

bind File._write_all_fd = fn(&self, buf: raw.Ptr[u8], count: int) int: {
	if(count <= 0): func <- 0
	self._has_err = false
	comptime if(comp.TARGET.os == comp.TargetOs.linux): {
		let sys_write = comptime if(comp.TARGET.arch == comp.TargetArch.arm64): 64 else comptime if(comp.TARGET.arch == comp.TargetArch.amd64): 1 else: comp.compile_error("std/fs: unsupported Linux architecture for write")
		let off = 0
		for(off < count): {
			let n = unsafe raw.syscall(
				sys_write,
				self._fd,
				int((unsafe buf.add(off)).addr()),
				count - off,
				0,
				0,
				0,
			)
			if(n == -4): next <-
			if(n <= 0): {
				if(n < 0): os.set_last_errno(-n)
				self._has_err = true
				for <-
			}
			off += n
		}
		off
	} else: {
		let _ = buf
		0
	}
}

bind File._flush_write_buf = fn(&self) bool: {
	comptime if(comp.TARGET.os == comp.TargetOs.linux): {
		if(self._wlen <= 0): func <- true
		let written = unsafe self._write_all_fd(self._wbuf, self._wlen)
		if(written == self._wlen): {
			self._wlen = 0
			func <- true
		}
		if(written > 0): {
			let rem = self._wlen - written
			unsafe raw.copy_bytes(self._wbuf, self._wbuf.add(written), rem)
			self._wlen = rem
		}
		false
	} else: true
}

bind File._free_write_buf = fn(&self): {
	if(unsafe not self._wbuf.is_null()): {
		unsafe raw.free(self._wbuf)
		self._wbuf = unsafe raw.null[u8]()
	}
	self._wlen = 0
	self._wcap = 0
}

// Closes the underlying file stream automatically when leaving scope if still open.
bind File.drop = fn(&self): {
	if(self.is_valid()): {
		comptime if(comp.TARGET.os == comp.TargetOs.linux): {
			let _ = self._flush_write_buf()
			self._free_write_buf()
			let sys_close = comptime if(comp.TARGET.arch == comp.TargetArch.arm64): 57 else comptime if(comp.TARGET.arch == comp.TargetArch.amd64): 3 else: comp.compile_error("std/fs: unsupported Linux architecture for close")
			let _ = unsafe raw.syscall(sys_close, self._fd, 0, 0, 0, 0, 0)
		} else comptime if(comp.TARGET.os == comp.TargetOs.darwin): {
			let _ = unsafe _fs_fclose(self._handle)
		}
		self._is_open = false
		self._fd = -1
		self._handle = unsafe raw.null[u8]()
	} else: {
		self._free_write_buf()
	}
}

// What opening with `mode` is for, for error messages.
bind _mode_purpose = fn(mode: string) string:
	match(mode):
		when "r", "rb": "for reading"
		when "w", "wb": "for writing"
		when "a", "ab": "for appending"
		when "r+", "r+b", "rb+", "w+", "w+b", "wb+", "a+", "a+b", "ab+": "for reading and writing"
		default: "with mode \"$mode\""

bind _linux_open_flags = fn(mode: string) int:
	// Every mode includes O_CLOEXEC (524288) to prevent descriptor leaks across exec.
	match(mode):
		when "r", "rb": 524288
		when "w", "wb": 524865
		when "a", "ab": 525377
		when "r+", "r+b", "rb+": 524290
		when "w+", "w+b", "wb+": 524866
		when "a+", "a+b", "ab+": 525378
		default: -1

// Opens a [`File`] at `path` using C stdio mode string `mode` (such as `"rb"` or `"wb"`).
//
// # Errors
// [`FileResult.not_found`] if nothing exists at `path` (or, when creating, its directory
// doesn't); [`FileResult.err`] for any other failure, with the OS's description.
bind File.open = fn(path: string, mode: string) FileResult[File]: {
	let path_z = path._nul_terminated()
	let mode_z = mode._nul_terminated()
	if(path.len() == 0 or path.contains_byte(u8(0))): {
		os.set_last_errno(22)
		func <- !.err(os.error_from_errno(22, "failed to open \"$path\" ${_mode_purpose(mode)}"))
	}
	if(mode.len() == 0 or mode.contains_byte(u8(0))): {
		os.set_last_errno(22)
		func <- !.err(os.error_from_errno(22, "invalid mode \"$mode\" for \"$path\""))
	}
	comptime if(comp.TARGET.os == comp.TargetOs.linux or comp.TARGET.os == comp.TargetOs.darwin): {
		let code = 0
		comptime if(comp.TARGET.os == comp.TargetOs.linux): {
			let flags = _linux_open_flags(mode)
			if(flags < 0): {
				os.set_last_errno(22)
				code = 22
			} else: {
				let sys_openat = comptime if(comp.TARGET.arch == comp.TargetArch.arm64): 56 else comptime if(comp.TARGET.arch == comp.TargetArch.amd64): 257 else: comp.compile_error("std/fs: unsupported Linux architecture for openat")
				let fd = unsafe raw.syscall(
					sys_openat,
					-100,
					int(raw.c_str(path_z).addr()),
					flags,
					420,
					0,
					0,
				)
				while(fd == -4): {
					fd = unsafe raw.syscall(
						sys_openat,
						-100,
						int(raw.c_str(path_z).addr()),
						flags,
						420,
						0,
						0,
					)
				}
				if(fd >= 0): func <- !.value(
					File[
						_handle: unsafe raw.null[u8](),
						_fd: fd,
						_is_open: true,
						_has_err: false,
						_wbuf: unsafe raw.null[u8](),
						_wlen: 0,
						_wcap: 0,
					]
				)
				code = -fd
				os.set_last_errno(code)
			}
		} else: {
			let fp = unsafe _fs_fopen(raw.c_str(path_z), raw.c_str(mode_z))
			if(unsafe (fp != raw.null[u8]())): {
				let cfd = unsafe _fs_fileno(fp)
				if(cfd >= i32(0)): {
					let _ = unsafe _fs_fcntl(cfd, i32(2), i32(1))
				}
				func <- !.value(
					File[
						_handle: fp,
						_fd: -1,
						_is_open: true,
						_has_err: false,
						_wbuf: unsafe raw.null[u8](),
						_wlen: 0,
						_wcap: 0,
					]
				)
			}
			code = os.last_errno()
		}
		let e = os.error_from_errno(code, "failed to open \"$path\" ${_mode_purpose(mode)}")
		if(os.errno_name(code) == "ENOENT"): !.not_found(e) else: !.err(e)
	} else: {
		let _ = path.len()
		let _ = mode.len()
		!.err(Error.new("file I/O is unsupported on this target"))
	}
}

// Opens an existing file for reading in binary mode (`"rb"`).
bind File.open_read = fn(path: string) FileResult[File]: File.open(path, "rb")

// Opens a file for writing in binary mode (`"wb"`), creating it or truncating existing contents.
bind File.open_write = fn(path: string) FileResult[File]: File.open(path, "wb")

// Opens a file for appending in binary mode (`"ab"`), creating it if missing.
bind File.open_append = fn(path: string) FileResult[File]: File.open(path, "ab")

// Opens an existing file for reading and writing in binary mode (`"r+b"`).
bind File.open_read_write = fn(path: string) FileResult[File]: File.open(path, "r+b")

// Reports whether this file handle is open and non-null.
bind File.is_valid = fn(self) bool: {
	if(not self._is_open): func <- false
	comptime if(comp.TARGET.os == comp.TargetOs.linux): self._fd >= 0
	else comptime if(comp.TARGET.os == comp.TargetOs.darwin):
		unsafe (self._handle != raw.null[u8]())
	else: false
}

// Flushes buffered output and closes the file stream. The handle is closed afterward even if
// this fails.
//
// # Errors
// Fails if the stream is already closed, or if the final flush or `fclose` fails (for example,
// the disk is full), with the OS's description.
bind File.close = fn(&self) Status: {
	if(not self.is_valid()): func <- !.err(Error.new("file is not open"))
	let rc = 0
	let code = 0
	let flush_ok = true
	let flush_code = 0
	comptime if(comp.TARGET.os == comp.TargetOs.linux): {
		flush_ok = self._flush_write_buf()
		if(not flush_ok): flush_code = os.last_errno()
		self._free_write_buf()
		let sys_close = comptime if(comp.TARGET.arch == comp.TargetArch.arm64): 57 else comptime if(comp.TARGET.arch == comp.TargetArch.amd64): 3 else: comp.compile_error("std/fs: unsupported Linux architecture for close")
		let r = unsafe raw.syscall(sys_close, self._fd, 0, 0, 0, 0, 0)
		if(r < 0): {
			rc = -1
			code = -r
			os.set_last_errno(code)
		}
	} else comptime if(comp.TARGET.os == comp.TargetOs.darwin): {
		rc = int(unsafe _fs_fclose(self._handle))
		code = os.last_errno()
	}
	self._is_open = false
	self._fd = -1
	self._handle = unsafe raw.null[u8]()
	if(not flush_ok): !.err(os.error_from_errno(flush_code, "failed to flush file"))
	else if(rc != 0): !.err(os.error_from_errno(code, "failed to close file"))
	else: !.value
}

// Flushes buffered output bytes to the underlying file.
//
// # Errors
// Fails if the stream is closed or the write fails, with the OS's description.
bind File.flush = fn(&self) Status: {
	if(not self.is_valid()): func <- !.err(Error.new("file is not open"))
	comptime if(comp.TARGET.os == comp.TargetOs.linux): {
		if(not self._flush_write_buf()): !.err(os.error_from_errno(os.last_errno(), "failed to flush file"))
		else: !.value
	} else comptime if(comp.TARGET.os == comp.TargetOs.darwin): {
		if(unsafe _fs_fflush(self._handle) != i32(0)): !.err(
			os.error_from_errno(os.last_errno(), "failed to flush file")
		)
		else: !.value
	} else: !.err(Error.new("file I/O is unsupported on this target"))
}

// Moves the file cursor to `offset` relative to `whence` ([`SEEK_SET`], [`SEEK_CUR`], or
// [`SEEK_END`]) and returns the new byte offset from the start of the file.
//
// # Errors
// Fails if the stream is closed or the seek fails (for example, on a pipe), with the OS's
// description.
bind File.seek = fn(&self, offset: int, whence: i32) Result[int]: {
	if(not self.is_valid()): func <- !.err(Error.new("file is not open"))
	comptime if(comp.TARGET.os == comp.TargetOs.linux): {
		if(not self._flush_write_buf()): func <- !.err(
			os.error_from_errno(os.last_errno(), "failed to flush before seek")
		)
		let sys_lseek = comptime if(comp.TARGET.arch == comp.TargetArch.arm64): 62 else comptime if(comp.TARGET.arch == comp.TargetArch.amd64): 8 else: comp.compile_error("std/fs: unsupported Linux architecture for lseek")
		let pos = unsafe raw.syscall(sys_lseek, self._fd, offset, int(whence), 0, 0, 0)
		if(pos < 0): {
			let c = -pos
			os.set_last_errno(c)
			func <- !.err(os.error_from_errno(c, "failed to seek"))
		}
		!.value(pos)
	} else comptime if(comp.TARGET.os == comp.TargetOs.darwin): {
		if(unsafe _fs_fseek(self._handle, offset, whence) != i32(0)):
			func <- !.err(os.error_from_errno(os.last_errno(), "failed to seek"))
		self.tell()
	} else: {
		let _ = offset
		let _ = whence
		!.err(Error.new("file I/O is unsupported on this target"))
	}
}

// Returns the current byte cursor position of the open file stream.
//
// # Errors
// Fails if the stream is closed or the position can't be read, with the OS's description.
bind File.tell = fn(&self) Result[int]: {
	if(not self.is_valid()): func <- !.err(Error.new("file is not open"))
	comptime if(comp.TARGET.os == comp.TargetOs.linux): {
		if(not self._flush_write_buf()): func <- !.err(
			os.error_from_errno(os.last_errno(), "failed to flush before tell")
		)
		let sys_lseek = comptime if(comp.TARGET.arch == comp.TargetArch.arm64): 62 else comptime if(comp.TARGET.arch == comp.TargetArch.amd64): 8 else: comp.compile_error("std/fs: unsupported Linux architecture for lseek")
		let pos = unsafe raw.syscall(sys_lseek, self._fd, 0, 1, 0, 0, 0)
		if(pos < 0): {
			let c = -pos
			os.set_last_errno(c)
			func <- !.err(os.error_from_errno(c, "failed to read the file position"))
		}
		!.value(pos)
	} else comptime if(comp.TARGET.os == comp.TargetOs.darwin): {
		let pos = unsafe _fs_ftell(self._handle)
		if(pos < 0): !.err(os.error_from_errno(os.last_errno(), "failed to read the file position"))
		else: !.value(pos)
	} else: !.err(Error.new("file I/O is unsupported on this target"))
}

// Queries the total byte size of the file while preserving the current cursor position.
//
// # Errors
// Fails on non-seekable streams (pipes, FIFOs, terminals) or if the cursor cannot be restored.
bind File.size = fn(&self) Result[int]: {
	let saved = self.tell():
		default err(own e): func <- !.err(e)
	let total = self.seek(0, SEEK_END):
		default err(own e): func <- !.err(e.wrap("failed to find the file size"))
	self.seek(saved, SEEK_SET):
		default err(own e): func <- !.err(e.wrap("failed to restore the file position"))
	!.value(total)
}

bind File._write_raw = fn(&self, buf: raw.Ptr[u8], count: int) int: {
	if(count <= 0): func <- 0
	self._has_err = false
	comptime if(comp.TARGET.os == comp.TargetOs.linux): {
		if(self._wlen == 0 and count >= 8192): func <- self._write_all_fd(buf, count)
		if(self._wlen > 0 and self._wlen + count > 8192): {
			if(not self._flush_write_buf()): func <- 0
			if(count >= 8192): func <- self._write_all_fd(buf, count)
		}
		if(unsafe self._wbuf.is_null()): {
			self._wbuf = unsafe raw.alloc[u8](8192)
			self._wcap = 8192
		}
		unsafe raw.copy_bytes(self._wbuf.add(self._wlen), buf, count)
		self._wlen += count
		count
	} else comptime if(comp.TARGET.os == comp.TargetOs.darwin): {
		let n = unsafe _fs_fwrite(buf, 1, count, self._handle)
		if(n < count): self._has_err = true
		n
	} else: {
		let _ = buf
		0
	}
}

bind File._read_raw = fn(&self, buf: raw.Ptr[u8], count: int) int: {
	if(count <= 0): func <- 0
	self._has_err = false
	comptime if(comp.TARGET.os == comp.TargetOs.linux): {
		if(self._wlen > 0 and not self._flush_write_buf()): func <- -1
		let sys_read = comptime if(comp.TARGET.arch == comp.TargetArch.arm64): 63 else comptime if(comp.TARGET.arch == comp.TargetArch.amd64): 0 else: comp.compile_error("std/fs: unsupported Linux architecture for read")
		for(true): {
			let n = unsafe raw.syscall(sys_read, self._fd, int(buf.addr()), count, 0, 0, 0)
			if(n == -4): next <-
			if(n < 0): {
				os.set_last_errno(-n)
				self._has_err = true
				func <- -1
			}
			func <- n
		}
		0
	} else comptime if(comp.TARGET.os == comp.TargetOs.darwin): {
		for(true): {
			let n = unsafe _fs_fread(buf, 1, count, self._handle)
			if(n < count and unsafe (_fs_ferror(self._handle) != i32(0))): {
				let e = os.last_errno()
				if(e == 4): {
					unsafe _fs_clearerr(self._handle)
					if(n > 0): func <- n
					next <-
				}
				self._has_err = true
				func <- -1
			}
			func <- n
		}
		0
	} else: {
		let _ = buf
		0
	}
}

// Writes all UTF-8 bytes of `s` to the stream and returns the number of bytes written.
//
// # Errors
// Fails if the stream is closed or not every byte was written, with the OS's description.
bind File.write_string = fn(&self, s: string) Result[int]: {
	if(not self.is_valid()): func <- !.err(Error.new("file is not open"))
	if(s.len() == 0): func <- !.value(0)
	let written = unsafe self._write_raw(raw.c_str(s), s.len())
	if(written < s.len()):
		!.err(os.error_from_errno(os.last_errno(), "short write: wrote $written of ${s.len()} bytes"))
	else: !.value(written)
}

// Writes all bytes of `data` to the stream and returns the byte count written.
//
// # Errors
// Fails if the stream is closed or not every byte was written, with the OS's description.
bind File.write_bytes = fn(&self, data: [u8]) Result[int]: {
	if(not self.is_valid()): func <- !.err(Error.new("file is not open"))
	if(data.len() == 0): func <- !.value(0)
	let written = unsafe self._write_raw(data.data, data.len())
	if(written < data.len()): !.err(
		os.error_from_errno(
			os.last_errno(),
			"short write: wrote $written of ${data.len()} bytes",
		)
	)
	else: !.value(written)
}

// The most bytes one [`File.read_bytes`] call reads (16 MiB).
const _MAX_READ_CHUNK = 16777216

// Reads the next piece of the file: at least one byte and at most `max_bytes` (which must be
// positive), and never more than 16 MiB in one call. Call it until it reports [`ReadResult.eof`].
//
// ```lowlight
// for(true): {
// 	let chunk = f.read_bytes(4096):
// 		when eof(_): for <-
// 		default err(own e): func <- !.err(e)
// 	consume(chunk)
// }
// ```
//
// # Errors
// [`ReadResult.eof`] once the whole file has been read; [`ReadResult.err`] if the stream is
// closed, `max_bytes` isn't positive, or the read fails, with the OS's description.
bind File.read_bytes = fn(&self, max_bytes: int) ReadResult[[u8]]: {
	if(not self.is_valid()): func <- !.err(Error.new("file is not open"))
	if(max_bytes <= 0):
		func <- !.err(Error.new("read_bytes needs a positive byte count, got $max_bytes"))
	// The buffer is allocated up front, so bound it: a huge `max_bytes` taken from input would
	// otherwise abort the program. A short read is already part of this function's contract.
	let want = if(max_bytes > _MAX_READ_CHUNK): _MAX_READ_CHUNK else: max_bytes
	unsafe {
		let out = List[u8].with_capacity(want)
		let n = self._read_raw(out.data, want)
		if(n <= 0): {
			if(self._has_err): func <- !.err(os.error_from_errno(os.last_errno(), "read error"))
			func <- !.eof(Error.new("end of file"))
		}
		out.len = n
		if(want > 65536 and n * 4 < want): {
			let shrunk = out.copy()
			func <- !.value(own shrunk)
		}
		!.value(own out)
	}
}

// Reads at most `max` bytes (and never more than 16 MiB) from the file, appending them to `buf`,
// and returns how many were read: `0` at the end of the file or when `max` isn't positive.
// Together with [`File.write`], [`File.seek`], and [`File.close`] this makes `File` an
// [`io.Reader`], [`io.Writer`], [`io.Seeker`], and [`io.Closer`].
//
// # Errors
// Fails if the stream is closed or the read fails, with the OS's description.
bind File.read = fn(&self, buf: &[u8], max: int) Result[int]: {
	if(not self.is_valid()): func <- !.err(Error.new("file is not open"))
	if(max <= 0): func <- !.value(0)
	let want = if(max > _MAX_READ_CHUNK): _MAX_READ_CHUNK else: max
	unsafe {
		buf.reserve(buf.len + want)
		let n = self._read_raw(buf.data.add(buf.len), want)
		if(n <= 0): {
			if(self._has_err): func <- !.err(os.error_from_errno(os.last_errno(), "read error"))
			func <- !.value(0)
		}
		buf.len += n
		!.value(n)
	}
}

// Writes all of `data` and returns the byte count, like [`File.write_bytes`]; the
// [`io.Writer`] method.
//
// # Errors
// Fails if the stream is closed or not every byte was written, with the OS's description.
bind File.write = fn(&self, data: [u8]) Result[int]: self.write_bytes(data)

// Reads all remaining bytes from the current stream cursor to EOF into a byte list (`[u8]`).
//
// Reads in fixed-size chunks without querying the file size, so it works on
// non-seekable streams such as pipes, FIFOs, and character devices.
//
// # Errors
// Fails if the stream is closed or a read fails, with the OS's description.
bind File.read_all_bytes = fn(&self) Result[[u8]]: {
	if(not self.is_valid()): func <- !.err(Error.new("file is not open"))
	unsafe {
		let out: [u8] = []
		for(true): {
			out.reserve(out.len + 16384)
			let avail = out.cap - out.len
			let n = self._read_raw(out.data.add(out.len), avail)
			if(n <= 0): for <-
			out.len += n
		}
		if(self._has_err):
			!.err(os.error_from_errno(os.last_errno(), "read error after ${out.len()} bytes"))
		else: !.value(own out)
	}
}

// Reads all remaining bytes from the current stream cursor to EOF as a [`string`].
//
// Works on non-seekable streams (pipes, FIFOs, character devices).
//
// # Errors
// Fails if the stream is closed or a read fails, with the OS's description.
bind File.read_to_string = fn(&self) Result[string]: {
	if(not self.is_valid()): func <- !.err(Error.new("file is not open"))
	unsafe {
		let chunk_size = 8192
		let buf = raw.alloc[u8](chunk_size)
		let out = ""
		for(true): {
			let n = self._read_raw(buf, chunk_size)
			if(n <= 0): for <-
			raw.push_bytes(&out, buf, n)
		}
		raw.free(buf)
		if(self._has_err):
			!.err(os.error_from_errno(os.last_errno(), "read error after ${out.len()} bytes"))
		else: !.value(own out)
	}
}

// -----------------------------------------------------------------------------
// Top-Level Convenience Functions
// -----------------------------------------------------------------------------

// Reads the entire contents of `path` into a [`string`].
//
// # Errors
// [`FileResult.not_found`] if nothing exists at `path`; [`FileResult.err`] if it can't be opened
// or read, with the OS's description.
bind read_file = fn(path: string) FileResult[string]: {
	let f = File.open_read(path):
		when not_found(own e): func <- !.not_found(e)
		default err(own e): func <- !.err(e)
	let text = f.read_to_string():
		default err(own e): func <- !.err(e.wrap("failed to read \"$path\""))
	!.value(own text)
}

// Deprecated: use [`read_file`].
@deprecated("use fs.read_file")
bind read_to_string = fn(path: string) FileResult[string]: read_file(path)

// Deprecated: use [`read_file`].
@deprecated("use fs.read_file")
bind read_text = fn(path: string) FileResult[string]: read_file(path)

// Writes `content` to `path`, creating the file or truncating existing contents.
//
// # Errors
// Fails if the file can't be opened, written, or closed (a failed close can mean the data never
// reached the disk), with the OS's description.
bind write_file = fn(path: string, content: string) Status: {
	let f = File.open_write(path):
		when not_found(own e): func <- !.err(e)
		default err(own e): func <- !.err(e)
	f.write_string(content):
		default err(own e): func <- !.err(e.wrap("failed to write to \"$path\""))
	f.close().wrap_err("failed to write to \"$path\"")
}

// Deprecated: use [`write_file`].
@deprecated("use fs.write_file")
bind write_to_file = fn(path: string, content: string) Status: write_file(path, content)

// Deprecated: use [`write_file`].
@deprecated("use fs.write_file")
bind write_text = fn(path: string, content: string) Status: write_file(path, content)

// Appends `content` to the end of `path`, creating the file if it does not yet exist.
//
// # Errors
// Fails if the file can't be opened, written, or closed, with the OS's description.
bind append_file = fn(path: string, content: string) Status: {
	let f = File.open_append(path):
		when not_found(own e): func <- !.err(e)
		default err(own e): func <- !.err(e)
	f.write_string(content):
		default err(own e): func <- !.err(e.wrap("failed to append to \"$path\""))
	f.close().wrap_err("failed to append to \"$path\"")
}

// Reads the entire file at `path` into a raw byte list (`[u8]`).
//
// Reads until EOF rather than trusting the reported size, so non-seekable
// sources (pipes, FIFOs, `/dev/stdin`, procfs files) are read completely.
//
// # Errors
// [`FileResult.not_found`] if nothing exists at `path`; [`FileResult.err`] if it can't be opened
// or read, with the OS's description.
bind read_bytes = fn(path: string) FileResult[[u8]]: {
	let f = File.open_read(path):
		when not_found(own e): func <- !.not_found(e)
		default err(own e): func <- !.err(e)
	let data = f.read_all_bytes():
		default err(own e): func <- !.err(e.wrap("failed to read \"$path\""))
	!.value(own data)
}

// Writes byte sequence `data` to `path`, creating or overwriting the target file.
//
// # Errors
// Fails if the file can't be opened, written, or closed, with the OS's description.
bind write_bytes = fn(path: string, data: [u8]) Status: {
	let f = File.open_write(path):
		when not_found(own e): func <- !.err(e)
		default err(own e): func <- !.err(e)
	f.write_bytes(data):
		default err(own e): func <- !.err(e.wrap("failed to write bytes to \"$path\""))
	f.close().wrap_err("failed to write bytes to \"$path\"")
}

// Reports whether a file or directory exists at `path`.
bind exists = fn(path: string) bool: {
	let path_z = path._nul_terminated()
	if(path.len() == 0 or path.contains_byte(u8(0))): func <- false
	comptime if(comp.TARGET.os == comp.TargetOs.linux): {
		let sys_faccessat = comptime if(comp.TARGET.arch == comp.TargetArch.arm64): 48 else comptime if(comp.TARGET.arch == comp.TargetArch.amd64): 269 else: comp.compile_error("std/fs: unsupported Linux architecture for faccessat")
		unsafe raw.syscall(sys_faccessat, -100, int(raw.c_str(path_z).addr()), 0, 0, 0, 0) == 0
	} else comptime if(comp.TARGET.os == comp.TargetOs.darwin): {
		unsafe _fs_access(raw.c_str(path_z), i32(0)) == i32(0)
	} else: false
}

// Queries the total byte size of the file at `path`.
//
// # Errors
// [`FileResult.not_found`] if nothing exists at `path`; [`FileResult.err`] if it can't be opened
// or isn't seekable, with the OS's description.
bind file_size = fn(path: string) FileResult[int]: {
	let f = File.open_read(path):
		when not_found(own e): func <- !.not_found(e)
		default err(own e): func <- !.err(e)
	let n = f.size():
		default err(own e): func <- !.err(e.wrap("failed to query size of \"$path\""))
	!.value(n)
}

// Deletes the file (or empty directory) at `path`.
//
// ```lowlight
// fs.remove_file(tmp):
// 	when not_found(_): {}
// 	default panic
// ```
//
// # Errors
// [`RemoveResult.not_found`] if nothing exists at `path`; [`RemoveResult.err`] for any other
// failure, with the OS's description.
bind remove_file = fn(path: string) RemoveResult: {
	let path_z = path._nul_terminated()
	if(path.len() == 0 or path.contains_byte(u8(0))): {
		os.set_last_errno(22)
		func <- !.err(os.error_from_errno(22, "failed to remove \"$path\""))
	}
	comptime if(comp.TARGET.os == comp.TargetOs.linux or comp.TARGET.os == comp.TargetOs.darwin): {
		let code = comptime if(comp.TARGET.os == comp.TargetOs.linux): {
			let sys_unlinkat = comptime if(comp.TARGET.arch == comp.TargetArch.arm64): 35 else comptime if(comp.TARGET.arch == comp.TargetArch.amd64): 263 else: comp.compile_error("std/fs: unsupported Linux architecture for unlinkat")
			let rc = unsafe raw.syscall(sys_unlinkat, -100, int(raw.c_str(path_z).addr()), 0, 0, 0, 0)
			if(rc == 0): func <- !.value
			if(rc == -21): {
				rc = unsafe raw.syscall(sys_unlinkat, -100, int(raw.c_str(path_z).addr()), 512, 0, 0, 0)
				if(rc == 0): func <- !.value
			}
			let c = -rc
			os.set_last_errno(c)
			c
		} else: {
			if(unsafe _fs_remove(raw.c_str(path_z)) == i32(0)): func <- !.value
			os.last_errno()
		}
		let e = os.error_from_errno(code, "failed to remove \"$path\"")
		if(os.errno_name(code) == "ENOENT"): !.not_found(e) else: !.err(e)
	} else: {
		let _ = path.len()
		!.err(Error.new("remove_file is unsupported on this target"))
	}
}

// Renames or moves `old_path` to `new_path`, replacing any file already at `new_path`.
//
// # Errors
// [`RenameResult.not_found`] if nothing exists at `old_path`; [`RenameResult.err`] for any other
// failure (including a missing destination directory on the way to `new_path`), with the OS's description.
bind rename_file = fn(old_path: string, new_path: string) RenameResult: {
	let old_path_z = old_path._nul_terminated()
	let new_path_z = new_path._nul_terminated()
	if(old_path.len() == 0 or old_path.contains_byte(u8(0)) or new_path.len() == 0 or new_path.contains_byte(u8(0))): {
		os.set_last_errno(22)
		func <- !.err(os.error_from_errno(22, "failed to rename \"$old_path\" to \"$new_path\""))
	}
	comptime if(comp.TARGET.os == comp.TargetOs.linux or comp.TARGET.os == comp.TargetOs.darwin): {
		let code = comptime if(comp.TARGET.os == comp.TargetOs.linux): {
			let sys_renameat = comptime if(comp.TARGET.arch == comp.TargetArch.arm64): 38 else comptime if(comp.TARGET.arch == comp.TargetArch.amd64): 264 else: comp.compile_error("std/fs: unsupported Linux architecture for renameat")
			let rc = unsafe raw.syscall(
				sys_renameat,
				-100,
				int(raw.c_str(old_path_z).addr()),
				-100,
				int(raw.c_str(new_path_z).addr()),
				0,
				0,
			)
			if(rc == 0): func <- !.value
			let c = -rc
			os.set_last_errno(c)
			c
		} else: {
			if(unsafe _fs_rename(raw.c_str(old_path_z), raw.c_str(new_path_z)) == i32(0)): func <- !.value
			os.last_errno()
		}
		let e = os.error_from_errno(code, "failed to rename \"$old_path\" to \"$new_path\"")

		// ENOENT also covers a missing destination directory; only a missing source is `not_found`.
		if(os.errno_name(code) == "ENOENT" and not exists(old_path)): !.not_found(e) else: !.err(e)
	} else: {
		let _ = old_path.len()
		let _ = new_path.len()
		!.err(Error.new("rename_file is unsupported on this target"))
	}
}

bind File._is_same_target = fn(self, dst_path: string) bool: {
	let dst_path_z = dst_path._nul_terminated()
	if(not self.is_valid()): func <- false
	comptime if(comp.TARGET.os == comp.TargetOs.linux): {
		let sys_fstat = comptime if(comp.TARGET.arch == comp.TargetArch.arm64): 80 else comptime if(comp.TARGET.arch == comp.TargetArch.amd64): 5 else: comp.compile_error("std/fs: unsupported Linux architecture for fstat")
		let sys_newfstatat = comptime if(comp.TARGET.arch == comp.TargetArch.arm64): 79 else comptime if(comp.TARGET.arch == comp.TargetArch.amd64): 262 else: comp.compile_error("std/fs: unsupported Linux architecture for newfstatat")
		unsafe {
			let sb = raw.alloc[u8](160)
			let db = raw.alloc[u8](160)
			let same = false
			if(raw.syscall(sys_fstat, self._fd, int(sb.addr()), 0, 0, 0, 0) == 0 and raw.syscall(sys_newfstatat, -100, int(raw.c_str(dst_path_z).addr()), int(db.addr()), 0, 0, 0) == 0): {
				let sdev = sb.cast[u64]().read()
				let sino = sb.add(8).cast[u64]().read()
				let ddev = db.cast[u64]().read()
				let dino = db.add(8).cast[u64]().read()
				same = sdev == ddev and sino == dino
			}
			raw.free(db)
			raw.free(sb)
			same
		}
	} else comptime if(comp.TARGET.os == comp.TargetOs.darwin): {
		unsafe {
			let sfd = _fs_fileno(self._handle)
			if(sfd < i32(0)): func <- false
			let sb = raw.alloc[u8](144)
			let db = raw.alloc[u8](144)
			let same = false
			if(_fs_fstat(sfd, sb) == i32(0) and _fs_stat(raw.c_str(dst_path_z), db) == i32(0)): {
				let sdev = int(sb.cast[i32]().read())
				let sino = sb.add(8).cast[u64]().read()
				let ddev = int(db.cast[i32]().read())
				let dino = db.add(8).cast[u64]().read()
				same = sdev == ddev and sino == dino
			}
			raw.free(db)
			raw.free(sb)
			same
		}
	} else: {
		let _ = dst_path.len()
		false
	}
}

// Copies bytes from `src_path` to `dst_path` in 16 KiB chunks and returns total bytes copied.
//
// # Errors
// [`FileResult.not_found`] if nothing exists at `src_path`; [`FileResult.err`] if the source
// can't be read, source and destination refer to the same file, or the destination can't be
// created or written (including a missing destination directory), with the OS's description.
bind copy_file = fn(src_path: string, dst_path: string) FileResult[int]: {
	let src = File.open_read(src_path):
		when not_found(own e): func <- !.not_found(e)
		default err(own e): func <- !.err(e)
	if(dst_path.len() == 0 or dst_path.contains_byte(u8(0))): {
		os.set_last_errno(22)
		func <- !.err(os.error_from_errno(22, "invalid destination path \"$dst_path\""))
	}
	if(src._is_same_target(dst_path)): {
		os.set_last_errno(22)
		func <- !.err(
			Error.coded(
				"EINVAL",
				"cannot copy \"$src_path\" to \"$dst_path\": source and destination are the same file",
			)
		)
	}
	let dst = File.open_write(dst_path):
		when not_found(own e): func <- !.err(e)
		default err(own e): func <- !.err(e)

	let total_copied = 0
	unsafe {
		let chunk_size = 16384
		let buf = raw.alloc[u8](chunk_size)
		for(true): {
			let n = src._read_raw(buf, chunk_size)
			if(n <= 0): for <-
			let written = dst._write_raw(buf, n)
			if(written < n): {
				let code = os.last_errno()
				raw.free(buf)
				func <- !.err(os.error_from_errno(code, "failed to write to \"$dst_path\""))
			}
			total_copied += written
		}
		raw.free(buf)
		if(src._has_err):
			func <- !.err(os.error_from_errno(os.last_errno(), "failed to read \"$src_path\""))
	}
	dst.close():
		default err(own e): func <- !.err(e.wrap("failed to finish \"$dst_path\""))
	!.value(total_copied)
}

// -----------------------------------------------------------------------------
// Metadata and directory listing
// -----------------------------------------------------------------------------

// What kind of filesystem object a path or [`DirEntry`] names.
@derive(Equatable, Copyable, Printable)
define FileKind enum [
	// A regular file.
	file,
	// A directory.
	dir,
	// A symbolic link (never followed when reported by [`read_dir`]).
	symlink,
	// Anything else: a device, socket, FIFO, ...
	other,
]

// One entry of a directory listing from [`read_dir`].
define DirEntry struct [
	// The entry's name inside the directory (no `/`; never `.` or `..`).
	name: string,
	// What the entry is. A symbolic link is reported as [`FileKind.symlink`], not followed.
	kind: FileKind,
]

define _StatInfo struct [
	// 0 on success, otherwise the errno.
	code: int,
	mode: int,
	mtime_ms: int,
]

// stat (follow = true) or lstat (follow = false) on `path`.
bind _stat_path = fn(path: string, follow: bool) _StatInfo: {
	let path_z = path._nul_terminated()
	if(path.len() == 0 or path.contains_byte(u8(0))): func <- _StatInfo[code: 22, mode: 0, mtime_ms: 0]
	comptime if(comp.TARGET.os == comp.TargetOs.linux): {
		let sys_newfstatat = comptime if(comp.TARGET.arch == comp.TargetArch.arm64): 79 else comptime if(comp.TARGET.arch == comp.TargetArch.amd64): 262 else: comp.compile_error("std/fs: unsupported Linux architecture for newfstatat")
		let mode_off = comptime if(comp.TARGET.arch == comp.TargetArch.arm64): 16 else comptime if(comp.TARGET.arch == comp.TargetArch.amd64): 24 else: comp.compile_error("std/fs: unsupported Linux architecture for stat layout")
		// AT_SYMLINK_NOFOLLOW
		let flags = if(follow): 0 else: 256
		unsafe {
			let st = raw.alloc[u8](160)
			let rc = raw.syscall(sys_newfstatat, -100, int(raw.c_str(path_z).addr()), int(st.addr()), flags, 0, 0)
			let info = if(rc == 0): _StatInfo[
				code: 0,
				mode: int(st.add(mode_off).cast[u32]().read()),
				mtime_ms: st.add(88).cast[int]().read() * 1000 + st.add(96).cast[int]().read() / 1000000,
			] else: _StatInfo[code: -rc, mode: 0, mtime_ms: 0]
			raw.free(st)
			info
		}
	} else comptime if(comp.TARGET.os == comp.TargetOs.darwin): {
		unsafe {
			let st = raw.alloc[u8](144)
			let rc = if(follow): _fs_stat(raw.c_str(path_z), st) else: _fs_lstat(raw.c_str(path_z), st)
			let info = if(rc == i32(0)): _StatInfo[
				code: 0,
				mode: int(st.add(4).cast[u16]().read()),
				mtime_ms: st.add(48).cast[int]().read() * 1000 + st.add(56).cast[int]().read() / 1000000,
			] else: _StatInfo[code: os.last_errno(), mode: 0, mtime_ms: 0]
			raw.free(st)
			info
		}
	} else: {
		let _ = follow
		_StatInfo[code: 38, mode: 0, mtime_ms: 0]
	}
}

bind _kind_from_mode = fn(mode: int) FileKind: {
	let fmt = mode & 61440
	if(fmt == 32768): FileKind.file
	else if(fmt == 16384): FileKind.dir
	else if(fmt == 40960): FileKind.symlink
	else: FileKind.other
}

// Reports whether `path` names a directory, following symbolic links. A missing or unreadable
// path is `false`.
bind is_dir = fn(path: string) bool: {
	let info = _stat_path(path, true)
	info.code == 0 and _kind_from_mode(info.mode) == FileKind.dir
}

// Reports whether `path` names a regular file, following symbolic links. A missing or
// unreadable path is `false`.
bind is_file = fn(path: string) bool: {
	let info = _stat_path(path, true)
	info.code == 0 and _kind_from_mode(info.mode) == FileKind.file
}

// Reports whether `path` itself is a symbolic link (the link is not followed, so a dangling link
// is `true`). A missing or unreadable path is `false`.
bind is_symlink = fn(path: string) bool: {
	let info = _stat_path(path, false)
	info.code == 0 and _kind_from_mode(info.mode) == FileKind.symlink
}

// The last modification time of `path`, in milliseconds since the Unix epoch, following
// symbolic links.
//
// # Errors
// [`FileResult.not_found`] if nothing exists at `path`; [`FileResult.err`] for any other
// failure, with the OS's description.
bind modified_time_ms = fn(path: string) FileResult[int]: {
	let info = _stat_path(path, true)
	if(info.code == 0): func <- !.value(info.mtime_ms)
	os.set_last_errno(info.code)
	let e = os.error_from_errno(info.code, "failed to read the modification time of \"$path\"")
	if(os.errno_name(info.code) == "ENOENT"): !.not_found(e) else: !.err(e)
}

// The kind of an entry whose dirent type was unknown: lstat it.
bind _entry_kind = fn(dir_path: string, name: string) FileKind: {
	let info = _stat_path("$dir_path/$name", false)
	if(info.code != 0): FileKind.other else: _kind_from_mode(info.mode)
}

// dirent d_type: DT_DIR = 4, DT_REG = 8, DT_LNK = 10, DT_UNKNOWN = 0.
bind _kind_from_dtype = fn(dtype: int, dir_path: string, name: string) FileKind: {
	if(dtype == 4): FileKind.dir
	else if(dtype == 8): FileKind.file
	else if(dtype == 10): FileKind.symlink
	else if(dtype == 0): _entry_kind(dir_path, name)
	else: FileKind.other
}

// Lists the entries of the directory at `path`, sorted by name. `.` and `..` are left out, and
// symbolic links are reported as links, not followed.
//
// ```lowlight
// let entries = fs.read_dir("src"): default panic
// for(e in entries): if(e.kind == fs.FileKind.file): println(e.name)
// ```
//
// # Errors
// [`FileResult.not_found`] if nothing exists at `path`; [`FileResult.err`] if `path` isn't a
// directory or can't be read, with the OS's description.
bind read_dir = fn(path: string) FileResult[[DirEntry]]: {
	let path_z = path._nul_terminated()
	let what = "failed to read directory \"$path\""
	if(path.len() == 0 or path.contains_byte(u8(0))): {
		os.set_last_errno(22)
		func <- !.err(os.error_from_errno(22, what))
	}
	let entries: [DirEntry] = []
	let code = comptime if(comp.TARGET.os == comp.TargetOs.linux): {
		let sys_openat = comptime if(comp.TARGET.arch == comp.TargetArch.arm64): 56 else comptime if(comp.TARGET.arch == comp.TargetArch.amd64): 257 else: comp.compile_error("std/fs: unsupported Linux architecture for openat")
		let sys_close = comptime if(comp.TARGET.arch == comp.TargetArch.arm64): 57 else comptime if(comp.TARGET.arch == comp.TargetArch.amd64): 3 else: comp.compile_error("std/fs: unsupported Linux architecture for close")
		let sys_getdents64 = comptime if(comp.TARGET.arch == comp.TargetArch.arm64): 61 else comptime if(comp.TARGET.arch == comp.TargetArch.amd64): 217 else: comp.compile_error("std/fs: unsupported Linux architecture for getdents64")
		// O_RDONLY | O_DIRECTORY | O_CLOEXEC
		let open_flags = comptime if(comp.TARGET.arch == comp.TargetArch.arm64): 540672 else comptime if(comp.TARGET.arch == comp.TargetArch.amd64): 589824 else: comp.compile_error("std/fs: unsupported Linux architecture for open flags")
		unsafe {
			let fd = raw.syscall(sys_openat, -100, int(raw.c_str(path_z).addr()), open_flags, 0, 0, 0)
			while(fd == -4): fd = raw.syscall(sys_openat, -100, int(raw.c_str(path_z).addr()), open_flags, 0, 0, 0)
			if(fd < 0): -fd
			else: {
				let buf = raw.alloc[u8](8192)
				let read_err = 0
				for(true): {
					let n = raw.syscall(sys_getdents64, fd, int(buf.addr()), 8192, 0, 0, 0)
					if(n == -4): next <-
					if(n == 0): for <-
					if(n < 0): {
						read_err = -n
						for <-
					}
					let off = 0
					for(off + 19 <= n): {
						let rlen = int(buf.add(off + 16).cast[u16]().read())
						if(rlen <= 0 or off + rlen > n): for <-
						let name = raw.string_at(buf.add(off + 19))
						if(name != "." and name != ".."): {
							let kind = _kind_from_dtype(int(buf.add(off + 18).read()), path, name)
							entries.push(DirEntry[name: own name, kind: kind])
						}
						off += rlen
					}
				}
				raw.free(buf)
				let _ = raw.syscall(sys_close, fd, 0, 0, 0, 0, 0)
				read_err
			}
		}
	} else comptime if(comp.TARGET.os == comp.TargetOs.darwin): {
		unsafe {
			let d = _fs_opendir(raw.c_str(path_z))
			if(d.is_null()): os.last_errno()
			else: {
				let read_err = 0
				for(true): {
					os.set_last_errno(0)
					let de = _fs_readdir(d)
					if(de.is_null()): {
						read_err = os.last_errno()
						for <-
					}
					let name = raw.string_at(de.add(21))
					if(name != "." and name != ".."): {
						let kind = _kind_from_dtype(int(de.add(20).read()), path, name)
						entries.push(DirEntry[name: own name, kind: kind])
					}
				}
				let _ = _fs_closedir(d)
				read_err
			}
		}
	} else: 38
	if(code != 0): {
		os.set_last_errno(code)
		let e = os.error_from_errno(code, what)
		func <- if(os.errno_name(code) == "ENOENT"): !.not_found(e) else: !.err(e)
	}
	entries.sort_by(cl(a: DirEntry, b: DirEntry) int: a.name.cmp(b.name))
	!.value(own entries)
}

// One entry found by [`walk_dir`].
define WalkEntry struct [
	// The entry's path relative to the walked root, with `/` between components (`src/main.ll`).
	path: string,
	// What the entry is. A symbolic link is reported as [`FileKind.symlink`] and never descended
	// into.
	kind: FileKind,
	// How deep the entry is: `1` for the root's own children, `2` for theirs, and so on.
	depth: int,
]

bind _walk_into = fn(dir: string, rel: string, depth: int, out: &[WalkEntry]) FileResult[int]: {
	let entries = read_dir(dir):
		when not_found(own e): func <- !.not_found(e)
		default err(own e): func <- !.err(e)
	for(e in entries): {
		let child_rel = if(rel.len() == 0): e.name.copy() else: "$rel/${e.name}"
		out.push(WalkEntry[path: child_rel.copy(), kind: e.kind, depth: depth])
		if(e.kind == FileKind.dir): {
			let child_dir = if(dir.ends_with("/")): "$dir${e.name}" else: "$dir/${e.name}"
			_walk_into(child_dir, child_rel, depth + 1, &out):
				// Removed while walking: nothing left to list.
				when not_found(_): {}
				default err(own err_v): func <- !.err(err_v)
		}
	}
	!.value(entries.len())
}

// Lists everything under the directory `root`, depth first: each directory's entries in name
// order, with a subdirectory's contents right after the subdirectory itself. `root` itself is not
// listed.
//
// Symbolic links are listed but never followed, so a link back to an ancestor can't loop and the
// walk never leaves `root`.
//
// ```lowlight
// let all = fs.walk_dir("src"): default panic
// for(e in all): if(e.kind == fs.FileKind.file and e.path.ends_with(".ll")): println(e.path)
// ```
//
// # Errors
// [`FileResult.not_found`] if nothing exists at `root`; [`FileResult.err`] if `root` isn't a
// directory or a directory under it can't be read, with the OS's description. A directory removed
// during the walk is skipped.
bind walk_dir = fn(root: string) FileResult[[WalkEntry]]: {
	let out: [WalkEntry] = []
	_walk_into(root, "", 1, &out):
		when not_found(own e): func <- !.not_found(e)
		default err(own e): func <- !.err(e)
	!.value(own out)
}

// A newly created temporary file from [`create_temp_file`]: the open file and where it is.
//
// Dropping it closes the file but leaves it on disk; remove it with [`remove_file`] when done.
define TempFile struct [
	// The file, open for reading and writing.
	file: File,
	// The file's full path.
	path: string,
]

// Creates a new, empty file with a unique name in `dir` (the system temporary directory,
// [`os.temp_dir`], when `dir` is `""`) and opens it for reading and writing. The name is
// `prefix` followed by random characters.
//
// The file is created exclusively (it never opens a file that already exists, so another process
// can't plant one at the name) and is readable and writable only by its owner (mode `0600`).
// Nothing removes it automatically.
//
// ```lowlight
// let tmp = fs.create_temp_file("", "report-"): default panic
// tmp.file.write_string("draft"): default panic
// fs.remove_file(tmp.path): default panic
// ```
//
// # Errors
// [`FileResult.not_found`] if `dir` doesn't exist; [`FileResult.err`] if `prefix` contains `/`
// or a NUL byte (`EINVAL`), or the file can't be created, with the OS's description.
bind create_temp_file = fn(dir: string, prefix: string) FileResult[TempFile]: {
	let base = if(dir.len() == 0): os.temp_dir() else: dir.copy()
	if(base.len() > 1 and base.ends_with("/")): base = base[0..base.len() - 1]
	if(prefix.contains_byte(u8(47)) or prefix.contains_byte(u8(0)) or base.contains_byte(u8(0))): {
		os.set_last_errno(22)
		func <- !.err(os.error_from_errno(22, "invalid temporary file prefix \"$prefix\" in \"$base\""))
	}
	let what = "failed to create a temporary file in \"$base\""
	comptime if(comp.TARGET.os == comp.TargetOs.linux): {
		let sys_openat = comptime if(comp.TARGET.arch == comp.TargetArch.arm64): 56 else comptime if(comp.TARGET.arch == comp.TargetArch.amd64): 257 else: comp.compile_error("std/fs: unsupported Linux architecture for openat")
		let sys_getrandom = comptime if(comp.TARGET.arch == comp.TargetArch.arm64): 278 else comptime if(comp.TARGET.arch == comp.TargetArch.amd64): 318 else: comp.compile_error("std/fs: unsupported Linux architecture for getrandom")
		// O_RDWR | O_CREAT | O_EXCL | O_CLOEXEC
		let flags = 524482
		let alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
		let code = 17
		for(_ in 0..100): {
			let path = "$base/$prefix"
			let got = 0
			unsafe {
				let rnd = raw.alloc[u8](12)
				got = raw.syscall(sys_getrandom, int(rnd.addr()), 12, 0, 0, 0, 0)
				while(got == -4): got = raw.syscall(sys_getrandom, int(rnd.addr()), 12, 0, 0, 0, 0)
				if(got == 12):
					for(i in 0..12): path.push_byte(alphabet.byte_at(int(rnd.add(i).read()) % 36))
				raw.free(rnd)
			}
			if(got != 12): {
				code = if(got < 0): -got else: 5
				for <-
			}
			let fd = unsafe raw.syscall(sys_openat, -100, int(raw.c_str(path).addr()), flags, 384, 0, 0)
			while(fd == -4): fd = unsafe raw.syscall(sys_openat, -100, int(raw.c_str(path).addr()), flags, 384, 0, 0)
			if(fd >= 0): func <- !.value(
				TempFile[
					file: File[
						_handle: unsafe raw.null[u8](),
						_fd: fd,
						_is_open: true,
						_has_err: false,
						_wbuf: unsafe raw.null[u8](),
						_wlen: 0,
						_wcap: 0,
					],
					path: own path,
				]
			)
			code = -fd
			// Only a name collision is worth another try.
			if(code != 17): for <-
		}
		os.set_last_errno(code)
		let e = os.error_from_errno(code, what)
		if(os.errno_name(code) == "ENOENT"): !.not_found(e) else: !.err(e)
	} else comptime if(comp.TARGET.os == comp.TargetOs.darwin): {
		// mkstemp creates the file with O_EXCL and mode 0600.
		let template = "$base/${prefix}XXXXXXXXXX"
		let n = template.len()
		unsafe {
			let buf = raw.alloc[u8](n + 1)
			for(i in 0..n): buf.add(i).write(template.byte_at(i))
			buf.add(n).write(u8(0))
			let fd = _fs_mkstemp(buf)
			if(fd < i32(0)): {
				let code = os.last_errno()
				raw.free(buf)
				let e = os.error_from_errno(code, what)
				func <- if(os.errno_name(code) == "ENOENT"): !.not_found(e) else: !.err(e)
			}
			let path = raw.string_at(buf)
			raw.free(buf)
			// FD_CLOEXEC, as File.open sets.
			let _ = _fs_fcntl(fd, i32(2), i32(1))
			let fp = _fs_fdopen(fd, raw.c_str("w+b"))
			if(fp.is_null()): {
				let code = os.last_errno()
				let _ = _fs_close(fd)
				let _ = _fs_remove(raw.c_str(path))
				os.set_last_errno(code)
				func <- !.err(os.error_from_errno(code, what))
			}
			!.value(
				TempFile[
					file: File[
						_handle: fp,
						_fd: -1,
						_is_open: true,
						_has_err: false,
						_wbuf: raw.null[u8](),
						_wlen: 0,
						_wcap: 0,
					],
					path: own path,
				]
			)
		}
	} else: {
		let _ = what.len()
		!.err(Error.new("create_temp_file is unsupported on this target"))
	}
}

// -----------------------------------------------------------------------------
// Inline Unit Tests
// -----------------------------------------------------------------------------

@test_only
extern getenv as _test_getenv: fn(name: raw.Ptr[u8]) raw.Ptr[u8]

comptime if(comp.TARGET.os == comp.TargetOs.darwin): {
	@test_only
	extern clock_gettime as _fs_test_clock: fn(clk_id: i32, ts: raw.Ptr[u8]) i32
}

@test_only
bind _test_tmp_path = fn(name: string) string: {
	let base = unsafe raw.string_at(_test_getenv(raw.c_str("TMPDIR")))
	if(base.len() == 0): base = "/tmp"
	if(base.len() > 1 and base.byte_at(base.len() - 1) == u8(47)): base = base[0..base.len() - 1]
	let stamp = comptime if(comp.TARGET.os == comp.TargetOs.linux): {
		let sys_clock = comptime if(comp.TARGET.arch == comp.TargetArch.arm64): 113 else comptime if(comp.TARGET.arch == comp.TargetArch.amd64): 228 else: comp.compile_error("std/fs: unsupported Linux architecture for clock_gettime")
		unsafe {
			let ts = raw.alloc[int](2)
			ts.write(0)
			ts.add(1).write(0)
			let _ = raw.syscall(sys_clock, 0, int(ts.addr()), 0, 0, 0, 0)
			let n = ts.read() * 1000000000 + ts.add(1).read()
			raw.free(ts)
			n
		}
	} else comptime if(comp.TARGET.os == comp.TargetOs.darwin): {
		unsafe {
			let ts = raw.alloc[int](2)
			ts.write(0)
			ts.add(1).write(0)
			let _ = _fs_test_clock(i32(0), ts.cast[u8]())
			let n = ts.read() * 1000000000 + ts.add(1).read()
			raw.free(ts)
			n
		}
	} else: 1
	"$base/lowlight_test_${name}_${os.pid()}_$stamp"
}

@test("filesystem paths given as borrowed slices stop at the slice end")
bind test_fs_slice_paths = fn(): {
	let base = _test_tmp_path("fs_slice")
	let keep = "${base}_keep"
	let _ = remove_file(base)
	let _ = remove_file(keep)
	assert(write_file(keep, "keep me").is_ok(), "write the longer path")
	assert(write_file(keep[0..base.len()], "short").is_ok(), "write through a slice of the longer path")
	assert(exists(base), "the slice named the shorter path")
	assert(read_file(keep): default panic == "keep me", "the longer path was not touched")
	remove_file(keep[0..base.len()]): default panic
	assert(not exists(base), "the shorter path is gone")
	assert(exists(keep), "the longer path still exists")
	let _ = remove_file(keep)
}

@test("filesystem high-level operations: write, read, append, copy, rename, remove")
bind test_fs_high_level = fn(): {
	let prefix = _test_tmp_path("fs_hl")
	let p1 = "$prefix.txt"
	let p2 = "${prefix}_copy.txt"
	let p3 = "${prefix}_renamed.txt"

	// Clean up any stale files from previous runs
	let _ = remove_file(p1)
	let _ = remove_file(p2)
	let _ = remove_file(p3)

	assert(write_file(p1, "hello lowlight\n").is_ok(), "write_file succeeds")
	assert(exists(p1), "file exists after write")

	let sz = file_size(p1): default panic
	assert(sz == 15, "file_size is 15")

	let content = read_file(p1): default panic
	assert(content == "hello lowlight\n", "content matches")

	assert(append_file(p1, "appended line\n").is_ok(), "append_file succeeds")
	let appended = read_file(p1): default panic
	assert(appended == "hello lowlight\nappended line\n", "appended content matches")

	let copied = copy_file(p1, p2): default panic
	assert(copied == 29, "copy_file returns the byte count")
	assert(exists(p2), "copied file exists")
	let cp_content = read_file(p2): default panic
	assert(cp_content == "hello lowlight\nappended line\n", "copied content matches")

	rename_file(p2, p3): default panic
	assert(not exists(p2), "old path does not exist after rename")
	assert(exists(p3), "new path exists after rename")

	remove_file(p1): default panic
	remove_file(p3): default panic
	assert(not exists(p1), "p1 does not exist after remove")
	assert(not exists(p3), "p3 does not exist after remove")
	assert(not exists(""), "empty path does not exist")

	let tmp_parent = unsafe raw.string_at(_test_getenv(raw.c_str("TMPDIR")))
	if(tmp_parent.len() == 0): tmp_parent = "/tmp"
	assert(exists(tmp_parent), "exists returns true for directory")
}

@test("filesystem binary byte I/O: write_bytes, read_bytes")
bind test_fs_bytes = fn(): {
	let path = "${_test_tmp_path("fs_bytes")}.bin"
	let _ = remove_file(path)

	let test_data: [u8] = [u8(0), u8(127), u8(128), u8(255), u8(42)]
	let w_res! = write_bytes(path, test_data)
	assert(w_res!.is_ok(), "write_bytes succeeds")

	let read_data = read_bytes(path): default panic
	assert(read_data.len() == 5, "read_data length matches")
	assert(read_data[0] == u8(0), "byte 0 matches")
	assert(read_data[1] == u8(127), "byte 1 matches")
	assert(read_data[2] == u8(128), "byte 2 matches")
	assert(read_data[3] == u8(255), "byte 3 matches")
	assert(read_data[4] == u8(42), "byte 4 matches")

	remove_file(path): default panic
}

@test("filesystem File stream operations: seek, tell, read, write, flush, close")
bind test_fs_file_stream = fn(): {
	let path = "${_test_tmp_path("fs_stream")}.txt"
	let _ = remove_file(path)

	let f_w = File.open_write(path): default panic
	assert(f_w.is_valid(), "file stream is valid")
	let w1_res! = f_w.write_string("ABCDEF012345")
	assert(w1_res!.is_ok(), "write_string succeeds")
	assert(f_w.flush().is_ok(), "flush succeeds")
	assert(f_w.close().is_ok(), "close succeeds")
	assert(f_w.close().peek_err()?.message() == "file is not open", "closing twice fails")

	let f_rw = File.open_read_write(path): default panic

	let seek_res! = f_rw.seek(6, SEEK_SET)
	assert(seek_res!.is_ok(), "seek to offset 6")
	let tell_res! = f_rw.tell()
	assert(tell_res!.is_ok(), "tell succeeds")
	assert(tell_res!.unwrap() == 6, "position is 6")

	let rem_res! = f_rw.read_to_string()
	assert(rem_res!.is_ok(), "read_to_string succeeds")
	assert(rem_res!.unwrap() == "012345", "read from offset matches")

	f_rw.close(): default panic
	remove_file(path): default panic
}

@test_only
extern pipe as _test_pipe: fn(fds: raw.Ptr[i32]) i32

@test_only
extern close as _test_close: fn(fd: i32) i32

@test("filesystem non-seekable streams: read_bytes and read_to_string read a pipe to EOF")
bind test_fs_non_seekable = fn(): {
	// Larger than the old 8 KiB fallback but within the minimum pipe buffer (16 KiB on macOS).
	let payload_len = 12000
	let run = cl(as_string: bool): {
		unsafe {
			let fds = raw.alloc[i32](2)
			assert(_test_pipe(fds) == i32(0), "pipe() succeeds")
			let payload: [u8] = []
			for(i in 0..payload_len): payload.push(u8(65 + i % 26))
			let w = File.open_write("/dev/fd/${fds[1]}"): default panic
			assert(w.write_bytes(payload).unwrap() == payload_len, "pipe write succeeds")
			assert(w.close().is_ok(), "pipe writer stream closes")

			// The stream may hold a dup of the fd; close the original so the reader sees EOF.
			let _ = _test_close(fds[1])
			let path = "/dev/fd/${fds[0]}"
			if(as_string): {
				let f = File.open_read(path): default panic
				assert(f.size().is_err(), "size fails on a pipe")
				let s! = f.read_to_string()
				assert(s!.is_ok(), "read_to_string on pipe succeeds")
				assert(s!.unwrap().len() == payload_len, "read_to_string reads the whole pipe")
			} else: {
				let data = read_bytes(path): default panic
				assert(data.len() == payload_len, "read_bytes reads the whole pipe")
				assert(
					data[payload_len - 1] == u8(65 + (payload_len - 1) % 26),
					"last byte matches",
				)
			}
			let _ = _test_close(fds[0])
			raw.free(fds)
		}
	}
	run(false)
	run(true)
}

@test("filesystem read errors are reported instead of treated as EOF")
bind test_fs_read_errors = fn(): {
	let path = "${_test_tmp_path("fs_ferror")}.txt"
	assert(write_file(path, "data").is_ok(), "write_file succeeds")

	// Reading from a write-only stream sets the stream error flag.
	let f = File.open_append(path): default panic
	assert(f.read_to_string().is_err(), "read_to_string reports ferror")
	let seen = ""
	f.read_bytes(4):
		when eof(_): seen = "eof"
		default err(_): seen = "err"
	assert(seen == "err", "read_bytes reports ferror as `err`, not `eof`")
	assert(f.read_all_bytes().is_err(), "read_all_bytes reports ferror")
	f.close(): default panic

	let closed = File.open_read(path): default panic
	assert(closed.close().is_ok(), "close succeeds")
	assert(closed.close().is_err(), "second close reports failure")
	assert(closed.flush().is_err(), "flush on closed file reports failure")
	assert(closed.read_all_bytes().is_err(), "read on closed file fails")

	remove_file(path): default panic
}

@test("filesystem remove and rename tell a missing path from other failures")
bind test_fs_remove_rename_failures = fn(): {
	let missing = "${_test_tmp_path("fs_missing")}.txt"
	let seen = ""
	remove_file(missing):
		when not_found(e): seen = e.message()
		default err(_): seen = "err"
	assert(
		seen.contains("No such file or directory"),
		"a missing file is `not_found` with the OS message",
	)

	rename_file(missing, "$missing.new"):
		when not_found(_): seen = "not_found"
		default err(_): seen = "err"
	assert(seen == "not_found", "renaming a missing file is `not_found`")

	let real = "${_test_tmp_path("fs_real")}.txt"
	write_file(real, "x"): default panic
	rename_file(real, "/nonexistent_dir_lowlight/x.txt"):
		when not_found(_): seen = "not_found"
		default err(_): seen = "err"
	assert(seen == "err", "a missing destination directory is `err`, not `not_found`")

	let dir = _test_tmp_path("fs_dir")
	os.mkdir(dir): default panic
	write_file("$dir/f", "x"): default panic
	remove_file(dir):
		when not_found(_): seen = "not_found"
		default err(e): seen = e.message()
	assert(seen.starts_with("failed to remove"), "removing a non-empty directory is `err`")
	remove_file("$dir/f"): default panic
	remove_file(dir): default panic
	remove_file(real): default panic
}

@test("filesystem open and read report a missing file, end of file, and OS reasons")
bind test_fs_open_and_read_failures = fn(): {
	let missing = "${_test_tmp_path("fs_open_missing")}.txt"
	let seen = ""
	read_file(missing):
		when not_found(e): seen = e.message()
		default err(_): seen = "err"
	assert(
		seen == "failed to open \"$missing\" for reading: No such file or directory",
		"a missing file is `not_found` with the OS message",
	)
	File.open_write("/nonexistent_lowlight_dir/x.txt"):
		when not_found(e): seen = if(e.has_code("ENOENT")): "not_found" else: "no code"
		default err(_): seen = "err"
	assert(seen == "not_found", "a missing directory is `not_found`, coded with the errno name")
	let path = "${_test_tmp_path("fs_chunks")}.txt"
	write_file(path, "abcdefg"): default panic
	let f = File.open_read(path): default panic
	let chunks: [string] = []
	for(true): {
		let chunk = f.read_bytes(3):
			when eof(_): for <-
			default panic
		let s = ""
		for(b in chunk): s.push_byte(b)
		chunks.push(own s)
	}
	assert(chunks.join(",") == "abc,def,g", "read_bytes reads pieces until `eof`")
	assert(
		write_file("/nonexistent_lowlight_dir/x.txt", "x").is_err(),
		"write_file into a missing directory fails",
	)
	remove_file(path): default panic
}

comptime if(comp.TARGET.os == comp.TargetOs.darwin): {
	@test_only
	extern link as _fs_test_link: fn(existing: raw.Ptr[u8], linkpath: raw.Ptr[u8]) i32

	@test_only
	extern symlink as _fs_test_symlink: fn(target: raw.Ptr[u8], linkpath: raw.Ptr[u8]) i32
}

@test_only
bind _test_link_pair = fn(existing: string, linkpath: string, sym: bool) bool: {
	let existing_z = existing._nul_terminated()
	let linkpath_z = linkpath._nul_terminated()
	comptime if(comp.TARGET.os == comp.TargetOs.darwin): {
		if(sym): unsafe (_fs_test_symlink(raw.c_str(existing_z), raw.c_str(linkpath_z)) == i32(0))
		else: unsafe (_fs_test_link(raw.c_str(existing_z), raw.c_str(linkpath_z)) == i32(0))
	} else comptime if(comp.TARGET.os == comp.TargetOs.linux): {
		if(sym): {
			let sys_sym = comptime if(comp.TARGET.arch == comp.TargetArch.arm64): 36 else comptime if(comp.TARGET.arch == comp.TargetArch.amd64): 266 else: comp.compile_error("std/fs: unsupported Linux architecture for symlinkat")
			unsafe raw.syscall(sys_sym, int(raw.c_str(existing_z).addr()), -100, int(raw.c_str(linkpath_z).addr()), 0, 0, 0) == 0
		} else: {
			let sys_lnk = comptime if(comp.TARGET.arch == comp.TargetArch.arm64): 37 else comptime if(comp.TARGET.arch == comp.TargetArch.amd64): 265 else: comp.compile_error("std/fs: unsupported Linux architecture for linkat")
			unsafe raw.syscall(sys_lnk, -100, int(raw.c_str(existing_z).addr()), -100, int(raw.c_str(linkpath_z).addr()), 0, 0) == 0
		}
	} else: {
		let _ = existing.len() + linkpath.len()
		false
	}
}

@test_only
bind _assert_file_einval = fn(r!: own FileResult[int], label: string): {
	let ok = false
	r!:
		when err(e): ok = e.has_code("EINVAL")
		default: {}
	assert(ok, label)
}

@test("filesystem copy_file self-copy guard, NUL byte checks, zero-copy bytes, and buffered coherence")
bind test_fs_safety_zero_copy_and_buffering = fn(): {
	let base = _test_tmp_path("fs_safe")
	let _ = os.remove_all(base)
	os.mkdir_p(base): default panic

	let p = "${base}/orig.txt"
	let payload = "keep this content intact!"
	write_file(p, payload): default panic

	_assert_file_einval(copy_file(p, p), "copy_file refuses identical path")
	_assert_file_einval(copy_file(p, "${base}/./orig.txt"), "copy_file refuses ./ alias")

	let hard = "${base}/hard.txt"
	let sym = "${base}/sym.txt"
	assert(_test_link_pair(p, hard, false), "hardlink succeeds")
	assert(_test_link_pair(p, sym, true), "symlink succeeds")
	_assert_file_einval(copy_file(p, hard), "copy_file refuses hardlink to same inode")
	_assert_file_einval(copy_file(p, sym), "copy_file refuses symlink to same inode")
	_assert_file_einval(copy_file(sym, p), "copy_file from symlink to target refuses self-copy")
	let kept = read_file(p): default panic
	assert(kept == payload, "original file content preserved after rejected self-copies")

	// Interior NUL rejection
	let nul_p = "${base}/bad"
	nul_p.push_byte(u8(0))
	nul_p.push(".txt")
	assert(not exists(nul_p), "exists rejects interior NUL")
	let got_open_r = false
	File.open_read(nul_p):
		when err(e): got_open_r = e.has_code("EINVAL")
		default: {}
	assert(got_open_r, "open_read rejects interior NUL")
	let got_open_w = false
	File.open_write(nul_p):
		when err(e): got_open_w = e.has_code("EINVAL")
		default: {}
	assert(got_open_w, "open_write rejects interior NUL")
	let got_rm = false
	remove_file(nul_p):
		when err(e): got_rm = e.has_code("EINVAL")
		default: {}
	assert(got_rm, "remove_file rejects interior NUL")
	let got_ren = false
	rename_file(p, nul_p):
		when err(e): got_ren = e.has_code("EINVAL")
		default: {}
	assert(got_ren, "rename_file rejects interior NUL dst")
	_assert_file_einval(copy_file(p, nul_p), "copy_file rejects interior NUL dst")
	let nul_m = "r"
	nul_m.push_byte(u8(0))
	let got_mode = false
	File.open(p, nul_m):
		when err(e): got_mode = e.has_code("EINVAL")
		default: {}
	assert(got_mode, "File.open rejects interior NUL mode")

	// Multi-chunk zero-copy write_bytes / read_bytes / read_all_bytes (> 32 KiB)
	let big_path = "${base}/big.bin"
	let big: [u8] = []
	for(i in 0..40000): big.push(u8((i * 13 + 7) % 251))
	write_bytes(big_path, big): default panic
	let got_big = read_bytes(big_path): default panic
	assert(got_big.len() == 40000, "zero-copy roundtrip len")
	assert(got_big[0] == u8(7) and got_big[39999] == big[39999], "zero-copy roundtrip bytes match")

	let f_big = File.open_read(big_path): default panic
	let chunk1 = f_big.read_bytes(100000):
		when eof(_): panic("unexpected eof")
		default panic
	assert(chunk1.len() == 40000 and chunk1[1234] == big[1234], "oversized max_bytes shrinks cleanly")
	f_big.close(): default panic

	// Small buffered writes + seek/tell/read coherence without explicit flush
	let rw_path = "${base}/rw_buf.txt"
	let rw = File.open(rw_path, "w+b"): default panic
	for(i in 0..200): rw.write_string("ab"): default panic
	assert(rw.tell().unwrap() == 400, "tell accounts for buffered writes")
	assert(rw.seek(0, SEEK_SET).unwrap() == 0, "seek flushes buffered writes")
	let back = rw.read_to_string(): default panic
	assert(back.len() == 400 and back.starts_with("abababab"), "read sees flushed writes")
	rw.close(): default panic

	let _ = os.remove_all(base)
}

// Creates a symbolic link at `link_path` pointing to `target`.
//
// # Errors
// Returns [`Status.err`] if `target` or `link_path` is invalid, `link_path` already exists,
// or the OS rejects creating the symlink.
bind symlink = fn(target: string, link_path: string) Status: {
	let target_z = target._nul_terminated()
	let link_path_z = link_path._nul_terminated()
	if(target.len() == 0 or target.contains_byte(u8(0)) or link_path.len() == 0 or link_path.contains_byte(u8(0))): {
		os.set_last_errno(22)
		func <- !.err(os.error_from_errno(22, "failed to create symlink \"$link_path\" -> \"$target\""))
	}
	comptime if(comp.TARGET.os == comp.TargetOs.linux or comp.TARGET.os == comp.TargetOs.darwin): {
		let code = comptime if(comp.TARGET.os == comp.TargetOs.linux): {
			let sys_symlinkat = comptime if(comp.TARGET.arch == comp.TargetArch.arm64): 36 else comptime if(comp.TARGET.arch == comp.TargetArch.amd64): 266 else: comp.compile_error("std/fs: unsupported Linux architecture for symlinkat")
			let rc = unsafe raw.syscall(
				sys_symlinkat,
				int(raw.c_str(target_z).addr()),
				-100,
				int(raw.c_str(link_path_z).addr()),
				0,
				0,
				0,
			)
			if(rc == 0): func <- !.value
			let c = -rc
			os.set_last_errno(c)
			c
		} else: {
			if(unsafe _fs_symlink(raw.c_str(target_z), raw.c_str(link_path_z)) == i32(0)): func <- !.value
			os.last_errno()
		}
		!.err(os.error_from_errno(code, "failed to create symlink \"$link_path\" -> \"$target\""))
	} else: {
		let _ = target.len() + link_path.len()
		!.err(Error.new("symlink is unsupported on this target"))
	}
}

// Reads the target path stored in the symbolic link at `path`.
//
// # Errors
// Returns [`Result.err`] if `path` does not exist, is not a symbolic link, or cannot be read.
bind read_link = fn(path: string) Result[string]: {
	let path_z = path._nul_terminated()
	if(path.len() == 0 or path.contains_byte(u8(0))): {
		os.set_last_errno(22)
		func <- !.err(os.error_from_errno(22, "failed to read symlink \"$path\""))
	}
	comptime if(comp.TARGET.os == comp.TargetOs.linux or comp.TARGET.os == comp.TargetOs.darwin): {
		let cap = 4096
		for(true): {
			let buf = unsafe raw.alloc[u8](cap)
			let n = comptime if(comp.TARGET.os == comp.TargetOs.linux): {
				let sys_readlinkat = comptime if(comp.TARGET.arch == comp.TargetArch.arm64): 78 else comptime if(comp.TARGET.arch == comp.TargetArch.amd64): 267 else: comp.compile_error("std/fs: unsupported Linux architecture for readlinkat")
				unsafe raw.syscall(
					sys_readlinkat,
					-100,
					int(raw.c_str(path_z).addr()),
					int(buf.addr()),
					cap,
					0,
					0,
				)
			} else: {
				unsafe _fs_readlink(raw.c_str(path_z), buf, cap)
			}
			if(n < 0): {
				let code = comptime if(comp.TARGET.os == comp.TargetOs.linux): {
					let c = -n
					os.set_last_errno(c)
					c
				} else: os.last_errno()
				unsafe raw.free(buf)
				func <- !.err(os.error_from_errno(code, "failed to read symlink \"$path\""))
			}
			if(n < cap or cap >= 65536): {
				let out = string.with_capacity(n)
				for(i in 0..n): out.push_byte(unsafe buf.add(i).read())
				unsafe raw.free(buf)
				func <- !.value(own out)
			}
			unsafe raw.free(buf)
			cap *= 2
		}
		!.err(Error.new("failed to read symlink \"$path\""))
	} else: {
		let _ = path.len()
		!.err(Error.new("read_link is unsupported on this target"))
	}
}

@test("fs symlink and read_link")
bind test_fs_symlink_and_read_link = fn(): {
	let base = _test_tmp_path("symlink")
	let _ = os.remove_all(base)
	os.mkdir_p(base): default panic

	let target = "${base}/target.txt"
	let link = "${base}/link.txt"
	write_file(target, "linked"): default panic
	symlink(target, link): default panic
	let resolved = read_link(link): default panic
	assert(resolved == target, "read_link returns symlink target")
	let content = read_file(link): default panic
	assert(content == "linked", "reading through symlink returns target content")

	assert(read_link("${base}/missing").is_err(), "read_link on missing path fails")
	assert(read_link(target).is_err(), "read_link on regular file fails")
	assert(symlink(target, link).is_err(), "symlink fails when destination already exists")

	let _ = os.remove_all(base)
}

@test("fs is_dir, is_file, is_symlink, and modified_time_ms on files, directories, links, and missing paths")
bind test_fs_metadata = fn(): {
	let base = _test_tmp_path("meta")
	let _ = os.remove_all(base)
	os.mkdir_p("${base}/sub"): default panic
	let file = "${base}/a.txt"
	write_file(file, "x"): default panic
	let file_link = "${base}/file_link"
	let dir_link = "${base}/dir_link"
	let dangling = "${base}/dangling"
	symlink(file, file_link): default panic
	symlink("${base}/sub", dir_link): default panic
	symlink("${base}/nope", dangling): default panic
	let missing = "${base}/missing"

	assert(is_file(file) and not is_dir(file) and not is_symlink(file), "regular file")
	assert(is_dir("${base}/sub") and not is_file("${base}/sub") and not is_symlink("${base}/sub"), "directory")
	assert(is_symlink(file_link) and is_file(file_link) and not is_dir(file_link), "link to a file")
	assert(is_symlink(dir_link) and is_dir(dir_link) and not is_file(dir_link), "link to a directory")
	assert(is_symlink(dangling) and not is_file(dangling) and not is_dir(dangling), "dangling link")
	assert(not is_file(missing) and not is_dir(missing) and not is_symlink(missing), "missing path")
	assert(not is_file("") and not is_dir("") and not is_symlink(""), "empty path")

	let mtime = modified_time_ms(file): default panic
	// 2020-01-01 .. 2200-01-01: a plausible wall-clock time in milliseconds.
	assert(mtime > 1577836800000 and mtime < 7258118400000, "modified_time_ms is epoch milliseconds")
	let via_link = modified_time_ms(file_link): default panic
	assert(via_link == mtime, "modified_time_ms follows symlinks")
	let got_missing = false
	modified_time_ms(missing):
		when not_found(_): got_missing = true
		default: {}
	assert(got_missing, "modified_time_ms reports a missing path as not_found")
	let got_dangling = false
	modified_time_ms(dangling):
		when not_found(_): got_dangling = true
		default: {}
	assert(got_dangling, "modified_time_ms through a dangling link is not_found")

	let _ = os.remove_all(base)
}

@test("fs read_dir lists empty, populated, and missing directories")
bind test_fs_read_dir = fn(): {
	let base = _test_tmp_path("readdir")
	let _ = os.remove_all(base)
	os.mkdir_p("${base}/empty"): default panic
	os.mkdir_p("${base}/full/zdir"): default panic
	write_file("${base}/full/b.txt", "b"): default panic
	write_file("${base}/full/a.txt", "a"): default panic
	symlink("${base}/full/a.txt", "${base}/full/link"): default panic

	let empty = read_dir("${base}/empty"): default panic
	assert(empty.len() == 0, "empty directory has no entries")

	let full = read_dir("${base}/full"): default panic
	assert(full.len() == 4, "populated directory lists every entry but . and ..")
	assert(full[0].name == "a.txt" and full[0].kind == FileKind.file, "a.txt is a file")
	assert(full[1].name == "b.txt" and full[1].kind == FileKind.file, "b.txt is a file")
	assert(full[2].name == "link" and full[2].kind == FileKind.symlink, "link is reported as a link")
	assert(full[3].name == "zdir" and full[3].kind == FileKind.dir, "zdir is a directory")

	let got_missing = false
	read_dir("${base}/missing"):
		when not_found(_): got_missing = true
		default: {}
	assert(got_missing, "read_dir on a missing directory is not_found")
	let got_not_dir = false
	read_dir("${base}/full/a.txt"):
		when err(e): got_not_dir = e.has_code("ENOTDIR")
		default: {}
	assert(got_not_dir, "read_dir on a file fails with ENOTDIR")
	let got_empty = false
	read_dir(""):
		when err(e): got_empty = e.has_code("EINVAL")
		default: {}
	assert(got_empty, "read_dir rejects an empty path")

	let _ = os.remove_all(base)
}

@test("fs walk_dir lists nested directories depth first and does not follow symlink loops")
bind test_fs_walk_dir = fn(): {
	let base = _test_tmp_path("walk")
	let _ = os.remove_all(base)
	os.mkdir_p("${base}/root/a/deep"): default panic
	os.mkdir_p("${base}/root/b"): default panic
	write_file("${base}/root/top.txt", "t"): default panic
	write_file("${base}/root/a/one.txt", "1"): default panic
	write_file("${base}/root/a/deep/two.txt", "2"): default panic
	// A loop back to the root and a link to the parent of the walk.
	symlink("${base}/root", "${base}/root/a/loop"): default panic
	symlink(base, "${base}/root/b/up"): default panic

	let all = walk_dir("${base}/root"): default panic
	let got: [string] = []
	for(e in all): got.push("${e.depth}:${e.path}:${e.kind}")
	let want = [
		"1:a:FileKind.dir",
		"2:a/deep:FileKind.dir",
		"3:a/deep/two.txt:FileKind.file",
		"2:a/loop:FileKind.symlink",
		"2:a/one.txt:FileKind.file",
		"1:b:FileKind.dir",
		"2:b/up:FileKind.symlink",
		"1:top.txt:FileKind.file",
	]
	assert(got.len() == want.len(), "walk_dir lists every entry once: ${got.len()}")
	for(i in 0..want.len()): assert(got[i] == want[i], "walk_dir entry $i: ${got[i]} != ${want[i]}")

	let with_slash = walk_dir("${base}/root/a/"): default panic
	assert(with_slash.len() == 4 and with_slash[0].path == "deep", "a trailing / on the root is fine")

	let got_missing = false
	walk_dir("${base}/missing"):
		when not_found(_): got_missing = true
		default: {}
	assert(got_missing, "walk_dir on a missing root is not_found")
	let got_not_dir = false
	walk_dir("${base}/root/top.txt"):
		when err(e): got_not_dir = e.has_code("ENOTDIR")
		default: {}
	assert(got_not_dir, "walk_dir on a file fails with ENOTDIR")

	let _ = os.remove_all(base)
}

@test("fs File is an io Reader, Writer, Seeker, and Closer")
bind test_fs_file_io_interfaces = fn(): {
	let base = _test_tmp_path("io_ifaces")
	let _ = os.remove_all(base)
	os.mkdir_p(base): default panic
	let text = ""
	for(i in 0..50000): text.push_byte(u8(65 + i % 26))
	write_file("$base/src.txt", text): default panic

	let src = File.open_read("$base/src.txt"): default panic
	let dst = File.open_write("$base/dst.txt"): default panic
	assert((io.copy(&src, &dst) ?? -1) == 50000)
	assert(not dst.close().is_err())
	assert((read_file("$base/dst.txt") ?? "") == text)

	assert((src.seek(10, io.SEEK_START) ?? -1) == 10)
	let buf: [u8] = []
	assert((src.read(&buf, 3) ?? -1) == 3)
	assert(buf[0] == u8(75) and buf[2] == u8(77))
	assert((src.read(&buf, 0) ?? -1) == 0 and buf.len() == 3)
	let rest = io.read_all(&src) ?? []
	assert(rest.len() == 50000 - 13)
	assert((src.read(&buf, 10) ?? -1) == 0)
	assert(not src.close().is_err())
	assert(src.read(&buf, 10).is_err())

	let out = File.open_write("$base/out.txt"): default panic
	let payload: [u8] = [u8(104), u8(105)]
	assert(not io.write_all(&out, payload).is_err())
	assert(not out.close().is_err())
	assert((read_file("$base/out.txt") ?? "") == "hi")
	os.remove_all(base): default panic
}

@test("fs create_temp_file creates unique owner-only files that callers remove")
bind test_fs_create_temp_file = fn(): {
	let base = _test_tmp_path("tempfile")
	let _ = os.remove_all(base)
	os.mkdir_p(base): default panic

	let a = create_temp_file(base, "unit-"): default panic
	let b = create_temp_file("${base}/", "unit-"): default panic
	assert(a.path != b.path, "two temp files get different names")
	assert(a.path.starts_with("${base}/unit-") and b.path.starts_with("${base}/unit-"), "name is dir/prefix...")
	assert(a.path.len() > "${base}/unit-".len(), "random characters follow the prefix")
	assert(is_file(a.path) and is_file(b.path), "both files exist")
	assert((_stat_path(a.path, true).mode & 511) == 384, "temp file mode is 0600")

	a.file.write_string("scratch"): default panic
	a.file.seek(0, SEEK_SET): default panic
	let back = a.file.read_to_string(): default panic
	assert(back == "scratch", "temp file is open for reading and writing")
	a.file.close(): default panic
	let on_disk = read_file(a.path): default panic
	assert(on_disk == "scratch", "written content is on disk")

	let listed = read_dir(base): default panic
	assert(listed.len() == 2, "exactly the two temp files exist")
	remove_file(a.path): default panic
	remove_file(b.path): default panic
	assert(not exists(a.path) and not exists(b.path), "callers remove temp files")
	let after = read_dir(base): default panic
	assert(after.len() == 0, "nothing is left behind")

	let in_tmp = create_temp_file("", "lowlight-unit-"): default panic
	assert(in_tmp.path.starts_with(os.temp_dir()), "empty dir means the system temp directory")
	remove_file(in_tmp.path): default panic

	let got_missing = false
	create_temp_file("${base}/missing", "x"):
		when not_found(_): got_missing = true
		default: {}
	assert(got_missing, "a missing directory is not_found")
	let got_bad = false
	create_temp_file(base, "a/b"):
		when err(e): got_bad = e.has_code("EINVAL")
		default: {}
	assert(got_bad, "a prefix with / is rejected")

	let _ = os.remove_all(base)
}

// Path names that are hostile to path handling: NUL bytes, invalid UTF-8, trailing slashes,
// dot segments, and names longer than NAME_MAX.
@test_only
bind _hostile_names = fn() [string]: {
	let out: [string] = [
		"",
		".",
		"..",
		"/",
		"//",
		"a/",
		"a//b",
		"./a",
		"a/..",
		" ",
		"-rf",
		"~",
		"*",
		"\n",
		"é",
		"😀",
	]
	for(bytes in [[0], [97, 0, 98], [255], [128], [192, 128], [237, 160, 128], [97, 255, 47, 98]]): {
		let s = ""
		for(b in bytes): s.push_byte(u8(b))
		out.push(own s)
	}
	let long = ""
	for(_ in 0..300): long.push("x")
	out.push(long.copy())
	let deep = ""
	for(_ in 0..600): deep.push("d/")
	out.push(own deep)
	out
}

@test("fs functions return errors, never panic, on hostile paths")
bind test_fs_hostile_paths_never_panic = fn(): {
	let base = _test_tmp_path("fs_hostile")
	let _ = os.remove_all(base)
	os.mkdir_p(base): default panic
	write_file("$base/real.txt", "data"): default panic

	for(name in _hostile_names()): {
		let p = if(name.contains_byte(u8(0)) or name.is_empty()): name.copy() else: "$base/$name"

		// Read-only calls may also see the bare name (".", "/", ...).
		for(q in [p.copy(), name.copy()]): {
			let _ = exists(q) or is_dir(q) or is_file(q) or is_symlink(q)
			let _ = file_size(q)
			let _ = modified_time_ms(q)
			let _ = read_link(q)
			let _ = read_file(q)
			let _ = read_bytes(q)
			let _ = File.open_read(q)
			if(not (q == "/" or q == "//" or q == ".." or q == "~")): {
				let _ = read_dir(q)
			}
		}

		// Writes and removals only ever touch `base`, or names rejected before any syscall.
		let _ = write_file(p, "x")
		let _ = append_file(p, "y")
		let _ = write_bytes(p, [u8(1)])
		let _ = copy_file("$base/real.txt", p)
		let _ = copy_file(p, "$base/copy.txt")
		let _ = rename_file(p, "$base/renamed")
		let _ = rename_file("$base/renamed", p)
		let _ = symlink("$base/real.txt", p)
		let _ = symlink(p, "$base/link")
		let _ = File.open(p, "wb")
		let _ = File.open("$base/real.txt", name.copy())
		// The prefix is hostile, the directory is not: `p` may be `base/..`, outside `base`.
		let _ = create_temp_file(base, name.copy())
		let _ = remove_file(p)
		let _ = remove_file("$base/link")
		if(name.contains_byte(u8(0))): {
			assert(write_file(p, "x").is_err() and not exists(p), "interior NUL is rejected")
			assert((read_file(p) ?? "unread") == "unread", "reading an interior-NUL path fails")
		}
	}
	let _ = walk_dir(base)
	assert((read_file("$base/real.txt") ?? "") == "data", "the real file was not clobbered")
	let big_ask = File.open_read("$base/real.txt"): default panic
	let got = big_ask.read_bytes(9223372036854775807) ?? []
	assert(got.len() == 4, "a huge read_bytes count is bounded, not an out-of-memory abort")
	big_ask.close(): default panic
	os.remove_all(base): default panic
}
