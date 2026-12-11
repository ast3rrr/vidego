package media

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func testInfo() *Info {
	return &Info{Title: "T", Formats: []Format{
		{ID: "137", Ext: "mp4", VCodec: H264, Height: 1080, FPS: 30, Bitrate: 4000, Size: 100},
		{ID: "248", Ext: "webm", VCodec: VP9, Height: 1080, FPS: 30, Bitrate: 2000, Size: 50},
		{ID: "140", Ext: "m4a", ACodec: AAC, Bitrate: 129, Size: 10},
		{ID: "251", Ext: "webm", ACodec: Opus, Bitrate: 130, Size: 10},
		{ID: "18", Ext: "mp4", VCodec: H264, ACodec: AAC, Height: 360, FPS: 30, Bitrate: 500},
	}}
}

func req(m Mode) Request {
	return Request{Info: testInfo(), Mode: m, Video: "137", Audio: "140",
		VideoContainer: MP4, AudioContainer: M4A, Dir: "/out", Name: "clip"}
}

func TestNewPlanModes(t *testing.T) {
	p := func(s string) string { return filepath.Join("/out", s) }
	tests := []struct {
		name    string
		mode    Mode
		fetch   []string
		outputs []Output
	}{
		{"muxed", Muxed, []string{"137", "140"}, []Output{{Path: p("clip.mp4"), Container: MP4,
			Video: &Track{"137", H264, Copy}, Audio: &Track{"140", AAC, Copy}}}},
		{"separate", Separate, []string{"137", "140"}, []Output{
			{Path: p("clip.mp4"), Container: MP4, Video: &Track{"137", H264, Copy}},
			{Path: p("clip.m4a"), Container: M4A, Audio: &Track{"140", AAC, Copy}}}},
		{"videoonly", VideoOnly, []string{"137"}, []Output{{Path: p("clip.mp4"), Container: MP4,
			Video: &Track{"137", H264, Copy}}}},
		{"audioonly", AudioOnly, []string{"140"}, []Output{{Path: p("clip.m4a"), Container: M4A,
			Audio: &Track{"140", AAC, Copy}}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := NewPlan(req(tt.mode))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got.Fetch, tt.fetch) {
				t.Errorf("fetch %v, want %v", got.Fetch, tt.fetch)
			}
			if !reflect.DeepEqual(got.Outputs, tt.outputs) {
				t.Errorf("outputs %+v, want %+v", got.Outputs, tt.outputs)
			}
		})
	}
}

func TestNewPlanMuxedSameFormat(t *testing.T) {
	r := req(Muxed)
	r.Video, r.Audio = "18", "18"
	p, err := NewPlan(r)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Fetch) != 1 || p.Fetch[0] != "18" {
		t.Errorf("fetch %v", p.Fetch)
	}
}

func TestNewPlanCompat(t *testing.T) {
	r := req(Muxed)
	r.Video, r.VideoContainer = "248", MOV
	if _, err := NewPlan(r); err == nil {
		t.Error("VP9 copy into MOV should fail")
	}
	r.VideoCodec = H264 // transcode makes MOV acceptable
	p, err := NewPlan(r)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Outputs[0].Video.NeedsEncode() || p.Outputs[0].Video.Result() != H264 {
		t.Errorf("track %+v", p.Outputs[0].Video)
	}

	a := req(AudioOnly)
	a.Audio, a.AudioContainer = "251", M4A
	if _, err := NewPlan(a); err == nil {
		t.Error("Opus copy into M4A should fail")
	}
	a.AudioCodec = AAC
	if _, err := NewPlan(a); err != nil {
		t.Errorf("transcode to AAC: %v", err)
	}
	a.AudioCodec = Opus // target the container cannot hold
	if _, err := NewPlan(a); err == nil {
		t.Error("Opus target in M4A should fail")
	}
	a.AudioCodec, a.AudioContainer = Copy, MKV
	if _, err := NewPlan(a); err == nil {
		// MKV is a video container; audio-only needs an audio container
		t.Error("MKV as audio container should fail")
	}
	m := req(Muxed)
	m.Audio, m.VideoContainer = "251", WebM
	m.Video = "248"
	if _, err := NewPlan(m); err != nil {
		t.Errorf("VP9+Opus in WebM: %v", err)
	}
}

