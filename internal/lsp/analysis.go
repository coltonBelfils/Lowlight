package lsp

import (
	"sync"
	"time"
)

// analysisDebounce is how long a document must go without edits before it is analyzed.
var analysisDebounce = 150 * time.Millisecond

// analysisQueue holds the open documents waiting for background analysis. The message loop
// adds to it and one worker drains it, so typing never waits for a semantic check.
//
// Lock order: Server.checkMu, then Server.publishMu, then Server.mu or analysisQueue.mu.
type analysisQueue struct {
	mu      sync.Mutex
	pending map[string]queuedAnalysis // canonical abs path
	nextSeq int
	wake    chan struct{}
}

type queuedAnalysis struct {
	due time.Time
	seq int // keeps documents that are due together in scheduling order
}

func newAnalysisQueue() *analysisQueue {
	return &analysisQueue{pending: make(map[string]queuedAnalysis), wake: make(chan struct{}, 1)}
}

// add schedules path to run after delay, replacing an earlier schedule for it.
func (q *analysisQueue) add(path string, delay time.Duration) {
	q.mu.Lock()
	q.nextSeq++
	q.pending[path] = queuedAnalysis{due: time.Now().Add(delay), seq: q.nextSeq}
	q.mu.Unlock()
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *analysisQueue) remove(path string) {
	q.mu.Lock()
	delete(q.pending, path)
	q.mu.Unlock()
}

// takeDue removes and returns the first document that is due. When none is, wait is the time
// until the next one, or negative if the queue is empty.
func (q *analysisQueue) takeDue() (path string, wait time.Duration) {
	q.mu.Lock()
	defer q.mu.Unlock()
	now := time.Now()
	var next time.Time
	bestSeq := 0
	for p, a := range q.pending {
		if next.IsZero() || a.due.Before(next) {
			next = a.due
		}
		if !a.due.After(now) && (path == "" || a.seq < bestSeq) {
			path, bestSeq = p, a.seq
		}
	}
	if path != "" {
		delete(q.pending, path)
		return path, 0
	}
	if next.IsZero() {
		return "", -1
	}
	return "", next.Sub(now)
}

// scheduleAnalysis queues an open Lowlight document for background analysis.
func (s *Server) scheduleAnalysis(path string, delay time.Duration) {
	if isLowlightSourcePath(path) {
		s.analysis.add(path, delay)
	}
}

// runAnalysisWorker analyzes queued documents until stop is closed.
func (s *Server) runAnalysisWorker(stop <-chan struct{}) {
	for {
		select {
		case <-stop:
			return
		default:
		}
		path, wait := s.analysis.takeDue()
		if path != "" {
			s.analyzeInBackground(path)
			continue
		}
		var timer *time.Timer
		var due <-chan time.Time
		if wait >= 0 {
			timer = time.NewTimer(wait)
			due = timer.C
		}
		select {
		case <-stop:
		case <-s.analysis.wake:
		case <-due:
		}
		if timer != nil {
			timer.Stop()
		}
	}
}

func (s *Server) analyzeInBackground(path string) {
	defer func() {
		if r := recover(); r != nil {
			s.conn.logf("panic analyzing %s: %v", path, r)
		}
	}()
	s.ensureAnalyzed(path)
}

// ensureAnalyzed checks the open document at path and publishes its diagnostics, unless that
// already happened for its current text. Requests call it to run a pending analysis right
// away, or to wait for one the worker has started.
func (s *Server) ensureAnalyzed(path string) {
	s.checkMu.Lock()
	defer s.checkMu.Unlock()
	s.mu.RLock()
	src, open := s.docs[path]
	current := s.cachedProgs[path] != nil && s.cachedProgSrc[path] == src
	s.mu.RUnlock()
	if !open || current {
		return
	}
	if !s.analyzeAndPublish(path) {
		// Something changed during the check. A changed document is queued already; this one
		// may only depend on what changed, and nothing cached says so yet.
		if s.isDocOpen(path) {
			s.analysis.add(path, s.debounce)
		}
	}
}

// openDocHasText reports whether abs is an open Lowlight document whose buffer is src.
func (s *Server) openDocHasText(abs, src string) bool {
	if !isLowlightSourcePath(abs) {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	text, ok := s.docs[abs]
	return ok && text == src
}
