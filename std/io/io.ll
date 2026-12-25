// std/io — The byte stream interfaces [`Reader`], [`Writer`], [`Seeker`], and [`Closer`], and the
// helpers that work on any of them: [`read_all`], [`write_all`], and [`copy`]. [`stdin`],
// [`stdout`], and [`stderr`] return handles to the process's standard streams.
//
// Write a function against these interfaces, as a generic bound, and it works with every stream
// that has the methods: `fs.File`, sockets, in-memory buffers, and your own types. Interfaces
// are structural: a type satisfies one by having its methods, with no declaration.
//
// ```lowlight
// import "std/fs"
// import "std/io"
//
// bind main = fn(): {
// 	let src = fs.File.open_read("in.txt"): default panic
// 	let dst = fs.File.open_write("out.txt"): default panic
// 	let n = io.copy(&src, &dst) ?? -1
// 	println("copied $n bytes")
// }
// ```

import "std/os"
import "std/raw"

// A source of bytes.
define Reader interface [
	// Reads at most `max` bytes, appending them to `buf`, and returns how many were read.
	// `0` means the input is exhausted (when `max` is positive). Fewer than `max` bytes is not an
	// error: a reader returns what it has available. Fails if the read fails.
	read: fn(&self, buf: &[u8], max: int) Result[int]
]

// A destination for bytes.
define Writer interface [
	// Writes bytes from `data` and returns how many were written. A writer may write fewer than
	// all of them; [`write_all`] calls it until everything is written. Fails if the write fails.
	write: fn(&self, data: [u8]) Result[int]
]

// A stream with a movable position.
define Seeker interface [
	// Moves the position to `offset` bytes from the start (`whence` [`SEEK_START`]), from the
	// current position ([`SEEK_CURRENT`]), or from the end ([`SEEK_END`]), and returns the new
	// position from the start. Fails if the stream can't seek there.
	seek: fn(&self, offset: int, whence: i32) Result[int]
]

// A stream that holds a resource until closed.
define Closer interface [
	// Releases the stream's resource. Fails if closing reports an error (for a file, a failed
	// final flush); the resource is released either way.
	close: fn(&self) Status
]

// [`Seeker.seek`] from the start of the stream (the same value as C's `SEEK_SET`).
const SEEK_START: i32 = 0

// [`Seeker.seek`] from the current position (C's `SEEK_CUR`).
const SEEK_CURRENT: i32 = 1

// [`Seeker.seek`] from the end of the stream (C's `SEEK_END`).
const SEEK_END: i32 = 2

// The chunk size [`read_all`] and [`copy`] read with (32 KiB).
const _CHUNK = 32768

// Reads from `r` until it is exhausted and returns everything it read.
//
// # Errors
// Fails with the reader's error if a read fails; the bytes read before it are discarded.
bind read_all[R: Reader] = fn(r: &R) Result[[u8]]: {
	let out: [u8] = []
	for(true): {
		let n = r.read(&out, _CHUNK):
			default err(own e): func <- !.err(e)
		if(n == 0): for <-
	}
	!.value(own out)
}

// Writes all of `data` to `w`, calling [`Writer.write`] until every byte is written.
//
// # Errors
// Fails with the writer's error if a write fails, or with a short-write error if the writer
// accepts no bytes.
bind write_all[W: Writer] = fn(w: &W, data: [u8]) Status: {
	let off = 0
	while(off < data.len()): {
		let n = w.write(data[off..data.len()]):
			default err(own e): func <- !.err(e)
		if(n <= 0): func <- !.err(Error.new("short write: wrote $off of ${data.len()} bytes"))
		off += n
	}
	!.value
}

// Copies everything `src` produces into `dst`, in 32 KiB chunks, and returns the number of
// bytes copied.
//
// # Errors
// Fails with the reader's or writer's error, wrapped to say which side failed and after how many
// bytes. Bytes copied before the failure stay written.
bind copy[R: Reader, W: Writer] = fn(src: &R, dst: &W) Result[int]: {
	let total = 0
	let buf: [u8] = []
	for(true): {
		buf.clear()
		let n = src.read(&buf, _CHUNK):
			default err(own e): func <- !.err(e.wrap("copy failed reading after $total bytes"))
		if(n == 0): for <-
		write_all(&dst, buf):
			default err(own e): func <- !.err(e.wrap("copy failed writing after $total bytes"))
		total += n
	}
	!.value(total)
}

// -----------------------------------------------------------------------------
// Standard streams
// -----------------------------------------------------------------------------

comptime if(comp.TARGET.os == comp.TargetOs.darwin or comp.TARGET.os == comp.TargetOs.linux): {
	extern read as _io_read: fn(fd: i32, buf: raw.Ptr[u8], count: int) int
	extern write as _io_write: fn(fd: i32, buf: raw.Ptr[u8], count: int) int
	extern fflush as _io_fflush: fn(fp: raw.Ptr[u8]) i32
}

