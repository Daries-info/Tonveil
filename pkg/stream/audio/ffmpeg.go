package audio

import (
	"fmt"
	"io"
	"os"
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

// encoderArgs are the codec options of each listener format. MP3 has a constant
// bitrate without bit reservoir, so a listener can join at any frame.
var encoderArgs = map[string][]string{
	FormatMP3: {"-c:a", "libmp3lame", "-reservoir", "0", "-write_xing", "0", "-id3v2_version", "0", "-f", "mp3"},
	FormatAAC: {"-c:a", "aac", "-f", "adts"},
	// One packet per page, the pages for listeners are built here.
	FormatOpus: {"-c:a", "libopus", "-application", "audio", "-frame_duration", "20", "-vbr", "constrained",
		"-page_duration", "20000", "-f", "ogg"},
}

// NewEncoder starts ffmpeg converting f32le PCM to the variant.
func NewEncoder(v Variant) (Codec, error) {
	codec, ok := encoderArgs[v.Format]
	if !ok {
		return nil, fmt.Errorf("no encoder for format %q", v.Format)
	}
	args := append(slices.Clone(baseArgs), rawArgs...)
	args = append(args, "-i", "pipe:0", "-b:a", strconv.Itoa(v.Kbit)+"k")
	args = append(args, codec...)
	return start(append(args, "-flush_packets", "1", "pipe:1"))
}

type process struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout io.ReadCloser
	errors tail
}

func newProcess(args []string, keep int) *process {
	p := &process{cmd: exec.Command("ffmpeg", args...), errors: tail{keep: keep}}
	Isolate(p.cmd)
	p.cmd.Stderr = &p.errors
	return p
}

// Isolate prepares a run of ffmpeg or ffprobe: the tool gets an empty
// environment, so it sees neither the database password nor keys, and Wait does
// not hang on pipes it left open.
func Isolate(cmd *exec.Cmd) {
	cmd.Env = []string{} // nil would inherit the environment
	cmd.WaitDelay = 2 * time.Second
}

func start(args []string) (Codec, error) {
	p := newProcess(args, 1024)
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

// File is a running conversion of a library file to PCM.
type File interface {
	io.Reader
	// Kill ends the conversion at once.
	Kill()
	// Wait releases all resources; call it once, after reading ended.
	Wait() error
	// Log is the end of the messages of ffmpeg; read it after Wait.
	Log() string
}

// FileFormats maps the file extensions of the library to the ffmpeg input
// format. Other files are not accepted and the format is never guessed.
var FileFormats = map[string]string{
	".mp3": "mp3", ".aac": "aac", ".m4a": "mov", ".m4b": "mov", ".mp4": "mov", ".flac": "flac",
	".wav": "wav", ".aif": "aiff", ".aiff": "aiff", ".ogg": "ogg", ".oga": "ogg", ".opus": "ogg",
}

// fileInput is how ffmpeg reaches the file passed to it as descriptor 3. It can
// seek in it, but cannot reach any other file or the network.
const fileInput = "/proc/self/fd/3"

func fileArgs(loglevel, format string, seek time.Duration) []string {
	args := []string{"-hide_banner", "-nostdin", "-nostats", "-loglevel", loglevel, "-protocol_whitelist", "file,pipe"}
	if seek > 0 {
		args = append(args, "-ss", strconv.FormatFloat(seek.Seconds(), 'f', 3, 64))
	}
	return append(args, "-f", format, "-i", fileInput)
}

func startFile(args []string, file *os.File, keep int) (File, error) {
	p := newProcess(args, keep)
	p.cmd.ExtraFiles = []*os.File{file}
	var err error
	if p.stdout, err = p.cmd.StdoutPipe(); err != nil {
		return nil, err
	}
	if err := p.cmd.Start(); err != nil {
		return nil, fmt.Errorf("ffmpeg: %w", err)
	}
	return p, nil
}

// NewFileDecoder decodes a file from seek on. A seek is exact to about one
// frame of the format; exact cuts are made on the decoded samples.
func NewFileDecoder(format string, file *os.File, seek time.Duration) (File, error) {
	args := append(fileArgs("error", format, seek), "-map", "0:a:0")
	args = append(args, rawArgs...)
	return startFile(append(args, "-flush_packets", "1", "pipe:1"), file, 1024)
}

// NewFileAnalyzer decodes a file like NewFileDecoder and also measures its
// loudness, which ffmpeg reports in the log.
func NewFileAnalyzer(format string, file *os.File) (File, error) {
	args := append(fileArgs("info", format, 0), "-filter_complex",
		"[0:a:0]asplit=2[pcm][m];[m]ebur128=peak=true:framelog=quiet,anullsink", "-map", "[pcm]")
	args = append(args, rawArgs...)
	return startFile(append(args, "-flush_packets", "1", "pipe:1"), file, 16*1024)
}

func (p *process) Write(b []byte) (int, error) { return p.stdin.Write(b) }
func (p *process) Read(b []byte) (int, error)  { return p.stdout.Read(b) }
func (p *process) CloseWrite() error           { return p.stdin.Close() }
func (p *process) Kill()                       { _ = p.cmd.Process.Kill() }

func (p *process) Log() string { return p.errors.String() }

func (p *process) Wait() error {
	if err := p.cmd.Wait(); err != nil {
		return fmt.Errorf("ffmpeg: %w: %s", err, p.errors.String())
	}
	return nil
}

// tail keeps the end of the error output.
type tail struct {
	mu   sync.Mutex
	keep int
	buf  []byte
}

func (t *tail) Write(b []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, b...)
	if len(t.buf) > t.keep {
		t.buf = t.buf[:copy(t.buf, t.buf[len(t.buf)-t.keep:])]
	}
	return len(b), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(t.buf))
}
