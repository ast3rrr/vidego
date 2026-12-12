package main

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/ast3rrr/vidego/internal/engine"
	"github.com/ast3rrr/vidego/internal/media"
	"github.com/ast3rrr/vidego/internal/source"
)

type fakeProvider struct{}

func (fakeProvider) Name() string                                       { return "fake" }
func (fakeProvider) Match(string) bool                                  { return true }
func (fakeProvider) Probe(context.Context, string) (*media.Info, error) { return nil, nil }
func (fakeProvider) Fetch(context.Context, *media.Info, string, string, func(source.Progress)) (string, error) {
	return "", nil
}

type fakeJob struct {
	id       int
	canceled chan struct{}
}

func (j *fakeJob) Cancel() { close(j.canceled) }
func (j *fakeJob) ID() int { return j.id }

type fakeBackend struct {
	missing []string
	info    *media.Info
	err     error
	probed  []string
	block   chan struct{} // when set, Probe waits for it (or for its ctx)

	hints     []installHint // nil: one Homebrew hint
	noInstall bool          // CanInstall reports nothing
	canFFmpeg bool          // CanInstall reports ffmpeg
	hintCalls []bool
	installFn func(ctx context.Context, ffmpeg bool, progress func(setupProgress)) error
	installs  []bool // the ffmpeg argument of each Install
	probeCtx  context.Context
	submitted []media.Request
	update    func(engine.Status)
	updates   []func(engine.Status) // one per submitted job
	q         chan func()           // updates for the main (test) goroutine
	job       *fakeJob
	mu        sync.Mutex
	started   chan struct{} // gets a value as each Probe starts
}

func (f *fakeBackend) Hints(ffmpeg bool) []installHint {
	f.hintCalls = append(f.hintCalls, ffmpeg)
	if f.hints != nil {
		return f.hints
	}
	return []installHint{{Manager: "Homebrew", Command: "brew install yt-dlp ffmpeg", Note: "Needs Homebrew."}}
}
func (f *fakeBackend) CanInstall() (bool, bool) { return !f.noInstall, f.canFFmpeg && !f.noInstall }
func (f *fakeBackend) Install(ctx context.Context, ffmpeg bool, progress func(setupProgress)) error {
	f.installs = append(f.installs, ffmpeg)
	if f.installFn != nil {
		return f.installFn(ctx, ffmpeg, progress)
	}
	progress(setupProgress{Step: "Downloading yt-dlp", Done: 5, Total: 10})
	var left []string
	for _, m := range f.missing {
		if m == "ffmpeg" && !ffmpeg {
			left = append(left, m)
		}
	}
	f.missing = left
	return nil
}

func (f *fakeBackend) Check() toolset {
	ts := toolset{YTDLP: true, YTDLPVersion: "2026.12.06", FFmpeg: true}
	for _, m := range f.missing {
		switch m {
		case "yt-dlp":
			ts.YTDLP = false
		case "ffmpeg":
			ts.FFmpeg = false
		}
	}
	return ts
}
func (f *fakeBackend) Probe(ctx context.Context, url string) (source.Provider, *media.Info, error) {
	f.mu.Lock()
	f.probed = append(f.probed, url)
	f.probeCtx = ctx
	f.mu.Unlock()
	if f.started != nil {
		f.started <- struct{}{}
	}
	if f.block != nil {
		select {
		case <-f.block:
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		}
	}
	if f.err != nil {
		return nil, nil, f.err
	}
	return fakeProvider{}, f.info, nil
}
func (f *fakeBackend) Submit(p source.Provider, req media.Request, update func(engine.Status)) (jobHandle, error) {
	f.submitted = append(f.submitted, req)
	f.update = update
	f.updates = append(f.updates, update)
	f.job = &fakeJob{id: len(f.submitted), canceled: make(chan struct{})}
	return f.job, nil
}

func testInfo() *media.Info {
	h264 := func(id string, h int, fps float64, size int64) media.Format {
		return media.Format{ID: id, Ext: "mp4", VCodec: media.H264, RawVCodec: "avc1.640028", Width: h * 16 / 9, Height: h, FPS: fps, Bitrate: float64(size) / 5000, Size: size}
	}
	vp9 := func(id string, h int, fps float64, size int64) media.Format {
		return media.Format{ID: id, Ext: "webm", VCodec: media.VP9, RawVCodec: "vp09.00.40.08", Width: h * 16 / 9, Height: h, FPS: fps, Bitrate: float64(size) / 5000, Size: size}
	}
	av1 := func(id string, h int, fps float64, size int64) media.Format {
		return media.Format{ID: id, Ext: "mp4", VCodec: media.AV1, RawVCodec: "av01.0.12M.08", Width: h * 16 / 9, Height: h, FPS: fps, Bitrate: float64(size) / 5000, Size: size}
	}
	return &media.Info{
		Source: "youtube", ID: "abc", URL: "https://youtu.be/abc",
		Title: "Me at the zoo", Uploader: "jawed", Duration: 19 * time.Second,
		Thumbnail: "https://example.invalid/thumb.jpg",
		Formats: []media.Format{
			av1("401", 2160, 60, 41e6), vp9("315", 2160, 60, 38e6),
			vp9("308", 1440, 60, 30e6),
			h264("299", 1080, 60, 40e6), vp9("303", 1080, 60, 30e6), av1("399", 1080, 60, 24e6),
			h264("137", 1080, 30, 28e6),
			h264("136", 720, 30, 15e6), vp9("247", 720, 30, 9e6),
			h264("134", 360, 30, 5e6), vp9("243", 360, 30, 4e6),
			{ID: "18", Ext: "mp4", VCodec: media.H264, ACodec: media.AAC, RawVCodec: "avc1.42001E", RawACodec: "mp4a.40.2", Width: 640, Height: 360, FPS: 30, Bitrate: 700, Size: 12e6},
			{ID: "140", Ext: "m4a", ACodec: media.AAC, RawACodec: "mp4a.40.2", Bitrate: 129, Size: 3.1e6},
			{ID: "251", Ext: "webm", ACodec: media.Opus, RawACodec: "opus", Bitrate: 160, Size: 3.4e6},
		},
	}
}

// noProgressive is testInfo without the 360p format that has sound.
func noProgressive() *media.Info {
	in := testInfo()
	for i, f := range in.Formats {
		if f.ID == "18" {
			in.Formats = append(in.Formats[:i], in.Formats[i+1:]...)
			break
		}
	}
	return in
}

