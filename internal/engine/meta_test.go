package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ast3rrr/vidego/internal/media"
)

func TestEscapeMeta(t *testing.T) {
	for in, want := range map[string]string{
		"plain":       "plain",
		"a=b":         `a\=b`,
		"x;y#z":       `x\;y\#z`,
		`back\slash`:  `back\\slash`,
		"two\nlines":  "two\\\nlines",
		"dos\r\nline": "dos\\\nline",
		"caf\u00e9 ✓": "caf\u00e9 ✓",
		`\=`:          `\\\=`,
	} {
		if got := escapeMeta(in); got != want {
			t.Errorf("escapeMeta(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFFMetadata(t *testing.T) {
	m := &media.Meta{Title: "A=B", Artist: "C;D", Year: "2020", Comment: "line1\nline2 #x",
		Chapters: []media.Chapter{{Start: 0, Title: "One"}, {Start: 1500 * time.Millisecond, Title: `T\w=o`}}}
	got := ffmetadata(m, 10*time.Second)
	want := ";FFMETADATA1\n" +
		"title=A\\=B\nartist=C\\;D\ndate=2020\ncomment=line1\\\nline2 \\#x\n" +
		"[CHAPTER]\nTIMEBASE=1/1000\nSTART=0\nEND=1500\ntitle=One\n" +
		"[CHAPTER]\nTIMEBASE=1/1000\nSTART=1500\nEND=10000\ntitle=T\\\\w\\=o\n"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if got := ffmetadata(&media.Meta{}, 0); got != ";FFMETADATA1\n" {
		t.Errorf("empty: %q", got)
	}
}

func metaOut(c media.Container, m media.Meta, video bool) media.Output {
	o := media.Output{Container: c, Audio: &media.Track{Format: "a", From: media.AAC, Codec: media.Copy}, Meta: &m}
	if video {
		o.Video = &media.Track{Format: "v", From: media.H264, Codec: media.Copy}
	}
	return o
}

func TestBuildArgsMeta(t *testing.T) {
	files := map[string]string{"v": "v.mp4", "a": "a.m4a"}
	full := media.Meta{Title: "T", Cover: true, Chapters: []media.Chapter{{Start: 0, Title: "c"}}}
	noCh := media.Meta{Title: "T"}
	x := extras{metaFile: "meta.txt", cover: "cover.jpg"}
	tests := []struct {
		name string
		o    media.Output
		has  []string
		not  []string
	}{
		{"mp4", metaOut(media.MP4, full, true),
			[]string{"-i v.mp4 -i a.m4a -f ffmetadata -i meta.txt -i cover.jpg -map 0:v:0 -map 1:a:0 -map 3:v:0 -map_metadata 2 -map_chapters 2",
				"-c:v:1 copy -disposition:v:1 attached_pic", "-movflags +faststart"}, []string{"-attach", "-id3v2_version"}},
		{"m4a", metaOut(media.M4A, full, false),
			[]string{"-i a.m4a -f ffmetadata -i meta.txt -i cover.jpg -map 0:a:0 -map 2:v:0 -map_metadata 1 -map_chapters 1",
				"-c:v:0 copy -disposition:v:0 attached_pic"}, nil},
		{"mp3", metaOut(media.MP3File, full, false),
			[]string{"-map 2:v:0", "-disposition:v:0 attached_pic", "-id3v2_version 3"}, nil},
		{"flac", metaOut(media.FLACF, media.Meta{Title: "T", Cover: true}, false),
			[]string{"-map 2:v:0", "-disposition:v:0 attached_pic", "-map_chapters -1"}, []string{"-id3v2_version"}},
		{"mkv attaches", metaOut(media.MKV, full, true),
			[]string{"-map_chapters 2", "-attach cover.jpg -metadata:s:t:0 mimetype=image/jpeg -metadata:s:t:0 filename=cover.jpg"},
			[]string{"-i cover.jpg", "attached_pic", "-map 3:v:0"}},
		{"webm has no cover", metaOut(media.WebM, media.Meta{Title: "T"}, true),
			[]string{"-map_metadata 2 -map_chapters -1"}, []string{"cover.jpg", "-attach", "attached_pic"}},
		{"chapters removed", metaOut(media.MP4, noCh, true),
			[]string{"-map_metadata 2 -map_chapters -1"}, []string{"cover.jpg", "attached_pic"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			args, err := buildArgs(tc.o, files, &media.Info{Formats: []media.Format{{ID: "v"}, {ID: "a"}}}, nil, "out", x)
			if err != nil {
				t.Fatal(err)
			}
			s := strings.Join(args, " ")
			for _, w := range tc.has {
				if !strings.Contains(s, w) {
					t.Errorf("missing %q in %s", w, s)
				}
			}
			for _, w := range tc.not {
				if strings.Contains(s, w) {
					t.Errorf("unexpected %q in %s", w, s)
				}
			}
		})
	}

	// No cover file (it could not be fetched): none is mapped, the rest is.
	args, _ := buildArgs(metaOut(media.MP4, full, true), files, &media.Info{Formats: []media.Format{{ID: "v"}, {ID: "a"}}}, nil, "out",
		extras{metaFile: "meta.txt"})
	if s := strings.Join(args, " "); strings.Contains(s, "attached_pic") || !strings.Contains(s, "-map_metadata 2") {
		t.Errorf("without a cover: %s", s)
	}
	// Nothing to write: the command line is the old one.
	o := metaOut(media.MP4, media.Meta{}, true)
	o.Meta = nil
	args, _ = buildArgs(o, files, &media.Info{Formats: []media.Format{{ID: "v"}, {ID: "a"}}}, nil, "out", extras{})
	if s := strings.Join(args, " "); strings.Contains(s, "map_metadata") || strings.Contains(s, "ffmetadata") {
		t.Errorf("no meta: %s", s)
	}
}

// coverServer serves the cover fixture, or fails the way the test says.
func coverServer(t *testing.T, mode string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch mode {
		case "404":
			http.NotFound(w, r)
		case "html":
			w.Write([]byte("<html>not a picture</html>"))
		case "huge":
			w.Write([]byte{0xFF, 0xD8, 0xFF})
			w.Write(make([]byte, coverMax))
		case "hang":
			select {
			case <-r.Context().Done():
			case <-time.After(10 * time.Second):
			}
		default:
			b, _ := os.ReadFile(fixtures.cover)
			w.Write(b)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func TestFetchCover(t *testing.T) {
	e := New(Options{})
	defer e.Close()
	for _, tc := range []struct {
		mode string
		ok   bool
	}{{"", true}, {"404", false}, {"html", false}, {"huge", false}} {
		if tc.mode == "" && fixtures.cover == "" {
			continue // no ffmpeg to make the picture
		}
		srv, _ := coverServer(t, tc.mode)
		dir := t.TempDir()
		p := e.fetchCover(t.Context(), []string{"", srv.URL + "/c.jpg"}, dir)
		if (p != "") != tc.ok {
			t.Errorf("%q: got %q, want ok=%v", tc.mode, p, tc.ok)
		}
		if p != "" && filepath.Dir(p) != dir {
			t.Errorf("%q: %s outside %s", tc.mode, p, dir)
		}
	}

	// The second address is tried when the first fails.
	if fixtures.cover != "" {
		bad, _ := coverServer(t, "404")
		good, _ := coverServer(t, "")
		if p := e.fetchCover(t.Context(), []string{bad.URL, good.URL}, t.TempDir()); p == "" {
			t.Error("fallback not tried")
		}
	}

	// Canceling the job stops a stalled fetch at once.
	srv, hits := coverServer(t, "hang")
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan string, 1)
	go func() { done <- e.fetchCover(ctx, []string{srv.URL}, t.TempDir()) }()
	for hits.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	cancel()
	select {
	case p := <-done:
		if p != "" {
			t.Errorf("canceled fetch gave %q", p)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("fetch did not stop")
	}

	// A server that never answers is given up on.
	e2 := New(Options{HTTP: &http.Client{Timeout: 100 * time.Millisecond}})
	defer e2.Close()
	if p := e2.fetchCover(t.Context(), []string{srv.URL}, t.TempDir()); p != "" {
		t.Errorf("hanging server gave %q", p)
	}
}

// ---- real ffmpeg ----

type probedChapter struct {
	start time.Duration
	title string
}

type probed struct {
	tags     map[string]string // of the file and its streams, keys in lower case
	chapters []probedChapter
	covers   int // pictures kept as cover art
	video    int // video streams that are not cover art
}

func probeMeta(t *testing.T, path string) probed {
	t.Helper()
	out, err := exec.Command(fixtures.ffprobe, "-v", "error", "-show_format", "-show_chapters", "-show_streams", "-of", "json", path).Output()
	if err != nil {
		t.Fatalf("ffprobe %s: %v", path, err)
	}
	var d struct {
		Format struct {
			Tags map[string]string `json:"tags"`
		} `json:"format"`
		Streams []struct {
			CodecType   string `json:"codec_type"`
			Disposition struct {
				AttachedPic int `json:"attached_pic"`
			}
			Tags map[string]string `json:"tags"`
		} `json:"streams"`
		Chapters []struct {
			StartTime string            `json:"start_time"`
			Tags      map[string]string `json:"tags"`
		} `json:"chapters"`
	}
	if err := json.Unmarshal(out, &d); err != nil {
		t.Fatal(err)
	}
	p := probed{tags: map[string]string{}}
	add := func(m map[string]string) {
		for k, v := range m {
			p.tags[strings.ToLower(k)] = v
		}
	}
	add(d.Format.Tags)
	for _, s := range d.Streams {
		switch {
		case s.Disposition.AttachedPic == 1 || s.CodecType == "attachment":
			p.covers++
		case s.CodecType == "video":
			p.video++
		}
		if s.CodecType == "audio" {
			add(s.Tags)
		}
	}
	for _, c := range d.Chapters {
		var f float64
		if _, err := fmt.Sscan(c.StartTime, &f); err != nil {
			t.Fatalf("chapter start %q", c.StartTime)
		}
		p.chapters = append(p.chapters, probedChapter{time.Duration(f * float64(time.Second)), c.Tags["title"]})
	}
	return p
}

// metaRig is a rig whose info has a VP9 format and a cover address.
func metaRig(t *testing.T, coverURL string) *rig {
	t.Helper()
	needFFmpeg(t)
	r := newRig(t, 1)
	r.p.files["w"] = fixtures.vp9
	return r
}

func metaInfo(r *rig, coverURL string) *media.Info {
	in := info(r.p)
	in.Formats = append(in.Formats, media.Format{ID: "w", Ext: "webm", VCodec: media.VP9, Width: 160, Height: 120, Bitrate: 100, Size: sizeOf(fixtures.vp9)})
	in.Cover = coverURL
	return in
}

var fullMeta = media.Meta{
	Title: "Me, the Zoo", Artist: "A=B", Album: "Al;bum #1", AlbumArtist: `Back\slash`, Genre: "Rock",
	Year: "2020", Track: "3/9", Comment: "see https://x/y?a=b\nsecond line",
	Cover: true,
	Chapters: []media.Chapter{{Start: 0, Title: "Intro"}, {Start: 500 * time.Millisecond, Title: "Mid = ; #"},
		{Start: 1200 * time.Millisecond, Title: ""}},
}

type matrixCase struct {
	c      media.Container
	mode   media.Mode
	v, a   string
	acodec media.Codec
}

var matrix = []matrixCase{
	{media.MP4, media.Muxed, "v", "a", media.Copy},
	{media.MKV, media.Muxed, "v", "a", media.Copy},
	{media.WebM, media.Muxed, "w", "o", media.Copy},
	{media.MOV, media.Muxed, "v", "a", media.Copy},
	{media.M4A, media.AudioOnly, "", "a", media.Copy},
	{media.MP3File, media.AudioOnly, "", "a", media.MP3},
	{media.OpusOgg, media.AudioOnly, "", "o", media.Copy},
	{media.OGG, media.AudioOnly, "", "o", media.Copy},
	{media.FLACF, media.AudioOnly, "", "a", media.FLAC},
	{media.WAV, media.AudioOnly, "", "a", media.PCM},
}

// TestMetaRoundTrip writes every field, chapters and a JPEG cover into each
// container with the real ffmpeg and reads them back with ffprobe. What
// each container keeps is what media.Container.MetaSupport says, so a
// change of ffmpeg that loses (or gains) something shows up here.
func TestMetaRoundTrip(t *testing.T) {
	needFFmpeg(t)
	if fixtures.cover == "" {
		t.Skip("no cover fixture")
	}
	srv, _ := coverServer(t, "")
	for _, mc := range matrix {
		t.Run(string(mc.c), func(t *testing.T) {
			r := metaRig(t, srv.URL)
			if mc.v == "w" && fixtures.vp9 == "" {
				t.Skip("this ffmpeg has no VP9 encoder")
			}
			req := r.req(mc.mode, mc.v, mc.a)
			req.Info = metaInfo(r, srv.URL)
			req.VideoContainer, req.AudioContainer, req.AudioCodec = mc.c, mc.c, mc.acodec
			m := fullMeta
			req.Meta = &m
			st, _ := r.run(req)
			if st.Phase != Done {
				t.Fatalf("status %+v", st)
			}
			got := probeMeta(t, st.Outputs[0])
			sup := mc.c.MetaSupport()
			want := fullMeta
			for _, f := range media.Fields() {
				v, has := got.tags[f.Key()]
				switch {
				case sup.Has(f) && v != want.Get(f):
					t.Errorf("%s: got %q, want %q (tags %v)", f.Label(), v, want.Get(f), got.tags)
				case !sup.Has(f) && has:
					t.Errorf("%s: %s is kept, but MetaSupport says it is not: %q", mc.c, f.Label(), v)
				}
			}
			switch {
			case sup.Chapters:
				titles := []string{"Intro", "Mid = ; #", "Chapter 3"}
				if len(got.chapters) != 3 {
					t.Fatalf("chapters %+v", got.chapters)
				}
				for i, c := range got.chapters {
					d := c.start - want.Chapters[i].Start.Truncate(max(sup.ChapterStep, 1))
					if c.title != titles[i] || d < -50*time.Millisecond || d > 50*time.Millisecond {
						t.Errorf("chapter %d: %+v", i, c)
					}
				}
			case len(got.chapters) != 0:
				t.Errorf("%s keeps chapters after all: %+v", mc.c, got.chapters)
			}
			if wantCovers := map[bool]int{true: 1, false: 0}[sup.Cover]; got.covers != wantCovers {
				t.Errorf("covers = %d, want %d", got.covers, wantCovers)
			}
			if wantV := map[bool]int{true: 1}[mc.mode.WantsVideo()]; got.video != wantV {
				t.Errorf("video streams = %d, want %d", got.video, wantV)
			}
		})
	}
}

// A cover that can't be had costs the file its picture and nothing else.
func TestMetaCoverFailureStillWrites(t *testing.T) {
	needFFmpeg(t)
	for _, mode := range []string{"404", "html"} {
		srv, hits := coverServer(t, mode)
		for _, c := range []media.Container{media.MP4, media.MKV, media.M4A} {
			r := metaRig(t, srv.URL)
			req := r.req(media.AudioOnly, "", "a")
			if c != media.M4A {
				req = r.req(media.Muxed, "v", "a")
			}
			req.Info = metaInfo(r, srv.URL)
			req.VideoContainer, req.AudioContainer = c, c
			req.Meta = &media.Meta{Title: "Still here", Cover: true}
			st, _ := r.run(req)
			if st.Phase != Done {
				t.Fatalf("%s %s: %+v", mode, c, st)
			}
			got := probeMeta(t, st.Outputs[0])
			if got.covers != 0 || got.tags["title"] != "Still here" {
				t.Errorf("%s %s: %+v", mode, c, got)
			}
			r.assertClean("Name." + c.Ext())
		}
		if hits.Load() == 0 {
			t.Error("the cover was never asked for")
		}
	}
}

// With the cover not asked for, nothing is fetched.
func TestMetaWithoutCoverFetchesNothing(t *testing.T) {
	needFFmpeg(t)
	srv, hits := coverServer(t, "")
	r := metaRig(t, srv.URL)
	req := r.req(media.AudioOnly, "", "a")
	req.Info = metaInfo(r, srv.URL)
	req.Meta = &media.Meta{Title: "x"}
	if st, _ := r.run(req); st.Phase != Done {
		t.Fatalf("%+v", st)
	}
	req.Name, req.Meta = "plain", nil
	if st, _ := r.run(req); st.Phase != Done {
		t.Fatalf("%+v", st)
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("%d fetches", n)
	}
}

// A source's own chapters and tags don't leak into a file whose are edited.
func TestMetaReplacesSourceChaptersAndTags(t *testing.T) {
	needFFmpeg(t)
	r := metaRig(t, "")
	dir := t.TempDir()
	mf := filepath.Join(dir, "m.txt")
	os.WriteFile(mf, []byte(";FFMETADATA1\ntitle=Source title\nartist=Source artist\n[CHAPTER]\nTIMEBASE=1/1000\nSTART=0\nEND=1000\ntitle=Old\n"), 0o644)
	src := filepath.Join(dir, "chap.m4a")
	if b, err := exec.Command(fixtures.ffmpeg, "-hide_banner", "-loglevel", "error", "-y", "-i", fixtures.aac, "-f", "ffmetadata", "-i", mf,
		"-map", "0:a", "-map_metadata", "1", "-map_chapters", "1", "-c", "copy", src).CombinedOutput(); err != nil {
		t.Fatal(string(b))
	}
	if g := probeMeta(t, src); len(g.chapters) != 1 || g.tags["artist"] != "Source artist" {
		t.Fatalf("fixture: %+v", g)
	}
	r.p.files["a"] = src
	req := r.req(media.AudioOnly, "", "a")
	req.Meta = &media.Meta{Title: "Mine"}
	st, _ := r.run(req)
	if st.Phase != Done {
		t.Fatalf("%+v", st)
	}
	got := probeMeta(t, st.Outputs[0])
	if len(got.chapters) != 0 || got.tags["artist"] != "" || got.tags["title"] != "Mine" {
		t.Errorf("%+v", got)
	}
}

// Writing tags is a job for ffmpeg: without it the job fails with the
// reason the UI shows.
func TestMetaNeedsFFmpeg(t *testing.T) {
	needFFmpeg(t)
	r := newRig(t, 1)
	r.e.SetFFmpeg("")
	req := r.req(media.AudioOnly, "", "a")
	req.Meta = &media.Meta{Title: "x"}
	st, _ := r.run(req)
	if st.Phase != Failed || st.Err == nil || st.Err.Error() != "Writing tags needs ffmpeg." {
		t.Fatalf("%+v", st)
	}
	r.assertClean()
}
