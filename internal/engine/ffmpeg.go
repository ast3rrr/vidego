package engine

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/ast3rrr/vidego/internal/media"
	"github.com/ast3rrr/vidego/internal/proc"
)

// runFunc runs ffmpeg with args and reports encoded time as it goes.
type runFunc func(ctx context.Context, bin string, args []string, onTime func(time.Duration)) error

// runFFmpeg is the real runFunc.
func runFFmpeg(ctx context.Context, bin string, args []string, onTime func(time.Duration)) error {
	cmd := proc.Command(ctx, bin, args...)
	var tail tailBuf
	cmd.Stderr = &tail
	out, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("Couldn't run ffmpeg: %v", err)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("Couldn't run ffmpeg: %v", err)
	}
	sc := bufio.NewScanner(out)
	for sc.Scan() {
		if d, ok := parseProgress(sc.Bytes()); ok && onTime != nil {
			onTime(d)
		}
	}
	if err := cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		msg := tail.lastLine()
		if msg == "" {
			msg = err.Error()
		}
		return errors.New("ffmpeg failed: " + msg)
	}
	return nil
}

// parseProgress reads one line of `-progress` output and returns the
// encoded time of an out_time_us= (or out_time_ms=, which ffmpeg also
// writes in microseconds) line.
func parseProgress(line []byte) (time.Duration, bool) {
	var v []byte
	switch {
	case bytes.HasPrefix(line, []byte("out_time_us=")):
		v = line[len("out_time_us="):]
	case bytes.HasPrefix(line, []byte("out_time_ms=")):
		v = line[len("out_time_ms="):]
	default:
		return 0, false
	}
	us, err := strconv.ParseInt(string(bytes.TrimSpace(v)), 10, 64)
	if err != nil || us < 0 {
		return 0, false
	}
	return time.Duration(us) * time.Microsecond, true
}

// tailBuf keeps the last 4 KB written to it.
type tailBuf struct{ b []byte }

const tailSize = 4096

func (t *tailBuf) Write(p []byte) (int, error) {
	n := len(p)
	if len(p) >= tailSize {
		p = p[len(p)-tailSize:]
		t.b = append(t.b[:0], p...)
		return n, nil
	}
	if over := len(t.b) + len(p) - tailSize; over > 0 {
		t.b = t.b[:copy(t.b, t.b[over:])]
	}
	t.b = append(t.b, p...)
	return n, nil
}

