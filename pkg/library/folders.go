package library

import "github.com/google/uuid"

// Folders, storage locations and import folders alike, are marked while they
// are worked in, so they are not changed or removed underneath an upload, an
// import or a check.

// use marks a folder as worked in; it fails while the folder is being changed.
func (l *Library) use(id uuid.UUID) (release func(), ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.folders[id] < 0 {
		return nil, false
	}
	l.folders[id]++
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.folders[id]--; l.folders[id] == 0 {
			delete(l.folders, id)
		}
	}, true
}

// Claim keeps a folder to the caller, who changes or removes it. It fails while
// the folder is in use.
func (l *Library) Claim(id uuid.UUID) (release func(), ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.folders[id] != 0 {
		return nil, false
	}
	l.folders[id] = -1
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		delete(l.folders, id)
	}, true
}
