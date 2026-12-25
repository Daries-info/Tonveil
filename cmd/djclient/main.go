// Command djclient sends audio to a Tonveil stream. It is the reference for the
// DJ protocol and a tool for tests.
package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"golang.org/x/term"

	"github.com/Daries-info/Tonveil/pkg/stream"
	"github.com/Daries-info/Tonveil/pkg/stream/audio"
	"github.com/Daries-info/Tonveil/pkg/stream/ingest"
	"github.com/Daries-info/Tonveil/pkg/utils"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Getenv, os.Stdin, os.Stderr))
}

type options struct {
	url, user, password, format, title, fingerprint string
	source                                          string
}

func run(ctx context.Context, args []string, getenv func(string) string, stdin io.Reader, stderr io.Writer) int {
	var o options
	flags := flag.NewFlagSet("djclient", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	lang := flags.String("lang", "", "")
	flags.StringVar(&o.url, "url", "", "address of the DJ port, wss://host:port/live")
	flags.StringVar(&o.user, "user", "", "DJ user name")
	flags.StringVar(&o.format, "format", audio.FormatMP3, "mp3, aac, ogg_opus or pcm (s16le, 48 kHz, stereo)")
	flags.StringVar(&o.title, "title", "", "current title")
	flags.StringVar(&o.fingerprint, "fingerprint", "", "SHA-256 of the server certificate, for self-signed ones")
	parseErr := flags.Parse(args)

	language, err := utils.LoadLanguage(*lang, getenv)
	if err != nil {
		language = i18n.Default
	}
	if parseErr != nil || flags.NArg() != 1 || o.url == "" || o.user == "" || !audio.ValidFormat(o.format) {
		fmt.Fprint(stderr, language.T(i18n.CLIDJUsage))
		flags.SetOutput(stderr)
		flags.PrintDefaults()
		return 2
	}
	o.source = flags.Arg(0)

	o.password = getenv("TONVEIL_DJ_PASSWORD")
	if o.password == "" {
		if o.password, err = askPassword(language.T(i18n.CLIDJPassword)); err != nil {
			fmt.Fprintln(stderr, language.T(i18n.CLIDJFailed, err))
			return 1
		}
	}

	status := newStatus(func(key i18n.Key, args ...any) { fmt.Fprintln(stderr, language.T(key, args...)) })
	err = send(ctx, o, stdin, status.update)
	status.close()
	if err != nil {
		fmt.Fprintln(stderr, language.T(i18n.CLIDJFailed, err))
		return 1
	}
	fmt.Fprintln(stderr, language.T(i18n.CLIDJDone))
	return 0
}

// status shows what the server says about the DJ place and counts the wait
// down, which the server does not do.
type status struct {
	show func(i18n.Key, ...any)

	mu     sync.Mutex
	name   string
	state  stream.DJState
	onAir  time.Time // zero unless waiting
	closed bool
	stop   chan struct{}
}

func newStatus(show func(i18n.Key, ...any)) *status {
	s := &status{show: show, stop: make(chan struct{})}
	go func() {
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-s.stop:
				return
			case now := <-tick.C:
				s.count(now)
			}
		}
	}()
	return s
}

// count reports every ten seconds and each of the last five.
func (s *status) count(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.onAir.IsZero() {
		return
	}
	if left := seconds(s.onAir.Sub(now)); left > 0 && (left <= 5 || left%10 == 0) {
		s.show(i18n.CLIDJWaiting, left)
	}
}

func seconds(d time.Duration) int { return int(d.Round(time.Second) / time.Second) }

// update takes the welcome and every later state message.
func (s *status) update(message ingest.ServerMessage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if message.Type == ingest.TypeWelcome {
		s.name = message.Stream
		s.show(i18n.CLIDJConnected, s.name)
	}
	// The welcome and the first state message may say the same.
	state := stream.DJState(message.State)
	if state == s.state && state != stream.DJWaiting {
		return
	}
	s.state = state
	previous := s.onAir
	s.onAir = time.Time{}
	switch state {
	case stream.DJLive:
		s.show(i18n.CLIDJOnAir, s.name)
	case stream.DJStalled:
		s.show(i18n.CLIDJStalled)
	case stream.DJWaiting:
		if message.OnAirInMS != nil {
			wait := time.Duration(*message.OnAirInMS) * time.Millisecond
			s.onAir = time.Now().Add(wait)
			// The same estimate again is not news.
			if previous.IsZero() || s.onAir.Sub(previous).Abs() >= 2*time.Second {
				s.show(i18n.CLIDJWaiting, max(1, seconds(wait)))
			}
		}
	}
}

func (s *status) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.closed = true
		close(s.stop)
	}
}

// askPassword reads from the terminal, also when audio comes in on stdin.
func askPassword(prompt string) (string, error) {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return "", err
	}
	defer tty.Close()
	fmt.Fprint(tty, prompt)
	password, err := term.ReadPassword(int(tty.Fd()))
	fmt.Fprintln(tty)
	return string(password), err
}

