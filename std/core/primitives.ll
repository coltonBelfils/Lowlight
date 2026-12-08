// std/core/primitives — Core conversions, comparisons, string utilities, and parsers.
//
// Provides [`Printable`], [`Equatable`], and [`Comparable`] implementations on
// scalar primitives and [`string`], low-level C-string/raw-buffer helpers, numeric
// parsers ([`parse_int`], [`parse_float`]), and comparison helpers ([`min`], [`max`],
// [`abs`], [`clamp`]).

// -----------------------------------------------------------------------------
// Float & Number Formatting Helpers
// -----------------------------------------------------------------------------

const _float_bits = fn(v: float) u64: v.to_bits()

const _bits_to_float = fn(bits: u64) float:
	unsafe {
		let bp = addr_of(bits)
		let fp = ptr_cast[float](bp)
		*fp
	}

const _pow10_u64 = fn(exp: int) u64: {
	let res: u64 = u64(1)
	let i = 0
	for(i < exp): {
		res *= u64(10)
		i += 1
	}
	res
}

const _strip_trailing_frac_zeros = fn(s: string) string: {
	let has_dot = false
	let k = 0
	let slen = s.len()
	for(k < slen): {
		if(s.byte_at(k) == u8(46)): {
			has_dot = true
			for <-
		}
		k += 1
	}
	if(not has_dot): func <- s.copy()
	let end = slen
	for(end > 0 and s.byte_at(end - 1) == u8(48)): end -= 1
	if(end > 0 and s.byte_at(end - 1) == u8(46)): end -= 1
	let out = ""
	let i = 0
	for(i < end): {
		out.push_byte(s.byte_at(i))
		i += 1
	}
	out
}

const _append_zero_padded_u64 = fn(out: &string, val: u64, width: int): {
	let s = val.to_string()
	let pad = width - s.len()
	for(pad > 0): {
		out.push_byte(u8(48))
		pad -= 1
	}
	out.push(s)
}

const _append_exp_suffix = fn(out: &string, exp10: int):
	if(exp10 < 0): {
		out.push("e-")
		let ae = -exp10
		if(ae < 10): out.push_byte(u8(48))
		out.push(ae.to_string())
	} else: {
		out.push("e+")
		if(exp10 < 10): out.push_byte(u8(48))
		out.push(exp10.to_string())
	}

// Formats exact integer |v| >= 2^64 (IEEE-754 biased exponent >= 1087, < 0x7ff) via base-10^9 limbs.
const _format_large_float_int = fn(mant: u64, exp: u64) string: {
	let base = u64(1000000000)
	let m = u64(1) << u64(52) | mant
	let limbs: [u64] = []
	let lo = m % base
	let hi = m / base
	limbs.push(lo)
	if(hi > u64(0)): limbs.push(hi)
	let shift = int(exp) - 1075
	for(shift > 0): {
		let step = if(shift >= 29): 29 else: shift
		let mult = u64(1) << u64(step)
		let carry = u64(0)
		let i = 0
		let n = limbs.len()
		for(i < n): {
			let cur = limbs[i] * mult + carry
			limbs[i] = cur % base
			carry = cur / base
			i += 1
		}
		for(carry > u64(0)): {
			limbs.push(carry % base)
			carry /= base
		}
		shift -= step
	}
	let out = ""
	let idx = limbs.len() - 1
	out.push(limbs[idx].to_string())
	idx -= 1
	for(idx >= 0): {
		_append_zero_padded_u64(&out, limbs[idx], 9)
		idx -= 1
	}
	out
}

// Scales finite positive `abs_v` into `[1.0, 10.0)` using binary powers of 10, writing base-10 exponent to `exp_out`.
const _norm_f64_exp10 = fn(abs_v: float, exp_out: &int) float: {
	let norm = abs_v
	let e = 0
	if(norm >= 1.0e256): {
		norm /= 1.0e256
		e += 256
	}
	if(norm >= 1.0e128): {
		norm /= 1.0e128
		e += 128
	}
	if(norm >= 1.0e64): {
		norm /= 1.0e64
		e += 64
	}
	if(norm >= 1.0e32): {
		norm /= 1.0e32
		e += 32
	}
	if(norm >= 1.0e16): {
		norm /= 1.0e16
		e += 16
	}
	if(norm >= 1.0e8): {
		norm /= 1.0e8
		e += 8
	}
	if(norm >= 1.0e4): {
		norm /= 1.0e4
		e += 4
	}
	if(norm >= 1.0e2): {
		norm /= 1.0e2
		e += 2
	}
	if(norm >= 10.0): {
		norm /= 10.0
		e += 1
	}
	if(norm < 1.0e-255): {
		norm *= 1.0e256
		e -= 256
	}
	if(norm < 1.0e-127): {
		norm *= 1.0e128
		e -= 128
	}
	if(norm < 1.0e-63): {
		norm *= 1.0e64
		e -= 64
	}
	if(norm < 1.0e-31): {
		norm *= 1.0e32
		e -= 32
	}
	if(norm < 1.0e-15): {
		norm *= 1.0e16
		e -= 16
	}
	if(norm < 1.0e-7): {
		norm *= 1.0e8
		e -= 8
	}
	if(norm < 1.0e-3): {
		norm *= 1.0e4
		e -= 4
	}
	if(norm < 1.0e-1): {
		norm *= 1.0e2
		e -= 2
	}
	if(norm < 1.0): {
		norm *= 10.0
		e -= 1
	}
	if(norm >= 10.0): {
		norm /= 10.0
		e += 1
	}
	if(norm < 1.0): {
		norm *= 10.0
		e -= 1
	}
	exp_out = e
	norm
}

const _format_float_fixed = fn(v: float, prec: int) string: {
	let bits = _float_bits(v)
	let sign = bits >> 63 & u64(1)
	let exp = bits >> 52 & u64(0x7ff)
	let mant = bits & u64(0x000fffffffffffff)
	if(exp == u64(0x7ff)): {
		if(mant != u64(0)): func <- "nan"
		if(sign != u64(0)): func <- "-inf"
		func <- "inf"
	}
	let p = if(prec < 0): 0
	else if(prec > 1100): 1100
	else: prec
	let is_neg = sign != u64(0)
	let abs_v = if(is_neg): -v else: v
	let out = if(is_neg): "-" else: ""
	if(p > 15): {
		// Beyond 15 digits, the u64 fast path below would lose digits: expand exactly.
		out.push(_format_fixed_exact(mant, int(exp), p))
		func <- out
	}
	if(exp >= u64(1075)): {
		// |v| >= 2^52 is an exact integer with zero fractional part.
		if(exp < u64(1087)): out.push(u64(abs_v).to_string())
		else: out.push(_format_large_float_int(mant, exp))
		if(p > 0): {
			out.push_byte(u8(46)) // '.'
			let z = 0
			for(z < p): {
				out.push_byte(u8(48))
				z += 1
			}
		}
		func <- out
	}
	let scale = _pow10_u64(p)
	let ip = u64(abs_v)
	let rem = abs_v - float(ip)
	let scaled = rem * float(scale)
	let frac = u64(scaled)
	if(scaled - float(frac) >= 0.5): frac += u64(1)
	if(frac >= scale): {
		ip += u64(1)
		frac -= scale
	}
	out.push(ip.to_string())
	if(p > 0): {
		out.push_byte(u8(46)) // '.'
		_append_zero_padded_u64(&out, frac, p)
	}
	out
}

// Divides `a` by `d` (`0 < d < 2^32`) in place and returns the remainder.
const _bi_divmod_small = fn(a: &[u64], d: u64) u64: {
	let rem = u64(0)
	let i = a.len() - 1
	while(i >= 0): {
		let cur = (rem << u64(32)) | a[i]
		a[i] = cur / d
		rem = cur % d
		i -= 1
	}
	_bi_trim(&a)
	rem
}

// Reports whether bit `i` of `a` is set.
const _bi_bit = fn(a: [u64], i: int) bool: {
	if(i < 0 or i / 32 >= a.len()): func <- false
	((a[i / 32] >> u64(i % 32)) & u64(1)) == u64(1)
}

// Shifts `a` right by `bits`, rounding the discarded part half to even.
const _bi_shr_round_even = fn(a: &[u64], bits: int): {
	if(bits <= 0 or a.len() == 0): func <-
	let half = _bi_bit(a, bits - 1)
	let below = false
	for(i in 0..bits - 1): if(_bi_bit(a, i)): {
		below = true
		for <-
	}
	let word_shift = bits / 32
	let bit_shift = bits % 32
	let shifted: [u64] = []
	for(i in word_shift..a.len()): {
		let lo = a[i] >> u64(bit_shift)
		let hi = if(bit_shift == 0 or i + 1 >= a.len()): u64(0) else: (a[i + 1] << u64(32 - bit_shift)) & u64(0xFFFFFFFF)
		shifted.push(lo | hi)
	}
	_bi_trim(&shifted)
	let odd = shifted.len() > 0 and (shifted[0] & u64(1)) == u64(1)
	if(half and (below or odd)): _bi_mul_add_u64(&shifted, u64(1), u64(1))
	a = own shifted
}

