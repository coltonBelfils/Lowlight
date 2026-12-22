// std/net — UDP datagram sockets.
//
// [`UdpSocket`] sends and receives single datagrams over IPv4 or IPv6, either to any address
// (`send_to` / `recv_from`) or, after [`UdpSocket.connect`], to one fixed peer (`send` / `recv`).

import "std/os"

comptime if(comp.TARGET.os == comp.TargetOs.darwin): {
	extern sendto as _udp_c_sendto: fn(
		fd: i32,
		buf: ptr[u8],
		len: int,
		flags: i32,
		addr: ptr[u8],
		addrlen: u32,
	) int
	extern recvfrom as _udp_c_recvfrom: fn(
		fd: i32,
		buf: ptr[u8],
		len: int,
		flags: i32,
		addr: ptr[u8],
		addrlen: ptr[u32],
	) int
}

// The largest UDP payload (65,535 minus the 8-byte UDP header and 20-byte IPv4 header).
const MAX_DATAGRAM = 65507

// Address family of raw socket address `sa`: `2` for IPv4, the platform's `AF_INET6` for IPv6.
bind _sockaddr_family = fn(sa: ptr[u8]) int:
	unsafe {
		comptime if(comp.TARGET.os == comp.TargetOs.darwin): int(ptr_read(ptr_add(sa, 1)))
		else: int(ptr_read(ptr_cast[u16](sa)))
	}

// Resolves `host:port` for a datagram socket and copies the first address whose family is
// `family` (`0` accepts any) into a byte list holding the raw `sockaddr`. An empty host, `"*"`,
// or `"0.0.0.0"` with `passive` resolves to the IPv4 wildcard address; otherwise an empty host
// is rejected. Returns `none` (with the
// errno set to `EINVAL`) when nothing matches.
bind _udp_sockaddr = fn(host: string, port: int, family: int, passive: bool) ?[u8]: {
	let host_z = host._nul_terminated()
	if(host.contains_byte(u8(0)) or port < 0 or port > 65535 or (host.len() == 0 and not passive)): {
		os.set_last_errno(22)
		func <- none
	}
	comptime if(comp.TARGET.os == comp.TargetOs.linux or comp.TARGET.os == comp.TargetOs.darwin): {
		let use_any = passive and (host.len() == 0 or host == "0.0.0.0" or host == "*")
		let port_str = "$port"
		let hints = unsafe alloc_raw[u8](48)
		unsafe fill_bytes(hints, u8(0), 48)
		unsafe {
			ptr_write(ptr_cast[i32](hints), if(use_any): i32(1) else: i32(0))
			ptr_write(ptr_cast[i32](ptr_add(hints, 4)), if(use_any): i32(2) else: i32(family))
			ptr_write(ptr_cast[i32](ptr_add(hints, 8)), i32(2))
		}
		let res_slot = unsafe alloc_raw[ptr[u8]](1)
		unsafe ptr_write(res_slot, null_ptr[u8]())
		let node_ptr = if(use_any): unsafe null_ptr[u8]() else: unsafe host_z.c_str()
		let gai_rc = unsafe _net_getaddrinfo(node_ptr, port_str.c_str(), hints, res_slot)
		let res0 = unsafe ptr_read(res_slot)
		unsafe free_raw(res_slot)
		unsafe free_raw(hints)
		if(gai_rc != i32(0) or unsafe is_null(res0)): {
			if(unsafe not is_null(res0)): unsafe _net_freeaddrinfo(res0)
			os.set_last_errno(22)
			func <- none
		}
		let addr_off = comptime if(comp.TARGET.os == comp.TargetOs.darwin): 32 else: 24
		let out: [u8] = []
		let rp = res0
		unsafe {
			while(not is_null(rp) and out.len() == 0): {
				let alen = int(ptr_read(ptr_cast[u32](ptr_add(rp, 16))))
				let sa = ptr_read(ptr_cast[ptr[u8]](ptr_add(rp, addr_off)))
				if(not is_null(sa) and (family == 0 or _sockaddr_family(sa) == family)):
					for(k in 0..alen): out.push(ptr_read(ptr_add(sa, k)))
				rp = ptr_read(ptr_cast[ptr[u8]](ptr_add(rp, 40)))
			}
			_net_freeaddrinfo(res0)
		}
		if(out.len() == 0): {
			os.set_last_errno(22)
			func <- none
		}
		out
	} else: {
		let _ = family
		none
	}
}

