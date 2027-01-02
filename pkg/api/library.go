package api

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"

	"github.com/Daries-info/Tonveil/pkg/library"
	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

const (
	// defaultReserveMB is left free on a location unless set otherwise.
	defaultReserveMB = 1024
)

// uploadIdle ends an upload that makes no progress; tests shorten it.
var uploadIdle = time.Minute

func (s *Server) toLocation(c echo.Context, l storage.Location) (Location, error) {
	ctx := c.Request().Context()
	// Asked first: a check that is over has stored its result, which the row
	// read before may not have yet.
	progress, running := s.library.Checking(l.ID)
	if !running {
		fresh, err := s.store.GetLocation(ctx, l.ID)
		if err != nil && !errors.Is(err, storage.ErrNotFound) {
			return Location{}, err
		}
		if err == nil {
			l = fresh
		}
	}
	count, err := s.store.LocationMediaCount(ctx, l.ID)
	if err != nil {
		return Location{}, err
	}
	info := s.library.Info(ctx, l)
	result := Location{
		Id:          l.ID,
		Name:        l.Name,
		Path:        l.Path,
		ReserveMb:   l.ReserveBytes >> 20,
		Available:   info.Available,
		FreeBytes:   info.FreeBytes,
		TotalBytes:  info.TotalBytes,
		MediaCount:  count,
		LastCheckAt: nullableOf(utc(l.LastCheckAt)),
	}
	if l.LastCheck != nil {
		result.LastCheck = &l.LastCheck
	}
	if running {
		current := progress.Map()
		result.Checking, result.LastCheck = true, &current
	}
	return result, nil
}

func (s *Server) answerLocation(c echo.Context, status int, l storage.Location) error {
	result, err := s.toLocation(c, l)
	if err != nil {
		return err
	}
	return c.JSON(status, result)
}

func (s *Server) ListLocations(c echo.Context) error {
	locations, err := s.store.ListLocations(c.Request().Context())
	if err != nil {
		return err
	}
	items := make([]Location, 0, len(locations))
	for _, l := range locations {
		item, err := s.toLocation(c, l)
		if err != nil {
			return err
		}
		items = append(items, item)
	}
	return c.JSON(http.StatusOK, map[string]any{"items": items})
}

func (s *Server) CreateLocation(c echo.Context) error {
	req, err := decode[LocationCreate](c)
	if err != nil {
		return err
	}
	name, err := notBlank("name", req.Name)
	if err != nil {
		return err
	}
	// Two folders must not be checked for overlap at the same time.
	s.configMu.Lock()
	defer s.configMu.Unlock()

	ctx := c.Request().Context()
	others, imports, err := s.folders(ctx)
	if err != nil {
		return err
	}
	location, err := s.library.PrepareLocation(ctx, storage.Location{
		ID:           uuid.New(),
		Name:         name,
		Path:         req.Path,
		ReserveBytes: valueOr(req.ReserveMb, defaultReserveMB) << 20,
	}, others, imports, true)
	if err != nil {
		return err
	}
	var created storage.Location
	err = s.store.InTx(ctx, func(q storage.Queries) error {
		var err error
		if created, err = q.CreateLocation(ctx, location); err != nil {
			return err
		}
		return audit(ctx, q, c, "location.create", "location", created.ID.String(), map[string]any{"after": created})
	})
	if err != nil {
		s.library.ForgetLocation(ctx, location)
		return err
	}
	return s.answerLocation(c, http.StatusCreated, created)
}

// folders returns every directory that is in use.
func (s *Server) folders(ctx context.Context) ([]storage.Location, []storage.ImportFolder, error) {
	locations, err := s.store.ListLocations(ctx)
	if err != nil {
		return nil, nil, err
	}
	imports, err := s.store.ListImportFolders(ctx)
	return locations, imports, err
}

// claim keeps a folder from being used while it is changed or removed.
func (s *Server) claim(id uuid.UUID) (release func(), err error) {
	release, ok := s.library.Claim(id)
	if !ok {
		return nil, fail(http.StatusServiceUnavailable, codeBusy, i18n.ErrFolderBusy)
	}
	return release, nil
}

