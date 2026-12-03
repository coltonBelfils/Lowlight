package tests

import "testing"

// LOW-48: temporaries of an enclosing expression stay alive while a nested match / if /
// block / loop / `??` operand runs, and are freed by an unwind from any depth inside it.
// A `match <- v` arm must not free them early (it used to, so `left!` vanished from the
// result), and `func <-` out of a collecting `for` frees the partial collection.
func TestNestedUnwindTempLeak(t *testing.T) {
	t.Parallel()
	const src = `
bind mk = fn(s: string) string: s + "!"

bind via_match = fn(k: int, bail: bool) string: {
	let r = mk("left") + match(k):
		when 1: {
			if(bail): func <- "early"
			mk("one")
		}
		default: mk("other")
	r
}

bind lookup = fn(k: int) ?string: {
	if(k == 0): none else: mk("found")
}

bind via_fallback = fn(k: int) string: {
	let r = mk("left") + (lookup(k) ?? {
		if(k == 0): func <- "missing"
		mk("fb")
	})
	r
}

bind match_self = fn(k: int) string: {
	let r = mk("left") + match(k):
		when 1: match <- mk("x")
		default: mk("y")
	r
}

bind via_if = fn(c: bool, bail: bool) string: {
	let r = mk("left") + if(c): {
		if(bail): func <- "early"
		mk("t")
	} else: mk("e")
	r
}

bind deep = fn(k: int, bail: bool) string: {
	let r = mk("a") + mk("b") + match(k):
		when 1: {
			let inner = mk("in") + match(k):
				when 1: {
					if(bail): func <- "deep"
					mk("x")
				}
				default: mk("y")
			inner
		}
		default: mk("z")
	r
}

bind via_block = fn(bail: bool) string: {
	let r = mk("L") + {
		if(bail): func <- "early"
		mk("b")
	}
	r
}

bind via_while = fn(stop: int) string: {
	let i = 0
	let r = mk("L") + while(i < 5) string: {
		i += 1
		let s = mk("w")
		if(i == stop): func <- "early"
		if(i == 3): while <- s
	} else: mk("none")
	r
}

bind cat = fn(xs: [string]) string: "${xs.len()}"
bind via_for = fn(stop: int) string: {
	let r = mk("L") + cat(for(x in 0..4) [string]: {
		if(x == stop): func <- "early"
		mk("i")
	})
	r
}

bind main = fn(): {
	println(via_match(1, true))
	println(via_match(1, false))
	println(via_match(2, true))
	println(via_fallback(0))
	println(via_fallback(1))
	println(match_self(1))
	println(match_self(2))
	println(via_if(true, true))
	println(via_if(true, false))
	println(via_if(false, true))
	println(deep(1, true))
	println(deep(1, false))
	println(deep(2, false))
	println(via_block(true))
	println(via_block(false))
	println(via_while(2))
	println(via_while(9))
	println(via_for(2))
	println(via_for(9))
}
`
	out := runInlineStrict(t, "nested_unwind_temp", src, false)
	want := "early\nleft!one!\nleft!other!\nmissing\nleft!found!\nleft!x!\nleft!y!\n" +
		"early\nleft!t!\nleft!e!\ndeep\na!b!in!x!\na!b!z!\nearly\nL!b!\nearly\nL!w!\nearly\nL!4\n"
	if out != want {
		t.Fatalf("got %q\nwant %q", out, want)
	}
}
