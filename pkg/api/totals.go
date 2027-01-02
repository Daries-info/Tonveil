package api

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

// totalsRetry is the pause after a round which failed.
const totalsRetry = 30 * time.Second

// playlistTotals reads the stored values and asks for a new round if one of
// them is missing or outdated.
func (s *Server) playlistTotals(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]storage.PlaylistTotal, error) {
	totals, err := s.store.PlaylistTotals(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		if !totals[id].Current {
			select {
			case s.totalsWake <- struct{}{}:
			default: // already asked
			}
			break
		}
	}
	return totals, nil
}

// refreshTotals computes playlist values in the background until ctx ends: at
// the start, when a read asks for it and every hour.
func (s *Server) refreshTotals(ctx context.Context) {
	hourly := time.NewTicker(time.Hour)
	defer hourly.Stop()
	for {
		started := time.Now()
		err := s.store.RefreshTotals(ctx)
		if ctx.Err() != nil {
			return
		}
		// Rest at least as long as the round took: during an import the
		// values change all the time.
		pause := max(time.Since(started), s.totalsPause)
		if err != nil {
			s.log.Error(s.lang.T(i18n.LogTotalsFailed), "error", err)
			pause = max(pause, totalsRetry)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
		select {
		case <-ctx.Done():
			return
		case <-s.totalsWake:
		case <-hourly.C:
		}
	}
}
