package library

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/stream/audio"
)

const (
	// silence is the level below which the edges of a title count as silent
	// (-60 dB).
	silence = 0.001
	// analysisTimeout bounds one title, stallTimeout a pause within it.
	analysisTimeout = 20 * time.Minute
	stallTimeout    = time.Minute
	probeTimeout    = 30 * time.Second
)

var (
	errSilent   = errors.New("the file contains only silence")
	errNoAudio  = errors.New("the file contains no audio")
	errAnalysis = errors.New("the file cannot be decoded")
)

// Analysis is what decoding a whole file tells.
type Analysis struct {
	DurationMS   int
	AudioStartMS int
	AudioEndMS   int
	LoudnessLUFS *float64
	PeakDB       *float64
}

// apply takes over what the analysis measured.
func (a Analysis) apply(m *storage.Media) {
	m.DurationMS = a.DurationMS
	m.AudioStartMS, m.AudioEndMS = &a.AudioStartMS, &a.AudioEndMS
	m.LoudnessLUFS, m.PeakDB = a.LoudnessLUFS, a.PeakDB
}

var (
	loudnessLine = regexp.MustCompile(`(?m)^\s*I:\s+(-?[0-9.]+) LUFS`)
	peakLine     = regexp.MustCompile(`(?m)^\s*Peak:\s+(-?[0-9.]+) dBFS`)
)

// analyse decodes the file the same way playback does, so positions match to
// the sample.
func analyse(ctx context.Context, format string, file *os.File) (Analysis, error) {
	ctx, cancel := context.WithTimeout(ctx, analysisTimeout)
	defer cancel()
	process, err := audio.NewFileAnalyzer(format, file)
	if err != nil {
		return Analysis{}, err
	}
	stop := context.AfterFunc(ctx, process.Kill)
	defer stop()
	stall := time.AfterFunc(stallTimeout, process.Kill)
	defer stall.Stop()

	buf := make([]byte, 64*1024)
	var samples []float32
	rest, frames := 0, int64(0)
	first, last := int64(-1), int64(-1)
	for {
		n, readErr := process.Read(buf[rest:])
		stall.Reset(stallTimeout)
		n += rest
		whole := n - n%audio.FrameBytes
		samples = audio.DecodeF32LE(samples[:0], buf[:whole])
		for i := 0; i+1 < len(samples); i += audio.Channels {
			if abs(samples[i]) > silence || abs(samples[i+1]) > silence {
				if first < 0 {
					first = frames
				}
				last = frames
			}
			frames++
		}
		rest = copy(buf, buf[whole:n])
		if readErr != nil {
			if readErr != io.EOF {
				process.Kill()
			}
			break
		}
	}
	waitErr := process.Wait()
	switch {
	case ctx.Err() != nil:
		return Analysis{}, ctx.Err()
	case waitErr != nil:
		return Analysis{}, errAnalysis
	case frames == 0:
		return Analysis{}, errNoAudio
	case first < 0:
		return Analysis{}, errSilent
	}

	result := Analysis{
		DurationMS:   int(frames * 1000 / audio.Rate),
		AudioStartMS: int(first * 1000 / audio.Rate),
		AudioEndMS:   int(math.Ceil(float64(last+1) * 1000 / audio.Rate)),
	}
	// Only the summary at the end counts; the log also repeats tags of the file.
	log := process.Log()
	if at := strings.LastIndex(log, "Summary:"); at >= 0 {
		result.LoudnessLUFS = number(loudnessLine, log[at:])
		result.PeakDB = number(peakLine, log[at:])
	}
	return result, nil
}

func abs(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func number(line *regexp.Regexp, text string) *float64 {
	match := line.FindStringSubmatch(text)
	if match == nil {
		return nil
	}
	value, err := strconv.ParseFloat(match[1], 64)
	if err != nil || math.IsInf(value, 0) {
		return nil
	}
	return &value
}

// Tags are the texts stored in a file.
type Tags struct {
	Title, Artist, Album, Genre string
	Year                        *int
	DurationMS                  int
}

// probe checks that the file is audio of the format and reads its tags.
func probe(ctx context.Context, format string, file *os.File) (Tags, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-protocol_whitelist", "file,pipe", "-f", format,
		"-show_format", "-show_streams", "-of", "json", "-i", "/proc/self/fd/3")
	cmd.Env = []string{}
	cmd.ExtraFiles = []*os.File{file}
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.Output()
	if err != nil {
		return Tags{}, toolError(ctx, err)
	}
	var result struct {
		Streams []struct {
			Type string            `json:"codec_type"`
			Tags map[string]string `json:"tags"`
		} `json:"streams"`
		Format struct {
			Duration string            `json:"duration"`
			Tags     map[string]string `json:"tags"`
		} `json:"format"`
	}
	if err := json.Unmarshal(out, &result); err != nil {
		return Tags{}, errNoAudio
	}
	found := false
	all := map[string]string{}
	add := func(tags map[string]string) {
		for name, value := range tags {
			if value = clean(value); value != "" {
				all[strings.ToLower(name)] = value
			}
		}
	}
	for _, s := range result.Streams {
		if s.Type == "audio" && !found {
			found = true
			add(s.Tags) // Ogg keeps its tags on the stream
		}
	}
	if !found {
		return Tags{}, errNoAudio
	}
	add(result.Format.Tags)
	tags := Tags{
		Title:  clip(all["title"], 500),
		Artist: clip(all["artist"], 500),
		Album:  clip(all["album"], 500),
		Genre:  clip(all["genre"], 100),
	}
	date := all["date"]
	if date == "" {
		date = all["year"]
	}
	if len(date) >= 4 {
		if year, err := strconv.Atoi(date[:4]); err == nil && year > 0 {
			tags.Year = &year
		}
	}
	if seconds, err := strconv.ParseFloat(result.Format.Duration, 64); err == nil && seconds > 0 && seconds < 1e6 {
		tags.DurationMS = int(seconds * 1000)
	}
	return tags, nil
}

// clean removes control characters and broken encoding from a tag.
func clean(value string) string {
	out := strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f || r == '\ufffd' {
			return -1
		}
		return r
	}, value)
	return strings.TrimSpace(out)
}

// clip shortens a text to at most max bytes without cutting a character.
func clip(value string, max int) string {
	if len(value) <= max {
		return value
	}
	for max > 0 && value[max]&0xc0 == 0x80 {
		max--
	}
	return value[:max]
}

// trackNumber is a leading "01 - ", "1. " or "01 ". Other numbers stay: they
// are part of names like "311" or "99 Luftballons".
var trackNumber = regexp.MustCompile(`^(?:0[0-9]\s+(?:[-.]\s+)?|[0-9]{1,2}(?:\s*-\s+|\.\s+))`)

// fromName splits "Artist - Title.mp3" when a file lacks tags.
func fromName(name string) (artist, title string) {
	if dot := strings.LastIndexByte(name, '.'); dot > 0 {
		name = name[:dot]
	}
	name = clean(name)
	if !strings.Contains(name, " ") {
		name = strings.TrimSpace(strings.ReplaceAll(name, "_", " "))
	}
	if rest := strings.TrimSpace(trackNumber.ReplaceAllString(name, "")); rest != "" {
		name = rest
	}
	if a, t, ok := strings.Cut(name, " - "); ok && strings.TrimSpace(a) != "" && strings.TrimSpace(t) != "" {
		return clip(strings.TrimSpace(a), 500), clip(strings.TrimSpace(t), 500)
	}
	return "", clip(name, 500)
}
