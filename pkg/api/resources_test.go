package api

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/utils"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

func TestStreamDefaults(t *testing.T) {
	s := startServer(t)
	admin := s.admin()
	r := s.newStream(admin, "  Radio One ")
	if r.str("name") != "Radio One" || r.str("timezone") != "UTC" {
		t.Errorf("name or timezone: %s", r.raw)
	}
	if r.num("grace_seconds") != 60 || r.num("dj_buffer_ms") != 2000 || r.body["max_wait_seconds"] != nil {
		t.Errorf("defaults: %s", r.raw)
	}
	for _, port := range []int{r.num("dj_port"), r.num("listener_port")} {
		if port < 8000 || port > 8999 {
			t.Errorf("port %d outside the default range", port)
		}
	}
	if r.num("dj_port") == r.num("listener_port") || r.body["restart_required"] != false {
		t.Errorf("unexpected: %s", r.raw)
	}
}

func TestParallelCreationNeverSharesPorts(t *testing.T) {
	s := startServer(t)
	admin := s.admin()
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if r := s.do("POST", "/streams", admin, map[string]any{"name": "p"}); r.status != 201 {
				t.Errorf("status %d: %s", r.status, r.raw)
			}
		}()
	}
	wg.Wait()
	ports := map[any]bool{}
	for _, st := range s.must(200, "GET", "/streams", admin, nil).items() {
		ports[st["dj_port"]] = true
		ports[st["listener_port"]] = true
	}
	if len(ports) != 40 {
		t.Errorf("%d distinct ports, want 40", len(ports))
	}
}

func TestPortRules(t *testing.T) {
	s := startServer(t, func(o *Options) {
		o.PortFree = func(port int) bool { return port != 8100 }
	})
	admin := s.admin()
	first := s.must(201, "POST", "/streams", admin,
		map[string]any{"name": "a", "dj_port": 8010, "listener_port": 8011})

	cases := []struct {
		name    string
		body    map[string]any
		status  int
		code    string
		details map[string]any
	}{
		{"taken by a stream", map[string]any{"name": "b", "dj_port": 8011}, 409, codePortInUse, map[string]any{"port": 8011.0}},
		{"taken by another program", map[string]any{"name": "b", "dj_port": 8100}, 409, codePortInUse, map[string]any{"port": 8100.0}},
		{"outside the range", map[string]any{"name": "b", "dj_port": 9100}, 400, codeValidation,
			map[string]any{"field": "dj_port", "rule": "port_range", "min": 8000.0, "max": 8999.0}},
		{"listener outside the range", map[string]any{"name": "b", "listener_port": 9100}, 400, codeValidation,
			map[string]any{"field": "listener_port", "rule": "port_range", "min": 8000.0, "max": 8999.0}},
		{"twice the same", map[string]any{"name": "b", "dj_port": 8020, "listener_port": 8020}, 400, codeValidation,
			map[string]any{"field": "listener_port", "rule": "ports_equal"}},
	}
	for _, c := range cases {
		r := s.do("POST", "/streams", admin, c.body)
		if r.status != c.status || r.code() != c.code || !reflect.DeepEqual(r.details(), c.details) {
			t.Errorf("%s: %d %s", c.name, r.status, r.raw)
		}
	}
	if items := s.must(200, "GET", "/streams", admin, nil).items(); len(items) != 1 {
		t.Errorf("rejected streams must not be stored: %d", len(items))
	}

	changes := []struct {
		name    string
		body    map[string]any
		status  int
		details map[string]any
	}{
		{"to a taken port", map[string]any{"dj_port": 8100}, 409, map[string]any{"port": 8100.0}},
		{"DJ port to the listener port", map[string]any{"dj_port": 8011}, 400,
			map[string]any{"field": "dj_port", "rule": "ports_equal"}},
		{"listener port to the DJ port", map[string]any{"listener_port": 8010}, 400,
			map[string]any{"field": "listener_port", "rule": "ports_equal"}},
		{"both to the same", map[string]any{"dj_port": 8020, "listener_port": 8020}, 400,
			map[string]any{"field": "listener_port", "rule": "ports_equal"}},
	}
	for _, c := range changes {
		r := s.do("PATCH", "/streams/"+first.str("id"), admin, c.body)
		if r.status != c.status || !reflect.DeepEqual(r.details(), c.details) {
			t.Errorf("change %s: %d %s", c.name, r.status, r.raw)
		}
	}

	swapped := s.must(200, "PATCH", "/streams/"+first.str("id"), admin,
		map[string]any{"dj_port": 8011, "listener_port": 8010})
	if swapped.num("dj_port") != 8011 || swapped.num("listener_port") != 8010 {
		t.Errorf("swapping the own ports must work: %s", swapped.raw)
	}
}

