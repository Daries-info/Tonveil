package api

import (
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/google/uuid"

	spec "github.com/Daries-info/Tonveil/api"
)

var (
	everyRole   = []string{"admin", "manager", "operator", "viewer"}
	djReaders   = []string{"admin", "manager", "operator"}
	managers    = []string{"admin", "manager"}
	adminsOnly  = []string{"admin"}
	controllers = []string{"admin", "manager", "operator"}
)

// expected is written by hand on purpose: it must not come from the same
// source as the rules it checks.
var expected = map[string][]string{
	"getMe":           everyRole,
	"listKeys":        adminsOnly,
	"createKey":       adminsOnly,
	"getKey":          adminsOnly,
	"revokeKey":       adminsOnly,
	"listStreams":     everyRole,
	"createStream":    managers,
	"getStream":       everyRole,
	"updateStream":    managers,
	"deleteStream":    managers,
	"getStreamStatus": everyRole,
	"startStream":     controllers,
	"stopStream":      controllers,
	"restartStream":   controllers,
	"disconnectDj":    controllers,
	"listDjBlocks":    djReaders,
	"liftDjBlock":     controllers,
	"listStreamDjs":   djReaders,
	"grantStreamDj":   managers,
	"revokeStreamDj":  managers,
	"listDjs":         djReaders,
	"getDj":           djReaders,
	"createDj":        managers,
	"updateDj":        managers,
	"deleteDj":        managers,
	"getSettings":     managers,
	"updateSettings":  adminsOnly,
	"getTls":          adminsOnly,
	"setTls":          adminsOnly,
	"listAudit":       adminsOnly,
	"subscribeEvents": everyRole,

	"listLocations":  adminsOnly,
	"createLocation": adminsOnly,
	"updateLocation": adminsOnly,
	"deleteLocation": adminsOnly,
	"checkLocation":  adminsOnly,

	"listImportFolders":  adminsOnly,
	"createImportFolder": adminsOnly,
	"updateImportFolder": adminsOnly,
	"deleteImportFolder": adminsOnly,
	"runImport":          adminsOnly,

	"listMedia":           everyRole,
	"getMedia":            everyRole,
	"getRotation":         everyRole,
	"listCategories":      everyRole,
	"uploadMedia":         managers,
	"replaceMediaFile":    managers,
	"getBackup":           adminsOnly,
	"setBackup":           adminsOnly,
	"runBackup":           adminsOnly,
	"testBackupTarget":    adminsOnly,
	"listBackupSnapshots": adminsOnly,
	"updateMedia":         managers,
	"deleteMedia":         managers,
	"restoreMedia":        managers,
	"setRotation":         managers,
	"setRotationDay":      managers,
	"setRotationBulk":     managers,
	"createCategory":      managers,
	"updateCategory":      managers,
	"deleteCategory":      managers,
	"assignCategory":      managers,

	"listPlaylists":        everyRole,
	"getPlaylist":          everyRole,
	"createPlaylist":       managers,
	"updatePlaylist":       managers,
	"deletePlaylist":       managers,
	"replacePlaylistItems": managers,
	"addPlaylistItems":     managers,
	"removePlaylistItem":   managers,

	"listSchedules":  everyRole,
	"createSchedule": managers,
	"updateSchedule": managers,
	"deleteSchedule": managers,
	"listInserts":    everyRole,
	"createInsert":   managers,
	"updateInsert":   managers,
	"deleteInsert":   managers,

	"skipTrack":  controllers,
	"putDjOnAir": controllers,
	"getHistory": everyRole,

	"getStatistics": everyRole,
	"getGeoip":      managers,
	"setGeoip":      adminsOnly,
	"deleteGeoip":   adminsOnly,
	"updateGeoip":   adminsOnly,
}

// restrictedMayCall are the operations without a stream in their path that a
// key restricted to some streams may still call. The playlist operations check
// the stream of the playlist themselves; TestRestrictedPlaylists covers each.
var restrictedMayCall = []string{
	"getMe", "listStreams", "subscribeEvents",
	"listMedia", "getMedia", "getRotation", "listCategories",
	"listPlaylists", "getPlaylist", "createPlaylist", "updatePlaylist", "deletePlaylist",
	"replacePlaylistItems", "addPlaylistItems", "removePlaylistItem",
}

var publicOperations = []string{"getHealth", "getOpenapi"}

type operation struct {
	id, method, path string
}

