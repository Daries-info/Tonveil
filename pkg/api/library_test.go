package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Daries-info/Tonveil/pkg/library"
	"github.com/Daries-info/Tonveil/pkg/storage"
)

// libraryServer runs a server with a media root of its own.
func libraryServer(t *testing.T) (s *testServer, media string) {
	t.Helper()
	media, cache := t.TempDir(), t.TempDir()
	s = startServer(t, func(o *Options) { o.Config.MediaDir, o.Config.CacheDir = media, cache })
	// Waits for running checks before the directories and the database go.
	t.Cleanup(s.srv.library.Close)
	return s, media
}

// wav returns a title of the given length and pitch.
func wav(t *testing.T, seconds, frequency int) []byte {
	t.Helper()
	return wavFile(t, seconds, frequency, 48000, 2)
}

func wavFile(t *testing.T, seconds, frequency, rate, channels int) []byte {
	t.Helper()
	path := filepath.Join(t.TempDir(), "s.wav")
	filter := "sine=frequency=" + strconv.Itoa(frequency) + ":sample_rate=" + strconv.Itoa(rate) + ":duration=" + strconv.Itoa(seconds)
	out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", filter, "-ac", strconv.Itoa(channels), path).CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg: %v %s", err, out)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// upload sends a file. A body of unknown length is sent without one.
func (s *testServer) upload(key, query, contentType string, body io.Reader) response {
	s.t.Helper()
	req, err := http.NewRequest("POST", s.url("/media"+query), body)
	if err != nil {
		s.t.Fatal(err)
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Authorization", "Bearer "+key)
	res, err := s.client.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		s.t.Fatal(err)
	}
	out := response{status: res.StatusCode, header: res.Header, raw: string(raw)}
	if err := json.Unmarshal(raw, &out.body); err != nil {
		s.t.Fatalf("upload: %v in %q", err, raw)
	}
	s.checkResponse(req, res, raw)
	return out
}

