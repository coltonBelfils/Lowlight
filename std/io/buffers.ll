// In-memory streams and buffering wrappers for std/io.
//
// - [`StringReader`] reads a string as a [`Reader`] and [`Seeker`].
// - [`BytesBuffer`] is a growable byte array with one position, like a file held in memory: it is
//   a [`Reader`], [`Writer`], and [`Seeker`].
// - [`BufReader`] and [`BufWriter`] put a buffer in front of another stream, so many small reads
//   or writes become a few large ones. [`LineReader`] reads a stream one line at a time.

// The default buffer size of [`BufReader`] and [`BufWriter`] (8 KiB).
const DEFAULT_BUF_SIZE = 8192

// Resolves a [`Seeker.seek`] request against a stream of `len` bytes at position `pos`.
bind _seek_target = fn(pos: int, len: int, offset: int, whence: i32) Result[int]: {
	let base = if(whence == SEEK_START): 0
	else if(whence == SEEK_CURRENT): pos
	else if(whence == SEEK_END): len
	else: func <- err(Error.new("invalid seek whence ${int(whence)}"))
	let target = base + offset
	if(target < 0): func <- err(Error.new("seek to negative position $target"))
	value(target)
}

// -----------------------------------------------------------------------------
// StringReader
// -----------------------------------------------------------------------------

// A [`Reader`] and [`Seeker`] over the bytes of a string.
//
// ```lowlight
// let r = io.StringReader.new("hello")
// let all = io.read_all(&r) ?? []
// ```
define StringReader struct [
	_data: string,
	_pos: int = 0,
]

// Returns a reader positioned at the start of `s`.
const StringReader.new = fn(s: string) StringReader: StringReader[_data: s.copy()]

// The number of bytes not yet read.
const StringReader.remaining = fn(self) int:
	if(self._pos >= self._data.len()): 0 else: self._data.len() - self._pos

// The length of the whole string in bytes.
const StringReader.len = fn(self) int: self._data.len()

// Reads up to `max` bytes from the current position into `buf` (satisfies [`Reader`]).
bind StringReader.read = fn(&self, buf: &[u8], max: int) Result[int]: {
	let n = self.remaining()
	if(n > max): n = max
	if(n <= 0): func <- value(0)
	for(i in 0..n): buf.push(self._data.byte_at(self._pos + i))
	self._pos += n
	value(n)
}

// Moves the read position (satisfies [`Seeker`]). Seeking past the end is allowed; reads there
// return `0`.
//
// # Errors
// Fails for an unknown `whence` or a negative target position.
bind StringReader.seek = fn(&self, offset: int, whence: i32) Result[int]: {
	let target = _seek_target(self._pos, self._data.len(), offset, whence):
		default err(own e): func <- err(e)
	self._pos = target
	value(target)
}

// -----------------------------------------------------------------------------
// BytesBuffer
// -----------------------------------------------------------------------------

// A growable in-memory byte stream with a single position, like a file: reads and writes both
// start at the position and advance it. Writing past the end grows the buffer (filling any gap
// with zero bytes); writing inside it overwrites. Satisfies [`Reader`], [`Writer`], and
// [`Seeker`].
//
// ```lowlight
// let b = io.BytesBuffer.new()
// io.write_all(&b, "hello".bytes()): default panic
// b.seek(0, io.SEEK_START): default panic
// assert(b.to_string() == "hello")
// ```
define BytesBuffer struct [
	_data: [u8],
	_pos: int = 0,
]

// Returns an empty buffer.
const BytesBuffer.new = fn() BytesBuffer: BytesBuffer[_data: []]

// Returns a buffer holding `data`, positioned at the start.
const BytesBuffer.from_bytes = fn(data: own [u8]) BytesBuffer: BytesBuffer[_data: own data]

// Returns a buffer holding the bytes of `s`, positioned at the start.
const BytesBuffer.from_string = fn(s: string) BytesBuffer: {
	let data: [u8] = []
	for(b in s.bytes()): data.push(b)
	BytesBuffer[_data: own data]
}

// The number of bytes in the buffer.
const BytesBuffer.len = fn(self) int: self._data.len()

// The current position.
const BytesBuffer.position = fn(self) int: self._pos

// A copy of every byte in the buffer, regardless of the position.
const BytesBuffer.bytes = fn(self) [u8]: self._data.copy()

// Every byte in the buffer as a string, regardless of the position.
const BytesBuffer.to_string = fn(self) string: {
	let out = ""
	for(b in self._data): out.push_byte(b)
	out
}

