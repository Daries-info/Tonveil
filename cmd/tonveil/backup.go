package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

// What the command line needs of GET /backup.
type backupTarget struct {
	Type    string `json:"type"`
	Path    string `json:"path"`
	Host    string `json:"host,omitempty"`
	Port    int    `json:"port,omitempty"`
	User    string `json:"user,omitempty"`
	HostKey string `json:"host_key,omitempty"`
	// Only ever sent.
	Password   string `json:"password,omitempty"`
	PrivateKey string `json:"private_key,omitempty"`
}

type backupState struct {
	Configured bool         `json:"configured"`
	Running    bool         `json:"running"`
	Target     backupTarget `json:"target"`
	Encrypted  bool         `json:"encrypted"`
	KeyID      *string      `json:"key_id"`
	Login      *string      `json:"login"`
	LastStatus *string      `json:"last_status"`
	LastError  *string      `json:"last_error"`
	Snapshot   *string      `json:"last_snapshot"`
}

var targetFlags = []string{"target", "path", "host", "port", "user", "host-key", "password-file", "key-file",
	"ask-password"}

var backupSetFlags = slices.Concat(targetFlags, []string{"media", "locations", "statistics", "play-log",
	"audit-log", "schedule", "time", "weekday", "timezone", "keep", "encrypted", "change-passphrase",
	"passphrase-file", "old-passphrase-file", "emergency-key-file", "new-key", "adopt"})

func backupCommands() []command {
	return []command{
		{group: "backup", verb: "show", run: get("/backup", nil)},
		{group: "backup", verb: "set", args: "[--target folder|sftp] [--path DIR] [--schedule off|daily|weekly] [...]",
			flags: backupSetFlags, run: setBackup},
		{group: "backup", verb: "test", args: "[--target folder|sftp] [--path DIR] [...]", flags: targetFlags,
			run: testBackup},
		{group: "backup", verb: "run", flags: []string{"wait"}, run: runBackup},
		{group: "backup", verb: "snapshots", run: get("/backup/snapshots",
			[]string{"name", "created_at", "files", "encrypted", "damaged"})},
	}
}

func (c *cli) backupState(api *client) (backupState, error) {
	var state backupState
	err := api.get(c.ctx, "/backup", &state)
	return state, err
}

// testResult is what POST /backup/target/test answers.
type testResult struct {
	Owner       string  `json:"owner"`
	HostKey     *string `json:"host_key"`
	HostKeyType *string `json:"host_key_type"`
}