func TestPortRangeAndReservedPorts(t *testing.T) {
	s := startServer(t)
	admin := s.admin()

	s.must(200, "PATCH", "/settings", admin, map[string]any{"port_range_min": 9442, "port_range_max": 9444})
	around := s.newStream(admin, "around the API port")
	if around.num("dj_port") != 9442 || around.num("listener_port") != 9444 {
		t.Errorf("the API port 9443 is reserved: %s", around.raw)
	}
	if r := s.do("POST", "/streams", admin, map[string]any{"name": "full"}); r.code() != codeRangeExhausted {
		t.Errorf("range is full: %d %s", r.status, r.raw)
	}
	s.must(204, "DELETE", "/streams/"+around.str("id"), admin, nil)
	s.newStream(admin, "ports are free again")

	if r := s.do("PATCH", "/settings", admin, map[string]any{"port_range_min": 9000, "port_range_max": 8000}); r.status != 400 {
		t.Errorf("reversed range: %d %s", r.status, r.raw)
	}
}

func TestStreamUpdate(t *testing.T) {
	s := startServer(t)
	admin := s.admin()
	path := "/streams/" + s.newStream(admin, "a").str("id")

	r := s.must(200, "PATCH", path, admin, map[string]any{"max_wait_seconds": 600, "timezone": "Europe/Berlin"})
	if r.num("max_wait_seconds") != 600 || r.str("timezone") != "Europe/Berlin" {
		t.Errorf("update: %s", r.raw)
	}
	r = s.must(200, "PATCH", path, admin, map[string]any{"name": "b"})
	if r.num("max_wait_seconds") != 600 {
		t.Errorf("absent fields must stay: %s", r.raw)
	}
	r = s.must(200, "PATCH", path, admin, map[string]any{"max_wait_seconds": nil})
	if r.body["max_wait_seconds"] != nil {
		t.Errorf("null must switch the maximum wait off: %s", r.raw)
	}
	for name, body := range map[string]any{
		"unknown timezone": map[string]any{"timezone": "Mars/Olympus"},
		"local timezone":   map[string]any{"timezone": "Local"},
		"empty object":     map[string]any{},
		"unknown field":    map[string]any{"colour": "red"},
		"blank name":       map[string]any{"name": " "},
		"broken JSON":      "{",
		"wrong type":       map[string]any{"grace_seconds": "ten"},
	} {
		if r := s.do("PATCH", path, admin, body); r.status != 400 || r.code() != codeValidation {
			t.Errorf("%s: %d %s", name, r.status, r.raw)
		}
	}
	for _, c := range []struct {
		method, path string
		body         map[string]any
		field, rule  string
	}{
		{"PATCH", path, map[string]any{"timezone": "Mars/Olympus"}, "timezone", "timezone"},
		{"PATCH", path, map[string]any{"name": " "}, "name", "blank"},
		{"POST", "/keys", map[string]any{"name": " ", "role": "viewer"}, "name", "blank"},
		{"PATCH", "/media/" + uuid.NewString(), map[string]any{"title": " "}, "title", "blank"},
	} {
		r := s.do(c.method, c.path, admin, c.body)
		want := map[string]any{"field": c.field, "rule": c.rule}
		if r.status != 400 || !reflect.DeepEqual(r.details(), want) {
			t.Errorf("%s %s: %d %s", c.method, c.path, r.status, r.raw)
		}
	}
	s.must(404, "PATCH", "/streams/"+uuid.NewString(), admin, map[string]any{"name": "x"})
	if r := s.do("POST", "/streams", admin, `{"name":"`+strings.Repeat("x", maxBody)+`"}`); r.status != 413 {
		t.Errorf("oversized body: %d %s", r.status, r.raw)
	}
}