// Removes every byte and moves the position to `0`.
bind BytesBuffer.clear = fn(&self): {
	self._data.clear()
	self._pos = 0
}

// Reads up to `max` bytes from the position into `buf` (satisfies [`Reader`]).
bind BytesBuffer.read = fn(&self, buf: &[u8], max: int) Result[int]: {
	let n = self._data.len() - self._pos
	if(n > max): n = max
	if(n <= 0): func <- value(0)
	for(i in 0..n): buf.push(self._data[self._pos + i])
	self._pos += n
	value(n)
}

// Writes all of `data` at the position, overwriting and then growing the buffer, and returns
// `data.len()` (satisfies [`Writer`]).
bind BytesBuffer.write = fn(&self, data: [u8]) Result[int]: {
	for(self._data.len() < self._pos): self._data.push(u8(0))
	for(b in data): {
		if(self._pos < self._data.len()): self._data[self._pos] = b else: self._data.push(b)
		self._pos += 1
	}
	value(data.len())
}

// Writes the bytes of `s` like [`BytesBuffer.write`].
bind BytesBuffer.write_string = fn(&self, s: string) Result[int]: {
	let data: [u8] = []
	for(b in s.bytes()): data.push(b)
	self.write(data)
}

// Moves the position (satisfies [`Seeker`]). Seeking past the end is allowed; a later write
// fills the gap with zero bytes.
//
// # Errors
// Fails for an unknown `whence` or a negative target position.
bind BytesBuffer.seek = fn(&self, offset: int, whence: i32) Result[int]: {
	let target = _seek_target(self._pos, self._data.len(), offset, whence):
		default err(own e): func <- err(e)
	self._pos = target
	value(target)
}

// -----------------------------------------------------------------------------
// BufReader
// -----------------------------------------------------------------------------

// A [`Reader`] that reads from `R` in large chunks and serves small reads from its buffer.
// Reads of at least the buffer size skip the buffer when it is empty.
define BufReader[R: Reader] struct [
	_inner: R,
	_buf: [u8],
	_pos: int = 0,
	_cap: int = 8192, // DEFAULT_BUF_SIZE; a named const here hits LOW-361
	_eof: bool = false,
]

// Wraps `inner` with a [`DEFAULT_BUF_SIZE`] buffer.
const BufReader[R].new = fn(inner: own R) BufReader[R]: BufReader[R][_inner: own inner, _buf: []]

// Wraps `inner` with a buffer of `cap` bytes (at least 1).
const BufReader[R].with_capacity = fn(inner: own R, cap: int) BufReader[R]:
	BufReader[R][_inner: own inner, _buf: [], _cap: if(cap < 1): 1 else: cap]

// The number of buffered bytes not yet returned.
const BufReader[R].buffered = fn(self) int: self._buf.len() - self._pos

// Refills an empty buffer from the inner reader; returns how many bytes it now holds.
bind BufReader[R]._fill = fn(&self) Result[int]: {
	if(self._pos < self._buf.len()): func <- value(self._buf.len() - self._pos)
	self._pos = 0
	if(self._eof): {
		self._buf.clear()
		func <- value(0)
	}
	let chunk: [u8] = []
	let n = self._inner.read(&chunk, self._cap):
		default err(own e): {
			self._buf.clear()
			func <- err(e)
		}
	self._buf = own chunk
	if(n == 0): self._eof = true
	value(n)
}

// Reads up to `max` bytes into `buf` (satisfies [`Reader`]). Returns fewer than `max` when only
// buffered bytes are available, and `0` once the inner reader is exhausted.
//
// # Errors
// Fails with the inner reader's error.
bind BufReader[R].read = fn(&self, buf: &[u8], max: int) Result[int]: {
	if(max <= 0): func <- value(0)
	if(self._pos >= self._buf.len() and max >= self._cap and not self._eof): {
		let n = self._inner.read(&buf, max):
			default err(own e): func <- err(e)
		if(n == 0): self._eof = true
		func <- value(n)
	}
	let avail = self._fill():
		default err(own e): func <- err(e)
	let n = if(avail < max): avail else: max
	for(i in 0..n): buf.push(self._buf[self._pos + i])
	self._pos += n
	value(n)
}

// Reads up to and including the next `\n`, appending the bytes to `line`, and returns how many
// were appended. Returns `0` at the end of the input; a last line without `\n` is returned as is.
//
// # Errors
// Fails with the inner reader's error; bytes appended before it stay in `line`.
bind BufReader[R].read_until_newline = fn(&self, line: &[u8]) Result[int]: {
	let total = 0
	for(true): {
		let avail = self._fill():
			default err(own e): func <- err(e)
		if(avail == 0): func <- value(total)
		for(self._pos < self._buf.len()): {
			let b = self._buf[self._pos]
			line.push(b)
			self._pos += 1
			total += 1
			if(b == u8(10)): func <- value(total)
		}
	}
	value(total)
}

