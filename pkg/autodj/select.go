// Package autodj plays titles from the library on streams without a DJ.
package autodj

import (
	"math/rand/v2"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Daries-info/Tonveil/pkg/storage"
)

// Candidate is a title that may be drawn.
type Candidate struct {
	ID     uuid.UUID
	Artist string
	// Music follows the rotation rules; jingles, ads and others do not.
	Music bool
	// Level is the rotation level of the day.
	Level string
}

// Rules are the rotation settings.
type Rules struct {
	Distance       map[string]time.Duration
	Weight         map[string]int
	ArtistDistance time.Duration
}

// RulesOf reads the rules from the settings.
func RulesOf(s storage.Settings) Rules {
	return Rules{
		Distance: map[string]time.Duration{
			storage.LevelLow:    time.Duration(s.RotationLowHours) * time.Hour,
			storage.LevelMedium: time.Duration(s.RotationMediumHours) * time.Hour,
			storage.LevelHigh:   time.Duration(s.RotationHighHours) * time.Hour,
		},
		Weight: map[string]int{
			storage.LevelLow: s.WeightLow, storage.LevelMedium: s.WeightMedium, storage.LevelHigh: s.WeightHigh,
		},
		ArtistDistance: time.Duration(s.ArtistDistanceMinutes) * time.Minute,
	}
}

// History is what a stream played before.
type History struct {
	// Title is the last use of each title.
	Title map[uuid.UUID]time.Time
	// Artist is the last use of each artist, keyed by ArtistKey.
	Artist map[string]time.Time
	// Previous and PreviousArtist are the title right before the drawn one.
	Previous       uuid.UUID
	PreviousArtist string
}

// NewHistory creates an empty history.
func NewHistory() History {
	return History{Title: map[uuid.UUID]time.Time{}, Artist: map[string]time.Time{}}
}

// Add records a use; the latest one counts.
func (h *History) Add(id uuid.UUID, artist string, at time.Time) {
	if at.After(h.Title[id]) {
		h.Title[id] = at
	}
	if key := ArtistKey(artist); key != "" && at.After(h.Artist[key]) {
		h.Artist[key] = at
	}
}

// Follows records the title that plays before the next one.
func (h *History) Follows(id uuid.UUID, artist string) {
	h.Previous, h.PreviousArtist = id, ArtistKey(artist)
}

var featuring = []string{" feat.", " feat ", " ft.", " ft ", " featuring ", " (feat", " [feat", " (ft", " [ft"}

// ArtistKey is the artist without case and guests; empty if unknown.
func ArtistKey(artist string) string {
	key := strings.ToLower(strings.TrimSpace(artist))
	for _, marker := range featuring {
		if i := strings.Index(key, marker); i > 0 {
			key = strings.TrimSpace(key[:i])
		}
	}
	return key
}

// Choice is a drawn title.
type Choice struct {
	Candidate
	// TooSmall says that every title was still locked.
	TooSmall bool
}

// Draw picks the title that plays at the given time. Among the allowed titles
// every one has a chance by its weight, so a title of a higher level plays more
// often however many titles share its level.
func Draw(candidates []Candidate, h History, at time.Time, r Rules, random *rand.Rand) (Choice, bool) {
	if len(candidates) == 0 {
		return Choice{}, false
	}
	// free: the title distance has passed; artistFree: also the artist one.
	var artistFree, free []Candidate
	for _, c := range candidates {
		if c.ID == h.Previous {
			continue
		}
		if !c.Music {
			artistFree, free = append(artistFree, c), append(free, c)
			continue
		}
		if last, played := h.Title[c.ID]; played && at.Sub(last) < r.Distance[c.Level] {
			continue
		}
		free = append(free, c)
		key := ArtistKey(c.Artist)
		if last, played := h.Artist[key]; key == "" || !played || at.Sub(last) >= r.ArtistDistance {
			artistFree = append(artistFree, c)
		}
	}
	switch {
	case len(artistFree) > 0:
		return Choice{Candidate: weighted(artistFree, r, random)}, true
	case len(free) > 0:
		return Choice{Candidate: weighted(otherArtist(free, h), r, random)}, true
	}

	// Everything is locked: take what was played longest ago, but not the
	// same title or artist twice in a row if there is another one.
	others := []Candidate{}
	for _, c := range candidates {
		if c.ID != h.Previous {
			others = append(others, c)
		}
	}
	if len(others) == 0 {
		return Choice{Candidate: candidates[0], TooSmall: true}, true
	}
	others = otherArtist(others, h)
	oldest := others[0]
	for _, c := range others[1:] {
		if h.Title[c.ID].Before(h.Title[oldest.ID]) {
			oldest = c
		}
	}
	return Choice{Candidate: oldest, TooSmall: true}, true
}

// otherArtist leaves out the previous artist, unless nothing would be left.
func otherArtist(candidates []Candidate, h History) []Candidate {
	if h.PreviousArtist == "" {
		return candidates
	}
	var others []Candidate
	for _, c := range candidates {
		if ArtistKey(c.Artist) != h.PreviousArtist {
			others = append(others, c)
		}
	}
	if len(others) == 0 {
		return candidates
	}
	return others
}

func weighted(candidates []Candidate, r Rules, random *rand.Rand) Candidate {
	total := 0
	for _, c := range candidates {
		total += max(1, r.Weight[c.Level])
	}
	n := random.IntN(total)
	for _, c := range candidates {
		if n -= max(1, r.Weight[c.Level]); n < 0 {
			return c
		}
	}
	return candidates[len(candidates)-1]
}