func (c *cli) test(api *client, target *backupTarget) (testResult, []byte, error) {
	request := map[string]any{}
	if target != nil {
		request["target"] = target
	}
	var result testResult
	data, err := api.call(c.ctx, http.MethodPost, "/backup/target/test", request)
	if err != nil {
		return result, nil, err
	}
	return result, data, decodeJSON(data, &result)
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// target merges the given options into the target in use, and asks for what
// an SFTP server still needs.
func (c *cli) target(api *client, state backupState, in input) (*backupTarget, error) {
	t := state.Target
	if in.set["target"] && in.o.targetType != t.Type {
		t = backupTarget{Type: in.o.targetType}
	}
	before := t
	for name, apply := range map[string]func(){
		"path": func() { t.Path = in.o.path }, "host": func() { t.Host = in.o.host },
		"port": func() { t.Port = in.o.port }, "user": func() { t.User = in.o.user },
	} {
		if in.set[name] {
			apply()
		}
	}
	if t.Type != "sftp" {
		for _, name := range []string{"host", "port", "user", "host-key", "password-file", "key-file", "ask-password"} {
			if in.set[name] {
				return nil, &usageError{"--" + name + " (--target sftp)"}
			}
		}
		return &backupTarget{Type: t.Type, Path: t.Path}, nil
	}
	if t.Port == 0 {
		t.Port = 22
	}
	same := state.Configured && state.Target.Type == "sftp" && state.Target.Type == before.Type &&
		t.Host == state.Target.Host && t.Port == state.Target.Port && t.User == state.Target.User
	// A host key is only true for the server it was confirmed for.
	if !same {
		t.HostKey = ""
	}
	if in.set["host-key"] {
		t.HostKey = in.o.hostKey
	}
	var err error
	switch {
	case in.o.keyFile != "":
		var key []byte
		if key, err = c.content(in.o.keyFile); err != nil {
			return nil, err
		}
		t.PrivateKey = string(key)
	case in.o.passwordFile != "":
		if t.Password, err = c.secretFile(in.o.passwordFile); err != nil {
			return nil, err
		}
	}
	given := t.PrivateKey != "" || t.Password != ""
	needed := !given && (!same || state.Login == nil || in.o.askPassword ||
		(in.set["host-key"] && in.o.hostKey != state.Target.HostKey))

	// The host key first: nothing goes to a server that was not confirmed.
	if t.HostKey == "" {
		probe := t
		probe.Password, probe.PrivateKey = "", ""
		result, _, err := c.test(api, &probe)
		if err != nil {
			return nil, err
		}
		if !c.confirm(i18n.CtlHostKey, clean(deref(result.HostKey)), clean(deref(result.HostKeyType))) {
			return nil, fail(i18n.CtlHostKeyNeeded, clean(deref(result.HostKey)), clean(deref(result.HostKeyType)))
		}
		t.HostKey = deref(result.HostKey)
	}
	if needed {
		if t.Password, err = c.secret(i18n.CtlSFTPPassword, t.User+"@"+t.Host); err != nil {
			return nil, err
		}
	}
	return &t, nil
}

func (c *cli) touches(in input, names []string) bool {
	return slices.ContainsFunc(names, func(name string) bool { return in.set[name] })
}

// mediaTypes reads --media. To the API an empty list means no audio at all.
func mediaTypes(value string) []string {
	if value == "all" {
		return []string{"music", "jingle", "ad", "other"}
	}
	return split(value)
}

// split reads a list written with commas; "none" is the empty one.
func split(value string) []string {
	parts := []string{}
	if value == "none" {
		return parts
	}
	for _, part := range strings.Split(value, ",") {
		if part = strings.TrimSpace(part); part != "" {
			parts = append(parts, part)
		}
	}
	return parts
}

func setBackup(c *cli, in input) error {
	api, err := c.api()
	if err != nil {
		return err
	}
	state, err := c.backupState(api)
	if err != nil {
		return err
	}
	request := map[string]any{}
	if c.touches(in, targetFlags) {
		if request["target"], err = c.target(api, state, in); err != nil {
			return err
		}
	}

	contents := map[string]any{}
	if in.set["media"] {
		contents["media_types"] = mediaTypes(in.o.media)
	}
	if in.set["locations"] {
		// To the API an empty list means all locations, so "none" must not
		// become one.
		if in.o.locations == "none" {
			return &usageError{"--locations none (--media none)"}
		}
		refs := split(in.o.locations)
		if in.o.locations == "all" {
			refs = nil
		}
		ids := []string{}
		for _, ref := range refs {
			id, err := c.resolve(api, locations, ref)
			if err != nil {
				return err
			}
			ids = append(ids, id)
		}
		contents["location_ids"] = ids
	}
	for name, value := range map[string]struct {
		field string
		on    bool
	}{"statistics": {"statistics", in.o.statistics}, "play-log": {"play_log", in.o.playLog},
		"audit-log": {"audit_log", in.o.auditLog}} {
		if in.set[name] {
			contents[value.field] = value.on
		}
	}
	if len(contents) > 0 {
		request["contents"] = contents
	}

	schedule := map[string]any{}
	if in.set["schedule"] {
		schedule["frequency"] = in.o.schedule
	}
	if in.set["time"] {
		schedule["time"] = in.o.time
	}
	if in.set["weekday"] {
		schedule["weekday"] = in.o.weekday
	}
	if in.set["timezone"] {
		schedule["timezone"] = in.o.zone
	}
	if len(schedule) > 0 {
		request["schedule"] = schedule
	}
	if in.set["keep"] {
		request["keep"] = in.o.keep
	}
	if in.set["encrypted"] {
		request["encrypted"] = in.o.encrypted
	}
	if in.o.adopt {
		request["adopt"] = true
	}
	if in.o.newKey {
		request["new_key"] = true
	}
	if err := c.passphrase(state, in, request); err != nil {
		return err
	}
	if len(request) == 0 {
		return &usageError{c.text(i18n.CtlNothing)}
	}

	data, err := api.call(c.ctx, http.MethodPut, "/backup", request)
	if err != nil {
		return err
	}
	var answer map[string]any
	if err := decodeJSON(data, &answer); err != nil {
		return err
	}
	// The key that is shown this one time comes first and stands out.
	emergency, _ := answer["emergency_key"].(string)
	if c.json {
		c.raw(data)
	} else {
		delete(answer, "emergency_key")
		c.fields(answer)
	}
	if emergency != "" {
		c.say(i18n.CtlEmergencyKey)
		if !c.json {
			fmt.Fprintf(c.out, "\n  %s\n\n", clean(emergency))
		}
	}
	return nil
}

// passphrase adds what a new or changed passphrase needs.
func (c *cli) passphrase(state backupState, in input, request map[string]any) error {
	encrypted := state.Encrypted
	if in.set["encrypted"] {
		encrypted = in.o.encrypted
	}
	existing := deref(state.KeyID) != ""
	first := encrypted && !existing
	change := in.o.changePassphrase || in.o.newKey || (existing && in.o.passphraseFile != "")
	if !first && !change {
		return nil
	}
	var passphrase string
	var err error
	// The current one is asked first, as one would expect.
	if existing && !in.o.newKey {
		switch {
		case in.o.emergencyFile != "":
			var key string
			if key, err = c.secretFile(in.o.emergencyFile); err == nil {
				request["emergency_key"] = strings.TrimSpace(key)
			}
		case in.o.oldFile != "":
			request["old_passphrase"], err = c.secretFile(in.o.oldFile)
		default:
			request["old_passphrase"], err = c.secret(i18n.CtlOldPassphrase)
		}
		if err != nil {
			return err
		}
	}
	if in.o.passphraseFile != "" {
		passphrase, err = c.secretFile(in.o.passphraseFile)
	} else {
		passphrase, err = c.newSecret(i18n.CtlPassphrase)
	}
	request["passphrase"] = passphrase
	return err
}

func testBackup(c *cli, in input) error {
	api, err := c.api()
	if err != nil {
		return err
	}
	var target *backupTarget
	if c.touches(in, targetFlags) {
		state, err := c.backupState(api)
		if err != nil {
			return err
		}
		if target, err = c.target(api, state, in); err != nil {
			return err
		}
	}
	result, data, err := c.test(api, target)
	if err != nil {
		return err
	}
	if c.json {
		c.raw(data)
		return nil
	}
	// The configured target can be unconfirmed only if it never was stored.
	if result.Owner == "unconfirmed" {
		return fail(i18n.CtlHostKeyNeeded, clean(deref(result.HostKey)), clean(deref(result.HostKeyType)))
	}
	c.say(i18n.CtlTestOwner, clean(result.Owner))
	return nil
}

func runBackup(c *cli, in input) error {
	api, err := c.api()
	if err != nil {
		return err
	}
	if _, err := api.call(c.ctx, http.MethodPost, "/backup/run", nil); err != nil {
		return err
	}
	if !in.o.wait {
		c.say(i18n.CtlBackupStarted)
		return nil
	}
	for {
		data, err := api.call(c.ctx, http.MethodGet, "/backup", nil)
		if err != nil {
			return err
		}
		var state backupState
		if err := json.Unmarshal(data, &state); err != nil {
			return err
		}
		if !state.Running {
			if c.json {
				c.raw(data)
			}
			if deref(state.LastStatus) == "failed" {
				return fail(i18n.CtlBackupFailed, clean(deref(state.LastError)))
			}
			c.say(i18n.CtlBackupResult, deref(state.LastStatus), clean(deref(state.Snapshot)))
			return nil
		}
		select {
		case <-c.ctx.Done():
			return c.ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}