func (s *Server) UpdateLocation(c echo.Context, locationID LocationId) error {
	req, err := decode[LocationUpdate](c)
	if err != nil {
		return err
	}
	if err := trimOptional("name", req.Name); err != nil {
		return err
	}
	s.configMu.Lock()
	defer s.configMu.Unlock()

	ctx := c.Request().Context()
	old, err := s.store.GetLocation(ctx, locationID)
	if err != nil {
		return err
	}
	release, err := s.claim(locationID)
	if err != nil {
		return err
	}
	defer release()
	next := old
	next.Name = valueOr(req.Name, old.Name)
	next.Path = valueOr(req.Path, old.Path)
	if req.ReserveMb != nil {
		next.ReserveBytes = *req.ReserveMb << 20
	}
	checked := next.Path != old.Path
	if checked {
		others, imports, err := s.folders(ctx)
		if err != nil {
			return err
		}
		if next, err = s.library.PrepareLocation(ctx, next, others, imports, true); err != nil {
			return err
		}
	}
	err = s.store.InTx(ctx, func(q storage.Queries) error {
		if err := q.UpdateLocation(ctx, next); err != nil {
			return err
		}
		changes := diff(old, next)
		if len(changes) == 0 {
			return nil
		}
		return audit(ctx, q, c, "location.update", "location", locationID.String(), changes)
	})
	if err != nil {
		// The marker just written into a new directory belongs to nothing.
		if next.Path != old.Path {
			s.library.ForgetLocation(ctx, next)
		}
		return err
	}
	if checked {
		// The marker of the old directory is of no use any more.
		if next.Path != old.Path {
			s.library.ForgetLocation(ctx, old)
		}
		s.library.Wake()
		s.changed()
	}
	return s.answerLocation(c, http.StatusOK, next)
}

func (s *Server) DeleteLocation(c echo.Context, locationID LocationId, params DeleteLocationParams) error {
	s.configMu.Lock()
	defer s.configMu.Unlock()

	ctx := c.Request().Context()
	old, err := s.store.GetLocation(ctx, locationID)
	if err != nil {
		return err
	}
	release, err := s.claim(locationID)
	if err != nil {
		return err
	}
	defer release()
	err = s.store.InTx(ctx, func(q storage.Queries) error {
		// No title can be added between counting and deleting.
		if err := q.LockLocation(ctx, locationID); err != nil {
			return err
		}
		count, err := q.LocationMediaCount(ctx, locationID)
		if err != nil {
			return err
		}
		if count > 0 && !valueOr(params.RemoveMedia, false) {
			return fail(http.StatusConflict, codeNotEmpty, i18n.ErrLocationNotEmpty)
		}
		if err := q.DeleteLocation(ctx, locationID); err != nil {
			return err
		}
		return audit(ctx, q, c, "location.delete", "location", locationID.String(),
			map[string]any{"before": old, "titles": count})
	})
	if err != nil {
		return err
	}
	s.library.ForgetLocation(ctx, old)
	s.changed()
	return c.NoContent(http.StatusNoContent)
}

func (s *Server) CheckLocation(c echo.Context, locationID LocationId) error {
	// The location must not be changed between reading it and starting.
	s.configMu.Lock()
	defer s.configMu.Unlock()
	ctx := c.Request().Context()
	location, err := s.store.GetLocation(ctx, locationID)
	if err != nil {
		return err
	}
	if err := s.library.Check(ctx, location); err != nil {
		return err
	}
	s.recordAction(c, "location.check", "location", locationID.String(), nil)
	return c.NoContent(http.StatusAccepted)
}