// Opens a close-on-exec datagram socket of `family`, or returns `-1` with the errno set.
bind _udp_open = fn(family: int) int:
	comptime if(comp.TARGET.os == comp.TargetOs.linux): {
		let sys_sock = comptime if(comp.TARGET.arch == comp.TargetArch.arm64): 198
		else comptime if(comp.TARGET.arch == comp.TargetArch.amd64): 41
		else: comp.compile_error("std/net: unsupported Linux architecture for socket")
		_net_syscall_res(unsafe syscall(sys_sock, family, 2 | 524288, 0, 0, 0, 0))
	} else comptime if(comp.TARGET.os == comp.TargetOs.darwin): {
		let s = int(unsafe _net_socket(i32(family), i32(2), i32(0)))
		if(s >= 0): {
			let _ = unsafe _net_fcntl(i32(s), i32(2), i32(1))
		}
		s
	} else: {
		let _ = family
		-1
	}

// `bind(2)` (`connect == false`) or `connect(2)` of `fd` to raw socket address `sa`;
// `0` on success, `-1` with the errno set.
bind _udp_bind_or_connect = fn(fd: int, sa: [u8], connect: bool) int:
	comptime if(comp.TARGET.os == comp.TargetOs.linux): {
		let sys_bind = comptime if(comp.TARGET.arch == comp.TargetArch.arm64): 200
		else comptime if(comp.TARGET.arch == comp.TargetArch.amd64): 49
		else: comp.compile_error("std/net: unsupported Linux architecture for bind")
		let sys_connect = comptime if(comp.TARGET.arch == comp.TargetArch.arm64): 203
		else comptime if(comp.TARGET.arch == comp.TargetArch.amd64): 42
		else: comp.compile_error("std/net: unsupported Linux architecture for connect")
		let num = if(connect): sys_connect else: sys_bind
		_net_syscall_res(unsafe syscall(num, fd, int(ptr_addr(sa.data)), sa.len(), 0, 0, 0))
	} else comptime if(comp.TARGET.os == comp.TargetOs.darwin): {
		let rc = if(connect): unsafe _net_connect(i32(fd), sa.data, u32(sa.len()))
		else: unsafe _net_bind(i32(fd), sa.data, u32(sa.len()))
		int(rc)
	} else: {
		let _ = fd + sa.len()
		let _ = connect
		-1
	}

// `sendto(2)` of `len` bytes at `buf`; `sa` empty sends to the connected peer. Returns the
// bytes sent, or `-1` with the errno set.
bind _udp_sendto = fn(fd: int, buf: ptr[u8], len: int, sa: [u8]) int: {
	let sa_ptr = if(sa.len() == 0): unsafe null_ptr[u8]() else: sa.data
	comptime if(comp.TARGET.os == comp.TargetOs.linux): {
		let sys_sendto = comptime if(comp.TARGET.arch == comp.TargetArch.arm64): 206
		else comptime if(comp.TARGET.arch == comp.TargetArch.amd64): 44
		else: comp.compile_error("std/net: unsupported Linux architecture for sendto")
		for(true): {
			let n = unsafe syscall(
				sys_sendto,
				fd,
				int(ptr_addr(buf)),
				len,
				0,
				int(ptr_addr(sa_ptr)),
				sa.len(),
			)
			if(n == -4): next <-
			func <- _net_syscall_res(n)
		}
		-1
	} else comptime if(comp.TARGET.os == comp.TargetOs.darwin): {
		for(true): {
			let n = unsafe _udp_c_sendto(i32(fd), buf, len, i32(0), sa_ptr, u32(sa.len()))
			if(n < 0 and os.last_errno() == 4): next <-
			func <- n
		}
		-1
	} else: {
		let _ = fd + len
		let _ = buf
		-1
	}
}