func operations(t *testing.T) []operation {
	t.Helper()
	doc, err := openapi3.NewLoader().LoadFromData(spec.OpenAPI)
	if err != nil {
		t.Fatal(err)
	}
	var list []operation
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			list = append(list, operation{op.OperationID, method, path})
		}
	}
	slices.SortFunc(list, func(a, b operation) int { return strings.Compare(a.id, b.id) })
	return list
}

// request fills the path and gives writing methods an empty object, which
// passes the permission check and then fails validation without any effect.
func (o operation) request(streamID string) (method, path string, body any) {
	path = strings.NewReplacer(
		"{streamId}", streamID,
		"{keyId}", uuid.NewString(),
		"{djId}", uuid.NewString(),
		"{locationId}", uuid.NewString(),
		"{folderId}", uuid.NewString(),
		"{mediaId}", uuid.NewString(),
		"{categoryId}", uuid.NewString(),
		"{playlistId}", uuid.NewString(),
		"{itemId}", uuid.NewString(),
		"{scheduleId}", uuid.NewString(),
		"{insertId}", uuid.NewString(),
		"{date}", "2030-01-01",
	).Replace(o.path)
	if o.method == "POST" || o.method == "PATCH" || o.id == "setTls" || o.id == "setGeoip" || o.id == "setBackup" {
		body = "{}"
	}
	return o.method, path, body
}

func TestEveryRouteHasARule(t *testing.T) {
	s := startServer(t)
	routes := s.srv.echo.Routes()
	if len(routes) != len(operations(t)) {
		t.Errorf("%d routes but %d operations", len(routes), len(operations(t)))
	}
	for _, r := range routes {
		if _, ok := s.srv.policy.Rule(r.Method, r.Path); !ok {
			t.Errorf("route %s %s has no rule", r.Method, r.Path)
		}
	}
}

func TestPermissionMatrix(t *testing.T) {
	s := startServer(t)
	admin := s.admin()
	keys := map[string]string{"admin": admin}
	for _, role := range everyRole[1:] {
		keys[role], _ = s.newKey(admin, role)
	}
	for _, op := range operations(t) {
		if slices.Contains(publicOperations, op.id) {
			method, path, body := op.request(uuid.NewString())
			if r := s.do(method, path, "", body); r.status != 200 {
				t.Errorf("%s must work without a key: %d", op.id, r.status)
			}
			continue
		}
		allowed, listed := expected[op.id]
		if !listed {
			t.Errorf("operation %s is missing in the permission table of this test", op.id)
			continue
		}
		method, path, body := op.request(uuid.NewString())
		if r := s.do(method, path, "", body); r.status != 401 {
			t.Errorf("%s without key: %d, want 401", op.id, r.status)
		}
		for _, role := range everyRole {
			method, path, body := op.request(uuid.NewString())
			r := s.do(method, path, keys[role], body)
			if r.status >= 500 {
				t.Errorf("%s as %s: server error %d %s", op.id, role, r.status, r.raw)
			}
			denied := r.status == 401 || r.status == 403
			if want := !slices.Contains(allowed, role); denied != want {
				t.Errorf("%s as %s: status %d, denied = %v, want %v", op.id, role, r.status, denied, want)
			}
		}
	}
}

func TestRestrictedKey(t *testing.T) {
	s := startServer(t)
	admin := s.admin()
	own := s.newStream(admin, "own").str("id")
	foreign := s.newStream(admin, "foreign").str("id")
	dj := s.newDJ(admin, "alice")
	s.must(204, "PUT", "/streams/"+own+"/djs/"+dj, admin, nil)
	s.must(204, "PUT", "/streams/"+foreign+"/djs/"+dj, admin, nil)
	key, _ := s.newKey(admin, "manager", own)

	me := s.must(200, "GET", "/me", key, nil)
	if me.str("server_version") != "dev" {
		t.Errorf("a server without a version says dev: %s", me.raw)
	}
	if me.body["all_streams"] != false {
		t.Errorf("a key with stream_ids must be restricted: %s", me.raw)
	}
	list := s.must(200, "GET", "/streams", key, nil).items()
	if len(list) != 1 || list[0]["id"] != own {
		t.Errorf("must only list the own stream: %v", list)
	}
	djs := s.must(200, "GET", "/streams/"+own+"/djs", key, nil).items()
	if ids, _ := djs[0]["stream_ids"].([]any); len(ids) != 1 || ids[0] != own {
		t.Errorf("foreign streams of a DJ must be hidden: %v", djs)
	}

	for _, op := range operations(t) {
		switch {
		case slices.Contains(publicOperations, op.id):
		case strings.Contains(op.path, "{streamId}"):
			method, path, body := op.request(foreign)
			if r := s.do(method, path, key, body); r.status != 404 {
				// a server error fails here too
				t.Errorf("%s on a foreign stream: %d, want 404", op.id, r.status)
			}
		case slices.Contains(restrictedMayCall, op.id):
		default:
			method, path, body := op.request(own)
			if r := s.do(method, path, key, body); r.status != 403 {
				t.Errorf("global operation %s: %d, want 403", op.id, r.status)
			}
		}
	}

	s.must(200, "PATCH", "/streams/"+own, key, map[string]any{"name": "renamed"})
	s.must(204, "DELETE", "/streams/"+own, key, nil)
	if items := s.must(200, "GET", "/streams", key, nil).items(); len(items) != 0 {
		t.Errorf("after deleting its only stream the key sees nothing: %v", items)
	}
}

