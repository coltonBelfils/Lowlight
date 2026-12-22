// Title: Raw pointers
// Category: Systems
// Order: 80

import "std/raw"

// Raw pointers and manual memory are available inside `unsafe`,
// which marks exactly the operations the compiler cannot check.
bind main = fn(): {
	let n = 10
	let p = unsafe raw.addr_of(n)
	unsafe p.write(11)
	println(n)

	// Allocate, use, and free raw memory.
	let buf = unsafe raw.alloc[i32](4)
	for(i in 0..4): unsafe (unsafe buf.add(i)).write(i32(i * i))
	let sum = 0
	for(i in 0..4): sum += int(unsafe (unsafe buf.add(i)).read())
	unsafe raw.free(buf)
	println(sum)

	// Layout queries are safe.
	println(type.size_of[i32]())
	println(type.align_of[f64]())
}
