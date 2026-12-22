// std/http — HTTP/1.1 client, server, router, URL parser, and test utilities.
//
// Provides [`Url`], [`Request`], [`Response`], [`ResponseWriter`], [`ServeMux`],
// blocking [`Client`] (HTTP and dynamic OpenSSL HTTPS), [`Server`], and in-memory
// testing helpers ([`ResponseRecorder`], [`test_handler`], [`test_roundtrip`]).

import "std/net"
import "std/os"
import "std/raw"
import "std/time"

// ============================================================================
// 1. HTTP Status Codes & Status Texts
// ============================================================================

// HTTP 100 Continue.
const STATUS_CONTINUE = 100

// HTTP 101 Switching Protocols.
const STATUS_SWITCHING_PROTOCOLS = 101

// HTTP 200 OK.
const STATUS_OK = 200

// HTTP 201 Created.
const STATUS_CREATED = 201

// HTTP 202 Accepted.
const STATUS_ACCEPTED = 202

// HTTP 203 Non-Authoritative Information.
const STATUS_NON_AUTHORITATIVE_INFO = 203

// HTTP 204 No Content.
const STATUS_NO_CONTENT = 204

// HTTP 205 Reset Content.
const STATUS_RESET_CONTENT = 205

// HTTP 206 Partial Content.
const STATUS_PARTIAL_CONTENT = 206

// HTTP 300 Multiple Choices.
const STATUS_MULTIPLE_CHOICES = 300

// HTTP 301 Moved Permanently.
const STATUS_MOVED_PERMANENTLY = 301

// HTTP 302 Found.
const STATUS_FOUND = 302

// HTTP 303 See Other.
const STATUS_SEE_OTHER = 303

// HTTP 304 Not Modified.
const STATUS_NOT_MODIFIED = 304

// HTTP 307 Temporary Redirect.
const STATUS_TEMPORARY_REDIRECT = 307

// HTTP 308 Permanent Redirect.
const STATUS_PERMANENT_REDIRECT = 308

// HTTP 400 Bad Request.
const STATUS_BAD_REQUEST = 400

// HTTP 401 Unauthorized.
const STATUS_UNAUTHORIZED = 401

// HTTP 402 Payment Required.
const STATUS_PAYMENT_REQUIRED = 402

// HTTP 403 Forbidden.
const STATUS_FORBIDDEN = 403

// HTTP 404 Not Found.
const STATUS_NOT_FOUND = 404

// HTTP 405 Method Not Allowed.
const STATUS_METHOD_NOT_ALLOWED = 405

// HTTP 406 Not Acceptable.
const STATUS_NOT_ACCEPTABLE = 406

// HTTP 407 Proxy Authentication Required.
const STATUS_PROXY_AUTH_REQUIRED = 407

// HTTP 408 Request Timeout.
const STATUS_REQUEST_TIMEOUT = 408

// HTTP 409 Conflict.
const STATUS_CONFLICT = 409

// HTTP 410 Gone.
const STATUS_GONE = 410

// HTTP 411 Length Required.
const STATUS_LENGTH_REQUIRED = 411

// HTTP 413 Payload Too Large.
const STATUS_PAYLOAD_TOO_LARGE = 413

// HTTP 414 URI Too Long.
const STATUS_URI_TOO_LONG = 414

// HTTP 415 Unsupported Media Type.
const STATUS_UNSUPPORTED_MEDIA_TYPE = 415

// HTTP 429 Too Many Requests.
const STATUS_TOO_MANY_REQUESTS = 429

// HTTP 500 Internal Server Error.
const STATUS_INTERNAL_SERVER_ERROR = 500

// HTTP 501 Not Implemented.
const STATUS_NOT_IMPLEMENTED = 501

// HTTP 502 Bad Gateway.
const STATUS_BAD_GATEWAY = 502

// HTTP 503 Service Unavailable.
const STATUS_SERVICE_UNAVAILABLE = 503

// HTTP 504 Gateway Timeout.
const STATUS_GATEWAY_TIMEOUT = 504

// HTTP 505 HTTP Version Not Supported.
const STATUS_HTTP_VERSION_NOT_SUPPORTED = 505

// Returns the standard RFC reason phrase for HTTP status `code`, or `"Unknown"` if unrecognized.
const status_text = fn(code: int) string:
	match(code):
		when 100: "Continue"
		when 101: "Switching Protocols"
		when 200: "OK"
		when 201: "Created"
		when 202: "Accepted"
		when 203: "Non-Authoritative Information"
		when 204: "No Content"
		when 205: "Reset Content"
		when 206: "Partial Content"
		when 300: "Multiple Choices"
		when 301: "Moved Permanently"
		when 302: "Found"
		when 303: "See Other"
		when 304: "Not Modified"
		when 307: "Temporary Redirect"
		when 308: "Permanent Redirect"
		when 400: "Bad Request"
		when 401: "Unauthorized"
		when 402: "Payment Required"
		when 403: "Forbidden"
		when 404: "Not Found"
		when 405: "Method Not Allowed"
		when 406: "Not Acceptable"
		when 407: "Proxy Authentication Required"
		when 408: "Request Timeout"
		when 409: "Conflict"
		when 410: "Gone"
		when 411: "Length Required"
		when 413: "Payload Too Large"
		when 414: "URI Too Long"
		when 415: "Unsupported Media Type"
		when 429: "Too Many Requests"
		when 500: "Internal Server Error"
		when 501: "Not Implemented"
		when 502: "Bad Gateway"
		when 503: "Service Unavailable"
		when 504: "Gateway Timeout"
		when 505: "HTTP Version Not Supported"
		default: "Unknown"

// ============================================================================
// 2. URL Parsing & Percent-Encoding
// ============================================================================

// Parsed HTTP or HTTPS [`Url`] components including percent-decoded query parameters.
@derive(Copyable)
define Url struct [
	// Original unparsed URL string.
	raw: string,
	// URL scheme such as `"http"` or `"https"`, or empty for relative paths.
	scheme: string,
	// Host and optional port as written (`"example.com:8080"`, `"[::1]:8080"`), without user information.
	host: string,
	// Hostname without port or brackets (`"example.com"`, `"::1"`).
	hostname: string,
	// Port number, or the scheme's default port (see [`default_port`]) when omitted.
	port: int,
	// Percent-decoded path starting with `"/"`. A `'+'` in a path is a literal plus sign.
	path: string,
	// Raw query string without leading `"?"`.
	raw_query: string,
	// Percent-decoded query parameter key-value map (`'+'` decodes to a space).
	query: #[string: string],
	// Path exactly as written, still percent-encoded (`"/a%20b"`); empty for synthesized URLs.
	raw_path: string = "",
	// Fragment after `"#"`, as written; never sent to servers.
	fragment: string = "",
	// Percent-decoded user name from `user:password@host`, or empty.
	username: string = "",
	// Percent-decoded password from `user:password@host`, or `none` when absent.
	password?: ?string,
]

// Returns the parsed query parameter value for `key`, or `none` if absent.
bind Url.query_param = fn(self, key: string) ?string: self.query.get(key)

// Returns the default port of a URL scheme: `80` for `http` and `ws`, `443` for
// `https` and `wss`, and `0` for unknown schemes.
const default_port = fn(scheme: string) int:
	match(scheme.to_lower()):
		when "http", "ws": 80
		when "https", "wss": 443
		default: 0

// Reconstructs a normalized URL or relative path string from this [`Url`].
//
// The port is omitted when it is the scheme's default, so `http://x:443/` keeps its port
// while `https://x:443/` does not. User information, the query, and the fragment are kept.
bind Url.to_string = fn(self) string: {
	let out = ""
	if(not self.scheme.is_empty()): {
		out.push("${self.scheme}://")
		if(not self.username.is_empty() or self.password? != none): {
			out.push(url_encode(self.username))
			if(self.password? as pw): out.push(":${url_encode(pw)}")
			out.push("@")
		}
		out.push(if(self.hostname.contains(":")): "[${self.hostname}]" else: self.hostname.copy())
		if(self.port > 0 and self.port != default_port(self.scheme)): out.push(":${self.port}")
	}
	out.push(if(self.raw_path.is_empty()): self.path.copy() else: self.raw_path.copy())
	if(not self.raw_query.is_empty()): out.push("?${self.raw_query}")
	if(not self.fragment.is_empty()): out.push("#${self.fragment}")
	out
}

const _hex_digit_val = fn(b: u8) ?int:
	if(b >= 48 and b <= 57): int(b - 48)
	else if(b >= 97 and b <= 102): int(b - 97 + 10)
	else if(b >= 65 and b <= 70): int(b - 65 + 10)
	else: none

const _byte_to_hex_str = fn(b: u8) string: {
	let digits = "0123456789ABCDEF"
	let hi = int(b >> 4)
	let lo = int(b & 0x0F)
	let out = ""
	out.push_byte(digits.byte_at(hi))
	out.push_byte(digits.byte_at(lo))
	out
}

const _is_url_unreserved = fn(b: u8) bool: (b >= 65 and b <= 90) or (b >= 97 and b <= 122) or (b >= 48 and b <= 57) or b == 45 or b == 95 or b == 46 or b == 126

// Percent-encodes non-unreserved bytes in `s` (encoding spaces as `"%20"`).
const url_encode = fn(s: string) string: {
	let out = ""
	let bytes = s.bytes()
	for(b in bytes):
		if(_is_url_unreserved(b)): out.push_byte(b)
		else if(b == 32): out.push("%20")
		else: {
			out.push("%")
			out.push(_byte_to_hex_str(b))
		}
	out
}

// Decodes `%XX` hex escape sequences and `'+'` spaces in `s`.
const url_decode = fn(s: string) string: {
	let out = ""
	let n = s.len()
	let i = 0
	for(i < n): {
		let b = s.byte_at(i)
		if(b == 37 and i + 2 < n): {
			let h1? = _hex_digit_val(s.byte_at(i + 1))
			let h2? = _hex_digit_val(s.byte_at(i + 2))
			if(h1? != none and h2? != none): {
				let dec_byte = u8((h1? ?? 0) << 4 | (h2? ?? 0))
				out.push_byte(dec_byte)
				i += 3
				next <-
			}
		} else if(b == 43): {
			out.push_byte(32)
			i += 1
			next <-
		}
		out.push_byte(b)
		i += 1
	}
	out
}

// Decodes `%XX` hex escape sequences in a URL path. Unlike [`url_decode`], `'+'` is kept
// as a literal plus sign, since only query strings use `'+'` for spaces.
const url_path_decode = fn(s: string) string: {
	let out = ""
	let n = s.len()
	let i = 0
	while(i < n): {
		let b = s.byte_at(i)
		if(b == 37 and i + 2 < n): {
			if(_hex_digit_val(s.byte_at(i + 1)) as h1): if(_hex_digit_val(s.byte_at(i + 2)) as h2): {
				out.push_byte(u8(h1 << 4 | h2))
				i += 3
				next <-
			}
		}
		out.push_byte(b)
		i += 1
	}
	out
}

// Parses a full HTTP/HTTPS URL or relative request target into a structured [`Url`].
//
// Accepts `scheme://[user[:password]@]host[:port][/path][?query][#fragment]` and relative
// targets such as `/path?query`. The path is percent-decoded into [`Url.path`] (keeping
// `'+'`), query parameters are decoded with `'+'` as a space, and an omitted port takes
// the scheme's [`default_port`].
bind parse_url = fn(raw: string) Result[Url]: {
	// The fragment is everything after the first `#`, and is never part of the path or query.
	let fragment = ""
	let rest = raw.copy()
	if(raw.index_of("#") as hash): {
		fragment = raw[hash + 1..]
		rest = raw[..hash]
	}

	let scheme = ""
	if(rest.index_of("://") as sep): {
		let candidate = rest[..sep]
		if(not candidate.is_empty() and not candidate.contains("/") and not candidate.contains("?")): {
			scheme = candidate.to_lower()
			rest = rest[sep + 3..]
		}
	}
	let scheme_port = default_port(scheme)

	let host = ""
	let hostname = ""
	let port = scheme_port
	let username = ""
	let password?: ?string = none
	let path_and_query = "/"

	if(scheme != ""): {
		// The authority runs up to the first `/` or `?`.
		let end = rest.len()
		if(rest.index_of("/") as slash): end = slash
		if(rest.index_of("?") as q): if(q < end): end = q
		let authority = rest[..end]
		path_and_query = if(end < rest.len()): rest[end..] else: "/"

		// User information is everything before the last `@`.
		host = authority.copy()
		let at = -1
		for(i, c in authority): if(c == '@'): at = i
		if(at >= 0): {
			let userinfo = authority[..at]
			host = authority[at + 1..]
			if(userinfo.index_of(":") as colon): {
				username = url_path_decode(userinfo[..colon])
				password? = url_path_decode(userinfo[colon + 1..])
			} else: username = url_path_decode(userinfo)
		}

		if(host.starts_with("[")): {
			// An IPv6 literal: `[addr]` or `[addr]:port`.
			let close = host.index_of("]") ?? func <- !.err(Error.coded("invalid_url", "missing ']' in IPv6 host: $host"))
			hostname = host[1..close]
			let after = host[close + 1..]
			if(after.starts_with(":")): {
				let port_str = after[1..]
				if(port_str.is_empty()): port = scheme_port
				else: {
					let p = _parse_base10_uint(port_str) ?? func <- !.err(Error.coded("invalid_url", "invalid port '$port_str' in URL: $raw"))
					if(p < 1 or p > 65535): func <- !.err(Error.coded("invalid_url", "port out of range (1..=65535): $port_str"))
					port = p
				}
			} else if(not after.is_empty()): func <- !.err(Error.coded("invalid_url", "unexpected text after IPv6 host: $host"))
		} else if(host.index_of(":") as colon): {
			hostname = host[0..colon]
			let port_str = host[colon + 1..]
			if(port_str.is_empty()): port = scheme_port
			else: {
				let p = _parse_base10_uint(port_str) ?? func <- !.err(Error.coded("invalid_url", "invalid port '$port_str' in URL: $raw"))
				if(p < 1 or p > 65535): func <- !.err(Error.coded("invalid_url", "port out of range (1..=65535): $port_str"))
				port = p
			}
		} else: hostname = host.copy()
	} else: path_and_query = rest.copy()

	let raw_path = "/"
	let raw_query = ""
	if(path_and_query.index_of("?") as q_idx): {
		raw_path = path_and_query[0..q_idx]
		raw_query = path_and_query[q_idx + 1..path_and_query.len()]
	} else: raw_path = path_and_query.copy()

	if(raw_path.is_empty()): raw_path = "/"
	let path = url_path_decode(raw_path)

	let query: #[string: string] = #[]
	if(not raw_query.is_empty()): {
		let pairs = raw_query.split("&")
		for(pair in pairs): {
			let eq? = pair.index_of("=")
			if(eq?): {
				let k = url_decode(pair[0..eq])
				let v = url_decode(pair[eq + 1..pair.len()])
				query[k] = v
			} else if(not pair.is_empty()): {
				let k = url_decode(pair)
				query[k] = ""
			}
		}
	}

	!.value(Url[
		raw: raw.copy(),
		scheme: scheme,
		host: host,
		hostname: hostname,
		port: port,
		path: path,
		raw_query: raw_query,
		query: query,
		raw_path: raw_path,
		fragment: fragment,
		username: username,
		password?: password?,
	])
}

// ============================================================================
// 3. Header Fields
// ============================================================================

// One HTTP header field: a name as written on the wire and its value.
@derive(Copyable)
define HeaderField struct [
	// Field name with its original capitalization (`"Content-Type"`).
	name: string,
	// Field value with surrounding whitespace removed.
	value: string,
]

// An ordered list of HTTP header fields.
//
// Names compare case-insensitively (ASCII only, as RFC 9110 specifies), keep the spelling they
// were set with, and may repeat: `Set-Cookie` and other list-valued fields keep every value
// in order. Use [`Headers.get`] for the first value and [`Headers.values`] for all of them.
@derive(Copyable)
define Headers struct [
	_fields: [HeaderField]
]

// Creates an empty [`Headers`].
bind Headers.new = fn() Headers: Headers[_fields: []]

// Reports whether two header names are equal ignoring ASCII case.
const header_name_eq = fn(a: string, b: string) bool: {
	if(a.len() != b.len()): func <- false
	for(i in 0..a.len()): {
		let x = a.byte_at(i)
		let y = b.byte_at(i)
		if(x == y): next <-
		let lx = if(x >= 65 and x <= 90): x + 32 else: x
		let ly = if(y >= 65 and y <= 90): y + 32 else: y
		if(lx != ly): func <- false
	}
	true
}