// `recvfrom(2)` into `buf`, storing the sender's address in the 128-byte buffer `sa`. Returns
// the datagram length, `-2` when nothing arrives within `timeout_ms` (negative waits
// indefinitely), or `-1` with the errno set.
bind _udp_recvfrom = fn(fd: int, buf: ptr[u8], len: int, sa: ptr[u8], timeout_ms: int) int: {
	if(timeout_ms >= 0): {
		let pr = _net_poll_read(fd, timeout_ms)
		if(pr == 0): func <- -2
		if(pr < 0): func <- -1
	}
	let len_slot = unsafe alloc_raw[u32](1)
	let n = -1
	comptime if(comp.TARGET.os == comp.TargetOs.linux): {
		let sys_recvfrom = comptime if(comp.TARGET.arch == comp.TargetArch.arm64): 207
		else comptime if(comp.TARGET.arch == comp.TargetArch.amd64): 45
		else: comp.compile_error("std/net: unsupported Linux architecture for recvfrom")
		for(true): {
			unsafe ptr_write(len_slot, u32(128))
			n = unsafe syscall(
				sys_recvfrom,
				fd,
				int(ptr_addr(buf)),
				len,
				0,
				int(ptr_addr(sa)),
				int(ptr_addr(len_slot)),
			)
			if(n == -4): next <-
			n = _net_syscall_res(n)
			for <-
		}
	} else comptime if(comp.TARGET.os == comp.TargetOs.darwin): {
		for(true): {
			unsafe ptr_write(len_slot, u32(128))
			n = unsafe _udp_c_recvfrom(i32(fd), buf, len, i32(0), sa, len_slot)
			if(n < 0 and os.last_errno() == 4): next <-
			for <-
		}
	} else: {
		let _ = fd + len
		let _ = buf
		let _ = sa
	}
	unsafe free_raw(len_slot)
	n
}

// One received datagram and the address it came from.
define Datagram struct [
	// The payload (may be empty: zero-length datagrams are valid).
	data: [u8],
	// The sender as `"ip:port"` (`"[ip]:port"` for IPv6).
	from: string,
]

// The result of [`UdpSocket.recv_from`] and [`UdpSocket.recv`].
@must_use
define UdpRecvResult result [
	// The datagram received.
	value: Datagram,
	// No datagram arrived within the timeout.
	timeout: Error,
	// The socket is closed or the read failed, with the OS's description.
	err: Error,
]

// A bound UDP socket.
//
// Implements [`Drop`] to close the socket when leaving scope. Each receive returns one whole
// datagram; a datagram longer than the receive buffer is truncated by the OS.
//
// # Example
// ```lowlight
// let server = UdpSocket.open("127.0.0.1", 0): default panic
// let client = UdpSocket.open("127.0.0.1", 0): default panic
// client.send_to("ping".bytes(), "127.0.0.1", server.port()): default panic
// let d = server.recv_from(MAX_DATAGRAM): default panic
// ```
define UdpSocket struct [
	_fd: int,
	_family: int,
	_port: int,
	_timeout_ms: int,
]

