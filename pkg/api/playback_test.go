package api

import (
	"io"
	"log/slog"
	"net"
	"strconv"
	"testing"

	"github.com/Daries-info/Tonveil/pkg/listener"
	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/storage/storagetest"
	"github.com/Daries-info/Tonveil/pkg/stream"
	"github.com/Daries-info/Tonveil/pkg/stream/ingest"
	"github.com/Daries-info/Tonveil/pkg/utils"
)

// startWithEngine runs the API with a real stream engine.
func startWithEngine(t *testing.T) *testServer {
	t.Helper()
	store, cfg := storagetest.New(t)
	cfg.AdminKey, cfg.APIPort, cfg.Bind = envAdminKey, 9443, "127.0.0.1"
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	hub, certs := utils.NewHub(), &utils.CertHolder{}
	var s *testServer
	settings := func() storage.Settings { return s.srv.Settings() }
	djs, err := ingest.New(ingest.Options{Store: store, Certs: certs, Logger: logger, Settings: settings})
	if err != nil {
		t.Fatal(err)
	}
	engine := stream.New(stream.Options{
		Store: store, Hub: hub, Logger: logger, Bind: cfg.Bind, Settings: settings,
		DJ:       djs.Serve,
		Listener: listener.New(listener.Options{Certs: certs, Logger: logger}).Serve,
	})
	s = startOn(t, store, cfg, func(o *Options) { o.Runtime, o.Hub, o.Certs = engine, hub, certs })
	t.Cleanup(engine.Close)
	return s
}

func open(port int) bool {
	c, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

func TestStreamControl(t *testing.T) {
	s := startWithEngine(t)
	admin := s.admin()
	// Away from the ports other test packages use.
	s.must(200, "PATCH", "/settings", admin, map[string]any{"port_range_min": 22000, "port_range_max": 22999})
	created := s.newStream(admin, "radio")
	path := "/streams/" + created.str("id")
	dj, listen := created.num("dj_port"), created.num("listener_port")

	status := s.must(200, "GET", path+"/status", admin, nil)
	if status.body["running"] != false || status.str("program") != "offline" || status.body["enabled"] != false || open(listen) {
		t.Errorf("a new stream is stopped: %s", status.raw)
	}
	if r := s.do("POST", path+"/dj/disconnect", admin, nil); r.status != 409 || r.code() != codeNoDJ {
		t.Errorf("disconnect without DJ: %d %s", r.status, r.raw)
	}

	status = s.must(200, "POST", path+"/start", admin, nil)
	if status.body["running"] != true || status.body["enabled"] != true || status.str("program") != "silence" ||
		status.str("title") != "radio" || !open(dj) || !open(listen) {
		t.Errorf("started: %s", status.raw)
	}
	s.must(200, "POST", path+"/start", admin, nil) // already running

	// A new port needs a restart; going back to the port in use is no conflict.
	changed := s.must(200, "PATCH", path, admin, map[string]any{"listener_port": listen + 100})
	if changed.body["restart_required"] != true {
		t.Errorf("port change: %s", changed.raw)
	}
	s.must(200, "PATCH", path, admin, map[string]any{"listener_port": listen})
	s.must(200, "PATCH", path, admin, map[string]any{"listener_port": listen + 100, "default_bitrate": 192})
	status = s.must(200, "POST", path+"/restart", admin, nil)
	if status.body["restart_required"] != false || !open(listen+100) || open(listen) {
		t.Errorf("restarted: %s", status.raw)
	}

	status = s.must(200, "POST", path+"/stop", admin, nil)
	if status.body["running"] != false || status.body["enabled"] != false || open(dj) {
		t.Errorf("stopped: %s", status.raw)
	}

	// A foreign program holds the port.
	blocker, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(dj))
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Close()
	for _, action := range []string{"/start", "/restart"} {
		r := s.do("POST", path+action, admin, nil)
		failure, _ := r.body["error"].(map[string]any)
		details, _ := failure["details"].(map[string]any)
		if r.status != 409 || r.code() != codePortInUse || details["port"] != float64(dj) {
			t.Errorf("%s on a busy port: %d %s", action, r.status, r.raw)
		}
	}
	status = s.must(200, "GET", path+"/status", admin, nil)
	details, _ := status.body["last_error_details"].(map[string]any)
	if status.body["enabled"] != false || status.str("last_error") == "" ||
		status.str("last_error_code") != codePortInUse || details["port"] != float64(dj) {
		t.Errorf("after a failed start: %s", status.raw)
	}

	var actions []any
	for _, entry := range s.must(200, "GET", "/audit", admin, nil).items() {
		if entry["action"] == "stream.start" || entry["action"] == "stream.stop" || entry["action"] == "stream.restart" {
			actions = append(actions, entry["action"])
		}
	}
	if len(actions) != 3 {
		t.Errorf("audit: %v", actions)
	}

	// Deleting a running stream closes its ports.
	_ = blocker.Close()
	status = s.must(200, "POST", path+"/start", admin, nil)
	for _, field := range []string{"last_error", "last_error_code", "last_error_details"} {
		if _, ok := status.body[field]; ok {
			t.Errorf("%s after a successful start: %s", field, status.raw)
		}
	}
	s.must(204, "DELETE", path, admin, nil)
	if open(dj) || open(listen+100) {
		t.Error("ports of a deleted stream are open")
	}
}
