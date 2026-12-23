package tests

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"lowlight/internal/driver"
)

// A `@track_caller` target method gets the place where the pointer is used.
func TestPointerTargetTracksCaller(t *testing.T) {
	t.Parallel()
	const src = `import "std/raw"

@unsafe_guarantee(Pointer)
define P[T] scoped struct [_at: raw.Ptr[T], gone: bool]
@track_caller
bind P[T].target = fn(self) raw.Ptr[T]: {
	if(self.gone): panic("gone at ${caller_line()}")
	self._at
}
define N struct [n: int]
bind read = fn(p: P[N]) int:
	p.n
@track_caller
bind tracked = fn(p: P[N]) int:
	p.n

bind main = fn(): {
	let a = N[n: 4]
	let p = unsafe P[N][_at: raw.addr_of(a), gone: false]
	p.n += 1
	let o?: ?P[N] = p
	println("${p.n} ${o?.n ?? 0} ${read(p)}")
	let q = unsafe P[N][_at: raw.addr_of(a), gone: true]
	USE
}
`
	for _, c := range []struct{ use, want string }{
		{"println(q.n)", "24"},
		{"println(read(q))", "12"},
		{"println(tracked(q))", "24"},
		{"let e?: ?P[N] = q; println(e?.n ?? 0)", "24"},
	} {
		for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
			var stdout, stderr bytes.Buffer
			rc, err := driver.Run(driver.Options{
				EntryPath:   filepath.Join(t.TempDir(), "target_panic.ll"),
				SrcOverride: strings.Replace(src, "USE", c.use, 1),
				ProjectRoot: projectRoot(t),
				Backend:     backend,
				ExtraCFlags: strictCFlags,
			}, nil, &stdout, &stderr)
			if err != nil {
				t.Fatalf("[%s] %s: %v", backend, c.use, err)
			}
			if out := stdout.String(); rc == 0 || !strings.HasPrefix(out, "5 5 5\n") ||
				!strings.Contains(stderr.String(), "gone at "+c.want) || !strings.Contains(stderr.String(), "target_panic.ll:"+c.want+":") {
				t.Errorf("[%s] %s: rc %d, want line %s\n%s%s", backend, c.use, rc, c.want, out, stderr.String())
			}
		}
	}
}

// `?.` follows an optional pointer inside `unsafe`, and through a read-only variable.
func TestOptionalPointerUses(t *testing.T) {
	t.Parallel()
	got := runInlineStrict(t, "optional_pointer_uses", `define Shape interface [area: fn(self) int, grow: fn(&self)]
define Sq struct [n: int, tag: string]
bind Sq.area = fn(self) int: self.n * self.n
bind Sq.grow = fn(&self): { self.n += 1 }
define In struct [m: int]
bind In.set = fn(&self, v: int): { self.m = v }
define Box struct [n: int, inn: In]
bind Box.bump = fn(&self) int: { self.n += 1; self.n }
define H scoped struct [r: Ref[Box], o?: ?Ref[Box]]
bind H.bump = fn(self): { let _ = self.r.bump(); let _ = self.o?.bump(); self.o?.inn.set(self.o?.inn.m ?? 0) }
bind change = fn(o?: ?Ref[Box], v: int): { let _ = o?.bump(); o?.inn.set(v) }
bind main = fn(): {
	let sq = Sq[n: 3, tag: "t"]
	let r?: ?Ref[Sq] = &sq
	println("${(unsafe r?)?.n ?? 0} ${(unsafe r?)?.area() ?? 0} ${(unsafe r?)?.tag.len() ?? 0}")
	(unsafe r?)?.grow()
	println(r?.n ?? 0)
	let sh: Shape = Sq[n: 4, tag: "u"]
	let q?: ?Ref[Shape] = &sh
	println("${q?.area() ?? 0} ${(unsafe q?)?.area() ?? 0}")
	(unsafe q?)?.grow()
	println(q?.area() ?? 0)
	let b = Box[n: 1, inn: In[m: 2]]
	{
		let br = &b
		change(br, 7)
		change(none, 8)
		H[r: br, o?: br].bump()
	}
	println("${b.n} ${b.inn.m}")
}
`, false)
	if want := "3 9 1\n4\n16 16\n25\n4 7\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
