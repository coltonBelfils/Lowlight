package tests

import "testing"

// LOW-36: bare `for <-` in a collecting loop stops it and keeps what was collected
// (SPECIFICATION.md §6.4), and a collecting loop's `else` fallback does not run after any
// `for <-` (bare or with a value), including nested loops and every loop header kind.
func TestCollectingForBreak(t *testing.T) {
	t.Parallel()
	src := `
bind main = fn(): {
    let stopped = for(n in 0..10) [int]: {
        if(n == 3): for <-
        n
    } else: [99]
    println(stopped)
    let stopped_first = for(n in 0..10) [int]: {
        if(n == 0): for <-
        n
    } else: [99]
    println(stopped_first)
    let no_else = for(n in 0..10) [string]: {
        if(n == 2): for <-
        "s${n}"
    }
    println(no_else)
    let replaced_empty = for(n in 0..10) [int]: {
        if(n == 1): for <- []
        n
    } else: [99]
    println(replaced_empty)
    let finished_empty = for(n in 0..0) [int]: n else: [99]
    println(finished_empty)
    let set_bare = for(n in 0..10) #[int]: {
        if(n == 4): for <-
        n
    } else: #[99]
    println(set_bare.len())
    let i = 0
    let cond = for(i < 10) [int]: {
        i += 1
        if(i == 3): for <-
        i
    } else: [99]
    println(cond)
    let words = ["a", "bb", "ccc"]
    let iter_bare = for(w in words) [int]: {
        if(w.len() == 3): for <-
        w.len()
    } else: [0]
    println(iter_bare)
    let nested = for(n in 0..3) [int]: {
        let inner = for(m in 0..10) [int]: {
            if(m == n): for <-
            m
        } else: [77]
        inner.len()
    } else: [55]
    println(nested)
    let early_void = 0
    for(n in 0..10): {
        if(n == 2): for <-
        early_void += n
    } else: early_void += 1000
    let full_void = 0
    for(n in 0..3): full_void += n else: full_void += 1000
    println("${early_void} ${full_void}")
}
`
	want := "[0, 1, 2]\n[]\n[s0, s1]\n[]\n[99]\n4\n[1, 2]\n[1, 2]\n[0, 1, 2]\n1 1003\n"
	if out := runInlineStrict(t, "collecting_for_break", src, false); out != want {
		t.Fatalf("got %q, want %q", out, want)
	}
}

// LOW-38: a void `for` / `while` loop's `else` runs only when the loop finishes without
// `for <-` / `while <-`; value-producing `while ... else` is unchanged.
func TestVoidLoopElse(t *testing.T) {
	t.Parallel()
	src := `
bind main = fn(): {
    let a = 0
    let i = 0
    while(i < 10): {
        i += 1
        if(i == 3): while <-
        a += i
    } else: a += 1000
    let b = 0
    let j = 0
    while(j < 3): {
        j += 1
        b += j
    } else: b += 1000
    let c = 0
    while(x in [1, 2, 3, 4]): {
        if(x == 2): while <-
        c += x
    } else: c += 1000
    let first_big = while(x in [1, 5, 9]) int: {
        if(x > 4): while <- x
    } else: -1
    let none_big = while(x in [1, 2]) int: {
        if(x > 4): while <- x
    } else: -1
    println("${a} ${b} ${c} ${first_big} ${none_big}")
}
`
	want := "3 1006 1 5 -1\n"
	if out := runInlineStrict(t, "void_loop_else", src, false); out != want {
		t.Fatalf("got %q, want %q", out, want)
	}
}
