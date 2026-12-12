package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/ast3rrr/vidego/internal/engine"
	"github.com/ast3rrr/vidego/internal/media"
	"github.com/ast3rrr/vidego/internal/source"
)

// ---- a fake backend

type fakeHandle struct {
	id       int
	canceled chan struct{}
	once     sync.Once
}

func (h *fakeHandle) ID() int { return h.id }
func (h *fakeHandle) Cancel() { h.once.Do(func() { close(h.canceled) }) }
func (h *fakeHandle) isCanceled() bool {
	select {
	case <-h.canceled:
		return true
	case <-time.After(time.Second):
		return false
	}
}

type fakeBackend struct {
	mu        sync.Mutex
	tools     toolset
	info      *media.Info
	probeErr  error
	probes    []string
	block     chan struct{} // when set, Probe waits for it or its context
	submits   []media.Request
	updates   []func(engine.Status)
	handles   []*fakeHandle
	hints     []installHint
	canYT     bool
	canFF     bool
	installs  []bool // the ffmpeg flag of each Install
	installFn func(ctx context.Context, ffmpeg bool, progress func(setupProgress)) error
}

func (f *fakeBackend) Check() toolset {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.tools
}

func (f *fakeBackend) Probe(ctx context.Context, url string) (source.Provider, *media.Info, error) {
	f.mu.Lock()
	f.probes = append(f.probes, url)
	block := f.block
	f.mu.Unlock()
	if block != nil {
		select {
		case <-block:
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		}
	}
	if f.probeErr != nil {
		return nil, nil, f.probeErr
	}
	return nil, f.info, nil
}

func (f *fakeBackend) Submit(p source.Provider, req media.Request, update func(engine.Status)) (jobHandle, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	h := &fakeHandle{id: len(f.handles) + 1, canceled: make(chan struct{})}
	f.submits = append(f.submits, req)
	f.updates = append(f.updates, update)
	f.handles = append(f.handles, h)
	update(engine.Status{Phase: engine.Queued, Fraction: -1})
	return h, nil
}

func (f *fakeBackend) Hints(ffmpeg bool) []installHint { return f.hints }
func (f *fakeBackend) CanInstall() (bool, bool)        { return f.canYT, f.canFF }
func (f *fakeBackend) Close()                          {}

func (f *fakeBackend) Install(ctx context.Context, ffmpeg bool, progress func(setupProgress)) error {
	f.mu.Lock()
	f.installs = append(f.installs, ffmpeg)
	fn := f.installFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, ffmpeg, progress)
	}
	return nil
}

func (f *fakeBackend) setTools(t toolset) {
	f.mu.Lock()
	f.tools = t
	f.mu.Unlock()
}

func testInfo() *media.Info {
	h264 := func(id string, h int, fps float64, size int64) media.Format {
		return media.Format{ID: id, Ext: "mp4", VCodec: media.H264, RawVCodec: "avc1.640028", Width: h * 16 / 9, Height: h, FPS: fps, Bitrate: float64(size) / 5000, Size: size}
	}
	vp9 := func(id string, h int, fps float64, size int64) media.Format {
		return media.Format{ID: id, Ext: "webm", VCodec: media.VP9, RawVCodec: "vp09.00.40.08", Width: h * 16 / 9, Height: h, FPS: fps, Bitrate: float64(size) / 5000, Size: size}
	}
	return &media.Info{
		Source: "youtube", ID: "abc", URL: "https://youtu.be/abc",
		Title: "Me at the zoo", Uploader: "jawed", Duration: 19 * time.Second,
		Formats: []media.Format{
			vp9("315", 2160, 60, 38e6),
			h264("299", 1080, 60, 40e6), vp9("303", 1080, 60, 30e6),
			h264("136", 720, 30, 15e6),
			h264("134", 360, 30, 5e6),
			{ID: "18", Ext: "mp4", VCodec: media.H264, ACodec: media.AAC, RawVCodec: "avc1.42001E", RawACodec: "mp4a.40.2", Width: 640, Height: 360, FPS: 30, Bitrate: 700, Size: 12e6},
			{ID: "140", Ext: "m4a", ACodec: media.AAC, RawACodec: "mp4a.40.2", Bitrate: 129, Size: 3.1e6},
			{ID: "251", Ext: "webm", ACodec: media.Opus, RawACodec: "opus", Bitrate: 160, Size: 3.4e6},
		},
	}
}

// ---- a harness that runs commands and delivers messages

type harness struct {
	t    *testing.T
	be   *fakeBackend
	m    *model
	sent []tea.Msg // what the model sent itself from other goroutines
	mu   sync.Mutex
	quit bool
	raws []string // escape sequences the model asked to write
}

func newHarness(t *testing.T, be *fakeBackend, o options) *harness {
	t.Helper()
	if o.Dir == "" {
		o.Dir = t.TempDir()
	}
	h := &harness{t: t, be: be}
	h.m = newModel(be, o)
	h.m.tickEvery = time.Millisecond
	h.m.send = func(msg tea.Msg) {
		h.mu.Lock()
		h.sent = append(h.sent, msg)
		h.mu.Unlock()
	}
	h.m.Update(tea.WindowSizeMsg{Width: 100, Height: 60})
	return h
}

// run executes a command like the program would, and delivers what comes
// out. A command that waits (the cursor's blink, a tick) would only start
// the next wait, so after a moment it is dropped; those the tests care about
// answer at once.
func (h *harness) run(cmd tea.Cmd) { h.runAll([]tea.Cmd{cmd}) }

func (h *harness) runAll(cmds []tea.Cmd) {
	h.t.Helper()
	type result struct {
		i   int
		msg tea.Msg
	}
	res := make(chan result, len(cmds))
	n := 0
	for i, c := range cmds {
		if c != nil {
			n++
			go func() { res <- result{i, c()} }()
		}
	}
	got := make([]tea.Msg, len(cmds))
	timeout := time.After(150 * time.Millisecond)
	for ; n > 0; n-- {
		select {
		case r := <-res:
			got[r.i] = r.msg
		case <-timeout:
			n = 1 // leave the loop
		}
	}
	for _, msg := range got { // in the order of the commands
		h.deliver(msg)
	}
}

func (h *harness) deliver(msg tea.Msg) {
	h.t.Helper()
	switch v := msg.(type) {
	case nil, tickMsg:
		return
	case tea.QuitMsg:
		h.quit = true
		return
	case tea.RawMsg:
		h.raws = append(h.raws, rawString(v))
		return
	case tea.BatchMsg:
		h.runAll(v)
		return
	}
	// A sequence is a slice of commands of a type the package keeps to itself.
	if rv := reflect.ValueOf(msg); rv.Kind() == reflect.Slice && rv.Type().Elem() == reflect.TypeOf(tea.Cmd(nil)) {
		for i := 0; i < rv.Len(); i++ {
			h.run(rv.Index(i).Interface().(tea.Cmd))
		}
		return
	}
	_, cmd := h.m.Update(msg)
	h.run(cmd)
}