// Returns the first value of field `name`, or `none` if it is absent.
bind Headers.get = fn(self, name: string) ?string: {
	for(f in self._fields): if(header_name_eq(f.name, name)): func <- f.value.copy()
	none
}

// Returns every value of field `name`, in the order they appear.
bind Headers.values = fn(self, name: string) [string]: for(f in self._fields) [string]: {
	if(not header_name_eq(f.name, name)): next <-
	f.value.copy()
}

// Reports whether field `name` is present.
bind Headers.has = fn(self, name: string) bool: {
	for(f in self._fields): if(header_name_eq(f.name, name)): func <- true
	false
}

// Appends a field, keeping any existing fields with the same name.
bind Headers.add = fn(&self, name: string, value: string): self._fields.push(HeaderField[name: name.copy(), value: value.copy()])

// Sets field `name` to the single value `value`: the first existing field with that name is
// updated in place and later ones are removed, or the field is appended if absent.
bind Headers.set = fn(&self, name: string, value: string): {
	let kept: [HeaderField] = []
	let done = false
	for(f in self._fields): {
		if(not header_name_eq(f.name, name)): kept.push(f.copy())
		else if(not done): {
			kept.push(HeaderField[name: f.name.copy(), value: value.copy()])
			done = true
		}
	}
	if(not done): kept.push(HeaderField[name: name.copy(), value: value.copy()])
	self._fields = own kept
}

// Removes every field named `name` and returns how many were removed.
bind Headers.remove = fn(&self, name: string) int: {
	let kept = for(f in self._fields) [HeaderField]: {
		if(header_name_eq(f.name, name)): next <-
		f.copy()
	}
	let removed = self._fields.len() - kept.len()
	self._fields = own kept
	removed
}

// Returns the number of fields, counting repeated names separately.
bind Headers.len = fn(self) int: self._fields.len()

// Reports whether there are no fields.
bind Headers.is_empty = fn(self) bool: self._fields.is_empty()

// Returns a copy of every field, in order.
bind Headers.fields = fn(self) [HeaderField]: self._fields.copy()

// Reports whether `name` is a valid field name: a non-empty RFC 9110 token.
const _is_token = fn(name: string) bool: {
	if(name.is_empty()): func <- false
	for(i in 0..name.len()): {
		let b = name.byte_at(i)
		let ok = (b >= 48 and b <= 57) or (b >= 65 and b <= 90) or (b >= 97 and b <= 122) or "!#\$%&'*+-.^_`|~".contains(_string_from_byte(b))
		if(not ok): func <- false
	}
	true
}

const _string_from_byte = fn(b: u8) string: {
	let s = ""
	s.push_byte(b)
	s
}

const _parse_base10_uint = fn(s: string) ?int: {
	if(s.is_empty()): func <- none
	let acc = 0
	for(i in 0..s.len()): {
		let b = s.byte_at(i)
		if(b < u8(48) or b > u8(57)): func <- none
		let d = int(b - u8(48))
		if(acc > (9223372036854775807 - d) / 10): func <- none
		acc = acc * 10 + d
	}
	acc
}

const _parse_hex_uint = fn(s: string) ?int: {
	if(s.is_empty()): func <- none
	let acc = 0
	for(i in 0..s.len()): {
		let b = s.byte_at(i)
		let d = if(b >= u8(48) and b <= u8(57)): int(b - u8(48))
		else if(b >= u8(97) and b <= u8(102)): int(b - u8(97)) + 10
		else if(b >= u8(65) and b <= u8(70)): int(b - u8(65)) + 10
		else: func <- none
		if(acc > (9223372036854775807 - d) / 16): func <- none
		acc = acc * 16 + d
	}
	acc
}

const _MAX_HEADER_BYTES = 65536
const _MAX_BODY_BYTES = 67108864

// Parses header lines (each `Name: value`, without line terminators) into [`Headers`].
//
// Rejects field names that are not tokens, including names with whitespace before the colon,
// which RFC 9112 forbids. A line starting with a space or tab continues the previous value
// (obsolete line folding) and is joined with a single space.
bind _parse_header_lines = fn(lines: [string], start: int) Result[Headers]: {
	let h = Headers.new()
	for(i, raw in lines): {
		if(i < start): next <-
		let line = if(raw.ends_with("\r")): raw[..raw.len() - 1] else: raw[..]
		if(line.is_empty()): next <-
		let first = line.byte_at(0)
		if(first == 32 or first == 9): {
			let n = h._fields.len()
			if(n == 0): func <- !.err(Error.coded("malformed", "header continuation line before any field"))
			h._fields[n - 1].value.push(" ${line.trim()}")
			next <-
		}
		let colon = line.index_of(":") ?? func <- !.err(Error.coded("malformed", "header line without ':': $line"))
		let name = line[..colon]
		if(not _is_token(name)): func <- !.err(Error.coded("malformed", "invalid header field name '$name'"))
		h.add(name, line[colon + 1..].trim())
	}
	!.value(h)
}

// Writes header fields as `Name: value` lines, removing CR, LF, and NUL bytes so values
// cannot inject extra lines.
bind _append_header_fields = fn(out: &string, headers: Headers):
	for(f in headers._fields): {
		let name = _strip_crlf(f.name)
		if(name.is_empty()): next <-
		out.push("$name: ${_strip_crlf(f.value)}\r\n")
	}

// ============================================================================
// 4. HTTP Request
// ============================================================================

// HTTP request message constructed by callers or parsed off the wire by [`Server`].
@derive(Copyable)
define Request struct [
	// Uppercase HTTP method (`"GET"`, `"POST"`, etc.).
	method: string,
	// Full target URL string.
	url: string,
	// Normalized request path (e.g. `"/api/items"`).
	path: string,
	// Protocol version string (defaults to `"HTTP/1.1"`).
	proto: string,
	// Header fields, in order (see [`Headers`]).
	headers: Headers,
	// Parsed URL query parameters.
	query: #[string: string],
	// Request payload body bytes as a string.
	body: string,
	// Client address on the server side (`"127.0.0.1:52000"`, `"[::1]:52000"`), or empty.
	remote_addr: string,
]

// Constructs a [`Request`] for `method`, `raw_url`, and optional `body`, setting `host` and `content-length` headers.
bind Request.new = fn(method: string, raw_url: string, body: string) Request: {
	let u = parse_url(raw_url) ?? Url[
		raw: raw_url.copy(),
		scheme: "",
		host: "",
		hostname: "",
		port: 80,
		path: if(raw_url.starts_with("/")): raw_url.copy() else: "/",
		raw_query: "",
		query: #[],
	]

	let hdrs = Headers.new()
	if(not u.host.is_empty()): hdrs.set("Host", u.host)
	if(not body.is_empty()): hdrs.set("Content-Length", "${body.len()}")

	Request[
		method: method.to_upper(),
		url: u.raw.copy(),
		path: u.path.copy(),
		proto: "HTTP/1.1",
		headers: hdrs,
		query: u.query.copy(),
		body: body.copy(),
		remote_addr: "",
	]
}

// Returns the first value of header `name` (compared case-insensitively), or `none`.
bind Request.header = fn(self, name: string) ?string: self.headers.get(name)

// Returns every value of header `name`, in order.
bind Request.header_values = fn(self, name: string) [string]: self.headers.values(name)

// Sets header `name` to a single `value`, replacing any existing values.
bind Request.set_header = fn(&self, name: string, value: string): self.headers.set(name, value)

// Adds a value for header `name`, keeping existing values.
bind Request.add_header = fn(&self, name: string, value: string): self.headers.add(name, value)

// Returns the URL query parameter value for `name`, or `none` if absent.
bind Request.query_param = fn(self, name: string) ?string: self.query.get(name)

const _strip_crlf = fn(s: string) string: {
	let has_bad = false
	for(b in s.bytes()):
		if(b == 13 or b == 10 or b == 0): {
			has_bad = true
			for <-
		}
	if(not has_bad): func <- s.copy()
	let out = ""
	for(b in s.bytes()): if(b != 13 and b != 10 and b != 0): out.push_byte(b)
	out
}

// Percent-encodes a decoded path for a request line: unreserved characters, `/`, and the
// RFC 3986 sub-delimiters, `:`, and `@` stay as they are.
const _escape_path = fn(path: string) string: {
	let out = ""
	for(b in path.bytes()): {
		let keep = _is_url_unreserved(b) or "/!\$&'()*+,;=:@".contains(_string_from_byte(b))
		if(keep): out.push_byte(b)
		else: {
			out.push("%")
			out.push(_byte_to_hex_str(b))
		}
	}
	out
}

// Serializes the request into HTTP/1.1 wire bytes (request line, CRLF headers, and body).
bind Request.format = fn(self) string: {
	let out = ""
	let m = _strip_crlf(if(self.method.is_empty()): "GET" else: self.method.copy())
	let target = _strip_crlf(if(self.path.is_empty()): "/" else: _escape_path(self.path))
	if(not self.query.is_empty()): {
		let first = not target.contains("?")
		for(k, v in self.query): {
			if(first): {
				target.push("?")
				first = false
			} else: target.push("&")
			target.push(url_encode(k))
			target.push("=")
			target.push(url_encode(v))
		}
	}
	let pr = _strip_crlf(if(self.proto.is_empty()): "HTTP/1.1" else: self.proto.copy())
	out.push("$m $target $pr\r\n")
	_append_header_fields(&out, self.headers)
	out.push("\r\n")
	if(not self.body.is_empty()): out.push(self.body)
	out
}

// Parses raw HTTP/1.1 wire bytes into a [`Request`], returning [`Result.err`] if the request line or framing is malformed.
bind Request.parse = fn(raw: string) Result[Request]: {
	let header_end? = raw.index_of("\r\n\r\n")
	let sep_len = 4
	let header_end = 0

	if(header_end? != none): {
		header_end = header_end? ?? 0
		sep_len = 4
	} else: {
		let lf_end? = raw.index_of("\n\n")
		if(lf_end? != none): {
			header_end = lf_end? ?? 0
			sep_len = 2
		} else: {
			if(raw.len() > _MAX_HEADER_BYTES):
				func <- !.err(Error.coded("malformed", "HTTP request headers exceed maximum size"))
			func <- !.err(Error.new("malformed HTTP request: missing header terminator"))
		}
	}
	if(header_end > _MAX_HEADER_BYTES):
		func <- !.err(Error.coded("malformed", "HTTP request headers exceed maximum size"))
	if(raw.len() - (header_end + sep_len) > _MAX_BODY_BYTES):
		func <- !.err(Error.coded("malformed", "HTTP request body exceeds maximum size"))

	let header_part = raw[0..header_end]
	let body_part = raw[header_end + sep_len..raw.len()]

	let lines = header_part.split("\n")
	if(lines.is_empty()): func <- !.err(Error.new("empty request"))

	let req_line = (lines.get(0) ?? "").trim()
	let parts = req_line.split(" ")
	if(parts.len() < 2): func <- !.err(Error.new("invalid HTTP request line: $req_line"))

	let method = (parts.get(0) ?? "").to_upper()
	let raw_target = parts.get(1) ?? "/"
	let proto = if(parts.len() >= 3): parts.get(2) ?? "HTTP/1.1" else: "HTTP/1.1"

	let parsed_url = parse_url(raw_target) ?? Url[
		raw: raw_target.copy(),
		scheme: "",
		host: "",
		hostname: "",
		port: 80,
		path: raw_target.copy(),
		raw_query: "",
		query: #[],
	]

	let headers = _parse_header_lines(lines, 1): default err(own e): func <- !.err(e)

	!.value(Request[
		method: method,
		url: parsed_url.raw.copy(),
		path: parsed_url.path.copy(),
		proto: proto,
		headers: headers,
		query: parsed_url.query.copy(),
		body: body_part.copy(),
		remote_addr: "",
	])
}

// ============================================================================
// 5. HTTP Response
// ============================================================================

// HTTP response message produced by handlers ([`ResponseWriter.finish`]) or returned by [`Client.do`].
define Response struct [
	// Numeric HTTP status code (e.g. `200`, `404`).
	status_code: int,
	// HTTP reason phrase (e.g. `"OK"`).
	status: string,
	// Protocol version string (e.g. `"HTTP/1.1"`).
	proto: string,
	// Header fields, in order (see [`Headers`]).
	headers: Headers,
	// Response payload body.
	body: string,
]

// Constructs a `"200"`/status-text HTTP/1.1 [`Response`] with `body` and default `"text/plain; charset=utf-8"` content type.
bind Response.new = fn(status_code: int, body: string) Response: {
	let hdrs = Headers.new()
	hdrs.set("Content-Length", "${body.len()}")
	hdrs.set("Content-Type", "text/plain; charset=utf-8")

	Response[
		status_code: status_code,
		status: status_text(status_code),
		proto: "HTTP/1.1",
		headers: hdrs,
		body: body.copy(),
	]
}

// Returns the first value of header `name` (compared case-insensitively), or `none`.
bind Response.header = fn(self, name: string) ?string: self.headers.get(name)

// Returns every value of header `name`, in order (for example, every `Set-Cookie`).
bind Response.header_values = fn(self, name: string) [string]: self.headers.values(name)

// Sets header `name` to a single `value`, replacing any existing values.
bind Response.set_header = fn(&self, name: string, value: string): self.headers.set(name, value)

// Adds a value for header `name`, keeping existing values.
bind Response.add_header = fn(&self, name: string, value: string): self.headers.add(name, value)

// Reports whether `status_code` is in the 2xx success range (`200..300`).
const Response.is_success = fn(self) bool: self.status_code >= 200 and self.status_code < 300

// Returns a copy of the response body string.
bind Response.text = fn(self) string: self.body.copy()

// Serializes this [`Response`] into HTTP/1.1 wire bytes (status line, headers, and body).
bind Response.format = fn(self) string: {
	let out = ""
	let pr = _strip_crlf(if(self.proto.is_empty()): "HTTP/1.1" else: self.proto.copy())
	let code = if(self.status_code <= 0): 200 else: self.status_code
	let msg = _strip_crlf(if(self.status.is_empty()): status_text(code) else: self.status.copy())
	out.push("$pr $code $msg\r\n")
	_append_header_fields(&out, self.headers)
	out.push("\r\n")
	if(not self.body.is_empty()): out.push(self.body)
	out
}

// Parses raw HTTP/1.1 wire bytes into a [`Response`], failing if headers or status line are malformed.
//
// A `Transfer-Encoding: chunked` body is decoded, and its trailer fields are added to the headers.
bind Response.parse = fn(raw: string) Result[Response]: {
	let header_end? = raw.index_of("\r\n\r\n")
	let sep_len = 4
	let header_end = 0

	if(header_end? != none): {
		header_end = header_end? ?? 0
		sep_len = 4
	} else: {
		let lf_end? = raw.index_of("\n\n")
		if(lf_end? != none): {
			header_end = lf_end? ?? 0
			sep_len = 2
		} else: {
			if(raw.len() > _MAX_HEADER_BYTES):
				func <- !.err(Error.coded("malformed", "HTTP response headers exceed maximum size"))
			func <- !.err(Error.new("malformed HTTP response: missing header terminator"))
		}
	}
	if(header_end > _MAX_HEADER_BYTES):
		func <- !.err(Error.coded("malformed", "HTTP response headers exceed maximum size"))
	if(raw.len() - (header_end + sep_len) > _MAX_BODY_BYTES):
		func <- !.err(Error.coded("malformed", "HTTP response body exceeds maximum size"))

	let header_part = raw[0..header_end]
	let body_part = raw[header_end + sep_len..raw.len()]

	let lines = header_part.split("\n")
	if(lines.is_empty()): func <- !.err(Error.new("empty response"))

	let status_line = (lines.get(0) ?? "").trim()
	let parts = status_line.split(" ")
	if(parts.len() < 2): func <- !.err(Error.new("invalid HTTP status line: $status_line"))

	let proto = parts.get(0) ?? "HTTP/1.1"
	let code_str = parts.get(1) ?? ""
	let status_code = _parse_base10_uint(code_str) ?? func <- !.err(Error.coded("malformed", "invalid HTTP status code: $code_str"))
	if(status_code < 100 or status_code > 999): func <- !.err(Error.coded("malformed", "HTTP status code out of range (100..=999): $code_str"))

	let status_msg = ""
	if(parts.len() >= 3): {
		let msg_parts: [string] = []
		for(i in 2..parts.len()): msg_parts.push((parts.get(i) ?? "").copy())
		status_msg = msg_parts.join(" ")
	} else: status_msg = status_text(status_code)

	let headers = _parse_header_lines(lines, 1): default err(own e): func <- !.err(e)
	let body = body_part.copy()
	let te_vals = headers.values("transfer-encoding")
	if(not te_vals.is_empty() and _is_chunked(te_vals.join(","))): {
		let decoded = _scan_chunked(body_part):
			when incomplete: func <- !.err(Error.coded("malformed", "chunked body is incomplete"))
			default malformed(why): func <- !.err(Error.coded("malformed", "malformed chunked body: $why"))
		let text, _, trailers = unpack decoded
		for(f in trailers): headers.add(f.name, f.value)
		body = own text
	}

	!.value(Response[
		status_code: status_code,
		status: status_msg,
		proto: proto,
		headers: headers,
		body: body,
	])
}