func toMedia(m storage.Media) Media {
	categories := m.CategoryIDs
	if categories == nil {
		categories = []uuid.UUID{}
	}
	missing := []MediaMissingFields{}
	for _, field := range m.MissingFields() {
		missing = append(missing, MediaMissingFields(field))
	}
	return Media{
		OriginalName:  m.OriginalName,
		MissingFields: missing,
		Id:            m.ID,
		LocationId:    m.LocationID,
		Path:          m.Path,
		Size:          m.Size,
		Type:          MediaType(m.Type),
		State:         MediaState(m.State),
		Title:         m.Title,
		Artist:        m.Artist,
		Album:         m.Album,
		Genre:         m.Genre,
		Year:          nullableOf(m.Year),
		DurationMs:    m.DurationMS,
		StartCutMs:    nullableOf(m.StartCutMS),
		EndCutMs:      nullableOf(m.EndCutMS),
		AudioStartMs:  nullableOf(m.AudioStartMS),
		AudioEndMs:    nullableOf(m.AudioEndMS),
		LoudnessLufs:  nullableOf(m.LoudnessLUFS),
		PeakDb:        nullableOf(m.PeakDB),
		Error:         m.Error,
		CategoryIds:   categories,
		RotationLevel: RotationLevel(m.RotationLevel),
		CreatedAt:     m.CreatedAt.UTC(),
		UpdatedAt:     m.UpdatedAt.UTC(),
	}
}

func (s *Server) ListMedia(c echo.Context, params ListMediaParams) error {
	filter := storage.MediaFilter{
		Text:       valueOr(params.Q, ""),
		CategoryID: params.CategoryId,
		Limit:      valueOr(params.Limit, 100),
		Offset:     valueOr(params.Offset, 0),
	}
	if params.Type != nil {
		filter.Type = string(*params.Type)
	}
	if params.State != nil {
		filter.State = string(*params.State)
	}
	filter.NoArtist = valueOr(params.WithoutArtist, false)
	filter.CategoryIDs = valueOr(params.CategoryIds, nil)
	if params.Sort != nil {
		filter.Sort = string(*params.Sort)
	}
	filter.Desc = params.Order != nil && *params.Order == Desc
	media, total, err := s.store.SearchMedia(c.Request().Context(), filter)
	if err != nil {
		return err
	}
	page := MediaPage{Items: make([]Media, 0, len(media)), Total: total.Count, TotalDurationMs: total.DurationMS}
	for _, m := range media {
		page.Items = append(page.Items, toMedia(m))
	}
	return c.JSON(http.StatusOK, page)
}

func (s *Server) GetMedia(c echo.Context, mediaID MediaId) error {
	m, err := s.store.GetMedia(c.Request().Context(), mediaID)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, toMedia(m))
}

// patient reads a request body that may take long: as long as data keeps
// coming, neither the read nor the write limit of the server applies.
type patient struct {
	body io.Reader
	rc   *http.ResponseController
}

func (p patient) Read(b []byte) (int, error) {
	extend(p.rc)
	return p.body.Read(b)
}

// extend moves both limits of the connection. It does nothing where the server
// does not support that.
func extend(rc *http.ResponseController) {
	_ = rc.SetReadDeadline(time.Now().Add(uploadIdle))
	_ = rc.SetWriteDeadline(time.Now().Add(2 * uploadIdle))
}

// swallow reads the rest of a refused upload. A client that sends without
// waiting for "100 Continue" would otherwise see a broken connection instead of
// the reason. Uploads larger than allowed are not read.
func (s *Server) swallow(c echo.Context) {
	req := c.Request()
	limit := int64(s.Settings().MaxUploadMB) << 20
	if req.Header.Get("Expect") != "" || req.ContentLength <= 0 || req.ContentLength > limit {
		return
	}
	rc := http.NewResponseController(c.Response())
	_, _ = io.Copy(io.Discard, patient{body: req.Body, rc: rc})
	extend(rc)
}

func (s *Server) UploadMedia(c echo.Context, params UploadMediaParams) error {
	err := s.uploadMedia(c, params)
	if err != nil {
		s.swallow(c)
	}
	return err
}

// checkFileBody checks the headers of a request whose body is an audio file.
func checkFileBody(req *http.Request) error {
	kind, _, err := mime.ParseMediaType(req.Header.Get("Content-Type"))
	if err != nil || (kind != "application/octet-stream" && !strings.HasPrefix(kind, "audio/")) {
		return fail(http.StatusUnsupportedMediaType, codeUnsupported, i18n.ErrMediaFormat)
	}
	if req.ContentLength < 0 {
		return fail(http.StatusLengthRequired, codeLengthRequired, i18n.ErrLengthRequired)
	}
	return nil
}