type runningRuntime struct {
	idleRuntime
	ports map[uuid.UUID]int
}

func (r runningRuntime) RestartRequired(s storage.Stream) bool {
	port, running := r.ports[s.ID]
	return running && port != s.DJPort
}

func TestRestartRequired(t *testing.T) {
	runtime := runningRuntime{ports: map[uuid.UUID]int{}}
	s := startServer(t, func(o *Options) { o.Runtime = runtime })
	admin := s.admin()
	created := s.newStream(admin, "a")
	path := "/streams/" + created.str("id")
	runtime.ports[uuid.MustParse(created.str("id"))] = created.num("dj_port")

	if r := s.must(200, "PATCH", path, admin, map[string]any{"name": "b"}); r.body["restart_required"] != false {
		t.Errorf("a new name needs no restart: %s", r.raw)
	}
	if r := s.must(200, "PATCH", path, admin, map[string]any{"dj_port": 8500}); r.body["restart_required"] != true {
		t.Errorf("a new port needs a restart: %s", r.raw)
	}
}

func TestTryListen(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if tryListen("", port) {
		t.Error("a port used on one address must count as busy")
	}
	_ = listener.Close()
	if !tryListen("", port) {
		t.Error("a released port must count as free")
	}
}

func TestDJs(t *testing.T) {
	s := startServer(t)
	admin := s.admin()
	stream := s.newStream(admin, "a").str("id")
	dj := s.newDJ(admin, "Alice")

	if r := s.do("POST", "/djs", admin, map[string]any{"username": "alice", "password": "another-password"}); r.status != 409 {
		t.Errorf("user names ignore case: %d %s", r.status, r.raw)
	}
	for name, body := range map[string]any{
		"short password": map[string]any{"username": "bob", "password": "short"},
		"colon in name":  map[string]any{"username": "a:b", "password": "long-enough-password"},
	} {
		if r := s.do("POST", "/djs", admin, body); r.status != 400 {
			t.Errorf("%s: %d %s", name, r.status, r.raw)
		}
	}

	path := "/streams/" + stream + "/djs/" + dj
	s.must(204, "PUT", path, admin, nil)
	s.must(204, "PUT", path, admin, nil)
	s.must(404, "PUT", "/streams/"+stream+"/djs/"+uuid.NewString(), admin, nil)
	if items := s.must(200, "GET", "/streams/"+stream+"/djs", admin, nil).items(); len(items) != 1 {
		t.Errorf("granted DJs: %v", items)
	}

	r := s.must(200, "PATCH", "/djs/"+dj, admin, map[string]any{"password": "a-brand-new-password", "enabled": false})
	if strings.Contains(r.raw, "password") || r.body["enabled"] != false {
		t.Errorf("update: %s", r.raw)
	}

	s.must(204, "DELETE", path, admin, nil)
	s.must(404, "DELETE", path, admin, nil)
	s.must(204, "PUT", path, admin, nil)
	s.must(204, "DELETE", "/streams/"+stream, admin, nil)
	r = s.must(200, "GET", "/djs/"+dj, admin, nil)
	if ids, _ := r.body["stream_ids"].([]any); len(ids) != 0 {
		t.Errorf("deleting a stream removes the grant: %s", r.raw)
	}
	s.must(204, "DELETE", "/djs/"+dj, admin, nil)
	s.must(404, "GET", "/djs/"+dj, admin, nil)
}