// Opens a UDP socket bound to `host:port` (`bind` is a keyword, hence the name). Pass port `0` for an OS-assigned port ([`UdpSocket.port`])
// and host `""`, `"*"` or `"0.0.0.0"` for every IPv4 interface. The family (IPv4 or IPv6)
// follows the resolved address. Receives wait indefinitely until [`UdpSocket.set_timeout`].
//
// # Errors
// Fails if `host` can't be resolved or the socket can't be created or bound (for example the
// port is already in use), with the OS's description.
bind UdpSocket.open = fn(host: string, port: int) Result[UdpSocket]: {
	let sa = _udp_sockaddr(host, port, 0, true) ?? func <- !.err(
		Error.coded("invalid_address", "cannot resolve UDP address $host:$port")
	)
	let family = unsafe _sockaddr_family(sa.data)
	let fd = _udp_open(family)
	if(fd < 0): func <- !.err(os.error_from_errno(os.last_errno(), "failed to create a UDP socket"))
	if(_udp_bind_or_connect(fd, sa, false) != 0): {
		let code = os.last_errno()
		raw_close(fd)
		func <- !.err(os.error_from_errno(code, "failed to bind UDP socket to $host:$port"))
	}
	let bound = raw_tcp_port(fd)
	!.value(UdpSocket[
		_fd: fd,
		_family: family,
		_port: if(bound > 0): bound else: port,
		_timeout_ms: -1,
	])
}

// Returns the underlying socket descriptor, or `-1` if closed.
bind UdpSocket.raw_fd = fn(self) int: self._fd

// Reports whether the socket is still open.
bind UdpSocket.is_open = fn(self) bool: self._fd >= 0

// Returns the bound local port (useful after binding port `0`).
bind UdpSocket.port = fn(self) int: self._port

// Returns the bound local address as `"ip:port"`, or `none` if closed.
bind UdpSocket.local_addr = fn(self) ?string: local_addr_of(self._fd)

// Returns the connected peer as `"ip:port"`, or `none` if closed or not connected.
bind UdpSocket.peer_addr = fn(self) ?string: peer_addr_of(self._fd)

// Sets how long receives wait for a datagram, in milliseconds; negative waits indefinitely.
bind UdpSocket.set_timeout = fn(&self, timeout_ms: int): {
	self._timeout_ms = timeout_ms
}

// Returns the receive timeout in milliseconds (negative when receives wait indefinitely).
bind UdpSocket.timeout = fn(self) int: self._timeout_ms

// Closes the socket early.
bind UdpSocket.close = fn(&self):
	if(self._fd >= 0): {
		raw_close(self._fd)
		self._fd = -1
	}

// Closes the socket at scope exit if still open.
bind UdpSocket.drop = fn(&self):
	if(self._fd >= 0): {
		raw_close(self._fd)
		self._fd = -1
	}

// Fixes the default destination to `host:port`: afterwards [`UdpSocket.send`] goes there and
// the OS drops datagrams from any other sender.
//
// # Errors
// Fails if the socket is closed, `host` can't be resolved to the socket's family, or the
// connect fails, with the OS's description.
bind UdpSocket.connect = fn(&self, host: string, port: int) Result[bool]: {
	if(self._fd < 0): func <- !.err(Error.new("connect on closed UdpSocket"))
	let sa = _udp_sockaddr(host, port, self._family, false) ?? func <- !.err(
		Error.coded("invalid_address", "cannot resolve UDP address $host:$port")
	)
	if(_udp_bind_or_connect(self._fd, sa, true) != 0): func <- !.err(
		os.error_from_errno(os.last_errno(), "failed to connect UDP socket to $host:$port")
	)
	!.value(true)
}

// Sends `data` as one datagram to `host:port` and returns the number of bytes sent.
//
// # Errors
// Fails if the socket is closed, `data` is longer than [`MAX_DATAGRAM`], `host` can't be
// resolved to the socket's family, or the send fails, with the OS's description.
bind UdpSocket.send_to = fn(&self, data: [u8], host: string, port: int) Result[int]: {
	if(self._fd < 0): func <- !.err(Error.new("send on closed UdpSocket"))
	if(data.len() > MAX_DATAGRAM): func <- !.err(
		Error.coded("too_large", "datagram of ${data.len()} bytes exceeds $MAX_DATAGRAM")
	)
	let sa = _udp_sockaddr(host, port, self._family, false) ?? func <- !.err(
		Error.coded("invalid_address", "cannot resolve UDP address $host:$port")
	)
	let n = _udp_sendto(self._fd, data.data, data.len(), sa)
	if(n < 0): !.err(os.error_from_errno(os.last_errno(), "failed to send datagram to $host:$port"))
	else: !.value(n)
}