// Formats `mant · 2^(exp_field - 1075)` (a finite, non-negative double's significand and
// biased exponent) with exactly `p` decimals, rounding half to even like C's `printf`.
// Every double is an exact binary fraction, so the digits are computed exactly with big
// integers: `round(mant · 5^p · 2^(e + p))`.
const _format_fixed_exact = fn(mant_bits: u64, exp_field: int, p: int) string: {
	let mant = if(exp_field == 0): mant_bits else: mant_bits | (u64(1) << u64(52))
	let e = if(exp_field == 0): -1074 else: exp_field - 1075
	let n = _bi_from_u64(mant)
	_bi_mul_pow5(&n, p)
	if(e + p >= 0): _bi_shl(&n, e + p) else: _bi_shr_round_even(&n, -(e + p))
	// Decimal digits, nine at a time.
	let groups: [u64] = []
	while(n.len() > 0): groups.push(_bi_divmod_small(&n, u64(1000000000)))
	let digits = ""
	for(i, g in groups): {
		let idx = groups.len() - 1 - i
		let chunk = groups[idx].to_string()
		if(i > 0): for(z in chunk.len()..9): digits.push_byte(u8(48))
		digits.push(chunk)
	}
	while(digits.len() < p + 1): digits = "0" + digits
	let int_len = digits.len() - p
	digits[..int_len] + "." + digits[int_len..]
}

const _format_exp_f64 = fn(v: float, prec: int) string: {
	let bits = _float_bits(v)
	let sign = bits >> 63 & u64(1)
	let exp = bits >> 52 & u64(0x7ff)
	let mant = bits & u64(0x000fffffffffffff)
	if(exp == u64(0x7ff)): {
		if(mant != u64(0)): func <- "nan"
		if(sign != u64(0)): func <- "-inf"
		func <- "inf"
	}
	let p = if(prec < 0): 6
	else if(prec > 15): 15
	else: prec
	let is_neg = sign != u64(0)
	let abs_v = if(is_neg): -v else: v
	let out = if(is_neg): "-" else: ""
	if(abs_v == 0.0): {
		out.push_byte(u8(48))
		if(p > 0): {
			out.push_byte(u8(46))
			let z = 0
			for(z < p): {
				out.push_byte(u8(48))
				z += 1
			}
		}
		out.push("e+00")
		func <- out
	}
	let exp10 = 0
	let norm = _norm_f64_exp10(abs_v, &exp10)
	let scale = _pow10_u64(p)
	let ip = u64(norm)
	let rem = norm - float(ip)
	let scaled = rem * float(scale)
	let frac = u64(scaled)
	if(scaled - float(frac) >= 0.5): frac += u64(1)
	if(frac >= scale): {
		ip += u64(1)
		frac -= scale
	}
	if(ip >= u64(10)): {
		ip = u64(1)
		frac = u64(0)
		exp10 += 1
	}
	out.push(ip.to_string())
	if(p > 0): {
		out.push_byte(u8(46))
		_append_zero_padded_u64(&out, frac, p)
	}
	_append_exp_suffix(&out, exp10)
	out
}

// Formats finite, zero, `inf`, `-inf`, and `nan` [`float`] values using fixed `prec`
// decimals when `prec >= 0`, or compact precision-6/scientific notation when `prec < 0`.
const format_float_prec = fn(v: float, prec: int) string: {
	let bits = _float_bits(v)
	let sign = bits >> 63 & u64(1)
	let exp = bits >> 52 & u64(0x7ff)
	let mant = bits & u64(0x000fffffffffffff)
	if(exp == u64(0x7ff)): {
		if(mant != u64(0)): func <- "nan"
		if(sign != u64(0)): func <- "-inf"
		func <- "inf"
	}
	if(prec >= 0): func <- _format_float_fixed(v, prec)
	let is_neg = sign != u64(0)
	if(v == 0.0):
		if(is_neg): func <- "-0" else: func <- "0"
	let abs_v = if(is_neg): -v else: v
	let exp10 = 0
	let norm = _norm_f64_exp10(abs_v, &exp10)
	let scale = u64(100000)
	let ip = u64(norm)
	let rem = norm - float(ip)
	let scaled = rem * float(scale)
	let frac = u64(scaled)
	if(scaled - float(frac) >= 0.5): frac += u64(1)
	if(frac >= scale): {
		ip += u64(1)
		frac -= scale
	}
	if(ip >= u64(10)): {
		ip = u64(1)
		frac = u64(0)
		exp10 += 1
	}
	if(exp10 < -4 or exp10 >= 6): {
		let m_raw = ""
		m_raw.push(ip.to_string())
		if(frac > u64(0)): {
			m_raw.push_byte(u8(46))
			_append_zero_padded_u64(&m_raw, frac, 5)
		}
		let m_str = _strip_trailing_frac_zeros(m_raw)
		let out = if(is_neg): "-" else: ""
		out.push(m_str)
		_append_exp_suffix(&out, exp10)
		func <- out
	}
	let frac_prec = 5 - exp10
	if(frac_prec <= 0): func <- _format_float_fixed(v, 0)
	_strip_trailing_frac_zeros(_format_float_fixed(v, frac_prec))
}

// Formats this [`float`] in scientific exponential notation (`e+NN`/`e-NN`) with `precision` fractional digits.
const float.to_exp = fn(self, precision: int) string: _format_exp_f64(self, precision)

// -----------------------------------------------------------------------------
// Low-Level String & Memory Operations
// -----------------------------------------------------------------------------

// Copies `len` bytes from raw pointer `data` into a new owned [`string`], returning `""` if null or `len <= 0`.
const str_from_raw = fn(data: ptr[u8], len: int) string: {
	if(len <= 0 or unsafe is_null(data)): func <- ""
	let out = ""
	out.push_bytes(data, len)
	out
}

// Computes the byte length of null-terminated C string `s`, or `0` if `s` is null.
const raw_strlen = fn(s: ptr[u8]) int: {
	if(unsafe is_null(s)): func <- 0
	let n = 0
	unsafe {
		for(*ptr_add(s, n) != u8(0)): n += 1
	}
	n
}

// Lexicographically compares the first `n` bytes at `a` and `b`, returning `-1`, `0`, or `1`.
const raw_memcmp = fn(a: ptr[u8], b: ptr[u8], n: int) i32: {
	let i = 0
	unsafe {
		for(i < n): {
			let ba = *ptr_add(a, i)
			let bb = *ptr_add(b, i)
			if(ba < bb): func <- i32(-1)
			if(ba > bb): func <- i32(1)
			i += 1
		}
	}
	i32(0)
}

// Converts null-terminated C string pointer `s` into a newly owned [`string`] (empty if null).
const str_from_cstr = fn(s: ptr[u8]) string: {
	if(unsafe is_null(s)): func <- ""
	let n = raw_strlen(s)
	str_from_raw(s, n)
}

// -----------------------------------------------------------------------------
// Core Math & File I/O Universe Primitives
// -----------------------------------------------------------------------------

const _core_sqrt = fn(x: float) float: {
	let inf = 1.0e308 * 10.0
	if(not (x == x)): func <- x
	if(x < 0.0): func <- inf - inf
	if(x == 0.0 or x == inf): func <- x
	let scale = 1.0
	let m = x
	for(m >= 4.0): {
		m *= 0.25
		scale *= 2.0
	}
	for(m < 0.25): {
		m *= 4.0
		scale *= 0.5
	}
	let g = 0.5 * (1.0 + m)
	let i = 0
	for(i < 8): {
		g = 0.5 * (g + m / g)
		i += 1
	}
	g * scale
}

// Deprecated: use `math.sqrt` (from `std/math`).
@deprecated("use math.sqrt")
const core_sqrt = fn(x: float) float: _core_sqrt(x)

// Formats a `@track_caller` source location (`file:line:col` or `file:line`) without fixed-size truncation.
@lang("format_loc")
const _format_loc = fn(file: string, line: int, col: int) string: {
	if(file.len() == 0): {
		if(col > 0): func <- "<unknown>:$line:$col"
		func <- "<unknown>:$line"
	}
	if(col > 0): "$file:$line:$col" else: "$file:$line"
}

comptime if(comp.TARGET.os == comp.TargetOs.darwin): {
	extern "fopen" as _core_fopen: fn(path: ptr[u8], mode: ptr[u8]) ptr[u8]
	extern "fclose" as _core_fclose: fn(fp: ptr[u8]) i32
	extern "fread" as _core_fread: fn(buf: ptr[u8], size: int, count: int, fp: ptr[u8]) int
	extern "fwrite" as _core_fwrite: fn(buf: ptr[u8], size: int, count: int, fp: ptr[u8]) int
	extern "ferror" as _core_ferror: fn(fp: ptr[u8]) i32
	extern "clearerr" as _core_clearerr: fn(fp: ptr[u8])
	extern "fileno" as _core_fileno: fn(fp: ptr[u8]) i32
	extern "__error" as _core_errno_ptr: fn() ptr[i32]
	extern ll_rt_fcntl as _core_fcntl: fn(fd: i32, cmd: i32, arg: i32) i32
}

