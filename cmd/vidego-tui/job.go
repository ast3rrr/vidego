package main

import (
	"fmt"
	"image"
	"path/filepath"
	"strings"

	"github.com/ast3rrr/vidego/internal/engine"
	"github.com/ast3rrr/vidego/internal/media"
)

// job is one row of the downloads list. Only the model's goroutine touches
// its fields.
type job struct {
	id     int
	h      jobHandle
	key    string      // the request's media.Request.Key
	title  string      // the video's title
	img    image.Image // the video's picture, nil when there was none
	what   string      // the streams: "1080p60 AV1 + 129 kbps AAC"
	into   string      // and what they become: "Video + Audio → MP4"
	names  string      // output file names
	phase  engine.Phase
	frac   float64 // -1 when unknown
	word   string  // the finished state in a word: "Done", "Failed", "Canceled"
	detail string  // "12.3 / 45.1 MB · 3.4 MB/s", "Processing…", or the error
	first  string  // first output, once done
	speed  float64
}

func (j *job) apply(st engine.Status) {
	j.phase = st.Phase
	j.frac = st.Fraction
	j.speed = st.Speed
	switch st.Phase {
	case engine.Queued:
		j.detail = "Waiting for a free slot…"
	case engine.Downloading:
		j.detail = progressText(st)
	case engine.Processing:
		j.detail = "Processing…"
	case engine.Done:
		j.word, j.detail = "Done", ""
		if st.Total > 0 {
			j.detail = media.HumanSize(st.Total)
		}
		if len(st.Outputs) > 0 {
			j.first = st.Outputs[0]
			names := make([]string, len(st.Outputs))
			for i, o := range st.Outputs {
				names[i] = filepath.Base(o)
			}
			j.names = strings.Join(names, " + ")
		}
	case engine.Failed:
		j.word, j.detail = "Failed", "Failed."
		if st.Err != nil {
			j.detail = st.Err.Error()
		}
	case engine.Canceled:
		j.word, j.detail = "Canceled", ""
	}
}

// progressText is "12.3 / 45.1 MB · 3.4 MB/s".
func progressText(st engine.Status) string {
	s := media.HumanSize(st.Done)
	if st.Total > 0 {
		total := media.HumanSize(st.Total)
		if du, tu := unitOf(s), unitOf(total); du == tu {
			s = strings.TrimSuffix(s, " "+du)
		}
		s += " / " + total
	}
	if st.Speed > 0 {
		s += " · " + media.HumanSize(int64(st.Speed)) + "/s"
	}
	return s
}

func unitOf(size string) string {
	if i := strings.LastIndexByte(size, ' '); i >= 0 {
		return size[i+1:]
	}
	return ""
}

// running reports whether the download still goes on or waits.
func (j *job) running() bool { return !j.phase.Finished() }

// spec says what a request downloads, for its card: the streams, then what
// they become.
func spec(r media.Request) (what, into string) {
	in := r.Info
	var parts []string
	if r.Mode.WantsVideo() {
		if f, ok := in.Format(r.Video); ok {
			q := fmt.Sprintf("%dp", f.Height)
			if fps := int(f.FPS + 0.5); fps > 30 {
				q += fmt.Sprint(fps)
			}
			if f.HDR {
				q += " HDR"
			}
			parts = append(parts, q+" "+f.VCodec.Label()+recode(f.VCodec, r.VideoCodec))
		}
	}
	if r.Mode.WantsAudio() {
		if f, ok := in.Format(r.Audio); ok && !(r.Mode == media.Muxed && r.Audio == r.Video) {
			parts = append(parts, fmt.Sprintf("%d kbps %s", int(f.Bitrate+0.5), f.ACodec.Label())+recode(f.ACodec, r.AudioCodec))
		} else if r.Mode == media.Muxed {
			parts = append(parts, "its own sound")
		}
	}
	what = strings.Join(parts, " + ")
	switch r.Mode {
	case media.Separate:
		into = "Separate files → " + r.VideoContainer.Label() + " + " + r.AudioContainer.Label()
	case media.AudioOnly:
		into = r.Mode.Label() + " → " + r.AudioContainer.Label()
	default:
		into = r.Mode.Label() + " → " + r.VideoContainer.Label()
	}
	if r.Meta != nil {
		into += " · tags"
	}
	return what, into
}

// recode is " → H.264" when a stream is encoded to another codec.
func recode(from, to media.Codec) string {
	if to == "" || to == media.Copy || to == from {
		return ""
	}
	return " → " + to.Label()
}