// newTest makes an app on a fake backend whose updates run at once.
func newTest(t *testing.T, fb *fakeBackend) (*app, *ui.Tester) {
	t.Helper()
	if fb.info == nil {
		fb.info = testInfo()
	}
	fb.q = make(chan func(), 64)
	a := newApp(fb, appOptions{Dir: "/tmp/dl"})
	a.update = func(f func()) { fb.q <- f }
	a.reveal = func(string) {}
	return a, ui.NewTester(a.view, 1040, 700)
}

// fetch types a URL and presses Enter. The probe runs in a goroutine, so wait
// for it.
func fetch(t *testing.T, a *app, tt *ui.Tester) {
	t.Helper()
	if err := tt.Click("Video link"); err != nil {
		t.Fatal(err)
	}
	tt.Type("https://youtu.be/abc")
	tt.Key(0, ui.KeyEnter)
	select {
	case f := <-a.be.(*fakeBackend).q:
		f()
	case <-time.After(2 * time.Second):
		t.Fatal("probe did not finish")
	}
	a.be.(*fakeBackend).flush(tt)
	tt.Advance(time.Second)
}

// flush runs the queued main-thread updates, then draws.
func (f *fakeBackend) flush(tt *ui.Tester) {
	for {
		select {
		case fn := <-f.q:
			fn()
		default:
			tt.Frame()
			return
		}
	}
}

// scrollDown brings the end of the choices into view.
func scrollDown(tt *ui.Tester) {
	tt.Scroll(400, 300, 0, 2000)
	tt.Frame()
}

func disabled(tt *ui.Tester, name string) bool {
	acc, ok := tt.Access(name)
	return ok && acc.Disabled
}

func TestFetchShowsTitle(t *testing.T) {
	fb := &fakeBackend{}
	a, tt := newTest(t, fb)
	if !tt.HasText("Paste a link to get started") || !tt.HasText("yt-dlp 2026.12.06") || tt.HasText("Downloads") {
		t.Fatalf("empty state: %q", tt.Texts())
	}
	fetch(t, a, tt)
	if !tt.HasText("Me at the zoo") || !tt.HasText("jawed · 0:19 · youtube") {
		t.Fatalf("texts %q", tt.Texts())
	}
	if len(fb.probed) != 1 || fb.probed[0] != "https://youtu.be/abc" {
		t.Errorf("probed %q", fb.probed)
	}
	if !tt.HasText(".mp4") || a.outNames != "Me at the zoo.mp4" {
		t.Errorf("no extension shown: %q (%s)", tt.Texts(), a.outNames)
	}
	if tt.HasText("Paste a link to get started") {
		t.Errorf("empty state still shown")
	}
	for _, s := range []string{"Best video", "2160p60", "Best audio", "160 kbps", "Size", "Video + Audio", "Separate files", "Video only", "Audio only",
		"Video quality", "Audio quality", "Output", "Video codec", "Audio codec", "Download"} {
		if !tt.HasText(s) {
			t.Errorf("missing %q", s)
		}
	}
	if a.gsel < 0 || a.groups[a.gsel].label != "2160p60" {
		t.Errorf("default group %d", a.gsel)
	}
}

func TestFetchError(t *testing.T) {
	fb := &fakeBackend{err: source.ErrUnsupported}
	a, tt := newTest(t, fb)
	fetch(t, a, tt)
	if !tt.HasText(source.ErrUnsupported.Error()) {
		t.Errorf("texts %q", tt.Texts())
	}
}

func TestAudioOnlyHidesVideoParts(t *testing.T) {
	a, tt := newTest(t, &fakeBackend{})
	fetch(t, a, tt)
	if !tt.HasText("Video quality") || !tt.HasText("Video codec") {
		t.Fatalf("video parts missing: %q", tt.Texts())
	}
	if err := tt.Click("Audio only"); err != nil {
		t.Fatal(err)
	}
	if tt.HasText("Video quality") || tt.HasText("Video codec") {
		t.Errorf("video parts still shown: %q", tt.Texts())
	}
	if !tt.HasText("Audio quality") || !tt.HasText("Container") || !tt.HasText(".m4a") {
		t.Errorf("audio controls missing: %q", tt.Texts())
	}
}

func TestQualityAndCodecChips(t *testing.T) {
	a, tt := newTest(t, &fakeBackend{})
	fetch(t, a, tt)
	// 1080p60 has three codecs, shown as a second row.
	if err := tt.Click("1080p60"); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"H.264 · 40.0 MB", "VP9 · 30.0 MB", "AV1 · 24.0 MB"} {
		if !tt.HasText(s) {
			t.Errorf("missing codec chip %q: %q", s, tt.Texts())
		}
	}
	if err := tt.Click("VP9 · 30.0 MB"); err != nil {
		t.Fatal(err)
	}
	if a.f.video != "303" || a.cur.Video != "303" {
		t.Errorf("video %q", a.f.video)
	}
	// Another resolution keeps the codec when it has it.
	if err := tt.Click("720p"); err != nil {
		t.Fatal(err)
	}
	if a.f.video != "247" {
		t.Errorf("720p took %q, want the VP9 format", a.f.video)
	}
	if a.sizeText != "≈12.1 MB" || !tt.HasText("≈12.1 MB") {
		t.Errorf("size %q", a.sizeText)
	}
}

func TestMovWithVP9ShowsError(t *testing.T) {
	a, tt := newTest(t, &fakeBackend{})
	fetch(t, a, tt)
	a.f.video = "303"
	a.f.vcont = media.MOV
	a.revalidate(false)
	tt.Frame()
	if !strings.Contains(a.planErr, "can't hold VP9") {
		t.Fatalf("planErr %q", a.planErr)
	}
	if !tt.HasText(a.planErr) {
		t.Errorf("error not shown: %q", tt.Texts())
	}
	if !disabled(tt, "Download") {
		t.Errorf("Download should be disabled")
	}
}

func TestSelectByClick(t *testing.T) {
	a, tt := newTest(t, &fakeBackend{})
	fetch(t, a, tt)
	scrollDown(tt)
	if err := tt.Click(media.MP4.Label()); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click(media.MKV.Label()); err != nil {
		t.Fatal(err)
	}
	if a.cur.VideoContainer != media.MKV || !tt.HasText(".mkv") {
		t.Errorf("container %q, texts %q", a.cur.VideoContainer, tt.Texts())
	}
}

