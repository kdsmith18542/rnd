package events

import (
	"sync"
	"time"

	"github.com/kdsmith18542/rnd/internal/model"
)

// Hub is a small in-process pub/sub bus used to fan agent events out to SSE clients.
type Hub struct {
	mu   sync.RWMutex
	subs map[chan model.Event]struct{}
}

func NewHub() *Hub {
	return &Hub{subs: make(map[chan model.Event]struct{})}
}

// Publish sends an event to all subscribers without blocking. Slow subscribers drop events.
func (h *Hub) Publish(ev model.Event) {
	if ev.Time.IsZero() {
		ev.Time = time.Now()
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	for ch := range h.subs {
		select {
		case ch <- ev:
		default:
		}
	}
}

// Emit is a convenience helper for building events.
func (h *Hub) Emit(typ, sessionID, projectID string, data map[string]any) {
	h.Publish(model.Event{Type: typ, SessionID: sessionID, ProjectID: projectID, Data: data})
}

// Subscribe returns a channel of events and an unsubscribe function.
func (h *Hub) Subscribe() (chan model.Event, func()) {
	ch := make(chan model.Event, 512)
	h.mu.Lock()
	h.subs[ch] = struct{}{}
	h.mu.Unlock()
	unsub := func() {
		h.mu.Lock()
		if _, ok := h.subs[ch]; ok {
			delete(h.subs, ch)
			close(ch)
		}
		h.mu.Unlock()
	}
	return ch, unsub
}
