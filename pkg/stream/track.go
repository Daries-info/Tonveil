package stream

import (
	"time"

	"github.com/google/uuid"
)

// TrackInfo describes a title of the library.
type TrackInfo struct {
	MediaID uuid.UUID
	Artist  string
	Title   string
	// Display is what listeners see; empty means the name of the stream.
	Display string
	// Duration is the playing time after all cuts.
	Duration time.Duration
	// Offset is how much of it was played before, by a title that continues.
	Offset time.Duration
}

// Track is a prepared title. Only the loop of a stream reads it; no method may
// block.
type Track interface {
	Info() TrackInfo
	// Read fills out with the next audio and returns the number of frames.
	// done says that no further audio follows.
	Read(out []float32) (frames int, done bool)
	// Close releases the title.
	Close()
}

// EventKind says what happened on a stream.
type EventKind int

const (
	// TrackStarted: a title went on air.
	TrackStarted EventKind = iota
	// TrackProgress reports the position every few seconds.
	TrackProgress
	// TrackEnded: a title left the air for good.
	TrackEnded
	// DJTitle: a DJ sends and the title changed.
	DJTitle
	// StreamStopping: the stream stops while a title is on air.
	StreamStopping
	// DJTookOver: a DJ is on air instead of the titles.
	DJTookOver
)

// Event is something the AutoDJ records.
type Event struct {
	Kind  EventKind
	Track TrackInfo
	// Played is how much of the title was on air.
	Played time.Duration
	// Title and DJName belong to DJTitle.
	Title, DJName string
	At            time.Time
}

// Feeder supplies the titles of one running stream. All methods are called by
// the loop of the stream and return at once, except Close.
type Feeder interface {
	// Take hands over the prepared title, or nil if none is ready or the
	// AutoDJ is off. The next one is prepared then.
	Take() Track
	// Next describes the prepared title.
	Next() (TrackInfo, bool)
	// Report passes on an event.
	Report(Event)
	// Close saves the state and ends; called after the loop stopped.
	Close()
}

// AutoDJ creates the feeder of a stream that starts.
type AutoDJ interface {
	Attach(s *Stream) Feeder
}

// progressEvery is how often the position of a title is reported.
const progressEvery = 10 * time.Second