func TestEnvKeyOnlyWithoutDatabaseAdmin(t *testing.T) {
	s := startServer(t)
	me := s.must(200, "GET", "/me", envAdminKey, nil)
	if me.str("name") != envKeyName || me.body["id"] != nil {
		t.Errorf("unexpected identity: %s", me.raw)
	}
	admin := s.admin()
	if r := s.do("GET", "/me", envAdminKey, nil); r.status != 401 {
		t.Errorf("the .env key must stop working: %d", r.status)
	}
	id := s.must(200, "GET", "/me", admin, nil).str("id")
	if r := s.do("DELETE", "/keys/"+id, admin, nil); r.status != 409 || r.code() != codeLastAdmin {
		t.Errorf("revoking the last admin: %d %s", r.status, r.code())
	}
}

func TestLastPermanentAdminStays(t *testing.T) {
	s := startServer(t)
	admin := s.admin()
	id := s.must(200, "GET", "/me", admin, nil).str("id")
	temporary := s.must(201, "POST", "/keys", admin, map[string]any{
		"name": "temp", "role": "admin", "expires_at": time.Now().Add(time.Hour).Format(time.RFC3339),
	})
	if r := s.do("DELETE", "/keys/"+id, admin, nil); r.code() != codeLastAdmin {
		t.Errorf("only an expiring admin would be left: %d %s", r.status, r.raw)
	}
	s.must(204, "DELETE", "/keys/"+temporary.str("id"), admin, nil)
}

func TestConcurrentRevocationKeepsOneAdmin(t *testing.T) {
	s := startServer(t)
	first := s.admin()
	second, secondID := s.newKey(first, "admin")
	firstID := s.must(200, "GET", "/me", first, nil).str("id")

	var wg sync.WaitGroup
	results := make([]int, 2)
	for i, call := range [][2]string{{first, secondID}, {second, firstID}} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = s.do("DELETE", "/keys/"+call[1], call[0], nil).status
		}()
	}
	wg.Wait()
	if (results[0] == 204) == (results[1] == 204) {
		t.Errorf("exactly one revocation must succeed: %v", results)
	}
	exists, err := s.store.ActiveAdminExists(t.Context())
	if err != nil || !exists {
		t.Errorf("an admin key must remain: %v %v", exists, err)
	}
}

func TestRevocationAndExpiry(t *testing.T) {
	s := startServer(t)
	admin := s.admin()

	viewer, id := s.newKey(admin, "viewer")
	s.must(200, "GET", "/me", viewer, nil)
	s.must(204, "DELETE", "/keys/"+id, admin, nil)
	s.must(401, "GET", "/me", viewer, nil)
	s.must(404, "DELETE", "/keys/"+id, admin, nil)

	short := s.must(201, "POST", "/keys", admin, map[string]any{
		"name": "short", "role": "viewer", "expires_at": time.Now().Add(1500 * time.Millisecond).Format(time.RFC3339Nano),
	}).str("secret")
	s.must(200, "GET", "/me", short, nil)
	time.Sleep(1700 * time.Millisecond)
	s.must(401, "GET", "/me", short, nil)
}