// ============================================================================
// 6. ResponseWriter (for HTTP handlers)
// ============================================================================

// Incremental builder used by HTTP server handlers to assemble an outgoing [`Response`].
//
// Call [`ResponseWriter.set_header`] and [`ResponseWriter.write_header`] before
// [`ResponseWriter.write`] when customizing headers or status codes, then convert
// to a [`Response`] via [`ResponseWriter.finish`].
define ResponseWriter struct [
	// HTTP status code recorded for the response (defaults to `200`).
	status_code: int,
	// Header fields, in order (see [`Headers`]).
	headers: Headers,
	// Accumulated response body payload.
	body: string,
	_header_written: bool,
]

// Creates a blank [`ResponseWriter`] initialized to `200 OK` with empty headers and body.
bind ResponseWriter.new = fn() ResponseWriter:
	ResponseWriter[status_code: 200, headers: Headers.new(), body: "", _header_written: false]

// Records the HTTP status `code` if headers have not yet been written.
//
// Subsequent calls after headers have been committed (either directly via
// [`ResponseWriter.write_header`] or implicitly via [`ResponseWriter.write`])
// have no effect.
bind ResponseWriter.write_header = fn(&self, code: int):
	if(not self._header_written): {
		self.status_code = code
		self._header_written = true
	}

// Sets response header `key` to a single value `val`, replacing any existing values.
bind ResponseWriter.set_header = fn(&self, key: string, val: string): self.headers.set(key, val)

// Adds a value for response header `key`, keeping existing values (for example, several
// `Set-Cookie` fields).
bind ResponseWriter.add_header = fn(&self, key: string, val: string): self.headers.add(key, val)

// Returns the first value of response header `key` (compared case-insensitively), or `none`.
bind ResponseWriter.header = fn(self, key: string) ?string: self.headers.get(key)

// Appends `text` to the response body, committing status `200` if no status was set yet.
bind ResponseWriter.write = fn(&self, text: string): {
	if(not self._header_written): self.write_header(200)
	self.body.push(text)
}

// Finalizes defaults (`content-length` and `content-type`) and returns the built [`Response`].
//
// If `content-type` is unset and the body is non-empty, it defaults to
// `"text/plain; charset=utf-8"`. Status codes `<= 0` default to `200`.
bind ResponseWriter.finish = fn(self) Response: {
	let hdrs = self.headers.copy()
	if(not hdrs.has("content-length")): hdrs.set("Content-Length", "${self.body.len()}")
	if(not hdrs.has("content-type") and not self.body.is_empty()): hdrs.set("Content-Type", "text/plain; charset=utf-8")

	Response[
		status_code: if(self.status_code > 0): self.status_code else: 200,
		status: status_text(if(self.status_code > 0): self.status_code else: 200),
		proto: "HTTP/1.1",
		headers: hdrs,
		body: self.body.copy(),
	]
}

// ============================================================================
// 7. Router & Multiplexer (ServeMux)
// ============================================================================

define _Route struct [
	pattern: string,
	is_prefix: bool,
	handler: cl(Request, &ResponseWriter),
]

bind _Route.copy = fn(self) _Route:
	_Route[pattern: self.pattern.copy(), is_prefix: self.is_prefix, handler: self.handler.copy()]

// HTTP path multiplexer routing incoming [`Request`] values to registered handlers.
//
// Exact path patterns take priority over trailing-slash prefix patterns; among
// multiple matching prefixes, the longest pattern wins. Unmatched paths fall
// back to `404 Not Found`.
define ServeMux struct [
	_routes: [_Route]
]

// Creates an empty [`ServeMux`] with no registered routes.
bind ServeMux.new = fn() ServeMux: ServeMux[_routes: []]

// Returns a deep copy of this [`ServeMux`] and all registered route handlers.
bind ServeMux.copy = fn(self) ServeMux: {
	let copied: [_Route] = []
	for(r in self._routes): copied.push(r.copy())
	ServeMux[_routes: own copied]
}

// Registers `handler` for requests matching `pattern`.
//
// - `pattern`: Route path. A trailing `"/"` registers a subtree prefix match;
//   any other path requires an exact match against `req.path`.
// - `handler`: Callback invoked with the incoming [`Request`] and a mutable
//   [`ResponseWriter`].
bind ServeMux.handle_func = fn(&self, pattern: string, handler: cl(Request, &ResponseWriter)): {
	let is_prefix = pattern.ends_with("/")
	self._routes.push(_Route[
		pattern: pattern.copy(),
		is_prefix: is_prefix,
		handler: handler.copy(),
	])
}

// Dispatches `req` to the matching handler or writes a `404` fallback into `res`.
bind ServeMux.serve_http = fn(self, req: Request, res: &ResponseWriter): {
	// 1. Check exact match
	for(r in self._routes):
		if(not r.is_prefix and r.pattern == req.path): {
			let h = r.handler.copy()
			h(req, &res)
			func <-
		}

	// 2. Check prefix match (prefer longest prefix)
	let best_idx?: ?int = none
	let best_len = -1
	for(i, r in self._routes):
		if(r.is_prefix and req.path.starts_with(r.pattern)):
			if(r.pattern.len() > best_len): {
				best_len = r.pattern.len()
				best_idx? = i
			}

	if(best_idx?): {
		let route? = self._routes.get(best_idx)
		if(route?): {
			let h = route.handler.copy()
			h(req, &res)
			func <-
		}
	}

	// 3. Fallback: 404 Not Found
	res.write_header(STATUS_NOT_FOUND)
	res.set_header("Content-Type", "text/plain; charset=utf-8")
	res.write("404 page not found\n")
}

// ============================================================================
// 8. Internal Socket Message Reading Helper
// ============================================================================

// Reads HTTP/1.1 messages from a socket or TLS session, one at a time.
//
// Bytes received past the end of one message stay in `buf` for the next one, so a client
// may pipeline several requests on one connection. Framing follows RFC 9112: a chunked
// `Transfer-Encoding` wins over `Content-Length`; responses to `HEAD`, and `1xx`, `204`,
// and `304` responses, have no body; a request without either has no body; a response
// without either runs until the connection closes.
define _MessageReader struct [
	fd: int,
	tls: raw.Ptr[u8],
	buf: string,
	eof: bool,
	// Whether any bytes have arrived, and whether a read failed other than by timing out.
	received: bool = false,
	failed: bool = false,
]

bind _MessageReader.plain = fn(fd: int) _MessageReader:
	_MessageReader[fd: fd, tls: unsafe raw.null[u8](), buf: "", eof: false]

bind _MessageReader.over_tls = fn(session: raw.Ptr[u8]) _MessageReader:
	_MessageReader[fd: -1, tls: session, buf: "", eof: false]

// Reads more bytes into `buf`, returning how many arrived (`0` at end of stream).
bind _MessageReader.fill = fn(&self, timeout_ms: int) Result[int]: {
	if(self.eof): func <- !.value(0)
	let chunk_size = 8192
	let n = if(unsafe self.tls.is_null()): {
		let chunk: [u8] = []
		let got = net.raw_recv(self.fd, &chunk, chunk_size, timeout_ms)
		unsafe raw.push_bytes(&self.buf, chunk.data, got)
		got
	} else: {
		let chunk = raw.Buffer[u8].new(chunk_size)
		let got = unsafe sys_tls_recv(self.tls, chunk.ptr(), chunk_size, timeout_ms)
		unsafe raw.push_bytes(&self.buf, chunk.ptr(), got)
		got
	}
	if(n == -2): func <- !.err(Error.coded("timeout", "timeout waiting for HTTP data"))
	if(n < 0): {
		self.failed = true
		func <- !.err(Error.new("connection error while reading HTTP data"))
	}
	if(n == 0): self.eof = true else: self.received = true
	!.value(n)
}

// Reports whether a `Transfer-Encoding` value ends with the `chunked` coding.
const _is_chunked = fn(te: string) bool: {
	let codings = te.split(",")
	if(codings.is_empty()): func <- false
	codings[codings.len() - 1].trim().to_lower() == "chunked"
}

// The outcome of scanning a chunked body: the decoded body, the number of bytes it occupied
// (including the final chunk and trailers), and its trailer fields.
define _ChunkScan result [
	value: +[string, int, [HeaderField]],
	incomplete,
	malformed: string,
]

// Returns the index of the next `\n` at or after `from`, or `none`.
const _line_end = fn(data: string, from: int) ?int: {
	for(i in from..data.len()): if(data.byte_at(i) == 10): func <- i
	none
}

// Decodes a chunked body that starts at the beginning of `data`.
bind _scan_chunked = fn(data: string) _ChunkScan: {
	let body = ""
	let pos = 0
	while(true): {
		let eol = _line_end(data, pos) ?? {
			if(data.len() - pos > _MAX_HEADER_BYTES): func <- !.malformed("chunk header exceeds maximum size")
			func <- !.incomplete
		}
		if(eol - pos > _MAX_HEADER_BYTES): func <- !.malformed("chunk header exceeds maximum size")
		let size_line = data[pos..eol].trim()
		let hex = if(size_line.index_of(";") as semi): size_line[..semi].trim() else: size_line.copy()
		let size = _parse_hex_uint(hex) ?? func <- !.malformed("invalid chunk size '$hex'")
		if(size < 0): func <- !.malformed("negative chunk size")
		if(size > _MAX_BODY_BYTES - body.len()): func <- !.malformed("chunked body exceeds maximum size")
		pos = eol + 1
		if(size == 0): {
			let trailers: [HeaderField] = []
			let trailer_bytes = 0
			while(true): {
				let tl_end = _line_end(data, pos) ?? {
					if(data.len() - pos > _MAX_HEADER_BYTES - trailer_bytes): func <- !.malformed("chunked trailers exceed maximum size")
					func <- !.incomplete
				}
				let line_len = tl_end - pos
				if(line_len >= _MAX_HEADER_BYTES - trailer_bytes): func <- !.malformed("chunked trailers exceed maximum size")
				trailer_bytes += line_len + 1
				let line = data[pos..tl_end].trim()
				pos = tl_end + 1
				if(line.is_empty()): while <-
				if(line.index_of(":") as c): trailers.push(HeaderField[name: line[..c].trim(), value: line[c + 1..].trim()])
			}
			func <- !.value(+[own body, pos, own trailers])
		}
		if(data.len() - pos < size + 1): func <- !.incomplete
		body.push(data[pos..pos + size])
		pos += size
		if(data.byte_at(pos) == 13): {
			if(data.len() - pos < 2): func <- !.incomplete
			if(data.byte_at(pos + 1) != 10): func <- !.malformed("missing line break after chunk data")
			pos += 2
		} else if(data.byte_at(pos) == 10): pos += 1
		else: func <- !.malformed("missing line break after chunk data")
	}
	!.incomplete
}

// Returns the status code from a response status line, or `0`.
bind _status_of = fn(status_line: string) int: {
	let parts = status_line.trim().split(" ")
	if(parts.len() < 2): func <- 0
	parse_int(parts[1]) ?? 0
}

// Reads one complete message and returns it re-framed with a `Content-Length` body.
//
// `request_method` is empty when reading a request, and the method of the request being
// answered when reading a response. Chunked bodies are decoded (trailers become header
// fields), and the rest of the buffer is kept for the next message.
//
// # Errors
// A `"eof"` error when the stream ends before a message starts, `"timeout"` when no data
// arrives in time, and `"malformed"` for invalid framing.
bind _MessageReader.read_message = fn(&self, request_method: string, timeout_ms: int) Result[string]: {
	// Skip blank lines that may precede a request line.
	let skip = 0
	while(skip < self.buf.len()): {
		if(self.buf[skip..].starts_with("\r\n")): skip += 2
		else if(self.buf[skip..].starts_with("\n")): skip += 1
		else: while <-
	}
	if(skip > _MAX_HEADER_BYTES): func <- !.err(Error.coded("malformed", "HTTP headers exceed maximum size"))
	if(skip > 0): self.buf = self.buf[skip..].copy()

	// 1. The header block.
	let head_end = -1
	let sep_len = 0
	while(head_end < 0): {
		let crlf = self.buf.index_of("\r\n\r\n") ?? -1
		let lf = self.buf.index_of("\n\n") ?? -1
		if(crlf >= 0 and (lf < 0 or crlf <= lf)): {
			head_end = crlf
			sep_len = 4
			while <-
		}
		if(lf >= 0): {
			head_end = lf
			sep_len = 2
			while <-
		}
		if(self.buf.len() >= _MAX_HEADER_BYTES): func <- !.err(Error.coded("malformed", "HTTP headers exceed maximum size"))
		let n = self.fill(timeout_ms): default err(own e): func <- !.err(e)
		if(n == 0): {
			if(self.buf.trim().is_empty()): func <- !.err(Error.coded("eof", "connection closed before an HTTP message"))
			func <- !.err(Error.coded("malformed", "connection closed in the middle of HTTP headers"))
		}
	}
	if(head_end > _MAX_HEADER_BYTES): func <- !.err(Error.coded("malformed", "HTTP headers exceed maximum size"))
	let lines = self.buf[..head_end].split("\n")
	let start_line = (lines.get(0) ?? "").trim()
	let fields = _parse_header_lines(lines, 1): default err(own e): func <- !.err(e)
	let body_start = head_end + sep_len

	// 2. Decide how the body is framed.
	let is_response = not request_method.is_empty()
	let status = if(is_response): _status_of(start_line) else: 0
	let no_body = is_response and (request_method.to_upper() == "HEAD" or (status >= 100 and status < 200) or status == 204 or status == 304)
	let te_vals = fields.values("transfer-encoding")
	let chunked = not te_vals.is_empty() and _is_chunked(te_vals.join(","))
	if(not is_response and not te_vals.is_empty()): {
		// RFC 9112 §6.3: a request whose last coding is not chunked has no reliable length, and
		// one with both Transfer-Encoding and Content-Length is a smuggling attempt. Reject both.
		if(not chunked): func <- !.err(Error.coded("malformed", "request Transfer-Encoding does not end with chunked"))
		if(not fields.values("content-length").is_empty()): func <- !.err(Error.coded("malformed", "request has both Transfer-Encoding and Content-Length"))
	}
	let body = ""
	let consumed = body_start
	if(no_body): {}
	else if(chunked): {
		let pos = body_start
		while(true): {
			if(pos >= 65536): {
				self.buf = self.buf[pos..].copy()
				pos = 0
			}
			let eol = -1
			while(eol < 0): {
				if(_line_end(self.buf, pos) as found): {
					if(found - pos > _MAX_HEADER_BYTES): func <- !.err(Error.coded("malformed", "chunk header exceeds maximum size"))
					eol = found
					while <-
				}
				if(self.buf.len() - pos > _MAX_HEADER_BYTES): func <- !.err(Error.coded("malformed", "chunk header exceeds maximum size"))
				let n = self.fill(timeout_ms): default err(own e): func <- !.err(e)
				if(n == 0): func <- !.err(Error.coded("malformed", "connection closed in the middle of a chunked body"))
			}
			let size_line = self.buf[pos..eol].trim()
			let hex = if(size_line.index_of(";") as semi): size_line[..semi].trim() else: size_line.copy()
			let size = _parse_hex_uint(hex) ?? func <- !.err(Error.coded("malformed", "malformed chunked body: invalid chunk size '$hex'"))
			if(size < 0): func <- !.err(Error.coded("malformed", "malformed chunked body: negative chunk size"))
			if(size > _MAX_BODY_BYTES - body.len()): func <- !.err(Error.coded("malformed", "chunked body exceeds maximum size"))
			pos = eol + 1
			if(size == 0): {
				let trailers: [HeaderField] = []
				let trailer_bytes = 0
				while(true): {
					let tl_end = -1
					while(tl_end < 0): {
						if(_line_end(self.buf, pos) as found): {
							if(found - pos > _MAX_HEADER_BYTES - trailer_bytes): func <- !.err(Error.coded("malformed", "chunked trailers exceed maximum size"))
							tl_end = found
							while <-
						}
						if(self.buf.len() - pos > _MAX_HEADER_BYTES - trailer_bytes): func <- !.err(Error.coded("malformed", "chunked trailers exceed maximum size"))
						let n = self.fill(timeout_ms): default err(own e): func <- !.err(e)
						if(n == 0): func <- !.err(Error.coded("malformed", "connection closed in the middle of chunked trailers"))
					}
					let line_len = tl_end - pos
					if(line_len >= _MAX_HEADER_BYTES - trailer_bytes): func <- !.err(Error.coded("malformed", "chunked trailers exceed maximum size"))
					trailer_bytes += line_len + 1
					let line = self.buf[pos..tl_end].trim()
					pos = tl_end + 1
					if(line.is_empty()): while <-
					if(line.index_of(":") as c): trailers.push(HeaderField[name: line[..c].trim(), value: line[c + 1..].trim()])
				}
				consumed = pos
				fields.remove("transfer-encoding")
				for(f in trailers): fields.add(f.name, f.value)
				fields.set("Content-Length", "${body.len()}")
				while <-
			}
			let rem = size
			while(rem > 0): {
				let avail = self.buf.len() - pos
				if(avail > 0): {
					let take = if(avail < rem): avail else: rem
					body.push(self.buf[pos..pos + take])
					pos += take
					rem -= take
				}
				if(rem > 0): {
					self.buf = ""
					pos = 0
					let n = self.fill(timeout_ms): default err(own e): func <- !.err(e)
					if(n == 0): func <- !.err(Error.coded("malformed", "connection closed in the middle of a chunked body"))
				}
			}
			while(self.buf.len() - pos < 1): {
				let n = self.fill(timeout_ms): default err(own e): func <- !.err(e)
				if(n == 0): func <- !.err(Error.coded("malformed", "connection closed before chunk line break"))
			}
			if(self.buf.byte_at(pos) == 13): {
				while(self.buf.len() - pos < 2): {
					let n = self.fill(timeout_ms): default err(own e): func <- !.err(e)
					if(n == 0): func <- !.err(Error.coded("malformed", "connection closed before chunk line break"))
				}
				if(self.buf.byte_at(pos + 1) != 10): func <- !.err(Error.coded("malformed", "malformed chunked body: missing line break after chunk data"))
				pos += 2
			} else if(self.buf.byte_at(pos) == 10): {
				pos += 1
			} else: {
				func <- !.err(Error.coded("malformed", "malformed chunked body: missing line break after chunk data"))
			}
		}
	} else if(fields.get("content-length") as _): {
		// Repeated or comma-separated Content-Length fields must all agree cleanly.
		let length = -1
		for(cl_hdr in fields.values("content-length")): {
			for(part in cl_hdr.split(",")): {
				let v = _parse_base10_uint(part.trim()) ?? func <- !.err(Error.coded("malformed", "invalid Content-Length '$cl_hdr'"))
				if(v < 0 or (length >= 0 and v != length)): func <- !.err(Error.coded("malformed", "conflicting or invalid Content-Length '$cl_hdr'"))
				if(v > _MAX_BODY_BYTES): func <- !.err(Error.coded("malformed", "HTTP body exceeds maximum size"))
				length = v
			}
		}
		if(length < 0): func <- !.err(Error.coded("malformed", "missing Content-Length value"))
		while(self.buf.len() - body_start < length): {
			let n = self.fill(timeout_ms): default err(own e): func <- !.err(e)
			if(n == 0): func <- !.err(Error.coded("malformed", "connection closed before the body was complete"))
		}
		body = self.buf[body_start..body_start + length].copy()
		consumed = body_start + length
	} else if(is_response): {
		while(not self.eof): {
			if(self.buf.len() - body_start > _MAX_BODY_BYTES): func <- !.err(Error.coded("malformed", "HTTP response body exceeds maximum size"))
			let _ = self.fill(timeout_ms): default err(own e): func <- !.err(e)
		}
		if(self.buf.len() - body_start > _MAX_BODY_BYTES): func <- !.err(Error.coded("malformed", "HTTP response body exceeds maximum size"))
		body = self.buf[body_start..].copy()
		consumed = self.buf.len()
		fields.set("Content-Length", "${body.len()}")
	}

	// 3. Re-frame the message and keep any pipelined bytes.
	let msg = "$start_line\r\n"
	_append_header_fields(&msg, fields)
	msg.push("\r\n")
	msg.push(body)
	self.buf = self.buf[consumed..].copy()
	!.value(own msg)
}

