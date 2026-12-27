package backup

import (
	"errors"
	"io/fs"
	"path"
	"slices"
	"strings"
)

// manifestOf finds the manifest of a snapshot; without one it is not complete.
func manifestOf(t files, dir string) (name string, complete bool, err error) {
	entries, err := t.list(dir)
	if err != nil {
		return "", false, err
	}
	for _, e := range entries {
		switch e.name {
		// An unencrypted manifest must not take the place of an encrypted one.
		case manifestName + sealedSuffix:
			return e.name, true, nil
		case manifestName:
			name, complete = e.name, true
		}
	}
	return name, complete, nil
}

// snapshots returns the complete snapshots, the newest first.
func snapshots(t files) ([]string, error) {
	entries, err := t.list(snapshotsDir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if !e.dir || !snapshotName.MatchString(e.name) {
			continue
		}
		_, complete, err := manifestOf(t, path.Join(snapshotsDir, e.name))
		if err != nil {
			return nil, err
		}
		if complete {
			names = append(names, e.name)
		}
	}
	slices.SortFunc(names, func(a, b string) int { return strings.Compare(b, a) })
	return names, nil
}

func listOf(t files, snapshot string) (list, error) {
	data, err := readAll(t, path.Join(snapshotsDir, snapshot, listName), 64<<20)
	if errors.Is(err, fs.ErrNotExist) {
		return list{}, errList
	}
	if err != nil {
		return list{}, err
	}
	return parseList(data)
}

// prune removes old snapshots and the files none of the others needs. When in
// doubt, it removes nothing.
func prune(t files, newest string, keep int, currentKey string) error {
	names, err := snapshots(t)
	if err != nil {
		return err
	}
	if !slices.Contains(names, newest) {
		return errors.New("the new snapshot is not on the target")
	}
	// The new one stays even if the clock went back.
	kept := []string{newest}
	var old []string
	for _, name := range names {
		switch {
		case name == newest:
		case len(kept) < keep:
			kept = append(kept, name)
		default:
			old = append(old, name)
		}
	}
	needed, keys := map[string]bool{}, map[string]bool{currentKey: true}
	for _, name := range kept {
		l, err := listOf(t, name)
		if err != nil {
			return err
		}
		keys[l.key] = true
		for _, o := range l.objects {
			needed[o] = true
		}
	}
	for _, name := range old {
		if err := removeTree(t, path.Join(snapshotsDir, name)); err != nil {
			return err
		}
	}

	dirs, err := t.list(mediaDir)
	if err != nil {
		return err
	}
	for _, d := range dirs {
		entries, err := t.list(path.Join(mediaDir, d.name))
		if err != nil {
			return err
		}
		left := len(entries)
		for _, e := range entries {
			object := path.Join(mediaDir, d.name, e.name)
			if needed[object] || !objectName.MatchString(object) {
				continue
			}
			if err := t.remove(object); err != nil {
				return err
			}
			left--
		}
		if left == 0 && d.name != currentKey {
			_ = t.remove(path.Join(mediaDir, d.name))
		}
	}
	entries, err := t.list(keysDir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		id, found := strings.CutSuffix(e.name, sealedSuffix)
		if found && len(id) == 16 && !keys[id] {
			if err := t.remove(path.Join(keysDir, e.name)); err != nil {
				return err
			}
		}
	}
	return nil
}