func rawString(r tea.RawMsg) string {
	if s, ok := r.Msg.(string); ok {
		return s
	}
	return ""
}

// flush delivers what the model's other goroutines sent.
func (h *harness) flush() {
	h.t.Helper()
	h.mu.Lock()
	msgs := h.sent
	h.sent = nil
	h.mu.Unlock()
	for _, msg := range msgs {
		h.deliver(msg)
	}
}

// press delivers keys. Only the keys that start work (fetching, installing,
// quitting) have their commands run; for the others they are the cursor's
// blinking.
func (h *harness) press(keys ...string) {
	h.t.Helper()
	for _, k := range keys {
		switch k {
		case "enter", "ctrl+c", "q", "y", "i", "x":
			h.deliver(keyMsg(k))
		default:
			h.m.Update(keyMsg(k))
		}
	}
}

func (h *harness) typeText(s string) {
	for _, r := range s {
		h.m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

func keyMsg(k string) tea.KeyPressMsg {
	switch k {
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	case "shift+tab":
		return tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "left":
		return tea.KeyPressMsg{Code: tea.KeyLeft}
	case "right":
		return tea.KeyPressMsg{Code: tea.KeyRight}
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "space":
		return tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	case "ctrl+c":
		return tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	}
	r := []rune(k)
	return tea.KeyPressMsg{Code: r[0], Text: k}
}

func (h *harness) sentCopy() []tea.Msg {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]tea.Msg(nil), h.sent...)
}

// batchInstall runs the install of a command.
func batchInstall(cmd tea.Cmd) tea.Msg {
	msg := cmd()
	if b, ok := msg.(tea.BatchMsg); ok {
		for _, c := range b {
			if m, ok := c().(installDoneMsg); ok {
				return m
			}
		}
	}
	return msg
}

// screen is what the model draws, without styling.
func (h *harness) screen() string { return ansi.Strip(h.m.render()) }

func (h *harness) wantScreen(s string) {
	h.t.Helper()
	if scr := h.screen(); !strings.Contains(scr, s) {
		h.t.Errorf("the screen lacks %q:\n%s", s, scr)
	}
}

func (h *harness) wantNoScreen(s string) {
	h.t.Helper()
	if scr := h.screen(); strings.Contains(scr, s) {
		h.t.Errorf("the screen has %q:\n%s", s, scr)
	}
}

func okTools() toolset { return toolset{YTDLP: true, YTDLPVersion: "2026.12.06", FFmpeg: true} }

func fetched(t *testing.T, tools toolset) *harness {
	t.Helper()
	be := &fakeBackend{tools: tools, info: testInfo()}
	h := newHarness(t, be, options{Version: "1.0.0"})
	h.m.url.SetValue("https://youtu.be/abc")
	h.run(h.m.fetch())
	if h.m.p == nil {
		t.Fatalf("nothing loaded: %q", h.m.fetchErr)
	}
	return h
}

// ---- tests

func TestFetchLoadsTheVideo(t *testing.T) {
	h := fetched(t, okTools())
	if got := h.be.probes; len(got) != 1 || got[0] != "https://youtu.be/abc" {
		t.Errorf("probed %v", got)
	}
	for _, want := range []string{"Me at the zoo", "jawed · 0:19 · youtube", "Best video", "2160p60", "Video + Audio", "Name", "Download"} {
		h.wantScreen(want)
	}
	if h.m.focus != secDownload {
		t.Errorf("focus is %v, want the Download button", h.m.focus)
	}
	if h.m.name.Value() != "Me at the zoo" {
		t.Errorf("file name %q", h.m.name.Value())
	}
}

func TestURLFromTheCommandLineIsFetchedAtOnce(t *testing.T) {
	be := &fakeBackend{tools: okTools(), info: testInfo()}
	h := newHarness(t, be, options{Version: "1.0.0", URL: "https://youtu.be/abc"})
	h.run(h.m.Init())
	if h.m.p == nil || len(be.probes) != 1 {
		t.Fatalf("not fetched: probes %v, err %q", be.probes, h.m.fetchErr)
	}
}

func TestFetchError(t *testing.T) {
	be := &fakeBackend{tools: okTools(), probeErr: errors.New("This video is private.")}
	h := newHarness(t, be, options{})
	h.m.url.SetValue("https://youtu.be/abc")
	h.run(h.m.fetch())
	h.wantScreen("This video is private.")
	if h.m.p != nil {
		t.Error("a video is loaded")
	}
}

func TestEscCancelsAFetch(t *testing.T) {
	be := &fakeBackend{tools: okTools(), info: testInfo(), block: make(chan struct{})}
	h := newHarness(t, be, options{})
	h.m.url.SetValue("https://youtu.be/abc")
	cmd := h.m.fetch()
	if !h.m.probing {
		t.Fatal("not probing")
	}
	h.wantScreen("Loading…")
	done := make(chan tea.Msg, 1)
	go func() { done <- batchProbe(cmd) }()
	h.press("esc")
	if h.m.probing {
		t.Error("still probing after Esc")
	}
	h.deliver(<-done) // the abandoned fetch answers late
	if h.m.p != nil {
		t.Error("the canceled fetch loaded a video")
	}
}

// batchProbe runs the probe of a fetch's command.
func batchProbe(cmd tea.Cmd) tea.Msg {
	msg := cmd()
	if b, ok := msg.(tea.BatchMsg); ok {
		for _, c := range b {
			if m := c(); m != nil {
				if _, isProbe := m.(probeMsg); isProbe {
					return m
				}
			}
		}
	}
	return msg
}

func TestChoosingMode(t *testing.T) {
	h := fetched(t, okTools())
	h.m.setFocus(secMode)
	h.press("right") // Separate files
	if h.m.p.F.Mode != media.Separate {
		t.Fatalf("mode %v", h.m.p.F.Mode)
	}
	h.wantScreen("Saves as")
	h.press("right", "right") // Audio only
	if h.m.p.F.Mode != media.AudioOnly {
		t.Fatalf("mode %v", h.m.p.F.Mode)
	}
	// Audio only: no video section.
	h.wantNoScreen("Resolution")
	if got := h.m.p.Cur; got.Mode != media.AudioOnly || got.Audio == "" {
		t.Errorf("request %+v", got)
	}
	h.press("left", "left", "left") // back to Video + Audio
	if h.m.p.F.Mode != media.Muxed {
		t.Errorf("mode %v", h.m.p.F.Mode)
	}
}

func TestChoosingResolutionAndAudio(t *testing.T) {
	h := fetched(t, okTools())
	h.m.setFocus(secVideo)
	before := h.m.p.F.Video
	h.press("right") // 1440 does not exist: next is 1080p
	if h.m.p.F.Video == before {
		t.Error("the video did not change")
	}
	vf, _ := h.m.p.Info.Format(h.m.p.F.Video)
	if vf.Height != 1080 {
		t.Errorf("chose %dp, want 1080p", vf.Height)
	}
	// Another codec of the same resolution, in the second row.
	h.press("down", "right")
	vf2, _ := h.m.p.Info.Format(h.m.p.F.Video)
	if vf2.Height != 1080 || vf2.ID == vf.ID {
		t.Errorf("format %s (%dp) after choosing another codec", vf2.ID, vf2.Height)
	}
	h.m.setFocus(secAudio)
	h.press("right")
	af, _ := h.m.p.Info.Format(h.m.p.F.Audio)
	if af.ID != "251" && af.ID != "140" {
		t.Errorf("audio %s", af.ID)
	}
}

