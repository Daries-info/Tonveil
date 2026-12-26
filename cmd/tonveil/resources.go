package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

// kind says how the text of KEY=VALUE becomes a value.
type kind int

const (
	// auto takes JSON (numbers, true, false, lists), "none" for no value, and
	// everything else as text.
	auto kind = iota
	text
	// optional is text, with "none" for no value.
	optional
	// words and numbers are lists written with commas.
	words
	numbers
)

type resource struct {
	path string
	// names are the fields a reference may match besides the ID.
	names   []string
	columns []string
	kinds   map[string]kind
}

var (
	keys = resource{path: "/keys", names: []string{"name", "prefix"},
		columns: []string{"id", "name", "role", "prefix", "expires_at", "revoked_at", "last_used_at"}}
	streams = resource{path: "/streams", names: []string{"name"},
		columns: []string{"id", "name", "listener_port", "dj_port", "autodj_enabled", "restart_required"},
		kinds: map[string]kind{"name": text, "description": text, "timezone": text, "listener_formats": words,
			"listener_bitrates": numbers, "base_playlist_id": optional}}
	djs = resource{path: "/djs", names: []string{"username"},
		columns: []string{"id", "username", "display_name", "enabled", "stream_ids"},
		kinds:   map[string]kind{"username": text, "display_name": text}}
	locations = resource{path: "/storage-locations", names: []string{"name"},
		columns: []string{"id", "name", "path", "available", "media_count", "free_bytes"},
		kinds:   map[string]kind{"name": text, "path": text}}
	imports = resource{path: "/import-folders", names: []string{"name"},
		columns: []string{"id", "name", "path", "type", "available", "importing", "last_run_at"},
		kinds:   map[string]kind{"name": text, "path": text, "type": text, "category_ids": words}}
)

// secretFields are never taken from the command line.
var secretFields = []string{"password", "private_key", "private_key_pem", "license_key", "passphrase",
	"old_passphrase", "emergency_key"}

// values turns KEY=VALUE arguments into the fields of a request.
func values(pairs []string, kinds map[string]kind) (map[string]any, error) {
	result := map[string]any{}
	for _, pair := range pairs {
		name, value, found := strings.Cut(pair, "=")
		if !found || name == "" {
			return nil, &usageError{"KEY=VALUE: " + pair}
		}
		if slices.Contains(secretFields, name) {
			return nil, fail(i18n.CtlSecretArgument, name)
		}
		switch kinds[name] {
		case text:
			result[name] = value
		case optional:
			if value == "none" {
				result[name] = nil
			} else {
				result[name] = value
			}
		case words, numbers:
			list := []any{}
			for _, part := range strings.Split(value, ",") {
				if part = strings.TrimSpace(part); part == "" || value == "none" {
					continue
				}
				if kinds[name] == words {
					list = append(list, part)
					continue
				}
				n, err := strconv.Atoi(part)
				if err != nil {
					return nil, &usageError{pair}
				}
				list = append(list, n)
			}
			result[name] = list
		default:
			var parsed any
			switch {
			case value == "none":
				result[name] = nil
			case json.Valid([]byte(value)) && decodeJSON([]byte(value), &parsed) == nil:
				result[name] = parsed
			default:
				result[name] = value
			}
		}
	}
	return result, nil
}

// items lists a resource.
func (c *cli) items(api *client, path string) ([]map[string]any, error) {
	var page struct {
		Items []map[string]any `json:"items"`
	}
	err := api.get(c.ctx, path, &page)
	return page.Items, err
}

// resolve finds the ID of a resource given by its ID or its name.
func (c *cli) resolve(api *client, r resource, ref string) (string, error) {
	if id, err := uuid.Parse(ref); err == nil {
		return id.String(), nil
	}
	items, err := c.items(api, r.path)
	if err != nil {
		return "", err
	}
	matches := func(equal func(a, b string) bool) []string {
		var ids []string
		for _, item := range items {
			// A revoked key is history.
			if item["revoked_at"] != nil {
				continue
			}
			for _, field := range r.names {
				if value, ok := item[field].(string); ok && equal(value, ref) {
					id, _ := item["id"].(string)
					ids = append(ids, id)
					break
				}
			}
		}
		return ids
	}
	found := matches(func(a, b string) bool { return a == b })
	if len(found) == 0 {
		found = matches(strings.EqualFold)
	}
	switch len(found) {
	case 0:
		return "", fail(i18n.CtlNotFound, ref)
	case 1:
		// It goes into a path.
		id, err := uuid.Parse(found[0])
		return id.String(), err
	}
	return "", fail(i18n.CtlAmbiguous, ref)
}

