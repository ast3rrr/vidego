package ytdlp

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/ast3rrr/vidego/internal/media"
	"github.com/ast3rrr/vidego/internal/source"
	"github.com/ast3rrr/vidego/internal/tools"
)

const zooURL = "https://www.youtube.com/watch?v=jNQXAC9IVRw"

func loadZoo(t *testing.T) *media.Info {
	t.Helper()
	raw, err := os.ReadFile("testdata/me-at-the-zoo.json")
	if err != nil {
		t.Fatal(err)
	}
	in, err := parseInfo(raw)
	if err != nil {
		t.Fatal(err)
	}
	return in
}

func TestParseInfo(t *testing.T) {
	in := loadZoo(t)
	if in.Title != "Me at the zoo" || in.Duration != 19*time.Second || in.ID != "jNQXAC9IVRw" || in.Source != "youtube" {
		t.Fatalf("basics: %+v", in.Title)
	}
	if in.Uploader != "jawed" || in.URL != zooURL {
		t.Errorf("uploader/url: %q %q", in.Uploader, in.URL)
	}
	for _, f := range in.Formats {
		if f.Ext == "mhtml" || (!f.HasVideo() && !f.HasAudio()) {
			t.Errorf("format %s should be skipped", f.ID)
		}
	}
	f, ok := in.Format("140")
	if !ok || f.ACodec != media.AAC || f.HasVideo() || f.Ext != "m4a" || f.Size != 309288 || f.Approx {
		t.Errorf("140: %+v", f)
	}
	f, ok = in.Format("18")
	if !ok || !f.HasVideo() || !f.HasAudio() || f.VCodec != media.H264 || f.Size != 635110 || !f.Approx {
		t.Errorf("18: %+v", f)
	}
	if f, _ := in.Format("395"); f.VCodec != media.AV1 || f.HDR {
		t.Errorf("395: %+v", f)
	}
	if !strings.HasSuffix(strings.SplitN(in.Thumbnail, "?", 2)[0], ".jpg") {
		t.Errorf("thumbnail %q", in.Thumbnail)
	}
	if len(in.Raw) == 0 {
		t.Error("Raw empty")
	}
}

func TestParseInfoZooChapters(t *testing.T) {
	in := loadZoo(t)
	want := []media.Chapter{{Start: 0, Title: "Intro"}, {Start: 5 * time.Second, Title: "The cool thing"}, {Start: 17 * time.Second, Title: "End"}}
	if !reflect.DeepEqual(in.Chapters, want) {
		t.Errorf("chapters %+v", in.Chapters)
	}
	if in.UploadDate != "20050424" || in.ReleaseYear != 0 || in.Artist != "" || in.Track != "" {
		t.Errorf("tags: %q %d %q %q", in.UploadDate, in.ReleaseYear, in.Artist, in.Track)
	}
	// Of the JPEGs yt-dlp lists, the one it ranks best.
	if in.Cover != "https://i.ytimg.com/vi/jNQXAC9IVRw/maxresdefault.jpg" {
		t.Errorf("cover %q", in.Cover)
	}
	d := media.DefaultMeta(in)
	if d.Title != "Me at the zoo" || d.Artist != "jawed" || d.Year != "2005" || d.Comment != zooURL || !d.Cover || len(d.Chapters) != 3 {
		t.Errorf("defaults %+v", d)
	}
}

func TestParseInfoMusicTags(t *testing.T) {
	raw, err := os.ReadFile("testdata/music-track.json")
	if err != nil {
		t.Fatal(err)
	}
	in, err := parseInfo(raw)
	if err != nil {
		t.Fatal(err)
	}
	if in.Artist != "Band" || in.Album != "The Record" || in.Track != "Song" || in.Genre != "Rock" || in.ReleaseYear != 2019 || in.UploadDate != "20200105" {
		t.Errorf("%+v", in)
	}
	want := []media.Chapter{{Start: 0, Title: "Verse"}, {Start: 100500 * time.Millisecond, Title: "Chorus"}}
	if !reflect.DeepEqual(in.Chapters, want) {
		t.Errorf("chapters %+v", in.Chapters)
	}
	if in.Cover != "https://i.ytimg.com/vi/abcdefghijk/maxresdefault.jpg" {
		t.Errorf("cover %q", in.Cover)
	}
	if !strings.HasSuffix(strings.SplitN(in.Thumbnail, "?", 2)[0], "hqdefault.jpg") {
		t.Errorf("thumbnail %q", in.Thumbnail)
	}
	d := media.DefaultMeta(in)
	if d.Title != "Song" || d.Artist != "Band" || d.Album != "The Record" || d.Genre != "Rock" || d.Year != "2019" ||
		d.Comment != "https://music.youtube.com/watch?v=abcdefghijk" {
		t.Errorf("defaults %+v", d)
	}
}

