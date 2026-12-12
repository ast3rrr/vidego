package media

import (
	"strings"
	"testing"
	"time"
)

func TestClock(t *testing.T) {
	good := []struct {
		in   string
		want time.Duration
		out  string
	}{
		{"45", 45 * time.Second, "0:45"},
		{"0", 0, "0:00"},
		{"2:03", 123 * time.Second, "2:03"},
		{"1:02:03", 3723 * time.Second, "1:02:03"},
		{"1:02.5", 62500 * time.Millisecond, "1:02.5"},
		{" 0:05 ", 5 * time.Second, "0:05"},
		{"90", 90 * time.Second, "1:30"},
		{"90:00", 90 * time.Minute, "1:30:00"},
		{"0.5", 500 * time.Millisecond, "0:00.5"},
		{"1:00:00.25", time.Hour + 250*time.Millisecond, "1:00:00.25"},
	}
	for _, tc := range good {
		got, err := ParseClock(tc.in)
		if err != nil || got != tc.want {
			t.Errorf("ParseClock(%q) = %v, %v; want %v", tc.in, got, err, tc.want)
		}
		if s := FormatClock(got); s != tc.out {
			t.Errorf("FormatClock(%v) = %q, want %q", got, s, tc.out)
		}
		if back, err := ParseClock(FormatClock(got)); err != nil || back != got {
			t.Errorf("round trip of %v: %v, %v", got, back, err)
		}
	}
	for _, s := range []string{"", "x", "-5", "1:75", "1:2:3:4", "1.5:00", "1:", ":30", "1e3", "1:02.x"} {
		if d, err := ParseClock(s); err == nil {
			t.Errorf("ParseClock(%q) = %v, want an error", s, d)
		}
	}
}

func TestSupportDrops(t *testing.T) {
	want := map[Container]string{
		WAV:     "WAV keeps no album artist, chapters or cover.",
		MOV:     "MOV keeps no album artist, track or cover.",
		FLACF:   "FLAC keeps no chapters.",
		WebM:    "WebM keeps no cover.",
		MP4:     "",
		MP3File: "",
	}
	for c, w := range want {
		if got := c.Drops(); got != w {
			t.Errorf("%s: %q, want %q", c, got, w)
		}
	}
	for _, c := range append(VideoContainers(), AudioContainers()...) {
		if !c.MetaSupport().Any() {
			t.Errorf("%s keeps nothing", c)
		}
	}
}

func TestMetaFor(t *testing.T) {
	m := Meta{Title: "t", AlbumArtist: "aa", Track: "1", Year: "2020", Cover: true,
		Chapters: []Chapter{{0, "a"}}}
	w := m.For(WAV)
	if w.Title != "t" || w.Year != "2020" || w.Track != "1" || w.AlbumArtist != "" || w.Chapters != nil || w.Cover {
		t.Errorf("WAV: %+v", w)
	}
	if k := m.For(MKV); k.AlbumArtist != "aa" || len(k.Chapters) != 1 || !k.Cover {
		t.Errorf("MKV: %+v", k)
	}
	if len(m.Chapters) != 1 {
		t.Error("For changed its receiver")
	}
}

func TestMetaForOggChapterStarts(t *testing.T) {
	m := Meta{Chapters: []Chapter{{0, "a"}, {1500 * time.Millisecond, "b"}, {2999 * time.Millisecond, "c"}}}
	for _, c := range []Container{OpusOgg, OGG} {
		got := m.For(c).Chapters
		if got[0].Start != 0 || got[1].Start != time.Second || got[2].Start != 2*time.Second {
			t.Errorf("%s: %+v", c, got)
		}
	}
	if m.For(MP4).Chapters[1].Start != 1500*time.Millisecond {
		t.Error("MP4 keeps milliseconds")
	}
}

func TestDefaultMeta(t *testing.T) {
	in := &Info{Title: "Vid", Uploader: "chan", URL: "https://y/x", UploadDate: "20050424", Cover: "https://c/j.jpg",
		Chapters: []Chapter{{0, "A"}, {5 * time.Second, "B"}}}
	m := DefaultMeta(in)
	if m.Title != "Vid" || m.Artist != "chan" || m.Year != "2005" || m.Comment != "https://y/x" || !m.Cover || len(m.Chapters) != 2 {
		t.Errorf("%+v", m)
	}
	in.Track, in.Artist, in.Album, in.Genre, in.ReleaseYear = "Song", "Band", "LP", "Rock", 1999
	m = DefaultMeta(in)
	if m.Title != "Song" || m.Artist != "Band" || m.Album != "LP" || m.Genre != "Rock" || m.Year != "1999" {
		t.Errorf("%+v", m)
	}
	m.Chapters[0].Title = "changed"
	if in.Chapters[0].Title != "A" {
		t.Error("DefaultMeta shares chapters with the Info")
	}
	if m := DefaultMeta(&Info{}); m.Cover || m.Year != "" {
		t.Errorf("empty: %+v", m)
	}
}

func metaReq(m Meta) Request {
	r := req(Muxed)
	r.Info.Duration = 100 * time.Second
	r.Meta = &m
	return r
}