func TestDownloadProgressAndCancel(t *testing.T) {
	fb := &fakeBackend{}
	a, tt := newTest(t, fb)
	fetch(t, a, tt)
	if err := tt.Click("Download"); err != nil {
		t.Fatal(err)
	}
	if len(fb.submitted) != 1 {
		t.Fatalf("submitted %d", len(fb.submitted))
	}
	tt.Advance(time.Second) // the panel slides in
	r := fb.submitted[0]
	if r.Mode != media.Muxed || r.Video != "401" || r.Audio != "140" ||
		r.VideoContainer != media.MP4 || r.AudioContainer != "" ||
		r.VideoCodec != media.Copy || r.AudioCodec != media.Copy ||
		r.Dir != "/tmp/dl" || r.Name != "Me at the zoo" || r.Info != a.info {
		t.Errorf("request %+v", r)
	}
	if a.jobs[0].thumb != a.info.Thumbnail {
		t.Errorf("job has no thumbnail")
	}

	fb.update(engine.Status{Phase: engine.Downloading, Fraction: 0.25, Done: 12_300_000, Total: 45_100_000, Speed: 3_400_000})
	fb.flush(tt)
	tt.Frame()
	if !tt.HasText("12.3 / 45.1 MB · 3.4 MB/s") {
		t.Errorf("progress not shown: %q", tt.Texts())
	}
	fb.update(engine.Status{Phase: engine.Processing, Fraction: -1})
	fb.flush(tt)
	if !tt.HasText("Processing…") {
		t.Errorf("texts %q", tt.Texts())
	}

	if err := tt.Click("Cancel"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-fb.job.canceled:
	case <-time.After(time.Second):
		t.Fatal("Cancel not called")
	}
}

func TestDoneShowsReveal(t *testing.T) {
	fb := &fakeBackend{}
	a, tt := newTest(t, fb)
	var revealed string
	a.reveal = func(p string) { revealed = p }
	fetch(t, a, tt)
	if err := tt.Click("Download"); err != nil {
		t.Fatal(err)
	}
	fb.update(engine.Status{Phase: engine.Done, Fraction: 1, Outputs: []string{"/tmp/dl/Me at the zoo (1).mp4"}})
	fb.flush(tt)
	tt.Advance(time.Second)
	if !tt.HasText("Done") || !tt.HasText("Me at the zoo (1).mp4") || tt.HasText("Cancel") {
		t.Fatalf("texts %q", tt.Texts())
	}
	if _, ok := tt.Access(revealLabel); !ok {
		t.Fatalf("no %q button", revealLabel)
	}
	if err := tt.Click(revealLabel); err != nil {
		t.Fatal(err)
	}
	if revealed != "/tmp/dl/Me at the zoo (1).mp4" {
		t.Errorf("revealed %q", revealed)
	}
	if err := tt.Click("Remove"); err != nil {
		t.Fatal(err)
	}
	if len(a.jobs) != 0 {
		t.Errorf("job not removed")
	}
}

func TestFailedShowsError(t *testing.T) {
	fb := &fakeBackend{}
	a, tt := newTest(t, fb)
	fetch(t, a, tt)
	tt.Click("Download")
	fb.update(engine.Status{Phase: engine.Failed, Err: errors.New("Disk is full.")})
	fb.flush(tt)
	tt.Frame()
	if !tt.HasText("Failed") || !tt.HasText("Disk is full.") {
		t.Errorf("texts %q", tt.Texts())
	}
}

func TestFFmpegChipsInTopBar(t *testing.T) {
	fb := &fakeBackend{}
	_, tt := newTest(t, fb)
	if !tt.HasText("ffmpeg") || tt.HasText("ffmpeg not found") {
		t.Errorf("texts %q", tt.Texts())
	}
	fb = &fakeBackend{missing: []string{"ffmpeg"}}
	a, tt := newTest(t, fb)
	if !tt.HasText("ffmpeg not found") || !strings.Contains(a.ffNotFound, "ffmpeg") || tt.HasText("Almost ready") {
		t.Errorf("texts %q", tt.Texts())
	}
	if disabled(tt, "Fetch") {
		t.Errorf("a missing ffmpeg must not stop fetching")
	}
}

func TestNoFFmpegDefaultsToProgressive(t *testing.T) {
	fb := &fakeBackend{missing: []string{"ffmpeg"}}
	a, tt := newTest(t, fb)
	fetch(t, a, tt)
	f := a.f
	if f.mode != media.Muxed || f.video != "18" || a.cur.Audio != "" || f.vcont != media.MP4 {
		t.Fatalf("form %+v, request %+v", f, a.cur)
	}
	if a.needFF || a.planErr != "" {
		t.Fatalf("needFF %v planErr %q", a.needFF, a.planErr)
	}
	if disabled(tt, "Download") {
		t.Errorf("Download should work")
	}
	if !tt.HasText("Higher qualities need ffmpeg to add the sound.") {
		t.Errorf("no hint: %q", tt.Texts())
	}
	// Only the progressive resolution can be chosen in Video + Audio.
	for gi, g := range a.groups {
		want := g.label != "360p"
		if g.off != want {
			t.Errorf("group %s off=%v", g.label, g.off)
		}
		if g.off && !strings.Contains(g.tip, "Combining video and audio into one file needs ffmpeg.") {
			t.Errorf("group %d tip %q", gi, g.tip)
		}
	}
	if !strings.Contains(a.groups[0].tip, a.ffInstall) {
		t.Errorf("tip without install hint: %q", a.groups[0].tip)
	}
	if !disabled(tt, "1080p60") {
		t.Errorf("1080p60 should be disabled")
	}
	// Containers and codecs: only what needs no conversion.
	for _, o := range a.vcontOpts {
		if o.off != (o.val != media.MP4) {
			t.Errorf("container %s off=%v", o.val, o.off)
		}
		if o.off && o.val != media.WebM && !strings.Contains(o.tip, "Saving as "+o.val.Label()+" needs ffmpeg. This stream comes as MP4.") {
			t.Errorf("container tip %q", o.tip)
		}
	}
	for _, o := range a.vcodecOpts {
		// H.264 is the stream's own codec: nothing to convert.
		if o.off != (o.val != media.Copy && o.val != media.H264) {
			t.Errorf("codec %s off=%v", o.val, o.off)
		}
	}
	// A disabled option in a select cannot be chosen.
	scrollDown(tt)
	if err := tt.Click(media.MP4.Label()); err != nil {
		t.Fatal(err)
	}
	tt.Click(media.MKV.Label())
	if a.f.vcont != media.MP4 {
		t.Errorf("chose a disabled container: %s", a.f.vcont)
	}
	tt.Key(0, ui.KeyEscape)
}