// -----------------------------------------------------------------------------
// LineReader
// -----------------------------------------------------------------------------

// Reads a stream one line at a time. A line ends at `\n`; the `\n` and a `\r` before it are not
// part of the returned line. A final line without `\n` is still returned.
//
// ```lowlight
// let lines = io.LineReader[io.StringReader].new(io.StringReader.new("a\nb\r\nc"))
// let line = ""
// for(lines.read_line(&line) ?? false): println(line)
// ```
define LineReader[R: Reader] struct [
	_reader: BufReader[R]
]

// Wraps `inner` in a [`BufReader`] and reads it line by line.
const LineReader[R].new = fn(inner: own R) LineReader[R]:
	LineReader[R][_reader: BufReader[R].new(own inner)]

// Replaces `line` with the next line and returns `true`, or returns `false` (leaving `line`
// empty) at the end of the input.
//
// # Errors
// Fails with the inner reader's error; `line` is left empty.
bind LineReader[R].read_line = fn(&self, line: &string) Result[bool]: {
	line.clear()
	let raw: [u8] = []
	let n = self._reader.read_until_newline(&raw):
		default err(own e): func <- err(e)
	if(n == 0): func <- value(false)
	let end = raw.len()
	if(end > 0 and raw[end - 1] == u8(10)): end -= 1
	if(end > 0 and raw[end - 1] == u8(13)): end -= 1
	for(i in 0..end): line.push_byte(raw[i])
	value(true)
}

// -----------------------------------------------------------------------------
// BufWriter
// -----------------------------------------------------------------------------

// A [`Writer`] that collects small writes and passes them to `W` in large chunks. Writes of at
// least the buffer size go straight through once the buffer is flushed.
//
// Call [`BufWriter.flush`] to send buffered bytes and see errors. Dropping a `BufWriter` flushes
// too, but ignores any error, so flush explicitly when the outcome matters.
define BufWriter[W: Writer] struct [
	_inner: W,
	_buf: [u8],
	_cap: int = 8192, // DEFAULT_BUF_SIZE; a named const here hits LOW-361
]

// Wraps `inner` with a [`DEFAULT_BUF_SIZE`] buffer.
const BufWriter[W].new = fn(inner: own W) BufWriter[W]: BufWriter[W][_inner: own inner, _buf: []]

// Wraps `inner` with a buffer of `cap` bytes (at least 1).
const BufWriter[W].with_capacity = fn(inner: own W, cap: int) BufWriter[W]:
	BufWriter[W][_inner: own inner, _buf: [], _cap: if(cap < 1): 1 else: cap]

// The number of bytes waiting to be written.
const BufWriter[W].buffered = fn(self) int: self._buf.len()

// Sends every buffered byte to the inner writer.
//
// # Errors
// Fails with the inner writer's error, or a short-write error if it stops accepting bytes. The
// bytes it did not accept stay buffered.
bind BufWriter[W].flush = fn(&self) Status: {
	if(self._buf.len() == 0): func <- value
	let pending: [u8] = self._buf.copy()
	let off = 0
	while(off < pending.len()): {
		let n = self._inner.write(pending[off..pending.len()]):
			default err(own e): {
				self._drop_front(off)
				func <- err(e)
			}
		if(n <= 0): {
			self._drop_front(off)
			func <- err(Error.new("short write: flushed $off of ${pending.len()} buffered bytes"))
		}
		off += n
	}
	self._buf.clear()
	value
}

// Removes the first `k` buffered bytes, keeping the rest in order.
bind BufWriter[W]._drop_front = fn(&self, k: int): {
	if(k <= 0): func <-
	let rest: [u8] = []
	for(i in k..self._buf.len()): rest.push(self._buf[i])
	self._buf = own rest
}

// Buffers `data`, flushing first when it does not fit, and returns `data.len()` (satisfies
// [`Writer`]). Data at least as large as the buffer is written straight through.
//
// # Errors
// Fails with the inner writer's error from a flush or a direct write.
bind BufWriter[W].write = fn(&self, data: [u8]) Result[int]: {
	if(self._buf.len() + data.len() > self._cap):
		self.flush():
			default err(own e): func <- err(e)
	if(data.len() >= self._cap): {
		write_all(&self._inner, data):
			default err(own e): func <- err(e)
		func <- value(data.len())
	}
	for(b in data): self._buf.push(b)
	value(data.len())
}