// send makes a call and shows the answer.
func (c *cli) sendAndShow(method, path string, value any, columns []string) error {
	api, err := c.api()
	if err != nil {
		return err
	}
	data, err := api.call(c.ctx, method, path, value)
	if err != nil {
		return err
	}
	if len(data) == 0 {
		c.say(i18n.CtlDone)
		return nil
	}
	return c.print(data, columns)
}

// on calls a path below the resource named by the first argument.
func on(r resource, method, suffix string) func(*cli, input) error {
	return func(c *cli, in input) error {
		api, err := c.api()
		if err != nil {
			return err
		}
		id, err := c.resolve(api, r, in.args[0])
		if err != nil {
			return err
		}
		return c.sendAndShow(method, r.path+"/"+id+suffix, nil, nil)
	}
}

func list(r resource) func(*cli, input) error {
	return func(c *cli, _ input) error { return c.sendAndShow(http.MethodGet, r.path, nil, r.columns) }
}

// add creates a resource from the named arguments and KEY=VALUE after them.
func add(r resource, names ...string) func(*cli, input) error {
	return func(c *cli, in input) error {
		fields, err := values(in.args[len(names):], r.kinds)
		if err != nil {
			return err
		}
		for i, name := range names {
			fields[name] = in.args[i]
		}
		return c.sendAndShow(http.MethodPost, r.path, fields, nil)
	}
}

func update(r resource) func(*cli, input) error {
	return func(c *cli, in input) error {
		fields, err := values(in.args[1:], r.kinds)
		if err != nil {
			return err
		}
		api, err := c.api()
		if err != nil {
			return err
		}
		id, err := c.resolve(api, r, in.args[0])
		if err != nil {
			return err
		}
		return c.sendAndShow(http.MethodPatch, r.path+"/"+id, fields, nil)
	}
}

// remove deletes, after asking.
func remove(r resource, question i18n.Key) func(*cli, input) error {
	return func(c *cli, in input) error {
		api, err := c.api()
		if err != nil {
			return err
		}
		id, err := c.resolve(api, r, in.args[0])
		if err != nil {
			return err
		}
		if !in.o.yes && !c.confirm(question, in.args[0]) {
			return fail(i18n.CtlNotConfirmed)
		}
		return c.sendAndShow(http.MethodDelete, r.path+"/"+id, nil, nil)
	}
}

func get(path string, columns []string) func(*cli, input) error {
	return func(c *cli, _ input) error { return c.sendAndShow(http.MethodGet, path, nil, columns) }
}

func post(path string) func(*cli, input) error {
	return func(c *cli, _ input) error { return c.sendAndShow(http.MethodPost, path, nil, nil) }
}