bind _core_read_file = fn(path: string) ?string: {
	let path_z = path._nul_terminated()
	if(path.len() == 0 or path.contains_byte(u8(0))): func <- none
	comptime if(comp.TARGET.os == comp.TargetOs.linux): {
		let sys_openat = comptime if(comp.TARGET.arch == comp.TargetArch.arm64): 56 else comptime if(comp.TARGET.arch == comp.TargetArch.amd64): 257 else: comp.compile_error("std/core: unsupported Linux architecture for openat")
		let sys_read = comptime if(comp.TARGET.arch == comp.TargetArch.arm64): 63 else comptime if(comp.TARGET.arch == comp.TargetArch.amd64): 0 else: comp.compile_error("std/core: unsupported Linux architecture for read")
		let sys_close = comptime if(comp.TARGET.arch == comp.TargetArch.arm64): 57 else comptime if(comp.TARGET.arch == comp.TargetArch.amd64): 3 else: comp.compile_error("std/core: unsupported Linux architecture for close")
		unsafe {
			// O_RDONLY | O_CLOEXEC (524288)
			let fd = syscall(sys_openat, -100, int(ptr_addr(path_z.c_str())), 524288, 0, 0, 0)
			while(fd == -4): {
				fd = syscall(sys_openat, -100, int(ptr_addr(path_z.c_str())), 524288, 0, 0, 0)
			}
			if(fd < 0): func <- none
			let chunk_size = 8192
			let buf = alloc_raw[u8](chunk_size)
			let out = ""
			let failed = false
			for(true): {
				let n = syscall(sys_read, fd, int(ptr_addr(buf)), chunk_size, 0, 0, 0)
			while(n == -4): {
				n = syscall(sys_read, fd, int(ptr_addr(buf)), chunk_size, 0, 0, 0)
			}
				if(n == -4): next <-
				if(n == 0): for <-
				if(n < 0): {
					failed = true
					for <-
				}
				out.push_bytes(buf, n)
			}
			let close_rc = syscall(sys_close, fd, 0, 0, 0, 0, 0)
			free_raw(buf)
			if(failed or close_rc < 0): func <- none
			out
		}
	} else comptime if(comp.TARGET.os == comp.TargetOs.darwin): {
		unsafe {
			let fp = _core_fopen(path_z.c_str(), "rb".c_str())
			if(fp != null_ptr[u8]()): {
				let cfd = _core_fileno(fp)
				if(cfd >= i32(0)): {
					let _ = _core_fcntl(cfd, i32(2), i32(1))
				}
			}
			if(is_null(fp)): func <- none
			let chunk_size = 8192
			let buf = alloc_raw[u8](chunk_size)
			let out = ""
			for(true): {
				let n = _core_fread(buf, 1, chunk_size, fp)
				if(n <= 0): for <-
				out.push_bytes(buf, n)
			}
			let had_err = _core_ferror(fp) != i32(0)
			let close_rc = _core_fclose(fp)
			free_raw(buf)
			if(had_err or close_rc != i32(0)): func <- none
			out
		}
	} else: {
		let _ = path.len()
		none
	}
}

// Deprecated: use `std/fs` (`fs.read_file`).
@deprecated("use std/fs")
bind core_read_file = fn(path: string) ?string: _core_read_file(path)

bind _core_write_file = fn(path: string, content: string) bool: {
	let path_z = path._nul_terminated()
	if(path.len() == 0 or path.contains_byte(u8(0))): func <- false
	comptime if(comp.TARGET.os == comp.TargetOs.linux): {
		let sys_openat = comptime if(comp.TARGET.arch == comp.TargetArch.arm64): 56 else comptime if(comp.TARGET.arch == comp.TargetArch.amd64): 257 else: comp.compile_error("std/core: unsupported Linux architecture for openat")
		let sys_write = comptime if(comp.TARGET.arch == comp.TargetArch.arm64): 64 else comptime if(comp.TARGET.arch == comp.TargetArch.amd64): 1 else: comp.compile_error("std/core: unsupported Linux architecture for write")
		let sys_close = comptime if(comp.TARGET.arch == comp.TargetArch.arm64): 57 else comptime if(comp.TARGET.arch == comp.TargetArch.amd64): 3 else: comp.compile_error("std/core: unsupported Linux architecture for close")
		unsafe {
			// O_WRONLY | O_CREAT | O_TRUNC | O_CLOEXEC (577 | 524288 = 524865)
			let fd = syscall(sys_openat, -100, int(ptr_addr(path_z.c_str())), 524865, 420, 0, 0)
			while(fd == -4): {
				fd = syscall(sys_openat, -100, int(ptr_addr(path_z.c_str())), 524865, 420, 0, 0)
			}
			if(fd < 0): func <- false
			let total = content.len()
			let p = content.c_str()
			let off = 0
			let ok = true
			for(off < total): {
				let n = syscall(sys_write, fd, int(ptr_addr(ptr_add(p, off))), total - off, 0, 0, 0)
				while(n == -4): {
					n = syscall(sys_write, fd, int(ptr_addr(ptr_add(p, off))), total - off, 0, 0, 0)
				}
				if(n == -4): next <-
				if(n <= 0): {
					ok = false
					for <-
				}
				off += n
			}
			let close_rc = syscall(sys_close, fd, 0, 0, 0, 0, 0)
			ok and close_rc == 0
		}
	} else comptime if(comp.TARGET.os == comp.TargetOs.darwin): {
		unsafe {
			let fp = _core_fopen(path_z.c_str(), "wb".c_str())
			if(fp != null_ptr[u8]()): {
				let cfd = _core_fileno(fp)
				if(cfd >= i32(0)): {
					let _ = _core_fcntl(cfd, i32(2), i32(1))
				}
			}
			if(is_null(fp)): func <- false
			let n = content.len()
			let wr = if(n > 0): _core_fwrite(content.c_str(), 1, n, fp) else: 0
			let rc = _core_fclose(fp)
			wr == n and rc == i32(0)
		}
	} else: {
		let _ = path.len()
		let _ = content.len()
		false
	}
}

// Deprecated: use `std/fs` (`fs.write_file`).
@deprecated("use std/fs")
bind core_write_file = fn(path: string, content: string) bool: _core_write_file(path, content)

// Returns the process command-line arguments (`argv`) as a list of owned strings.
bind core_cli_args = fn() [string]: {
	let count = unsafe sys_argc()
	let out: [string] = []
	let i = 0
	for(i < count): {
		let raw = unsafe sys_argv(i)
		out.push(str_from_cstr(raw))
		i += 1
	}
	out
}

// -----------------------------------------------------------------------------
// Primitive String Conversions (Printable Implementations)
// -----------------------------------------------------------------------------

// Converts an integer to its decimal string representation in 100% pure Lowlight.
const int.to_string = fn(self) string: {
	if(self == 0): func <- "0"
	if(self == -9223372036854775807 - 1): func <- "-9223372036854775808"
	let is_neg = self < 0
	let n = if(is_neg): -self else: self
	let reversed = ""
	for(n > 0): {
		let digit = n % 10
		let b = u8(48 + digit)
		reversed.push_byte(b)
		n /= 10
	}
	let out = if(is_neg): "-" else: ""
	let i = reversed.len() - 1
	for(i >= 0): {
		out.push_byte(reversed.byte_at(i))
		i -= 1
	}
	out
}

// Converts a boolean to "true" or "false".
const bool.to_string = fn(self) string:
	if(self): "true" else: "false"

// String itself satisfies Printable by returning a copy of itself.
const string.to_string = fn(self) string: self.copy()

// Converts a unicode character code point into a single-character string.
const char.to_string = fn(self) string: {
	let s = ""
	s.push_char(self)
	s
}

// Converts a 64-bit floating point number to its standard decimal string representation.
const float.to_string = fn(self) string: format_float_prec(self, -1)

// Converts `self` to its decimal string representation.
const f32.to_string = fn(self) string: format_float_prec(float(self), -1)

// -----------------------------------------------------------------------------
// Fixed-Width Integer String Conversions
// -----------------------------------------------------------------------------

// Converts this unsigned 8-bit integer to its decimal string representation.
const u8.to_string = fn(self) string: int(self).to_string()

// Converts this unsigned 16-bit integer to its decimal string representation.
const u16.to_string = fn(self) string: int(self).to_string()

// Converts this unsigned 32-bit integer to its decimal string representation.
const u32.to_string = fn(self) string: int(self).to_string()

// Converts this unsigned 64-bit integer to its decimal string representation.
const u64.to_string = fn(self) string: {
	if(self == 0): func <- "0"
	let n = self
	let reversed = ""
	for(n > 0): {
		let digit = n % 10
		let b = u8(48 + digit)
		reversed.push_byte(b)
		n /= 10
	}
	let out = ""
	let i = reversed.len() - 1
	for(i >= 0): {
		out.push_byte(reversed.byte_at(i))
		i -= 1
	}
	out
}

// Converts this signed 8-bit integer to its decimal string representation.
const i8.to_string = fn(self) string: int(self).to_string()

// Converts this signed 16-bit integer to its decimal string representation.
const i16.to_string = fn(self) string: int(self).to_string()

// Converts this signed 32-bit integer to its decimal string representation.
const i32.to_string = fn(self) string: int(self).to_string()

// -----------------------------------------------------------------------------
// Addable & AddAssignable Implementations on Primitives
// -----------------------------------------------------------------------------
//
// `+` and `+=` on numbers are built-in machine operations, so the bodies below use them
// directly. These methods exist so numbers satisfy [`Addable`] and [`AddAssignable`] in generic
// code (`bind sum[T: Addable] = ...`) and can be called by name.

