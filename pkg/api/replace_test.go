package api

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// replaceFile sends a new file for a title.
func (s *testServer) replaceFile(key, id, filename string, data []byte) response {
	s.t.Helper()
	req, err := http.NewRequest("PUT", s.url("/media/"+id+"/file?filename="+filename), bytes.NewReader(data))
	if err != nil {
		s.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "audio/wav")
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
		s.t.Fatalf("replace: %v in %q", err, raw)
	}
	s.checkResponse(req, res, raw)
	if res.ProtoMajor != 2 {
		s.t.Errorf("replace: spoken %s", res.Proto)
	}
	return out
}

func TestReplaceMediaFile(t *testing.T) {
	// Shorter than the analysis of a long title, which must not end the request.
	normal := uploadIdle
	t.Cleanup(func() { uploadIdle = normal })
	uploadIdle = 1500 * time.Millisecond

	s, media := libraryServer(t)
	admin := s.admin()
	// Like curl and browsers: deadlines end a stream of HTTP/2 while the server
	// works, not only when it reads or writes.
	// A new transport, as a used one keeps its protocol.
	s.client = &http.Client{Timeout: time.Minute, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, ForceAttemptHTTP2: true,
	}}
	t.Cleanup(s.client.CloseIdleConnections)
	if err := os.MkdirAll(filepath.Join(media, "music"), 0o755); err != nil {
		t.Fatal(err)
	}
	s.must(201, "POST", "/storage-locations", admin, map[string]any{"name": "music", "path": "music", "reserve_mb": 0})
	id := s.upload(admin, "?filename=Band+-+Song.wav", "audio/wav", bytes.NewReader(wav(t, 2, 440))).str("id")
	s.must(200, "PATCH", "/media/"+id, admin, map[string]any{"start_cut_ms": 500})

	// Long to analyse, but small: the upload itself must not stall on a slow
	// disk for longer than the shortened deadline.
	long := wavFile(t, 600, 500, 8000, 1)
	before := time.Now()
	r := s.replaceFile(admin, id, "new.wav", long)
	if r.status != 200 || r.str("state") != "ready" || r.str("title") != "Song" || r.num("duration_ms") < 599000 ||
		r.body["start_cut_ms"] != nil || r.str("original_name") != "new.wav" {
		t.Fatalf("replace: %d %s", r.status, r.raw)
	}
	if took := time.Since(before); took < 2*uploadIdle {
		t.Logf("the analysis was too quick to test the deadlines: %s", took)
	}
	files := func() []string {
		t.Helper()
		found, err := filepath.Glob(filepath.Join(media, "music", id+"*"))
		if err != nil {
			t.Fatal(err)
		}
		return found
	}
	if found := files(); len(found) != 1 || filepath.Base(found[0]) != id+"~1.wav" {
		t.Errorf("files: %v", found)
	}
	logged := false
	for _, entry := range s.must(200, "GET", "/audit", admin, nil).items() {
		logged = logged || entry["action"] == "media.replace"
	}
	if !logged {
		t.Error("not in the audit log")
	}

	if r := s.replaceFile(admin, "00000000-0000-0000-0000-000000000001", "a.wav", wav(t, 1, 600)); r.status != 404 {
		t.Errorf("unknown: %d %s", r.status, r.raw)
	}
	s.must(204, "DELETE", "/media/"+id, admin, nil)
	if r := s.replaceFile(admin, id, "a.wav", wav(t, 1, 600)); r.status != 409 || r.code() != codeConflict {
		t.Errorf("removed: %d %s", r.status, r.raw)
	}
	s.must(204, "DELETE", "/media/"+id+"?delete_file=true", admin, nil)
	if found := files(); len(found) != 0 {
		t.Errorf("files left: %v", found)
	}
}
