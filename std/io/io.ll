// std/io — The byte stream interfaces [`Reader`], [`Writer`], [`Seeker`], and [`Closer`], and the
// helpers that work on any of them: [`read_all`], [`write_all`], and [`copy`].
//
// Write a function against these interfaces, as a generic bound, and it works with every stream
// that has the methods: [`fs.File`], sockets, in-memory buffers, and your own types. Interfaces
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
			default err(own e): func <- err(e)
		if(n == 0): for <-
	}
	value(own out)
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
			default err(own e): func <- err(e)
		if(n <= 0): func <- err(Error.new("short write: wrote $off of ${data.len()} bytes"))
		off += n
	}
	value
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
			default err(own e): func <- err(e.wrap("copy failed reading after $total bytes"))
		if(n == 0): for <-
		write_all(&dst, buf):
			default err(own e): func <- err(e.wrap("copy failed writing after $total bytes"))
		total += n
	}
	value(total)
}

// -----------------------------------------------------------------------------
// Tests
// -----------------------------------------------------------------------------

// A reader over fixed bytes that hands out at most `step` bytes per call. Not `@test_only`:
// generic helpers instantiated with a test-only type can't call its methods yet.
define _TestReader struct [
	data: [u8],
	pos: int,
	step: int,
	fail_at: int = -1,
]

bind _TestReader.read = fn(&self, buf: &[u8], max: int) Result[int]: {
	if(self.fail_at >= 0 and self.pos >= self.fail_at): func <- err(Error.new("reader broke"))
	let n = self.data.len() - self.pos
	if(n > max): n = max
	if(n > self.step): n = self.step
	for(i in 0..n): buf.push(self.data[self.pos + i])
	self.pos += n
	value(n)
}

// A writer that accepts at most `step` bytes per call, and none once `cap` is reached.
define _TestWriter struct [
	got: [u8],
	step: int,
	cap: int = -1,
	broken: bool = false,
]

bind _TestWriter.write = fn(&self, data: [u8]) Result[int]: {
	if(self.broken): func <- err(Error.new("writer broke"))
	let n = if(data.len() > self.step): self.step else: data.len()
	if(self.cap >= 0 and self.got.len() + n > self.cap): n = self.cap - self.got.len()
	for(i in 0..n): self.got.push(data[i])
	value(n)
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