func (s *testServer) checked(admin, id string) map[string]any {
	s.t.Helper()
	for range 200 {
		for _, l := range s.must(200, "GET", "/storage-locations", admin, nil).items() {
			if l["id"] == id && l["checking"] != true {
				result, _ := l["last_check"].(map[string]any)
				return result
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	s.t.Fatal("the check did not finish")
	return nil
}

func TestLocationsAndUpload(t *testing.T) {
	s, media := libraryServer(t)
	admin := s.admin()
	for _, dir := range []string{"one", "two", "three"} {
		if err := os.Mkdir(filepath.Join(media, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	exists := func(path string) bool {
		_, err := os.Stat(filepath.Join(media, path))
		return err == nil
	}
	song := wav(t, 10, 440) // larger than the limit for other requests
	if len(song) <= maxBody {
		t.Fatalf("test file too small: %d", len(song))
	}
	early := s.upload(admin, "?filename=Early.wav", "audio/wav", bytes.NewReader(song))
	if early.status != 409 || early.code() != codeNoLocation {
		t.Errorf("upload without a location: %d %s", early.status, early.raw)
	}

	s.must(400, "POST", "/storage-locations", admin, map[string]any{"name": "x", "path": "../outside"})
	s.must(400, "POST", "/storage-locations", admin, map[string]any{"name": "x", "path": "missing"})
	r := s.must(201, "POST", "/storage-locations", admin, map[string]any{"name": "one", "path": "one", "reserve_mb": 0})
	one := r.str("id")
	if r.body["available"] != true || r.num("free_bytes") == 0 {
		t.Errorf("location: %s", r.raw)
	}
	s.must(409, "POST", "/storage-locations", admin, map[string]any{"name": "x", "path": "one"})
	two := s.must(201, "POST", "/storage-locations", admin, map[string]any{"name": "two", "path": "two"}).str("id")

	s.must(200, "PATCH", "/storage-locations/"+two, admin, map[string]any{"path": "three"})
	if exists("two/.tonveil-location") || !exists("three/.tonveil-location") {
		t.Error("markers after moving")
	}

	r = s.upload(admin, "?filename=Band+-+Song.wav&location_id="+one, "audio/wav", bytes.NewReader(song))
	if r.status != 201 || r.str("artist") != "Band" || r.str("title") != "Song" || r.str("state") != "pending" {
		t.Fatalf("upload: %d %s", r.status, r.raw)
	}
	title := r.str("id")
	file := "one/" + title + ".wav"
	if !exists(file) || r.str("original_name") != "Band - Song.wav" {
		t.Error("the file is not in the location", r.raw)
	}
	r = s.upload(admin, "?filename=again.wav", "application/octet-stream", bytes.NewReader(song))
	details, _ := r.body["error"].(map[string]any)["details"].(map[string]any)
	if r.status != 409 || r.code() != codeDuplicate || details["media_id"] != title {
		t.Errorf("duplicate: %d %s", r.status, r.raw)
	}
	if r = s.upload(admin, "?filename=a.wav", "text/plain", bytes.NewReader(song)); r.status != 415 {
		t.Errorf("content type: %d %s", r.status, r.raw)
	}
	r = s.upload(admin, "?filename=a.wav", "audio/wav", io.MultiReader(bytes.NewReader(song[:1000])))
	if r.status != 411 || r.code() != codeLengthRequired {
		t.Errorf("without length: %d %s", r.status, r.raw)
	}
	if r = s.upload(admin, "?filename=a.mp3", "audio/mpeg", bytes.NewReader([]byte("no audio"))); r.status != 415 {
		t.Errorf("not audio: %d %s", r.status, r.raw)
	}
	if r = s.upload(admin, "?filename=a.wav&type=nonsense", "audio/wav", bytes.NewReader(song)); r.status != 400 {
		t.Errorf("unknown type: %d %s", r.status, r.raw)
	}
	viewer, _ := s.newKey(admin, "viewer")
	if r = s.upload(viewer, "?filename=a.wav", "audio/wav", bytes.NewReader(song)); r.status != 403 {
		t.Errorf("viewer: %d %s", r.status, r.raw)
	}
	// The body must reach the disk as a stream: a request announcing more than
	// is allowed is refused before the server read it.
	start := time.Now()
	announced, err := http.NewRequest("POST", s.url("/media?filename=huge.wav"), io.LimitReader(endless{}, 1<<40))
	if err != nil {
		t.Fatal(err)
	}
	announced.ContentLength = 1 << 40
	announced.Header.Set("Content-Type", "audio/wav")
	announced.Header.Set("Authorization", "Bearer "+admin)
	announced.Header.Set("Expect", "100-continue")
	transport := s.client.Transport.(*http.Transport).Clone()
	transport.ExpectContinueTimeout = 5 * time.Second
	res, err := (&http.Client{Transport: transport, Timeout: 20 * time.Second}).Do(announced)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 413 || time.Since(start) > 10*time.Second {
		t.Errorf("announced size: %d after %s", res.StatusCode, time.Since(start))
	}
	// Other requests keep their limit.
	big := `{"name":"` + string(bytes.Repeat([]byte("x"), maxBody)) + `"}`
	s.must(413, "POST", "/categories", admin, big)

	// A check finds nothing wrong, and counts a file that is no title.
	if err := os.WriteFile(filepath.Join(media, "one", "copied.wav"), wav(t, 1, 500), 0o644); err != nil {
		t.Fatal(err)
	}
	s.must(202, "POST", "/storage-locations/"+one+"/check", admin, nil)
	if result := s.checked(admin, one); result["foreign"] != float64(1) || result["missing"] != float64(0) {
		t.Errorf("check: %v", result)
	}
	s.must(404, "POST", "/storage-locations/"+title+"/check", admin, nil)
	// Only the server stores files in a location.
	if err := os.WriteFile(filepath.Join(media, "two", "song.wav"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r = s.must(409, "POST", "/storage-locations", admin, map[string]any{"name": "x", "path": "two"}); r.code() != codeNotEmpty {
		t.Errorf("filled directory: %s", r.raw)
	}

	// A location with titles is only removed when asked for.
	r = s.must(409, "DELETE", "/storage-locations/"+one, admin, nil)
	if r.code() != codeNotEmpty {
		t.Errorf("not empty: %s", r.raw)
	}
	// Deleting a title keeps the file unless asked.
	s.must(204, "DELETE", "/media/"+title, admin, nil)
	if !exists(file) {
		t.Error("the file was deleted without being asked")
	}
	s.must(204, "DELETE", "/media/"+title+"?delete_file=true", admin, nil)
	if exists(file) {
		t.Error("the file is still there")
	}
	s.must(404, "GET", "/media/"+title, admin, nil)
	title = s.upload(admin, "?filename=again.wav&location_id="+one, "audio/wav", bytes.NewReader(song)).str("id")

	s.must(204, "DELETE", "/storage-locations/"+one+"?remove_media=true", admin, nil)
	if exists("one/.tonveil-location") || !exists("one/copied.wav") {
		t.Error("only the marker goes with a location")
	}
	if total := s.must(200, "GET", "/media", admin, nil).num("total"); total != 0 {
		t.Errorf("titles left: %d", total)
	}
}

// A title without an artist is not played until the artist is filled in, and
// files put into an import folder become titles.
func TestImportFolders(t *testing.T) {
	s, media := libraryServer(t)
	admin := s.admin()
	for _, dir := range []string{"store", "in", "other"} {
		if err := os.Mkdir(filepath.Join(media, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.srv.library.Start(); err != nil {
		t.Fatal(err)
	}
	s.must(201, "POST", "/storage-locations", admin, map[string]any{"name": "store", "path": "store"})
	s.must(200, "PATCH", "/settings", admin, map[string]any{"import_settle_seconds": 1, "import_batch_size": 5})
	s.must(400, "PATCH", "/settings", admin, map[string]any{"import_batch_size": 0})
	rock := s.must(201, "POST", "/categories", admin, map[string]any{"name": "Rock"}).str("id")

	s.must(409, "POST", "/import-folders", admin, map[string]any{"name": "x", "path": "store"})
	s.must(400, "POST", "/import-folders", admin, map[string]any{"name": "x", "path": "../x"})
	s.must(400, "POST", "/import-folders", admin,
		map[string]any{"name": "x", "path": "other", "category_ids": []string{uuid.NewString()}})
	r := s.must(201, "POST", "/import-folders", admin,
		map[string]any{"name": "in", "path": "in", "category_ids": []string{rock, rock}})
	folder := r.str("id")
	if r.str("type") != "music" || r.body["available"] != true {
		t.Errorf("folder: %s", r.raw)
	}
	s.must(409, "POST", "/storage-locations", admin, map[string]any{"name": "x", "path": "in"})
	s.must(200, "PATCH", "/import-folders/"+folder, admin, map[string]any{"name": "New music"})
	s.must(404, "PATCH", "/import-folders/"+uuid.NewString(), admin, map[string]any{"name": "x"})

	if err := os.WriteFile(filepath.Join(media, "in", "nameless.wav"), wav(t, 1, 600), 0o644); err != nil {
		t.Fatal(err)
	}
	s.must(202, "POST", "/import-folders/run", admin, nil)
	var title map[string]any
	for range 300 {
		items := s.must(200, "GET", "/media?without_artist=true&state=needs_info", admin, nil).items()
		if len(items) == 1 {
			title = items[0]
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if title == nil {
		t.Fatal("not imported:", s.must(200, "GET", "/import-folders", admin, nil).raw)
	}
	if fields, _ := title["missing_fields"].([]any); len(fields) != 1 || fields[0] != "artist" {
		t.Errorf("missing fields: %v", title)
	}
	items := s.must(200, "GET", "/import-folders", admin, nil).items()
	if len(items) != 1 || items[0]["last_result"] == nil {
		t.Errorf("folders: %v", items)
	}
	id := title["id"].(string)
	if r = s.must(200, "PATCH", "/media/"+id, admin, map[string]any{"artist": "Someone"}); r.str("state") != "ready" {
		t.Errorf("with artist: %s", r.raw)
	}
	if r = s.must(200, "PATCH", "/media/"+id, admin, map[string]any{"artist": ""}); r.str("state") != "needs_info" {
		t.Errorf("without again: %s", r.raw)
	}
	// Jingles need none.
	if r = s.must(200, "PATCH", "/media/"+id, admin, map[string]any{"type": "jingle"}); r.str("state") != "ready" {
		t.Errorf("as jingle: %s", r.raw)
	}

	s.must(204, "DELETE", "/import-folders/"+folder, admin, nil)
	s.must(404, "DELETE", "/import-folders/"+folder, admin, nil)
}

// endless delivers zeros without end.
type endless struct{}

func (endless) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

// The categories of an upload replace the default category.
func TestUploadCategories(t *testing.T) {
	s, media := libraryServer(t)
	admin := s.admin()
	if err := os.Mkdir(filepath.Join(media, "store"), 0o755); err != nil {
		t.Fatal(err)
	}
	s.must(201, "POST", "/storage-locations", admin, map[string]any{"name": "store", "path": "store", "reserve_mb": 0})
	fallback := named(s.must(200, "GET", "/categories", admin, nil), "Default")["id"].(string)
	rock := s.must(201, "POST", "/categories", admin, map[string]any{"name": "Rock"}).str("id")
	jazz := s.must(201, "POST", "/categories", admin, map[string]any{"name": "Jazz"}).str("id")

	pitch := 300
	send := func(query string) response {
		pitch += 100
		return s.upload(admin, "?filename=Band+-+Song.wav"+query, "audio/wav", bytes.NewReader(wav(t, 1, pitch)))
	}
	categories := func(r response) []string {
		t.Helper()
		if r.status != 201 {
			t.Fatalf("upload: %d %s", r.status, r.raw)
		}
		ids := []string{}
		for _, id := range r.body["category_ids"].([]any) {
			ids = append(ids, id.(string))
		}
		slices.Sort(ids)
		return ids
	}
	sorted := func(ids ...string) []string {
		slices.Sort(ids)
		return ids
	}
	for query, want := range map[string][]string{
		"":                      sorted(fallback),
		"&category_ids=" + rock: sorted(rock),
		"&category_ids=" + rock + "," + jazz + "," + rock:       sorted(rock, jazz),
		"&category_ids=" + rock + "%2C" + strings.ToUpper(jazz): sorted(rock, jazz),
		"&category_ids=" + rock + "," + fallback:                sorted(rock, fallback),
		"&type=jingle&category_ids=" + jazz:                     sorted(jazz),
	} {
		if got := categories(send(query)); !slices.Equal(got, want) {
			t.Errorf("%q: %v, want %v", query, got, want)
		}
	}

	files := func() int {
		entries, err := os.ReadDir(filepath.Join(media, "store"))
		if err != nil {
			t.Fatal(err)
		}
		return len(entries)
	}
	before := files()
	for query, rule := range map[string]string{
		"&category_ids=" + uuid.NewString():              "unknown",
		"&category_ids=" + rock + "," + uuid.NewString(): "unknown",
		// An empty value is refused before the schema, so no rule is named.
		"&category_ids=":     "",
		"&category_ids=rock": "pattern",
	} {
		r := send(query)
		failed, _ := r.body["error"].(map[string]any)
		details, _ := failed["details"].(map[string]any)
		field, _ := details["field"].(string)
		got, _ := details["rule"].(string)
		if r.status != 400 || !strings.HasPrefix(field, "category_ids") || got != rule {
			t.Errorf("%q: %d %s", query, r.status, r.raw)
		}
	}
	// A category deleted while the file arrives leaves nothing behind.
	song := wav(t, 1, 2000)
	_, err := s.srv.library.Add(t.Context(), library.Upload{
		Body: bytes.NewReader(song), Size: int64(len(song)), Filename: "late.wav", Type: storage.TypeMusic,
		CategoryIDs: []uuid.UUID{uuid.New()},
	})
	if !errors.Is(err, storage.ErrInvalid) {
		t.Errorf("unknown category while storing: %v", err)
	}
	if files() != before {
		t.Errorf("%d files, want %d", files(), before)
	}

	// A restored title keeps its categories.
	song = wav(t, 1, 3000)
	upload := func(category string) response {
		return s.upload(admin, "?filename=kept.wav&category_ids="+category, "audio/wav", bytes.NewReader(song))
	}
	first := upload(rock)
	categories(first)
	if err := os.Remove(filepath.Join(media, "store", first.str("path"))); err != nil {
		t.Fatal(err)
	}
	again := upload(jazz)
	if got := categories(again); again.str("id") != first.str("id") || !slices.Equal(got, sorted(rock)) {
		t.Errorf("restored: %s", again.raw)
	}
}
