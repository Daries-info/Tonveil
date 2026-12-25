package audio

import "sync"

// keepTitles bounds the history; far more than fits into the few seconds of
// audio that are still on their way.
const keepTitles = 64

// Timeline records which title belongs to which position of a stream, counted
// in frames since its start. Entries may lie in the future.
type Timeline struct {
	mu      sync.Mutex
	entries []titleChange
}

type titleChange struct {
	pos   int64
	title string
}

// Set makes title valid from pos on; later entries are replaced.
func (t *Timeline) Set(pos int64, title string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	n := len(t.entries)
	for n > 0 && t.entries[n-1].pos >= pos {
		n--
	}
	t.entries = t.entries[:n]
	if n > 0 && t.entries[n-1].title == title {
		return
	}
	t.entries = append(t.entries, titleChange{pos, title})
	if len(t.entries) > keepTitles {
		t.entries = t.entries[:copy(t.entries, t.entries[1:])]
	}
}

// At returns the title at pos; before the first entry, the first title.
func (t *Timeline) At(pos int64) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	for i := len(t.entries) - 1; i >= 0; i-- {
		if t.entries[i].pos <= pos {
			return t.entries[i].title
		}
	}
	if len(t.entries) > 0 {
		return t.entries[0].title
	}
	return ""
}