func TestContainersAndCodecs(t *testing.T) {
	h := fetched(t, okTools())
	h.m.setFocus(secContainer)
	h.press("right") // MKV
	if h.m.p.F.VCont != media.MKV {
		t.Errorf("container %v", h.m.p.F.VCont)
	}
	h.m.setFocus(secCodec)
	h.press("right") // H.264
	if h.m.p.F.VCodec != media.H264 {
		t.Errorf("codec %v", h.m.p.F.VCodec)
	}
	if !h.m.p.Reencode {
		t.Error("the request does not say it re-encodes")
	}
	h.wantScreen(".mkv")
}

func TestDownloadProgressAndDone(t *testing.T) {
	h := fetched(t, okTools())
	h.deliver(tea.WindowSizeMsg{Width: 130, Height: 50}) // wide: the drawer stands beside the form
	dir := h.m.p.Dir
	h.press("enter") // focus is on Download
	if len(h.be.submits) != 1 {
		t.Fatalf("%d submits", len(h.be.submits))
	}
	req := h.be.submits[0]
	if req.Dir != dir || req.Name != "Me at the zoo" || req.Mode != media.Muxed {
		t.Errorf("request %+v", req)
	}
	h.flush()
	h.wantScreen("Waiting for a free slot…")
	h.wantScreen("Downloads")

	up := h.be.updates[0]
	up(engine.Status{Phase: engine.Downloading, Fraction: 0.42, Done: 12_300_000, Total: 45_100_000, Speed: 3_400_000})
	h.flush()
	h.wantScreen(" 42%")
	h.wantScreen("12.3 / 45.1 MB · 3.4 MB/s")

	up(engine.Status{Phase: engine.Processing, Fraction: -1})
	h.flush()
	h.wantScreen("Processing…")

	up(engine.Status{Phase: engine.Done, Fraction: 1, Total: 45_100_000, Outputs: []string{dir + "/Me at the zoo.mp4"}})
	h.flush()
	h.wantScreen("Done · 45.1 MB")
	if j := h.m.jobs[0]; j.Running() || j.First == "" {
		t.Errorf("job %+v", j)
	}
	// A finished job is removed with x, once the list has the keyboard.
	h.m.setFocus(secJobs)
	h.press("x")
	if len(h.m.jobs) != 0 {
		t.Error("the finished job stays")
	}
}

func TestDownloadFailed(t *testing.T) {
	h := fetched(t, okTools())
	h.deliver(tea.WindowSizeMsg{Width: 130, Height: 50})
	h.press("enter")
	h.be.updates[0](engine.Status{Phase: engine.Failed, Fraction: -1, Err: errors.New("The network went away.")})
	h.flush()
	h.wantScreen("Failed")
	h.wantScreen("The network went away.")
}

func TestCancelDownload(t *testing.T) {
	h := fetched(t, okTools())
	h.press("enter")
	h.flush()
	h.be.updates[0](engine.Status{Phase: engine.Downloading, Fraction: 0.1, Done: 1, Total: 10})
	h.flush()
	h.m.setFocus(secJobs)
	h.press("x")
	if !h.be.handles[0].isCanceled() {
		t.Fatal("the job was not canceled")
	}
	h.be.updates[0](engine.Status{Phase: engine.Canceled, Fraction: -1})
	h.flush()
	h.wantScreen("Canceled")
	if h.m.running() != 0 {
		t.Error("a job still runs")
	}
}

func TestQuitAsksWhileDownloading(t *testing.T) {
	h := fetched(t, okTools())
	h.press("enter")
	h.flush()
	h.be.updates[0](engine.Status{Phase: engine.Downloading, Fraction: 0.5, Done: 5, Total: 10})
	h.flush()

	h.press("ctrl+c")
	if h.quit || !h.m.confirm {
		t.Fatalf("quit %v, confirm %v", h.quit, h.m.confirm)
	}
	h.wantScreen("still running. Quit and cancel them?")
	h.press("n")
	if h.quit || h.m.confirm {
		t.Fatalf("n: quit %v, confirm %v", h.quit, h.m.confirm)
	}
	h.press("ctrl+c")
	h.press("y")
	if !h.quit {
		t.Error("y did not quit")
	}
}

func TestQuitWithoutDownloads(t *testing.T) {
	h := fetched(t, okTools())
	h.m.setFocus(secMode)
	h.press("q")
	if !h.quit {
		t.Error("q did not quit")
	}
	h2 := fetched(t, okTools())
	h2.press("ctrl+c")
	if !h2.quit {
		t.Error("Ctrl+C did not quit")
	}
}

func TestQTypesInTextFields(t *testing.T) {
	be := &fakeBackend{tools: okTools(), info: testInfo()}
	h := newHarness(t, be, options{})
	h.run(h.m.Init())
	h.typeText("quit?")
	if h.quit || h.m.url.Value() != "quit?" {
		t.Errorf("quit %v, value %q", h.quit, h.m.url.Value())
	}
}

func TestWithoutFFmpegOptionsAreDimmed(t *testing.T) {
	tools := okTools()
	tools.FFmpeg = false
	h := fetched(t, tools)
	p := h.m.p

	// The form fell back to what needs no ffmpeg: a stream with sound in
	// the container it comes in.
	if p.NeedFF || p.PlanErr != "" {
		t.Fatalf("the starting choice needs ffmpeg: %q %q", p.FFWhy, p.PlanErr)
	}
	if got := p.F.Video; got != "18" {
		t.Errorf("video %s, want 18 (360p with sound)", got)
	}
	// The best resolutions are off, with the reason.
	var off []string
	for _, g := range p.Groups {
		if g.Off {
			off = append(off, g.Label)
			if !strings.Contains(g.Tip, "needs ffmpeg") || !strings.Contains(g.Tip, "Press i") {
				t.Errorf("%s: tip %q", g.Label, g.Tip)
			}
		}
	}
	if len(off) != 3 { // 2160p60, 1080p60, 720p; 360p has the muxed stream
		t.Errorf("dimmed resolutions: %v", off)
	}
	// Mode "Separate files" needs ffmpeg when a combined file is wanted... it
	// does not here, so the dimming is per choice, not per mode.
	h.m.setFocus(secVideo)
	if h.m.sub != 0 {
		t.Fatalf("sub %d", h.m.sub)
	}
	h.press("left") // from 360p toward 720p: dimmed, so the choice stays and the reason shows
	if p.F.Video != "18" {
		t.Errorf("a dimmed choice was taken: %s", p.F.Video)
	}
	if !strings.Contains(h.m.flash, "needs ffmpeg") {
		t.Errorf("flash %q", h.m.flash)
	}
	h.wantScreen("needs ffmpeg")
	// The styled row shows it in the color of what is unavailable.
	r, g, b, _ := h.m.pal.off.RGBA()
	if off := fmt.Sprintf("38;2;%d;%d;%d", r>>8, g>>8, b>>8); !strings.Contains(h.m.render(), off) {
		t.Error("dimmed chips are not dimmed")
	}
	// The header says so.
	h.wantScreen("ffmpeg not found")
	// Download is refused for nothing here, but converting is dimmed:
	h.m.setFocus(secCodec)
	for _, c := range h.m.rows(secCodec)[0].chips[1:] {
		// The stream is H.264: saying so again converts nothing.
		if c.off == (c.label == "H.264") {
			t.Errorf("codec %q: dimmed is %v", c.label, c.off)
		}
	}
	// The Original choice is not.
	if h.m.rows(secCodec)[0].chips[0].off {
		t.Error("keeping the codec needs no ffmpeg")
	}
}