// Flushes buffered bytes when the writer goes out of scope, ignoring errors.
bind BufWriter[W].drop = fn(&self): {
	let _ = self.flush()
}

// -----------------------------------------------------------------------------
// Tests
// -----------------------------------------------------------------------------

@test("io StringReader reads and seeks")
bind test_io_string_reader = fn(): {
	let r = StringReader.new("hello, world")
	let buf: [u8] = []
	assert((r.read(&buf, 5) ?? -1) == 5 and _str(buf) == "hello", "first read")
	assert(r.remaining() == 7, "remaining")
	assert((r.seek(-5, SEEK_END) ?? -1) == 7, "seek from end")
	assert(_str(read_all(&r) ?? []) == "world", "read rest")
	assert((r.read(&buf, 10) ?? -1) == 0, "exhausted")
	assert(
		(r.seek(2, SEEK_START) ?? -1) == 2 and (r.seek(3, SEEK_CURRENT) ?? -1) == 5,
		"relative seek",
	)
	assert(r.seek(-1, SEEK_START).is_err() and r.seek(0, i32(9)).is_err(), "bad seeks fail")
	assert((r.seek(100, SEEK_START) ?? -1) == 100 and (r.read(&buf, 4) ?? -1) == 0, "past the end")
	let empty = StringReader.new("")
	assert((read_all(&empty) ?? [u8(1)]).len() == 0, "empty string")
}

@test("io BytesBuffer reads, writes, overwrites, and seeks like a file")
bind test_io_bytes_buffer = fn(): {
	let b = BytesBuffer.new()
	assert(not write_all(&b, _bytes("hello world")).is_err(), "write")
	assert(b.len() == 11 and b.position() == 11, "position after write")
	assert((b.seek(0, SEEK_START) ?? -1) == 0, "rewind")
	let buf: [u8] = []
	assert((b.read(&buf, 5) ?? -1) == 5 and _str(buf) == "hello", "read back")
	assert(
		(b.write_string("_") ?? -1) == 1 and b.to_string() == "hello_world",
		"overwrite in place",
	)
	assert((b.seek(2, SEEK_END) ?? -1) == 13, "seek past end")
	assert((b.write_string("!") ?? -1) == 1, "write after gap")
	assert(
		b.len() == 14 and b.bytes()[11] == u8(0) and b.bytes()[13] == u8(33),
		"gap filled with zeros",
	)
	b.clear()
	assert(b.len() == 0 and b.position() == 0, "clear")

	let src = BytesBuffer.from_string("copy me")
	let dst = BytesBuffer.new()
	assert(
		(copy(&src, &dst) ?? -1) == 7 and dst.to_string() == "copy me",
		"io.copy between buffers",
	)
	let fb = BytesBuffer.from_bytes(_bytes("xy"))
	assert(_str(read_all(&fb) ?? []) == "xy", "from_bytes")
}

@test("io BufReader serves small reads from large inner reads, through EOF and errors")
bind test_io_buf_reader = fn(): {
	let text = _long_text(1000)
	let r = BufReader[_TestReader].with_capacity(
		_TestReader[data: _bytes(text), pos: 0, step: 300],
		64,
	)
	let got: [u8] = []
	for(true): {
		let n = r.read(&got, 7) ?? -1
		assert(n >= 0 and n <= 7, "read size bounded by max")
		if(n == 0): for <-
	}
	assert(_str(got) == text, "every byte arrives in order")
	assert((r.read(&got, 7) ?? -1) == 0, "stays at EOF")

	let big = BufReader[_TestReader].with_capacity(
		_TestReader[data: _bytes(text), pos: 0, step: 1000],
		16,
	)
	let direct: [u8] = []
	assert(
		(big.read(&direct, 500) ?? -1) == 500 and big.buffered() == 0,
		"large reads bypass the buffer",
	)

	let partial = BufReader[_TestReader].with_capacity(
		_TestReader[data: _bytes("abcdef"), pos: 0, step: 4],
		16,
	)
	let p: [u8] = []
	assert((partial.read(&p, 10) ?? -1) == 4, "a short inner read is returned as is")

	let broken = BufReader[_TestReader].new(_TestReader[
		data: _bytes("abcdef"),
		pos: 0,
		step: 2,
		fail_at: 2,
	])
	let b: [u8] = []
	assert((broken.read(&b, 2) ?? -1) == 2 and broken.read(&b, 2).is_err(), "inner errors surface")
}