// Returns `self + other` (satisfies [`Addable`]).
const int.add = fn(self, other: int) int: self + other

// Adds `other` to `self` in place (satisfies [`AddAssignable`]).
const int.add_assign = fn(&self, other: int): {
	self += other
}

// Returns `self + other` (satisfies [`Addable`]).
const i32.add = fn(self, other: i32) i32: self + other

// Adds `other` to `self` in place (satisfies [`AddAssignable`]).
const i32.add_assign = fn(&self, other: i32): {
	self += other
}

// Returns `self + other` (satisfies [`Addable`]).
const i16.add = fn(self, other: i16) i16: self + other

// Adds `other` to `self` in place (satisfies [`AddAssignable`]).
const i16.add_assign = fn(&self, other: i16): {
	self += other
}

// Returns `self + other` (satisfies [`Addable`]).
const i8.add = fn(self, other: i8) i8: self + other

// Adds `other` to `self` in place (satisfies [`AddAssignable`]).
const i8.add_assign = fn(&self, other: i8): {
	self += other
}

// Returns `self + other` (satisfies [`Addable`]).
const u64.add = fn(self, other: u64) u64: self + other

// Adds `other` to `self` in place (satisfies [`AddAssignable`]).
const u64.add_assign = fn(&self, other: u64): {
	self += other
}

// Returns `self + other` (satisfies [`Addable`]).
const u32.add = fn(self, other: u32) u32: self + other

// Adds `other` to `self` in place (satisfies [`AddAssignable`]).
const u32.add_assign = fn(&self, other: u32): {
	self += other
}

// Returns `self + other` (satisfies [`Addable`]).
const u16.add = fn(self, other: u16) u16: self + other

// Adds `other` to `self` in place (satisfies [`AddAssignable`]).
const u16.add_assign = fn(&self, other: u16): {
	self += other
}

// Returns `self + other` (satisfies [`Addable`]).
const u8.add = fn(self, other: u8) u8: self + other

// Adds `other` to `self` in place (satisfies [`AddAssignable`]).
const u8.add_assign = fn(&self, other: u8): {
	self += other
}

// Returns `self + other` (satisfies [`Addable`]).
const float.add = fn(self, other: float) float: self + other

// Adds `other` to `self` in place (satisfies [`AddAssignable`]).
const float.add_assign = fn(&self, other: float): {
	self += other
}

// Returns `self + other` (satisfies [`Addable`]).
const f32.add = fn(self, other: f32) f32: self + other

// Adds `other` to `self` in place (satisfies [`AddAssignable`]).
const f32.add_assign = fn(&self, other: f32): {
	self += other
}

// -----------------------------------------------------------------------------
// Equatable & Comparable Implementations on Primitives
// -----------------------------------------------------------------------------

// Reports structural equality between two booleans (`self == other`).
const bool.eq = fn(self, other: bool) bool: self == other

// Reports equality between two [`int`] values (`self == other`).
const int.eq = fn(self, other: int) bool: self == other

// Compares two [`int`] values, returning `-1`, `0`, or `1`.
const int.cmp = fn(self, other: int) int:
	if(self < other): -1
	else if(self > other): 1
	else: 0

// Reports equality between two [`char`] values (`self == other`).
const char.eq = fn(self, other: char) bool: self == other

// Compares two Unicode scalar [`char`] codepoints, returning `-1`, `0`, or `1`.
const char.cmp = fn(self, other: char) int:
	if(self < other): -1
	else if(self > other): 1
	else: 0

// Reports equality between two [`float`] values (`self == other`).
const float.eq = fn(self, other: float) bool: self == other

// Compares two [`float`] values, returning `-1`, `0`, or `1`.
const float.cmp = fn(self, other: float) int:
	if(self < other): -1
	else if(self > other): 1
	else: 0

// Reports equality between two [`f32`] values (`self == other`).
const f32.eq = fn(self, other: f32) bool: self == other

// Compares two [`f32`] values, returning `-1`, `0`, or `1`.
const f32.cmp = fn(self, other: f32) int:
	if(self < other): -1
	else if(self > other): 1
	else: 0

// Reports equality between two [`u8`] values.
const u8.eq = fn(self, other: u8) bool: self == other

// Compares two [`u8`] values, returning `-1`, `0`, or `1`.
const u8.cmp = fn(self, other: u8) int:
	if(self < other): -1
	else if(self > other): 1
	else: 0

// Reports equality between two [`u16`] values.
const u16.eq = fn(self, other: u16) bool: self == other

// Compares two [`u16`] values, returning `-1`, `0`, or `1`.
const u16.cmp = fn(self, other: u16) int:
	if(self < other): -1
	else if(self > other): 1
	else: 0

// Reports equality between two [`u32`] values.
const u32.eq = fn(self, other: u32) bool: self == other

// Compares two [`u32`] values, returning `-1`, `0`, or `1`.
const u32.cmp = fn(self, other: u32) int:
	if(self < other): -1
	else if(self > other): 1
	else: 0

// Reports equality between two [`u64`] values.
const u64.eq = fn(self, other: u64) bool: self == other

// Compares two [`u64`] values, returning `-1`, `0`, or `1`.
const u64.cmp = fn(self, other: u64) int:
	if(self < other): -1
	else if(self > other): 1
	else: 0

// Reports equality between two [`i8`] values.
const i8.eq = fn(self, other: i8) bool: self == other

// Compares two [`i8`] values, returning `-1`, `0`, or `1`.
const i8.cmp = fn(self, other: i8) int:
	if(self < other): -1
	else if(self > other): 1
	else: 0

// Reports equality between two [`i16`] values.
const i16.eq = fn(self, other: i16) bool: self == other

// Compares two [`i16`] values, returning `-1`, `0`, or `1`.
const i16.cmp = fn(self, other: i16) int:
	if(self < other): -1
	else if(self > other): 1
	else: 0

// Reports equality between two [`i32`] values.
const i32.eq = fn(self, other: i32) bool: self == other

// Compares two [`i32`] values, returning `-1`, `0`, or `1`.
const i32.cmp = fn(self, other: i32) int:
	if(self < other): -1
	else if(self > other): 1
	else: 0

// Reports byte-for-byte equality between `self` and `other`.
const string.eq = fn(self, other: string) bool: {
	let n = self.len()
	if(n != other.len()): func <- false
	let i = 0
	for(i < n): {
		if(self.byte_at(i) != other.byte_at(i)): func <- false
		i += 1
	}
	true
}

// Performs unsigned byte lexicographical comparison against `other`, returning `-1`, `0`, or `1`.
const string.cmp = fn(self, other: string) int: {
	let n1 = self.len()
	let n2 = other.len()
	let min_n = if(n1 < n2): n1 else: n2
	let i = 0
	for(i < min_n): {
		let b1 = self.byte_at(i)
		let b2 = other.byte_at(i)
		if(b1 < b2): func <- -1
		if(b1 > b2): func <- 1
		i += 1
	}
	if(n1 < n2): -1
	else if(n1 > n2): 1
	else: 0
}

// -----------------------------------------------------------------------------
// Core Character & String Methods and Parsers
// -----------------------------------------------------------------------------

// Reports whether the character is an ASCII decimal digit (`'0'..'9'`).
const char.is_digit = fn(self) bool: self >= '0' and self <= '9'

// Reports whether the character is an ASCII alphabetic letter (`'a'..'z'` or `'A'..'Z'`).
const char.is_alpha = fn(self) bool: (self >= 'a' and self <= 'z') or (self >= 'A' and self <= 'Z')

// Reports whether the character is an ASCII letter or decimal digit.
const char.is_alnum = fn(self) bool: self.is_alpha() or self.is_digit()

// Reports whether the character is ASCII whitespace (space, `\t`, `\n`, `\r`, vertical tab, or form feed).
const char.is_whitespace = fn(self) bool:
	self == ' ' or self == '\t' or self == '\n' or self == '\r' or int(self) == 11 or int(self) == 12

// Returns the Unicode scalar codepoint of `self` as an [`int`].
const char.to_int = fn(self) int: int(self)

// Reports whether the string contains zero bytes.
const string.is_empty = fn(self) bool: self.len() == 0

// -----------------------------------------------------------------------------
// String Buffer Methods
// -----------------------------------------------------------------------------
//
// A `string` is a `{ data, len, cap }` buffer, laid out like [`List`]. `cap == 0` marks a
// borrowed view (a literal or slice) that owns nothing; `cap > 0` owns `cap` bytes, which always
// include a NUL after the last byte so `c_str()` can hand the buffer to C. The methods below
// work on that layout directly, the same way `List` does.

// The in-memory layout of a `string`.
define _StringRaw struct [
	data: ptr[u8],
	len: int,
	cap: int,
]

