// std/env — Process environment variable lookup, mutation, and enumeration,
// plus working-directory and executable-path queries.
//
// Exposes POSIX environment variable helpers (`get_env`, `set_env`, `unset_env`,
// and `list_env`) along with `current_dir`, `set_current_dir`, and `executable_path`.

import "std/os"
import "std/raw"

comptime if(comp.TARGET.os == comp.TargetOs.darwin or comp.TARGET.os == comp.TargetOs.linux): {
	extern getenv as _env_getenv: fn(name: raw.Ptr[u8]) raw.Ptr[u8]
	extern setenv as _env_setenv: fn(name: raw.Ptr[u8], value: raw.Ptr[u8], overwrite: i32) i32
	extern unsetenv as _env_unsetenv: fn(name: raw.Ptr[u8]) i32
	extern getcwd as _env_getcwd: fn(buf: raw.Ptr[u8], size: int) raw.Ptr[u8]
	extern chdir as _env_chdir: fn(path: raw.Ptr[u8]) i32

	comptime if(comp.TARGET.os == comp.TargetOs.darwin): {
		extern _NSGetEnviron as _env_ns_get_environ: fn() raw.Ptr[raw.Ptr[raw.Ptr[u8]]]
		extern _NSGetExecutablePath as _env_ns_get_executable_path: fn(buf: raw.Ptr[u8], bufsize: raw.Ptr[u32]) i32
	} else: {
		extern dlsym as _env_dlsym: fn(handle: raw.Ptr[u8], symbol: raw.Ptr[u8]) raw.Ptr[raw.Ptr[raw.Ptr[u8]]]
		extern readlink as _env_readlink: fn(path: raw.Ptr[u8], buf: raw.Ptr[u8], bufsize: int) int
	}
} else comptime if(comp.TARGET.os == comp.TargetOs.windows): {
	extern GetModuleFileNameW as _env_get_module_file_name_w: fn(hmodule: raw.Ptr[u8], lp_filename: raw.Ptr[u16], n_size: u32) u32
}

// Returns the value of environment variable `key`, or `none` if it is unset.
// Empty keys or keys containing `'='` or a NUL byte always return `none`.
bind get_env = fn(key: string) ?string: {
	let key_z = key._nul_terminated()
	if(key.len() == 0 or key.contains("=") or key.contains_byte(u8(0))): func <- none
	comptime if(comp.TARGET.os == comp.TargetOs.darwin or comp.TARGET.os == comp.TargetOs.linux): {
		let p = unsafe _env_getenv(raw.c_str(key_z))
		if(unsafe p.is_null()): func <- none
		func <- unsafe raw.string_at(p)
	} else: {
		func <- none
	}
}

// Sets environment variable `key` to `val`, overwriting any existing value.
// Returns `true` on success, or `false` for invalid keys (`""` or containing `'='`), a key or value
// containing a NUL byte, or OS error.
bind set_env = fn(key: string, val: string) bool: {
	let key_z = key._nul_terminated()
	let val_z = val._nul_terminated()
	if(key.len() == 0 or key.contains("=") or key.contains_byte(u8(0)) or val.contains_byte(u8(0))): func <- false
	comptime if(comp.TARGET.os == comp.TargetOs.darwin or comp.TARGET.os == comp.TargetOs.linux): {
		func <- unsafe _env_setenv(raw.c_str(key_z), raw.c_str(val_z), i32(1)) == i32(0)
	} else: {
		func <- false
	}
}

// Removes environment variable `key` from the current process environment.
// Returns `true` on success, or `false` for invalid keys (`""` or containing `'='` or a NUL byte) or
// OS error.
bind unset_env = fn(key: string) bool: {
	let key_z = key._nul_terminated()
	if(key.len() == 0 or key.contains("=") or key.contains_byte(u8(0))): func <- false
	comptime if(comp.TARGET.os == comp.TargetOs.darwin or comp.TARGET.os == comp.TargetOs.linux): {
		func <- unsafe _env_unsetenv(raw.c_str(key_z)) == i32(0)
	} else: {
		func <- false
	}
}

// Returns a snapshot map of all `KEY=VALUE` entries in the current process environment.
bind list_env = fn() #[string: string]: {
	let out: #[string: string] = #[]
	comptime if(comp.TARGET.os == comp.TargetOs.darwin or comp.TARGET.os == comp.TargetOs.linux): {
		let envp = comptime if(comp.TARGET.os == comp.TargetOs.darwin): {
			let ep = unsafe _env_ns_get_environ()
			if(unsafe ep.is_null()): unsafe raw.null[raw.Ptr[u8]]() else: unsafe ep.read()
		} else: {
			let ep = unsafe _env_dlsym(unsafe raw.null[u8](), raw.c_str("environ"))
			if(unsafe ep.is_null()): unsafe raw.null[raw.Ptr[u8]]() else: unsafe ep.read()
		}
		if(unsafe envp.is_null()): func <- out
		let i = 0
		while(true): {
			let entry_ptr = unsafe envp.add(i).read()
			if(unsafe entry_ptr.is_null()): while <-
			let entry = unsafe raw.string_at(entry_ptr)
			let eq = -1
			for(j in 0..entry.len()): {
				if(entry.byte_at(j) == u8(61)): {
					eq = j
					for <-
				}
			}
			if(eq > 0): {
				let k = entry[0..eq]
				let v = entry[eq + 1..entry.len()]
				out.insert(own k, own v)
			}
			i += 1
		}
	}
	out
}

