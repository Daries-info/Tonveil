package backup

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Daries-info/Tonveil/pkg/library"
)

// formatVersion is that of the layout on the target.
const formatVersion = 1

const (
	markerName   = library.BackupMarker
	mediaDir     = "media"
	keysDir      = "keys"
	snapshotsDir = "snapshots"
	dumpName     = "db.dump"
	manifestName = "manifest.json"
	listName     = "files.txt"
	sealedSuffix = ".age"
	// plainKey is the key id of unencrypted files.
	plainKey   = "plain"
	timeFormat = "20060102T150405Z"
)

var (
	snapshotName = regexp.MustCompile(`^\d{8}T\d{6}Z(-\d+)?$`)
	objectName   = regexp.MustCompile(`^media/([0-9a-f]{16}|plain)/[0-9a-f-]{36}-[0-9a-f]{64}\.[a-z0-9]+(\.age)?$`)
)

type marker struct {
	Format       int       `json:"format"`
	Installation uuid.UUID `json:"installation_id"`
}

// manifest describes a snapshot.
type manifest struct {
	Format       int       `json:"format"`
	Created      time.Time `json:"created_at"`
	Schema       int64     `json:"schema_version"`
	Installation uuid.UUID `json:"installation_id"`
	Contents     Contents  `json:"contents"`
	Dump         stored    `json:"dump"`
	Media        []title   `json:"media"`
	Warnings     []string  `json:"warnings"`
}

// title is the audio file of one title. Without an object it is not in the
// backup.
type title struct {
	ID         uuid.UUID `json:"id"`
	LocationID uuid.UUID `json:"location_id"`
	Path       string    `json:"path"`
	Size       int64     `json:"size"`
	ModifiedAt time.Time `json:"modified_at"`
	// Checksum is the one in the database, Stored that of the copied file;
	// they differ if the file was changed by hand.
	Checksum string `json:"checksum"`
	Stored   string `json:"stored,omitempty"`
	Object   string `json:"object,omitempty"`
}

// objectPath is the name of the copy of a title file with the given checksum.
func objectPath(key string, id uuid.UUID, checksum []byte, file string) string {
	name := id.String() + "-" + hex.EncodeToString(checksum) + strings.ToLower(path.Ext(file))
	if key != plainKey {
		name += sealedSuffix
	}
	return path.Join(mediaDir, key, name)
}

// encodeList writes the list of the objects a snapshot needs. It is never
// encrypted, so old snapshots can be removed without the passphrase, and it
// ends with a sum, so a cut off list cannot pass for a complete one.
func encodeList(created time.Time, key string, objects []string) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "tonveil-backup %d\ntime %s\nkey %s\n", formatVersion, created.UTC().Format(time.RFC3339), key)
	for _, o := range objects {
		fmt.Fprintf(&b, "file %s\n", o)
	}
	sum := sha256.Sum256(b.Bytes())
	fmt.Fprintf(&b, "end %d %s\n", len(objects), hex.EncodeToString(sum[:]))
	return b.Bytes()
}

var errList = errors.New("the list of files is damaged")

type list struct {
	created time.Time
	key     string
	objects []string
}

func parseList(data []byte) (list, error) {
	var l list
	i := bytes.LastIndex(data, []byte("\nend "))
	if i < 0 || !bytes.HasSuffix(data, []byte("\n")) {
		return l, errList
	}
	body, last := data[:i+1], strings.Fields(string(data[i+1:]))
	sum := sha256.Sum256(body)
	if len(last) != 3 || last[2] != hex.EncodeToString(sum[:]) {
		return l, errList
	}
	lines := bufio.NewScanner(bytes.NewReader(body))
	header := false
	for lines.Scan() {
		word, value, _ := strings.Cut(lines.Text(), " ")
		switch word {
		case "tonveil-backup":
			header = value == strconv.Itoa(formatVersion)
		case "time":
			l.created, _ = time.Parse(time.RFC3339, value)
		case "key":
			l.key = value
		case "file":
			if !objectName.MatchString(value) {
				return l, errList
			}
			l.objects = append(l.objects, value)
		}
	}
	if n, err := strconv.Atoi(last[1]); err != nil || n != len(l.objects) || !header || l.key == "" {
		return l, errList
	}
	return l, nil
}
