package tests

import "testing"

// LOW-269: `next <- v` in a runtime collecting `for` collects v and continues (it used to
// assign v over the whole collection and fail to compile), including as the body's tail.
func TestCollectingForNextValue(t *testing.T) {
	t.Parallel()
	const src = `
bind mk = fn(s: string) string: s + "!"
bind main = fn(): {
	let xs = for(x in 0..3) [string]: {
		next <- mk("i")
	}
	println("${xs.len()} ${xs[2]}")
	let ys = for(x in 0..4) [string]: {
		if(x == 1): next <- mk("one")
		if(x == 2): next <-
		mk("i")
	}
	println("${ys.len()} ${ys[0]} ${ys[1]} ${ys[2]}")
	let ks = for(x in 0..5) #[int]: {
		if(x % 2 == 0): next <- x / 2
		x
	}
	println("${ks.len()}")
	let m = for(x in 0..3) #[string: int]: {
		if(x == 0): next <- MapEntry[key: "zero", value: 0]
		MapEntry[key: "n${x}", value: x]
	}
	println("${m.len()} ${m["zero"]} ${m["n2"]}")
}
`
	out := runInlineStrict(t, "collecting_next_value", src, false)
	want := "3 i!\n3 i! one! i!\n4\n3 0 2\n"
	if out != want {
		t.Fatalf("got %q, want %q", out, want)
	}
}
