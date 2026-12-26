package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRun(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("format") == "aac" {
			http.Error(w, "no", http.StatusBadRequest)
			return
		}
		w.Header().Set("Transfer-Encoding", "identity")
		for r.Context().Err() == nil {
			if _, err := w.Write(make([]byte, 1600)); err != nil {
				return
			}
			w.(http.Flusher).Flush()
			time.Sleep(100 * time.Millisecond)
		}
	}))
	defer server.Close()

	cfg, err := parse([]string{"-url", server.URL, "-variants", "mp3:128,aac:192", "-listeners", "4",
		"-rate", "100", "-duration", "500ms"})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	report(&out, run(t.Context(), cfg))
	for _, want := range []string{"4 started, 2 got audio", "mp3:128: 2 listeners", "failed 2: status"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("%q is missing in:\n%s", want, out.String())
		}
	}
}

func TestParse(t *testing.T) {
	for _, args := range [][]string{
		{}, {"-url", "host:1"}, {"-url", "http://h:1", "-variants", "mp3"},
		{"-url", "http://h:1", "-listeners", "0"}, {"-url", "http://h:1", "-sources", "300"},
	} {
		if _, err := parse(args); err == nil {
			t.Errorf("%v was accepted", args)
		}
	}
}
