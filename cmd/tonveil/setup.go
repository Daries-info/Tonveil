package main

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

// answer asks with a default; "-" skips, and so does the end of stdin.
func (c *cli) answer(question i18n.Key, fallback string) string {
	fmt.Fprintln(c.info)
	answer := c.ask(question)
	switch {
	case answer == "-":
		return ""
	case answer == "" && c.ended:
		return ""
	case answer == "":
		return fallback
	}
	return answer
}

// runSetup leads through the first steps. It can be run again: what is there
// is left as it is.
func runSetup(c *cli, in input) error {
	api, s, err := c.setupLogin(in)
	if err != nil {
		return err
	}
	me, err := c.me(api)
	if err != nil {
		return err
	}
	// Only the key from .env has no ID, and it stops working with the first
	// admin key: that one must not get lost.
	if me.ID == nil {
		if api, err = c.setupAdmin(api, s); err != nil {
			return err
		}
	}
	location, err := c.setupLocation(api)
	if err != nil {
		return err
	}
	stream, err := c.setupStream(api, location)
	if err != nil {
		return err
	}
	if err := c.setupDJ(api, stream); err != nil {
		return err
	}
	c.say(i18n.CtlSetupDone)
	return nil
}

// setupLogin uses the stored login if it works, else asks for one.
func (c *cli) setupLogin(in input) (*client, stored, error) {
	if server, fingerprint, key, err := c.effective(); err == nil && key != "" {
		api := newClient(server, key, fingerprint)
		if _, err := c.me(api); err == nil {
			s := stored{URL: server, Key: key, Fingerprint: fingerprint}
			return api, s, c.save(s)
		}
	}
	s, err := c.connect()
	if err != nil {
		return nil, s, err
	}
	if s.Key, err = c.readKey(in.o.keyFile, i18n.CtlAskAdminKey); err != nil {
		return nil, s, err
	}
	api := newClient(s.URL, s.Key, s.Fingerprint)
	if _, err := c.me(api); err != nil {
		return nil, s, err
	}
	// Before anything is created: a place that cannot be written stops here,
	// while the key from .env still works.
	return api, s, c.save(s)
}

func (c *cli) setupAdmin(api *client, s stored) (*client, error) {
	file, err := c.reserve()
	if err != nil {
		return nil, err
	}
	data, err := api.call(c.ctx, http.MethodPost, "/keys", map[string]any{"name": "admin", "role": "admin"})
	var made struct {
		Secret string `json:"secret"`
	}
	if err == nil {
		err = decodeJSON(data, &made)
	}
	if err == nil && made.Secret == "" {
		err = fail(i18n.CtlUnreadable)
	}
	if err != nil {
		file.discard()
		var refused *apiError
		if !errors.As(err, &refused) {
			c.say(i18n.CtlSetupKeyLost)
		}
		return nil, err
	}
	s.Key = made.Secret
	c.say(i18n.CtlSetupAdmin)
	if err := file.write(s); err != nil {
		c.say(i18n.CtlSetupKeyNotStored, err.Error())
	} else {
		c.say(i18n.CtlSetupStored, c.configPath())
	}
	c.say(i18n.CtlSetupSecret, made.Secret)
	return newClient(s.URL, s.Key, s.Fingerprint), nil
}

// names lists what there is already, for a hint.
func names(items []map[string]any, field string) string {
	list := make([]string, len(items))
	for i, item := range items {
		list[i] = format(item[field])
	}
	return strings.Join(list, ", ")
}

// setupLocation makes sure music can be stored; it returns false if not.
func (c *cli) setupLocation(api *client) (bool, error) {
	existing, err := c.items(api, locations.path)
	if err != nil || len(existing) > 0 {
		if len(existing) > 0 {
			c.say(i18n.CtlSetupExists, names(existing, "name"))
		}
		return len(existing) > 0, err
	}
	for {
		dir := c.answer(i18n.CtlSetupLocation, "music")
		if dir == "" {
			return false, nil
		}
		_, err := api.call(c.ctx, http.MethodPost, locations.path, map[string]any{"name": "Music", "path": dir})
		if err == nil {
			return true, nil
		}
		var refused *apiError
		if !errors.As(err, &refused) || c.ended {
			return false, err
		}
		c.say(i18n.CtlError, c.message(err))
	}
}

// setupStream returns the ID of the stream a DJ is for.
func (c *cli) setupStream(api *client, music bool) (string, error) {
	existing, err := c.items(api, streams.path)
	if err != nil {
		return "", err
	}
	if len(existing) > 0 {
		c.say(i18n.CtlSetupExists, names(existing, "name"))
		id, _ := existing[0]["id"].(string)
		return id, nil
	}
	name := c.answer(i18n.CtlSetupStream, "My Radio")
	if name == "" {
		return "", nil
	}
	data, err := api.call(c.ctx, http.MethodPost, streams.path,
		map[string]any{"name": name, "autodj_enabled": music})
	if err != nil {
		return "", err
	}
	var made map[string]any
	if err := decodeJSON(data, &made); err != nil {
		return "", err
	}
	id, _ := made["id"].(string)
	if _, err := api.call(c.ctx, http.MethodPost, streams.path+"/"+id+"/start", nil); err != nil {
		// The stream is there; starting it can be tried again.
		c.say(i18n.CtlError, c.message(err))
		return id, nil
	}
	c.say(i18n.CtlSetupStarted, clean(name), made["listener_port"], made["dj_port"])
	return id, nil
}

func (c *cli) setupDJ(api *client, stream string) error {
	existing, err := c.items(api, djs.path)
	if err != nil {
		return err
	}
	if len(existing) > 0 {
		c.say(i18n.CtlSetupExists, names(existing, "username"))
		return nil
	}
	for stream != "" {
		username := c.answer(i18n.CtlSetupDJ, "")
		if username == "" {
			return nil
		}
		password, err := c.newSecret(i18n.CtlNewPassword)
		if err != nil {
			return err
		}
		data, err := api.call(c.ctx, http.MethodPost, djs.path,
			map[string]any{"username": username, "password": password})
		if err != nil {
			var refused *apiError
			if !errors.As(err, &refused) || c.ended {
				return err
			}
			c.say(i18n.CtlError, c.message(err))
			continue
		}
		var made struct {
			ID string `json:"id"`
		}
		if err := decodeJSON(data, &made); err != nil {
			return err
		}
		_, err = api.call(c.ctx, http.MethodPut, streams.path+"/"+stream+"/djs/"+made.ID, nil)
		return err
	}
	return nil
}
