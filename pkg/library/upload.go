package library

import (
	"context"
	"errors"
	"io"
	"path"
	"strings"

	"github.com/google/uuid"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/stream/audio"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

// Upload is one file sent to the library.
type Upload struct {
	Body io.Reader
	// Size is the exact number of bytes of Body.
	Size     int64
	Filename string
	Type     string
	// LocationID chooses the location; nil takes the one with the most space.
	LocationID *uuid.UUID
	// CategoryIDs replace the default category of new music; a restored title
	// keeps its own.
	CategoryIDs []uuid.UUID
	// Received is called once Body has been read, as in Replacement.
	Received func() (done func())
	// Commit runs inside the transaction that stores the title; its context is
	// that of the transaction, which outlives a client that went away.
	Commit func(ctx context.Context, q storage.Queries, m storage.Media) error
}

// Add stores an uploaded file and queues it for the analysis. An upload of a
// title whose file is gone restores that title.
func (l *Library) Add(ctx context.Context, u Upload) (storage.Media, error) {
	var none storage.Media
	select {
	case l.uploads <- struct{}{}:
		defer func() { <-l.uploads }()
	default:
		return none, refuse(CodeBusy, i18n.ErrUploadsBusy)
	}
	name, format, err := l.accept(ctx, u.Filename, u.Size)
	if err != nil {
		return none, err
	}
	t, err := l.choose(ctx, u.LocationID, u.Size)
	if err != nil {
		return none, err
	}
	defer t.release()
	defer t.root.Close()

	done := func() {}
	defer func() { done() }()
	file, err := l.stage(ctx, t, format, u.Body, u.Size, func() {
		if u.Received != nil {
			done = u.Received()
		}
	})
	if errors.Is(err, errNoAudio) {
		return none, refuse(CodeFormat, i18n.ErrMediaFormat)
	}
	if err != nil {
		return none, err
	}
	defer l.discard(t, file)
	stored, how, err := l.place(ctx, t, file, entry{
		id: uuid.New(), format: format, original: name, mediaType: u.Type, commit: u.Commit,
		categories: u.CategoryIDs, onlyCategories: len(u.CategoryIDs) > 0,
	})
	if err != nil {
		return none, err
	}
	switch how {
	case placedRemoved:
		return none, duplicate(stored)
	case placedRestored:
		// It may be playable at once, without waiting for an analysis.
		l.changed()
	}
	return stored, nil
}

// accept checks name and size of a received file before it is read.
func (l *Library) accept(ctx context.Context, filename string, size int64) (name, format string, err error) {
	name = sanitize(filename)
	format, ok := audio.FileFormats[strings.ToLower(path.Ext(name))]
	if !ok {
		return "", "", refuse(CodeFormat, i18n.ErrMediaFormat)
	}
	settings, err := l.o.Store.GetSettings(ctx)
	if err != nil {
		return "", "", err
	}
	if size > int64(settings.MaxUploadMB)<<20 {
		return "", "", refuse(CodeTooLarge, i18n.ErrUploadTooLarge, settings.MaxUploadMB)
	}
	return name, format, nil
}

// apply fills the texts of a title from its tags, or else its file name.
func apply(m *storage.Media, tags Tags, name string) {
	m.Title, m.Artist, m.Album, m.Genre, m.Year = tags.Title, tags.Artist, tags.Album, tags.Genre, tags.Year
	m.DurationMS = tags.DurationMS
	artist, title := fromName(name)
	if m.Title == "" {
		m.Title = title
	}
	if m.Artist == "" {
		m.Artist = artist
	}
}

// sanitize turns the name sent by a client into a safe file name.
func sanitize(name string) string {
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	name = strings.Map(func(r rune) rune {
		switch {
		case r < ' ' || r == 0x7f || r == '\ufffd':
			return -1
		case strings.ContainsRune(`<>:"|?*`, r): // not allowed on many shares
			return '_'
		}
		return r
	}, name)
	name = strings.TrimLeft(strings.TrimSpace(name), ". ")
	ext := path.Ext(name)
	stem := clip(strings.TrimSuffix(name, ext), 150)
	if stem == "" {
		stem = "upload"
	}
	return stem + clip(ext, 8)
}
