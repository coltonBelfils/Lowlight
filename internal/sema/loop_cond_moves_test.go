package sema_test

import "testing"

// A loop condition runs before every iteration, so it can't move a variable the body doesn't restore.
func TestLoopConditionMoves(t *testing.T) {
	const decls = `
bind eat = fn(xs: own [int]) bool: xs.len() > 0
bind same = fn(xs: own [int]) [int]: xs
`
	const want = `variable "xs" is moved in a loop condition`
	for _, c := range []struct{ name, body, want string }{
		{"while", `let xs = [1]; while(eat(own xs)): println("a")`, want},
		{"for", `let xs = [1]; for(eat(own xs)): println("a")`, want},
		{"while value", `let xs = [1]; let n? = while(eat(own xs)): 1; println(n? ?? 0)`, want},
		{"restored on one path", `let xs = [1]; while(eat(own xs)): { if(1 > 2): next <-; xs = [1] }`, want},
		{"restored", `let xs = [1]; while(eat(own xs)): xs = [1]`, ""},
		{"runs once", `let xs = [1]; while(eat(own xs)): { println("a"); while <- }`, ""},
		{"iterable", `let xs = [1]; for(x in same(own xs)): println(x)`, ""},
		{"range", `let xs = [1]; for(i in 0..same(own xs).len()): println(i)`, ""},
		{"used after", `let xs = [1]; while(eat(own xs)): xs = [1]; println(xs.len())`, "moved"},
	} {
		runPropCase(t, c.name, decls, c.body, c.want)
	}
}
