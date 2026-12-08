package tests

import "testing"

// LOW-37: collecting `for ... else` on Set/Map (the else fallback used a `len` field the C11
// structs name `ll_len`), and `for <- value` replacing the collection, including when the
// `for <-` sits inside the pushed expression itself.
func TestCollectingForElse(t *testing.T) {
	t.Parallel()
	cases := []struct{ name, src, want string }{
		{"set_map_else", `
bind main = fn(): {
    let empty_set = for(n in 0..0) #[int]: n else: #[7]
    let full_set = for(n in 0..3) #[int]: n else: #[7]
    let empty_map = for(n in 0..0) #[int: string]: MapEntry[key: n, value: "v"] else: #[9: "nine"]
    let full_map = for(n in 0..2) #[int: string]: MapEntry[key: n, value: "v"] else: #[9: "nine"]
    println("${empty_set.len()} ${empty_set.has(7)} ${full_set.len()} ${empty_map.len()} ${empty_map.has(9)} ${full_map.len()}")
}
`, "1 true 3 1 true 2\n"},
		{"unwind_value_replaces", `
bind main = fn(): {
    let replaced = for(n in 0..10) [int]: {
        if(n == 3): for <- [100, 200]
        n
    } else: [99]
    println(replaced)
    let none_hit = for(n in 0..3) [int]: {
        if(n == 30): for <- [100]
        n
    } else: [99]
    println(none_hit)
    let set_rep = for(n in 0..10) #[int]: {
        if(n == 2): for <- #[5]
        n
    } else: #[99]
    println(set_rep.len())
}
`, "[100, 200]\n[0, 1, 2]\n1\n"},
		{"unwind_inside_pushed_expr", `
bind main = fn(): {
    let a = for(n in 0..10) [int]: if(n == 3): for <- [100] else: n
    println(a)
    let b = for(n in 0..10) [int]: {
        if(n == 3): for <- [100]
        n
    }
    println(b)
    let c = for(n in 0..10) [int]: match(n):
        when 3: for <- [7]
        default: n
    println(c)
    let d = for(n in 0..10) [int]: if(n == 3): for <- [100] else: n else: [99]
    println(d)
    let e = for(n in 0..10) #[int]: if(n == 3): for <- #[100] else: n else: #[99]
    println(e.len())
}
`, "[100]\n[100]\n[7]\n[100]\n1\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if out := runInlineStrict(t, "collect_else_"+tc.name, tc.src, false); out != tc.want {
				t.Fatalf("got %q, want %q", out, tc.want)
			}
		})
	}
}
