package tests

import "testing"

func TestResultShorthand(t *testing.T) {
	t.Parallel()
	runAtomicProgram(t, "result_shorthand", `
@derive(Equatable, Printable)
define Lookup result [value: string, missing: string, forbidden]

// A function and a variable may share a member's name.
bind missing = fn(k: string) Lookup: !.missing(k + "?")

bind find = fn(key: string) Lookup: {
	let forbidden = key.len()
	if(forbidden == 0): func <- !.forbidden
	if(key == "name"): func <- !.value("Ada" + "!")
	if(key == "fn"): func <- missing(key)
	!.missing(key.copy())
}

bind show = fn(r!: Lookup) string: "${r!}"

bind check = fn(n: int) Status: if(n > 0): !.value else: !.err(Error.new("n is $n"))

bind with_label[T] = fn(label: T, r!: Lookup) string: "$label ${r!}"

bind main = fn(): {
	println("${find("")} ${find("name")} ${find("fn")} ${find("x")}")
	println("${show(!.forbidden)} ${show(!.value("a" + "b"))} ${with_label(1, !.missing("k"))}")
	let a! = if(true) Result[string]: !.value("abc") else: !.err(Error.new("abc"))
	println(a! ?? "none")
	let b!: Lookup = !.value("x")
	b! = !.forbidden
	println("${b! == !.forbidden} ${b! == !.value("x")}")
	check(1): default panic
	check(0):
		default err(e): println(e.message())
	let f = fn(ok: bool) Lookup: match(ok):
		when true: !.value("yes")
		default: !.forbidden
	println(f(true) ?? "no")
}
`, `Lookup.forbidden Lookup.value(Ada!) Lookup.missing(fn?) Lookup.missing(x)
Lookup.forbidden Lookup.value(ab) 1 Lookup.missing(k)
abc
true false
n is 0
yes`)
}
