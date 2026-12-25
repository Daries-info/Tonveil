package autodj

import (
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/Daries-info/Tonveil/pkg/stream"
	"github.com/Daries-info/Tonveil/pkg/stream/audio"
)

// formats are the files the library accepts, with the demuxer stored for them.
var formats = []struct {
	name, ext, format string
	args              []string
}{
	{"wav", ".wav", "wav", nil},
	{"flac", ".flac", "flac", nil},
	{"mp3 cbr", ".mp3", "mp3", []string{"-b:a", "192k"}},
	{"mp3 vbr", ".mp3", "mp3", []string{"-q:a", "5"}},
	{"aac adts", ".aac", "aac", []string{"-c:a", "aac", "-b:a", "128k"}},
	{"m4a", ".m4a", "mov", []string{"-c:a", "aac", "-b:a", "128k"}},
	{"ogg vorbis", ".ogg", "ogg", []string{"-c:a", "libvorbis"}},
}

// noise makes a file of noise whose loudness changes, so every position is
// unique and a variable bitrate really varies.
func noise(t *testing.T, ext string, args []string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "noise"+ext)
	full := append([]string{"-v", "error", "-f", "lavfi", "-i", "anoisesrc=r=48000:d=20:a=0.4:seed=7",
		"-af", "volume='if(lt(mod(t,6),3),1,0.02)':eval=frame", "-ac", "2"}, args...)
	if out, err := exec.Command("ffmpeg", append(full, path)...).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v %s", err, out)
	}
	return path
}

// play runs a track from the file to its end and returns what came out.
func play(t *testing.T, path, format string, seek time.Duration, c cut) []float32 {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	decoder, err := audio.NewFileDecoder(format, file, seek)
	if err != nil {
		t.Fatal(err)
	}
	track := newTrack(stream.TrackInfo{}, 1, decoder, c, func() { _ = file.Close() })
	defer track.Close()
	var out []float32
	block := make([]float32, audio.BlockSamples)
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); {
		n, done := track.Read(block)
		out = append(out, block[:n*audio.Channels]...)
		if done {
			return out
		}
		if n == 0 {
			time.Sleep(time.Millisecond)
		}
	}
	t.Fatal("the track did not end")
	return nil
}

// offset finds where part lies in whole, near the expected frame.
func offset(whole, part []float32, expected, window int) (frame int, difference float64) {
	probe := min(len(part), audio.Rate/5*audio.Channels)
	best, bestAt := math.Inf(1), 0
	for at := max(0, expected-window); at <= expected+window; at++ {
		if at*audio.Channels+probe > len(whole) {
			break
		}
		sum := 0.0
		for i := 0; i < probe && sum < best; i += 2 {
			d := float64(whole[at*audio.Channels+i] - part[i])
			sum += d * d
		}
		if sum < best {
			best, bestAt = sum, at
		}
	}
	return bestAt, math.Sqrt(best / float64(probe/2))
}

func TestCutsAndSeek(t *testing.T) {
	all := cut{length: -1}
	for _, f := range formats {
		t.Run(f.name, func(t *testing.T) {
			path := noise(t, f.ext, f.args)
			whole := play(t, path, f.format, 0, all)
			// 20 s, plus at most what the encoder adds.
			if seconds := float64(len(whole)/audio.Channels) / audio.Rate; seconds < 19.99 || seconds > 20.1 {
				t.Fatalf("length %.3f s", seconds)
			}

			// Cuts apply to the decoded audio and are exact to the frame.
			start, end := 1234*time.Millisecond, 13_457*time.Millisecond
			part := play(t, path, f.format, 0, cut{skip: audio.Frames(start), length: audio.Frames(end - start)})
			if got, want := len(part)/audio.Channels, audio.Frames(end-start); got != want {
				t.Fatalf("cut: %d frames, want %d", got, want)
			}
			from := audio.Frames(start) * audio.Channels
			for i, v := range part {
				if v != whole[from+i] {
					t.Fatalf("cut: differs at frame %d", i/audio.Channels)
				}
			}

			// A resume jumps in the file; it may be off by a frame of the
			// format.
			resume := 13 * time.Second
			jumped := play(t, path, f.format, resume, cut{length: audio.Frames(time.Second)})
			at, difference := offset(whole, jumped, audio.Frames(resume), audio.Rate)
			off := audio.Duration(at - audio.Frames(resume))
			t.Logf("seek lands %s off, difference %.4f", off, difference)
			if off < -100*time.Millisecond || off > 100*time.Millisecond {
				t.Errorf("seek is off by %s", off)
			}
		})
	}
}