// Reads one HTTP message from `fd` (compatibility wrapper around [`_MessageReader`]).
bind _read_http_message = fn(fd: int, timeout_ms: int) Result[string]: {
	let r = _MessageReader.plain(fd)
	r.read_message("", timeout_ms)
}

// _TlsSession wraps an active TLS session and ensures proper cleanup via Drop.
@unsafe_guarantee(Sendable)
define _TlsSession struct [
	_raw: raw.Ptr[u8]
]

bind _TlsSession.drop = fn(&self):
	unsafe {
		if(self._raw != raw.null[u8]()): {
			sys_tls_close(self._raw)
			self._raw = raw.null[u8]()
		}
	}

bind _TlsSession.close = fn(&self):
	unsafe {
		if(self._raw != raw.null[u8]()): {
			sys_tls_close(self._raw)
			self._raw = raw.null[u8]()
		}
	}

bind _TlsSession.send = fn(&self, data: string) Result[int]: {
	let closed = unsafe self._raw.is_null()
	if(closed): func <- !.err(Error.new("send on closed TLS session"))
	let res = unsafe sys_tls_send_all(self._raw, raw.c_str(data), data.len())
	if(res == 0): !.value(data.len()) else: !.err(Error.new("failed to send data over TLS"))
}

// ============================================================================
// 9. HTTP Client
// ============================================================================

// A connection to one server, kept open between requests. `tls` is closed (null) for plain HTTP.
define _Conn struct [
	// `scheme://host:port`, or empty when there is no connection.
	origin: string,
	stream?: ?net.TcpStream,
	tls: _TlsSession,
]

bind _Conn.closed = fn() _Conn:
	_Conn[origin: "", stream?: none, tls: _TlsSession[_raw: unsafe raw.null[u8]()]]

// Says goodbye over TLS before the socket closes.
bind _Conn.drop = fn(&self): self.tls.close()

// Whether a request to `origin` can go over this connection. Nothing should arrive between
// requests, so a readable socket means the server closed it, or sent something unexpected.
bind _Conn.usable_for = fn(&self, origin: string) bool: {
	if(self.origin != origin): func <- false
	if(&self.stream? as s): match(s.recv(1, 0)):
		when timeout(_): true
		default: false
	else: false
}

bind _Conn.send = fn(&self, data: string) Result[int]: {
	if(unsafe (self.tls._raw != raw.null[u8]())): func <- self.tls.send(data)
	if(&self.stream? as s): s.send(data)
	else: !.err(Error.new("send on closed connection"))
}

bind _Conn.reader = fn(self) _MessageReader: {
	if(unsafe (self.tls._raw != raw.null[u8]())): func <- _MessageReader.over_tls(self.tls._raw)
	if(self.stream? as s): _MessageReader.plain(s.raw_fd())
	else: _MessageReader.plain(-1)
}

// Configurable HTTP/HTTPS client with default headers, a request timeout, and redirects.
//
// A client keeps its last connection open and uses it again when the next request goes to the
// same server, which saves connecting (and the TLS handshake) each time. Dropping the client
// closes it. To close after each request instead, set the header `Connection: close`.
define Client struct [
	// Socket connect, write, and response-read timeout in milliseconds (default `15000`).
	timeout_ms: int,
	// Default headers attached to outgoing requests when not already present on the [`Request`].
	headers: Headers,
	// How many redirects [`Client.do`] follows before failing; `0` returns redirects as is.
	max_redirects: int = 10,
	_conn: _Conn = _Conn.closed(),
]

// Creates a [`Client`] with a `15000` ms timeout, no default headers, and up to 10 redirects.
bind Client.new = fn() Client: Client[
	timeout_ms: 15000,
	headers: Headers.new(),
	max_redirects: 10,
]

// Copies the client's settings. The copy opens its own connections.
bind Client.copy = fn(self) Client: Client[
	timeout_ms: self.timeout_ms,
	headers: self.headers.copy(),
	max_redirects: self.max_redirects,
]

// The result of an HTTP request ([`Client.do`], [`get`], [`post`], ...). A response with an
// error status such as `404` or `500` is still a `value`: check [`Response.status_code`].
//
// ```lowlight
// let resp = http.get(url):
// 	when unreachable(_), timeout(_): func <- retry_later()
// 	default err(own e): func <- !.err(e)
// ```
@must_use
define RequestResult result [
	// The server's response.
	value: Response,
	// The server couldn't be reached: its host name didn't resolve, or it refused the connection.
	unreachable: Error,
	// The server didn't connect or answer within the client's timeout.
	timeout: Error,
	// Anything else: an invalid URL, a TLS failure, a failed send, a malformed response, or too
	// many redirects (code `"too_many_redirects"`).
	err: Error,
]

// Executes `req` over HTTP or HTTPS (`https://`) and returns the parsed [`Response`].
//
// Populates `Host`, `User-Agent`, `Accept`, `Content-Length` (when the body is
// non-empty), and any client-level default headers if not already set on `req`.
//
// Follows `301`, `302`, `303`, `307`, and `308` redirects up to [`Client.max_redirects`]: `303`
// (and `301`/`302` after a `POST`) continue with a bodiless `GET`, while `307` and `308` repeat the
// method and body. `Authorization` and `Cookie` headers are not sent to a different host.
//
// If a kept connection turns out to be closed, the request is sent again on a new one, but only
// for methods that are safe to repeat: a `POST` or `PATCH` fails instead, since the server may
// already have acted on it.
//
// # Errors
// [`RequestResult.unreachable`] if the host doesn't resolve or refuses the connection;
// [`RequestResult.timeout`] if connecting or reading the response takes longer than
// [`Client.timeout_ms`]; [`RequestResult.err`] if `req.url` can't be parsed, TLS isn't available
// or the handshake fails (HTTPS loads OpenSSL `libssl` dynamically), sending fails, the
// response is malformed, or more than `max_redirects` redirects occur (code
// `"too_many_redirects"`).
bind Client.do = fn(&self, req: Request) RequestResult: self.do_with(req, _client_round_trip)

// Like [`Client.do`], but sends each request (the original and every redirect) through
// `transport` instead of the network. Tests use it to exercise redirect handling.
bind Client.do_with = fn(&self, req: Request, transport: cl(&Client, Request) RequestResult) RequestResult: {
	let cur = req.copy()
	let hops = 0
	while(true): {
		let resp = transport(&self, cur):
			when unreachable(own e): func <- !.unreachable(e)
			when timeout(own e): func <- !.timeout(e)
			default err(own e): func <- !.err(e)
		if(not is_redirect(resp.status_code) or self.max_redirects <= 0): func <- !.value(resp)
		let location = resp.header("location") ?? func <- !.value(resp)
		if(hops >= self.max_redirects): func <- !.err(
			Error.coded("too_many_redirects", "stopped after ${self.max_redirects} redirects")
		)
		let base = parse_url(cur.url): default err(own e): func <- !.err(e.wrap("invalid request URL: ${cur.url}"))
		let next_url = resolve_reference(base, location)
		let next_base = parse_url(next_url): default err(own e): func <- !.err(e.wrap("invalid redirect target: $location"))
		let code = resp.status_code
		let method = if(code == 303 and cur.method != "HEAD"): "GET"
		else if((code == 301 or code == 302) and cur.method == "POST"): "GET"
		else: cur.method.copy()
		let keep_body = (code == 307 or code == 308)
		let next = Request.new(method, next_url, if(keep_body): cur.body.copy() else: "")
		let same_host = _redirect_keeps_credentials(base, next_base)
		for(f in cur.headers.fields()): {
			if(header_name_eq(f.name, "host") or header_name_eq(f.name, "content-length")): next <-
			if(not same_host and (header_name_eq(f.name, "authorization") or header_name_eq(f.name, "cookie"))): next <-
			if(not keep_body and header_name_eq(f.name, "content-type")): next <-
			next.add_header(f.name, f.value)
		}
		cur = own next
		hops += 1
	}
	!.err(Error.new("redirect loop ended unexpectedly"))
}

// Reports whether `Authorization` and `Cookie` headers may follow a redirect from `from` to `to`:
// only to the same host, and never from https down to http, where they would cross the network
// in plain text.
bind _redirect_keeps_credentials = fn(from: Url, to: Url) bool: {
	let downgrade = header_name_eq(from.scheme, "https") and not header_name_eq(to.scheme, "https")
	header_name_eq(from.host, to.host) and not downgrade
}

// Reports whether `code` is a redirect that [`Client.do`] follows.
const is_redirect = fn(code: int) bool:
	code == 301 or code == 302 or code == 303 or code == 307 or code == 308

// Returns `true` when `s` matches RFC 3986 §3.1 scheme syntax: ALPHA *( ALPHA / DIGIT / "+" / "-" / "." ).
const _is_valid_scheme = fn(s: string) bool: {
	if(s.is_empty()): func <- false
	let b0 = s.byte_at(0)
	let first_alpha = (b0 >= 65 and b0 <= 90) or (b0 >= 97 and b0 <= 122)
	if(not first_alpha): func <- false
	for(i in 1..s.len()): {
		let b = s.byte_at(i)
		let ok = (b >= 65 and b <= 90) or (b >= 97 and b <= 122) or (b >= 48 and b <= 57) or b == 43 or b == 45 or b == 46
		if(not ok): func <- false
	}
	true
}

// Resolves a `Location` value (or any URL reference) against `base`, as RFC 3986 §5.2 describes:
// absolute URLs are returned unchanged, and `//host/path`, `/path`, `?query`, and relative
// paths are combined with the base's scheme, host, and directory.
const resolve_reference = fn(base: Url, reference: string) string: {
	if(reference.index_of("://") as i):
		if(_is_valid_scheme(reference[..i])): func <- reference.copy()
	let origin = if(base.scheme.is_empty()): "" else: "${base.scheme}://${base.host}"
	if(reference.starts_with("//")): func <- (if(base.scheme.is_empty()): "http" else: base.scheme.copy()) + ":" + reference
	let base_path = if(base.raw_path.is_empty()): base.path.copy() else: base.raw_path.copy()
	if(reference.starts_with("/")): func <- origin + _remove_dot_segments(reference)
	if(reference.is_empty() or reference.starts_with("#")): func <- origin + base_path + (if(base.raw_query.is_empty()): "" else: "?${base.raw_query}") + reference
	if(reference.starts_with("?")): func <- origin + base_path + reference
	let dir = base_path[..(_last_slash(base_path) + 1)]
	origin + _remove_dot_segments(dir + reference)
}

const _last_slash = fn(s: string) int: {
	let at = -1
	for(i in 0..s.len()): if(s.byte_at(i) == 47): at = i
	at
}

// Removes `.` and `..` segments from an absolute path (RFC 3986 §5.2.4), leaving any query or
// fragment untouched.
const _remove_dot_segments = fn(path: string) string: {
	let cut = path.len()
	for(i in 0..path.len()): {
		let b = path.byte_at(i)
		if(b == 63 or b == 35): {
			cut = i
			for <-
		}
	}
	let segs = path[..cut].split("/")
	let out: [string] = []
	for(i, seg in segs): {
		let last = i == segs.len() - 1
		if(seg == "." or seg == ".."): {
			if(seg == ".." and out.len() > 1): {
				let _? = out.pop()
			}
			if(last): out.push("")
			next <-
		}
		out.push(seg.copy())
	}
	let result = join_strings(out, "/")
	if(not result.starts_with("/")): result = "/" + result
	result + path[cut..]
}

const _uses_tls = fn(u: Url) bool: u.scheme == "https"

