package media

import (
	"strings"
	"testing"
)

func TestNeedsFFmpeg(t *testing.T) {
	tests := []struct {
		name   string
		edit   func(*Request)
		needs  bool
		reason string // part of the reason
	}{
		{"muxed two formats", func(r *Request) {}, true, "Combining"},
		{"muxed progressive", func(r *Request) { r.Video, r.Audio = "18", "" }, false, ""},
		{"separate as served", func(r *Request) { r.Mode = Separate }, false, ""},
		{"separate both webm", func(r *Request) {
			r.Mode, r.Video, r.Audio, r.VideoContainer, r.AudioContainer = Separate, "248", "251", WebM, WebM
		}, false, ""},
		{"video only mp4", func(r *Request) { r.Mode = VideoOnly }, false, ""},
		{"video only to mkv", func(r *Request) { r.Mode, r.VideoContainer = VideoOnly, MKV }, true, "Saving as MKV"},
		{"video only from progressive", func(r *Request) { r.Mode, r.Video = VideoOnly, "18" }, true, "Removing the sound"},
		{"audio m4a", func(r *Request) { r.Mode = AudioOnly }, false, ""},
		{"audio opus as webm", func(r *Request) { r.Mode, r.Audio, r.AudioContainer = AudioOnly, "251", WebM }, false, ""},
		{"audio opus as .opus", func(r *Request) { r.Mode, r.Audio, r.AudioContainer = AudioOnly, "251", OpusOgg }, true, "Saving as Opus"},
		{"audio to mp3", func(r *Request) {
			r.Mode, r.AudioContainer, r.AudioCodec = AudioOnly, MP3File, MP3
		}, true, "Converting to MP3"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := req(Muxed)
			r.VideoCodec, r.AudioCodec = Copy, Copy
			tc.edit(&r)
			p, err := NewPlan(r)
			if err != nil {
				t.Fatal(err)
			}
			needs, why := p.NeedsFFmpeg(r.Info)
			if needs != tc.needs || !strings.Contains(why, tc.reason) {
				t.Errorf("NeedsFFmpeg = %v %q, want %v %q", needs, why, tc.needs, tc.reason)
			}
		})
	}
}

func TestSeparateWebMNames(t *testing.T) {
	r := req(Separate)
	r.Video, r.Audio, r.VideoContainer, r.AudioContainer = "248", "251", WebM, WebM
	p, err := NewPlan(r)
	if err != nil {
		t.Fatal(err)
	}
	if p.Outputs[0].Path == p.Outputs[1].Path || !strings.HasSuffix(p.Outputs[1].Path, "clip (audio).webm") {
		t.Errorf("paths %q and %q", p.Outputs[0].Path, p.Outputs[1].Path)
	}
}

func TestMuxedProgressiveFetchesOnce(t *testing.T) {
	r := req(Muxed)
	r.Video, r.Audio = "18", ""
	p, err := NewPlan(r)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Fetch) != 1 || p.Fetch[0] != "18" || p.Outputs[0].Audio == nil || p.Outputs[0].Audio.Format != "18" {
		t.Errorf("%+v", p)
	}
}