// Returns the absolute path of the current working directory.
//
// # Errors
// Returns [`Result.err`] if `getcwd` fails or the target platform is unsupported.
bind current_dir = fn() Result[string]: {
	comptime if(comp.TARGET.os == comp.TargetOs.darwin or comp.TARGET.os == comp.TargetOs.linux): {
		let cap = 4096
		for(true): {
			let buf = unsafe raw.alloc[u8](cap)
			let p = unsafe _env_getcwd(buf, cap)
			if(not unsafe p.is_null()): {
				let out = unsafe raw.string_at(p)
				unsafe raw.free(buf)
				func <- !.value(own out)
			}
			let code = os.last_errno()
			unsafe raw.free(buf)
			if(code == 34 and cap < 65536): {
				cap *= 2
			} else: {
				func <- !.err(os.error_from_errno(code, "failed to get current working directory"))
			}
		}
		!.err(Error.new("failed to get current working directory"))
	} else: {
		!.err(Error.new("current_dir is unsupported on this target"))
	}
}

// Changes the current working directory of the calling process to `path`.
// Returns `true` on success, or `false` if `path` is invalid or `chdir` fails.
bind set_current_dir = fn(path: string) bool: {
	let path_z = path._nul_terminated()
	if(path.len() == 0 or path.contains_byte(u8(0))): func <- false
	comptime if(comp.TARGET.os == comp.TargetOs.darwin or comp.TARGET.os == comp.TargetOs.linux): {
		func <- unsafe _env_chdir(raw.c_str(path_z)) == i32(0)
	} else: {
		let _ = path.len()
		func <- false
	}
}

