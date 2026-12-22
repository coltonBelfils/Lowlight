package tests

import (
	"fmt"
	"strings"
	"testing"
)

const stdFormatSample = `import "std/sync"
import "std/channel"
import "std/collections"

// Not std's BitSet: shown as a plain struct.
define BitSet struct [bits: int]

bind main = fn(): {
	let counter = sync.Atomic[int].new(41)
	let flag = sync.Atomic[bool].new(true)
	let guarded = sync.Mutex[[int]].new([1, 2])
	let shared = sync.RwLock[string].new("text")
	let cell = sync.OnceCell[int].new()
	let empty_cell = sync.OnceCell[int].new()
	let _ = cell.get_or_init(cl() int: 7)
	let lazy = sync.Lazy[string].new(cl() string: "computed")
	let idle = sync.Lazy[string].new(cl() string: "never")
	let _ = lazy.get()
	let tx, rx = unpack channel.bounded[int](4)
	tx.send(10): default panic
	tx.send(20): default panic
	let _ = rx.recv()
	tx.send(30): default panic
	let tx2, rx2 = unpack channel.unbounded[int]()
	tx2.send(5): default panic
	{ let gone = own tx2 }
	let arena = Arena.new()
	let r = arena.alloc(+[1, 2])
	let d = collections.Deque[int].new()
	d.push_back(2)
	d.push_back(3)
	d.push_front(1)
	let q = collections.Queue[string].new()
	q.push("a")
	q.push("b")
	let pq = collections.PriorityQueue[int].new(cl(a: int, b: int) int: a - b)
	pq.push(5)
	pq.push(1)
	pq.push(3)
	let bits = collections.BitSet.new()
	let _ = bits.insert(3)
	let _ = bits.insert(70)
	let mine = BitSet[bits: 9]
	let tree = collections.BTreeMap[string, int].new()
	for(k in ["m", "c", "x", "a", "e", "q", "z", "b", "d", "f", "g", "h", "i", "j"]): tree.insert(k.copy(), k.len())
	let names = collections.StringInterner.new()
	let _ = names.intern("alpha")
	let _ = names.intern("beta")
	lock(&g in guarded): {
		println("${counter.load()} ${flag.load()} ${r.0} ${d.len()} ${q.len()} ${pq.len()} ${tree.len()} ${g.len()} ${mine.bits}") //stop
	}
	println("${lock(s in shared): s.len()} ${idle.get().len()} ${empty_cell.get() == none} ${rx2.recv() ?? 0}")
}
`

// Each std type that has a formatter, as `frame variable` prints it.
func TestDebuggerStdFormatters(t *testing.T) {
	lldbPath(t)
	bin, _ := buildDebug(t, stdFormatSample)
	vars := []string{"counter", "flag", "guarded", "shared", "cell", "empty_cell", "lazy", "idle", "tx", "rx", "rx2",
		"arena", "d", "q", "pq", "bits", "mine", "tree", "names"}
	out := runLLDB(t, bin, fmt.Sprintf("breakpoint set -f app.ll -l %d", lineOf(t, stdFormatSample, "//stop")), "run",
		loadFormatters(t), "frame variable "+strings.Join(vars, " "))
	treeKeys := ""
	for _, k := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "m", "q", "x", "z"} {
		treeKeys += fmt.Sprintf("  [%q] = 1\n", k)
	}
	for _, c := range []struct{ name, want string }{
		{"Atomic", "(Atomic[int]) counter = 41\n(Atomic[bool]) flag = true\n"},
		{"Mutex", "(Mutex[[int]]) guarded = locked by main: len 2 {\n  [0] = 1\n  [1] = 2\n}\n"},
		{"RwLock", "(RwLock[string]) shared = unlocked: \"text\"\n"},
		{"OnceCell", "(OnceCell[int]) cell = 7\n(OnceCell[int]) empty_cell = empty\n"},
		{"Lazy", "(Lazy[string]) lazy = \"computed\"\n(Lazy[string]) idle = not computed yet\n"},
		{"Sender", "(Sender[int]) tx = 2 of 4 queued {\n  [0] = 20\n  [1] = 30\n}\n"},
		{"Receiver", "(Receiver[int]) rx = 2 of 4 queued {\n  [0] = 20\n  [1] = 30\n}\n(Receiver[int]) rx2 = 1 queued, closed {\n  [0] = 5\n}\n"},
		{"Arena", "(Arena) arena = 16 bytes in 1 chunk\n"},
		{"Deque", "(Deque[int]) d = len 3 {\n  [0] = 1\n  [1] = 2\n  [2] = 3\n}\n"},
		{"Queue", "(Queue[string]) q = len 2 {\n  [0] = \"a\"\n  [1] = \"b\"\n}\n"},
		{"PriorityQueue", "(PriorityQueue[int]) pq = len 3, next 1 {\n"},
		{"BitSet", "(BitSet) bits = len 2 {3, 70}\n(BitSet) mine = {\n  bits = 9\n}\n"},
		{"BTreeMap", "(BTreeMap[string, int]) tree = len 14 {\n" + treeKeys + "}\n"},
		{"StringInterner", "(StringInterner) names = len 2 {\n  [0] = \"alpha\"\n  [1] = \"beta\"\n}\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if !strings.Contains(out, c.want) {
				t.Errorf("no\n%s\nin:\n%s", c.want, out)
			}
		})
	}
}
