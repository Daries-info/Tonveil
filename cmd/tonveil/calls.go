package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

var apiMethods = []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete}

// runAPI makes any call of the API.
func runAPI(c *cli, in input) error {
	method, path := strings.ToUpper(in.args[0]), in.args[1]
	if !slices.Contains(apiMethods, method) {
		return &usageError{"METHOD: " + strings.Join(apiMethods, " ")}
	}
	// Only a path: a full address could send the key anywhere.
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") || strings.ContainsAny(path, "#") {
		return &usageError{"PATH: /..."}
	}
	path = strings.TrimPrefix(path, apiPath)
	if in.o.data != "" && in.o.upload != "" {
		return &usageError{"--data / --upload"}
	}
	var b *body
	if in.o.data != "" {
		data, err := c.data(in.o.data)
		if err != nil {
			return err
		}
		b = &body{length: int64(len(data)), contentType: "application/json"}
		b.reader = strings.NewReader(string(data))
	}
	api, err := c.api()
	if err != nil {
		return err
	}
	if in.o.upload != "" {
		file, size, name, err := c.upload(in.o.upload)
		if err != nil {
			return err
		}
		defer file.Close()
		b = &body{reader: file, length: size, contentType: "application/octet-stream"}
		if path, err = withFilename(path, name); err != nil {
			return err
		}
	}
	// No time limit: the analysis of a replaced file may take long.
	res, err := api.send(c.ctx, method, path, b)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if strings.HasPrefix(res.Header.Get("Content-Type"), "application/json") {
		data, err := io.ReadAll(res.Body)
		if err != nil {
			return err
		}
		if len(data) > 0 {
			c.raw(data)
		}
		return nil
	}
	// The API description goes through as it is.
	_, err = io.Copy(c.out, res.Body)
	return err
}

// data is the body of a call: inline, from a file or from stdin.
func (c *cli) data(source string) ([]byte, error) {
	var data []byte
	var err error
	switch {
	case source == "@-" || source == "-":
		data, err = io.ReadAll(c.in)
	case strings.HasPrefix(source, "@"):
		data, err = os.ReadFile(source[1:])
	default:
		// What is written here shows in the list of processes.
		var fields map[string]any
		if json.Unmarshal([]byte(source), &fields) == nil {
			for name := range fields {
				if slices.Contains(secretFields, name) || hasSecret(fields[name]) {
					return nil, fail(i18n.CtlSecretData)
				}
			}
		}
		data = []byte(source)
	}
	if err != nil {
		return nil, err
	}
	if !json.Valid(data) {
		return nil, fail(i18n.CtlNotJSON)
	}
	return data, nil
}

func hasSecret(v any) bool {
	nested, ok := v.(map[string]any)
	if !ok {
		return false
	}
	for name, value := range nested {
		if slices.Contains(secretFields, name) || hasSecret(value) {
			return true
		}
	}
	return false
}

// upload opens a file to send. The server wants to know the length before, so
// stdin is kept in a temporary file first.
func (c *cli) upload(source string) (file *os.File, size int64, name string, err error) {
	if source == "-" {
		if file, err = os.CreateTemp("", "tonveil-upload-*"); err != nil {
			return nil, 0, "", err
		}
		// Gone once it is closed.
		if err = os.Remove(file.Name()); err == nil {
			if size, err = io.Copy(file, c.in); err == nil {
				_, err = file.Seek(0, io.SeekStart)
			}
		}
		if err != nil {
			_ = file.Close()
			return nil, 0, "", err
		}
		return file, size, "", nil
	}
	if file, err = os.Open(source); err != nil {
		return nil, 0, "", err
	}
	info, err := file.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = errors.New(source + ": not a regular file")
	}
	if err != nil {
		_ = file.Close()
		return nil, 0, "", err
	}
	return file, info.Size(), filepath.Base(source), nil
}

// withFilename adds the name of the file to the query unless it is there.
func withFilename(path, name string) (string, error) {
	u, err := url.Parse(path)
	if err != nil {
		return "", err
	}
	query := u.Query()
	if query.Get("filename") != "" || name == "" {
		return path, nil
	}
	query.Set("filename", name)
	u.RawQuery = query.Encode()
	return u.String(), nil
}

// runStatus gives an overview of the server.
func runStatus(c *cli, _ input) error {
	api, err := c.api()
	if err != nil {
		return err
	}
	var health struct {
		Status string `json:"status"`
	}
	if err := api.get(c.ctx, "/health", &health); err != nil {
		return err
	}
	me, err := c.me(api)
	if err != nil {
		return err
	}
	list, err := c.items(api, streams.path)
	if err != nil {
		return err
	}
	rows := []map[string]any{}
	for _, stream := range list {
		id, _ := stream["id"].(string)
		var status map[string]any
		if err := api.get(c.ctx, streams.path+"/"+url.PathEscape(id)+"/status", &status); err != nil {
			return err
		}
		row := map[string]any{"id": id, "name": stream["name"], "listener_port": stream["listener_port"],
			"dj_port": stream["dj_port"]}
		for _, field := range []string{"running", "program", "listeners", "title", "restart_required", "last_error",
			"last_error_code", "last_error_details"} {
			row[field] = status[field]
		}
		if dj, ok := status["dj"].(map[string]any); ok {
			row["dj"] = dj["state"]
		}
		rows = append(rows, row)
	}
	// Only admins may see the backup.
	var backup map[string]any
	var refused *apiError
	if err := api.get(c.ctx, "/backup", &backup); err != nil &&
		(!errors.As(err, &refused) || refused.Status != http.StatusForbidden) {
		return err
	}

	if c.json {
		data, err := json.Marshal(map[string]any{"server": api.server, "health": health.Status,
			"key": map[string]string{"name": me.Name, "role": me.Role}, "streams": rows, "backup": backup})
		if err != nil {
			return err
		}
		c.raw(data)
		return nil
	}
	fmt.Fprintln(c.out, c.text(i18n.CtlStatusServer, api.server, health.Status))
	fmt.Fprintln(c.out, c.text(i18n.CtlStatusKey, clean(me.Name), me.Role))
	fmt.Fprintln(c.out)
	c.table(rows, []string{"name", "running", "program", "dj", "listeners", "listener_port", "dj_port", "title"})
	switch {
	case backup == nil:
	case backup["configured"] != true:
		fmt.Fprintln(c.out, "\n"+c.text(i18n.CtlStatusBackupOff))
	default:
		fmt.Fprintln(c.out, "\n"+c.text(i18n.CtlStatusBackup, format(backup["last_status"]),
			format(backup["last_finished_at"]), format(backup["next_run_at"])))
	}
	return nil
}