// The process's standard input, an unbuffered [`Reader`] over file descriptor 0. Get one with
// [`stdin`].
define Stdin struct [
	_fd: i32 = 0
]

// The process's standard output, an unbuffered [`Writer`] over file descriptor 1. Get one with
// [`stdout`].
//
// Each write first flushes what `print` and `println` have buffered, so output from both stays in
// program order.
define Stdout struct [
	_fd: i32 = 1
]

// The process's standard error, an unbuffered [`Writer`] over file descriptor 2. Get one with
// [`stderr`].
//
// Each write first flushes what `eprint` and `eprintln` have buffered, so output from both stays
// in program order.
define Stderr struct [
	_fd: i32 = 2
]

// Returns a handle to the process's standard input. Bind it to a variable before reading: the
// [`Reader`] method takes `&self`.
//
// ```lowlight
// let input = io.stdin()
// let data = io.read_all(&input) ?? []
// ```
bind stdin = fn() Stdin: Stdin[]

// Returns a handle to the process's standard output.
//
// ```lowlight
// let out = io.stdout()
// io.write_all(&out, bytes): default panic
// ```
bind stdout = fn() Stdout: Stdout[]

// Returns a handle to the process's standard error.
bind stderr = fn() Stderr: Stderr[]

// The most bytes one `_fd_read` asks the OS for, whatever `max` the caller passes.
const _MAX_READ_CHUNK = 16777216

// Reads at most `max` bytes (and at most 16 MiB) from file descriptor `fd` into `buf`, retrying
// on `EINTR`.
bind _fd_read = fn(fd: i32, buf: &[u8], max: int, what: string) Result[int]: {
	if(max <= 0): func <- !.value(0)
	let want = if(max > _MAX_READ_CHUNK): _MAX_READ_CHUNK else: max
	if(buf.len > 9223372036854775807 - want): func <- !.err(Error.new("failed to read $what: buffer is too large"))
	comptime if(comp.TARGET.os == comp.TargetOs.darwin or comp.TARGET.os == comp.TargetOs.linux):
		unsafe {
			buf.reserve(buf.len + want)
			for(true): {
				let n = _io_read(fd, buf.data.add(buf.len), want)
				if(n < 0): {
					let e = os.last_errno()
					if(e == 4): next <-
					func <- !.err(os.error_from_errno(e, "failed to read $what"))
				}
				buf.len += n
				func <- !.value(n)
			}
			!.value(0)
		}
	else: {
		let _ = fd
		!.err(Error.new("reading $what is unsupported on this target"))
	}
}

// Flushes C stdio's buffers, then writes all `count` bytes at `data` to `fd`, retrying on `EINTR`
// and short writes.
bind _fd_write = fn(fd: i32, data: raw.Ptr[u8], count: int, what: string) Result[int]: {
	comptime if(comp.TARGET.os == comp.TargetOs.darwin or comp.TARGET.os == comp.TargetOs.linux): {
		unsafe {
			// fflush(NULL) flushes every output stream, so earlier print/println output comes first.
			let _ = _io_fflush(raw.null[u8]())
			let off = 0
			while(off < count): {
				let n = _io_write(fd, data.add(off), count - off)
				if(n < 0): {
					let e = os.last_errno()
					if(e == 4): next <-
					func <- !.err(os.error_from_errno(e, "failed to write $what after $off bytes"))
				}
				if(n == 0):
					func <- !.err(Error.new("short write to $what: wrote $off of $count bytes"))
				off += n
			}
			!.value(off)
		}
	} else: {
		let _ = fd
		let _ = data
		!.err(Error.new("writing $what is unsupported on this target"))
	}
}

// Flushes C stdio's output buffers (what `print` and friends have written).
bind _stdio_flush = fn(what: string) Status:
	comptime if(comp.TARGET.os == comp.TargetOs.darwin or comp.TARGET.os == comp.TargetOs.linux):
		if(unsafe _io_fflush(raw.null[u8]()) != i32(0)):
			!.err(os.error_from_errno(os.last_errno(), "failed to flush $what"))
		else: !.value
	else: !.value

// Reads at most `max` bytes of standard input, appending them to `buf`, and returns how many were
// read: `0` at end of input or when `max` isn't positive. On a terminal a read returns once a line
// is entered. The [`Reader`] method.
//
// # Errors
// Fails if the read fails, with the OS's description.
bind Stdin.read = fn(&self, buf: &[u8], max: int) Result[int]:
	_fd_read(self._fd, &buf, max, "standard input")

// Writes all of `data` to standard output and returns the byte count. The [`Writer`] method.
//
// # Errors
// Fails if the write fails (for example, a closed pipe), with the OS's description.
bind Stdout.write = fn(&self, data: [u8]) Result[int]: {
	if(data.len() == 0): func <- !.value(0)
	unsafe _fd_write(self._fd, data.data, data.len(), "standard output")
}