func TestInstallingFFmpegLiftsTheDimming(t *testing.T) {
	tools := okTools()
	tools.FFmpeg = false
	h := fetched(t, tools)
	h.be.canFF = true
	h.be.hints = []installHint{{Manager: "Homebrew", Command: "brew install yt-dlp ffmpeg"}}
	h.m.setFocus(secMode)
	h.press("i")
	h.wantScreen("Install ffmpeg")
	h.wantScreen("$ brew install ffmpeg")
	h.be.installFn = func(ctx context.Context, ffmpeg bool, progress func(setupProgress)) error {
		progress(setupProgress{Step: "Downloading ffmpeg", Done: 5, Total: 10})
		h.be.setTools(okTools())
		return nil
	}
	h.press("enter")
	h.flush()
	if len(h.be.installs) != 1 || !h.be.installs[0] {
		t.Fatalf("installs %v", h.be.installs)
	}
	if h.m.set.open {
		t.Error("the install screen stays open")
	}
	for _, g := range h.m.p.Groups {
		if g.Off {
			t.Errorf("%s is still dimmed", g.Label)
		}
	}
	h.wantNoScreen("ffmpeg not found")
}

func TestSetupWhenYTDLPIsMissing(t *testing.T) {
	be := &fakeBackend{
		tools: toolset{},
		canYT: true, canFF: true,
		hints: []installHint{
			{Manager: "Homebrew", Command: "brew install yt-dlp ffmpeg"},
			{Manager: "pipx", Command: "pipx install yt-dlp", Note: "pipx installs yt-dlp only."},
		},
	}
	h := newHarness(t, be, options{Version: "1.0.0"})
	h.run(h.m.Init())
	for _, want := range []string{"Almost ready", "Homebrew", "pipx", "$ brew install yt-dlp ffmpeg", "Install for me", "I've installed it", "yt-dlp not found"} {
		h.wantScreen(want)
	}
	h.press("right")
	h.wantScreen("$ pipx install yt-dlp")
	h.wantScreen("pipx installs yt-dlp only.")

	release := make(chan struct{})
	be.installFn = func(ctx context.Context, ffmpeg bool, progress func(setupProgress)) error {
		progress(setupProgress{Step: "Downloading yt-dlp", Done: 3_100_000, Total: 12_400_000})
		<-release
		be.setTools(okTools())
		return nil
	}
	_, cmd := h.m.Update(keyMsg("enter"))
	if !h.m.set.running {
		t.Fatal("not installing")
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- batchInstall(cmd) }()
	for i := 0; i < 100 && len(h.sentCopy()) == 0; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	h.flush() // the progress
	h.wantScreen("Downloading yt-dlp · 3.1 / 12.4 MB")
	close(release)
	h.deliver(<-done)
	if len(be.installs) != 1 || !be.installs[0] {
		t.Errorf("installs %v: ffmpeg should come along by default", be.installs)
	}
	if h.m.set.running || !h.m.tools.YTDLP {
		t.Fatalf("running %v, tools %+v, err %q", h.m.set.running, h.m.tools, h.m.set.err)
	}
	h.wantScreen("Paste a YouTube link")
	h.wantNoScreen("Almost ready")
}

func TestSetupInstallFails(t *testing.T) {
	be := &fakeBackend{canYT: true, hints: []installHint{{Manager: "pip", Command: "python3 -m pip install yt-dlp"}}}
	be.installFn = func(context.Context, bool, func(setupProgress)) error { return errors.New("No network.") }
	h := newHarness(t, be, options{})
	h.press("enter")
	h.flush()
	h.wantScreen("No network.")
	h.wantScreen("Try again")
}

func TestUpdateNoticeInTheHeader(t *testing.T) {
	be := &fakeBackend{tools: okTools()}
	called := false
	h := newHarness(t, be, options{Version: "1.0.0", Updates: func() string { called = true; return "v1.1.0" }})
	h.run(h.m.Init())
	if !called {
		t.Fatal("the update check did not run")
	}
	h.wantScreen("v1.1.0 is out. Run vidego-tui update to get it.")
	h.wantScreen("Vidego v1.0.0")
}

func TestNarrowTerminalsReflow(t *testing.T) {
	h := fetched(t, okTools())
	h.press("enter")
	h.flush()
	for _, size := range [][2]int{{80, 24}, {60, 20}, {44, 12}, {120, 40}, {200, 50}} {
		h.m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		scr := h.m.render()
		lines := strings.Split(scr, "\n")
		if len(lines) != size[1] {
			t.Errorf("%dx%d: %d lines", size[0], size[1], len(lines))
		}
		for i, l := range lines {
			if w := ansi.StringWidth(l); w > size[0] {
				t.Errorf("%dx%d: line %d is %d wide: %q", size[0], size[1], i, w, ansi.Strip(l))
			}
		}
		// Whatever has focus is on screen.
		if !strings.Contains(ansi.Strip(scr), "Download") {
			t.Errorf("%dx%d: the focused Download button is not visible:\n%s", size[0], size[1], ansi.Strip(scr))
		}
	}
	h.m.Update(tea.WindowSizeMsg{Width: 30, Height: 8})
	h.wantScreen("bigger")
}

func TestTabWalksTheSections(t *testing.T) {
	h := fetched(t, okTools())
	h.m.setFocus(secLink)
	var seen []section
	for i := 0; i < 12; i++ {
		seen = append(seen, h.m.focus)
		h.press("tab")
	}
	want := []section{secLink, secMode, secVideo, secAudio, secContainer, secCodec, secMeta, secName, secFolder, secDownload, secDownload}
	if !reflect.DeepEqual(seen[:len(want)-1], want[:len(want)-1]) {
		t.Errorf("order %v", seen)
	}
	h.press("shift+tab")
	if h.m.focus != secFolder {
		t.Errorf("shift+tab: %v", h.m.focus)
	}
}

func TestHelp(t *testing.T) {
	h := fetched(t, okTools())
	h.m.setFocus(secMode)
	h.press("?")
	h.wantScreen("Tab / Shift+Tab")
	h.press("x") // any key closes it
	h.wantNoScreen("Tab / Shift+Tab")
}