// Sends one request over the network without following redirects.
bind _client_round_trip = fn(client: &Client, req: Request) RequestResult: {
	let u = parse_url(req.url):
		default err(own e): func <- !.err(e.wrap("invalid request URL: ${req.url}"))
	let is_tls = _uses_tls(u)
	let host = if(not u.hostname.is_empty()): u.hostname.copy() else: "127.0.0.1"
	let port = if(u.port > 0): u.port
	else if(is_tls): 443
	else: 80

	let mut_req = req.copy()
	if(mut_req.header("host") == none): {
		let shown = if(host.contains(":")): "[$host]" else: host.copy()
		mut_req.set_header("Host", if(port == default_port(u.scheme)): shown else: "$shown:$port")
	}
	if(mut_req.header("user-agent") == none): mut_req.set_header("User-Agent", "Lowlight-HTTP/1.0")
	if(mut_req.header("accept") == none): mut_req.set_header("Accept", "*/*")
	if(not mut_req.body.is_empty() and mut_req.header("content-length") == none): mut_req.set_header(
		"Content-Length",
		"${mut_req.body.len()}",
	)
	for(f in client.headers.fields()): if(not mut_req.headers.has(f.name)): mut_req.add_header(f.name, f.value)

	let wire = mut_req.format()
	let origin = "${if(is_tls): "https" else: "http"}://$host:$port"
	if(client._conn.usable_for(origin)): {
		let reader = client._conn.reader()
		let sent = match(client._conn.send(wire)):
			when value(_): true
			default: false
		if(sent): {
			let result! = _client_read_response(&client, &reader, mut_req)
			// Nothing came back before the connection ended: the server had given up on it.
			if(not (reader.eof or reader.failed) or reader.received): func <- result!
		}
		client._conn = _Conn.closed()
		if(not _is_repeatable(mut_req.method)): func <- !.err(
			Error.coded("closed", "the server closed the connection before answering")
		)
	}
	client._conn = _Conn.closed()

	let stream = net.TcpStream.connect(host, port, client.timeout_ms):
		when not_found(own e): func <- !.unreachable(e.wrap("connection failed"))
		when refused(own e): func <- !.unreachable(e.wrap("connection failed"))
		when timeout(own e): func <- !.timeout(e.wrap("connection failed"))
		default err(own e): func <- !.err(e.wrap("connection failed"))
	let raw_sess = unsafe raw.null[u8]()
	if(is_tls): {
		let avail = unsafe sys_tls_available()
		if(avail == 0): func <- !.err(
			Error.new(
				"HTTPS requires libssl (OpenSSL 1.1 / 3.0), which could not be loaded dynamically"
			)
		)
		raw_sess = unsafe sys_tls_client_handshake(stream.raw_fd(), raw.c_str(host))
		let failed = unsafe raw_sess.is_null()
		if(failed): func <- !.err(
			Error.new("TLS handshake failed connecting to $host:$port")
		)
	}
	client._conn = _Conn[origin: own origin, stream?: own stream, tls: _TlsSession[_raw: raw_sess]]
	client._conn.send(wire):
		default err(own e): {
			client._conn = _Conn.closed()
			func <- !.err(e.wrap("failed to send HTTP request"))
		}
	let reader = client._conn.reader()
	_client_read_response(&client, &reader, mut_req)
}

// Methods whose requests can be sent twice with the same effect as once (RFC 9110 §9.2.2).
const _is_repeatable = fn(method: string) bool:
	match(method):
		when "GET", "HEAD", "OPTIONS", "TRACE", "PUT", "DELETE": true
		default: false

// Whether a `Connection` header value lists the option `close`.
bind _says_close = fn(h: Headers) bool: {
	for(v in h.values("connection")):
		for(opt in v.split(",")): if(opt.trim().to_lower() == "close"): func <- true
	false
}

// Reads the response to `req` from the client's connection, and closes the connection unless
// another request can follow on it.
bind _client_read_response = fn(client: &Client, reader: &_MessageReader, req: Request) RequestResult: {
	let raw_resp = reader.read_message(req.method, client.timeout_ms):
		default err(own e): {
			client._conn = _Conn.closed()
			func <- _read_failure(own e, "failed to read HTTP response")
		}
	let resp = Response.parse(raw_resp):
		default err(own e): {
			client._conn = _Conn.closed()
			func <- !.err(e.wrap("failed to parse HTTP response"))
		}
	let keep = raw_resp.starts_with("HTTP/1.1 ") and resp.status_code >= 200 and not reader.eof and reader.buf.is_empty()
	if(not keep or _says_close(req.headers) or _says_close(resp.headers)): client._conn = _Conn.closed()
	!.value(own resp)
}

// A failure reading a response: `timeout` when the reader timed out, otherwise `err`.
bind _read_failure = fn(e: own Error, context: string) RequestResult:
	if(e.has_code("timeout")): !.timeout(e.wrap(context)) else: !.err(e.wrap(context))
bind Client._send_method = fn(&self, method: string, url: string, content_type?: ?string, body: string) RequestResult: {
	let req = Request.new(method, url, body)
	if(content_type? as ct): req.set_header("Content-Type", ct)
	self.do(req)
}

// Sends an HTTP `GET` request to `url` using this client's configuration.
bind Client.get = fn(&self, url: string) RequestResult: self._send_method("GET", url, none, "")

// Sends an HTTP `POST` request with `content_type` and `body` to `url`.
bind Client.post = fn(&self, url: string, content_type: string, body: string) RequestResult:
	self._send_method("POST", url, content_type, body)

// Sends an HTTP `PUT` request with `content_type` and `body` to `url`.
bind Client.put = fn(&self, url: string, content_type: string, body: string) RequestResult:
	self._send_method("PUT", url, content_type, body)

// Sends an HTTP `PATCH` request with `content_type` and `body` to `url`.
bind Client.patch = fn(&self, url: string, content_type: string, body: string) RequestResult:
	self._send_method("PATCH", url, content_type, body)

// Sends an HTTP `DELETE` request to `url` using this client's configuration.
bind Client.delete = fn(&self, url: string) RequestResult: self._send_method(
	"DELETE",
	url,
	none,
	"",
)

// Sends a one-off HTTP `GET` request to `url` with default [`Client`] settings.
bind get = fn(url: string) RequestResult: {
	let c = Client.new()
	c.get(url)
}

// Sends a one-off HTTP `POST` request with `content_type` and `body` to `url`.
bind post = fn(url: string, content_type: string, body: string) RequestResult: {
	let c = Client.new()
	c.post(url, content_type, body)
}

// Sends a one-off HTTP `PUT` request with `content_type` and `body` to `url`.
bind put = fn(url: string, content_type: string, body: string) RequestResult: {
	let c = Client.new()
	c.put(url, content_type, body)
}

// Sends a one-off HTTP `PATCH` request with `content_type` and `body` to `url`.
bind patch = fn(url: string, content_type: string, body: string) RequestResult: {
	let c = Client.new()
	c.patch(url, content_type, body)
}

// Sends a one-off HTTP `DELETE` request to `url` with default [`Client`] settings.
bind delete = fn(url: string) RequestResult: {
	let c = Client.new()
	c.delete(url)
}

// ============================================================================
// 10. HTTP Server
// ============================================================================

// Synchronous HTTP/1.1 TCP server binding to an address and dispatching requests.
//
// Owns the underlying listener socket descriptor and closes it automatically via
// [`Server.drop`] when dropped.
define Server struct [
	// Bind specification such as `"127.0.0.1:8080"`, `"8080"`, or `"0.0.0.0:0"`.
	addr: string,
	// Actual bound TCP port populated after [`Server.listen`] succeeds.
	port: int,
	// Underlying OS listener file descriptor (`-1` when closed or unbound).
	listener_fd: int,
	// Per-connection request read timeout in milliseconds (default `10000`).
	read_timeout_ms: int,
	// Per-connection response write timeout in milliseconds (default `10000`).
	write_timeout_ms: int,
]

// Creates a [`Server`] configured to listen on `addr` with `10000` ms read/write timeouts.
bind Server.new = fn(addr: string) Server: Server[
	addr: addr.copy(),
	port: 0,
	listener_fd: -1,
	read_timeout_ms: 10000,
	write_timeout_ms: 10000,
]

// Closes the underlying listener socket when the [`Server`] goes out of scope.
bind Server.drop = fn(&self): self.close()

// Closes the listener socket if currently open and resets `listener_fd` to `-1`.
bind Server.close = fn(&self):
	if(self.listener_fd >= 0): {
		net.raw_close(self.listener_fd)
		self.listener_fd = -1
	}

// The result of [`Server.listen`].
@must_use
define ListenResult result [
	// The port the server is listening on.
	value: int,
	// Something else already listens on the address.
	in_use: Error,
	// Any other failure, with the OS's description.
	err: Error,
]

// The result of [`Server.serve_one`].
@must_use
define ServeOneResult result [
	// Whether a request was handled on the connection.
	value: bool,
	// No client connected within the timeout.
	timeout: Error,
	// Listening or accepting failed, with the OS's description.
	err: Error,
]

// Binds the TCP listener socket according to `self.addr` and returns the bound port.
//
// Supports `"host:port"`, `"port"`, or `"host"` strings, defaulting omitted host to
// `"0.0.0.0"` and omitted port to `8080`. Passing port `0` selects an ephemeral OS port
// stored in `self.port`.
//
// # Errors
// [`ListenResult.in_use`] if something else already listens on the address;
// [`ListenResult.err`] if the address is invalid or binding fails for another reason, with the
// OS's description.
bind Server.listen = fn(&self) ListenResult: {
	let host = "0.0.0.0"
	let port = 8080

	if(self.addr.starts_with("[")): {
		// An IPv6 address: `[addr]` or `[addr]:port`.
		let close = self.addr.index_of("]") ?? func <- !.err(Error.new("invalid server address ${self.addr}"))
		host = self.addr[1..close]
		let rest = self.addr[close + 1..].trim()
		if(rest.starts_with(":")): {
			let p_str = rest[1..].trim()
			let p = _parse_base10_uint(p_str) ?? func <- !.err(Error.coded("invalid_addr", "invalid server port '${p_str}' in ${self.addr}"))
			if(p > 65535): func <- !.err(Error.coded("invalid_addr", "server port out of range (0..=65535): ${p_str}"))
			port = p
		} else if(not rest.is_empty()): {
			func <- !.err(Error.coded("invalid_addr", "invalid server address ${self.addr}"))
		}
	} else if(not self.addr.is_empty()): {
		let colon? = self.addr.index_of(":")
		if(colon?): {
			let h = self.addr[0..colon].trim()
			if(not h.is_empty()): host = h
			let p_str = self.addr[colon + 1..self.addr.len()].trim()
			let p = _parse_base10_uint(p_str) ?? func <- !.err(Error.coded("invalid_addr", "invalid server port '${p_str}' in ${self.addr}"))
			if(p > 65535): func <- !.err(Error.coded("invalid_addr", "server port out of range (0..=65535): ${p_str}"))
			port = p
		} else: {
			let trimmed = self.addr.trim()
			if(parse_int(trimmed) as p): {
				if(p < 0 or p > 65535): func <- !.err(Error.coded("invalid_addr", "server port out of range (0..=65535): ${trimmed}"))
				port = p
			} else: host = self.addr.copy()
		}
	}

	// Listening again replaces the old listener instead of leaking its socket.
	self.close()
	let sfd = net.raw_tcp_listen(host, port, 128)
	if(sfd < 0): {
		let code = os.last_errno()
		let e = os.error_from_errno(code, "failed to listen on ${self.addr}")
		func <- if(os.errno_name(code) == "EADDRINUSE"): !.in_use(e) else: !.err(e)
	}
	self.listener_fd = sfd
	let actual_port = net.raw_tcp_port(sfd)
	self.port = if(actual_port > 0): actual_port else: port
	!.value(self.port)
}

// Formats the remote address of a connected socket, or returns an empty string when unknown.
bind _peer_addr = fn(fd: int) string: net.peer_addr_of(fd) ?? ""

// Sends `text` over socket `fd`. Returns whether all of it went out in time.
bind _send = fn(fd: int, text: string, timeout_ms: int) bool: {
	// A string is laid out like a list of its bytes, so this sends them without a copy.
	let bytes = unsafe raw.addr_of(text).cast[[u8]]()
	net.raw_send_all_timeout(fd, unsafe *bytes, timeout_ms) == 0
}

// Serves the HTTP requests on connection `conn_fd`, then closes it.
//
// Requests the client has already pipelined on the connection are answered in order; the
// connection closes once no further request is waiting, or when the client asks for it with
// `Connection: close`. Responses to `HEAD` carry headers only. A malformed request gets a
// `400 Bad Request`. The handler sees the client's address in [`Request.remote_addr`].
//
// Returns `true` if at least one request was handled.
bind Server.serve_conn = fn(&self, conn_fd: int, handler: cl(Request, &ResponseWriter)) bool: {
	let reader = _MessageReader.plain(conn_fd)
	let remote = _peer_addr(conn_fd)
	let served = false
	while(true): {
		let raw_req = reader.read_message("", self.read_timeout_ms):
			default err(own e): {
				if(e.has_code("malformed")): {
					let bad = "HTTP/1.1 400 Bad Request\r\nContent-Length: 15\r\nConnection: close\r\n\r\n400 Bad Request"
					let _ = _send(conn_fd, bad, self.write_timeout_ms)
				}
				while <-
			}
		let req = Request.parse(raw_req):
			default err(own e): {
				let bad = "HTTP/1.1 400 Bad Request\r\nContent-Length: 15\r\nConnection: close\r\n\r\n400 Bad Request"
				let _ = _send(conn_fd, bad, self.write_timeout_ms)
				while <-
			}
		req.remote_addr = remote.copy()
		let rw = ResponseWriter.new()
		handler(req, &rw)
		let resp = rw.finish()
		if(req.method == "HEAD"): resp.body = ""

		let client_closes = (req.header("connection") ?? "").to_lower().contains("close") or req.proto == "HTTP/1.0"
		let close = client_closes or reader.buf.trim().is_empty()
		if(close): resp.set_header("Connection", "close")
		let wire = resp.format()
		let sent = _send(conn_fd, wire, self.write_timeout_ms)
		served = true
		if(close or not sent): while <-
	}
	net.raw_close(conn_fd)
	served
}

// Accepts and serves a single connection, waiting up to `timeout_ms` milliseconds.
//
// Calls [`Server.listen`] automatically if the server is not already listening.
//
// # Errors
// [`ServeOneResult.timeout`] when `timeout_ms` expires before a client connects;
// [`ServeOneResult.err`] if listening or accepting fails.
bind Server.serve_one = fn(&self, handler: cl(Request, &ResponseWriter), timeout_ms: int) ServeOneResult: {
	if(self.listener_fd < 0): self.listen():
		when in_use(own e): func <- !.err(e)
		default err(own e): func <- !.err(e)
	let client_fd = net.raw_tcp_accept(self.listener_fd, timeout_ms)
	if(client_fd < 0): {
		if(client_fd == -2): func <- !.timeout(Error.new("no connection within $timeout_ms ms"))
		func <- !.err(os.error_from_errno(os.last_errno(), "failed to accept a connection"))
	}
	let ok = self.serve_conn(client_fd, handler)
	!.value(ok)
}

// Runs the accept loop, handling connections sequentially with `handler`.
//
// Stops once `max_requests` valid requests have been served, or runs indefinitely when
// `max_requests <= 0`. Returns the total number of valid requests served.
//
// A failed `accept` (for example, when the process is out of file descriptors) is retried
// after a delay that starts at 5 ms and doubles up to 1 s, instead of spinning; the delay
// resets after the next successful accept.
//
// # Errors
// Returns an error if listening fails, or a `"closed"` error if the listener is closed.
bind Server.serve = fn(&self, handler: cl(Request, &ResponseWriter), max_requests: int) Result[int]: {
	if(self.listener_fd < 0): self.listen():
		when in_use(own e): func <- !.err(e)
		default err(own e): func <- !.err(e)
	let served = 0
	let backoff_ms = 0
	while(max_requests <= 0 or served < max_requests): {
		if(self.listener_fd < 0): func <- !.err(Error.coded("closed", "server listener is closed"))
		let client_fd = net.raw_tcp_accept(self.listener_fd, -1)
		if(client_fd < 0): {
			backoff_ms = _next_accept_backoff(backoff_ms)
			time.sleep_ms(backoff_ms)
			next <-
		}
		backoff_ms = 0
		if(self.serve_conn(client_fd, handler)): served += 1
	}
	!.value(served)
}

// Returns the next accept-retry delay in milliseconds: 5 ms after the first failure, then
// doubling, capped at 1 s.
const _next_accept_backoff = fn(prev_ms: int) int:
	if(prev_ms <= 0): 5 else: min(prev_ms * 2, 1000)

// Starts a [`Server`] bound to `addr` and serves requests indefinitely using `handler`.
bind listen_and_serve = fn(addr: string, handler: cl(Request, &ResponseWriter)) Status: {
	let s = Server.new(addr)
	s.serve(handler, 0):
		default err(own e): func <- !.err(e.wrap("server error"))
	!.value
}

