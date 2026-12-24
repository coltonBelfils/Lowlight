package sema_test

import "testing"

// A scoped closure may change a variable it took with `own` (§7.7).
func TestChangeOwnCapture(t *testing.T) {
	const decls = `
define Crew struct [n: int]
bind Crew.new = fn() Crew: Crew[n: 0]
bind Crew.spawn = fn(self, task: scoped own cl() + Sendable): task()
bind Crew.drop = fn(&self): {}
define Item struct [n: int, tags: [string]]
bind call = fn(f: scoped cl()): f()
bind call_all = fn(f: scoped cl() + Shareable): f()
bind stash = fn(f: own cl()): f()
bind two = fn(a: &[int], b: &[int]): {}
bind both = fn(a: &[int], b: [int]): {}
bind fill = fn(xs: &[int]): xs.push(1)
bind eat = fn(xs: own [int]): {}
bind refill = fn(v: &SliceRef[int]): { for(&x in v): x = 0 }
`
	const list = "let xs = [1, 2, 3]; "
	const chunks = list + "let crew = Crew.new(); let it = xs.chunks_mut(2); while(true): { let c = it.next() ?? while <-; "
	for _, c := range []struct{ name, body, want string }{
		{"method", list + `call(cl(): (own xs).push(4))`, ""},
		{"element", list + `call(cl(): { (own xs)[0] = 1; (own xs)[1] += xs[0] })`, ""},
		{"field", `let i = Item[n: 1, tags: ["a"]]; call(cl(): { (own i).n += 1; (own i).tags.push("b"); (own i).tags[0] = "c" })`, ""},
		{"loop", list + `call(cl(): { for(&x in own xs): x += 1 })`, ""},
		{"argument", list + `call(cl(): fill(&own xs))`, ""},
		{"map", `let m = #["a": 1]; call(cl(): { (own m)["b"] = 2 })`, ""},
		{"chunk task", chunks + `crew.spawn(cl(): { (own c)[0] = 1; (own c).swap(0, 0); for(&x in own c): x += 1; refill(&own c) }) }`, ""},

		{"unmarked", list + `call(cl(): { println((own xs).len()); xs.push(1) })`, "without a `&` mark"},
		{"own and &", list + `call(cl(): { (own xs).push(1); (&xs).push(2) })`, "both takes"},
		{"give away", list + `call(cl(): { (own xs).push(1); eat(own xs) })`, "can't give away"},
		{"reassign", list + `call(cl(): { (own xs) = [1] })`, "cannot"},
		{"outer used after", list + `call(cl(): (own xs).push(4)); println(xs.len())`, "moved"},
		{"bind", `bind xs = [1]; call(cl(): (own xs).push(4))`, "immutable"},
		{"ordinary closure method", list + `stash(cl(): (own xs).push(4))`, "inside lambda"},
		{"ordinary closure element", list + `stash(cl(): { (own xs)[0] = 4 })`, "inside lambda"},
		{"not captured element", list + `(own xs)[0] = 4`, "cannot"},
		{"not captured loop", list + `for(&x in own xs): x += 1`, "cannot"},
		{"not captured argument", list + `fill(&own xs)`, "cannot"},
		{"enclosing closure", list + `call(cl(): call(cl(): (own xs).push(4)))`, "belongs to an enclosing closure"},
		{"during loop", list + `call(cl(): { for(x in own xs): (own xs).push(x) })`, "borrowed"},
		{"twice in a call", list + `call(cl(): two(&own xs, &own xs))`, "more than once"},
		{"changed and read in a call", list + `call(cl(): both(&own xs, xs))`, "xs"},
		{"lent view", list + `call(cl(): { let l, r = unpack (own xs).split_at_mut(1); (own xs)[0] = 1; l[0] = r[0] })`, "exclusively borrowed"},
		{"called by several threads", list + `call_all(cl(): (own xs).push(1))`, `can't be Shareable: it changes captured variable "xs"`},
		{"plain, several threads", `let a = [2: 1, 2]; call_all(cl(): { (own a)[0] = 1 })`, `can't be Shareable: it changes captured variable "a"`},
		{"reads, several threads", list + `call_all(cl(): println((own xs).len()))`, ""},
		{"inner value escapes", `let vs: [SliceRef[int]] = []; call(cl(): { let ys = [1]; let l, r = unpack ys.split_at_mut(1); (own vs).push(own l); println(r.len()) })`, "cannot escape"},
	} {
		runPropCase(t, c.name, decls, c.body, c.want)
	}
}