func TestMouse(t *testing.T) {
	h := fetched(t, okTools())
	h.m.render()
	// Find the "Separate files" chip on screen and click it.
	lines := strings.Split(ansi.Strip(h.m.render()), "\n")
	var x, y int
	for i, l := range lines {
		if k := strings.Index(l, "Separate files"); k >= 0 {
			x, y = k+2, i
		}
	}
	if x == 0 {
		t.Fatalf("no chip:\n%s", strings.Join(lines, "\n"))
	}
	h.deliver(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	if h.m.p.F.Mode != media.Separate || h.m.focus != secMode {
		t.Errorf("mode %v, focus %v", h.m.p.F.Mode, h.m.focus)
	}
	h.deliver(tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	if h.m.follow {
		t.Error("the wheel should stop following the focus")
	}
}

func TestPrefsAreSavedAndRestored(t *testing.T) {
	var saved []prefs
	be := &fakeBackend{tools: okTools(), info: testInfo()}
	h := newHarness(t, be, options{Save: func(p prefs) { saved = append(saved, p) }})
	h.m.url.SetValue("x")
	h.run(h.m.fetch())
	h.m.setFocus(secContainer)
	h.press("right")
	if len(saved) == 0 || saved[len(saved)-1].VContainer != "mkv" {
		t.Fatalf("saved %+v", saved)
	}
	// A new run starts from them.
	be2 := &fakeBackend{tools: okTools(), info: testInfo()}
	h2 := newHarness(t, be2, options{Prefs: saved[len(saved)-1]})
	h2.m.url.SetValue("x")
	h2.run(h2.m.fetch())
	if h2.m.p.F.VCont != media.MKV {
		t.Errorf("container %v", h2.m.p.F.VCont)
	}
}

// ---- pictures

func pngServer(t *testing.T) *httptest.Server {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 64, 36))
	for y := 0; y < 36; y++ {
		for x := 0; x < 64; x++ {
			img.SetNRGBA(x, y, color.NRGBA{uint8(x * 4), uint8(y * 7), 90, 255})
		}
	}
	var buf bytes.Buffer
	png.Encode(&buf, img)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(buf.Bytes()) }))
	t.Cleanup(srv.Close)
	return srv
}

func withThumb(t *testing.T, mode imageMode) *harness {
	srv := pngServer(t)
	info := testInfo()
	info.Thumbnail = srv.URL + "/t.png"
	be := &fakeBackend{tools: okTools(), info: info}
	h := newHarness(t, be, options{Images: mode, HTTP: srv.Client()})
	h.m.url.SetValue("x")
	h.run(h.m.fetch())
	if h.m.pic.img == nil {
		t.Fatal("the thumbnail did not load")
	}
	return h
}

func TestThumbnailImage(t *testing.T) {
	h := withThumb(t, imagesAuto)
	v := h.m.View()
	if len(v.Images) != 1 {
		t.Fatalf("%d images in the view, want 1", len(v.Images))
	}
	img := v.Images[0]
	cols, rows, _ := h.m.thumbBox()
	if img.Width != cols || img.Height != rows || img.Image != h.m.pic.img {
		t.Errorf("image box %dx%d, want %dx%d", img.Width, img.Height, cols, rows)
	}
	// The box sits on the blank cells the body leaves for it.
	lines := strings.Split(ansi.Strip(h.m.render()), "\n")
	if img.Y < 0 || img.Y+rows > len(lines) || strings.TrimSpace(ansi.Cut(lines[img.Y], img.X, img.X+cols)) != "" {
		t.Errorf("the image at %d,%d covers text", img.X, img.Y)
	}
	if img.Clip == nil || img.Clip.Min.Y != h.m.bodyTop || img.Clip.Max.Y != h.m.bodyTop+h.m.bodyH {
		t.Errorf("clip %v, want the body's rows", img.Clip)
	}
	// Scrolling moves it with the text, in a window too short for the page.
	h.deliver(tea.WindowSizeMsg{Width: 100, Height: 20})
	h.m.follow = false
	h.m.scroll = 0
	y := h.m.View().Images[0].Y
	h.m.scroll = 2
	if v := h.m.View(); len(v.Images) != 1 || v.Images[0].Y != y-2 || h.m.scroll != 2 {
		t.Errorf("scrolled image at row %d, want %d (scroll %d)", v.Images[0].Y, y-2, h.m.scroll)
	}
	// Square cells reshape the box.
	h.deliver(tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 10})
	if c, r, _ := h.m.thumbBox(); float64(c)/float64(r) > float64(cols)/float64(rows)*0.75 {
		t.Errorf("square cells: box %dx%d, was %dx%d", c, r, cols, rows)
	}
	// The help screen hides it.
	h.m.help = true
	if v := h.m.View(); len(v.Images) != 0 {
		t.Error("the picture shows over the help")
	}
	h.m.help = false
	// Loading another video drops it until the new one comes.
	h.m.pic.img = nil
	if v := h.m.View(); len(v.Images) != 0 {
		t.Error("an old picture stays")
	}
}

func TestThumbnailNone(t *testing.T) {
	srv := pngServer(t)
	info := testInfo()
	info.Thumbnail = srv.URL
	be := &fakeBackend{tools: okTools(), info: info}
	h := newHarness(t, be, options{Images: imagesNone, HTTP: srv.Client()})
	h.m.url.SetValue("x")
	h.run(h.m.fetch())
	if h.m.pic.img != nil {
		t.Error("a picture was fetched")
	}
	if v := h.m.View(); len(v.Images) != 0 {
		t.Error("a picture is in the view")
	}
	h.wantScreen("No picture")
}

func TestThumbnailStackedWhenNarrow(t *testing.T) {
	h := withThumb(t, imagesAuto)
	h.deliver(tea.WindowSizeMsg{Width: 50, Height: 40})
	if _, _, stacked := h.m.thumbBox(); !stacked {
		t.Error("a 50 column terminal should stack the picture above the text")
	}
	h.wantScreen("Me at the zoo")
}

func TestPasteAlinkWhileOnTheForm(t *testing.T) {
	h := fetched(t, okTools())
	h.m.setFocus(secMode)
	h.deliver(tea.PasteMsg{Content: "https://youtu.be/other\n"})
	if h.m.url.Value() != "https://youtu.be/other" || len(h.be.probes) != 2 {
		t.Errorf("link %q, probes %v", h.m.url.Value(), h.be.probes)
	}
	// Into a field, it is text.
	h.m.setFocus(secName)
	h.m.name.SetValue("")
	h.deliver(tea.PasteMsg{Content: "naïve cut"})
	if h.m.p.Name != "naïve cut" {
		t.Errorf("name %q", h.m.p.Name)
	}
}

func TestNameWithSlashIsRefused(t *testing.T) {
	h := fetched(t, okTools())
	h.m.setFocus(secName)
	h.m.name.SetValue("a/b")
	h.m.formChanged(secName)
	h.m.setFocus(secDownload)
	h.press("enter")
	if len(h.be.submits) != 0 {
		t.Error("a bad name was submitted")
	}
	h.wantScreen("can't contain")
}