// keepAlive moves the deadlines of a connection while the server works on a
// file it has received completely.
func keepAlive(rc *http.ResponseController) (stop func()) {
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		tick := time.NewTicker(uploadIdle / 4)
		defer tick.Stop()
		for {
			extend(rc)
			select {
			case <-done:
				return
			case <-tick.C:
			}
		}
	})
	return func() { close(done); wg.Wait() }
}

func (s *Server) ReplaceMediaFile(c echo.Context, mediaID MediaId, params ReplaceMediaFileParams) error {
	err := s.replaceMediaFile(c, mediaID, params)
	if err != nil {
		s.swallow(c)
	}
	return err
}

func (s *Server) replaceMediaFile(c echo.Context, mediaID MediaId, params ReplaceMediaFileParams) error {
	req := c.Request()
	if err := checkFileBody(req); err != nil {
		return err
	}
	rc := http.NewResponseController(c.Response())
	extend(rc)
	m, err := s.library.Replace(req.Context(), library.Replacement{
		MediaID:  mediaID,
		Size:     req.ContentLength,
		Filename: params.Filename,
		Body:     patient{body: req.Body, rc: rc},
		Received: func() func() { return keepAlive(rc) },
		Commit: func(ctx context.Context, q storage.Queries, before, after storage.Media) error {
			return audit(ctx, q, c, "media.replace", "media", mediaID.String(), diff(before, after))
		},
	})
	extend(rc)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, toMedia(m))
}

func (s *Server) uploadMedia(c echo.Context, params UploadMediaParams) error {
	req := c.Request()
	if err := checkFileBody(req); err != nil {
		return err
	}
	upload := library.Upload{
		Size:       req.ContentLength,
		Filename:   params.Filename,
		Type:       storage.TypeMusic,
		LocationID: params.LocationId,
	}
	if params.Type != nil {
		upload.Type = string(*params.Type)
	}
	if params.CategoryIds != nil {
		// Before the file is read; a category deleted later fails the storing.
		known, err := s.store.CategoriesExist(req.Context(), *params.CategoryIds)
		if err != nil {
			return err
		}
		if !known {
			return invalidField("category_ids", "unknown", i18n.ErrUnknownReference, "category_ids")
		}
		upload.CategoryIDs = *params.CategoryIds
	}
	rc := http.NewResponseController(c.Response())
	upload.Body = patient{body: req.Body, rc: rc}
	upload.Received = func() func() { return keepAlive(rc) }
	ctx := req.Context()
	upload.Commit = func(ctx context.Context, q storage.Queries, m storage.Media) error {
		return audit(ctx, q, c, "media.upload", "media", m.ID.String(), map[string]any{"after": m})
	}
	extend(rc)
	m, err := s.library.Add(ctx, upload)
	// Probing and storing took time; the answer must still get out.
	extend(rc)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusCreated, toMedia(m))
}

// checkCuts rejects cuts that leave nothing of the title.
func checkCuts(m storage.Media) error {
	start, end := valueOr(m.StartCutMS, 0), valueOr(m.EndCutMS, 0)
	known := m.DurationMS > 0
	switch {
	case m.EndCutMS != nil && end <= start:
	case known && m.StartCutMS != nil && start >= m.DurationMS:
	case known && m.EndCutMS != nil && end > m.DurationMS:
	default:
		return nil
	}
	return badRequest(i18n.ErrCuts)
}