// Sends `data` as one datagram to the peer set by [`UdpSocket.connect`].
//
// # Errors
// Fails if the socket is closed or not connected, `data` is longer than [`MAX_DATAGRAM`], or
// the send fails (a previous datagram may surface as "connection refused" when nothing listens
// on the peer's port), with the OS's description.
bind UdpSocket.send = fn(&self, data: [u8]) Result[int]: {
	if(self._fd < 0): func <- !.err(Error.new("send on closed UdpSocket"))
	if(data.len() > MAX_DATAGRAM): func <- !.err(
		Error.coded("too_large", "datagram of ${data.len()} bytes exceeds $MAX_DATAGRAM")
	)
	let none_addr: [u8] = []
	let n = _udp_sendto(self._fd, data.data, data.len(), none_addr)
	if(n < 0): !.err(os.error_from_errno(os.last_errno(), "failed to send datagram")) else: !.value(n)
}

// Receives one datagram of at most `max_len` bytes (`MAX_DATAGRAM` when `max_len <= 0`; longer
// datagrams are truncated), waiting up to the socket's timeout.
//
// # Errors
// [`UdpRecvResult.timeout`] when no datagram arrives in time, [`UdpRecvResult.err`] on a closed
// socket or a failed read.
bind UdpSocket.recv_from = fn(&self, max_len: int) UdpRecvResult: {
	if(self._fd < 0): func <- !.err(Error.new("recv on closed UdpSocket"))
	let limit = if(max_len <= 0 or max_len > MAX_DATAGRAM): MAX_DATAGRAM else: max_len
	unsafe {
		let buf = List[u8].with_capacity(limit)
		let sa = alloc_raw[u8](128)
		fill_bytes(sa, u8(0), 128)
		let n = _udp_recvfrom(self._fd, buf.data, limit, sa, self._timeout_ms)
		if(n < 0): {
			let code = os.last_errno()
			free_raw(sa)
			if(n == -2): func <- !.timeout(Error.new("no datagram within ${self._timeout_ms} ms"))
			func <- !.err(os.error_from_errno(code, "failed to receive datagram"))
		}
		buf.len = n
		let port = int(ptr_read(ptr_add(sa, 2))) << 8 | int(ptr_read(ptr_add(sa, 3)))
		let ip? = _sockaddr_ip(sa)
		free_raw(sa)
		let text = ip? ?? "?"
		let from = if(text.contains_byte(u8(58))): "[$text]:$port" else: "$text:$port"
		let data = if(limit > 4096 and n * 4 < limit): buf.copy() else: own buf
		!.value(Datagram[data: own data, from: own from])
	}
}

// Receives one datagram from the connected peer; same as [`UdpSocket.recv_from`].
bind UdpSocket.recv = fn(&self, max_len: int) UdpRecvResult: self.recv_from(max_len)

// Opens a UDP socket bound to `host:port` (shorthand for [`UdpSocket.open`]).
bind bind_udp = fn(host: string, port: int) Result[UdpSocket]: UdpSocket.open(host, port)

// -----------------------------------------------------------------------------
// Inline Unit Tests
// -----------------------------------------------------------------------------

@test_only
bind _udp_str = fn(b: [u8]) string: {
	let out = ""
	for(x in b): out.push_byte(x)
	out
}

// Opens a loopback UDP socket, or returns `none` when the sandbox forbids sockets (EPERM).
@test_only
bind _udp_loopback = fn(host: string) ?UdpSocket:
	match(UdpSocket.open(host, 0)):
		when value(own s): own s
		default err(e): {
			if(e.has_code("EPERM")): func <- none
			panic("open $host: ${e.message()}")
		}