// Starts a [`Server`] bound to `addr` and dispatches requests through `mux`.
bind listen_and_serve_mux = fn(addr: string, mux: ServeMux) Status: {
	let mux_copy = mux.copy()
	listen_and_serve(
		addr,
		cl(req: Request, res: &ResponseWriter): mux_copy.serve_http(req, &res),
	)
}

// ============================================================================
// 11. Testing Utilities (ResponseRecorder & Mock Transport)
// ============================================================================

// In-memory response recorder wrapping a [`ResponseWriter`] for handler unit tests.
define ResponseRecorder struct [
	// Underlying [`ResponseWriter`] capturing status, headers, and body writes.
	writer: ResponseWriter
]

// Creates a fresh [`ResponseRecorder`].
bind ResponseRecorder.new = fn() ResponseRecorder: ResponseRecorder[writer: ResponseWriter.new()]

// Returns the recorded HTTP response by finalizing [`ResponseRecorder.writer`].
bind ResponseRecorder.result = fn(self) Response: self.writer.finish()

// Executes `handler` directly against `req` in memory and returns the resulting [`Response`].
bind test_handler = fn(handler: cl(Request, &ResponseWriter), req: Request) Response: {
	let rw = ResponseWriter.new()
	handler(req, &rw)
	rw.finish()
}

// Simulates an HTTP wire roundtrip over a kernel socketpair without opening TCP ports.
//
// Serializes `req` with [`Request.format`], reads and parses it on the server end, invokes
// `handler`, serializes the reply, and parses the client-side [`Response`].
bind test_roundtrip = fn(handler: cl(Request, &ResponseWriter), req: Request) Result[Response]: {
	let pair = net.socketpair():
		default err(own e): func <- !.err(e.wrap("socketpair failed"))

	pair.first.send(req.format()):
		default err(own e): func <- !.err(e.wrap("failed to send request to socketpair"))

	let srv_reader = _MessageReader.plain(pair.second.raw_fd())
	let srv_wire = srv_reader.read_message("", 2000):
		default err(own e): func <- !.err(e.wrap("server failed to read request"))
	let srv_req = Request.parse(srv_wire):
		default err(own e): func <- !.err(e.wrap("server failed to parse request"))

	let rw = ResponseWriter.new()
	handler(srv_req, &rw)
	let resp = rw.finish()
	let resp_wire = resp.format()

	pair.second.send(resp_wire):
		default err(own e): func <- !.err(e.wrap("server failed to send response"))

	let client_reader = _MessageReader.plain(pair.first.raw_fd())
	let client_wire = client_reader.read_message(req.method, 2000):
		default err(own e): func <- !.err(e.wrap("client failed to read response"))
	Response.parse(client_wire)
}

// -----------------------------------------------------------------------------
// Inline Unit Tests
// -----------------------------------------------------------------------------

@test("http status codes and standard RFC status text")
bind test_http_status_codes_and_texts = fn(): {
	assert(status_text(STATUS_OK) == "OK", "200 is OK")
	assert(status_text(STATUS_CREATED) == "Created", "201 is Created")
	assert(status_text(STATUS_BAD_REQUEST) == "Bad Request", "400 is Bad Request")
	assert(status_text(STATUS_NOT_FOUND) == "Not Found", "404 is Not Found")
	assert(
		status_text(STATUS_INTERNAL_SERVER_ERROR) == "Internal Server Error",
		"500 is Internal Server Error",
	)
}

@test("http URL parsing: scheme, hostname, port, path, query parameters")
bind test_http_url_parsing = fn(): {
	let u_res! = parse_url("http://api.example.com:8080/v1/users?page=2&limit=50")
	assert(u_res!.is_ok(), "parse_url succeeds")
	let u = u_res!.unwrap()

	assert(u.scheme == "http", "scheme is http")
	assert(u.hostname == "api.example.com", "hostname matches")
	assert(u.port == 8080, "port is 8080")
	assert(u.path == "/v1/users", "path matches")

	let p? = u.query_param("page")
	assert(p? == "2", "query param page is 2")
	let lim? = u.query_param("limit")
	assert(lim? == "50", "query param limit is 50")
	let missing? = u.query_param("nonexistent")
	assert(missing? == none, "missing query param is none")
}

@test("http Request and Response serialization and wire parsing")
bind test_http_request_response_wire = fn(): {
	let req = Request.new("POST", "/submit", "sample payload")
	let wire = req.format()

	let parsed_req_res! = Request.parse(wire)
	assert(parsed_req_res!.is_ok(), "Request.parse succeeds")
	let pr = parsed_req_res!.unwrap()
	assert(pr.method == "POST", "parsed method is POST")
	assert(pr.path == "/submit", "parsed path is /submit")
	assert(pr.body == "sample payload", "parsed body matches")

	let resp = Response.new(200, "{\"ok\":true}")
	assert(resp.is_success(), "200 is success")
	let resp_wire = resp.format()

	let parsed_resp_res! = Response.parse(resp_wire)
	assert(parsed_resp_res!.is_ok(), "Response.parse succeeds")
	let pres = parsed_resp_res!.unwrap()
	assert(pres.status_code == 200, "parsed status_code is 200")
	assert(pres.body == "{\"ok\":true}", "parsed response body matches")
}

@test("http ServeMux routing and ResponseRecorder in-memory handling")
bind test_http_serve_mux_and_handler = fn(): {
	let mux = ServeMux.new()
	mux.handle_func(
		"/hello",
		fn(req: Request, rw: &ResponseWriter): {
			rw.write_header(STATUS_OK)
			rw.write("hello from mux")
		},
	)
	mux.handle_func(
		"/greet",
		fn(req: Request, rw: &ResponseWriter): {
			rw.write_header(STATUS_CREATED)
			rw.write("greetings")
		},
	)

	let req1 = Request.new("GET", "/hello", "")
	let rec1 = ResponseRecorder.new()
	mux.serve_http(req1, &rec1.writer)
	let resp1 = rec1.result()
	assert(resp1.status_code == 200, "status 200 for /hello")
	assert(resp1.body == "hello from mux", "body matches for /hello")

	let req2 = Request.new("GET", "/greet", "")
	let rec2 = ResponseRecorder.new()
	mux.serve_http(req2, &rec2.writer)
	let resp2 = rec2.result()
	assert(resp2.status_code == 201, "status 201 for /greet")
	assert(resp2.body == "greetings", "body matches for /greet")

	let req3 = Request.new("GET", "/nonexistent", "")
	let rec3 = ResponseRecorder.new()
	mux.serve_http(req3, &rec3.writer)
	let resp3 = rec3.result()
	assert(resp3.status_code == 404, "status 404 for unknown route")
}

@test("http client-server roundtrip over socketpair")
bind test_http_socketpair_roundtrip = fn(): {
	let handler = fn(req: Request, rw: &ResponseWriter): {
		rw.write_header(STATUS_OK)
		rw.write("echo: ${req.body}")
	}

	let req = Request.new("POST", "/echo", "hello world")
	let resp_res! = test_roundtrip(handler, req)
	assert(resp_res!.is_ok(), "test_roundtrip succeeds")
	let resp = resp_res!.unwrap()
	assert(resp.status_code == 200, "roundtrip status 200")
	assert(resp.body == "echo: hello world", "roundtrip echo body matches")
}

@test("http Request query serialization and CRLF header-injection guards")
bind test_http_query_and_crlf_guards = fn(): {
	let req = Request.new("GET", "/search?q=hello+world", "")
	req.set_header("X-Safe", "val1\r\nEvil: injected")
	req.set_header("X-Key\r\nBad", "v\n2")
	req.method = "GET\r\nInjected"
	req.proto = "HTTP/1.1\r\nSmuggled"
	let wire = req.format()
	assert(
		wire.starts_with("GETInjected /search?q=hello%20world HTTP/1.1Smuggled\r\n"),
		"query and start line sanitized",
	)
	assert(not wire.contains("\r\nEvil:"), "injected header line prevented in Request.format")
	let parsed = Request.parse(wire).unwrap()
	assert(parsed.header("evil") == none, "Evil header not present")
	assert(
		(parsed.query_param("q") ?? "") == "hello world",
		"query param survives Request.format roundtrip",
	)

	let resp = Response.new(200, "ok")
	resp.status = "OK\r\nInjected-Resp: 1"
	resp.set_header("X-Resp", "a\r\nSet-Cookie: bad=1")
	let rwire = resp.format()
	assert(
		not rwire.contains("\r\nSet-Cookie:"),
		"injected header line prevented in Response.format",
	)
	assert(
		not rwire.contains("\r\nInjected-Resp:"),
		"injected status header prevented in Response.format",
	)
	let rparsed = Response.parse(rwire).unwrap()
	assert(rparsed.header("set-cookie") == none, "Set-Cookie header not present")
}

@test("http URL default ports depend on the scheme")
bind test_http_url_default_ports = fn(): {
	assert(default_port("http") == 80 and default_port("HTTPS") == 443, "http and https defaults")
	assert(default_port("ws") == 80 and default_port("wss") == 443, "ws and wss defaults")
	assert(default_port("gopher") == 0, "unknown schemes have no default")

	let plain_on_443 = parse_url("http://example.com:443/x").unwrap()
	assert(plain_on_443.port == 443, "explicit port kept")
	assert(plain_on_443.to_string() == "http://example.com:443/x", "non-default port printed for http")

	let tls_on_443 = parse_url("https://example.com:443/x").unwrap()
	assert(tls_on_443.to_string() == "https://example.com/x", "default port omitted for https")

	let tls_on_80 = parse_url("https://example.com:80/").unwrap()
	assert(tls_on_80.to_string() == "https://example.com:80/", "port 80 is not the https default")

	let implicit = parse_url("https://example.com").unwrap()
	assert(implicit.port == 443 and implicit.path == "/", "implicit https port and root path")
}

@test("http URL paths decode %XX but keep '+'; queries decode '+' as a space")
bind test_http_url_path_vs_query_plus = fn(): {
	let u = parse_url("http://h/a+b/c%20d/e%2Bf?q=a+b&r=c%2Bd").unwrap()
	assert(u.path == "/a+b/c d/e+f", "path keeps '+' and decodes %XX")
	assert(u.raw_path == "/a+b/c%20d/e%2Bf", "raw path preserved")
	assert(u.query_param("q") == "a b", "query '+' is a space")
	assert(u.query_param("r") == "c+d", "query %2B is a plus")
	assert(u.to_string() == "http://h/a+b/c%20d/e%2Bf?q=a+b&r=c%2Bd", "round-trips with the raw path")
	assert(url_path_decode("x+y%41") == "x+yA", "url_path_decode keeps '+'")
	assert(url_decode("x+y%41") == "x yA", "url_decode turns '+' into a space")

	let rel = parse_url("/files/a+b.txt?download=1").unwrap()
	assert(rel.path == "/files/a+b.txt", "relative target path keeps '+'")
	let req = Request.new("GET", "/files/a%20b.txt", "")
	assert(req.path == "/files/a b.txt", "request path is decoded")
}

@test("http URL fragments and user:password@ information")
bind test_http_url_fragment_and_userinfo = fn(): {
	let u = parse_url("https://ada:s%40cret@example.com:8443/docs/page?x=1#intro?not-query").unwrap()
	assert(u.username == "ada", "username")
	assert(u.password? == "s@cret", "password is percent-decoded")
	assert(u.host == "example.com:8443" and u.hostname == "example.com", "host excludes userinfo")
	assert(u.port == 8443, "explicit port")
	assert(u.path == "/docs/page" and u.raw_query == "x=1", "path and query exclude the fragment")
	assert(u.fragment == "intro?not-query", "fragment is everything after '#'")
	assert(u.to_string() == "https://ada:s%40cret@example.com:8443/docs/page?x=1#intro?not-query", "round-trip")

	let user_only = parse_url("http://bob@h/").unwrap()
	assert(user_only.username == "bob" and user_only.password? == none, "user without password")
	assert(user_only.to_string() == "http://bob@h/", "user without password round-trips")

	let empty_pw = parse_url("http://bob:@h/").unwrap()
	assert(empty_pw.password? == "", "empty password is present, not none")

	let frag_only = parse_url("/guide#install").unwrap()
	assert(frag_only.path == "/guide" and frag_only.fragment == "install", "relative fragment")
	assert(frag_only.to_string() == "/guide#install", "relative fragment round-trips")

	let at_in_path = parse_url("http://h/users/@me").unwrap()
	assert(at_in_path.username == "" and at_in_path.hostname == "h", "'@' in the path is not userinfo")
}

@test("http Server accept retry delay backs off and is capped")
bind test_http_accept_backoff = fn(): {
	assert(_next_accept_backoff(0) == 5, "first retry after 5 ms")
	assert(_next_accept_backoff(5) == 10 and _next_accept_backoff(320) == 640, "doubles")
	assert(_next_accept_backoff(640) == 1000 and _next_accept_backoff(1000) == 1000, "capped at 1 s")
}

@test("http Server fills in Request.remote_addr")
bind test_http_server_remote_addr = fn(): {
	let srv = Server.new("127.0.0.1:0")
	let port = srv.listen() ?? -1
	if(port <= 0): func <-     // no loopback networking available here
	let conn = net.TcpStream.connect("127.0.0.1", port, 2000):
		default: func <-
	let sent = conn.send("GET /who HTTP/1.1\r\nHost: localhost\r\n\r\n") ?? 0
	assert(sent > 0, "request sent")
	let served = srv.serve_one(fn(req: Request, rw: &ResponseWriter): rw.write(req.remote_addr), 2000) ?? false
	assert(served, "one request served")
	let reply = conn.recv(4096, 2000) ?? ""
	let body_at = reply.index_of("\r\n\r\n") ?? -1
	assert(body_at >= 0, "response has a body")
	let body = reply[body_at + 4..]
	assert(body.starts_with("127.0.0.1:"), "remote_addr is the client's loopback address")
	let client_port = parse_int(body["127.0.0.1:".len()..]) ?? 0
	assert(client_port > 0 and client_port != port, "remote_addr carries the client's own port")
}

@test("http Headers: case-insensitive names, repeated fields, set, and remove")
bind test_http_headers_multi_value = fn(): {
	let h = Headers.new()
	h.add("Set-Cookie", "a=1")
	h.add("Content-Type", "text/plain")
	h.add("set-cookie", "b=2")
	assert(h.get("SET-COOKIE") == "a=1", "get returns the first value, any case")
	assert(join_strings(h.values("Set-Cookie"), "|") == "a=1|b=2", "values keeps every field in order")
	assert(h.len() == 3, "repeated names count separately")
	h.set("content-type", "text/html")
	assert(join_strings(h.values("Content-Type"), "|") == "text/html", "set replaces the value")
	assert(h.fields()[1].name == "Content-Type", "set keeps the original name and position")
	assert(h.remove("SET-cookie") == 2 and not h.has("set-cookie"), "remove drops every value")
	assert(header_name_eq("X-Request-Id", "x-request-ID") and not header_name_eq("x-content-length", "content-length"), "exact name comparison")

	let rw = ResponseWriter.new()
	rw.add_header("Set-Cookie", "session=xyz")
	rw.add_header("Set-Cookie", "theme=dark")
	rw.write("ok")
	let wire = rw.finish().format()
	let parsed = Response.parse(wire).unwrap()
	assert(join_strings(parsed.header_values("set-cookie"), "|") == "session=xyz|theme=dark", "both cookies survive the wire")
}

@test("http header parsing rejects invalid names and joins folded lines")
bind test_http_header_parsing_rules = fn(): {
	assert(Request.parse("GET / HTTP/1.1\r\nBad Name: x\r\n\r\n").is_err(), "space inside a name")
	assert(Request.parse("GET / HTTP/1.1\r\nHost : x\r\n\r\n").is_err(), "space before the colon")
	assert(Request.parse("GET / HTTP/1.1\r\nno-colon\r\n\r\n").is_err(), "line without a colon")
	let folded = Request.parse("GET / HTTP/1.1\r\nX-Long: one\r\n two\r\n\r\n").unwrap()
	assert(folded.header("x-long") == "one two", "obsolete folding joins with a space")
}