// ---- metadata

// metaInfo is testInfo with what a music video knows.
func metaInfo() *media.Info {
	in := testInfo()
	in.Title = "Song (Official Video)"
	in.Track, in.Artist, in.Album, in.Genre = "Song", "The Band", "The Album", "Rock"
	in.ReleaseYear = 2019
	in.Cover = "https://example.invalid/cover.jpg"
	in.Duration = 200 * time.Second
	in.Chapters = []media.Chapter{{Start: 0, Title: "Intro"}, {Start: 5 * time.Second, Title: "Verse"}}
	return in
}

func metaHarness(t *testing.T, tools toolset, o options) *harness {
	t.Helper()
	be := &fakeBackend{tools: tools, info: metaInfo()}
	h := newHarness(t, be, o)
	h.m.url.SetValue("https://youtu.be/abc")
	h.run(h.m.fetch())
	if h.m.p == nil {
		t.Fatalf("nothing loaded: %q", h.m.fetchErr)
	}
	return h
}

// metaOn focuses the Metadata section and switches writing on.
func metaOn(h *harness) {
	h.m.setFocus(secMeta)
	h.press("space")
}

func typeIn(h *harness, s string) { h.typeText(s) }

// stopOn walks the section's stops until the item is under the focus.
func stopOn(t *testing.T, h *harness, want metaItem) {
	t.Helper()
	h.m.setFocus(secMeta)
	for i, it := range h.m.metaItems() {
		if it == want {
			h.m.metaStop(i)
			return
		}
	}
	t.Fatalf("no stop %+v in %+v", want, h.m.metaItems())
}

func TestMetaOffByDefault(t *testing.T) {
	h := metaHarness(t, okTools(), options{})
	h.wantScreen("Write metadata")
	h.wantNoScreen("Album artist")
	h.wantNoScreen("Chapters")
	if h.m.p.Cur.Meta != nil {
		t.Errorf("the request carries %+v", h.m.p.Cur.Meta)
	}
}

func TestMetaToggleOnPrefills(t *testing.T) {
	var saved []prefs
	h := metaHarness(t, okTools(), options{Save: func(p prefs) { saved = append(saved, p) }})
	metaOn(h)
	for _, want := range []string{"[x] Write metadata", "Title", "Artist", "Album", "Genre", "Year", "Track", "Comment",
		"Embed the thumbnail as cover art", "Chapters", "Intro", "Verse", "0:05"} {
		h.wantScreen(want)
	}
	if h.m.tagIn[media.TagTitle].Value() != "Song" || h.m.tagIn[media.TagArtist].Value() != "The Band" ||
		h.m.tagIn[media.TagYear].Value() != "2019" || h.m.tagIn[media.TagGenre].Value() != "Rock" {
		t.Errorf("fields: %q %q %q", h.m.tagIn[media.TagTitle].Value(), h.m.tagIn[media.TagArtist].Value(), h.m.tagIn[media.TagYear].Value())
	}
	m := h.m.p.Cur.Meta
	if m == nil || m.Title != "Song" || !m.Cover || len(m.Chapters) != 2 || m.Chapters[1].Start != 5*time.Second {
		t.Errorf("request meta %+v", m)
	}
	if len(saved) == 0 || !saved[len(saved)-1].Meta {
		t.Errorf("saved %+v", saved)
	}
	// Space again switches it off, and the request carries none.
	h.press("space")
	if h.m.p.Cur.Meta != nil {
		t.Error("meta stays in the request when off")
	}
}

func TestMetaRememberedAcrossRuns(t *testing.T) {
	h := metaHarness(t, okTools(), options{Prefs: prefs{Set: true, Meta: true}})
	if !h.m.p.MetaOn || h.m.p.Cur.Meta == nil {
		t.Error("the saved setting was not restored")
	}
	h.m.setFocus(secMeta)
	h.wantScreen("[x] Write metadata")
}

func TestMetaWAVHidesAlbumArtistAndShowsTheNote(t *testing.T) {
	h := metaHarness(t, okTools(), options{})
	metaOn(h)
	h.wantScreen("Album artist")
	h.m.setFocus(secMode)
	h.press("right", "right", "right") // Audio only
	h.m.setFocus(secContainer)
	for i := 0; i < 6 && h.m.p.F.ACont != media.WAV; i++ {
		h.press("right")
	}
	if h.m.p.F.ACont != media.WAV {
		t.Fatalf("container %v", h.m.p.F.ACont)
	}
	h.m.setFocus(secMeta)
	h.wantNoScreen("Album artist")
	h.wantScreen("WAV keeps no album artist, chapters or cover.")
	h.wantNoScreen("Embed the thumbnail")
	h.wantNoScreen("No chapters.")
	h.wantScreen("Genre")
}

func TestMetaChapterAddEditRemove(t *testing.T) {
	h := metaHarness(t, okTools(), options{})
	metaOn(h)
	stopOn(t, h, metaItem{kind: mkChapters})
	h.press("a") // after the last (0:05): half a minute on
	if n := len(h.m.p.Chapters); n != 3 || h.m.p.Chapters[2].Start != "0:35" {
		t.Fatalf("rows %d, %+v", n, h.m.p.Chapters)
	}
	if it := h.m.metaCur(); it.kind != mkChapter || it.row != 2 {
		t.Fatalf("the new row does not have the keys: %+v", it)
	}
	// Edit: Enter, replace the start, Tab to the title, type one.
	h.press("enter")
	if h.m.metaEdit != 1 {
		t.Fatal("not editing")
	}
	h.m.chIn[2][0].SetValue("")
	h.typeText("1:10")
	h.press("tab")
	h.typeText("Bridge a x r") // letters that are keys on a row are text here
	h.m.formChanged(secMeta)
	h.press("esc")
	if h.m.metaEdit != 0 {
		t.Error("Esc did not leave the field")
	}
	r := h.m.p.Chapters[2]
	if r.Start != "1:10" || r.Title != "Bridge a x r" {
		t.Fatalf("row %+v", r)
	}
	cs := h.m.p.Cur.Meta.Chapters
	if len(cs) != 3 || cs[2].Start != 70*time.Second || cs[2].Title != "Bridge a x r" {
		t.Errorf("request chapters %+v", cs)
	}
	h.wantScreen("Bridge a x r")
	// Remove the first row.
	stopOn(t, h, metaItem{kind: mkChapter, row: 0})
	h.press("x")
	if len(h.m.p.Chapters) != 2 || h.m.p.Chapters[0].Title != "Verse" {
		t.Errorf("rows after remove %+v", h.m.p.Chapters)
	}
	// Remove all, then the list says so, and r brings back the video's.
	for len(h.m.p.Chapters) > 0 {
		stopOn(t, h, metaItem{kind: mkChapter, row: 0})
		h.press("x")
	}
	h.wantScreen("No chapters.")
	stopOn(t, h, metaItem{kind: mkChapters})
	h.press("r")
	if len(h.m.p.Chapters) != 2 || h.m.p.Chapters[0].Title != "Intro" {
		t.Errorf("reset: %+v", h.m.p.Chapters)
	}
}