// Writes all of `s` to standard output and returns the byte count.
//
// # Errors
// Fails if the write fails, with the OS's description.
bind Stdout.write_string = fn(&self, s: string) Result[int]: {
	if(s.len() == 0): func <- !.value(0)
	unsafe _fd_write(self._fd, raw.c_str(s), s.len(), "standard output")
}

// Flushes output that `print` and `println` have buffered. Writes through this handle are not
// buffered, so they need no flush.
//
// # Errors
// Fails if the flush fails, with the OS's description.
bind Stdout.flush = fn(&self) Status: _stdio_flush("standard output")

// Writes all of `data` to standard error and returns the byte count. The [`Writer`] method.
//
// # Errors
// Fails if the write fails, with the OS's description.
bind Stderr.write = fn(&self, data: [u8]) Result[int]: {
	if(data.len() == 0): func <- !.value(0)
	unsafe _fd_write(self._fd, data.data, data.len(), "standard error")
}

// Writes all of `s` to standard error and returns the byte count.
//
// # Errors
// Fails if the write fails, with the OS's description.
bind Stderr.write_string = fn(&self, s: string) Result[int]: {
	if(s.len() == 0): func <- !.value(0)
	unsafe _fd_write(self._fd, raw.c_str(s), s.len(), "standard error")
}

// Flushes output that `eprint` and `eprintln` have buffered. Writes through this handle are not
// buffered, so they need no flush.
//
// # Errors
// Fails if the flush fails, with the OS's description.
bind Stderr.flush = fn(&self) Status: _stdio_flush("standard error")

// -----------------------------------------------------------------------------
// Tests
// -----------------------------------------------------------------------------

// A reader over fixed bytes that hands out at most `step` bytes per call.
@test_only
define _TestReader struct [
	data: [u8],
	pos: int,
	step: int,
	fail_at: int = -1,
]

@test_only
bind _TestReader.read = fn(&self, buf: &[u8], max: int) Result[int]: {
	if(self.fail_at >= 0 and self.pos >= self.fail_at): func <- !.err(Error.new("reader broke"))
	let n = self.data.len() - self.pos
	if(n > max): n = max
	if(n > self.step): n = self.step
	for(i in 0..n): buf.push(self.data[self.pos + i])
	self.pos += n
	!.value(n)
}

// A writer that accepts at most `step` bytes per call, and none once `cap` is reached.
@test_only
define _TestWriter struct [
	got: [u8],
	step: int,
	cap: int = -1,
	broken: bool = false,
]

@test_only
bind _TestWriter.write = fn(&self, data: [u8]) Result[int]: {
	if(self.broken): func <- !.err(Error.new("writer broke"))
	let n = if(data.len() > self.step): self.step else: data.len()
	if(self.cap >= 0 and self.got.len() + n > self.cap): n = self.cap - self.got.len()
	for(i in 0..n): self.got.push(data[i])
	!.value(n)
}

@test_only
bind _bytes = fn(s: string) [u8]: {
	let out: [u8] = []
	for(b in s.bytes()): out.push(b)
	out
}

@test_only
bind _str = fn(b: [u8]) string: {
	let out = ""
	for(x in b): out.push_byte(x)
	out
}

@test_only
bind _long_text = fn(n: int) string: {
	let out = ""
	for(i in 0..n): out.push_byte(u8(97 + i % 26))
	out
}

@test("io read_all drains a reader that returns short reads")
bind test_io_read_all = fn(): {
	let r = _TestReader[data: _bytes("hello, world"), pos: 0, step: 5]
	let got = read_all(&r) ?? _bytes("failed")
	assert(_str(got) == "hello, world")
	let empty = _TestReader[data: [], pos: 0, step: 5]
	assert((read_all(&empty) ?? _bytes("failed")).len() == 0)
	let big = _long_text(100000)
	let rb = _TestReader[data: _bytes(big), pos: 0, step: 1000000]
	assert(_str(read_all(&rb) ?? []) == big)
	let broken = _TestReader[data: _bytes("abcdef"), pos: 0, step: 2, fail_at: 4]
	assert(read_all(&broken).is_err())
}

@test("io write_all retries short writes and reports writers that stop accepting bytes")
bind test_io_write_all = fn(): {
	let w = _TestWriter[got: [], step: 3]
	assert(not write_all(&w, _bytes("abcdefgh")).is_err())
	assert(_str(w.got) == "abcdefgh")
	let nothing: [u8] = []
	assert(not write_all(&w, nothing).is_err())
	assert(w.got.len() == 8)
	let stuck = _TestWriter[got: [], step: 3, cap: 4]
	assert(write_all(&stuck, _bytes("abcdefgh")).is_err())
	assert(_str(stuck.got) == "abcd")
	let broken = _TestWriter[got: [], step: 3, broken: true]
	assert(write_all(&broken, _bytes("x")).is_err())
}

