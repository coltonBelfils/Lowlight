// std/env — Process environment variable lookup, mutation, and enumeration.
//
// Exposes POSIX environment variable helpers (`get_env`, `set_env`, `unset_env`,
// and `list_env`). On non-POSIX targets, lookups yield `none` / `false` / an empty map.

comptime if(comp.TARGET.os == comp.TargetOs.darwin or comp.TARGET.os == comp.TargetOs.linux): {
	extern getenv as _env_getenv: fn(name: ptr[u8]) ptr[u8]
	extern setenv as _env_setenv: fn(name: ptr[u8], value: ptr[u8], overwrite: i32) i32
	extern unsetenv as _env_unsetenv: fn(name: ptr[u8]) i32

	comptime if(comp.TARGET.os == comp.TargetOs.darwin): {
		extern _NSGetEnviron as _env_ns_get_environ: fn() ptr[ptr[ptr[u8]]]
	} else: {
		extern dlsym as _env_dlsym: fn(handle: ptr[u8], symbol: ptr[u8]) ptr[ptr[ptr[u8]]]
	}
}

// Returns the value of environment variable `key`, or `none` if it is unset.
// Empty keys or keys containing `'='` always return `none`.
bind get_env = fn(key: string) ?string: {
	if(key.len() == 0 or key.contains("=")): func <- none
	comptime if(comp.TARGET.os == comp.TargetOs.darwin or comp.TARGET.os == comp.TargetOs.linux): {
		let p = unsafe _env_getenv(key.c_str())
		if(unsafe is_null(p)): func <- none
		func <- str_from_cstr(p)
	} else: {
		func <- none
	}
}

// Sets environment variable `key` to `val`, overwriting any existing value.
// Returns `true` on success, or `false` for invalid keys (`""` or containing `'='`) or OS error.
bind set_env = fn(key: string, val: string) bool: {
	if(key.len() == 0 or key.contains("=")): func <- false
	comptime if(comp.TARGET.os == comp.TargetOs.darwin or comp.TARGET.os == comp.TargetOs.linux): {
		func <- unsafe _env_setenv(key.c_str(), val.c_str(), i32(1)) == i32(0)
	} else: {
		func <- false
	}
}

// Removes environment variable `key` from the current process environment.
// Returns `true` on success, or `false` for invalid keys (`""` or containing `'='`) or OS error.
bind unset_env = fn(key: string) bool: {
	if(key.len() == 0 or key.contains("=")): func <- false
	comptime if(comp.TARGET.os == comp.TargetOs.darwin or comp.TARGET.os == comp.TargetOs.linux): {
		func <- unsafe _env_unsetenv(key.c_str()) == i32(0)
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
			if(unsafe is_null(ep)): unsafe null_ptr[ptr[u8]]() else: unsafe ptr_read(ep)
		} else: {
			let ep = unsafe _env_dlsym(unsafe null_ptr[u8](), "environ".c_str())
			if(unsafe is_null(ep)): unsafe null_ptr[ptr[u8]]() else: unsafe ptr_read(ep)
		}
		if(unsafe is_null(envp)): func <- out
		let i = 0
		while(true): {
			let entry_ptr = unsafe ptr_read(ptr_add(envp, i))
			if(unsafe is_null(entry_ptr)): while <-
			let entry = str_from_cstr(entry_ptr)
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