@test("http message reader frames by exact Content-Length, chunked bodies, and HEAD")
bind test_http_reader_framing = fn(): {
	let pair = net.socketpair().unwrap()
	let wire = "HTTP/1.1 200 OK\r\nX-Content-Length: 99\r\nContent-Length: 3\r\n\r\nabc"
	wire.push("HTTP/1.1 200 OK\r\nTransfer-Encoding: gzip, chunked\r\n\r\n4;ext=1\r\nWiki\r\n5\r\npedia\r\n0\r\nX-Trailer: done\r\n\r\n")
	wire.push("HTTP/1.1 200 OK\r\nContent-Length: 1000\r\n\r\n")
	wire.push("HTTP/1.1 204 No Content\r\nContent-Length: 7\r\n\r\n")
	let _ = pair.first.send(wire) ?? 0
	let reader = _MessageReader.plain(pair.second.raw_fd())

	let first = Response.parse(reader.read_message("GET", 2000).unwrap()).unwrap()
	assert(first.body == "abc", "X-Content-Length does not frame the body")

	let chunked = Response.parse(reader.read_message("GET", 2000).unwrap()).unwrap()
	assert(chunked.body == "Wikipedia", "chunked body decoded, extensions ignored")
	assert(chunked.header("x-trailer") == "done", "trailer becomes a header")
	assert(chunked.header("content-length") == "9" and not chunked.headers.has("transfer-encoding"), "re-framed")

	let head = Response.parse(reader.read_message("HEAD", 2000).unwrap()).unwrap()
	assert(head.body.is_empty() and head.header("content-length") == "1000", "HEAD response has no body")

	let no_content = Response.parse(reader.read_message("GET", 2000).unwrap()).unwrap()
	assert(no_content.status_code == 204 and no_content.body.is_empty(), "204 has no body")
	assert(reader.buf.is_empty(), "nothing left over")
}

@test("http message reader keeps pipelined requests buffered")
bind test_http_reader_pipelining = fn(): {
	let pair = net.socketpair().unwrap()
	let two = "POST /a HTTP/1.1\r\nContent-Length: 2\r\n\r\nhiGET /b HTTP/1.1\r\nHost: x\r\n\r\n"
	let _ = pair.first.send(two) ?? 0
	let reader = _MessageReader.plain(pair.second.raw_fd())
	let a = Request.parse(reader.read_message("", 2000).unwrap()).unwrap()
	let b = Request.parse(reader.read_message("", 2000).unwrap()).unwrap()
	assert(a.path == "/a" and a.body == "hi", "first request and its body")
	assert(b.path == "/b" and b.body.is_empty(), "second request read from the buffered remainder")

	let parsed = Response.parse("HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n3\r\nabc\r\n0\r\n\r\n").unwrap()
	assert(parsed.body == "abc", "Response.parse decodes chunked bodies too")
}

@test("http requests escape decoded paths on the wire")
bind test_http_request_path_escaping = fn(): {
	let req = Request.new("GET", "/files/a%20b%3F.txt", "")
	assert(req.path == "/files/a b?.txt", "path is decoded")
	assert(req.format().starts_with("GET /files/a%20b%3F.txt HTTP/1.1\r\n"), "request line is escaped")
}

@test("http URL references resolve against a base URL")
bind test_http_resolve_reference = fn(): {
	let base = parse_url("https://example.com:8443/docs/guide/intro?x=1").unwrap()
	assert(resolve_reference(base, "http://other.test/p") == "http://other.test/p", "absolute URL")
	assert(resolve_reference(base, "//cdn.test/a.js") == "https://cdn.test/a.js", "scheme-relative")
	assert(resolve_reference(base, "/login") == "https://example.com:8443/login", "absolute path")
	assert(resolve_reference(base, "setup") == "https://example.com:8443/docs/guide/setup", "relative path")
	assert(resolve_reference(base, "../api/./list") == "https://example.com:8443/docs/api/list", "dot segments")
	assert(resolve_reference(base, "?page=2") == "https://example.com:8443/docs/guide/intro?page=2", "query only")
	let a = parse_url("http://a.test/x").unwrap()
	assert(resolve_reference(a, "login?next=https://other.example") == "http://a.test/login?next=https://other.example", ":// in query")
	assert(resolve_reference(a, "page#ref=https://other.example") == "http://a.test/page#ref=https://other.example", ":// in fragment")
	assert(not _uses_tls(parse_url("http://host:443/").unwrap()), "http on port 443 stays plaintext")
	assert(_uses_tls(parse_url("https://host:8443/").unwrap()), "https on non-443 uses TLS")
}

bind _fake_transport = fn(c: &Client, r: Request) RequestResult: {
	let resp = match(r.path):
		when "/start": Response.new(302, "")
		when "/second": Response.new(301, "")
		when "/form": Response.new(303, "")
		when "/keep": Response.new(307, "")
		when "/loop": Response.new(302, "")
		default: Response.new(200, "${r.method} ${r.url} body=${r.body} auth=${r.header("authorization") ?? "-"}")
	match(r.path):
		when "/start": resp.set_header("Location", "/second")
		when "/second": resp.set_header("Location", "http://other.test/final")
		when "/form": resp.set_header("Location", "/done")
		when "/keep": resp.set_header("Location", "/kept")
		when "/loop": resp.set_header("Location", "/loop")
		default: {}
	!.value(resp)
}

@test("http Client follows redirects with the right method, body, and headers")
bind test_http_client_redirects = fn(): {
	let c = Client.new()
	let req = Request.new("GET", "http://example.com/start", "")
	req.set_header("Authorization", "Bearer secret")
	let final = c.do_with(req, _fake_transport): default panic
	assert(final.body == "GET http://other.test/final body= auth=-", "followed two hops; auth dropped across hosts")

	let same_host = Request.new("GET", "http://example.com/keep", "")
	same_host.set_header("Authorization", "Bearer secret")
	let kept_auth = c.do_with(same_host, _fake_transport): default panic
	assert(kept_auth.body.ends_with("auth=Bearer secret"), "auth kept on the same host")

	let post = c.do_with(Request.new("POST", "http://example.com/form", "a=1"), _fake_transport): default panic
	assert(post.body == "GET http://example.com/done body= auth=-", "303 becomes a bodiless GET")

	let keep = c.do_with(Request.new("POST", "http://example.com/keep", "a=1"), _fake_transport): default panic
	assert(keep.body == "POST http://example.com/kept body=a=1 auth=-", "307 repeats the method and body")

	let looped = false
	c.do_with(Request.new("GET", "http://example.com/loop", ""), _fake_transport):
		when err(e): looped = e.has_code("too_many_redirects")
		default panic
	assert(looped, "redirect loops stop")

	let manual = Client.new()
	manual.max_redirects = 0
	let first = manual.do_with(Request.new("GET", "http://example.com/start", ""), _fake_transport): default panic
	assert(first.status_code == 302 and first.header("location") == "/second", "max_redirects = 0 returns the redirect")
}

@test("http IPv6 hosts in URLs and canonical IPv6 formatting")
bind test_http_ipv6 = fn(): {
	let u = parse_url("http://[2001:db8::1]:8080/x?y=1").unwrap()
	assert(u.hostname == "2001:db8::1" and u.port == 8080, "bracketed host and port")
	assert(u.host == "[2001:db8::1]:8080", "host keeps brackets")
	assert(u.to_string() == "http://[2001:db8::1]:8080/x?y=1", "round-trips with brackets")
	let d = parse_url("https://[::1]/").unwrap()
	assert(d.hostname == "::1" and d.port == 443, "default port with an IPv6 host")
	assert(parse_url("http://[::1/").is_err(), "unterminated bracket is an error")
	assert(parse_url("http://[::1]x/").is_err(), "text after the bracket is an error")

	assert(net.format_ipv6([0, 0, 0, 0, 0, 0, 0, 1]) == "::1", "loopback")
	assert(net.format_ipv6([0, 0, 0, 0, 0, 0, 0, 0]) == "::", "unspecified")
	assert(net.format_ipv6([0x2001, 0xdb8, 0, 0, 0, 0, 0, 1]) == "2001:db8::1", "longest zero run")
	assert(net.format_ipv6([0x2001, 0xdb8, 0, 0, 1, 0, 0, 1]) == "2001:db8::1:0:0:1", "first of equal runs")
	assert(net.format_ipv6([1, 0, 2, 3, 4, 5, 6, 7]) == "1:0:2:3:4:5:6:7", "a single zero is not shortened")
	assert(net.format_ipv6([0, 0, 0, 0, 0, 0xffff, 0x7f00, 1]) == "::ffff:127.0.0.1", "IPv4-mapped")
}

comptime if(comp.TARGET.os == comp.TargetOs.darwin or comp.TARGET.os == comp.TargetOs.linux): {
	@test_only
	extern fork as _http_test_fork: fn() i32
	@test_only
	extern _exit as _http_test_exit: fn(code: i32)
	@test_only
	extern waitpid as _http_test_waitpid: fn(pid: i32, status: raw.Ptr[i32], options: i32) i32
}

// Runs a server in a child process and calls `use` with its port. The server takes one connection
// per entry of `conns`, answers that many requests on it, and closes it without warning.
@test_only
bind _with_keep_alive_server = fn(conns: [int], use: cl(int)):
	comptime if(comp.TARGET.os == comp.TargetOs.darwin or comp.TARGET.os == comp.TargetOs.linux): {
		let l = net.listen_tcp("127.0.0.1", 0): default: func <- // no loopback networking here
		let pid = unsafe _http_test_fork()
		if(pid == i32(0)): {
			for(c, answers in conns): {
				let conn = l.accept(5000): default: panic("the server got fewer connections than expected")
				let reader = _MessageReader.plain(conn.raw_fd())
				for(_ in 0..answers): {
					let req = reader.read_message("", 5000) ?? ""
					let body = "conn $c " + (req.split(" ").get(0) ?? "")
					let _ = conn.send("HTTP/1.1 200 OK\r\nContent-Length: ${body.len()}\r\n\r\n$body") ?? 0
				}
			}
			unsafe _http_test_exit(i32(0))
		}
		let port = l.port()
		l.close()
		use(port)
		let st = i32(0)
		let _ = unsafe _http_test_waitpid(pid, raw.addr_of(st), i32(0))
		assert(st == i32(0), "the server saw exactly the connections it expected")
	}

@test("http Client reuses one connection, and reconnects when the server closed it")
bind test_http_client_keep_alive = fn(): {
	_with_keep_alive_server([3], cl(port: int): {
		let c = Client.new()
		let url = "http://127.0.0.1:$port/"
		let r1 = c.get(url): default panic
		let r2 = c.post(url, "text/plain", "x"): default panic
		let r3 = c.get(url): default panic
		assert(r1.body == "conn 0 GET" and r2.body == "conn 0 POST" and r3.body == "conn 0 GET")
	})
	_with_keep_alive_server([1, 1], cl(port: int): {
		let c = Client.new()
		let url = "http://127.0.0.1:$port/"
		let r1 = c.get(url): default panic
		time.sleep_ms(50)
		let r2 = c.post(url, "text/plain", "x"): default panic
		assert(r1.body == "conn 0 GET" and r2.body == "conn 1 POST", "a closed connection is noticed before sending")
	})
	_with_keep_alive_server([1, 1], cl(port: int): {
		let c = Client.new()
		c.headers.set("Connection", "close")
		let url = "http://127.0.0.1:$port/"
		let r1 = c.get(url): default panic
		let r2 = c.get(url): default panic
		assert(r1.body == "conn 0 GET" and r2.body == "conn 1 GET", "Connection: close is respected")
	})
}

@test("http Server answers pipelined requests and HEAD over a real connection")
bind test_http_server_pipelining = fn(): {
	let srv = Server.new("127.0.0.1:0")
	let port = srv.listen() ?? -1
	if(port <= 0): func <-
	let conn = net.TcpStream.connect("127.0.0.1", port, 2000):
		default: func <-
	let reqs = "GET /one HTTP/1.1\r\nHost: x\r\n\r\nHEAD /two HTTP/1.1\r\nHost: x\r\n\r\nGET /three HTTP/1.1\r\nHost: x\r\n\r\n"
	let _ = conn.send(reqs) ?? 0
	let served = srv.serve_one(fn(req: Request, rw: &ResponseWriter): rw.write("path=${req.path}"), 2000) ?? false
	assert(served, "connection served")
	let reader = _MessageReader.plain(conn.raw_fd())
	let r1 = Response.parse(reader.read_message("GET", 2000).unwrap()).unwrap()
	let r2 = Response.parse(reader.read_message("HEAD", 2000).unwrap()).unwrap()
	let r3 = Response.parse(reader.read_message("GET", 2000).unwrap()).unwrap()
	assert(r1.body == "path=/one", "first pipelined response")
	assert(r2.body.is_empty() and r2.header("content-length") == "9", "HEAD response has headers only")
	assert(r3.body == "path=/three", "third pipelined response")
	assert(r3.header("connection") == "close", "the last response closes the connection")
}

@test("http Server reports IPv6 clients in remote_addr")
bind test_http_server_remote_addr_ipv6 = fn(): {
	let srv = Server.new("[::1]:0")
	let port = srv.listen() ?? -1
	if(port <= 0): func <-     // no IPv6 loopback available here
	let conn = net.TcpStream.connect("::1", port, 2000):
		default: func <-
	let _ = conn.send("GET / HTTP/1.1\r\nHost: x\r\n\r\n") ?? 0
	let _ = srv.serve_one(fn(req: Request, rw: &ResponseWriter): rw.write(req.remote_addr), 2000) ?? false
	let reader = _MessageReader.plain(conn.raw_fd())
	let resp = Response.parse(reader.read_message("GET", 2000).unwrap()).unwrap()
	assert(resp.body.starts_with("[::1]:"), "remote_addr is the bracketed IPv6 loopback")
}

@test("http incremental chunked streaming, repeated comma-split Content-Length, and size/overflow caps")
bind test_http_phase6_hardening = fn(): {
	// 1. Conflicting Content-Length vs agreeing comma-split repeated Content-Length.
	let pair = net.socketpair().unwrap()
	let reader = _MessageReader.plain(pair.second.raw_fd())
	let ok_msg = "POST /ok HTTP/1.1\r\nContent-Length: 5, 5\r\nContent-Length: 5\r\n\r\nhello"
	let _ = pair.first.send(ok_msg) ?? 0
	let parsed_ok = Request.parse(reader.read_message("", 2000).unwrap()).unwrap()
	assert(parsed_ok.body == "hello", "repeated comma-split agreeing Content-Length parses cleanly")

	let pair_bad = net.socketpair().unwrap()
	let reader_bad = _MessageReader.plain(pair_bad.second.raw_fd())
	let _ = pair_bad.first.send("POST /bad HTTP/1.1\r\nContent-Length: 5\r\nContent-Length: 5, 6\r\n\r\nhello") ?? 0
	assert(reader_bad.read_message("", 2000).is_err(), "conflicting comma-split Content-Length rejected")

	// 2. Integer overflow Content-Length rejected immediately instead of wrapping around.
	let pair_ovf = net.socketpair().unwrap()
	let reader_ovf = _MessageReader.plain(pair_ovf.second.raw_fd())
	let _ = pair_ovf.first.send("POST /ovf HTTP/1.1\r\nContent-Length: 9223372036854775807\r\n\r\nhi") ?? 0
	assert(reader_ovf.read_message("", 2000).is_err(), "INT64_MAX Content-Length rejected cleanly")

	// 3. Incremental multi-chunk streaming across separate socket sends with trailers.
	let pair_stream = net.socketpair().unwrap()
	let reader_stream = _MessageReader.plain(pair_stream.second.raw_fd())
	let _ = pair_stream.first.send("HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n5\r\nhello") ?? 0
	let _ = pair_stream.first.send("\r\n6\r\n world\r\n0\r\nX-Stream: ok\r\n\r\n") ?? 0
	let streamed = Response.parse(reader_stream.read_message("GET", 2000).unwrap()).unwrap()
	assert(streamed.body == "hello world", "incremental chunked body decoded cleanly")
	assert(streamed.header("x-stream") == "ok", "chunked trailer preserved")

	// 4. Oversized chunk size in Response.parse and _MessageReader.read_message rejected cleanly (overflow / _MAX_BODY_BYTES).
	assert(Response.parse("HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n7fffffffffffffff\r\nabc\r\n0\r\n\r\n").is_err(), "overflow chunk size rejected")
	assert(Response.parse("HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n8000000000000000\r\nabc\r\n0\r\n\r\n").is_err(), "uint64 sign-bit chunk size rejected")
	assert(Response.parse("HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\nffffffffffffffff\r\nabc\r\n0\r\n\r\n").is_err(), "all-ones chunk size rejected")
	assert(Response.parse("HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n+5\r\nhello\r\n0\r\n\r\n").is_err(), "signed chunk size rejected")
	assert(Response.parse("HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n0x5\r\nhello\r\n0\r\n\r\n").is_err(), "0x-prefixed chunk size rejected")

	let pair_chunk_ovf = net.socketpair().unwrap()
	let reader_chunk_ovf = _MessageReader.plain(pair_chunk_ovf.second.raw_fd())
	let _ = pair_chunk_ovf.first.send("HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n7fffffffffffffff\r\nabc\r\n0\r\n\r\n") ?? 0
	assert(reader_chunk_ovf.read_message("GET", 2000).is_err(), "reader INT64_MAX chunk size rejected cleanly")

	let pair_cl_u64 = net.socketpair().unwrap()
	let reader_cl_u64 = _MessageReader.plain(pair_cl_u64.second.raw_fd())
	let _ = pair_cl_u64.first.send("POST /ovf2 HTTP/1.1\r\nContent-Length: 9223372036854775808\r\n\r\nhi") ?? 0
	assert(reader_cl_u64.read_message("", 2000).is_err(), "reader >INT64_MAX Content-Length rejected cleanly")

	let pair_cl_sign = net.socketpair().unwrap()
	let reader_cl_sign = _MessageReader.plain(pair_cl_sign.second.raw_fd())
	let _ = pair_cl_sign.first.send("POST /sign HTTP/1.1\r\nContent-Length: +5\r\n\r\nhello") ?? 0
	assert(reader_cl_sign.read_message("", 2000).is_err(), "signed Content-Length rejected cleanly")

	// 5. Oversized header terminator missing (> 65536 bytes) rejected cleanly.
	let big = ""
	for(_ in 0..700): big.push("0123456789012345678901234567890123456789012345678901234567890123456789012345678901234567890123456789")
	assert(Request.parse("GET / HTTP/1.1\r\nX-Big: $big\r\n\r\n").is_err(), "oversized request headers rejected")
}

