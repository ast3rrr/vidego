package main

import (
	"errors"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/ast3rrr/vidego/internal/engine"
	"github.com/ast3rrr/vidego/internal/media"
)

// snapTest is newTest at the design's window size, with the traffic lights
// a Mac window would leave room for.
func snapTest(t *testing.T, fb *fakeBackend, w, h int) (*app, *ui.Tester) {
	t.Helper()
	a, tt := newTest(t, fb)
	a.testBar = ui.TitleBar{Height: 40, Left: 76, Bottom: 27}
	tt.SetDark(true)
	tt.SetSize(w, h)
	tt.Frame()
	return a, tt
}

// startFetch types a link and presses Enter, leaving the probe pending on
// fb.block.
func startFetch(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if err := tt.Click("Video link"); err != nil {
		t.Fatal(err)
	}
	tt.Type("https://youtu.be/abc")
	tt.Key(0, ui.KeyEnter)
}

// finishFetch lets the pending probe answer and shows its result.
func finishFetch(t *testing.T, fb *fakeBackend, tt *ui.Tester) {
	t.Helper()
	close(fb.block)
	select {
	case f := <-fb.q:
		f()
	case <-time.After(2 * time.Second):
		t.Fatal("probe did not finish")
	}
	fb.flush(tt)
}