func (t *tailBuf) lastLine() string {
	lines := strings.Split(strings.TrimSpace(string(t.b)), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// probeEncoders lists the encoders the ffmpeg binary has.
func probeEncoders(bin string) (map[string]bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out, err := proc.Command(ctx, bin, "-hide_banner", "-encoders").Output()
	if err != nil {
		return nil, err
	}
	return parseEncoders(string(out)), nil
}

// parseEncoders reads `ffmpeg -encoders` output.
func parseEncoders(s string) map[string]bool {
	set := map[string]bool{}
	started := false
	for _, line := range strings.Split(s, "\n") {
		if !started {
			started = strings.HasPrefix(strings.TrimSpace(line), "------")
			continue
		}
		f := strings.Fields(line)
		if len(f) >= 2 && len(f[0]) == 6 {
			set[f[1]] = true
		}
	}
	return set
}

// extras are the files besides the streams that go into an output.
type extras struct {
	metaFile string // ffmpeg metadata file of o.Meta; "" when o has none
	cover    string // JPEG of the cover art; "" when none could be had
}

// buildArgs makes the ffmpeg command line that writes o to out.
func buildArgs(o media.Output, files map[string]string, info *media.Info, encs map[string]bool, out string, x extras) ([]string, error) {
	args := []string{"-hide_banner", "-nostdin", "-loglevel", "error", "-y"}
	idx := map[string]int{}
	input := func(id string) int {
		if i, ok := idx[id]; ok {
			return i
		}
		idx[id] = len(idx)
		args = append(args, "-i", files[id])
		return idx[id]
	}
	var vi, ai int
	if o.Video != nil {
		vi = input(o.Video.Format)
	}
	if o.Audio != nil {
		ai = input(o.Audio.Format)
	}
	// The metadata file, then the cover, are inputs of their own. The
	// metadata file stands in for the sources' tags and chapters.
	n := len(idx)
	mi, ci := -1, -1
	if x.metaFile != "" && o.Meta != nil {
		mi = n
		n++
		args = append(args, "-f", "ffmetadata", "-i", x.metaFile)
	}
	attach := o.Meta != nil && o.Meta.Cover && x.cover != ""
	if attach && o.Container != media.MKV {
		ci = n
		args = append(args, "-i", x.cover)
	}
	if o.Video != nil {
		args = append(args, "-map", strconv.Itoa(vi)+":v:0")
	}
	if o.Audio != nil {
		args = append(args, "-map", strconv.Itoa(ai)+":a:0")
	}
	if ci >= 0 {
		args = append(args, "-map", strconv.Itoa(ci)+":v:0")
	}
	if mi >= 0 {
		chapters := "-1" // a source's chapters don't leak into a file whose chapters were edited
		if len(o.Meta.Chapters) > 0 {
			chapters = strconv.Itoa(mi)
		}
		args = append(args, "-map_metadata", strconv.Itoa(mi), "-map_chapters", chapters)
	}
	if o.Video != nil {
		src, _ := info.Format(o.Video.Format)
		a, err := videoArgs(o.Video, src, encs)
		if err != nil {
			return nil, err
		}
		args = append(args, a...)
	}
	if o.Audio != nil {
		a, err := audioArgs(o.Audio, encs)
		if err != nil {
			return nil, err
		}
		args = append(args, a...)
	}
	switch o.Container {
	case media.MP4, media.MOV, media.M4A:
		args = append(args, "-movflags", "+faststart")
	}
	if o.Video != nil && o.Video.Result() == media.H265 && (o.Container == media.MP4 || o.Container == media.MOV) {
		args = append(args, "-tag:v:0", "hvc1") // not the cover's
	}
	if o.Meta != nil && o.Container == media.MP3File {
		args = append(args, "-id3v2_version", "3") // the version players read best
	}
	if ci >= 0 {
		// The picture is a JPEG as it is: copy it, after the options above
		// that set an encoder for every video stream.
		cs := "v:0"
		if o.Video != nil {
			cs = "v:1"
		}
		args = append(args, "-c:"+cs, "copy", "-disposition:"+cs, "attached_pic")
	} else if attach { // Matroska takes it as an attachment
		args = append(args, "-attach", x.cover, "-metadata:s:t:0", "mimetype=image/jpeg", "-metadata:s:t:0", "filename=cover.jpg")
	}
	return append(args, "-progress", "pipe:1", "-nostats", out), nil
}

func missing(c media.Codec) error {
	return fmt.Errorf("This computer's ffmpeg can't encode %s.", c.Label())
}

func videoArgs(t *media.Track, src media.Format, encs map[string]bool) ([]string, error) {
	if !t.NeedsEncode() {
		return []string{"-c:v", "copy"}, nil
	}
	vt := func(name string) []string {
		a := []string{"-c:v", name}
		if src.Bitrate > 0 {
			kb := int(src.Bitrate * 1.5)
			kb = max(1000, min(kb, 40000))
			return append(a, "-b:v", strconv.Itoa(kb)+"k")
		}
		return append(a, "-q:v", "65")
	}
	switch t.Codec {
	case media.H264:
		if encs["h264_videotoolbox"] {
			return append(vt("h264_videotoolbox"), "-pix_fmt", "yuv420p"), nil
		}
		if encs["libx264"] {
			return []string{"-c:v", "libx264", "-preset", "veryfast", "-crf", "20", "-pix_fmt", "yuv420p"}, nil
		}
	case media.H265:
		if encs["hevc_videotoolbox"] {
			return vt("hevc_videotoolbox"), nil
		}
		if encs["libx265"] {
			return []string{"-c:v", "libx265", "-preset", "fast", "-crf", "24"}, nil
		}
	case media.VP8:
		if encs["libvpx"] {
			return []string{"-c:v", "libvpx", "-crf", "10", "-b:v", "0"}, nil
		}
	case media.VP9:
		if encs["libvpx-vp9"] {
			return []string{"-c:v", "libvpx-vp9", "-crf", "32", "-b:v", "0", "-row-mt", "1", "-deadline", "good", "-cpu-used", "4"}, nil
		}
	case media.AV1:
		if encs["libsvtav1"] {
			return []string{"-c:v", "libsvtav1", "-preset", "8", "-crf", "32"}, nil
		}
		if encs["libaom-av1"] {
			return []string{"-c:v", "libaom-av1", "-cpu-used", "6", "-crf", "32", "-b:v", "0", "-row-mt", "1"}, nil
		}
	}
	return nil, missing(t.Codec)
}

func audioArgs(t *media.Track, encs map[string]bool) ([]string, error) {
	if !t.NeedsEncode() {
		return []string{"-c:a", "copy"}, nil
	}
	switch t.Codec {
	case media.AAC:
		if encs["aac"] {
			return []string{"-c:a", "aac", "-b:a", "192k"}, nil
		}
	case media.Opus:
		if encs["libopus"] {
			return []string{"-c:a", "libopus", "-b:a", "160k"}, nil
		}
	case media.MP3:
		if encs["libmp3lame"] {
			return []string{"-c:a", "libmp3lame", "-q:a", "2"}, nil
		}
	case media.FLAC:
		if encs["flac"] {
			return []string{"-c:a", "flac"}, nil
		}
	case media.Vorbis:
		if encs["libvorbis"] {
			return []string{"-c:a", "libvorbis", "-q:a", "5"}, nil
		}
		if encs["vorbis"] {
			return []string{"-c:a", "vorbis", "-strict", "-2"}, nil
		}
	case media.PCM:
		if encs["pcm_s16le"] {
			return []string{"-c:a", "pcm_s16le"}, nil
		}
	case media.AC3:
		if encs["ac3"] {
			return []string{"-c:a", "ac3", "-b:a", "192k"}, nil
		}
	case media.EAC3:
		if encs["eac3"] {
			return []string{"-c:a", "eac3", "-b:a", "192k"}, nil
		}
	}
	return nil, missing(t.Codec)
}
