package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Daries-info/Tonveil/pkg/utils"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

const (
	apiPath = "/api/v1"
	// callTimeout bounds an ordinary call. It is generous: giving up on a
	// call that makes a key would lose what is shown only once.
	callTimeout = 2 * time.Minute
)

// client speaks with one server.
type client struct {
	server, key string
	http        *http.Client
}

func newClient(server, key, fingerprint string) *client {
	transport := &http.Transport{
		Proxy:             http.ProxyFromEnvironment,
		TLSClientConfig:   utils.PinnedTLS(fingerprint),
		ForceAttemptHTTP2: true,
		// A refused upload is answered before the file is sent.
		ExpectContinueTimeout: 10 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
	}
	return &client{server: server, key: key, http: &http.Client{
		Transport: transport,
		// The key must not follow a redirect to another place.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// serverURL checks and normalises the address of a server.
func serverURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	// Without TLS the key would travel in the clear.
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fail(i18n.CtlNotHTTPS)
	}
	prefix := strings.TrimSuffix(strings.TrimRight(u.EscapedPath(), "/"), apiPath)
	return "https://" + u.Host + prefix, nil
}

// apiError is what the server answers when it refuses.
type apiError struct {
	Status  int
	Code    string
	Message string
	Details map[string]any
}

func (e *apiError) Error() string { return e.Message }

func readError(res *http.Response) error {
	var body struct {
		Error struct {
			Code    string         `json:"code"`
			Message string         `json:"message"`
			Details map[string]any `json:"details"`
		} `json:"error"`
	}
	data, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if json.Unmarshal(data, &body) != nil || body.Error.Message == "" {
		return &apiError{Status: res.StatusCode, Message: res.Status}
	}
	return &apiError{res.StatusCode, body.Error.Code, body.Error.Message, body.Error.Details}
}

type body struct {
	reader      io.Reader
	length      int64
	contentType string
}

// send makes one request; path starts with "/" and is below /api/v1. The
// caller closes the body of the answer. A status of 400 or more is an error.
func (c *client) send(ctx context.Context, method, path string, b *body) (*http.Response, error) {
	var reader io.Reader
	if b != nil {
		reader = b.reader
	}
	req, err := http.NewRequestWithContext(ctx, method, c.server+apiPath+path, reader)
	if err != nil {
		return nil, err
	}
	if b != nil {
		req.ContentLength = b.length
		req.Header.Set("Content-Type", b.contentType)
	}
	if c.key != "" {
		req.Header.Set("Authorization", "Bearer "+c.key)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode >= 300 {
		defer res.Body.Close()
		return nil, readError(res)
	}
	return res, nil
}

// call sends a value as JSON and returns the answer; both may be empty.
func (c *client) call(ctx context.Context, method, path string, value any) ([]byte, error) {
	var b *body
	if value != nil {
		data, ok := value.(json.RawMessage)
		if !ok {
			var err error
			if data, err = json.Marshal(value); err != nil {
				return nil, err
			}
		}
		b = &body{reader: bytes.NewReader(data), length: int64(len(data)), contentType: "application/json"}
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	res, err := c.send(ctx, method, path, b)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	return io.ReadAll(res.Body)
}

// get decodes the answer of a GET into v.
func (c *client) get(ctx context.Context, path string, v any) error {
	data, err := c.call(ctx, http.MethodGet, path, nil)
	if err != nil {
		return err
	}
	return decodeJSON(data, v)
}

// decodeJSON keeps numbers as they are written.
func decodeJSON(data []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	return d.Decode(v)
}

// message is an error in words for a person.
func (c *cli) message(err error) string {
	var known *failure
	var refused *apiError
	var certificate *utils.FingerprintError
	switch {
	case errors.As(err, &known):
		return c.text(known.key, known.args...)
	case errors.As(err, &refused):
		text := refused.Message
		if refused.Code != "" {
			text += " (" + refused.Code + ")"
		}
		if len(refused.Details) > 0 {
			details, _ := json.Marshal(refused.Details)
			text += " " + string(details)
		}
		return clean(text)
	case errors.As(err, &certificate):
		return c.text(i18n.CtlCertificateChanged, certificate.Got)
	}
	return clean(err.Error())
}
