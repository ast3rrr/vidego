package main

import (
	"fmt"
	"image"
	"strings"

	"github.com/ast3rrr/vidego/internal/engine"
	"github.com/ast3rrr/vidego/internal/media"
)

// job is one row of the downloads list. Only the model's goroutine touches
// its fields.
type job struct {
	id    int
	h     jobHandle
	key   string      // the request's media.Request.Key
	title string      // the video's title
	img   image.Image // the video's picture, nil when there was none
	what  string      // the streams: "1080p60 AV1 + 129 kbps AAC"
	into  string      // and what they become: "Video + Audio → MP4"
	engine.Row
}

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
