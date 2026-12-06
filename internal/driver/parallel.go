package driver

import (
	"bytes"
	"io"
	"sync"
)

// ccSlots bounds compiler processes across every concurrent build in this process
// (package tests building in parallel each compile Phase 1 units in parallel too).
var (
	ccSlotsOnce sync.Once
	ccSlots     chan struct{}
)

func acquireCCSlot() {
	ccSlotsOnce.Do(func() { ccSlots = make(chan struct{}, maxParallelCompiles()) })
	ccSlots <- struct{}{}
}

func releaseCCSlot() { <-ccSlots }

// unitOutput is one package's captured test output, replayed in candidate order.
type unitOutput struct {
	stdout, stderr bytes.Buffer
}

// runOrdered runs work(i) for i in [0, n) on up to jobs goroutines. Each call writes
// into its own unitOutput; outputs are copied to stdout/stderr strictly in index order
// as soon as every earlier index has finished, and done(i) runs (serially, in order)
// right after unit i is flushed. Output is therefore identical to a serial run.
func runOrdered(n, jobs int, stdout, stderr io.Writer, work func(i int, out *unitOutput), done func(i int)) {
	if jobs < 1 {
		jobs = 1
	}
	outs := make([]*unitOutput, n)
	finished := make([]chan struct{}, n)
	for i := range finished {
		finished[i] = make(chan struct{})
		outs[i] = &unitOutput{}
	}
	sem := make(chan struct{}, jobs)
	go func() {
		for i := 0; i < n; i++ {
			sem <- struct{}{}
			go func(i int) {
				defer func() { <-sem; close(finished[i]) }()
				work(i, outs[i])
			}(i)
		}
	}()
	for i := 0; i < n; i++ {
		<-finished[i]
		if stdout != nil {
			_, _ = stdout.Write(outs[i].stdout.Bytes())
		}
		if stderr != nil {
			_, _ = stderr.Write(outs[i].stderr.Bytes())
		}
		outs[i] = nil
		if done != nil {
			done(i)
		}
	}
}
