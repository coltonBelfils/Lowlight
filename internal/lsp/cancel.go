package lsp

import (
	"encoding/json"
	"sync"
)

// inbox reads client messages ahead of the message loop, so a `$/cancelRequest` is seen while
// an earlier request is still being answered.
type inbox struct {
	mu        sync.Mutex
	ready     *sync.Cond
	queue     []*RequestMessage
	err       error           // why reading stopped, delivered once the queue is empty
	cancelled map[string]bool // unanswered request id (raw JSON) -> cancelled by the client
}

func newInbox() *inbox {
	in := &inbox{cancelled: make(map[string]bool)}
	in.ready = sync.NewCond(&in.mu)
	return in
}

// readFrom queues messages from conn until it fails or closes.
func (in *inbox) readFrom(conn *Conn) {
	for {
		msg, err := conn.ReadMessage()
		in.mu.Lock()
		switch {
		case err != nil:
			in.err = err
		case msg.Method == "$/cancelRequest":
			var params struct {
				ID json.RawMessage `json:"id"`
			}
			if json.Unmarshal(msg.Params, &params) == nil {
				if _, unanswered := in.cancelled[string(params.ID)]; unanswered {
					in.cancelled[string(params.ID)] = true
				}
			}
		default:
			if msg.ID != nil && msg.Method != "" {
				in.cancelled[string(*msg.ID)] = false
			}
			in.queue = append(in.queue, msg)
		}
		in.ready.Signal()
		in.mu.Unlock()
		if err != nil {
			return
		}
	}
}

// next waits for the next message.
func (in *inbox) next() (*RequestMessage, error) {
	in.mu.Lock()
	defer in.mu.Unlock()
	for len(in.queue) == 0 {
		if in.err != nil {
			return nil, in.err
		}
		in.ready.Wait()
	}
	msg := in.queue[0]
	in.queue[0] = nil
	in.queue = in.queue[1:]
	return msg, nil
}

func (in *inbox) isCancelled(id string) bool {
	in.mu.Lock()
	defer in.mu.Unlock()
	return in.cancelled[id]
}

func (in *inbox) answered(id string) {
	in.mu.Lock()
	delete(in.cancelled, id)
	in.mu.Unlock()
}

// requestCancelled is the panic value that unwinds a cancelled request to handleMessage.
type requestCancelled struct{}

// stopIfCancelled abandons the request being handled if the client cancelled it. Only the
// message loop calls it, and never while holding a lock without a deferred unlock.
func (s *Server) stopIfCancelled() {
	if s.currentReq != "" && s.inbox.isCancelled(s.currentReq) {
		panic(requestCancelled{})
	}
}