// Returns `s` with room for at least `needed` bytes (NUL included), doubling its capacity, and
// with a borrowed view turned into an owned copy. Kept out of the methods so their common
// no-growth path stays small enough to inline. It takes and returns the string by value rather
// than through a pointer so the string never has its address taken, which lets the optimizer
// keep a local string's fields in registers.
const _string_grow = fn(s: _StringRaw, needed: int) _StringRaw: unsafe {
	let ncap = if(s.cap > 0): s.cap else: 16
	while(ncap < needed): {
		if(ncap >= 4611686018427387904): ncap = needed else: ncap *= 2
	}
	if(s.cap > 0): func <- _StringRaw[data: realloc_raw(s.data, ncap), len: s.len, cap: ncap]
	let buf = alloc_uninit[u8](ncap)
	if(s.len > 0): copy_bytes(buf, s.data, s.len)
	ptr_write(ptr_add(buf, s.len), u8(0))
	_StringRaw[data: buf, len: s.len, cap: ncap]
}

// Appends `suffix` in place.
//
// Appending grows the buffer by doubling, so building a string with repeated `push` calls takes
// time proportional to its final length.
const string.push = fn(&self, suffix: string): unsafe {
	let n = suffix.len()
	if(n == 0): func <-
	let r = ptr_cast[_StringRaw](addr_of(self))
	let src = (*ptr_cast[_StringRaw](addr_of(suffix))).data
	let len = (*r).len
	if((*r).cap < len + n + 1): *r = _string_push_grow(*r, src, n)
	else: copy_bytes(ptr_add((*r).data, len), src, n)
	(*r).len = len + n
	ptr_write(ptr_add((*r).data, len + n), u8(0))
}

// The slow path of `string.push`: returns `s` grown, with `n` bytes from `src` copied after its
// text. `len` is left for the caller to update. `src` may point into the buffer being grown
// (`s.push(s)`, or a slice of `s`), so such bytes are copied out before the buffer moves.
const _string_push_grow = fn(s: _StringRaw, src: ptr[u8], n: int) _StringRaw: unsafe {
	let start = ptr_addr(s.data)
	let at = ptr_addr(src)
	if(s.cap > 0 and at >= start and at < start + u64(s.cap)): {
		let tmp = alloc_uninit[u8](n)
		copy_bytes(tmp, src, n)
		let g = _string_grow(s, s.len + n + 1)
		copy_bytes(ptr_add(g.data, s.len), tmp, n)
		free_raw(tmp)
		func <- g
	}
	let g = _string_grow(s, s.len + n + 1)
	copy_bytes(ptr_add(g.data, s.len), src, n)
	g
}

// Appends one raw byte in place.
const string.push_byte = fn(&self, b: u8): unsafe {
	let r = ptr_cast[_StringRaw](addr_of(self))
	let len = (*r).len
	if((*r).cap < len + 2): *r = _string_grow(*r, len + 2)
	let data = (*r).data
	ptr_write(ptr_add(data, len), b)
	ptr_write(ptr_add(data, len + 1), u8(0))
	(*r).len = len + 1
}

// Appends `count` raw bytes read from `bytes`.
//
// # Panics
// If the new length would not fit in an `int`.
const string.push_bytes = fn(&self, bytes: ptr[u8], count: int): unsafe {
	if(count <= 0): func <-
	let r = ptr_cast[_StringRaw](addr_of(self))
	let len = (*r).len
	if(count > 9223372036854775806 - len): panic("string length overflow")
	if((*r).cap < len + count + 1): *r = _string_push_grow(*r, bytes, count)
	else: copy_bytes(ptr_add((*r).data, len), bytes, count)
	(*r).len = len + count
	ptr_write(ptr_add((*r).data, len + count), u8(0))
}

// Appends `ch`, encoded as UTF-8 (one to four bytes).
const string.push_char = fn(&self, ch: char): unsafe {
	let c = int(ch)
	if(c < 0x80): {
		self.push_byte(u8(c))
		func <-
	}
	// One capacity check for the whole sequence keeps this small enough to inline.
	let r = ptr_cast[_StringRaw](addr_of(self))
	let len = (*r).len
	let n = if(c < 0x800): 2 else if(c < 0x10000): 3 else: 4
	if((*r).cap < len + n + 1): *r = _string_grow(*r, len + n + 1)
	let d = ptr_add((*r).data, len)
	if(n == 2): ptr_write(d, u8(0xC0 | (c >> 6)))
	else if(n == 3): {
		ptr_write(d, u8(0xE0 | (c >> 12)))
		ptr_write(ptr_add(d, 1), u8(0x80 | ((c >> 6) & 0x3F)))
	} else: {
		ptr_write(d, u8(0xF0 | (c >> 18)))
		ptr_write(ptr_add(d, 1), u8(0x80 | ((c >> 12) & 0x3F)))
		ptr_write(ptr_add(d, 2), u8(0x80 | ((c >> 6) & 0x3F)))
	}
	ptr_write(ptr_add(d, n - 1), u8(0x80 | (c & 0x3F)))
	ptr_write(ptr_add(d, n), u8(0))
	(*r).len = len + n
}

// Removes all text, keeping the allocated capacity for reuse.
const string.clear = fn(&self): unsafe {
	let r = ptr_cast[_StringRaw](addr_of(self))
	if((*r).cap > 0): {
		(*r).len = 0
		ptr_write((*r).data, u8(0))
	} else: {
		// A borrowed view owns nothing: just become the empty literal.
		let empty = ""
		(*r).data = (*ptr_cast[_StringRaw](addr_of(empty))).data
		(*r).len = 0
	}
}

// Makes room for at least `additional` more bytes, so appending that many does not reallocate.
// Also turns a borrowed literal or view into an owned buffer.
//
// # Panics
// If the needed capacity would not fit in an `int`.
const string.reserve = fn(&self, additional: int): unsafe {
	let r = ptr_cast[_StringRaw](addr_of(self))
	let extra = if(additional > 0): additional else: 0
	if(extra > 9223372036854775806 - (*r).len): panic("string capacity overflow")
	let needed = (*r).len + extra + 1
	if((*r).cap < needed): *r = _string_grow(*r, needed)
}

// Returns how many bytes the string can hold without reallocating: `0` for literals and views,
// which own no buffer.
const string.cap = fn(self) int: unsafe {
	let c = (*ptr_cast[_StringRaw](addr_of(self))).cap
	if(c > 0): c - 1 else: 0
}

// Creates an empty string with room for at least `capacity` bytes before it reallocates.
const string.with_capacity = fn(capacity: int) string: {
	let s = ""
	s.reserve(capacity)
	s
}

// Returns an owned copy of the string (satisfies [`Copyable`]). Copying a literal or view gives
// an owned buffer; copying an empty string gives the empty literal, which allocates nothing.
@inline
const string.copy = fn(self) string: unsafe {
	let r = *ptr_cast[_StringRaw](addr_of(self))
	if(r.len <= 0): func <- ""
	let buf = alloc_uninit[u8](r.len + 1)
	copy_bytes(buf, r.data, r.len)
	ptr_write(ptr_add(buf, r.len), u8(0))
	let out = _StringRaw[data: buf, len: r.len, cap: r.len + 1]
	ptr_read(ptr_cast[string](addr_of(out)))
}

// Returns a new string holding `self` followed by `other` (`a + b`, satisfies [`Addable`]).
@inline
const string.add = fn(self, other: string) string: unsafe {
	let a = *ptr_cast[_StringRaw](addr_of(self))
	let b = *ptr_cast[_StringRaw](addr_of(other))
	let total = a.len + b.len
	if(total == 0): func <- ""
	let buf = alloc_uninit[u8](total + 1)
	if(a.len > 0): copy_bytes(buf, a.data, a.len)
	if(b.len > 0): copy_bytes(ptr_add(buf, a.len), b.data, b.len)
	ptr_write(ptr_add(buf, total), u8(0))
	let out = _StringRaw[data: buf, len: total, cap: total + 1]
	ptr_read(ptr_cast[string](addr_of(out)))
}

// Appends `other` in place (`a += b`, satisfies [`AddAssignable`]).
@inline
const string.add_assign = fn(&self, other: string): self.push(other)

// Returns bytes `lo` up to `hi` of the string as a borrowed view that owns nothing. The compiler
// lowers `s[lo..hi]` to this when the slice is only borrowed, and to [`string._slice`] otherwise.
@inline
@track_caller
const string._slice_view = fn(self, lo: int, hi: int) string: unsafe {
	let r = *ptr_cast[_StringRaw](addr_of(self))
	if(lo < 0 or hi < lo or hi > r.len): panic("string slice bounds out of range")
	let data = if(lo == 0): r.data else: ptr_add(r.data, lo)
	let out = _StringRaw[data: data, len: hi - lo, cap: 0]
	ptr_read(ptr_cast[string](addr_of(out)))
}

// Returns an owned copy of bytes `lo` up to `hi` of the string.
@inline
@track_caller
const string._slice = fn(self, lo: int, hi: int) string: unsafe {
	let r = *ptr_cast[_StringRaw](addr_of(self))
	if(lo < 0 or hi < lo or hi > r.len): panic("string slice bounds out of range")
	let n = hi - lo
	if(n == 0): func <- ""
	let buf = alloc_uninit[u8](n + 1)
	copy_bytes(buf, ptr_add(r.data, lo), n)
	ptr_write(ptr_add(buf, n), u8(0))
	let out = _StringRaw[data: buf, len: n, cap: n + 1]
	ptr_read(ptr_cast[string](addr_of(out)))
}

