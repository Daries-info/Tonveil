package backup

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// What was checked is what gets restored, whatever happens on the target.
func TestFetchStored(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", t.TempDir())
	target, err := openFolder(dir, "", true)
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	file := filepath.Join(dir, baseDir, dumpName)
	write := func(content string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("the dump")
	sum := sha256.Sum256([]byte("the dump"))
	want := stored{Size: 8, SHA256: hex.EncodeToString(sum[:])}

	local, err := fetchStored(t.Context(), target, dumpName, want)
	if err != nil {
		t.Fatal(err)
	}
	write("put there afterwards")
	got, err := io.ReadAll(local)
	if err != nil || string(got) != "the dump" {
		t.Errorf("got %q, %v", got, err)
	}
	_ = local.Close()
	if err := os.Remove(local.Name()); err != nil {
		t.Fatal(err)
	}

	if _, err := fetchStored(t.Context(), target, dumpName, want); !errors.Is(err, errDamaged) {
		t.Errorf("a changed file: %v", err)
	}
	if left, _ := os.ReadDir(os.Getenv("TMPDIR")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}