// TestSnapshot writes PNGs of the main states to $VIDEGO_SNAP, for looking at.
func TestSnapshot(t *testing.T) {
	dir := os.Getenv("VIDEGO_SNAP")
	if dir == "" {
		t.Skip("set VIDEGO_SNAP to a folder")
	}
	save := func(tt *ui.Tester, name string) { saveSnap(t, tt, name) }

	// Setup: yt-dlp missing.
	_, tt := snapTest(t, &fakeBackend{missing: []string{"yt-dlp"}}, 1040, 700)
	save(tt, "s1-setup-one-hint")
	fbs := &fakeBackend{missing: []string{"yt-dlp", "ffmpeg"}, canFFmpeg: true, hints: []installHint{
		{Manager: "Homebrew", Command: "brew install yt-dlp ffmpeg", Note: "Needs Homebrew (brew.sh)."},
		{Manager: "apt", Command: "sudo apt install yt-dlp ffmpeg", Note: "Debian's yt-dlp can lag behind YouTube; pipx stays current."},
		{Manager: "pipx", Command: "pipx install yt-dlp", Note: "Needs Python and pipx."},
		{Manager: "winget", Command: "winget install yt-dlp.yt-dlp Gyan.FFmpeg"},
	}}
	as, tts := snapTest(t, fbs, 1040, 700)
	save(tts, "s2-setup-chips-ffmpeg")
	as.inst = installState{running: true, step: "Downloading yt-dlp · 6.2 / 14.8 MB", frac: 0.42}
	tts.Frame()
	save(tts, "s3-setup-installing")
	as.inst = installState{err: "Couldn't download yt-dlp: the network is unreachable."}
	tts.Frame()
	save(tts, "s4-setup-error")
	tts.SetDark(false)
	tts.Frame()
	save(tts, "s5-setup-light")
	_, ttn := snapTest(t, &fakeBackend{missing: []string{"yt-dlp"}, noInstall: true}, 820, 560)
	save(ttn, "s6-setup-narrow-no-install")

	// Idle: the field is the page.
	fb := &fakeBackend{block: make(chan struct{})}
	a, tt := snapTest(t, fb, 1040, 700)
	save(tt, "1-idle-hero")
	tt.Click("Video link")
	save(tt, "1b-idle-focused")

	// Fetching: the field glides up, a skeleton stands in.
	tt.Type("https://youtu.be/abc")
	tt.Key(0, ui.KeyEnter)
	tt.Advance(60 * time.Millisecond)
	save(tt, "2a-fetch-mid-glide")
	tt.Advance(200 * time.Millisecond)
	tt.Advance(time.Second)
	save(tt, "2b-skeleton")
	tt.Advance(700 * time.Millisecond)
	save(tt, "2c-skeleton-pulse")

	// Loaded: the whole of it fits without scrolling.
	finishFetch(t, fb, tt)
	tt.Advance(60 * time.Millisecond)
	save(tt, "3a-loaded-fade-mid")
	tt.Advance(time.Second)
	save(tt, "3-loaded")

	// The first download: the panel slides in.
	if err := tt.Click("Download"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	save(tt, "4a-panel-mid-slide")
	tt.Advance(time.Second)
	save(tt, "4-loaded-with-panel")

	// The select open, the stream mode switched.
	tt.Click(media.MP4.Label())
	tt.Advance(time.Second)
	save(tt, "5-select-open")
	tt.Key(0, ui.KeyEscape)
	tt.Click("Separate files")
	tt.Advance(time.Second)
	save(tt, "5b-separate")
	tt.Click("Video + Audio")
	tt.Advance(time.Second)

	// Downloads in several phases.
	for _, name := range []string{"Me at the zoo (1)", "A rather long file name that has to be cut with an ellipsis"} {
		a.name = name
		a.revalidate(false)
		tt.Frame()
		if err := tt.Click("Download"); err != nil {
			t.Fatal(err)
		}
	}
	fb.updates[0](engine.Status{Phase: engine.Done, Fraction: 1, Total: 45_100_000, Outputs: []string{"/tmp/dl/Me at the zoo.mp4"}})
	fb.updates[1](engine.Status{Phase: engine.Failed, Err: errors.New("Sign in to confirm you're not a bot.")})
	fb.updates[2](engine.Status{Phase: engine.Downloading, Fraction: 0.42, Done: 18e6, Total: 43e6, Speed: 3.4e6})
	fb.flush(tt)
	tt.Advance(time.Second)
	save(tt, "6-downloads")

	// A failed fetch after the first one: the old page stays, the error sits under the field.
	fb.err = errors.New("Unsupported URL: https://example.com/")
	fb.block = nil
	a.url = "https://example.com/"
	a.fetch()
	fb.flush(tt)
	tt.Advance(time.Second)
	_ = a
	select {
	case f := <-fb.q:
		f()
	case <-time.After(2 * time.Second):
		t.Fatal("probe did not finish")
	}
	fb.flush(tt)
	tt.Advance(time.Second)
	save(tt, "7-refetch-error")

	// A first fetch that fails: back to the middle, with the error under it.
	fb7 := &fakeBackend{err: errors.New("Unsupported URL: https://example.com/")}
	a7, tt7 := snapTest(t, fb7, 1040, 700)
	fetch(t, a7, tt7)
	save(tt7, "7b-first-fetch-error")

	// ffmpeg missing: the chip, its popover, a disabled chip's tooltip.
	fb2 := &fakeBackend{missing: []string{"ffmpeg"}, canFFmpeg: true}
	a2, tt2 := snapTest(t, fb2, 1040, 700)
	fetch(t, a2, tt2)
	save(tt2, "8-no-ffmpeg")
	tt2.Click("ffmpeg not found")
	tt2.Advance(time.Second)
	save(tt2, "8b-ffmpeg-popover")
	tt2.Key(0, ui.KeyEscape)
	tt2.Advance(time.Second)
	if r, ok := tt2.Find("1080p60"); ok {
		tt2.Move(r.X+r.W/2, r.Y+r.H/2)
		tt2.Advance(time.Second)
		save(tt2, "8c-no-ffmpeg-tooltip")
	}
	fb3 := &fakeBackend{missing: []string{"ffmpeg"}, info: noProgressive()}
	a3, tt3 := snapTest(t, fb3, 1040, 700)
	fetch(t, a3, tt3)
	save(tt3, "8d-no-ffmpeg-no-progressive")

	// Light theme.
	a4, tt4 := snapTest(t, &fakeBackend{}, 1040, 700)
	tt4.SetDark(false)
	save(tt4, "9a-light-idle")
	fetch(t, a4, tt4)
	save(tt4, "9-light-loaded")
	tt4.Click("Download")
	tt4.Advance(time.Second)
	save(tt4, "9b-light-panel")

	// Metadata: the section on, dark and light, wide and narrow.
	metaSnaps(t, save)

	// Minimum size.
	a5, tt5 := snapTest(t, &fakeBackend{}, 820, 560)
	save(tt5, "10a-narrow-idle")
	fetch(t, a5, tt5)
	save(tt5, "10-narrow")
	tt5.Scroll(300, 300, 0, 2000)
	tt5.Frame()
	save(tt5, "10b-narrow-scrolled")
	tt5.Click("Download")
	tt5.Advance(time.Second)
	save(tt5, "10c-narrow-panel")
}

func saveSnap(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	f, err := os.Create(filepath.Join(os.Getenv("VIDEGO_SNAP"), name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

// metaSnaps shows the Metadata section with everything it holds: a video
// with chapters and a year, and the same with a container that drops some.
func metaSnaps(t *testing.T, save func(*ui.Tester, string)) {
	t.Helper()
	in := testInfo()
	in.UploadDate = "20050424"
	in.Cover = "https://example.invalid/cover.jpg"
	in.Chapters = []media.Chapter{{Start: 0, Title: "Intro"}, {Start: 5 * time.Second, Title: "The cool thing"}, {Start: 17 * time.Second, Title: "End"}}
	a, tt := snapTest(t, &fakeBackend{info: in}, 1040, 1180)
	fetch(t, a, tt)
	tt.Click("Write metadata")
	tt.Advance(time.Second)
	save(tt, "11a-meta-dark")
	tt.SetDark(false)
	tt.Advance(time.Second)
	save(tt, "11b-meta-light")
	tt.SetDark(true)
	tt.Click("Audio only")
	tt.Advance(time.Second)
	tt.Click(media.M4A.Label())
	tt.Click(media.WAV.Label())
	a.f.acodec = media.PCM // WAV holds PCM, which the page's other check wants
	a.revalidate(false)
	tt.Advance(time.Second)
	save(tt, "11c-meta-wav")
	tt.Click("Year tag")
	tt.Type("x")
	tt.Advance(time.Second)
	save(tt, "11d-meta-error")

	an, ttn := snapTest(t, &fakeBackend{info: in}, 820, 1500)
	fetch(t, an, ttn)
	ttn.Click("Write metadata")
	ttn.Advance(time.Second)
	save(ttn, "11e-meta-narrow")

	af, ttf := snapTest(t, &fakeBackend{info: testInfo(), missing: []string{"ffmpeg"}}, 1040, 900)
	fetch(t, af, ttf)
	save(ttf, "11f-meta-no-ffmpeg")
}
