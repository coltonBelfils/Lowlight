package tests

import "testing"

// Optional pointers, and pointers passed for an optional value, at compile time.
func TestComptimeOptionalRefs(t *testing.T) {
	t.Parallel()
	comptimeAgrees(t, "comptime_optional_refs", `define In struct [m: int]
const In.set = fn(&self, v: int): { self.m = v }
define Box struct [n: int, inn: In, name: string]
const Box.bump = fn(&self) int: { self.n += 1; self.n }
const Box.get = fn(self) int: self.n
const opt = fn(x?: ?int) int: x? ?? 0
const opts = fn(x?: ?string) int: if(x?): x.len() else: 0
const optb = fn(x?: ?Box) int: if(x?): x.n else: 0
const mkb = fn() Box: Box[n: 1, inn: In[m: 2], name: "nm"]
const some = fn(r: Ref[Box], yes: bool) scoped(r) ?Ref[Box]: if(yes): r else: none
`, []comptimeCase{
		{`{ let i = 5; let r = &i; "${opt(r)}" }`, "5"},
		{`{ let b = mkb(); let r = &b; "${optb(r)}" }`, "1"},
		{`{ let b = mkb(); let r = &b.name; "${opts(r)}" }`, "2"},
		{`{ let b = mkb(); { let r = &b; let o? = some(r, true); let _ = o?.bump(); let _ = o?.bump() }; "${b.n}" }`, "3"},
		{`{ let b = mkb(); { let r = &b; let o? = some(r, false); let _ = o?.bump() }; "${b.n}" }`, "1"},
		{`{ let b = mkb(); { let r = &b; let o? = some(r, true); o?.inn.set(9) }; "${b.inn.m}" }`, "9"},
		{`{ let b = mkb(); { let r = &b; let o? = some(r, true); if(o?): { o.bump(); o.inn.set(4) } }; "${b.n} ${b.inn.m}" }`, "2 4"},
		{`{ let b = mkb(); let r = &b; let o? = some(r, true); "${o?.inn.m ?? 0} ${o?.get() ?? 0} ${o?.name.len() ?? 0}" }`, "2 1 2"},
	})
}