func TestNoFFmpegModesFollow(t *testing.T) {
	fb := &fakeBackend{missing: []string{"ffmpeg"}}
	a, tt := newTest(t, fb)
	fetch(t, a, tt)
	for i, o := range a.modeOpt {
		if o.off {
			t.Errorf("mode %s should work with a progressive format and separate streams", o.label)
		}
		_ = i
	}
	if err := tt.Click("Separate files"); err != nil {
		t.Fatal(err)
	}
	if a.f.mode != media.Separate || a.needFF || a.planErr != "" {
		t.Fatalf("form %+v needFF %v err %q", a.f, a.needFF, a.planErr)
	}
	if a.f.video == "18" || a.cur.Video == "" || a.cur.Audio == "" {
		t.Errorf("request %+v", a.cur)
	}
	if a.ext != ".mp4 + .m4a" {
		t.Errorf("ext %q", a.ext)
	}
	// Opus is saved as WebM, as served.
	if err := tt.Click("160k Opus · 3.4 MB"); err != nil {
		t.Fatal(err)
	}
	if a.f.acont != media.WebM || a.needFF || a.ext != ".mp4 + .webm" {
		t.Errorf("acont %s ext %q needFF %v", a.f.acont, a.ext, a.needFF)
	}
	if err := tt.Click("Audio only"); err != nil {
		t.Fatal(err)
	}
	if a.ext != ".webm" || a.needFF {
		t.Errorf("ext %q", a.ext)
	}
	if err := tt.Click("Video only"); err != nil {
		t.Fatal(err)
	}
	if a.needFF || a.cur.Mode != media.VideoOnly {
		t.Errorf("video only: %+v", a.cur)
	}
}

func TestNoFFmpegNoProgressive(t *testing.T) {
	fb := &fakeBackend{missing: []string{"ffmpeg"}, info: noProgressive()}
	a, tt := newTest(t, fb)
	fetch(t, a, tt)
	if a.f.mode != media.Separate || a.needFF || a.planErr != "" {
		t.Fatalf("form %+v needFF %v err %q", a.f, a.needFF, a.planErr)
	}
	m := a.modeOpt[media.Muxed]
	if !m.off || !strings.Contains(m.tip, "Combining video and audio into one file needs ffmpeg.") {
		t.Errorf("Video + Audio %+v", m)
	}
	if !disabled(tt, "Video + Audio") {
		t.Errorf("chip should be disabled")
	}
	if disabled(tt, "Download") {
		t.Errorf("Download should work")
	}
}

func TestDownloadDisabledWithReasonWhenFFmpegNeeded(t *testing.T) {
	fb := &fakeBackend{missing: []string{"ffmpeg"}}
	a, tt := newTest(t, fb)
	fetch(t, a, tt)
	// A form that slipped through, as saved preferences might leave it.
	a.f.mode = media.AudioOnly
	a.f.acont, a.f.acodec = media.MP3File, media.MP3
	a.revalidate(false)
	tt.Frame()
	if !a.needFF || !strings.Contains(a.ffWhy, "Converting") && !strings.Contains(a.ffWhy, "MP3") {
		t.Fatalf("needFF %v why %q", a.needFF, a.ffWhy)
	}
	acc, _ := tt.Access("Download")
	if !acc.Disabled || !strings.Contains(acc.Description, "ffmpeg") {
		t.Errorf("Download %+v", acc)
	}
	a.download()
	if len(fb.submitted) != 0 {
		t.Errorf("submitted without ffmpeg")
	}
}