func TestNewPlanErrors(t *testing.T) {
	mod := func(f func(*Request)) Request { r := req(Muxed); f(&r); return r }
	tests := map[string]Request{
		"nil info":       mod(func(r *Request) { r.Info = nil }),
		"empty name":     mod(func(r *Request) { r.Name = "  " }),
		"slash name":     mod(func(r *Request) { r.Name = "a/b" }),
		"colon name":     mod(func(r *Request) { r.Name = "a:b" }),
		"no dir":         mod(func(r *Request) { r.Dir = "" }),
		"unknown video":  mod(func(r *Request) { r.Video = "nope" }),
		"audio as video": mod(func(r *Request) { r.Video = "140" }),
		"video as audio": mod(func(r *Request) { r.Audio = "137" }),
		"no vcontainer":  mod(func(r *Request) { r.VideoContainer = "" }),
		"audio vcont":    mod(func(r *Request) { r.VideoContainer = M4A }),
	}
	for n, r := range tests {
		if _, err := NewPlan(r); err == nil {
			t.Errorf("%s: want error", n)
		}
	}
	sep := req(Separate)
	sep.AudioContainer = ""
	if _, err := NewPlan(sep); err == nil {
		t.Error("separate without audio container: want error")
	}
	ao := req(AudioOnly)
	ao.Video = "bogus" // irrelevant in AudioOnly
	if _, err := NewPlan(ao); err != nil {
		t.Errorf("audio only ignores video: %v", err)
	}
}

func ids(fs []Format) string {
	var s []string
	for _, f := range fs {
		s = append(s, f.ID)
	}
	return strings.Join(s, ",")
}

func TestChoices(t *testing.T) {
	in := &Info{Formats: []Format{
		{ID: "a", VCodec: H264, Height: 720, FPS: 30, Bitrate: 1000},         // dup of b, unknown size
		{ID: "b", VCodec: H264, Height: 720, FPS: 30, Bitrate: 900, Size: 5}, // kept: known size
		{ID: "c", VCodec: AV1, Height: 1080, FPS: 30, Bitrate: 100, Size: 1},
		{ID: "d", VCodec: VP9, Height: 1080, FPS: 60, Bitrate: 100, Size: 1},
		{ID: "e", VCodec: H264, Height: 1080, FPS: 30, Bitrate: 100, Size: 1},
		{ID: "f", VCodec: H264, ACodec: AAC, Height: 720, FPS: 30, Size: 1},
		{ID: "m", ACodec: AAC, Bitrate: 128, Size: 5},
		{ID: "m-drc", ACodec: AAC, Bitrate: 129, Size: 5, Note: "medium, DRC"},
		{ID: "o", ACodec: Opus, Bitrate: 128, Size: 5},
		{ID: "h", ACodec: AAC, Bitrate: 256, Size: 5},
	}}
	if got, want := ids(VideoChoices(in)), "d,c,e,b,f"; got != want {
		t.Errorf("video %s, want %s", got, want)
	}
	if got, want := ids(AudioChoices(in)), "h,o,m"; got != want {
		// m and m-drc share a key; the non-DRC one wins
		t.Errorf("audio %s, want %s", got, want)
	}
	if VideoChoices(nil) != nil || AudioChoices(nil) != nil {
		t.Error("nil info")
	}
}

func TestDefaults(t *testing.T) {
	r := Defaults(testInfo())
	if r.Mode != Muxed || r.Video != "137" || r.VideoContainer != MP4 || r.AudioContainer != M4A || r.Name != "T" {
		t.Errorf("%+v", r)
	}
	if r.Audio != "140" { // AAC within 75% of best bitrate preferred over Opus
		t.Errorf("audio %q", r.Audio)
	}
	r = Defaults(&Info{})
	if r.Name != "video" {
		t.Errorf("name %q", r.Name)
	}
}