func (s *Server) UpdateMedia(c echo.Context, mediaID MediaId) error {
	req, err := decode[MediaUpdate](c)
	if err != nil {
		return err
	}
	if err := trimOptional("title", req.Title); err != nil {
		return err
	}
	ctx := c.Request().Context()
	var updated storage.Media
	err = s.store.InTx(ctx, func(q storage.Queries) error {
		old, err := q.LockMedia(ctx, mediaID)
		if err != nil {
			return err
		}
		next := old
		next.Title = valueOr(req.Title, old.Title)
		next.Artist = strings.TrimSpace(valueOr(req.Artist, old.Artist))
		next.Album = strings.TrimSpace(valueOr(req.Album, old.Album))
		next.Genre = strings.TrimSpace(valueOr(req.Genre, old.Genre))
		if req.Year.IsSpecified() {
			next.Year = pointerOf(req.Year)
		}
		if req.Type != nil {
			next.Type = string(*req.Type)
		}
		if req.StartCutMs.IsSpecified() {
			next.StartCutMS = pointerOf(req.StartCutMs)
		}
		if req.EndCutMs.IsSpecified() {
			next.EndCutMS = pointerOf(req.EndCutMs)
		}
		if req.StartCutMs.IsSpecified() || req.EndCutMs.IsSpecified() {
			if err := checkCuts(next); err != nil {
				return err
			}
		}
		// Filling in or removing the artist changes whether it can be played.
		if next.State == storage.StateReady || next.State == storage.StateNeedsInfo {
			next.State = next.StateFor()
		}
		if err := q.UpdateMedia(ctx, next); err != nil {
			return err
		}
		switch {
		case req.CategoryIds != nil:
			if err := q.SetMediaCategories(ctx, mediaID, *req.CategoryIds); err != nil {
				return err
			}
		// Only music is put into the default category by itself.
		case next.Type != old.Type && next.Type == storage.TypeMusic:
			if err := q.AddToDefaultCategory(ctx, mediaID); err != nil {
				return err
			}
		case next.Type != old.Type && old.Type == storage.TypeMusic:
			if err := q.RemoveFromDefaultCategory(ctx, mediaID); err != nil {
				return err
			}
		}
		if updated, err = q.GetMedia(ctx, mediaID); err != nil {
			return err
		}
		changes := diff(old, updated)
		if len(changes) == 0 {
			return nil
		}
		return audit(ctx, q, c, "media.update", "media", mediaID.String(), changes)
	})
	if err != nil {
		return err
	}
	s.changed()
	return c.JSON(http.StatusOK, toMedia(updated))
}

func (s *Server) DeleteMedia(c echo.Context, mediaID MediaId, params DeleteMediaParams) error {
	ctx := c.Request().Context()
	if valueOr(params.DeleteFile, false) {
		// Not while the file is being replaced.
		unlock := s.library.LockTitle(mediaID)
		defer unlock()
		m, err := s.store.GetMedia(ctx, mediaID)
		if err != nil {
			return err
		}
		// The file goes first: if that fails, nothing has changed.
		if err := s.library.DeleteFile(ctx, m); err != nil {
			return err
		}
		commit, cancel := committing(c)
		defer cancel()
		err = s.store.InTx(commit, func(q storage.Queries) error {
			if err := q.DeleteMedia(commit, mediaID); err != nil {
				return err
			}
			return audit(commit, q, c, "media.delete", "media", mediaID.String(),
				map[string]any{"before": m, "file_deleted": true})
		})
		if err != nil {
			return err
		}
		s.changed()
		return c.NoContent(http.StatusNoContent)
	}
	err := s.store.InTx(ctx, func(q storage.Queries) error {
		m, err := q.LockMedia(ctx, mediaID)
		if err != nil || m.State == storage.StateRemoved {
			return err
		}
		before := m
		m.State = storage.StateRemoved
		if err := q.UpdateMedia(ctx, m); err != nil {
			return err
		}
		if err := q.Withdraw(ctx, mediaID); err != nil {
			return err
		}
		return audit(ctx, q, c, "media.delete", "media", mediaID.String(), map[string]any{"before": before})
	})
	if err != nil {
		return err
	}
	s.changed()
	return c.NoContent(http.StatusNoContent)
}

func (s *Server) RestoreMedia(c echo.Context, mediaID MediaId) error {
	ctx := c.Request().Context()
	var restored storage.Media
	err := s.store.InTx(ctx, func(q storage.Queries) error {
		m, err := q.LockMedia(ctx, mediaID)
		if err != nil {
			return err
		}
		if m.State != storage.StateRemoved {
			return fail(http.StatusConflict, codeConflict, i18n.ErrNotRemoved)
		}
		m.State, m.Error = m.StateFor(), ""
		if err := q.UpdateMedia(ctx, m); err != nil {
			return err
		}
		if restored, err = q.GetMedia(ctx, mediaID); err != nil {
			return err
		}
		return audit(ctx, q, c, "media.restore", "media", mediaID.String(), nil)
	})
	if err != nil {
		return err
	}
	s.library.Wake()
	s.changed()
	return c.JSON(http.StatusOK, toMedia(restored))
}
