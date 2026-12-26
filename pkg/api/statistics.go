package api

import (
	"net/http"
	"strconv"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

// maxStatistics is the most entries one request returns.
const maxStatistics = 5000

func (s *Server) GetStatistics(c echo.Context, streamID StreamId, params GetStatisticsParams) error {
	ctx := c.Request().Context()
	st, err := s.store.GetStream(ctx, streamID)
	if err != nil {
		return err
	}
	zone, err := time.LoadLocation(st.Timezone)
	if err != nil {
		zone = time.UTC
	}
	interval := string(valueOr(params.Interval, Day))
	group := string(valueOr(params.GroupBy, ""))
	to := valueOr(params.To, time.Now())
	from := to.Add(-24 * time.Hour)
	switch interval {
	case "day":
		from = to.AddDate(0, 0, -30)
	case "month":
		from = to.AddDate(-1, 0, 0)
	}
	from = valueOr(params.From, from)
	if !from.Before(to) {
		return badRequest(i18n.ErrStatisticsRange)
	}

	// One more than allowed tells that sums would be cut off.
	rows, err := s.store.ListenerStats(ctx, streamID, from, to, interval, group, maxStatistics+1)
	if err != nil {
		return err
	}
	if len(rows) > maxStatistics {
		return badRequest(i18n.ErrStatisticsSize)
	}
	items := make([]StatisticsEntry, 0, len(rows))
	for _, r := range rows {
		items = append(items, toStatisticsEntry(r, group, zone))
	}
	return c.JSON(http.StatusOK, map[string]any{"items": items})
}

func toStatisticsEntry(r storage.ListenerStat, group string, zone *time.Location) StatisticsEntry {
	entry := StatisticsEntry{
		Start:              r.Start.In(zone),
		Sessions:           r.Sessions,
		Seconds:            r.Seconds,
		Bytes:              r.Bytes,
		PeakListeners:      r.Peak,
		UniqueListeners:    r.Listeners,
		ReturningListeners: r.Returning,
	}
	switch group {
	case "country":
		entry.Country = &r.Group
	case "format":
		entry.Format = &r.Group
	case "bitrate":
		if kbit, err := strconv.Atoi(r.Group); err == nil {
			entry.Bitrate = &kbit
		}
	}
	return entry
}
