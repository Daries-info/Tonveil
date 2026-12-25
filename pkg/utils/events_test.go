package utils

import (
	"testing"

	"github.com/google/uuid"
)

func TestSlowSubscriberIsDropped(t *testing.T) {
	hub := NewHub()
	slow := hub.Subscribe(uuid.New(), nil)
	for range cap(slow.Events) + 1 {
		hub.Publish(Event{Type: "stream.updated"})
	}
	select {
	case <-slow.Done:
	default:
		t.Fatal("a subscriber with a full buffer must be dropped")
	}
	if !slow.Lagged() {
		t.Error("the reason must be distinguishable from a revoked key")
	}

	revoked := hub.Subscribe(uuid.New(), nil)
	hub.Drop(revoked.KeyID)
	<-revoked.Done
	if revoked.Lagged() {
		t.Error("a revoked key did not lag")
	}
}