func resourceCommands() []command {
	yes := []string{"yes"}
	return []command{
		{group: "settings", verb: "get", run: get("/settings", nil)},
		{group: "settings", verb: "set", args: "KEY=VALUE...", min: 1, max: -1, run: setSettings},

		{group: "keys", verb: "list", run: list(keys)},
		{group: "keys", verb: "create", args: "NAME ROLE [--streams A,B] [--expires TIME]", min: 2, max: 2,
			flags: []string{"streams", "expires"}, run: createKey},
		{group: "keys", verb: "revoke", args: "KEY", min: 1, max: 1, flags: yes, run: remove(keys, i18n.CtlConfirmRevoke)},

		{group: "streams", verb: "list", run: list(streams)},
		{group: "streams", verb: "show", args: "STREAM", min: 1, max: 1, run: on(streams, http.MethodGet, "")},
		{group: "streams", verb: "create", args: "NAME [KEY=VALUE...]", min: 1, max: -1, run: add(streams, "name")},
		{group: "streams", verb: "update", args: "STREAM KEY=VALUE...", min: 2, max: -1, run: update(streams)},
		{group: "streams", verb: "delete", args: "STREAM", min: 1, max: 1, flags: yes,
			run: remove(streams, i18n.CtlConfirmDelete)},
		{group: "streams", verb: "start", args: "STREAM", min: 1, max: 1, run: on(streams, http.MethodPost, "/start")},
		{group: "streams", verb: "stop", args: "STREAM", min: 1, max: 1, run: on(streams, http.MethodPost, "/stop")},
		{group: "streams", verb: "restart", args: "STREAM", min: 1, max: 1, run: on(streams, http.MethodPost, "/restart")},
		{group: "streams", verb: "status", args: "STREAM", min: 1, max: 1, run: on(streams, http.MethodGet, "/status")},
		{group: "streams", verb: "djs", args: "STREAM", min: 1, max: 1, run: streamDJs},
		{group: "streams", verb: "allow", args: "STREAM DJ", min: 2, max: 2, run: streamDJ(http.MethodPut)},
		{group: "streams", verb: "deny", args: "STREAM DJ", min: 2, max: 2, run: streamDJ(http.MethodDelete)},

		{group: "djs", verb: "list", run: list(djs)},
		{group: "djs", verb: "show", args: "DJ", min: 1, max: 1, run: on(djs, http.MethodGet, "")},
		{group: "djs", verb: "create", args: "USERNAME [KEY=VALUE...] [--password-file FILE]", min: 1, max: -1,
			flags: []string{"password-file"}, run: createDJ},
		{group: "djs", verb: "update", args: "DJ [KEY=VALUE...] [--new-password] [--password-file FILE]", min: 1, max: -1,
			flags: []string{"new-password", "password-file"}, run: updateDJ},
		{group: "djs", verb: "delete", args: "DJ", min: 1, max: 1, flags: yes, run: remove(djs, i18n.CtlConfirmDelete)},

		{group: "locations", verb: "list", run: list(locations)},
		{group: "locations", verb: "add", args: "NAME PATH [KEY=VALUE...]", min: 2, max: -1,
			run: add(locations, "name", "path")},
		{group: "locations", verb: "update", args: "LOCATION KEY=VALUE...", min: 2, max: -1, run: update(locations)},
		{group: "locations", verb: "remove", args: "LOCATION", min: 1, max: 1, flags: yes,
			run: remove(locations, i18n.CtlConfirmDelete)},
		{group: "locations", verb: "check", args: "LOCATION", min: 1, max: 1,
			run: on(locations, http.MethodPost, "/check")},

		{group: "import-folders", verb: "list", run: list(imports)},
		{group: "import-folders", verb: "add", args: "NAME PATH [KEY=VALUE...]", min: 2, max: -1,
			run: add(imports, "name", "path")},
		{group: "import-folders", verb: "update", args: "FOLDER KEY=VALUE...", min: 2, max: -1, run: update(imports)},
		{group: "import-folders", verb: "remove", args: "FOLDER", min: 1, max: 1, flags: yes,
			run: remove(imports, i18n.CtlConfirmDelete)},
		{group: "import-folders", verb: "run", run: post("/import-folders/run")},

		{group: "tls", verb: "show", run: get("/tls", nil)},
		{group: "tls", verb: "set", args: "--cert FILE --key FILE", flags: []string{"cert", "key"}, run: setTLS},

		{group: "geoip", verb: "show", run: get("/geoip", nil)},
		{group: "geoip", verb: "set", args: "ACCOUNT_ID [--license-key-file FILE]", min: 1, max: 1,
			flags: []string{"license-key-file"}, run: setGeoIP},
		{group: "geoip", verb: "update", run: post("/geoip/update")},
		{group: "geoip", verb: "delete", flags: yes, run: deleteGeoIP},
	}
}

func setSettings(c *cli, in input) error {
	fields, err := values(in.args, nil)
	if err != nil {
		return err
	}
	return c.sendAndShow(http.MethodPatch, "/settings", fields, nil)
}

func createKey(c *cli, in input) error {
	api, err := c.api()
	if err != nil {
		return err
	}
	request := map[string]any{"name": in.args[0], "role": in.args[1]}
	if in.o.streams != "" {
		var ids []string
		for _, ref := range strings.Split(in.o.streams, ",") {
			id, err := c.resolve(api, streams, strings.TrimSpace(ref))
			if err != nil {
				return err
			}
			ids = append(ids, id)
		}
		request["stream_ids"] = ids
	}
	if in.o.expires != "" {
		// A plain date means its beginning, in UTC.
		if day, err := time.Parse(time.DateOnly, in.o.expires); err == nil {
			request["expires_at"] = day.Format(time.RFC3339)
		} else {
			request["expires_at"] = in.o.expires
		}
	}
	data, err := api.call(c.ctx, http.MethodPost, "/keys", request)
	if err != nil {
		return err
	}
	if err := c.print(data, nil); err != nil {
		return err
	}
	c.say(i18n.CtlShownOnce)
	return nil
}

