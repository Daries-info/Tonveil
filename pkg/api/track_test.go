package api

import (
	"testing"

	"github.com/google/uuid"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/stream"
)

// playing runs a jingle with a title prepared.
type playing struct{ idleRuntime }

func (playing) Status(storage.Stream) stream.Status {
	return stream.Status{
		Running: true, Program: stream.ProgramAutoDJ, DJ: stream.DJStatus{State: stream.DJNone},
		Track: &stream.TrackStatus{TrackInfo: stream.TrackInfo{
			PlaybackID: uuid.New(), MediaID: uuid.New(), MediaType: storage.TypeJingle, Source: "insert",
		}},
		Next: &stream.TrackInfo{
			PlaybackID: uuid.New(), MediaID: uuid.New(), MediaType: storage.TypeMusic, Source: "autodj",
		},
	}
}

func TestStatusNamesTheMediaType(t *testing.T) {
	s := startServer(t, func(o *Options) { o.Runtime = playing{} })
	admin := s.admin()
	status := s.must(200, "GET", "/streams/"+s.newStream(admin, "one").str("id")+"/status", admin, nil)
	for field, want := range map[string]string{"track": storage.TypeJingle, "next": storage.TypeMusic} {
		if track, _ := status.body[field].(map[string]any); track["media_type"] != want {
			t.Errorf("%s: %s", field, status.raw)
		}
	}
}