func TestParseInfoCoverFallsBackToThumbnail(t *testing.T) {
	in, err := parseInfo([]byte(`{"id":"abcdefghijk","upload_date":"bad","thumbnails":[{"url":"https://x/a.webp","preference":0}],"formats":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	if in.Cover != "https://i.ytimg.com/vi/abcdefghijk/hqdefault.jpg" || in.UploadDate != "" || len(in.Chapters) != 0 {
		t.Errorf("%+v", in)
	}
}

func TestParseInfoErrors(t *testing.T) {
	for _, s := range []string{"", "{", "{}"} {
		if _, err := parseInfo([]byte(s)); err == nil {
			t.Errorf("%q: want error", s)
		}
	}
}

func TestParseInfoSkipsDRMAndFallbacks(t *testing.T) {
	in, err := parseInfo([]byte(`{"id":"abcdefghijk","channel":"Chan","thumbnails":[],"formats":[
	 {"format_id":"1","ext":"mp4","vcodec":"avc1.4d","acodec":"none","has_drm":true},
	 {"format_id":"2","ext":"webm","vcodec":"none","acodec":"opus","abr":64,"filesize_approx":10,"dynamic_range":"HDR10"},
	 {"format_id":"3","ext":"mhtml","vcodec":"none","acodec":"none"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(in.Formats) != 1 || in.Formats[0].ID != "2" {
		t.Fatalf("formats: %+v", in.Formats)
	}
	f := in.Formats[0]
	if f.Bitrate != 64 || !f.Approx || f.Size != 10 || !f.HDR {
		t.Errorf("%+v", f)
	}
	if in.Uploader != "Chan" || in.Thumbnail != "https://i.ytimg.com/vi/abcdefghijk/hqdefault.jpg" {
		t.Errorf("%q %q", in.Uploader, in.Thumbnail)
	}
}

func TestPickLabels(t *testing.T) {
	in := loadZoo(t)
	if len(media.VideoChoices(in)) == 0 || len(media.AudioChoices(in)) == 0 {
		t.Fatal("no choices")
	}
	d := media.Defaults(in)
	if d.Video == "" || d.Audio == "" {
		t.Fatalf("defaults: %+v", d)
	}
	if _, err := media.NewPlan(withDir(d, t.TempDir())); err != nil {
		t.Errorf("default plan: %v", err)
	}
	as := media.AudioChoices(in)
	for i := 1; i < len(as); i++ {
		if as[i].Bitrate > as[i-1].Bitrate {
			t.Errorf("audio not sorted")
		}
	}
	vs := media.VideoChoices(in)
	for i := 1; i < len(vs); i++ {
		if vs[i].Height > vs[i-1].Height {
			t.Errorf("video not sorted")
		}
	}
}

func withDir(r media.Request, dir string) media.Request { r.Dir = dir; return r }

func TestParseProgress(t *testing.T) {
	tests := []struct {
		line string
		want source.Progress
		ok   bool
	}{
		{"vidego-progress 1024 2048 NA 512.5", source.Progress{Done: 1024, Total: 2048, Speed: 512.5}, true},
		{"vidego-progress 1024 NA 4096 None", source.Progress{Done: 1024, Total: 4096, Speed: 0}, true},
		{"vidego-progress 100.0 None None 1e3", source.Progress{Done: 100, Total: 0, Speed: 1000}, true},
		{"vidego-progress NA NA NA NA", source.Progress{}, false},
		{"vidego-progress 5 10 20 3", source.Progress{Done: 5, Total: 10, Speed: 3}, true},
		{"vidego-progress 5", source.Progress{Done: 5, Total: 0, Speed: 0}, true},
		{"vidego-progress", source.Progress{}, false},
		{"[download] 10%", source.Progress{}, false},
		{"/tmp/x/stream.m4a", source.Progress{}, false},
		{"vidego-progress abc 1 2 3", source.Progress{}, false},
	}
	for _, tt := range tests {
		got, ok := parseProgress(tt.line)
		if ok != tt.ok || (ok && got != tt.want) {
			t.Errorf("%q: got %+v %v, want %+v %v", tt.line, got, ok, tt.want, tt.ok)
		}
	}
}

func TestMatch(t *testing.T) {
	p := New(Options{Bin: "yt-dlp"})
	tests := map[string]bool{
		"https://www.youtube.com/watch?v=jNQXAC9IVRw":              true,
		"http://youtube.com/watch?v=jNQXAC9IVRw&t=3s":              true,
		"https://m.youtube.com/watch?v=jNQXAC9IVRw":                true,
		"https://music.youtube.com/watch?v=jNQXAC9IVRw&list=RDx":   true,
		"https://www.youtube.com/watch?v=jNQXAC9IVRw&list=PLabc":   true,
		"https://youtu.be/jNQXAC9IVRw":                             true,
		"https://youtu.be/jNQXAC9IVRw?si=abc":                      true,
		"https://www.youtube.com/shorts/jNQXAC9IVRw":               true,
		"https://www.youtube.com/live/jNQXAC9IVRw?feature=share":   true,
		"https://www.youtube.com/embed/jNQXAC9IVRw":                true,
		"https://www.youtube-nocookie.com/embed/jNQXAC9IVRw":       true,
		"  https://youtu.be/jNQXAC9IVRw  ":                         true,
		"https://www.youtube.com/playlist?list=PLabc":              false,
		"https://www.youtube.com/@jawed":                           false,
		"https://www.youtube.com/channel/UC4QobU6STFB0P71PMvOGN5A": false,
		"https://www.youtube.com/watch":                            false,
		"https://www.youtube.com/watch?v=short":                    false,
		"https://youtu.be/":                                        false,
		"https://example.com/watch?v=jNQXAC9IVRw":                  false,
		"https://notyoutube.com/watch?v=jNQXAC9IVRw":               false,
		"https://youtube.com.evil.com/watch?v=jNQXAC9IVRw":         false,
		"ftp://www.youtube.com/watch?v=jNQXAC9IVRw":                false,
		"jNQXAC9IVRw": false,
		"":            false,
		"::::":        false,
	}
	for u, want := range tests {
		if got := p.Match(u); got != want {
			t.Errorf("Match(%q) = %v, want %v", u, got, want)
		}
	}
	if p.Name() != "youtube" {
		t.Error("name")
	}
}

func TestLastError(t *testing.T) {
	tests := map[string]string{
		"WARNING: x\nERROR: [youtube] abcdefghijk: Video unavailable\n":                        "Video unavailable",
		"ERROR: [youtube] abcdefghijk: Private video. Sign in if you've been granted access\n": "Private video. Sign in if you've been granted access",
		"ERROR: Unsupported URL: https://x\n":                                                  "Unsupported URL: https://x",
		"nothing":                                                                              "",
	}
	for in, want := range tests {
		if got := lastError([]byte(in)); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}

// ---- integration (VIDEGO_NET=1) ----

// netOptions skips unless VIDEGO_NET is set, then returns options that run the
// bundled yt-dlp (the system's when resources/ has none). js "" means no
// runtime; "quickjs" runs the bundled QuickJS as the only runtime.
func netOptions(t *testing.T, js string) Options {
	t.Helper()
	if os.Getenv("VIDEGO_NET") == "" {
		t.Skip("set VIDEGO_NET=1 to run network tests")
	}
	y, err := tools.FindYTDLP("")
	if err != nil {
		t.Skip(err)
	}
	t.Logf("yt-dlp %s (managed %v) %s", y.Version, y.Managed, y.Path)
	o := Options{Bin: y.Path, BinArgs: y.Args}
	if js == "quickjs" {
		q := os.Getenv("VIDEGO_QJS")
		if q == "" {
			t.Skip("set VIDEGO_QJS to a qjs binary (the e2e package installs one)")
		}
		o.QuickJS, o.JS, o.JSPath = q, "quickjs", q
	}
	return o
}

func TestIntegrationProbeFetch(t *testing.T) {
	p := New(netOptions(t, ""))
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	info, err := p.Probe(ctx, zooURL)
	if err != nil {
		t.Fatal(err)
	}
	if info.Title != "Me at the zoo" || len(info.Raw) == 0 {
		t.Fatalf("info: %q", info.Title)
	}
	var best media.Format
	for _, f := range media.AudioChoices(info) {
		if best.ID == "" || (f.Size > 0 && f.Size < best.Size) {
			best = f
		}
	}
	dir := t.TempDir()
	var calls int
	var last source.Progress
	path, err := p.Fetch(ctx, info, best.ID, dir, func(pr source.Progress) { calls++; last = pr })
	if err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(path)
	if err != nil || st.Size() == 0 {
		t.Fatalf("file: %v %v", st, err)
	}
	if calls == 0 {
		t.Error("no progress reported")
	}
	t.Logf("%s %d bytes, %d progress calls, last %+v", path, st.Size(), calls, last)
}

func TestIntegrationProbeError(t *testing.T) {
	p := New(netOptions(t, ""))
	_, err := p.Probe(context.Background(), "https://www.youtube.com/watch?v=aaaaaaaaaaa")
	if err == nil || strings.Contains(err.Error(), "ERROR:") {
		t.Fatalf("err = %v", err)
	}
	t.Log(err)
}

func TestIntegrationCancel(t *testing.T) {
	p := New(netOptions(t, ""))
	ctx := context.Background()
	info, err := p.Probe(ctx, zooURL)
	if err != nil {
		t.Fatal(err)
	}
	// An HLS format: many fragments, and yt-dlp may spawn helpers.
	id := "604"
	cctx, cancel := context.WithCancel(ctx)
	started := make(chan struct{}, 1)
	go func() { <-started; cancel() }()
	t0 := time.Now()
	_, err = p.Fetch(cctx, info, id, t.TempDir(), func(source.Progress) {
		select {
		case started <- struct{}{}:
		default:
		}
	})
	if !errors.Is(err, context.Canceled) {
		// the download may finish before cancel on a fast link
		t.Logf("err = %v after %v", err, time.Since(t0))
		if err == nil {
			t.Skip("download finished before cancel")
		}
		t.Fatal("want context.Canceled")
	}
	time.Sleep(200 * time.Millisecond)
	if out, _ := exec.Command("pgrep", "-f", "load-info-json").Output(); len(out) > 0 {
		t.Errorf("yt-dlp still running: %s", out)
	}
}

func TestIntegrationQuickJS(t *testing.T) {
	p := New(netOptions(t, "quickjs"))
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	info, err := p.Probe(ctx, zooURL)
	if err != nil {
		t.Fatal(err)
	}
	if !hasVideo(info) || p.JS() != "quickjs" {
		t.Fatalf("video %v, runtime %q", hasVideo(info), p.JS())
	}
}

// TestIntegrationFallback forces the fallback: with no runtime, a probe
// whose result is rejected is retried with the bundled QuickJS.
func TestIntegrationFallback(t *testing.T) {
	o := netOptions(t, "")
	if o.QuickJS == "" {
		t.Skip("set VIDEGO_QJS")
	}
	p := New(o)
	p.opts.Bin = fakeNoVideo(t, o.Bin)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	info, err := p.Probe(ctx, zooURL)
	if err != nil {
		t.Fatal(err)
	}
	if p.JS() != "quickjs" || !hasVideo(info) {
		t.Fatalf("runtime %q, video %v", p.JS(), hasVideo(info))
	}
}

// fakeNoVideo wraps yt-dlp in a script that drops the formats of a run
// without --js-runtimes quickjs, as YouTube may do.
func fakeNoVideo(t *testing.T, real string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell script")
	}
	script := filepath.Join(t.TempDir(), "yt-dlp")
	body := "#!/bin/sh\ncase \"$*\" in *quickjs:*) exec '" + real + "' \"$@\";; esac\necho '{\"id\":\"jNQXAC9IVRw\",\"title\":\"x\",\"formats\":[]}'\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return script
}

func TestJSArgs(t *testing.T) {
	tests := []struct {
		m    jsMode
		want string
	}{
		{jsMode{}, "--no-js-runtimes"},
		{jsMode{"deno", ""}, "--no-js-runtimes"},
		{jsMode{"deno", "/x/deno"}, "--js-runtimes deno:/x/deno"},
		{jsMode{"node", "/x/node"}, "--no-js-runtimes --js-runtimes node:/x/node"},
		{jsMode{"bun", "/x/bun"}, "--no-js-runtimes --js-runtimes bun:/x/bun"},
		{jsMode{"quickjs", "/a b/qjs"}, "--no-js-runtimes --js-runtimes quickjs:/a b/qjs"},
	}
	for _, tt := range tests {
		if got := strings.Join(jsArgs(tt.m), " "); got != tt.want {
			t.Errorf("%+v: %q, want %q", tt.m, got, tt.want)
		}
	}
	args := probeArgs(jsMode{"node", "/n"}, "https://u")
	if strings.Join(args, " ") != "--ignore-config -J --no-playlist --no-warnings --no-js-runtimes --js-runtimes node:/n https://u" {
		t.Errorf("probe args %q", args)
	}
	f := strings.Join(fetchArgs(jsMode{"deno", "/d"}, "i.json", "140", "o.%(ext)s"), " ")
	for _, want := range []string{"--load-info-json i.json", "--js-runtimes deno:/d", "-f 140", "-o o.%(ext)s"} {
		if !strings.Contains(f, want) {
			t.Errorf("fetch args %q lack %q", f, want)
		}
	}
}

// fakeYTDLP writes a yt-dlp that records its arguments in log and answers
// with the zoo video (with formats only when ok(args) holds, via the
// "quickjs" word) or fails.
func fakeYTDLP(t *testing.T, log string, mode string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell script")
	}
	zoo, _ := filepath.Abs("testdata/me-at-the-zoo.json")
	var body string
	switch mode {
	case "fail": // fails without quickjs, works with
		body = `case "$*" in *quickjs:*) cat '` + zoo + `';; *) echo "ERROR: [youtube] x: boom" >&2; exit 1;; esac`
	case "alwaysfail":
		body = `echo "ERROR: [youtube] x: Video unavailable" >&2; exit 1`
	default:
		body = `cat '` + zoo + `'`
	}
	script := filepath.Join(t.TempDir(), "yt-dlp")
	text := "#!/bin/sh\necho \"$*\" >> '" + log + "'\n" + body + "\n"
	if err := os.WriteFile(script, []byte(text), 0o755); err != nil {
		t.Fatal(err)
	}
	return script
}

func TestProbeFallback(t *testing.T) {
	log := filepath.Join(t.TempDir(), "log")
	o := Options{Bin: fakeYTDLP(t, log, "fail"), QuickJS: "/q/qjs"}
	p := New(o)
	info, err := p.Probe(context.Background(), zooURL)
	if err != nil {
		t.Fatal(err)
	}
	if p.JS() != "quickjs" || p.modes[info].name != "quickjs" {
		t.Fatalf("runtime %q, info mode %+v", p.JS(), p.modes[info])
	}
	// The next probe goes straight to quickjs.
	if _, err := p.Probe(context.Background(), zooURL); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(log)
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 3 || strings.Contains(lines[0], "quickjs") || !strings.Contains(lines[1], "--js-runtimes quickjs:/q/qjs") || !strings.Contains(lines[2], "quickjs") {
		t.Errorf("calls:\n%s", b)
	}
}

func TestProbeNoFallbackWithRuntime(t *testing.T) {
	log := filepath.Join(t.TempDir(), "log")
	p := New(Options{Bin: fakeYTDLP(t, log, "fail"), JS: "node", JSPath: "/n/node", QuickJS: "/q/qjs"})
	if _, err := p.Probe(context.Background(), zooURL); err == nil || err.Error() != "boom" {
		t.Fatalf("err = %v", err)
	}
	if b, _ := os.ReadFile(log); strings.Count(string(b), "\n") != 1 || p.JS() != "node" {
		t.Errorf("calls %q, runtime %q", b, p.JS())
	}
}

func TestProbeFallbackFailsToo(t *testing.T) {
	log := filepath.Join(t.TempDir(), "log")
	p := New(Options{Bin: fakeYTDLP(t, log, "alwaysfail"), QuickJS: "/q/qjs"})
	_, err := p.Probe(context.Background(), zooURL)
	if err == nil || err.Error() != "Video unavailable" {
		t.Fatalf("err = %v", err)
	}
	if p.JS() != "" {
		t.Errorf("quickjs must not stick after a failed retry: %q", p.JS())
	}
}

func TestSetBin(t *testing.T) {
	p := New(Options{Bin: "a"})
	p.SetBin("b")
	if p.opts.Bin != "b" {
		t.Fatal("SetBin")
	}
}

// A zipapp runs as "<python> <zipapp> args": BinArgs sit between.
func TestBinArgs(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "log")
	fake := filepath.Join(dir, "python")
	text := "#!/bin/sh\necho \"$*\" >> '" + log + "'\ncat '" + filepath.Join("testdata", "me-at-the-zoo.json") + "'\n"
	if err := os.WriteFile(fake, []byte(text), 0o755); err != nil {
		t.Fatal(err)
	}
	p := New(Options{Bin: fake, BinArgs: []string{"/x/yt-dlp"}})
	if _, err := p.Probe(context.Background(), zooURL); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(log)
	if !strings.HasPrefix(string(b), "/x/yt-dlp --ignore-config -J") {
		t.Fatalf("argv = %q", b)
	}
	p.SetBin("b")
	if p.argv()[0] != "b" || len(p.argv()) != 1 {
		t.Fatal("SetBin keeps the old args")
	}
}