// Returns the string with a NUL byte right after its last byte, so `c_str()` of the result can
// go to C as a path or name: a borrowed view of the same bytes when a NUL is already there (owned
// strings and literals always have one), else an owned copy. A borrowed slice `s[lo..hi]` usually
// needs the copy, since the byte after it is the rest of `s`. Keep the result alive while C uses
// the pointer.
const string._nul_terminated = fn(self) string: unsafe {
	let r = *ptr_cast[_StringRaw](addr_of(self))
	if(r.len == 0): func <- ""
	if(r.cap > 0 or ptr_read(ptr_add(r.data, r.len)) == u8(0)): {
		let out = _StringRaw[data: r.data, len: r.len, cap: 0]
		func <- ptr_read(ptr_cast[string](addr_of(out)))
	}
	self._slice(0, r.len)
}

// Returns the byte at zero-based offset `idx`, or `none` if out of bounds.
const string.get_byte = fn(self, idx: int) ?u8: {
	if(idx < 0 or idx >= self.len()): func <- none
	self.byte_at(idx)
}

// Returns the byte at zero-based offset `idx`, or `none` if out of bounds (satisfies [`Indexable`]).
const string.get = fn(self, idx: int) ?u8: self.get_byte(idx)

// Returns the byte at zero-based offset `idx`, like [`string.get`], for an index known to be valid
// (satisfies [`Indexable`]).
//
// # Panics
// If `idx < 0` or `idx >= len` (attributed to the caller).
@track_caller
const string.must_get = fn(self, idx: int) u8: {
	if(idx < 0 or idx >= self.len()):
		panic("string.must_get: index $idx out of bounds for length ${self.len()}")
	self.byte_at(idx)
}

// Reports whether this string contains raw byte `b`.
@inline
const string.contains_byte = fn(self, b: u8) bool: {
	let n = self.len()
	let i = 0
	for(i < n): {
		if(self.byte_at(i) == b): func <- true
		i += 1
	}
	false
}

// Copies all UTF-8 bytes of the string into a new [`List`] of [`u8`].
const string.bytes = fn(self) [u8]: {
	let out: [u8] = []
	let n = self.len()
	let i = 0
	for(i < n): {
		out.push(self.byte_at(i))
		i += 1
	}
	out
}

// Decodes one UTF-8 scalar codepoint starting at byte offset `off` in `s`, writing the next offset to `next_off`.
//
// Returns `'\0'` at end of string (or when `off < 0`), or replacement character `U+FFFD` (advancing by 1 byte) on malformed UTF-8 sequences (invalid continuation bytes, overlong encodings, UTF-16 surrogates, or codepoints above `U+10FFFF`).
const str_utf8_next = fn(s: string, off: int, next_off: &int) char: {
	let n = s.len()
	if(off < 0): {
		next_off = 0
		func <- '\0'
	}
	if(off >= n): {
		next_off = n
		func <- '\0'
	}
	let b0 = int(s.byte_at(off))
	if(b0 < 128): {
		next_off = off + 1
		func <- char(b0)
	}
	if(b0 >= 0xC2 and b0 <= 0xDF and off + 1 < n): {
		let b1 = int(s.byte_at(off + 1))
		if((b1 & 0xC0) == 0x80): {
			next_off = off + 2
			func <- char((b0 & 0x1F) << 6 | (b1 & 0x3F))
		}
	}
	if(b0 >= 0xE0 and b0 <= 0xEF and off + 2 < n): {
		let b1 = int(s.byte_at(off + 1))
		let b2 = int(s.byte_at(off + 2))
		if((b1 & 0xC0) == 0x80 and (b2 & 0xC0) == 0x80): {
			let cp = (b0 & 0x0F) << 12 | (b1 & 0x3F) << 6 | (b2 & 0x3F)
			if(cp >= 0x0800 and (cp < 0xD800 or cp > 0xDFFF)): {
				next_off = off + 3
				func <- char(cp)
			}
		}
	}
	if(b0 >= 0xF0 and b0 <= 0xF4 and off + 3 < n): {
		let b1 = int(s.byte_at(off + 1))
		let b2 = int(s.byte_at(off + 2))
		let b3 = int(s.byte_at(off + 3))
		if((b1 & 0xC0) == 0x80 and (b2 & 0xC0) == 0x80 and (b3 & 0xC0) == 0x80): {
			let cp = (b0 & 0x07) << 18 | (b1 & 0x3F) << 12 | (b2 & 0x3F) << 6 | (b3 & 0x3F)
			if(cp >= 0x10000 and cp <= 0x10FFFF): {
				next_off = off + 4
				func <- char(cp)
			}
		}
	}
	next_off = off + 1
	char(0xFFFD)
}

// Decodes all UTF-8 scalar codepoints in the string into a new [`List`] of [`char`].
const string.chars = fn(self) [char]: {
	let out: [char] = []
	let n = self.len()
	let i = 0
	for(i < n): {
		let next_i = 0
		let ch = str_utf8_next(self, i, &next_i)
		out.push(ch)
		i = next_i
	}
	out
}

// Returns an [`Iterator`] over the string's UTF-8 scalar codepoints, so a [`string`] can be
// used as an `Iterable[char]` value.
const string.iter = fn(self) Iterator[char]: self.chars().iter()

// Reports whether the string begins with byte sequence `prefix`.
const string.starts_with = fn(self, prefix: string) bool: {
	let plen = prefix.len()
	if(self.len() < plen): func <- false
	let i = 0
	for(i < plen): {
		if(self.byte_at(i) != prefix.byte_at(i)): func <- false
		i += 1
	}
	true
}

// Reports whether the string ends with byte sequence `suffix`.
const string.ends_with = fn(self, suffix: string) bool: {
	let slen = suffix.len()
	let n = self.len()
	if(n < slen): func <- false
	let off = n - slen
	let i = 0
	for(i < slen): {
		if(self.byte_at(off + i) != suffix.byte_at(i)): func <- false
		i += 1
	}
	true
}

// Returns the zero-based byte offset of the first occurrence of `sub`, or `none` if absent.
const string.index_of = fn(self, sub: string) ?int: {
	let sub_len = sub.len()
	let n = self.len()
	if(sub_len == 0): func <- 0
	if(n < sub_len): func <- none
	let limit = n - sub_len
	let i = 0
	for(i <= limit): {
		let matched = true
		let j = 0
		for(j < sub_len): {
			if(self.byte_at(i + j) != sub.byte_at(j)): {
				matched = false
				for <-
			}
			j += 1
		}
		if(matched): func <- i
		i += 1
	}
	none
}

// Reports whether `sub` appears anywhere within this string.
const string.contains = fn(self, sub: string) bool: self.index_of(sub) != none

// Returns a copy of the string with leading ASCII whitespace removed.
const string.trim_start = fn(self) string: {
	let n = self.len()
	let start = 0
	for(start < n): {
		let b = self.byte_at(start)
		let is_ws = b == u8(32) or b == u8(9) or b == u8(10) or b == u8(13) or b == u8(11) or b == u8(
			12
		)
		if(not is_ws): for <-
		start += 1
	}
	self[start..n].to_string()
}

// Returns a copy of the string with trailing ASCII whitespace removed.
const string.trim_end = fn(self) string: {
	let end = self.len()
	for(end > 0): {
		let b = self.byte_at(end - 1)
		let is_ws = b == u8(32) or b == u8(9) or b == u8(10) or b == u8(13) or b == u8(11) or b == u8(
			12
		)
		if(not is_ws): for <-
		end -= 1
	}
	self[0..end].to_string()
}

// Returns a copy of the string with both leading and trailing ASCII whitespace removed.
const string.trim = fn(self) string: self.trim_start().trim_end()

// Returns a copy of the string with ASCII lowercase bytes `'a'..'z'` converted to uppercase `'A'..'Z'`.
const string.to_upper = fn(self) string: {
	let out = ""
	let n = self.len()
	let i = 0
	for(i < n): {
		let b = self.byte_at(i)
		if(b >= u8(97) and b <= u8(122)): out.push_byte(b - u8(32)) else: out.push_byte(b)
		i += 1
	}
	out
}

// Returns a copy of the string with ASCII uppercase bytes `'A'..'Z'` converted to lowercase `'a'..'z'`.
const string.to_lower = fn(self) string: {
	let out = ""
	let n = self.len()
	let i = 0
	for(i < n): {
		let b = self.byte_at(i)
		if(b >= u8(65) and b <= u8(90)): out.push_byte(b + u8(32)) else: out.push_byte(b)
		i += 1
	}
	out
}

// Returns a new string with the first occurrence of `old_s` replaced by `new_s`.
const string.replace = fn(self, old_s: string, new_s: string) string: {
	if(old_s.len() == 0 or self.len() < old_s.len()): func <- self.copy()
	let out = ""
	let i = 0
	let limit = self.len() - old_s.len()
	for(i <= limit): {
		if(self[i..i + old_s.len()] == old_s): {
			out.push(self[0..i])
			out.push(new_s)
			out.push(self[i + old_s.len()..self.len()])
			func <- out
		}
		i += 1
	}
	self.copy()
}