func TestSafeName(t *testing.T) {
	long := strings.Repeat("é", 200) // 2 bytes each
	tests := []struct{ in, want string }{
		{"Me at the zoo", "Me at the zoo"},
		{`a/b\c:d*e?f"g<h>i|j`, "a-b-c-d-e-f-g-h-i-j"},
		{"a\x00b\x1fc\x7fd\n", "abcd"},
		{"  lots   of \t space  ", "lots of space"},
		{"name...", "name"},
		{". .hidden. .", "hidden"},
		{"日本語タイトル", "日本語タイトル"},
		{"", ""},
		{"...", ""},
	}
	for _, tt := range tests {
		if got := SafeName(tt.in); got != tt.want {
			t.Errorf("SafeName(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
	got := SafeName(long)
	if len(got) > 180 || len(got) < 178 || strings.ToValidUTF8(got, "") != got {
		t.Errorf("long: %d bytes", len(got))
	}
	got = SafeName(strings.Repeat("a", 179) + "é.")
	if len(got) != 179 {
		t.Errorf("rune boundary: %d", len(got))
	}
	got = SafeName(strings.Repeat("a", 179) + ".b")
	if got != strings.Repeat("a", 179) {
		t.Errorf("trailing dot after cap: %q", got)
	}
}

func TestHumanSize(t *testing.T) {
	tests := map[int64]string{0: "0 B", 999: "999 B", 1000: "1.0 KB", 812_000: "812 KB",
		45_100_000: "45.1 MB", 999_999: "1000 KB", 1_500_000_000: "1.5 GB", 123_456_789_012: "123 GB"}
	for n, want := range tests {
		if got := HumanSize(n); got != want {
			t.Errorf("HumanSize(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestParseCodec(t *testing.T) {
	tests := map[string]Codec{
		"avc1.4D400B": H264, "avc3.64001f": H264, "AVC1.640028": H264, "h264": H264,
		"hev1.1.6.L93.B0": H265, "hvc1.1.6": H265, "hevc": H265,
		"vp8": VP8, "vp9": VP9, "vp09.00.10.08": VP9, "vp9.2": VP9,
		"av01.0.00M.08": AV1, "av1": AV1,
		"mp4a.40.2": AAC, "mp4a.40.5": AAC, "mp4a.40.34": MP3, "mp4a.6b": MP3, "aac": AAC,
		"opus": Opus, "vorbis": Vorbis, "mp3": MP3, "flac": FLAC, "ac-3": AC3, "ec-3": EAC3, "pcm": PCM,
		" opus ": Opus, "none": "", "": "", "theora": "",
	}
	for in, want := range tests {
		if got := ParseCodec(in); got != want {
			t.Errorf("ParseCodec(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLabel(t *testing.T) {
	tests := []struct {
		f    Format
		want string
	}{
		{Format{VCodec: AV1, Height: 1080, FPS: 60, Size: 45_100_000}, "1080p60 · AV1 · 45.1 MB"},
		{Format{VCodec: VP9, Height: 2160, FPS: 30, HDR: true, Approx: true, Size: 2_000_000}, "2160p HDR · VP9 · ≈2.0 MB"},
		{Format{VCodec: H264, ACodec: AAC, Height: 360, FPS: 30}, "360p · H.264 · with audio"},
		{Format{VCodec: H264, Width: 640}, "640×? · H.264"},
		{Format{ACodec: AAC, Bitrate: 128, Size: 3_200_000}, "128 kbps · AAC · 3.2 MB"},
		{Format{ACodec: Opus, Bitrate: 50.4, Language: "en"}, "50 kbps · Opus · en"},
	}
	for _, tt := range tests {
		if got := Label(tt.f); got != tt.want {
			t.Errorf("Label = %q, want %q", got, tt.want)
		}
	}
}

func TestLabelsAndCompat(t *testing.T) {
	for _, c := range append(VideoTargets(), AudioTargets()...) {
		if c.Label() == "" {
			t.Errorf("codec %q has no label", c)
		}
	}
	for _, c := range append(VideoContainers(), AudioContainers()...) {
		if c.Label() == "" || c.Ext() == "" {
			t.Errorf("container %q", c)
		}
	}
	if !MKV.Accepts(VP9) || !MKV.Accepts(PCM) || MKV.Accepts(Copy) || MP4.Accepts("") {
		t.Error("Accepts")
	}
	if len(Modes()) != 4 || !Muxed.WantsAudio() || VideoOnly.WantsAudio() || AudioOnly.WantsVideo() {
		t.Error("modes")
	}
}