func TestAuditLog(t *testing.T) {
	s := startServer(t)
	admin := s.admin()
	stream := s.newStream(admin, "before").str("id")
	s.must(200, "PATCH", "/streams/"+stream, admin, map[string]any{"name": "after"})
	s.must(200, "PATCH", "/streams/"+stream, admin, map[string]any{"name": "after"}) // no change
	dj := s.newDJ(admin, "alice")
	s.must(200, "PATCH", "/djs/"+dj, admin, map[string]any{"password": "a-brand-new-password"})
	s.must(400, "POST", "/streams", admin, map[string]any{"name": "x", "timezone": "Nowhere"})

	r := s.must(200, "GET", "/audit", admin, nil)
	var actions []string
	for _, entry := range r.items() {
		actions = append(actions, entry["action"].(string))
	}
	want := "dj.update,dj.create,stream.update,stream.create,key.create"
	if got := strings.Join(actions, ","); got != want {
		t.Errorf("actions %s, want %s", got, want)
	}
	for _, secret := range []string{admin, "correct-horse-battery", "a-brand-new-password", "argon2id"} {
		if strings.Contains(r.raw, secret) {
			t.Errorf("secret %q in the change log", secret)
		}
	}
	if !strings.Contains(r.raw, `"name":["before","after"]`) || !strings.Contains(r.raw, `"password":"***"`) {
		t.Errorf("changes are incomplete: %s", r.raw)
	}
	newest := r.items()[0]["id"].(float64)
	page := s.must(200, "GET", "/audit?limit=2&before="+big.NewInt(int64(newest)).String(), admin, nil)
	if len(page.items()) != 2 || page.items()[0]["id"].(float64) >= newest {
		t.Errorf("paging: %s", page.raw)
	}
	if page.items()[0]["actor_name"] != "root" {
		t.Errorf("actor: %s", page.raw)
	}
}

func TestPlainHTTPIsRejected(t *testing.T) {
	s := startServer(t)
	res, err := http.Get("http://" + s.address + basePath + "/health")
	if err != nil {
		return // refusing the connection is fine too
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Errorf("plain HTTP answered with %d", res.StatusCode)
	}
}

func (s *testServer) servedFingerprint() string {
	s.t.Helper()
	conn, err := tls.Dial("tcp", s.address, &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		s.t.Fatal(err)
	}
	defer conn.Close()
	return utils.Fingerprint(&tls.Certificate{Certificate: [][]byte{conn.ConnectionState().PeerCertificates[0].Raw}})
}

func expiredCertificate(t *testing.T) (certPEM, keyPEM string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotBefore:    time.Now().Add(-48 * time.Hour),
		NotAfter:     time.Now().Add(-24 * time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, &template, &template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}))
}

func TestCertificateReplacement(t *testing.T) {
	s := startServer(t)
	admin := s.admin()

	info := s.must(200, "GET", "/tls", admin, nil)
	old := s.servedFingerprint()
	if info.body["self_signed"] != true || info.str("fingerprint_sha256") != old {
		t.Errorf("start certificate: %s", info.raw)
	}

	certPEM, keyPEM, err := utils.SelfSigned()
	if err != nil {
		t.Fatal(err)
	}
	_, otherKey, err := utils.SelfSigned()
	if err != nil {
		t.Fatal(err)
	}
	expiredCert, expiredKey := expiredCertificate(t)
	for name, body := range map[string]map[string]any{
		"wrong key": {"certificate_pem": string(certPEM), "private_key_pem": string(otherKey)},
		"expired":   {"certificate_pem": expiredCert, "private_key_pem": expiredKey},
		"garbage":   {"certificate_pem": "x", "private_key_pem": "y"},
	} {
		if r := s.do("PUT", "/tls", admin, body); r.status != 400 {
			t.Errorf("%s: %d %s", name, r.status, r.raw)
		}
	}
	if s.servedFingerprint() != old {
		t.Error("a rejected certificate must not be used")
	}

	r := s.must(200, "PUT", "/tls", admin,
		map[string]any{"certificate_pem": string(certPEM), "private_key_pem": string(keyPEM)})
	current := s.servedFingerprint()
	if current == old || r.str("fingerprint_sha256") != current || r.body["self_signed"] != false {
		t.Errorf("new certificate is not served: %s", r.raw)
	}
	if audit := s.must(200, "GET", "/audit", admin, nil); strings.Contains(audit.raw, "PRIVATE KEY") {
		t.Error("private key in the change log")
	}

	s.stop()
	restarted := startOn(t, s.store, s.cfg)
	if restarted.servedFingerprint() != current {
		t.Error("the certificate must survive a restart")
	}
}