// The next line from `lr`, `eof` at the end, or `"<error>"` if reading fails.
@test_only
bind _next_line_or[R: Reader] = fn(lr: &LineReader[R], eof: string) string: {
	let line = ""
	let more = lr.read_line(&line):
		default err(_): func <- "<error>"
	if(more): line else: eof.copy()
}

@test("io LineReader splits on LF and CRLF and returns a final unterminated line")
bind test_io_line_reader = fn(): {
	let lines = LineReader[StringReader].new(StringReader.new("one\ntwo\r\n\nthree"))
	let seen: [string] = []
	for(true): {
		let l = _next_line_or(&lines, "<eof>")
		if(l == "<eof>"): for <-
		seen.push(own l)
	}
	assert(
		seen.len() == 4 and seen[0] == "one" and seen[1] == "two" and seen[2] == "" and seen[3] == "three",
		"lines",
	)
	assert(_next_line_or(&lines, "<eof>") == "<eof>", "none after the end")

	let long = _long_text(20000)
	let lr = LineReader[_TestReader].new(_TestReader[
		data: _bytes(long + "\nend\n"),
		pos: 0,
		step: 333,
	])
	assert(_next_line_or(&lr, "<eof>") == long, "a line longer than the buffer")
	assert(_next_line_or(&lr, "<eof>") == "end", "last line")
	assert(_next_line_or(&lr, "<eof>") == "<eof>", "trailing newline adds no empty line")
	let empty = LineReader[StringReader].new(StringReader.new(""))
	assert(_next_line_or(&empty, "<eof>") == "<eof>", "empty input has no lines")
	let broken = LineReader[_TestReader].new(_TestReader[
		data: _bytes("ab"),
		pos: 0,
		step: 1,
		fail_at: 0,
	])
	assert(_next_line_or(&broken, "<eof>") == "<error>", "reader errors surface")
}

// A writer that counts the bytes it receives into memory the test owns, so the count survives
// the writer being dropped.
define _CountingSink struct [
	count: ptr[int]
]

bind _CountingSink.write = fn(&self, data: [u8]) Result[int]: {
	unsafe ptr_write(self.count, ptr_read(self.count) + data.len())
	value(data.len())
}

@test_only
bind _write_then_drop = fn(count: ptr[int]): {
	let w = BufWriter[_CountingSink].new(_CountingSink[count: count])
	let _ = w.write(_bytes("dropped"))
	assert(unsafe ptr_read(count) == 0, "still buffered before drop")
}

@test("io BufWriter batches writes, flushes on demand and on drop, and reports errors")
bind test_io_buf_writer = fn(): {
	let w = BufWriter[BytesBuffer].with_capacity(BytesBuffer.new(), 8)
	assert((w.write(_bytes("abc")) ?? -1) == 3 and w.buffered() == 3, "small writes are buffered")
	assert(w._inner.len() == 0, "nothing reaches the inner writer yet")
	assert(
		(w.write(_bytes("defgh")) ?? -1) == 5 and w._inner.len() == 0,
		"exactly full stays buffered",
	)
	assert(
		(w.write(_bytes("i")) ?? -1) == 1 and w._inner.to_string() == "abcdefgh",
		"overflow flushes first",
	)
	assert(
		not w.flush().is_err() and w._inner.to_string() == "abcdefghi" and w.buffered() == 0,
		"flush",
	)
	assert(
		(w.write(_bytes(_long_text(20))) ?? -1) == 20 and w.buffered() == 0,
		"large writes go straight through",
	)

	let count = unsafe alloc_raw[int](1)
	unsafe ptr_write(count, 0)
	_write_then_drop(count)
	assert(unsafe ptr_read(count) == 7, "drop flushes")
	unsafe free_raw(count)

	let slow = BufWriter[_TestWriter].with_capacity(_TestWriter[got: [], step: 3, cap: 2], 8)
	assert((slow.write(_bytes("abcd")) ?? -1) == 4 and slow.buffered() == 4, "buffered")
	assert(slow.flush().is_err(), "a writer that stops accepting bytes fails flush")
	assert(_str(slow._inner.got) == "ab" and slow.buffered() == 2, "unaccepted bytes stay buffered")
	let broken = BufWriter[_TestWriter].with_capacity(
		_TestWriter[got: [], step: 3, broken: true],
		4,
	)
	let _ = broken.write(_bytes("ab"))
	assert(
		broken.flush().is_err() and broken.buffered() == 2,
		"unflushed bytes stay buffered after an error",
	)
}