// tlsConfig trusts exactly the certificate with the given fingerprint, or
// verifies as usual without one.
func tlsConfig(fingerprint string) *tls.Config {
	config := &tls.Config{MinVersion: tls.VersionTLS12}
	if fingerprint == "" {
		return config
	}
	want := strings.ToLower(strings.ReplaceAll(fingerprint, ":", ""))
	// The fingerprint replaces the check against certificate authorities.
	config.InsecureSkipVerify = true
	config.VerifyPeerCertificate = func(certs [][]byte, _ [][]*x509.Certificate) error {
		if len(certs) == 0 {
			return errors.New("no certificate")
		}
		sum := sha256.Sum256(certs[0])
		if got := hex.EncodeToString(sum[:]); got != want {
			return fmt.Errorf("certificate fingerprint is %s", got)
		}
		return nil
	}
	return config
}

// source opens the audio. A file is converted by ffmpeg and delivered in real
// time; "-" is taken as it is.
func source(ctx context.Context, o options, stdin io.Reader) (io.Reader, func() error, error) {
	if o.source == "-" {
		return stdin, func() error { return nil }, nil
	}
	if _, err := os.Stat(o.source); err != nil {
		return nil, nil, err
	}
	output := map[string][]string{
		audio.FormatMP3:     {"-c:a", "libmp3lame", "-b:a", "192k", "-f", "mp3"},
		audio.FormatAAC:     {"-c:a", "aac", "-b:a", "192k", "-f", "adts"},
		audio.FormatOggOpus: {"-c:a", "libopus", "-b:a", "160k", "-page_duration", "20000", "-f", "ogg"},
		audio.FormatPCM:     {"-f", "s16le"},
	}[o.format]
	// -re reads at playing speed; "file:" keeps names with colons harmless.
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-re", "-i", "file:" + o.source,
		"-map", "0:a:0", "-ar", "48000", "-ac", "2"}
	args = append(args, output...)
	cmd := exec.CommandContext(ctx, "ffmpeg", append(args, "-flush_packets", "1", "pipe:1")...)
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, nil, fmt.Errorf("ffmpeg: %w", err)
	}
	return out, sync.OnceValue(cmd.Wait), nil
}

// send streams the audio; report gets the welcome and the state messages.
func send(ctx context.Context, o options, stdin io.Reader, report func(ingest.ServerMessage)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	dialCtx, dialCancel := context.WithTimeout(ctx, 15*time.Second)
	defer dialCancel()
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: tlsConfig(o.fingerprint)}}
	if !strings.HasPrefix(o.url, "wss://") {
		return errors.New("the URL must start with wss://")
	}
	c, _, err := websocket.Dial(dialCtx, o.url, &websocket.DialOptions{HTTPClient: client, Subprotocols: []string{ingest.Subprotocol}})
	if err != nil {
		return err
	}
	defer func() { _ = c.CloseNow() }()
	if err := wsjson.Write(dialCtx, c, ingest.Hello{Type: ingest.TypeHello, Username: o.user, Password: o.password, Format: o.format}); err != nil {
		return err
	}
	var welcome ingest.ServerMessage
	if err := wsjson.Read(dialCtx, c, &welcome); err != nil {
		return err
	}
	if welcome.Type != ingest.TypeWelcome {
		return fmt.Errorf("%s (%s)", welcome.Message, welcome.Code)
	}
	report(welcome)

	// Reading answers the pings and tells why the server ends the connection.
	ended := make(chan error, 1)
	go func() {
		for {
			_, data, err := c.Read(context.Background())
			if err != nil {
				ended <- err
				return
			}
			var message ingest.ServerMessage
			if json.Unmarshal(data, &message) != nil {
				continue
			}
			// Unknown types are ignored, so the server may add more.
			switch message.Type {
			case ingest.TypeState:
				report(message)
			case ingest.TypeError:
				ended <- fmt.Errorf("%s (%s)", message.Message, message.Code)
				return
			}
		}
	}()

	if o.title != "" {
		if err := wsjson.Write(ctx, c, ingest.ClientMessage{Type: ingest.TypeTitle, Title: o.title}); err != nil {
			return err
		}
	}

	input, wait, err := source(ctx, o, stdin)
	if err != nil {
		return err
	}
	// However this ends, ffmpeg must be gone before djclient is.
	defer func() {
		cancel()
		_ = wait()
	}()
	sent := make(chan error, 1)
	go func() {
		buf := make([]byte, 16*1024)
		for {
			n, err := input.Read(buf)
			if n > 0 {
				// Not ctx: cancelling a write would drop the connection
				// before the sign-off.
				if werr := c.Write(context.Background(), websocket.MessageBinary, buf[:n]); werr != nil {
					sent <- werr
					return
				}
			}
			if errors.Is(err, io.EOF) {
				sent <- wait()
				return
			}
			if err != nil {
				sent <- err
				return
			}
		}
	}()

	select {
	case err := <-ended:
		return err
	case err := <-sent:
		if err != nil && ctx.Err() == nil {
			// The reason of the server is more useful than the write error.
			select {
			case reason := <-ended:
				return reason
			case <-time.After(2 * time.Second):
				return err
			}
		}
	case <-ctx.Done():
	}

	// Sign off, so the place is free at once.
	byeCtx, byeCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer byeCancel()
	if err := wsjson.Write(byeCtx, c, ingest.ClientMessage{Type: ingest.TypeBye}); err != nil {
		return err
	}
	select {
	case <-ended:
	case <-byeCtx.Done():
	}
	return nil
}