func TestEvents(t *testing.T) {
	s := startServer(t)
	admin := s.admin()
	own := s.newStream(admin, "own").str("id")
	foreign := s.newStream(admin, "foreign").str("id")
	restricted, restrictedID := s.newKey(admin, "viewer", own)

	all := s.dial(admin)
	limited := s.dial(restricted)

	s.must(200, "PATCH", "/streams/"+foreign, admin, map[string]any{"name": "foreign 2"})
	s.must(200, "PATCH", "/streams/"+own, admin, map[string]any{"name": "own 2"})

	event, _ := readEvent(t, all)
	if event.Type != "stream.updated" || event.StreamID.String() != foreign || event.At.IsZero() {
		t.Errorf("first event: %+v", event)
	}
	event, _ = readEvent(t, limited)
	if event.StreamID.String() != own || event.Data["name"] != "own 2" {
		t.Errorf("a restricted key only gets its streams: %+v", event)
	}

	s.must(204, "DELETE", "/keys/"+restrictedID, admin, nil)
	if _, status := readEvent(t, limited); status != websocket.StatusPolicyViolation {
		t.Errorf("revocation must close with 1008, got %d", status)
	}

	if r := s.do("GET", "/events", admin, nil); r.status != http.StatusUpgradeRequired {
		t.Errorf("without upgrade: %d %s", r.status, r.raw)
	}
}

func TestEventsEndWithAccessOrServer(t *testing.T) {
	s := startServer(t)
	byEnv := s.dial(envAdminKey)
	admin := s.admin()
	if _, status := readEvent(t, byEnv); status != websocket.StatusPolicyViolation {
		t.Errorf("the .env key lost its access, got %d", status)
	}

	expiring := s.must(201, "POST", "/keys", admin, map[string]any{
		"name": "short", "role": "viewer", "expires_at": time.Now().Add(1500 * time.Millisecond).Format(time.RFC3339Nano),
	}).str("secret")
	if _, status := readEvent(t, s.dial(expiring)); status != websocket.StatusPolicyViolation {
		t.Errorf("expiry must close with 1008, got %d", status)
	}

	conn := s.dial(admin)
	closed := make(chan websocket.StatusCode, 1)
	go func() {
		_, status := readEvent(t, conn)
		closed <- status
	}()
	time.Sleep(200 * time.Millisecond)
	s.stop()
	if status := <-closed; status != websocket.StatusGoingAway {
		t.Errorf("shutdown must close with 1001, got %d", status)
	}
}

func TestGermanSystemLanguage(t *testing.T) {
	s := startServer(t, func(o *Options) { o.Config.Lang = i18n.DE })
	r := s.must(401, "GET", "/me", "", nil)
	if !strings.Contains(r.raw, "API-Schlüssel fehlt") || r.code() != codeUnauthorized {
		t.Errorf("German message with stable code: %s", r.raw)
	}
	doc := s.must(200, "GET", "/openapi.yaml", "", nil)
	if !strings.Contains(doc.raw, "Lebenszeichen ohne Anmeldung") {
		t.Error("the API description is not German")
	}
}
