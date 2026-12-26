package utils

import (
	"sync"
	"time"

	"github.com/google/uuid"
)

// Event is something that happened, sent to WebSocket clients.
type Event struct {
	Type     string         `json:"type"`
	At       time.Time      `json:"at"`
	StreamID *uuid.UUID     `json:"stream_id,omitempty"`
	Data     map[string]any `json:"data"`
}

// Hub distributes events to all subscribers.
type Hub struct {
	mu     sync.Mutex
	subs   map[*Subscription]struct{}
	closed bool
}

// Subscription is the subscription of one API key.
type Subscription struct {
	// KeyID is uuid.Nil for the admin key from .env.
	KeyID  uuid.UUID
	Events chan Event
	// Done is closed when the server ends the connection.
	Done chan struct{}

	lagged bool
	hub    *Hub
	once   sync.Once

	// nil = all streams
	streams map[uuid.UUID]bool
}

func NewHub() *Hub {
	return &Hub{subs: map[*Subscription]struct{}{}}
}

// Subscribe adds a subscriber. streams == nil means all streams.
func (h *Hub) Subscribe(keyID uuid.UUID, streams []uuid.UUID) *Subscription {
	s := &Subscription{
		KeyID:   keyID,
		Events:  make(chan Event, 64),
		Done:    make(chan struct{}),
		hub:     h,
		streams: streamSet(streams),
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		s.close()
		return s
	}
	h.subs[s] = struct{}{}
	return s
}

// SetStreams changes the streams a subscription can see.
func (s *Subscription) SetStreams(streams []uuid.UUID) {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	s.streams = streamSet(streams)
}

// Cancel removes the subscription.
func (s *Subscription) Cancel() {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	delete(s.hub.subs, s)
	s.close()
}

// Lagged reports whether the subscription ended because the client could not
// keep up. Read it only after Done is closed.
func (s *Subscription) Lagged() bool { return s.lagged }

func (s *Subscription) close() {
	s.once.Do(func() { close(s.Done) })
}

// Publish distributes an event. Events without a stream only reach
// unrestricted keys. A subscriber that cannot keep up is removed. A nil hub
// has no subscribers.
func (h *Hub) Publish(e Event) {
	if h == nil {
		return
	}
	if e.At.IsZero() {
		e.At = time.Now().UTC()
	}
	if e.Data == nil {
		e.Data = map[string]any{}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs {
		if s.streams != nil && (e.StreamID == nil || !s.streams[*e.StreamID]) {
			continue
		}
		select {
		case s.Events <- e:
		default:
			s.lagged = true
			delete(h.subs, s)
			s.close()
		}
	}
}

// Drop ends all subscriptions of a key.
func (h *Hub) Drop(keyID uuid.UUID) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs {
		if s.KeyID == keyID {
			delete(h.subs, s)
			s.close()
		}
	}
}

// Close ends all subscriptions; new ones are closed immediately.
func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for s := range h.subs {
		delete(h.subs, s)
		s.close()
	}
}

func streamSet(ids []uuid.UUID) map[uuid.UUID]bool {
	if ids == nil {
		return nil
	}
	set := make(map[uuid.UUID]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	return set
}