@test("http rejects malformed status codes and out-of-range URL ports and supports const pure helpers")
bind test_http_phase8_validation_and_const = fn(): {
	assert(Response.parse("HTTP/1.1 abc OK\r\n\r\n").is_err(), "M21 non-numeric status code rejected")
	assert(Response.parse("HTTP/1.1 99 Low\r\n\r\n").is_err(), "M21 <100 status code rejected")
	assert(Response.parse("HTTP/1.1 1000 High\r\n\r\n").is_err(), "M21 >999 status code rejected")
	assert(parse_url("http://example.com:abc/").is_err(), "M21 non-numeric port rejected")
	assert(parse_url("http://host:-1/").is_err(), "negative URL port rejected")
	assert(parse_url("http://example.com:0/").is_err(), "M21 port 0 rejected")
	assert(parse_url("http://example.com:70000/").is_err(), "M21 port >65535 rejected")
	assert(parse_url("http://[::1]:99999/").is_err(), "M21 IPv6 port >65535 rejected")
	let listen_is_err = fn(addr: string) bool: {
		let srv = Server.new(addr)
		let _ = srv.listen():
			when err(_): func <- true
			default: func <- false
		false
	}
	assert(listen_is_err("127.0.0.1:abc"), "Server.listen non-numeric port rejected")
	assert(listen_is_err("127.0.0.1:-1"), "Server.listen negative port rejected")
	assert(listen_is_err("127.0.0.1:70000"), "Server.listen >65535 port rejected")
	assert(listen_is_err("127.0.0.1:"), "Server.listen empty port rejected")
	assert(listen_is_err("[::1]:abc"), "Server.listen IPv6 non-numeric port rejected")
	assert(listen_is_err("[::1]:-1"), "Server.listen IPv6 negative port rejected")
	assert(listen_is_err("-1"), "Server.listen bare negative port rejected")
	const DEF_HTTPS = default_port("https")
	const ENCODED = url_encode("a b")
	const DECODED = url_decode("a+b%21")
	const HDR_EQ = header_name_eq("Content-Type", "content-type")
	const REDIR = is_redirect(302)
	assert(DEF_HTTPS == 443 and ENCODED == "a%20b" and DECODED == "a b!" and HDR_EQ and REDIR, "L12 const pure http helpers")
}

@test("http Server enforces write_timeout_ms on stalled client")
bind test_http_server_write_timeout = fn(): {
	let srv = Server.new("127.0.0.1:0")
	srv.write_timeout_ms = 50
	let port = srv.listen() ?? -1
	if(port <= 0): func <-     // no loopback networking available here
	let conn = net.TcpStream.connect("127.0.0.1", port, 2000):
		default: func <-
	let req_sent = conn.send("GET /large HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n") ?? 0
	assert(req_sent > 0, "request sent")

	// Do not read from `conn` so the 8 MiB response fills the loopback socket buffers and triggers write_timeout_ms.
	let t0 = time.now_nanos()
	let served = srv.serve_one(fn(req: Request, rw: &ResponseWriter): {
		let _ = req.method.len()
		let kb = ""
		for(_ in 0..16): kb.push("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
		let body = ""
		for(_ in 0..8192): body.push(kb)
		rw.write(body)
	}, 2000) ?? false
	let elapsed_ms = (time.now_nanos() - t0) / 1000000
	assert(served, "serve_one completed after write timeout")
	assert(elapsed_ms < 2500, "Server.write_timeout_ms bounded stalled response write (${elapsed_ms}ms)")
}

@test("http parsers return errors, never panic, on malformed input")
bind test_http_malformed_input_never_panics = fn(): {
	let bad = ""
	bad.push_byte(u8(255))
	bad.push_byte(u8(254))
	let urls = [
		"",
		"#",
		"://",
		"http://",
		"http://[",
		"http://[]",
		"http://[::1",
		"http://@",
		"http://:",
		"http://h:",
		"http://h:99999",
		"http://h:-1",
		"http://h:abc",
		"http://[::1]x",
		"http://[::1]:",
		"http://[::1]:0",
		"?",
		"?&&=&=x",
		"%",
		"%%",
		"%4",
		"%zz",
		"%ff%fe",
		"http://a@b@c/",
		"http://u:p:q@h/",
		"http://h?",
		"http://h#",
		"HTTP://H",
		"http://$bad/${bad}?$bad=$bad#$bad",
		"http://[$bad]:1",
		"/%c3",
		"http:///",
		"http://?",
		"http://#",
		"a://b://c",
	]
	for(u in urls): {
		let _ = parse_url(u).is_err()
		let _2 = url_decode(u)
		let _3 = url_path_decode(u)
		let _4 = url_encode(u)
	}
	let reqs = [
		"",
		"\r\n\r\n",
		"\n\n",
		" \r\n\r\n",
		"GET\r\n\r\n",
		"GET  HTTP/1.1\r\n\r\n",
		"GET / HTTP/1.1\r\n: v\r\n\r\n",
		"GET / HTTP/1.1\r\n \r\n\r\n",
		"GET / HTTP/1.1\r\n\tx\r\n\r\n",
		"GET http://[ HTTP/1.1\r\n\r\n",
		"\r\r\n\r\n",
		"\r\n\n",
		"$bad $bad $bad\r\n$bad: $bad\r\n\r\n$bad",
		"GET / HTTP/1.1\r\n\r",
		"GET / HTTP/1.1\r\nA:\r\n\r\n",
		"GET /\n\n",
	]
	for(r in reqs): {
		let _ = Request.parse(r).is_err()
		let _2 = Response.parse(r).is_err()
	}
	let heads = [
		"HTTP/1.1\r\n\r\n",
		"HTTP/1.1 abc\r\n\r\n",
		"HTTP/1.1 99999999999999999999999 X\r\n\r\n",
		"HTTP/1.1 -5 X\r\n\r\n",
		"HTTP/1.1  200\r\n\r\n",
	]
	for(h in heads): {
		let _ = Response.parse(h)
	}
	let chunks = [
		"",
		"zz\r\n",
		"\r\n",
		"5\r\nab",
		"5\r\nabcdeX",
		"3\r\nabc",
		"3\r\nabc\r",
		"ffffffffffffffff\r\n",
		"fffffffffffffffff\r\n",
		"7fffffffffffffff\r\nab\r\n",
		"0\r\n",
		"0\r\nX: y",
		"0\r\n:\r\n\r\n",
		"-1\r\n",
		";\r\n",
		"3;\r\nabc\r\n0\r\n\r\n",
		"3\nabc\n0\n\n",
		"3\r\nabc\r\r\n",
		"0\r\n$bad\r\n\r\n",
		"$bad\r\n",
	]
	for(c in chunks): {
		let _ = _scan_chunked(c)
		let _2 = Response.parse("HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n$c").is_err()
	}
	let base = parse_url("https://example.com/a/b?q=1").unwrap()
	let rel = parse_url("/").unwrap()
	let refs = [
		"",
		"#",
		"?",
		"//",
		"///",
		"..",
		"../../..",
		"a/../../b",
		"://x",
		"1http://x",
		"/..",
		"/../",
		"./",
		".",
		"?#",
		bad.copy(),
		"x?$bad#$bad",
	]
	for(r in refs): {
		let _ = resolve_reference(base, r)
		let _2 = resolve_reference(rel, r)
	}
	for(s in ["", " ", "HTTP/1.1", "HTTP/1.1 x", "HTTP/1.1 99999999999999999999999"]): {
		let _ = _status_of(s)
	}

	let wires = [
		"\r",
		"\r\n",
		"\n",
		"\r\r\n\r\n",
		"GET / HTTP/1.1\r\nContent-Length: x\r\n\r\n",
		"GET / HTTP/1.1\r\nContent-Length: 5, 6\r\n\r\n",
		"GET / HTTP/1.1\r\nContent-Length: -1\r\n\r\n",
		"GET / HTTP/1.1\r\nContent-Length: 99999999999999999999\r\n\r\n",
		"GET / HTTP/1.1\r\nContent-Length: ,\r\n\r\n",
		"GET / HTTP/1.1\r\nContent-Length:\r\n\r\n",
		"GET / HTTP/1.1\r\nContent-Length: 10\r\n\r\nabc",
		"GET / HTTP/1.1\r\nTransfer-Encoding: chunked\r\n\r\nzz\r\n",
		"GET / HTTP/1.1\r\nTransfer-Encoding: chunked\r\n\r\n5\r\nab",
		"GET / HTTP/1.1\r\nTransfer-Encoding: chunked\r\n\r\n3\r\nabcX",
		"GET / HTTP/1.1\r\nTransfer-Encoding: chunked\r\n\r\n0\r\nX: y",
		"GET / HTTP/1.1\r\nTransfer-Encoding: chunked\r\n\r\n3\r\nabc\r",
		"GET / HTTP/1.1\r\nTransfer-Encoding: chunked\r\n\r\n",
		"GET / HTTP/1.1\r\nTransfer-Encoding: ,\r\n\r\n",
		"GET / HTTP/1.1\r\nTransfer-Encoding:\r\n\r\n",
		"GET / HTTP/1.1\r\n",
		"$bad\r\n\r\n",
		"GET / HTTP/1.1\r\n bad\r\n\r\n",
	]
	for(method in ["", "GET", "HEAD"]):
		for(w in wires): {
			let pair = net.socketpair().unwrap()
			let _ = pair.first.send(w) ?? 0
			pair.first.close()
			let reader = _MessageReader.plain(pair.second.raw_fd())
			let _2 = reader.read_message(method, 500).is_err()
			let _3 = reader.read_message(method, 500).is_err()
		}
	for(w in [
		"HTTP/1.1\r\n\r\nbody",
		"HTTP/1.1 abc\r\n\r\nxyz",
		"X\r\n\r\n",
		"HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n1\r\n",
	]): {
		let pair = net.socketpair().unwrap()
		let _ = pair.first.send(w) ?? 0
		pair.first.close()
		let reader = _MessageReader.plain(pair.second.raw_fd())
		let _2 = reader.read_message("GET", 500).is_err()
	}

	// Spot-check that the clearly invalid inputs above are reported as errors.
	for(u in [
		"http://[",
		"http://[::1",
		"http://h:99999",
		"http://h:-1",
		"http://h:abc",
		"http://[::1]x",
		"http://[::1]:0",
	]): assert(parse_url(u).is_err(), "parse_url rejects $u")
	for(r in [
		"",
		"\r\n\r\n",
		"GET\r\n\r\n",
		"GET / HTTP/1.1\r\n: v\r\n\r\n",
		"GET / HTTP/1.1\r\n \r\n\r\n",
		"GET / HTTP/1.1\r\n\r",
	]): assert(Request.parse(r).is_err(), "Request.parse rejects")
	for(h in heads): assert(Response.parse(h).is_err(), "Response.parse rejects")
	for(c in [
		"zz\r\n",
		"-1\r\n",
		";\r\n",
		"fffffffffffffffff\r\n",
		"7fffffffffffffff\r\nab\r\n",
		"3\r\nabcX",
	]): assert(
		Response.parse("HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n$c").is_err(),
		"bad chunk",
	)
	for(w in [
		"GET / HTTP/1.1\r\nContent-Length: x\r\n\r\n",
		"GET / HTTP/1.1\r\nContent-Length: 5, 6\r\n\r\n",
		"GET / HTTP/1.1\r\nContent-Length: 99999999999999999999\r\n\r\n",
		"GET / HTTP/1.1\r\nContent-Length: 10\r\n\r\nabc",
		"GET / HTTP/1.1\r\nTransfer-Encoding: chunked\r\n\r\n5\r\nab",
		"GET / HTTP/1.1\r\n bad\r\n\r\n",
	]): {
		let pair = net.socketpair().unwrap()
		let _ = pair.first.send(w) ?? 0
		pair.first.close()
		let reader = _MessageReader.plain(pair.second.raw_fd())
		let got! = reader.read_message("", 500)
		assert(got!.is_err(), "read_message rejects")
	}
}

@test("http redirects drop credentials on a host change or an https-to-http downgrade")
bind test_http_redirect_credentials = fn(): {
	let u = fn(s: string) Url: parse_url(s): default panic
	assert(_redirect_keeps_credentials(u("https://a.test/x"), u("https://a.test/y")), "same https host keeps them")
	assert(_redirect_keeps_credentials(u("http://a.test/x"), u("https://a.test/y")), "an upgrade to https keeps them")
	assert(not _redirect_keeps_credentials(u("https://a.test/x"), u("http://a.test/y")), "a downgrade to http drops them")
	assert(not _redirect_keeps_credentials(u("https://a.test/x"), u("https://b.test/y")), "another host drops them")
}

@test("http Server.listen twice closes the first listener")
bind test_http_listen_twice_closes_old = fn(): {
	let srv = Server.new("127.0.0.1:0")
	let p1 = srv.listen() ?? -1
	if(p1 <= 0): func <- // no loopback networking available here
	let first_fd = srv.listener_fd
	let p2 = srv.listen() ?? -1
	assert(p2 > 0, "second listen succeeds")
	let refused = match(net.TcpStream.connect("127.0.0.1", p1, 500)):
		when value(_): false
		default: true
	assert(refused or p1 == p2, "the first listener no longer accepts")
	assert(srv.listener_fd >= 0, "listening on the new socket")
	let _ = first_fd
	srv.close()
}

@test("http Server answers malformed requests with 400 and keeps serving")
bind test_http_server_rejects_malformed = fn(): {
	let srv = Server.new("127.0.0.1:0")
	let port = srv.listen() ?? -1
	if(port <= 0): func <- // no loopback networking available here
	for(wire in [
		"garbage\r\n\r\n",
		"GET / HTTP/1.1\r\nContent-Length: x\r\n\r\n",
		"GET / HTTP/1.1\r\nBad Name: v\r\n\r\n",
		"POST / HTTP/1.1\r\nTransfer-Encoding: gzip\r\nContent-Length: 5\r\n\r\nhello",
		"POST / HTTP/1.1\r\nTransfer-Encoding: chunked\r\nContent-Length: 5\r\n\r\n5\r\nhello\r\n0\r\n\r\n",
	]): {
		let conn = net.TcpStream.connect("127.0.0.1", port, 2000):
			default: func <-
		let sent = conn.send(wire) ?? 0
		assert(sent > 0, "malformed request sent")
		let served = srv.serve_one(fn(req: Request, rw: &ResponseWriter): rw.write(req.path), 2000) ?? false
		let reply = conn.recv(4096, 2000) ?? ""
		assert(reply.starts_with("HTTP/1.1 400 "), "malformed request gets 400 Bad Request")
		let _ = served
	}
	let conn = net.TcpStream.connect("127.0.0.1", port, 2000):
		default: func <-
	let _ = conn.send("GET /ok HTTP/1.1\r\nHost: x\r\n\r\n") ?? 0
	let served = srv.serve_one(fn(req: Request, rw: &ResponseWriter): rw.write(req.path), 2000) ?? false
	assert(served, "server still serves after malformed requests")
	assert((conn.recv(4096, 2000) ?? "").ends_with("/ok"), "well-formed request answered")
}