func TestMetaKeysTypeIntoFields(t *testing.T) {
	h := metaHarness(t, okTools(), options{})
	metaOn(h)
	stopOn(t, h, metaItem{kind: mkTag, field: media.TagComment})
	h.m.tagIn[media.TagComment].SetValue("")
	h.typeText("a x r q ? i")
	if h.quit || h.m.help || h.m.set.open {
		t.Fatal("a typed letter acted as a command")
	}
	if got := h.m.p.Tags.Comment; got != "a x r q ? i" {
		t.Errorf("comment %q", got)
	}
	if len(h.m.p.Chapters) != 2 {
		t.Error("a typed letter changed the chapters")
	}
}

func TestMetaBadYearBlocksDownload(t *testing.T) {
	h := metaHarness(t, okTools(), options{})
	metaOn(h)
	stopOn(t, h, metaItem{kind: mkTag, field: media.TagYear})
	h.m.tagIn[media.TagYear].SetValue("")
	h.typeText("20x4")
	if h.m.p.PlanErr != "The year must be like 2024 or 2024-05-17." {
		t.Fatalf("plan error %q", h.m.p.PlanErr)
	}
	h.press("enter")
	if len(h.be.submits) != 0 {
		t.Error("a bad year was submitted")
	}
	h.wantScreen("The year must be like 2024")
	// Fixed, it goes.
	h.m.tagIn[media.TagYear].SetValue("2020")
	h.m.formChanged(secMeta)
	h.press("enter")
	if len(h.be.submits) != 1 {
		t.Fatalf("submits %d, plan error %q", len(h.be.submits), h.m.p.PlanErr)
	}
}

func TestMetaBadChapterStartBlocksDownload(t *testing.T) {
	h := metaHarness(t, okTools(), options{})
	metaOn(h)
	stopOn(t, h, metaItem{kind: mkChapter, row: 1})
	h.press("enter")
	h.m.chIn[1][0].SetValue("soon")
	h.m.formChanged(secMeta)
	h.press("esc")
	if !strings.HasPrefix(h.m.p.PlanErr, "Chapter 2: ") {
		t.Fatalf("plan error %q", h.m.p.PlanErr)
	}
	h.press("enter")
	if len(h.be.submits) != 0 {
		t.Error("a bad chapter was submitted")
	}
}

func TestMetaSubmittedRequestCarriesEdits(t *testing.T) {
	h := metaHarness(t, okTools(), options{})
	metaOn(h)
	stopOn(t, h, metaItem{kind: mkTag, field: media.TagAlbum})
	h.m.tagIn[media.TagAlbum].SetValue("")
	h.typeText("Live")
	stopOn(t, h, metaItem{kind: mkCover})
	h.press("space") // cover off
	h.m.setFocus(secDownload)
	h.press("enter")
	if len(h.be.submits) != 1 {
		t.Fatalf("submits %d: %q", len(h.be.submits), h.m.p.PlanErr)
	}
	m := h.be.submits[0].Meta
	if m == nil || m.Album != "Live" || m.Cover || m.Title != "Song" || len(m.Chapters) != 2 {
		t.Errorf("submitted meta %+v", m)
	}
}

func TestMetaEditsStayUntilTheNextLoad(t *testing.T) {
	h := metaHarness(t, okTools(), options{})
	metaOn(h)
	stopOn(t, h, metaItem{kind: mkTag, field: media.TagGenre})
	h.m.tagIn[media.TagGenre].SetValue("")
	h.typeText("Jazz")
	h.m.setFocus(secMode)
	h.press("right") // another mode: the edit stays
	if h.m.p.Tags.Genre != "Jazz" || h.m.tagIn[media.TagGenre].Value() != "Jazz" {
		t.Errorf("genre %q", h.m.p.Tags.Genre)
	}
	h.m.url.SetValue("https://youtu.be/other")
	h.run(h.m.fetch())
	if h.m.tagIn[media.TagGenre].Value() != "Rock" {
		t.Errorf("a new load keeps the old edit: %q", h.m.tagIn[media.TagGenre].Value())
	}
	if !h.m.p.MetaOn {
		t.Error("the switch is forgotten on a new load")
	}
}

func TestMetaDimWithoutFFmpeg(t *testing.T) {
	tools := okTools()
	tools.FFmpeg = false
	h := metaHarness(t, tools, options{Prefs: prefs{Set: true, Meta: true}})
	h.m.setFocus(secMeta)
	h.wantScreen("Write metadata")
	h.wantScreen("Writing tags needs ffmpeg. Press i to see how to install ffmpeg.")
	h.wantNoScreen("Album artist")
	if h.m.p.Cur.Meta != nil {
		t.Error("the request carries meta without ffmpeg")
	}
	h.press("space")
	if h.m.p.MetaOn == false && !h.m.p.FFmpeg && h.m.flash == "" {
		t.Error("no reason given")
	}
	if !strings.Contains(h.m.flash, "Writing tags needs ffmpeg.") {
		t.Errorf("flash %q", h.m.flash)
	}
	if h.m.p.Cur.Meta != nil {
		t.Error("the switch took effect without ffmpeg")
	}
	if !strings.Contains(h.m.render(), "\x1b[") {
		t.Error("not styled")
	}
}

func TestMetaReachableAndReflows(t *testing.T) {
	h := metaHarness(t, okTools(), options{})
	metaOn(h)
	h.m.setFocus(secMeta)
	h.m.metaStop(0)
	seen := map[metaKind]int{}
	for i := 0; i < 20 && h.m.focus == secMeta; i++ {
		seen[h.m.metaCur().kind]++
		for _, size := range [][2]int{{80, 24}, {44, 12}, {120, 40}} {
			h.m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
			for j, l := range strings.Split(h.m.render(), "\n") {
				if w := ansi.StringWidth(l); w > size[0] {
					t.Fatalf("%dx%d line %d is %d wide: %q", size[0], size[1], j, w, ansi.Strip(l))
				}
			}
		}
		h.press("tab")
	}
	if seen[mkToggle] != 1 || seen[mkTag] != 8 || seen[mkCover] != 1 || seen[mkChapters] != 1 || seen[mkChapter] != 2 {
		t.Errorf("Tab stops %v", seen)
	}
	if h.m.focus != secName {
		t.Errorf("Tab did not leave the section: %v", h.m.focus)
	}
	h.press("shift+tab")
	if h.m.focus != secMeta || h.m.metaCur().kind != mkChapter {
		t.Errorf("Shift+Tab back: %v %+v", h.m.focus, h.m.metaCur())
	}
}

