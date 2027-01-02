package api

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/getkin/kin-openapi/openapi3filter"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/storage/storagetest"
	"github.com/Daries-info/Tonveil/pkg/utils"
)

const envAdminKey = "test-env-admin-key-0123456789-abcdefghij"

type testServer struct {
	t       *testing.T
	srv     *Server
	store   *storage.Store
	cfg     utils.Config
	address string
	client  *http.Client
	stop    func()
}

type response struct {
	status int
	header http.Header
	body   map[string]any
	raw    string
}

func (r response) code() string {
	e, _ := r.body["error"].(map[string]any)
	code, _ := e["code"].(string)
	return code
}

// details of an error answer; nil if it has none.
func (r response) details() map[string]any {
	e, _ := r.body["error"].(map[string]any)
	details, _ := e["details"].(map[string]any)
	return details
}

func (r response) str(field string) string {
	v, _ := r.body[field].(string)
	return v
}

func (r response) num(field string) int {
	v, _ := r.body[field].(float64)
	return int(v)
}

func (r response) items() []map[string]any {
	list, _ := r.body["items"].([]any)
	items := []map[string]any{}
	for _, v := range list {
		item, _ := v.(map[string]any)
		items = append(items, item)
	}
	return items
}

func startServer(t *testing.T, change ...func(*Options)) *testServer {
	t.Helper()
	store, cfg := storagetest.New(t)
	cfg.AdminKey = envAdminKey
	cfg.APIPort = 9443
	return startOn(t, store, cfg, change...)
}

// startOn runs a server on an existing database.
func startOn(t *testing.T, store *storage.Store, cfg utils.Config, change ...func(*Options)) *testServer {
	t.Helper()
	options := Options{
		Store:      store,
		Config:     cfg,
		Logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
		PortFree:   func(int) bool { return true },
		Revalidate: 200 * time.Millisecond,

		TotalsPause: 20 * time.Millisecond,
	}
	for _, c := range change {
		c(&options)
	}
	srv, err := New(context.Background(), options)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, listener) }()
	stopped := false
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		cancel()
		select {
		case <-done:
		case <-time.After(15 * time.Second):
			t.Error("server did not stop")
		}
	}
	t.Cleanup(stop)
	return &testServer{
		t:       t,
		srv:     srv,
		store:   store,
		cfg:     cfg,
		address: listener.Addr().String(),
		stop:    stop,
		client: &http.Client{
			Timeout: 20 * time.Second,
			Transport: &http.Transport{
				TLSClientConfig:   &tls.Config{InsecureSkipVerify: true},
				DisableKeepAlives: true,
			},
		},
	}
}

func (s *testServer) url(path string) string { return "https://" + s.address + basePath + path }

// do sends a request and checks the answer against the API description.
// body may be nil, a string (sent as is) or a value to encode as JSON.
func (s *testServer) do(method, path, key string, body any) response {
	s.t.Helper()
	var reader io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		reader = bytes.NewBufferString(b)
	default:
		data, err := json.Marshal(b)
		if err != nil {
			s.t.Fatal(err)
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, s.url(path), reader)
	if err != nil {
		s.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	res, err := s.client.Do(req)
	if err != nil {
		s.t.Errorf("%s %s: %v", method, path, err)
		return response{}
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		s.t.Error(err)
	}
	out := response{status: res.StatusCode, header: res.Header, raw: string(raw)}
	if res.Header.Get("Content-Type") == "application/json" {
		if err := json.Unmarshal(raw, &out.body); err != nil {
			s.t.Errorf("%s %s: %v", method, path, err)
		}
	}
	s.checkResponse(req, res, raw)
	return out
}

func (s *testServer) checkResponse(req *http.Request, res *http.Response, raw []byte) {
	s.t.Helper()
	route, params, err := s.srv.router.FindRoute(req)
	if err != nil || res.Header.Get("Content-Type") == "application/yaml" {
		return
	}
	options := &openapi3filter.Options{IncludeResponseStatus: true}
	input := &openapi3filter.ResponseValidationInput{
		RequestValidationInput: &openapi3filter.RequestValidationInput{
			Request: req, PathParams: params, Route: route, Options: options,
		},
		Status:  res.StatusCode,
		Header:  res.Header,
		Options: options,
	}
	input.SetBodyBytes(raw)
	if err := openapi3filter.ValidateResponse(req.Context(), input); err != nil {
		s.t.Errorf("%s %s: answer %d does not match openapi.yaml: %v", req.Method, req.URL.Path, res.StatusCode, err)
	}
}

// must fails the test unless the status matches.
func (s *testServer) must(status int, method, path, key string, body any) response {
	s.t.Helper()
	r := s.do(method, path, key, body)
	if r.status != status {
		s.t.Fatalf("%s %s: status %d, want %d: %s", method, path, r.status, status, r.raw)
	}
	return r
}

// admin creates a permanent admin key with the key from .env.
func (s *testServer) admin() string {
	s.t.Helper()
	return s.must(201, "POST", "/keys", envAdminKey, map[string]any{"name": "root", "role": "admin"}).str("secret")
}

func (s *testServer) newKey(admin, role string, streams ...string) (secret, id string) {
	s.t.Helper()
	body := map[string]any{"name": role, "role": role}
	if len(streams) > 0 {
		body["stream_ids"] = streams
	}
	r := s.must(201, "POST", "/keys", admin, body)
	return r.str("secret"), r.str("id")
}

func (s *testServer) newStream(admin, name string) response {
	s.t.Helper()
	return s.must(201, "POST", "/streams", admin, map[string]any{"name": name})
}

func (s *testServer) newDJ(admin, username string) string {
	s.t.Helper()
	return s.must(201, "POST", "/djs", admin,
		map[string]any{"username": username, "password": "correct-horse-battery"}).str("id")
}

func (s *testServer) dial(key string) *websocket.Conn {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "wss://"+s.address+basePath+"/events", &websocket.DialOptions{
		HTTPClient: s.client,
		HTTPHeader: http.Header{"Authorization": {"Bearer " + key}},
	})
	if err != nil {
		s.t.Fatal(err)
	}
	s.t.Cleanup(func() { _ = conn.CloseNow() })
	return conn
}

// readEvent returns the next event, or the close status of the connection.
func readEvent(t *testing.T, conn *websocket.Conn) (utils.Event, websocket.StatusCode) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var event utils.Event
	_, data, err := conn.Read(ctx)
	if err != nil {
		status := websocket.CloseStatus(err)
		if status == -1 {
			t.Fatalf("no event and no close frame: %v", err)
		}
		return event, status
	}
	if err := json.Unmarshal(data, &event); err != nil {
		t.Fatal(err)
	}
	return event, 0
}
