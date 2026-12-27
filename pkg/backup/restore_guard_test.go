package backup

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/Daries-info/Tonveil/pkg/storage"
)

// plant writes a snapshot that is not encrypted, as somebody can who reaches
// the target but knows neither the passphrase nor a key.
func (f *fixture) plant(name string) {
	f.t.Helper()
	dir := f.target(path.Join(snapshotsDir, name))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		f.t.Fatal(err)
	}
	dump := []byte("not even a dump")
	sum := sha256.Sum256(dump)
	data, err := json.Marshal(manifest{Format: formatVersion, Created: f.clock, Schema: storage.LatestSchema(),
		Dump: stored{Size: int64(len(dump)), SHA256: hex.EncodeToString(sum[:])}})
	if err != nil {
		f.t.Fatal(err)
	}
	for file, content := range map[string][]byte{dumpName: dump, manifestName: data} {
		if err := os.WriteFile(f.target(path.Join(snapshotsDir, name, file)), content, 0o600); err != nil {
			f.t.Fatal(err)
		}
	}
}

func TestPlantedSnapshot(t *testing.T) {
	f := newFixture(t)
	f.title("a", "content a", storage.TypeMusic)
	f.must()
	f.run()
	f.clock = f.clock.Add(time.Hour)
	planted := f.clock.Format(timeFormat)
	f.plant(planted)

	asked := false
	o, _ := f.options(func(o *RestoreOptions) {
		o.Force = true
		o.Passphrase = func() (string, error) { asked = true; return passphrase, nil }
	})
	f.store.Close()
	for _, run := range []func() error{
		func() error { return Restore(t.Context(), o) },
		func() error { return Verify(t.Context(), o) },
	} {
		err := run()
		refused(t, err, CodeConflict)
		if err == nil || !strings.Contains(o.Lang.T(err.(*Error).Key, err.(*Error).Args...), "-unencrypted") {
			t.Errorf("the refusal does not say why: %v", err)
		}
	}
	if asked {
		t.Error("asked for the passphrase of a snapshot that is not encrypted")
	}
}

// An encrypted snapshot stays one, whatever is put beside its manifest, and the
// list says so.
func TestPlantedManifest(t *testing.T) {
	f := newFixture(t)
	f.title("a", "content a", storage.TypeMusic)
	f.must()
	name, _ := f.run()
	f.plant(name)

	folder, err := openFolder(f.dir, "", false)
	if err != nil {
		t.Fatal(err)
	}
	defer folder.Close()
	found, err := describe(folder)
	if err != nil || len(found) != 1 || !found[0].Encrypted {
		t.Errorf("%+v, %v", found, err)
	}
	o, out := f.options()
	if err := Verify(t.Context(), o); err != nil {
		t.Error(err, out.String())
	}
}

// An old snapshot cannot be made the newest by renaming it.
func TestRenamedSnapshot(t *testing.T) {
	f := newFixture(t)
	f.title("a", "content a", storage.TypeMusic)
	f.must()
	name, _ := f.run()
	later := f.clock.Add(48 * time.Hour).Format(timeFormat)
	if err := os.Rename(f.target(path.Join(snapshotsDir, name)), f.target(path.Join(snapshotsDir, later))); err != nil {
		t.Fatal(err)
	}
	o, _ := f.options()
	refused(t, Verify(t.Context(), o), CodeConflict)
}