func streamDJs(c *cli, in input) error {
	api, err := c.api()
	if err != nil {
		return err
	}
	id, err := c.resolve(api, streams, in.args[0])
	if err != nil {
		return err
	}
	return c.sendAndShow(http.MethodGet, streams.path+"/"+id+"/djs", nil, []string{"id", "username", "display_name", "enabled"})
}

func streamDJ(method string) func(*cli, input) error {
	return func(c *cli, in input) error {
		api, err := c.api()
		if err != nil {
			return err
		}
		stream, err := c.resolve(api, streams, in.args[0])
		if err != nil {
			return err
		}
		dj, err := c.resolve(api, djs, in.args[1])
		if err != nil {
			return err
		}
		return c.sendAndShow(method, streams.path+"/"+stream+"/djs/"+dj, nil, nil)
	}
}

// password of a DJ from a file or the terminal.
func (c *cli) password(file string) (string, error) {
	if file != "" {
		return c.secretFile(file)
	}
	return c.newSecret(i18n.CtlNewPassword)
}

func createDJ(c *cli, in input) error {
	fields, err := values(in.args[1:], djs.kinds)
	if err != nil {
		return err
	}
	// Before asking, so a missing login does not waste the answer.
	if _, err := c.api(); err != nil {
		return err
	}
	fields["username"] = in.args[0]
	if fields["password"], err = c.password(in.o.passwordFile); err != nil {
		return err
	}
	return c.sendAndShow(http.MethodPost, djs.path, fields, nil)
}

func updateDJ(c *cli, in input) error {
	fields, err := values(in.args[1:], djs.kinds)
	if err != nil {
		return err
	}
	change := in.o.newPassword || in.o.passwordFile != ""
	if len(fields) == 0 && !change {
		return &usageError{c.text(i18n.CtlNothing)}
	}
	api, err := c.api()
	if err != nil {
		return err
	}
	id, err := c.resolve(api, djs, in.args[0])
	if err != nil {
		return err
	}
	if change {
		if fields["password"], err = c.password(in.o.passwordFile); err != nil {
			return err
		}
	}
	return c.sendAndShow(http.MethodPatch, djs.path+"/"+url.PathEscape(id), fields, nil)
}

func setTLS(c *cli, in input) error {
	if in.o.cert == "" || in.o.key == "" {
		return &usageError{c.text(i18n.CtlTLSFiles)}
	}
	cert, err := c.content(in.o.cert)
	if err != nil {
		return err
	}
	key, err := c.content(in.o.key)
	if err != nil {
		return err
	}
	api, err := c.api()
	if err != nil {
		return err
	}
	data, err := api.call(c.ctx, http.MethodPut, "/tls",
		map[string]string{"certificate_pem": string(cert), "private_key_pem": string(key)})
	if err != nil {
		return err
	}
	var installed struct {
		Fingerprint string `json:"fingerprint_sha256"`
	}
	if err := decodeJSON(data, &installed); err != nil {
		return err
	}
	if err := c.repin(api.server, installed.Fingerprint); err != nil {
		return err
	}
	return c.print(data, nil)
}

// repin moves a pinned login to the new certificate.
func (c *cli) repin(server, fingerprint string) error {
	s, err := c.load()
	if err != nil {
		return err
	}
	if c.fingerprint != "" || c.getenv("TONVEIL_FINGERPRINT") != "" {
		c.say(i18n.CtlNewFingerprint, fingerprint)
	}
	if s.URL != server || s.Fingerprint == "" {
		return nil
	}
	s.Fingerprint = fingerprint
	if err := c.save(s); err != nil {
		return err
	}
	c.say(i18n.CtlCertificateRemembered)
	return nil
}

func setGeoIP(c *cli, in input) error {
	if _, err := c.api(); err != nil {
		return err
	}
	var key string
	var err error
	if in.o.licenseKeyFile != "" {
		key, err = c.secretFile(in.o.licenseKeyFile)
	} else {
		key, err = c.secret(i18n.CtlLicenseKey)
	}
	if err != nil {
		return err
	}
	return c.sendAndShow(http.MethodPut, "/geoip", map[string]string{"account_id": in.args[0], "license_key": key}, nil)
}

func deleteGeoIP(c *cli, in input) error {
	if _, err := c.api(); err != nil {
		return err
	}
	if !in.o.yes && !c.confirm(i18n.CtlConfirmDelete, "geoip") {
		return fail(i18n.CtlNotConfirmed)
	}
	return c.sendAndShow(http.MethodDelete, "/geoip", nil, nil)
}