@test("net UdpSocket send_to and recv_from over IPv4 loopback")
bind test_net_udp_loopback = fn(): {
	let server = _udp_loopback("127.0.0.1") ?? func <-
	let client = _udp_loopback("127.0.0.1") ?? func <-
	assert(server.port() > 0 and server.port() != client.port(), "ephemeral ports are assigned")
	server.set_timeout(2000)
	client.set_timeout(2000)
	let sent = client.send_to("ping".bytes(), "127.0.0.1", server.port()): default panic
	assert(sent == 4, "send_to reports the datagram length")
	let d = server.recv_from(0): default panic
	assert(_udp_str(d.data) == "ping", "payload arrives intact")
	assert(d.from == "127.0.0.1:${client.port()}", "from is the client address, got ${d.from}")
	let empty: [u8] = []
	let _ = server.send_to(empty, "127.0.0.1", client.port()): default panic
	let e = client.recv_from(16): default panic
	assert(e.data.len() == 0, "zero-length datagrams are delivered")
	let big: [u8] = []
	for(_ in 0..100): big.push(u8(7))
	let _ = client.send_to(big, "localhost", server.port()): default panic
	let t = server.recv_from(10): default panic
	assert(t.data.len() == 10, "datagrams longer than max_len are truncated")
	assert(server.local_addr() == "127.0.0.1:${server.port()}", "local_addr")
}

@test("net UdpSocket recv times out and connect fixes the peer")
bind test_net_udp_timeout_and_connect = fn(): {
	let a = _udp_loopback("127.0.0.1") ?? func <-
	let b = _udp_loopback("127.0.0.1") ?? func <-
	a.set_timeout(30)
	assert(a.timeout() == 30, "timeout getter")
	match(a.recv_from(0)):
		when timeout(_): {}
		default: panic("expected a timeout")
	let _ = a.connect("127.0.0.1", b.port()): default panic
	assert(a.peer_addr() == "127.0.0.1:${b.port()}", "peer_addr after connect")
	b.set_timeout(2000)
	let _ = a.send("hello".bytes()): default panic
	let d = b.recv(0): default panic
	assert(
		_udp_str(d.data) == "hello" and d.from == "127.0.0.1:${a.port()}",
		"send goes to the connected peer",
	)
	let _ = b.send_to("back".bytes(), "127.0.0.1", a.port()): default panic
	a.set_timeout(2000)
	let r = a.recv(0): default panic
	assert(_udp_str(r.data) == "back", "connected socket receives from its peer")
}

@test("net UdpSocket works over IPv6 loopback when available")
bind test_net_udp_ipv6 = fn(): {
	let s = match(UdpSocket.open("::1", 0)):
		when value(own s): own s
		default: func <- // No IPv6 loopback in this environment.
	let c = UdpSocket.open("::1", 0): default panic
	s.set_timeout(2000)
	let _ = c.send_to("v6".bytes(), "::1", s.port()): default panic
	let d = s.recv_from(0): default panic
	assert(
		_udp_str(d.data) == "v6" and d.from == "[::1]:${c.port()}",
		"IPv6 datagram and bracketed sender",
	)
}

@test("net UdpSocket returns errors, never panics, on bad input")
bind test_net_udp_errors = fn(): {
	assert(UdpSocket.open("127.0.0.1", 70000).is_err(), "port out of range")
	assert(UdpSocket.open("bad\0host", 0).is_err(), "NUL in host")
	let s = _udp_loopback("127.0.0.1") ?? func <-
	let huge: [u8] = []
	for(_ in 0..MAX_DATAGRAM + 1): huge.push(u8(0))
	assert(s.send_to(huge, "127.0.0.1", s.port()).is_err(), "oversized datagram")
	assert(s.send_to("x".bytes(), "", 1).is_err(), "empty destination host")
	assert(s.send_to("x".bytes(), "::1", 1).is_err(), "IPv6 destination on an IPv4 socket")
	assert(s.send("x".bytes()).is_err(), "send without connect")
	s.close()
	assert(
		not s.is_open() and s.send_to("x".bytes(), "127.0.0.1", 1).is_err(),
		"send on a closed socket",
	)
	match(s.recv_from(0)):
		when err(_): {}
		default: panic("recv on a closed socket must fail")
}
