package autodj

import (
	"fmt"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Daries-info/Tonveil/pkg/storage"
)

var defaultRules = RulesOf(storage.Settings{
	RotationLowHours: 24, RotationMediumHours: 6, RotationHighHours: 3,
	WeightLow: 1, WeightMedium: 2, WeightHigh: 3, ArtistDistanceMinutes: 120,
})

func random() *rand.Rand { return rand.New(rand.NewPCG(1, 2)) }

// library builds titles with their own artists.
func library(low, medium, high int) []Candidate {
	var list []Candidate
	add := func(n int, level string) {
		for range n {
			list = append(list, Candidate{ID: uuid.New(), Artist: fmt.Sprintf("artist %d", len(list)), Music: true, Level: level})
		}
	}
	add(low, storage.LevelLow)
	add(medium, storage.LevelMedium)
	add(high, storage.LevelHigh)
	return list
}

type simulation struct {
	plays    map[uuid.UUID][]time.Time
	artists  map[string][]time.Time
	tooSmall int
	total    int
}

// simulate plays titles of 3.5 minutes back to back.
func simulate(t *testing.T, candidates []Candidate, days int) simulation {
	t.Helper()
	history, r := NewHistory(), random()
	result := simulation{plays: map[uuid.UUID][]time.Time{}, artists: map[string][]time.Time{}}
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for at := start; at.Before(start.AddDate(0, 0, days)); at = at.Add(210 * time.Second) {
		choice, ok := Draw(candidates, history, at, defaultRules, r)
		if !ok {
			t.Fatal("nothing drawn")
		}
		if choice.ID == history.Previous {
			t.Fatal("the same title twice in a row")
		}
		if choice.TooSmall {
			result.tooSmall++
		}
		history.Add(choice.ID, choice.Artist, at)
		history.Follows(choice.ID, choice.Artist)
		result.plays[choice.ID] = append(result.plays[choice.ID], at)
		result.artists[ArtistKey(choice.Artist)] = append(result.artists[ArtistKey(choice.Artist)], at)
		result.total++
	}
	return result
}

func (s simulation) checkDistances(t *testing.T, candidates []Candidate) {
	t.Helper()
	for _, c := range candidates {
		times := s.plays[c.ID]
		for i := 1; i < len(times); i++ {
			if gap := times[i].Sub(times[i-1]); gap < defaultRules.Distance[c.Level] {
				t.Fatalf("a %s title repeated after %v", c.Level, gap)
			}
		}
	}
	for artist, times := range s.artists {
		for i := 1; i < len(times); i++ {
			if gap := times[i].Sub(times[i-1]); gap < defaultRules.ArtistDistance {
				t.Fatalf("%s repeated after %v", artist, gap)
			}
		}
	}
}

func (s simulation) average(candidates []Candidate, level string) float64 {
	plays, titles := 0, 0
	for _, c := range candidates {
		if c.Level == level {
			plays += len(s.plays[c.ID])
			titles++
		}
	}
	return float64(plays) / float64(titles)
}

func TestDistancesHold(t *testing.T) {
	candidates := library(600, 100, 60)
	result := simulate(t, candidates, 30)
	if result.tooSmall > 0 {
		t.Errorf("a large library must never be too small: %d", result.tooSmall)
	}
	result.checkDistances(t, candidates)
}

// The levels must order the titles even when the groups differ a lot in size.
func TestHigherLevelPlaysMoreOften(t *testing.T) {
	for _, sizes := range [][3]int{{500, 10, 300}, {500, 300, 10}, {300, 50, 50}} {
		candidates := library(sizes[0], sizes[1], sizes[2])
		result := simulate(t, candidates, 30)
		low, medium, high := result.average(candidates, storage.LevelLow),
			result.average(candidates, storage.LevelMedium), result.average(candidates, storage.LevelHigh)
		if !(high > medium*1.2 && medium > low*1.2) {
			t.Errorf("sizes %v: plays per title low %.1f, medium %.1f, high %.1f", sizes, low, medium, high)
		}
	}
}