// Returns a new string with every non-overlapping occurrence of `old_s` replaced by `new_s`.
const string.replace_all = fn(self, old_s: string, new_s: string) string: {
	if(old_s.len() == 0 or self.len() < old_s.len()): func <- self.copy()
	let out = ""
	let start = 0
	let i = 0
	let limit = self.len() - old_s.len()
	for(i <= limit):
		if(self[i..i + old_s.len()] == old_s): {
			out.push(self[start..i])
			out.push(new_s)
			i += old_s.len()
			start = i
		} else: i += 1
	out.push(self[start..self.len()])
	out
}

// Splits the string on delimiter `sep`, or splits into individual UTF-8 character strings when `sep` is empty.
const string.split = fn(self, sep: string) [string]: {
	let out: [string] = []
	if(sep.len() == 0): {
		for(ch in self.chars()): out.push(ch.to_string())
		func <- out
	}
	let start = 0
	let i = 0
	let limit = self.len() - sep.len()
	for(i <= limit):
		if(self[i..i + sep.len()] == sep): {
			out.push(self[start..i].to_string())
			i += sep.len()
			start = i
		} else: i += 1
	out.push(self[start..self.len()].to_string())
	out
}

// Concatenates all elements of `list` with `sep` inserted between adjacent elements.
const join_strings = fn(list: [string], sep: string) string: {
	if(list.len() == 0): func <- ""
	let out = ""
	let i = 0
	for(i < list.len()): {
		if(i > 0): out.push(sep)
		out.push(list[i])
		i += 1
	}
	out
}

// Parses a signed 64-bit integer from `s` in base `radix` (`2..=36`), or returns `none` if invalid or out of range.
//
// Accepts an optional `+`/`-` sign and a base prefix (`0x`, `0b`, `0o`) matching `radix`. The whole
// string must be the number: surrounding whitespace is rejected, so call `s.trim()` first to
// accept it.
const parse_int_radix = fn(s: string, radix: int) ?int: {
	if(radix < 2 or radix > 36): func <- none
	let trimmed = s[..]
	let n = trimmed.len()
	if(n == 0): func <- none

	let i = 0
	let is_neg = false
	let b0 = trimmed.byte_at(0)
	if(b0 == u8(45)): { // '-'
		is_neg = true
		i += 1
	} else if(b0 == u8(43)): { // '+'
		i += 1
	}
	if(i >= n): func <- none

	if(i + 2 <= n and trimmed.byte_at(i) == u8(48)): {
		let p = trimmed.byte_at(i + 1)
		if(radix == 16 and (p == u8(120) or p == u8(88))): i += 2
		else if(radix == 2 and (p == u8(98) or p == u8(66))): i += 2
		else if(radix == 8 and (p == u8(111) or p == u8(79))): i += 2
	}
	if(i >= n): func <- none

	let cutoff: u64 = if(is_neg): u64(9223372036854775807) + u64(1) else: u64(9223372036854775807)
	let r_u64 = u64(radix)
	let max_div = cutoff / r_u64
	let max_rem = cutoff % r_u64

	let acc: u64 = u64(0)
	for(i < n): {
		let b = trimmed.byte_at(i)
		let digit = -1
		if(b >= u8(48) and b <= u8(57)): digit = int(b) - 48
		else if(b >= u8(97) and b <= u8(122)): digit = int(b) - 97 + 10
		else if(b >= u8(65) and b <= u8(90)): digit = int(b) - 65 + 10
		if(digit < 0 or digit >= radix): func <- none
		let d_u64 = u64(digit)
		if(acc > max_div or (acc == max_div and d_u64 > max_rem)): func <- none
		acc = acc * r_u64 + d_u64
		i += 1
	}

	if(is_neg): {
		if(acc == u64(9223372036854775807) + u64(1)): func <- -9223372036854775807 - 1
		func <- -int(acc)
	}
	int(acc)
}

// Parses a signed 64-bit integer from `s`, automatically recognizing `0x` (hex), `0b` (binary), `0o` (octal), or decimal.
//
// Returns `none` for invalid syntax, values outside the `int` range, and surrounding whitespace
// (trim first to accept it).
const parse_int = fn(s: string) ?int: {
	let trimmed = s[..]
	if(trimmed.starts_with("0x") or trimmed.starts_with("0X") or trimmed.starts_with("-0x") or trimmed.starts_with(
		"-0X"
	) or trimmed.starts_with("+0x") or trimmed.starts_with("+0X")):
		func <- parse_int_radix(trimmed, 16)
	if(trimmed.starts_with("0b") or trimmed.starts_with("0B") or trimmed.starts_with("-0b") or trimmed.starts_with(
		"-0B"
	) or trimmed.starts_with("+0b") or trimmed.starts_with("+0B")):
		func <- parse_int_radix(trimmed, 2)
	if(trimmed.starts_with("0o") or trimmed.starts_with("0O") or trimmed.starts_with("-0o") or trimmed.starts_with(
		"-0O"
	) or trimmed.starts_with("+0o") or trimmed.starts_with("+0O")):
		func <- parse_int_radix(trimmed, 8)
	parse_int_radix(trimmed, 10)
}

const _ascii_eq_ignore_case = fn(s: string, start: int, target_lower: string) bool: {
	let n = target_lower.len()
	if(s.len() - start != n): func <- false
	let j = 0
	for(j < n): {
		let b = s.byte_at(start + j)
		if(b >= u8(65) and b <= u8(90)): b = b + u8(32)
		if(b != target_lower.byte_at(j)): func <- false
		j += 1
	}
	true
}

const _pow10_f64_exact = fn(exp: int) float: {
	let r = 1.0
	if((exp & 1) != 0): r *= 10.0
	if((exp & 2) != 0): r *= 100.0
	if((exp & 4) != 0): r *= 1.0e4
	if((exp & 8) != 0): r *= 1.0e8
	if((exp & 16) != 0): r *= 1.0e16
	r
}

const _bi_from_u64 = fn(x: u64) [u64]: {
	let out: [u64] = []
	if(x == u64(0)): func <- out
	let mask = u64(0xFFFFFFFF)
	let lo = x & mask
	let hi = x >> 32
	out.push(lo)
	if(hi > u64(0)): out.push(hi)
	out
}

const _bi_trim = fn(a: &[u64]):
	for(a.len() > 0 and a[a.len() - 1] == u64(0)): {
		let _ = a.pop() ?? u64(0)
	}

const _bi_mul_add_u64 = fn(a: &[u64], mult: u64, add: u64): {
	let mask = u64(0xFFFFFFFF)
	let carry = add
	let i = 0
	let n = a.len()
	for(i < n): {
		let cur = a[i] * mult + carry
		a[i] = cur & mask
		carry = cur >> 32
		i += 1
	}
	for(carry > u64(0)): {
		a.push(carry & mask)
		carry >>= 32
	}
}

const _bi_mul_pow5 = fn(a: &[u64], p: int): {
	let rem = p
	for(rem >= 13): {
		_bi_mul_add_u64(&a, u64(1220703125), u64(0)) // 5^13
		rem -= 13
	}
	if(rem > 0): {
		let mult = u64(1)
		let k = 0
		for(k < rem): {
			mult *= u64(5)
			k += 1
		}
		_bi_mul_add_u64(&a, mult, u64(0))
	}
}

const _bi_shl = fn(a: &[u64], bits: int): {
	if(a.len() == 0 or bits <= 0): func <-
	let word_shift = bits >> 5
	let bit_shift = bits & 31
	let mask = u64(0xFFFFFFFF)
	if(bit_shift > 0): {
		let carry = u64(0)
		let bs = u64(bit_shift)
		let inv = u64(32 - bit_shift)
		let i = 0
		let n = a.len()
		for(i < n): {
			let cur = a[i]
			a[i] = (cur << bs & mask) | carry
			carry = cur >> inv
			i += 1
		}
		if(carry > u64(0)): a.push(carry)
	}
	if(word_shift > 0): {
		let old_n = a.len()
		let k = 0
		for(k < word_shift): {
			a.push(u64(0))
			k += 1
		}
		let i = old_n - 1
		for(i >= 0): {
			a[i + word_shift] = a[i]
			i -= 1
		}
		let j = 0
		for(j < word_shift): {
			a[j] = u64(0)
			j += 1
		}
	}
}

const _bi_bit_len = fn(a: [u64]) int: {
	let n = a.len()
	if(n == 0): func <- 0
	let top = a[n - 1]
	let bl = 0
	for(top > u64(0)): {
		top >>= 1
		bl += 1
	}
	(n - 1) * 32 + bl
}

const _bi_cmp = fn(a: [u64], b: [u64]) int: {
	let na = a.len()
	let nb = b.len()
	if(na != nb):
		if(na > nb): func <- 1 else: func <- -1
	let i = na - 1
	for(i >= 0): {
		if(a[i] != b[i]):
			if(a[i] > b[i]): func <- 1 else: func <- -1
		i -= 1
	}
	0
}

const _bi_sub = fn(a: &[u64], b: [u64]): {
	let base = u64(0x100000000)
	let borrow = u64(0)
	let na = a.len()
	let nb = b.len()
	let i = 0
	for(i < na): {
		let bi = if(i < nb): b[i] else: u64(0)
		let need = bi + borrow
		if(a[i] < need): {
			a[i] = a[i] + base - need
			borrow = u64(1)
		} else: {
			a[i] = a[i] - need
			borrow = u64(0)
		}
		i += 1
	}
	_bi_trim(&a)
}