func TestMetaMouse(t *testing.T) {
	h := metaHarness(t, okTools(), options{})
	click := func(text string) {
		t.Helper()
		h.m.render()
		for y, l := range strings.Split(ansi.Strip(h.m.render()), "\n") {
			if x := strings.Index(l, text); x >= 0 {
				h.deliver(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
				return
			}
		}
		t.Fatalf("no %q on screen:\n%s", text, h.screen())
	}
	click("Write metadata")
	if !h.m.p.MetaOn || h.m.focus != secMeta {
		t.Fatalf("the click did not switch it on: %v %v", h.m.p.MetaOn, h.m.focus)
	}
	click("Genre")
	if it := h.m.metaCur(); it.kind != mkTag || it.field != media.TagGenre {
		t.Errorf("stop %+v", it)
	}
	click("Verse")
	if it := h.m.metaCur(); it.kind != mkChapter || it.row != 1 || h.m.metaEdit != 2 {
		t.Errorf("stop %+v edit %d", it, h.m.metaEdit)
	}
}

// Esc takes the keyboard back to the link from anywhere in the form, and
// the legend at the bottom left says what the keys do there.
func TestEscBackAndLegend(t *testing.T) {
	h := fetched(t, okTools())
	h.m.setFocus(secContainer)
	lines := strings.Split(h.screen(), "\n")
	last := lines[len(lines)-1]
	for _, want := range []string{"←→  choose", "↑↓  move", "tab  next section", "esc  to the link"} {
		if !strings.Contains(last, want) {
			t.Errorf("legend %q lacks %q", last, want)
		}
	}
	if !strings.HasPrefix(last, "  ←→") {
		t.Errorf("the legend is not at the bottom left: %q", last)
	}
	h.press("esc")
	if h.m.focus != secLink {
		t.Errorf("focus %v after Esc, want the link", h.m.focus)
	}
	// On the link, Esc while loading cancels the fetch instead.
	lines = strings.Split(h.screen(), "\n")
	if last := lines[len(lines)-1]; !strings.Contains(last, "fetch") || strings.Contains(last, "to the link") {
		t.Errorf("link legend %q", last)
	}
}

// Fetching the link of the video on screen again reads nothing.
func TestFetchSameLinkAgain(t *testing.T) {
	h := fetched(t, okTools())
	h.m.setFocus(secLink)
	h.press("enter")
	if len(h.be.probes) != 1 || h.m.probing {
		t.Errorf("probes %v, probing %v", h.be.probes, h.m.probing)
	}
	h.wantScreen("This video is already loaded.")
	// The page's own address of the video counts as the same link.
	h.m.url.SetValue(h.m.p.Info.URL)
	h.press("enter")
	if len(h.be.probes) != 1 {
		t.Errorf("the video's page address was fetched again: %v", h.be.probes)
	}
	h.m.url.SetValue("https://youtu.be/other")
	h.press("enter")
	if len(h.be.probes) != 2 {
		t.Errorf("another link was not fetched: %v", h.be.probes)
	}
}

// The download running can't start again with the same options; once it
// is done, Download asks first.
func TestDuplicateDownload(t *testing.T) {
	h := fetched(t, okTools())
	h.press("enter", "enter", "enter") // focus is on Download
	if len(h.be.submits) != 1 {
		t.Fatalf("%d submits for three presses", len(h.be.submits))
	}
	h.wantScreen(dupRunningMsg)
	// Other options are another download.
	h.m.setFocus(secAudio)
	h.press("left")
	h.m.setFocus(secDownload)
	h.press("enter")
	if len(h.be.submits) != 2 {
		t.Fatalf("another audio stream was refused: %d submits", len(h.be.submits))
	}
	h.m.setFocus(secAudio)
	h.press("right")

	// Done: asked first; Esc keeps it from starting, Enter starts it.
	h.be.updates[0](engine.Status{Phase: engine.Done, Fraction: 1, Outputs: []string{"/tmp/x.mp4"}})
	h.flush()
	h.m.setFocus(secDownload)
	h.press("enter")
	if !h.m.ask || len(h.be.submits) != 2 {
		t.Fatalf("ask %v, %d submits", h.m.ask, len(h.be.submits))
	}
	h.wantScreen("Download again?")
	h.wantScreen("You already downloaded")
	if v := h.m.View(); len(v.Images) != 0 {
		t.Error("pictures show through the question")
	}
	h.press("esc")
	if h.m.ask || len(h.be.submits) != 2 {
		t.Fatalf("Esc: ask %v, %d submits", h.m.ask, len(h.be.submits))
	}
	h.press("enter", "enter")
	if h.m.ask || len(h.be.submits) != 3 {
		t.Errorf("Enter: ask %v, %d submits", h.m.ask, len(h.be.submits))
	}
}

// In a narrow terminal a line above the keys stands for the drawer, and d
// opens it over the form; Esc closes it.
func TestDrawerNarrow(t *testing.T) {
	h := fetched(t, okTools())
	h.deliver(tea.WindowSizeMsg{Width: 90, Height: 34})
	h.press("enter")
	h.be.updates[0](engine.Status{Phase: engine.Downloading, Fraction: 0.42, Done: 12_300_000, Total: 45_100_000, Speed: 3_400_000})
	h.flush()
	h.wantScreen("↓ Me at the zoo 42% · 3.4 MB/s")
	h.wantScreen(" d  downloads")
	h.m.setFocus(secMode)
	h.press("d")
	if h.m.focus != secJobs || !h.m.drawerOpen() {
		t.Fatalf("d: focus %v", h.m.focus)
	}
	for _, s := range []string{"DOWNLOADING", "Me at the zoo", "Video + Audio → MP4", "12.3 / 45.1 MB · 3.4 MB/s", " 42%"} {
		h.wantScreen(s)
	}
	h.press("esc")
	if h.m.focus != secMode || h.m.drawerOpen() {
		t.Errorf("Esc: focus %v", h.m.focus)
	}
}

// In a wide terminal the drawer stands beside the form, with the picture of
// each download, and a click selects a card.
func TestDrawerWide(t *testing.T) {
	h := withThumb(t, imagesAuto)
	h.deliver(tea.WindowSizeMsg{Width: 140, Height: 44})
	h.m.setFocus(secDownload)
	h.press("enter")
	h.flush()
	h.screen()
	if h.m.drawerX == 0 {
		t.Fatal("the drawer is not beside the form")
	}
	h.wantScreen("QUEUED")
	v := h.m.View()
	var card *tea.Image
	for i := range v.Images {
		if strings.HasPrefix(v.Images[i].Key, "job-") {
			card = &v.Images[i]
		}
	}
	if card == nil || card.X < h.m.drawerX || card.Clip == nil || card.Clip.Min.X != h.m.drawerX {
		t.Fatalf("card picture %+v, drawer at %d", card, h.m.drawerX)
	}
	h.m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: card.X + 20, Y: card.Y})
	if h.m.focus != secJobs || h.m.selected() != h.m.jobs[0] {
		t.Errorf("click: focus %v", h.m.focus)
	}
	// The form keeps its own width: no line runs under the drawer.
	for _, l := range strings.Split(h.screen(), "\n") {
		if w := ansi.StringWidth(l); w > 140 {
			t.Errorf("a line is %d wide", w)
		}
	}
}