@test("io copy moves every byte from a reader to a writer and wraps failures")
bind test_io_copy = fn(): {
	let text = _long_text(70001)
	let r = _TestReader[data: _bytes(text), pos: 0, step: 40000]
	let w = _TestWriter[got: [], step: 7000]
	assert((copy(&r, &w) ?? -1) == 70001)
	assert(_str(w.got) == text)

	let empty = _TestReader[data: [], pos: 0, step: 4]
	let w2 = _TestWriter[got: [], step: 4]
	assert((copy(&empty, &w2) ?? -1) == 0)

	let bad_r = _TestReader[data: _bytes("abcdef"), pos: 0, step: 2, fail_at: 4]
	let w3 = _TestWriter[got: [], step: 10]
	match(copy(&bad_r, &w3)):
		when value(_): assert(false)
		default err(e): assert(e.message().contains("reading after 4 bytes"))
	assert(_str(w3.got) == "abcd")

	let r4 = _TestReader[data: _bytes("abcdef"), pos: 0, step: 10]
	let bad_w = _TestWriter[got: [], step: 10, broken: true]
	match(copy(&r4, &bad_w)):
		when value(_): assert(false)
		default err(e): assert(e.message().contains("writing after 0 bytes"))
}

@test_only
bind _read_through = fn(r: &Reader) int: {
	let buf: [u8] = []
	let n = r.read(&buf, 3) ?? -1
	if(n == buf.len()): n else: -2
}

@test("io interfaces work as runtime interface values")
bind test_io_dynamic_reader = fn(): {
	let tr = _TestReader[data: _bytes("abcdef"), pos: 0, step: 10]
	let r: Reader = own tr
	assert(_read_through(&r) == 3)
	assert(_read_through(&r) == 3)
	assert(_read_through(&r) == 0)
}

@test_only
extern pipe as _test_pipe: fn(fds: raw.Ptr[i32]) i32

@test_only
extern close as _test_close: fn(fd: i32) i32

@test("io Stdin.read with a huge max into a non-empty buffer stays in bounds")
bind test_io_read_huge_max = fn(): unsafe {
	let fds = raw.alloc[i32](2)
	assert(_test_pipe(fds) == i32(0), "pipe() succeeds")
	let out = Stdout[_fd: fds[1]]
	write_all(&out, _bytes(_long_text(5000))): default panic
	let _ = _test_close(fds[1])
	let input = Stdin[_fd: fds[0]]
	let buf: [u8] = [u8(33)]
	let n = input.read(&buf, 9223372036854775807): default panic
	assert(n == 5000, "read everything that was written")
	assert(buf.len() == 5001 and buf[0] == u8(33) and buf[1] == u8(97), "appended after the first byte")
	let _ = _test_close(fds[0])
	raw.free(fds)
}

@test("io stdin, stdout, and stderr handles read and write their descriptors")
bind test_io_std_handles = fn(): {
	assert(stdin()._fd == i32(0))
	assert(stdout()._fd == i32(1))
	assert(stderr()._fd == i32(2))
	let so = stdout()
	let se = stderr()
	assert(so.flush().is_ok())
	assert(se.flush().is_ok())
	assert((so.write([]) ?? -1) == 0)
	assert((se.write_string("") ?? -1) == 0)

	unsafe {
		let fds = raw.alloc[i32](2)
		assert(_test_pipe(fds) == i32(0), "pipe() succeeds")
		let out = Stdout[_fd: fds[1]]
		let errh = Stderr[_fd: fds[1]]
		assert((out.write(_bytes("hello, ")) ?? -1) == 7)
		assert((out.write_string("world") ?? -1) == 5)
		assert((errh.write_string("!") ?? -1) == 1)
		write_all(&out, _bytes(" bye")): default panic
		let _ = _test_close(fds[1])

		let input = Stdin[_fd: fds[0]]
		let small: [u8] = []
		assert((input.read(&small, 3) ?? -1) == 3)
		assert(_str(small) == "hel")
		assert((input.read(&small, 0) ?? -1) == 0)
		let rest = read_all(&input) ?? _bytes("failed")
		assert(_str(rest) == "lo, world! bye")
		assert((input.read(&small, 10) ?? -1) == 0)
		let _ = _test_close(fds[0])
		raw.free(fds)

		// The descriptors are closed now, so both directions fail with EBADF.
		match(input.read(&small, 4)):
			when value(_): assert(false)
			default err(e): assert(e.has_code("EBADF"))
		assert(out.write(_bytes("x")).is_err())
		assert(errh.write_string("x").is_err())
	}
}