func TestSmallLibraryKeepsPlaying(t *testing.T) {
	candidates := library(20, 0, 0)
	result := simulate(t, candidates, 2)
	if result.tooSmall == 0 {
		t.Error("20 low titles cannot fill a day without repeating")
	}
	// The oldest title is taken, so all of them stay in use evenly.
	for _, c := range candidates {
		if n := len(result.plays[c.ID]); n < result.total/20-2 || n > result.total/20+2 {
			t.Errorf("plays of one title: %d of %d", n, result.total)
		}
	}
}

func TestArtistDistanceAndFallback(t *testing.T) {
	a1 := Candidate{ID: uuid.New(), Artist: "Alpha", Music: true, Level: storage.LevelLow}
	a2 := Candidate{ID: uuid.New(), Artist: "ALPHA feat. Someone", Music: true, Level: storage.LevelLow}
	b := Candidate{ID: uuid.New(), Artist: "Beta", Music: true, Level: storage.LevelLow}
	now := time.Now()
	h := NewHistory()
	h.Add(a1.ID, a1.Artist, now)
	h.Follows(a1.ID, a1.Artist)
	for range 50 {
		if c, _ := Draw([]Candidate{a1, a2, b}, h, now.Add(time.Minute), defaultRules, random()); c.ID != b.ID {
			t.Fatalf("must take the other artist, got %v", c.Artist)
		}
	}
	// Only the same artist is left: the artist distance gives way first.
	c, _ := Draw([]Candidate{a1, a2}, h, now.Add(time.Minute), defaultRules, random())
	if c.ID != a2.ID || c.TooSmall {
		t.Errorf("want the other title of the artist: %+v", c)
	}
	// Unknown artists never block each other.
	u1 := Candidate{ID: uuid.New(), Music: true, Level: storage.LevelLow}
	u2 := Candidate{ID: uuid.New(), Music: true, Level: storage.LevelLow}
	h.Add(u1.ID, "", now)
	h.Follows(u1.ID, "")
	if c, _ := Draw([]Candidate{u1, u2}, h, now, defaultRules, random()); c.ID != u2.ID || c.TooSmall {
		t.Errorf("unknown artist: %+v", c)
	}
}

// The title that is on air must not be drawn again although it was not yet
// recorded as played: the caller adds it to the history first.
func TestRunningTitleCounts(t *testing.T) {
	running := Candidate{ID: uuid.New(), Artist: "Alpha", Music: true, Level: storage.LevelHigh}
	same := Candidate{ID: uuid.New(), Artist: "Alpha", Music: true, Level: storage.LevelHigh}
	other := Candidate{ID: uuid.New(), Artist: "Beta", Music: true, Level: storage.LevelLow}
	now := time.Now()
	h := NewHistory()
	h.Add(running.ID, running.Artist, now)
	h.Follows(running.ID, running.Artist)
	r := random()
	for range 100 {
		if c, _ := Draw([]Candidate{running, same, other}, h, now.Add(3*time.Minute), defaultRules, r); c.ID != other.ID {
			t.Fatalf("drew %s of the running artist", c.Artist)
		}
	}
}

func TestJinglesIgnoreRotation(t *testing.T) {
	jingles := []Candidate{{ID: uuid.New(), Level: storage.LevelLow}, {ID: uuid.New(), Level: storage.LevelLow}}
	h, r, now := NewHistory(), random(), time.Now()
	last := uuid.Nil
	for range 20 {
		c, ok := Draw(jingles, h, now, defaultRules, r)
		if !ok || c.TooSmall || c.ID == last {
			t.Fatalf("jingles alternate without rotation: %+v", c)
		}
		h.Add(c.ID, "", now)
		h.Follows(c.ID, "")
		last = c.ID
	}
}

func TestNothingToDraw(t *testing.T) {
	if _, ok := Draw(nil, NewHistory(), time.Now(), defaultRules, random()); ok {
		t.Error("drew from nothing")
	}
}