// Returns the filesystem path of the currently running executable.
//
// # Errors
// Returns [`Result.err`] if querying the OS executable path fails or the target is unsupported.
bind executable_path = fn() Result[string]: {
	comptime if(comp.TARGET.os == comp.TargetOs.darwin): {
		let size_ptr = unsafe raw.alloc[u32](1)
		let cap = 4096
		for(true): {
			unsafe size_ptr.write(u32(cap))
			let buf = unsafe raw.alloc[u8](cap)
			let rc = unsafe _env_ns_get_executable_path(buf, size_ptr)
			if(rc == i32(0)): {
				let out = unsafe raw.string_at(buf)
				unsafe raw.free(buf)
				unsafe raw.free(size_ptr)
				func <- !.value(own out)
			}
			let needed = int(unsafe size_ptr.read())
			unsafe raw.free(buf)
			if(needed > cap and needed <= 65536): {
				cap = needed
			} else: {
				unsafe raw.free(size_ptr)
				func <- !.err(Error.new("failed to determine executable path"))
			}
		}
		!.err(Error.new("failed to determine executable path"))
	} else comptime if(comp.TARGET.os == comp.TargetOs.linux): {
		let cap = 4096
		for(true): {
			let buf = unsafe raw.alloc[u8](cap)
			let n = unsafe _env_readlink(raw.c_str("/proc/self/exe"), buf, cap)
			if(n < 0): {
				let code = os.last_errno()
				unsafe raw.free(buf)
				func <- !.err(os.error_from_errno(code, "failed to read /proc/self/exe"))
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
		!.err(Error.new("failed to read /proc/self/exe"))
	} else comptime if(comp.TARGET.os == comp.TargetOs.windows): {
		let cap = 1024
		for(true): {
			let wbuf = unsafe raw.alloc[u16](cap)
			let n = int(unsafe _env_get_module_file_name_w(unsafe raw.null[u8](), wbuf, u32(cap)))
			if(n <= 0): {
				unsafe raw.free(wbuf)
				func <- !.err(Error.new("failed to determine executable path"))
			}
			if(n < cap or cap >= 32768): {
				let out = string.with_capacity(n * 3)
				let i = 0
				while(i < n): {
					let w = int(unsafe wbuf.add(i).read())
					let cp = w
					if(w >= 0xD800 and w <= 0xDBFF and i + 1 < n): {
						let w2 = int(unsafe wbuf.add(i + 1).read())
						if(w2 >= 0xDC00 and w2 <= 0xDFFF): {
							cp = 0x10000 + ((w - 0xD800) << 10) + (w2 - 0xDC00)
							i += 1
						}
					}
					if(cp < 0x80): {
						out.push_byte(u8(cp))
					} else if(cp < 0x800): {
						out.push_byte(u8(0xC0 | (cp >> 6)))
						out.push_byte(u8(0x80 | (cp & 0x3F)))
					} else if(cp < 0x10000): {
						out.push_byte(u8(0xE0 | (cp >> 12)))
						out.push_byte(u8(0x80 | ((cp >> 6) & 0x3F)))
						out.push_byte(u8(0x80 | (cp & 0x3F)))
					} else: {
						out.push_byte(u8(0xF0 | (cp >> 18)))
						out.push_byte(u8(0x80 | ((cp >> 12) & 0x3F)))
						out.push_byte(u8(0x80 | ((cp >> 6) & 0x3F)))
						out.push_byte(u8(0x80 | (cp & 0x3F)))
					}
					i += 1
				}
				unsafe raw.free(wbuf)
				func <- !.value(own out)
			}
			unsafe raw.free(wbuf)
			cap *= 2
		}
		!.err(Error.new("failed to determine executable path"))
	} else: {
		!.err(Error.new("executable_path is unsupported on this target"))
	}
}

// -----------------------------------------------------------------------------
// Inline Unit Tests
// -----------------------------------------------------------------------------

@test("env: get_env, set_env, unset_env, and invalid key guards")
bind test_env_get_set_unset = fn(): {
	let key = "LOWLIGHT_TEST_ENV_KEY"
	let _ = unset_env(key)
	let missing? = get_env(key)
	assert(missing? == none, "missing variable returns none")

	assert(set_env(key, "hello_world"), "set_env succeeds")
	let val? = get_env(key)
	assert(val? == "hello_world", "get_env returns newly set value")

	assert(set_env(key, ""), "set_env supports empty string values")
	let empty_val? = get_env(key)
	assert(empty_val? != none and empty_val? == "", "get_env distinguishes empty string from unset")

	assert(unset_env(key), "unset_env removes variable")
	assert(get_env(key) == none, "get_env returns none after unset_env")

	assert(not set_env("", "x"), "empty key rejected by set_env")
	assert(not set_env("A=B", "x"), "key with '=' rejected by set_env")
	assert(get_env("") == none, "empty key returns none")
	assert(get_env("A=B") == none, "key with '=' returns none")
}

@test("env: keys and values with a NUL byte are rejected")
bind test_env_rejects_nul = fn(): {
	assert(not set_env("LOWLIGHT_NUL\0KEY", "x"), "key with NUL rejected by set_env")
	assert(not set_env("LOWLIGHT_NUL_VAL", "a\0b"), "value with NUL rejected by set_env")
	assert(get_env("LOWLIGHT_NUL_VAL") == none, "rejected set_env stored nothing")
	assert(get_env("PATH\0X") == none, "key with NUL returns none")
	assert(not unset_env("PATH\0X"), "key with NUL rejected by unset_env")
}

@test("env: a borrowed slice key names only its own bytes")
bind test_env_slice_key = fn(): {
	let full = "LOWLIGHT_SLICE_KEY_EXTRA"
	let key = "LOWLIGHT_SLICE_KEY"
	let _ = unset_env(full)
	let _ = unset_env(key)
	assert(set_env(full[0..18], "sliced"), "set_env with a slice key")
	assert(get_env(key) == "sliced", "the slice key set exactly LOWLIGHT_SLICE_KEY")
	assert(get_env(full) == none, "the bytes after the slice were not part of the key")
	assert(unset_env(full[0..18]), "unset_env with a slice key")
	assert(get_env(key) == none, "unset_env removed the sliced key")
}

@test("env: list_env reflects live process environment")
bind test_list_env = fn(): {
	let k1 = "LOWLIGHT_TEST_LIST_A"
	let k2 = "LOWLIGHT_TEST_LIST_B"
	assert(set_env(k1, "alpha"), "set first list_env var")
	assert(set_env(k2, "x=y=z"), "set second list_env var with '=' in value")

	let m = list_env()
	assert(m.has(k1) and m[k1] == "alpha", "list_env includes k1")
	assert(m.has(k2) and m[k2] == "x=y=z", "list_env splits only on first '='")

	let _ = unset_env(k1)
	let _ = unset_env(k2)
	let m2 = list_env()
	assert(not m2.has(k1), "list_env omits unset keys")
}

@test("env: current_dir and set_current_dir")
bind test_current_and_set_dir = fn(): {
	let orig = current_dir(): default panic
	assert(orig.len() > 0 and orig[0] == u8(47), "current_dir returns an absolute path")

	let leaf = "lowlight_env_cwd_${os.pid()}"
	let tmp = "${os.temp_dir()}/$leaf"
	let _ = os.remove_all(tmp)
	os.mkdir_p(tmp): default panic

	assert(set_current_dir(tmp), "set_current_dir succeeds on existing directory")
	let cur = current_dir(): default panic
	assert(cur.ends_with(leaf), "current_dir reflects directory changed via set_current_dir")

	assert(not set_current_dir(""), "set_current_dir rejects empty path")
	assert(not set_current_dir("${tmp}/missing_subdir_12345"), "set_current_dir fails on missing directory")

	assert(set_current_dir(orig), "set_current_dir restores original working directory")
	let restored = current_dir(): default panic
	assert(restored == orig, "restored current_dir matches original")

	let _ = os.remove_all(tmp)
}

@test("env: executable_path returns existing executable")
bind test_executable_path = fn(): {
	let exe = executable_path(): default panic
	assert(exe.len() > 0, "executable_path returns non-empty path")
	assert(os.file_exists(exe), "executable_path points to an existing file")
}
