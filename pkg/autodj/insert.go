package autodj

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/Daries-info/Tonveil/pkg/storage"
)

// block is the insert that is running: how many titles it still has to play
// and which it played.
type block struct {
	insert uuid.UUID
	left   int
	played map[uuid.UUID]bool
}

// dueInsert is an insert whose time has come; mark is the fixed minute it
// runs for.
type dueInsert struct {
	insert *storage.Insert
	mark   time.Time
}

func (f *feeder) insert(id uuid.UUID) *storage.Insert {
	for i := range f.rules.Inserts {
		if f.rules.Inserts[i].ID == id {
			return &f.rules.Inserts[i]
		}
	}
	return nil
}

// state is the counter of an insert; a new one counts from its creation.
func (f *feeder) state(insert *storage.Insert) storage.InsertState {
	if state, ok := f.inserts[insert.ID]; ok {
		return state
	}
	return storage.InsertState{InsertID: insert.ID, Since: insert.CreatedAt}
}

func (f *feeder) saveState(ctx context.Context, state storage.InsertState) {
	f.inserts[state.InsertID] = state
	f.logFailed(f.s.o.Store.SaveInsertState(ctx, state))
}

// dueInserts are the inserts whose time has come at a moment, the most
// important first: those that have not run since the last title of a
// programme, and those that have.
func (f *feeder) dueInserts(at time.Time) (fresh, again []dueInsert) {
	for i := range f.rules.Inserts {
		insert := &f.rules.Inserts[i]
		if !insert.Enabled || (f.block != nil && f.block.insert == insert.ID) {
			continue
		}
		window, ok := windowAt(insert.TimeWindow, at, f.zone)
		if !ok {
			continue
		}
		mark, ok := due(*insert, effective(f.state(insert), window.since), at, f.zone)
		if !ok {
			continue
		}
		if f.ran[insert.ID] {
			again = append(again, dueInsert{insert, mark})
		} else {
			fresh = append(fresh, dueInsert{insert, mark})
		}
	}
	for _, list := range [][]dueInsert{fresh, again} {
		slices.SortStableFunc(list, func(a, b dueInsert) int { return b.insert.Priority - a.insert.Priority })
	}
	return fresh, again
}

// fromInsert takes the next title of an insert; nil if it has none to play.
func (f *feeder) fromInsert(ctx context.Context, settings storage.Settings, d dueInsert) (*prepared, error) {
	list, titles, err := f.titlesOf(ctx, d.insert.PlaylistID)
	if titles == nil {
		return nil, err
	}
	meta := &taken{source: storage.SourceInsert, list: list.ID, mark: d.mark}
	meta.info.InsertID = d.insert.ID
	if !ordered(list) {
		return f.open(ctx, settings, f.drawInsert(d.insert.ID, titles), meta, 0)
	}
	items, err := f.s.o.Store.PlaylistItems(ctx, list.ID)
	if err != nil {
		return nil, err
	}
	var at *storage.PlaylistPosition
	if state := f.state(d.insert); state.ItemID != nil {
		at = &storage.PlaylistPosition{ItemID: *state.ItemID, Position: state.Position}
	}
	start := after(items, at)
	for i := range len(items) {
		index := (start + i) % len(items)
		if m, ok := titles[items[index].MediaID]; ok {
			meta.at = &storage.PlaylistPosition{ItemID: items[index].ID, Position: index}
			return f.open(ctx, settings, m, meta, 0)
		}
	}
	return nil, nil
}

// drawInsert picks a title of an insert at random: if there is a choice, not
// one of the running block and not the one it played last.
func (f *feeder) drawInsert(insert uuid.UUID, titles map[uuid.UUID]storage.Media) storage.Media {
	ids := make([]uuid.UUID, 0, len(titles))
	for id := range titles {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })

	last := f.insertLast[insert]
	var played map[uuid.UUID]bool
	if f.block != nil && f.block.insert == insert {
		played = f.block.played
	}
	fresh := slices.DeleteFunc(slices.Clone(ids), func(id uuid.UUID) bool { return played[id] || id == last })
	if len(fresh) == 0 {
		fresh = slices.DeleteFunc(slices.Clone(ids), func(id uuid.UUID) bool { return id == last })
	}
	if len(fresh) == 0 {
		fresh = ids
	}
	return titles[fresh[f.random.IntN(len(fresh))]]
}

// ranInsert counts a title of an insert. Its first one starts a block and the
// counter of the insert anew.
func (f *feeder) ranInsert(ctx context.Context, meta *taken) {
	insert := f.insert(meta.info.InsertID)
	if insert == nil {
		f.block = nil
		return
	}
	state := f.state(insert)
	if f.block == nil || f.block.insert != insert.ID {
		f.block = &block{insert: insert.ID, left: insert.Count, played: map[uuid.UUID]bool{}}
		state.Since, state.Songs = meta.takenAt, 0
		if !meta.mark.IsZero() {
			mark := meta.mark
			state.ServedMark = &mark
		}
	}
	f.block.played[meta.info.MediaID] = true
	if f.block.left--; f.block.left <= 0 {
		f.block = nil
	}
	if meta.at != nil {
		item := meta.at.ItemID
		state.ItemID, state.Position = &item, meta.at.Position
	}
	f.ran[insert.ID] = true
	f.insertLast[insert.ID] = meta.info.MediaID
	f.saveState(ctx, state)
}

// countSong counts a title of music for the inserts that run every few songs.
func (f *feeder) countSong(ctx context.Context, at time.Time) {
	for i := range f.rules.Inserts {
		insert := &f.rules.Inserts[i]
		if !insert.Enabled || insert.EverySongs == nil {
			continue
		}
		window, ok := windowAt(insert.TimeWindow, at, f.zone)
		if !ok {
			continue
		}
		state := effective(f.state(insert), window.since)
		state.Songs++
		f.saveState(ctx, state)
	}
}

// resetInserts starts all counters anew, after a DJ was on air: what became due
// meanwhile is dropped.
func (f *feeder) resetInserts(ctx context.Context, at time.Time) {
	f.block = nil
	clear(f.ran)
	for i := range f.rules.Inserts {
		insert := &f.rules.Inserts[i]
		state := f.state(insert)
		state.Since, state.Songs = at, 0
		f.saveState(ctx, state)
	}
}
