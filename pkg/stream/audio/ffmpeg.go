package audio

import (
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Codec converts audio that is written to it and read from it.
type Codec interface {
	io.Writer
	io.Reader
	// CloseWrite ends the input; Read then delivers the rest.
	CloseWrite() error
	// Kill ends the conversion at once.
	Kill()
	// Wait releases all resources; call it once, after reading ended.
	Wait() error
}

// DJ input formats. PCM needs no decoder.
const (
	FormatMP3     = "mp3"
	FormatAAC     = "aac"
	FormatOggOpus = "ogg_opus"
	FormatPCM     = "pcm"
)

// demuxers maps a DJ format to the ffmpeg input format. The input format is
// always fixed, ffmpeg never guesses it from data of a client.
var demuxers = map[string]string{FormatMP3: "mp3", FormatAAC: "aac", FormatOggOpus: "ogg"}

// ValidFormat reports whether a DJ may send this format.
func ValidFormat(format string) bool {
	_, ok := demuxers[format]
	return ok || format == FormatPCM
}

// Common options: little input analysis keeps the delay low.
var baseArgs = []string{"-hide_banner", "-loglevel", "error", "-probesize", "32", "-analyzeduration", "0", "-protocol_whitelist", "pipe"}

var rawArgs = []string{"-f", "f32le", "-ar", strconv.Itoa(Rate), "-ac", strconv.Itoa(Channels)}

// NewDecoder starts ffmpeg converting the DJ format to f32le PCM.
func NewDecoder(format string) (Codec, error) {
	demuxer, ok := demuxers[format]
	if !ok {
		return nil, fmt.Errorf("no decoder for format %q", format)
	}
	args := append(slices.Clone(baseArgs), "-f", demuxer, "-i", "pipe:0", "-map", "0:a:0")
	args = append(args, rawArgs...)
	return start(append(args, "-flush_packets", "1", "pipe:1"))
}

// NewMP3Encoder starts ffmpeg converting f32le PCM to MP3 with a constant
// bitrate. Without the bit reservoir a listener can join at any frame.
func NewMP3Encoder(kbit int) (Codec, error) {
	args := append(slices.Clone(baseArgs), rawArgs...)
	return start(append(args, "-i", "pipe:0",
		"-c:a", "libmp3lame", "-b:a", strconv.Itoa(kbit)+"k", "-reservoir", "0",
		"-write_xing", "0", "-id3v2_version", "0", "-flush_packets", "1", "-f", "mp3", "pipe:1"))
}

type process struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout io.ReadCloser
	errors tail
}

func start(args []string) (Codec, error) {
	p := &process{cmd: exec.Command("ffmpeg", args...)}
	// An empty environment: ffmpeg must not see database password or keys.
	p.cmd.Env = []string{}
	p.cmd.Stderr = &p.errors
	p.cmd.WaitDelay = 2 * time.Second
	var err error
	if p.stdin, err = p.cmd.StdinPipe(); err != nil {
		return nil, err
	}
	if p.stdout, err = p.cmd.StdoutPipe(); err != nil {
		return nil, err
	}
	if err := p.cmd.Start(); err != nil {
		return nil, fmt.Errorf("ffmpeg: %w", err)
	}
	return p, nil
}

func (p *process) Write(b []byte) (int, error) { return p.stdin.Write(b) }
func (p *process) Read(b []byte) (int, error)  { return p.stdout.Read(b) }
func (p *process) CloseWrite() error           { return p.stdin.Close() }
func (p *process) Kill()                       { _ = p.cmd.Process.Kill() }

func (p *process) Wait() error {
	if err := p.cmd.Wait(); err != nil {
		return fmt.Errorf("ffmpeg: %w: %s", err, p.errors.String())
	}
	return nil
}

// tail keeps the end of the error output.
type tail struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tail) Write(b []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, b...)
	if len(t.buf) > 1024 {
		t.buf = t.buf[:copy(t.buf, t.buf[len(t.buf)-1024:])]
	}
	return len(b), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(t.buf))
}