func TestKeyValidation(t *testing.T) {
	s := startServer(t)
	admin := s.admin()
	stream := s.newStream(admin, "one").str("id")
	for name, body := range map[string]map[string]any{
		"all_streams with ids": {"name": "x", "role": "viewer", "all_streams": true, "stream_ids": []string{stream}},
		"restricted admin":     {"name": "x", "role": "admin", "stream_ids": []string{stream}},
		"unknown stream":       {"name": "x", "role": "viewer", "stream_ids": []string{uuid.NewString()}},
		"expiry in the past":   {"name": "x", "role": "viewer", "expires_at": "2000-01-01T00:00:00Z"},
		"blank name":           {"name": "   ", "role": "viewer"},
		"unknown role":         {"name": "x", "role": "root"},
		"unknown field":        {"name": "x", "role": "viewer", "secret": "chosen"},
	} {
		if r := s.do("POST", "/keys", admin, body); r.status != 400 || r.code() != codeValidation {
			t.Errorf("%s: %d %s", name, r.status, r.raw)
		}
	}
	list := s.must(200, "GET", "/keys", admin, nil)
	if len(list.items()) != 1 {
		t.Errorf("rejected requests must not create keys: %s", list.raw)
	}
	if strings.Contains(list.raw, admin) || strings.Contains(list.raw, "secret") {
		t.Error("the key list must not contain secrets")
	}
}

func TestFailedAttemptsAreThrottled(t *testing.T) {
	s := startServer(t)
	admin := s.admin()
	s.must(200, "PATCH", "/settings", admin, map[string]any{"auth_failure_limit": 3})

	for range 3 {
		s.must(401, "GET", "/me", "tv_wrong", nil)
	}
	r := s.must(429, "GET", "/me", "tv_wrong", nil)
	if r.header.Get("Retry-After") == "" || r.code() != codeRateLimited {
		t.Errorf("want Retry-After and code: %v %s", r.header, r.raw)
	}
	s.must(429, "GET", "/me", "", nil)
	s.must(200, "GET", "/me", admin, nil)
	s.must(200, "GET", "/health", "", nil)
}

func TestEnvKeyIsThrottled(t *testing.T) {
	s := startServer(t)
	for range 10 {
		s.must(401, "GET", "/me", "tv_wrong", nil)
	}
	s.must(429, "GET", "/me", envAdminKey, nil)
}

func TestEmptyStreamListRestricts(t *testing.T) {
	s := startServer(t)
	admin := s.admin()
	s.newStream(admin, "one")

	r := s.must(201, "POST", "/keys", admin,
		map[string]any{"name": "none", "role": "manager", "stream_ids": []string{}})
	if ids, _ := r.body["stream_ids"].([]any); r.body["all_streams"] != false || len(ids) != 0 {
		t.Errorf("an empty list must grant nothing: %s", r.raw)
	}
	if items := s.must(200, "GET", "/streams", r.str("secret"), nil).items(); len(items) != 0 {
		t.Errorf("the key sees streams: %v", items)
	}
	s.must(403, "POST", "/streams", r.str("secret"), map[string]any{"name": "two"})

	for name, body := range map[string]map[string]any{
		"all_streams with empty list": {"name": "x", "role": "viewer", "all_streams": true, "stream_ids": []string{}},
		"admin with empty list":       {"name": "x", "role": "admin", "stream_ids": []string{}},
	} {
		if r := s.do("POST", "/keys", admin, body); r.status != 400 {
			t.Errorf("%s: %d %s", name, r.status, r.raw)
		}
	}
}

func TestUnstorableTextIsBadInput(t *testing.T) {
	s := startServer(t)
	admin := s.admin()
	for name, call := range map[string]struct {
		path string
		body map[string]any
	}{
		"stream name":        {"/streams", map[string]any{"name": "a\x00b"}},
		"stream description": {"/streams", map[string]any{"name": "a", "description": "a\x00b"}},
		"DJ display name":    {"/djs", map[string]any{"username": "bob", "password": "long-enough-password", "display_name": "a\x00b"}},
		"key name":           {"/keys", map[string]any{"name": "a\x00b", "role": "viewer"}},
	} {
		if r := s.do("POST", call.path, admin, call.body); r.status != 400 || r.code() != codeValidation {
			t.Errorf("%s: %d %s", name, r.status, r.raw)
		}
	}
}

func TestUnknownRoutes(t *testing.T) {
	s := startServer(t)
	if r := s.do("GET", "/nothing", envAdminKey, nil); r.status != 404 || r.code() != codeNotFound {
		t.Errorf("unknown route: %d %s", r.status, r.raw)
	}
	if r := s.do("PUT", "/health", envAdminKey, nil); r.status != 405 {
		t.Errorf("wrong method: %d %s", r.status, r.raw)
	}
}