func TestFFmpegAppearsReenablesEverything(t *testing.T) {
	fb := &fakeBackend{missing: []string{"ffmpeg"}}
	a, tt := newTest(t, fb)
	fetch(t, a, tt)
	if !a.groups[0].off {
		t.Fatal("2160p should be off")
	}
	fb.missing = nil
	if err := tt.Click("Check again"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, g := range a.groups {
		if g.off {
			t.Errorf("%s still off", g.label)
		}
	}
	for _, o := range a.modeOpt {
		if o.off {
			t.Errorf("%s still off", o.label)
		}
	}
	for _, o := range a.vcontOpts {
		if o.off {
			t.Errorf("%s still off", o.val)
		}
	}
	if tt.HasText("ffmpeg not found") || tt.HasText("Higher qualities need ffmpeg to add the sound.") {
		t.Errorf("warnings remain: %q", tt.Texts())
	}
}

func TestReencodeHintAndClipboard(t *testing.T) {
	a, tt := newTest(t, &fakeBackend{})
	a.offerClipboard("hello world")
	if a.url != "" {
		t.Errorf("took non-URL %q", a.url)
	}
	a.offerClipboard("https://youtu.be/abc")
	tt.Frame()
	if a.url != "https://youtu.be/abc" {
		t.Errorf("url %q", a.url)
	}
	a.url = ""
	fetch(t, a, tt)
	if tt.HasText(reencodeMsg) {
		t.Error("hint shown for copy")
	}
	a.f.vcodec = media.H264
	a.revalidate(false)
	tt.Frame()
	if !tt.HasText(reencodeMsg) {
		t.Error("hint missing for re-encode")
	}
}

func TestPrefsSaved(t *testing.T) {
	a, tt := newTest(t, &fakeBackend{})
	var saved prefs
	a.savePrefs = func(p prefs) { saved = p }
	fetch(t, a, tt)
	tt.Click("Audio only")
	if saved.Mode != int(media.AudioOnly) || !saved.Set {
		t.Errorf("saved %+v", saved)
	}
}

func TestProgressText(t *testing.T) {
	for _, c := range []struct {
		st   engine.Status
		want string
	}{
		{engine.Status{Done: 12_300_000, Total: 45_100_000, Speed: 3_400_000}, "12.3 / 45.1 MB · 3.4 MB/s"},
		{engine.Status{Done: 900_000, Total: 45_100_000}, "900 KB / 45.1 MB"},
		{engine.Status{Done: 5_000_000}, "5.0 MB"},
	} {
		if got := progressText(c.st); got != c.want {
			t.Errorf("got %q want %q", got, c.want)
		}
	}
}

func TestNarrowWindowStillWorks(t *testing.T) {
	a, tt := newTest(t, &fakeBackend{})
	tt.SetSize(820, 560)
	fetch(t, a, tt)
	for _, s := range []string{"Me at the zoo", "Download", "Video quality"} {
		if !tt.HasText(s) {
			t.Errorf("missing %q", s)
		}
	}
	if err := tt.Click("Download"); err != nil {
		t.Errorf("Download not reachable at the minimum size: %v", err)
	}
}

func TestLightThemeRenders(t *testing.T) {
	a, tt := newTest(t, &fakeBackend{})
	tt.SetDark(false)
	fetch(t, a, tt)
	if a.p != &lightPal {
		t.Errorf("palette not light")
	}
	tt.SetDark(true)
	tt.Frame()
	if a.p != &darkPal {
		t.Errorf("palette did not follow the system")
	}
}

// pump runs the queued main-thread updates until cond holds.
func pump(t *testing.T, fb *fakeBackend, tt *ui.Tester, cond func() bool) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		fb.flush(tt)
		if cond() {
			return
		}
		select {
		case f := <-fb.q:
			f()
		case <-deadline:
			t.Fatal("timed out waiting")
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func TestSetupScreenWhenYTDLPMissing(t *testing.T) {
	fb := &fakeBackend{missing: []string{"yt-dlp"}}
	_, tt := newTest(t, fb)
	for _, s := range []string{"Almost ready", "brew install yt-dlp ffmpeg", "Needs Homebrew.", "Set up for me", "I've installed it", "Copy"} {
		if !tt.HasText(s) {
			t.Errorf("missing %q: %q", s, tt.Texts())
		}
	}
	if _, ok := tt.Find("Video link"); ok || tt.HasText("Fetch") || tt.HasText("Also install ffmpeg (for combining and converting)") {
		t.Errorf("the page shows through the setup screen: %q", tt.Texts())
	}
	if len(fb.hintCalls) == 0 || fb.hintCalls[0] {
		t.Errorf("hints asked for ffmpeg %v although it is there", fb.hintCalls)
	}

	// With ffmpeg missing too, the command and a checkbox cover it.
	fb2 := &fakeBackend{missing: []string{"yt-dlp", "ffmpeg"}, canFFmpeg: true}
	_, tt2 := newTest(t, fb2)
	if !fb2.hintCalls[0] || !tt2.HasText("The command also installs ffmpeg.") || !tt2.HasText("Also install ffmpeg (for combining and converting)") {
		t.Errorf("both missing: %v %q", fb2.hintCalls, tt2.Texts())
	}

	// Without a way to set up, only the manual route stays.
	_, tt3 := newTest(t, &fakeBackend{missing: []string{"yt-dlp"}, noInstall: true})
	if tt3.HasText("Set up for me") || !tt3.HasText("I've installed it") {
		t.Errorf("no-install: %q", tt3.Texts())
	}
}

func TestNoSetupScreenWhenOnlyFFmpegMissing(t *testing.T) {
	_, tt := newTest(t, &fakeBackend{missing: []string{"ffmpeg"}})
	if tt.HasText("Almost ready") || !tt.HasText("Paste a link to get started") || !tt.HasText("ffmpeg not found") {
		t.Errorf("texts %q", tt.Texts())
	}
}

func TestSetupHintChips(t *testing.T) {
	fb := &fakeBackend{missing: []string{"yt-dlp"}, hints: []installHint{
		{Manager: "Homebrew", Command: "brew install yt-dlp"},
		{Manager: "pipx", Command: "pipx install yt-dlp", Note: "Needs pipx."},
	}}
	_, tt := newTest(t, fb)
	if !tt.HasText("Homebrew") || !tt.HasText("brew install yt-dlp") || tt.HasText("pipx install yt-dlp") {
		t.Fatalf("texts %q", tt.Texts())
	}
	if err := tt.Click("pipx"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("pipx install yt-dlp") || tt.HasText("brew install yt-dlp") || !tt.HasText("Needs pipx.") {
		t.Errorf("texts %q", tt.Texts())
	}
	if err := tt.Click("Copy"); err != nil {
		t.Fatal(err)
	}
	if tt.Clipboard() != "pipx install yt-dlp" {
		t.Errorf("clipboard %q", tt.Clipboard())
	}
}

func TestCopyPutsCommandOnClipboard(t *testing.T) {
	_, tt := newTest(t, &fakeBackend{missing: []string{"yt-dlp"}})
	if err := tt.Click("Copy"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.Clipboard() != "brew install yt-dlp ffmpeg" || !tt.HasText("Copied") {
		t.Fatalf("clipboard %q, texts %q", tt.Clipboard(), tt.Texts())
	}
	tt.Advance(2 * time.Second)
	if tt.HasText("Copied") || !tt.HasText("Copy") {
		t.Errorf("Copied did not go back: %q", tt.Texts())
	}
	if tt.FramePending() {
		t.Error("the screen keeps asking for frames")
	}
}

func TestSetUpForMeInstallsAndOpensThePage(t *testing.T) {
	fb := &fakeBackend{missing: []string{"yt-dlp", "ffmpeg"}, canFFmpeg: true}
	fb.installFn = func(ctx context.Context, ffmpeg bool, progress func(setupProgress)) error {
		progress(setupProgress{Step: "Downloading yt-dlp", Done: 5, Total: 10})
		fb.missing = nil
		return nil
	}
	a, tt := newTest(t, fb)
	if err := tt.Click("Set up for me"); err != nil {
		t.Fatal(err)
	}
	pump(t, fb, tt, func() bool { return a.tools.YTDLP })
	tt.Advance(time.Second)
	if len(fb.installs) != 1 || !fb.installs[0] {
		t.Errorf("installs %v: ffmpeg was asked for with the box checked", fb.installs)
	}
	if tt.HasText("Almost ready") || !tt.HasText("Paste a link to get started") || a.inst.running {
		t.Errorf("did not open the page: %q", tt.Texts())
	}

	// With the box unchecked, only yt-dlp.
	fb2 := &fakeBackend{missing: []string{"yt-dlp", "ffmpeg"}, canFFmpeg: true}
	a2, tt2 := newTest(t, fb2)
	if err := tt2.Click("Also install ffmpeg (for combining and converting)"); err != nil {
		t.Fatal(err)
	}
	tt2.Click("Set up for me")
	pump(t, fb2, tt2, func() bool { return a2.tools.YTDLP })
	if len(fb2.installs) != 1 || fb2.installs[0] {
		t.Errorf("installs %v", fb2.installs)
	}
	if !a2.tools.YTDLP || a2.tools.FFmpeg {
		t.Errorf("tools %+v", a2.tools)
	}
}

func TestInstallShowsProgressAndCancels(t *testing.T) {
	fb := &fakeBackend{missing: []string{"yt-dlp"}}
	got := make(chan struct{})
	var ctx context.Context
	fb.installFn = func(c context.Context, ffmpeg bool, progress func(setupProgress)) error {
		ctx = c
		progress(setupProgress{Step: "Downloading yt-dlp", Done: 3_100_000, Total: 12_400_000})
		close(got)
		<-c.Done()
		return c.Err()
	}
	a, tt := newTest(t, fb)
	if err := tt.Click("Set up for me"); err != nil {
		t.Fatal(err)
	}
	<-got
	pump(t, fb, tt, func() bool { return a.inst.frac > 0 })
	if !tt.HasText("Downloading yt-dlp · 3.1 / 12.4 MB") || a.inst.frac < 0.24 || a.inst.frac > 0.26 {
		t.Errorf("progress not shown: frac %v, texts %q", a.inst.frac, tt.Texts())
	}
	if tt.HasText("I've installed it") {
		t.Error("manual route offered while installing")
	}
	if err := tt.Click("Cancel"); err != nil {
		t.Fatal(err)
	}
	pump(t, fb, tt, func() bool { return !a.inst.running })
	if ctx.Err() == nil {
		t.Error("Cancel did not cancel the context")
	}
	if a.inst.err != "" || !tt.HasText("Set up for me") || a.tools.YTDLP {
		t.Errorf("after cancel: err %q, texts %q", a.inst.err, tt.Texts())
	}
}

func TestInstallErrorOffersRetry(t *testing.T) {
	fb := &fakeBackend{missing: []string{"yt-dlp"}}
	calls := 0
	fb.installFn = func(ctx context.Context, ffmpeg bool, progress func(setupProgress)) error {
		calls++
		if calls == 1 {
			return errors.New("the network is unreachable")
		}
		fb.missing = nil
		return nil
	}
	a, tt := newTest(t, fb)
	tt.Click("Set up for me")
	pump(t, fb, tt, func() bool { return a.inst.err != "" })
	if !tt.HasText("the network is unreachable") || !tt.HasText("Try again") {
		t.Fatalf("texts %q", tt.Texts())
	}
	tt.Click("Try again")
	pump(t, fb, tt, func() bool { return a.tools.YTDLP })
	if a.inst.err != "" || tt.HasText("the network is unreachable") {
		t.Errorf("error stays: %q", tt.Texts())
	}
}

func TestInstallIChecksAgain(t *testing.T) {
	fb := &fakeBackend{missing: []string{"yt-dlp"}}
	a, tt := newTest(t, fb)
	tt.Click("I've installed it")
	if a.tools.YTDLP || !tt.HasText("Almost ready") {
		t.Fatal("still missing, the screen must stay")
	}
	fb.missing = nil
	tt.Click("I've installed it")
	tt.Advance(time.Second)
	if !a.tools.YTDLP || tt.HasText("Almost ready") {
		t.Errorf("texts %q", tt.Texts())
	}
}

func TestFocusRechecksTools(t *testing.T) {
	fb := &fakeBackend{missing: []string{"yt-dlp"}}
	a, tt := newTest(t, fb)
	a.onFocus()
	tt.Frame()
	if a.tools.YTDLP || !tt.HasText("Almost ready") {
		t.Fatal("nothing changed yet")
	}
	fb.missing = nil // the user ran the command in a terminal
	a.onFocus()
	tt.Frame()
	tt.Advance(time.Second)
	if !a.tools.YTDLP || tt.HasText("Almost ready") || !tt.HasText("Paste a link to get started") {
		t.Errorf("texts %q", tt.Texts())
	}
}

func TestFFmpegPopover(t *testing.T) {
	fb := &fakeBackend{missing: []string{"ffmpeg"}, canFFmpeg: true}
	fb.hints = []installHint{
		{Manager: "Homebrew", Command: "brew install yt-dlp ffmpeg"},
		{Manager: "pipx", Command: "pipx install yt-dlp"}, // no ffmpeg: not offered
	}
	a, tt := newTest(t, fb)
	if tt.HasText("ffmpeg is not installed") {
		t.Fatal("popover open at the start")
	}
	if err := tt.Click("ffmpeg not found"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if !tt.HasText("ffmpeg is not installed") || !tt.HasText("brew install ffmpeg") || tt.HasText("pipx") {
		t.Fatalf("popover texts %q", tt.Texts())
	}
	if err := tt.Click("Copy"); err != nil {
		t.Fatal(err)
	}
	if tt.Clipboard() != "brew install ffmpeg" {
		t.Errorf("clipboard %q", tt.Clipboard())
	}
	fb.installFn = func(ctx context.Context, ffmpeg bool, progress func(setupProgress)) error {
		progress(setupProgress{Step: "Downloading ffmpeg", Done: 1, Total: 4})
		fb.missing = nil
		return nil
	}
	if err := tt.Click("Install ffmpeg"); err != nil {
		t.Fatal(err)
	}
	pump(t, fb, tt, func() bool { return a.tools.FFmpeg })
	tt.Advance(time.Second)
	if len(fb.installs) != 1 || !fb.installs[0] || tt.HasText("ffmpeg not found") || a.ffPop {
		t.Errorf("installs %v, pop %v, texts %q", fb.installs, a.ffPop, tt.Texts())
	}
}

func TestFetchShortcutFromAnywhere(t *testing.T) {
	for name, mod := range map[string]ui.Modifiers{"Cmd": ui.Cmd, "Shift": ui.Shift} {
		fb := &fakeBackend{}
		a, tt := newTest(t, fb)
		a.fetchMod = mod
		a.url = "https://youtu.be/abc"
		tt.Frame()
		// The focus is nowhere in particular.
		tt.Key(mod, ui.KeyEnter)
		pump(t, fb, tt, func() bool { return a.info != nil })
		if len(fb.probed) != 1 {
			t.Errorf("%s+Enter: probed %q", name, fb.probed)
		}
		// The other modifier does nothing.
	}
	fb := &fakeBackend{}
	a, tt := newTest(t, fb)
	a.fetchMod = ui.Shift
	a.url = "https://youtu.be/abc"
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyEnter)
	tt.Frame()
	if len(fb.probed) != 0 || a.probing {
		t.Errorf("Cmd+Enter fetched while Shift is the key")
	}
	if !tt.HasText(a.fetchKey) {
		t.Errorf("no key hint %q on the Fetch button: %q", a.fetchKey, tt.Texts())
	}
}

func TestEnterInFieldFetchesOnce(t *testing.T) {
	fb := &fakeBackend{}
	a, tt := newTest(t, fb)
	a.fetchMod = ui.Shift
	tt.Click("Video link")
	tt.Type("https://youtu.be/abc")
	tt.Key(ui.Shift, ui.KeyEnter)
	pump(t, fb, tt, func() bool { return a.info != nil })
	if len(fb.probed) != 1 {
		t.Errorf("probed %q", fb.probed)
	}
}

func TestEscapeCancelsProbe(t *testing.T) {
	fb := &fakeBackend{block: make(chan struct{}), started: make(chan struct{}, 4)}
	a, tt := newTest(t, fb)
	if err := tt.Click("Video link"); err != nil {
		t.Fatal(err)
	}
	tt.Type("https://youtu.be/abc")
	tt.Key(0, ui.KeyEnter)
	<-fb.started
	tt.Advance(time.Second)
	if !a.probing || !tt.HasText("Cancel") || tt.HasText("Paste a link to get started") {
		t.Fatalf("not probing: %q", tt.Texts())
	}
	if a.info != nil || tt.HasText("Me at the zoo") {
		t.Fatal("content before the answer")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(time.Second)
	fb.mu.Lock()
	ctx := fb.probeCtx
	fb.mu.Unlock()
	if a.probing || ctx.Err() == nil {
		t.Errorf("probing %v, ctx err %v", a.probing, ctx.Err())
	}
	// Idle again, the field in the middle, the link kept.
	if !tt.HasText("Paste a link to get started") || !tt.HasText("Fetch") {
		t.Errorf("texts %q", tt.Texts())
	}
	// The abandoned answer, when it comes, shows nothing.
	close(fb.block)
	time.Sleep(20 * time.Millisecond)
	fb.flush(tt)
	if a.info != nil {
		t.Error("an abandoned probe loaded")
	}
}

func TestCancelButtonCancelsProbe(t *testing.T) {
	fb := &fakeBackend{block: make(chan struct{}), started: make(chan struct{}, 4)}
	a, tt := newTest(t, fb)
	tt.Click("Video link")
	tt.Type("https://youtu.be/abc")
	tt.Key(0, ui.KeyEnter)
	<-fb.started
	tt.Advance(time.Second)
	if err := tt.Click("Cancel"); err != nil {
		t.Fatal(err)
	}
	if a.probing {
		t.Error("still probing")
	}
	close(fb.block)
}

func TestSkeletonWhileLoadingThenContent(t *testing.T) {
	fb := &fakeBackend{block: make(chan struct{}), started: make(chan struct{}, 4)}
	a, tt := newTest(t, fb)
	if r, ok := tt.Find("Video link"); !ok || r.Y < 250 || r.Y > 450 {
		t.Errorf("the idle field is not in the middle: %v", r)
	}
	tt.Click("Video link")
	tt.Type("https://youtu.be/abc")
	tt.Key(0, ui.KeyEnter)
	<-fb.started
	tt.Advance(time.Second)
	if r, ok := tt.Find("Video link"); !ok || r.Y > 100 {
		t.Errorf("the field did not move to the top: %v", r)
	}
	if tt.HasText("Video quality") || tt.HasText("Download") || !a.probing {
		t.Errorf("the skeleton shows text: %q", tt.Texts())
	}
	if !tt.FramePending() {
		t.Error("the skeleton does not pulse")
	}
	close(fb.block)
	pump(t, fb, tt, func() bool { return a.info != nil })
	tt.Advance(2 * time.Second)
	if !tt.HasText("Me at the zoo") || !tt.HasText("Video quality") {
		t.Errorf("texts %q", tt.Texts())
	}
	// Once loaded, nothing animates: no frames are asked for.
	tt.Click("Me at the zoo") // takes the focus off the field (its caret blinks)
	tt.Advance(2 * time.Second)
	if tt.FramePending() {
		t.Error("frames still pending after the page settled")
	}
}

func TestFirstFetchErrorReturnsToTheMiddle(t *testing.T) {
	fb := &fakeBackend{err: errors.New("Unsupported URL")}
	a, tt := newTest(t, fb)
	fetch(t, a, tt)
	r, ok := tt.Find("Video link")
	if !ok || r.Y < 250 || !tt.HasText("Unsupported URL") || !tt.HasText("Paste a link to get started") {
		t.Errorf("field %v, texts %q", r, tt.Texts())
	}
}

func TestEverythingFitsWithoutScrolling(t *testing.T) {
	a, tt := newTest(t, &fakeBackend{})
	fetch(t, a, tt)
	tt.Click("Download") // the panel opens: the narrowest the main column gets
	tt.Advance(time.Second)
	if !tt.HasText("Downloads") {
		t.Fatal("no panel")
	}
	// The footer is pinned: Download sits at the window's bottom, and the
	// last of the Output selects ends above it, with the page not scrolled.
	foot, ok := tt.Find("Download")
	if !ok {
		t.Fatal("no Download button")
	}
	for _, name := range []string{"Container", "Video codec", "Audio codec"} {
		r, ok := tt.Find(name)
		if !ok {
			t.Fatalf("no %q", name)
		}
		if bottom := r.Y + 4 + 30 + r.H; bottom > foot.Y {
			t.Errorf("%s ends at %v, under the footer at %v", name, bottom, foot.Y)
		}
	}
	if r, _ := tt.Find("Stream"); r.Y < 200 {
		t.Errorf("the page is scrolled: Stream at %v", r.Y)
	}
	// Separate files has one select more, and fits as well.
	tt.Click("Separate files")
	tt.Advance(time.Second)
	if r, ok := tt.Find("Audio container"); !ok || r.Y+4+30+r.H > foot.Y {
		t.Errorf("Separate files: %v under the footer at %v", r, foot.Y)
	}
}

func TestDownloadsPanelOnlyWithJobs(t *testing.T) {
	fb := &fakeBackend{}
	a, tt := newTest(t, fb)
	fetch(t, a, tt)
	if tt.HasText("Downloads") {
		t.Fatal("panel without downloads")
	}
	before, _ := tt.Find("Fetch")
	tt.Click("Download")
	tt.Advance(time.Second)
	if !tt.HasText("Downloads") || !tt.HasText("Me at the zoo.mp4") {
		t.Fatalf("panel missing: %q", tt.Texts())
	}
	after, _ := tt.Find("Fetch")
	if after.X >= before.X {
		t.Errorf("the main column did not give room: Fetch at %v, was %v", after.X, before.X)
	}
	fb.update(engine.Status{Phase: engine.Done, Fraction: 1, Outputs: []string{"/tmp/dl/Me at the zoo.mp4"}})
	fb.flush(tt)
	tt.Advance(time.Second)
	if err := tt.Click("Remove"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if tt.HasText("Downloads") || len(a.jobs) != 0 {
		t.Errorf("panel stays: %q", tt.Texts())
	}
	if again, _ := tt.Find("Fetch"); again.X != before.X {
		t.Errorf("the main column did not take the room back: %v vs %v", again.X, before.X)
	}
}

func TestCtrlLFocusesTheField(t *testing.T) {
	_, tt := newTest(t, &fakeBackend{})
	if tt.Focused("Video link") {
		t.Fatal("focused at the start")
	}
	tt.Key(ui.Cmd, ui.KeyL)
	tt.Frame()
	if !tt.Focused("Video link") {
		t.Error("Cmd+L did not focus the link field")
	}
}

func TestThemeToggle(t *testing.T) {
	a, tt := newTest(t, &fakeBackend{})
	var saved prefs
	var source string
	a.savePrefs = func(p prefs) { saved = p }
	a.themeSource = func(s string) { source = s }
	tt.SetDark(true)
	tt.Frame()
	if err := tt.Click("Light theme"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.p != &lightPal || saved.Theme != "light" || source != "light" {
		t.Fatalf("after Light theme: light=%v saved=%q source=%q", a.p == &lightPal, saved.Theme, source)
	}
	// The choice wins over the system's appearance, and survives the form's
	// own saves.
	tt.SetDark(true)
	tt.Frame()
	if a.p != &lightPal {
		t.Error("the system's dark replaced the user's light")
	}
	fetch(t, a, tt)
	tt.Click("Audio only")
	if saved.Theme != "light" {
		t.Errorf("a form save dropped the theme: %+v", saved)
	}
	if err := tt.Click("Dark theme"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.p != &darkPal || saved.Theme != "dark" {
		t.Errorf("after Dark theme: dark=%v saved=%q", a.p == &darkPal, saved.Theme)
	}
}

func TestUpdateChip(t *testing.T) {
	a, tt := newTest(t, &fakeBackend{})
	a.version = "v0.1.0"
	tt.Frame()
	if !tt.HasText("v0.1.0") || tt.HasText("v0.2.0") {
		t.Fatalf("texts %q", tt.Texts())
	}
	opened := 0
	a.checkUpdates = func() { opened++ }
	a.newVersion = "v0.2.0"
	tt.Frame()
	if err := tt.Click("Update to v0.2.0"); err != nil {
		t.Fatal(err)
	}
	if opened != 1 {
		t.Errorf("update window opened %d times", opened)
	}
}

// Fetching the link of the video on the page again reads nothing.
func TestFetchSameLinkAgain(t *testing.T) {
	fb := &fakeBackend{}
	a, tt := newTest(t, fb)
	fetch(t, a, tt)
	tt.Key(0, ui.KeyEnter)
	tt.Advance(time.Second)
	if a.probing || len(fb.probed) != 1 {
		t.Errorf("probed %v; probing %v", fb.probed, a.probing)
	}
	// Another link is fetched.
	a.url = "https://youtu.be/other"
	a.fetch()
	if !a.probing {
		t.Error("another link was not fetched")
	}
}

// The same download as one running can't start twice; the same one done
// asks first.
func TestDuplicateDownload(t *testing.T) {
	fb := &fakeBackend{}
	a, tt := newTest(t, fb)
	fetch(t, a, tt)
	if err := tt.Click("Download"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if len(fb.submitted) != 1 || !a.dupRunning {
		t.Fatalf("submitted %d, dupRunning %v", len(fb.submitted), a.dupRunning)
	}
	if acc, _ := tt.AccessByRole(ui.RoleButton, "Download"); !acc.Disabled {
		t.Error("Download is enabled while the same download runs")
	}
	if !tt.HasText(dupRunningMsg) {
		t.Error("no word on why Download is off")
	}
	a.download() // as a shortcut would
	if len(fb.submitted) != 1 {
		t.Fatal("the same download started twice")
	}
	// Other options make another download.
	a.name = "zoo"
	a.revalidate(false)
	if a.dupRunning {
		t.Error("another file name counts as the same download")
	}
	a.name = "Me at the zoo"
	a.revalidate(false)

	// Done: Download asks first. (The pointer leaves and comes back, as a
	// hand's does: MyGo's tester sends no click to a button that turned on
	// again under a pointer that never moved.)
	fb.updates[0](engine.Status{Phase: engine.Done, Fraction: 1, Outputs: []string{"/tmp/dl/Me at the zoo.mp4"}})
	(<-fb.q)()
	tt.Move(10, 300)
	tt.Advance(time.Second)
	if a.dupRunning {
		t.Fatal("a finished download still disables Download")
	}
	if err := tt.Click("Download"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if !a.askAgain || !tt.HasText("Download again?") || len(fb.submitted) != 1 {
		t.Fatalf("askAgain %v, submitted %d", a.askAgain, len(fb.submitted))
	}
	if err := tt.Click("Cancel"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if a.askAgain || len(fb.submitted) != 1 {
		t.Fatalf("Cancel: askAgain %v, submitted %d", a.askAgain, len(fb.submitted))
	}
	tt.Move(10, 300)
	tt.Advance(time.Second)
	if err := tt.Click("Download"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if err := tt.Click("Download Again"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if len(fb.submitted) != 2 {
		t.Errorf("Download Again: submitted %d", len(fb.submitted))
	}
}