// Converts exact positive decimal `num * 10^exp10` into correctly rounded IEEE-754 float64.
const _bigint_to_f64 = fn(a: own [u64], exp10: int, is_neg: bool) float: {
	let sign_bit = if(is_neg): u64(1) << u64(63) else: u64(0)
	let inf_bits = sign_bit | u64(0x7FF0000000000000)
	if(a.len() == 0): func <- _bits_to_float(sign_bit)
	let b: [u64] = [u64(1)]
	if(exp10 >= 0): _bi_mul_pow5(&a, exp10) else: _bi_mul_pow5(&b, -exp10)

	let shift = _bi_bit_len(b) - _bi_bit_len(a)
	if(shift > 0): _bi_shl(&a, shift)
	else if(shift < 0): _bi_shl(&b, -shift)
	if(_bi_cmp(a, b) < 0): {
		_bi_shl(&a, 1)
		shift += 1
	}

	let ieee_exp = exp10 - shift
	if(ieee_exp > 1023): func <- _bits_to_float(inf_bits)
	if(ieee_exp < -1075): func <- _bits_to_float(sign_bit)

	let subnormal = ieee_exp < -1022
	let num_bits = if(subnormal): ieee_exp + 1075 else: 53
	let q = u64(0)
	let k = 0
	for(k < num_bits): {
		q <<= 1
		if(_bi_cmp(a, b) >= 0): {
			_bi_sub(&a, b)
			q |= u64(1)
		}
		_bi_shl(&a, 1)
		k += 1
	}

	let cmp = _bi_cmp(a, b)
	if(cmp > 0 or (cmp == 0 and (q & u64(1)) == u64(1))): {
		q += u64(1)
		if(subnormal): {
			if(q == u64(1) << u64(52)): {
				subnormal = false
				ieee_exp = -1022
			}
		} else if(q == u64(1) << u64(53)): {
			q >>= 1
			ieee_exp += 1
			if(ieee_exp > 1023): func <- _bits_to_float(inf_bits)
		}
	}

	let bits = if(subnormal): sign_bit | q
	else: sign_bit | u64(ieee_exp + 1023) << u64(52) | (q & u64(0x000fffffffffffff))
	_bits_to_float(bits)
}

// Parses a decimal floating-point number (including `inf`, `infinity`, `nan`, signed zero, and arbitrary scientific exponents) from `s`, or returns `none`.
//
// The result is correctly rounded. Returns `none` for invalid syntax, for surrounding whitespace
// (trim first to accept it), and for finite numbers too large for a [`float`] (`"1e400"`); write
// `"inf"` for infinity. Numbers too small to represent round to a signed zero.
const parse_float = fn(s: string) ?float: {
	let trimmed = s[..]
	let n = trimmed.len()
	if(n == 0): func <- none

	let i = 0
	let is_neg = false
	let b0 = trimmed.byte_at(0)
	if(b0 == u8(45)): { // '-'
		is_neg = true
		i += 1
	} else if(b0 == u8(43)): { // '+'
		i += 1
	}
	if(i >= n): func <- none

	if(_ascii_eq_ignore_case(trimmed, i, "inf") or _ascii_eq_ignore_case(trimmed, i, "infinity")): {
		let sign_bit = if(is_neg): u64(1) << u64(63) else: u64(0)
		func <- _bits_to_float(sign_bit | u64(0x7FF0000000000000))
	}
	if(_ascii_eq_ignore_case(trimmed, i, "nan")): func <- _bits_to_float(u64(0x7FF8000000000000))

	let mant_u64 = u64(0)
	let num_limbs: [u64] = []
	let sig_count = 0
	let stored_digits = 0
	let dec_exp = 0
	let has_digits = false
	let extra_nonzero = false
	let exp_clamp = 1000000000

	for(i < n): {
		let b = trimmed.byte_at(i)
		if(b >= u8(48) and b <= u8(57)): {
			let d = int(b) - 48
			has_digits = true
			if(sig_count == 0): {
				if(d != 0): {
					mant_u64 = u64(d)
					sig_count = 1
					stored_digits = 1
				}
			} else if(sig_count < 15): {
				mant_u64 = mant_u64 * u64(10) + u64(d)
				sig_count += 1
				stored_digits += 1
			} else if(sig_count < 770): {
				if(sig_count == 15): num_limbs = _bi_from_u64(mant_u64)
				_bi_mul_add_u64(&num_limbs, u64(10), u64(d))
				sig_count += 1
				stored_digits += 1
			} else: {
				if(d != 0): extra_nonzero = true
				if(dec_exp < exp_clamp): dec_exp += 1
			}
			i += 1
		} else: for <-
	}

	if(i < n and trimmed.byte_at(i) == u8(46)): { // '.'
		i += 1
		for(i < n): {
			let b = trimmed.byte_at(i)
			if(b >= u8(48) and b <= u8(57)): {
				let d = int(b) - 48
				has_digits = true
				if(sig_count == 0):
					if(d == 0): {
						if(dec_exp > -exp_clamp): dec_exp -= 1
					} else: {
						mant_u64 = u64(d)
						sig_count = 1
						stored_digits = 1
						if(dec_exp > -exp_clamp): dec_exp -= 1
					}
				else if(sig_count < 15): {
					mant_u64 = mant_u64 * u64(10) + u64(d)
					sig_count += 1
					stored_digits += 1
					if(dec_exp > -exp_clamp): dec_exp -= 1
				} else if(sig_count < 770): {
					if(sig_count == 15): num_limbs = _bi_from_u64(mant_u64)
					_bi_mul_add_u64(&num_limbs, u64(10), u64(d))
					sig_count += 1
					stored_digits += 1
					if(dec_exp > -exp_clamp): dec_exp -= 1
				} else if(d != 0): extra_nonzero = true
				i += 1
			} else: for <-
		}
	}

	if(not has_digits): func <- none

	let exp_signed = 0
	if(i < n and (trimmed.byte_at(i) == u8(101) or trimmed.byte_at(i) == u8(69))): { // 'e' or 'E'
		i += 1
		if(i >= n): func <- none
		let exp_neg = false
		let eb = trimmed.byte_at(i)
		if(eb == u8(45)): {
			exp_neg = true
			i += 1
		} else if(eb == u8(43)): i += 1
		if(i >= n): func <- none
		let exp_val = 0
		let has_exp_digits = false
		for(i < n): {
			let b = trimmed.byte_at(i)
			if(b >= u8(48) and b <= u8(57)): {
				if(exp_val < exp_clamp): exp_val = exp_val * 10 + (int(b) - 48)
				has_exp_digits = true
				i += 1
			} else: func <- none
		}
		if(not has_exp_digits): func <- none
		exp_signed = if(exp_neg): -exp_val else: exp_val
	}

	if(i != n): func <- none

	let sign_bit = if(is_neg): u64(1) << u64(63) else: u64(0)
	if(sig_count == 0): func <- _bits_to_float(sign_bit)

	let total_exp = dec_exp + exp_signed
	let sci_exp = total_exp + stored_digits - 1
	if(sci_exp > 309): func <- none
	if(sci_exp < -325): func <- _bits_to_float(sign_bit)

	if(sig_count <= 15 and total_exp >= -22 and total_exp <= 22): {
		let val = if(total_exp >= 0): float(mant_u64) * _pow10_f64_exact(total_exp)
		else: float(mant_u64) / _pow10_f64_exact(-total_exp)
		if(is_neg): func <- -val else: func <- val
	}

	if(sig_count <= 15): num_limbs = _bi_from_u64(mant_u64)
	if(extra_nonzero): {
		_bi_mul_add_u64(&num_limbs, u64(10), u64(1))
		total_exp -= 1
	}
	let result = _bigint_to_f64(own num_limbs, total_exp, is_neg)
	// A finite decimal that rounds to infinity is out of range.
	if((_float_bits(result) & u64(0x7FFFFFFFFFFFFFFF)) == u64(0x7FF0000000000000)): func <- none
	result
}

// -----------------------------------------------------------------------------
// Core Utility Primitives
// -----------------------------------------------------------------------------

// Returns the smaller of two comparable values (propagating NaN symmetrically for floats).
const min[T: Comparable + Copyable] = fn(a: T, b: T) T: {
	comptime if(comp.type_name[T]() == "float" or comp.type_name[T]() == "f32"): {
		if(a != a): func <- a.copy()
		if(b != b): func <- b.copy()
	}
	if(a < b): a.copy() else: b.copy()
}

// Returns the larger of two comparable values (propagating NaN symmetrically for floats).
const max[T: Comparable + Copyable] = fn(a: T, b: T) T: {
	comptime if(comp.type_name[T]() == "float" or comp.type_name[T]() == "f32"): {
		if(a != a): func <- a.copy()
		if(b != b): func <- b.copy()
	}
	if(a > b): a.copy() else: b.copy()
}

// Returns the absolute value of a signed integer.
const abs = fn(x: int) int:
	if(x < 0): -x else: x

// Clamps a value within the range [low, high].
const clamp[T: Comparable + Copyable] = fn(val: T, low: T, high: T) T:
	if(val < low): low.copy()
	else if(val > high): high.copy()
	else: val.copy()