func TestNewPlanMeta(t *testing.T) {
	r := req(Muxed)
	p, err := NewPlan(r)
	if err != nil || p.Outputs[0].Meta != nil || !p.Outputs[0].Direct(r.Info) && r.Video == "18" {
		t.Fatalf("no meta: %+v %v", p.Outputs[0], err)
	}

	r = metaReq(Meta{Title: "  Hi ", Chapters: []Chapter{{5 * time.Second, ""}, {10 * time.Second, " B "}}})
	r.Mode = Separate
	r.AudioContainer = WAV
	r.AudioCodec = PCM
	p, err = NewPlan(r)
	if err != nil {
		t.Fatal(err)
	}
	mp4, wav := p.Outputs[0].Meta, p.Outputs[1].Meta
	if mp4 == nil || wav == nil || mp4.Title != "Hi" || mp4.Chapters[0].Title != "Chapter 1" || mp4.Chapters[1].Title != "B" {
		t.Fatalf("mp4 %+v wav %+v", mp4, wav)
	}
	if len(wav.Chapters) != 0 || wav.Title != "Hi" {
		t.Errorf("wav %+v", wav)
	}
	if r.Meta.Title != "  Hi " || r.Meta.Chapters[0].Title != "" {
		t.Error("NewPlan changed the request's meta")
	}
	if got := mp4.ChapterEnd(0, r.Info.Duration); got != 10*time.Second {
		t.Errorf("end of 0: %v", got)
	}
	if got := mp4.ChapterEnd(1, r.Info.Duration); got != 100*time.Second {
		t.Errorf("end of last: %v", got)
	}
	if got := mp4.ChapterEnd(1, 0); got != 11*time.Second {
		t.Errorf("end of last, unknown duration: %v", got)
	}
}

func TestNewPlanMetaErrors(t *testing.T) {
	ch := func(s ...time.Duration) []Chapter {
		var c []Chapter
		for _, d := range s {
			c = append(c, Chapter{Start: d * time.Second})
		}
		return c
	}
	tests := []struct {
		name string
		m    Meta
		want string
	}{
		{"year words", Meta{Year: "last year"}, "year"},
		{"year short", Meta{Year: "202"}, "year"},
		{"bad date", Meta{Year: "2020-13-01"}, "year"},
		{"track words", Meta{Track: "one"}, "track"},
		{"track double", Meta{Track: "1/2/3"}, "track"},
		{"chapters equal", Meta{Chapters: ch(0, 5, 5)}, "Chapter 3 must start after chapter 2 (0:05)"},
		{"chapters back", Meta{Chapters: ch(10, 5)}, "Chapter 2 must start after chapter 1 (0:10)"},
		{"chapter at end", Meta{Chapters: ch(0, 100)}, "Chapter 2 starts at 1:40, but the video ends at 1:40"},
		{"chapter negative", Meta{Chapters: ch(-1)}, "Chapter 1"},
	}
	for _, tc := range tests {
		_, err := NewPlan(metaReq(tc.m))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", tc.name, err, tc.want)
		}
	}
	for _, m := range []Meta{
		{Year: "2024"}, {Year: "2024-05-17"}, {Track: "3"}, {Track: "3/12"}, {},
		{Chapters: []Chapter{{5 * time.Second, "late first"}}},
	} {
		if _, err := NewPlan(metaReq(m)); err != nil {
			t.Errorf("%+v: %v", m, err)
		}
	}
	// Unknown duration: starts are not checked against it.
	r := metaReq(Meta{Chapters: ch(0, 5000)})
	r.Info.Duration = 0
	if _, err := NewPlan(r); err != nil {
		t.Error(err)
	}
	// A field no output keeps is not checked: the user cannot see it.
	r = metaReq(Meta{Track: "x", Chapters: ch(5, 5)})
	r.VideoContainer = MOV
	if _, err := NewPlan(r); err == nil {
		t.Error("MOV keeps chapters, which are wrong")
	}
	r = metaReq(Meta{Track: "x"})
	r.VideoContainer = MOV
	if _, err := NewPlan(r); err != nil {
		t.Errorf("MOV keeps no track: %v", err)
	}
	r = metaReq(Meta{Chapters: ch(5, 5)})
	r.Mode, r.Audio, r.AudioContainer, r.AudioCodec = AudioOnly, "140", WAV, PCM
	if _, err := NewPlan(r); err != nil {
		t.Errorf("WAV keeps no chapters: %v", err)
	}
}

func TestMetaNeedsFFmpeg(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode Mode
		v, a string
		want string
	}{
		{"progressive as served", Muxed, "18", "", "Writing tags needs ffmpeg."},
		{"audio as served", AudioOnly, "", "140", "Writing tags needs ffmpeg."},
		{"muxed two streams", Muxed, "137", "140", "Combining"},
	} {
		r := metaReq(Meta{})
		r.Mode, r.Video, r.Audio = tc.mode, tc.v, tc.a
		p, err := NewPlan(r)
		if err != nil {
			t.Fatal(tc.name, err)
		}
		if p.Outputs[0].Direct(r.Info) {
			t.Errorf("%s: still Direct", tc.name)
		}
		need, why := p.NeedsFFmpeg(r.Info)
		if !need || !strings.Contains(why, tc.want) {
			t.Errorf("%s: %v %q", tc.name, need, why)
		}
		r.Meta = nil
		p, _ = NewPlan(r)
		if tc.want == "Writing tags needs ffmpeg." {
			if need, _ := p.NeedsFFmpeg(r.Info); need || !p.Outputs[0].Direct(r.Info) {
				t.Errorf("%s without meta must stay direct", tc.name)
			}
		}
	}
}
