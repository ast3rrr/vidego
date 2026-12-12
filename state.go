package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/ast3rrr/vidego/internal/core"
	"github.com/ast3rrr/vidego/internal/engine"
	"github.com/ast3rrr/vidego/internal/media"
	"github.com/ast3rrr/vidego/internal/pick"
	"github.com/ast3rrr/vidego/internal/source"
)

// The types the backend speaks in are the core package's, which the
// desktop app and the terminal UI share.
type (
	jobHandle     = core.Job
	installHint   = core.Hint
	setupProgress = core.Progress
	toolset       = core.Tools
)

// backend is everything the app needs from the outside world, so tests run
// without a network, yt-dlp or ffmpeg.
type backend interface {
	// Check looks for the tools (again). It is cheap: file system lookups
	// and at most a yt-dlp --version, never the network.
	Check() toolset
	// Probe reads what a URL offers. Canceling ctx abandons it.
	Probe(ctx context.Context, url string) (source.Provider, *media.Info, error)
	// Submit starts a download. update is called from other goroutines.
	Submit(p source.Provider, req media.Request, update func(engine.Status)) (jobHandle, error)

	// Hints lists ways to install the tools with what this machine has,
	// best first (its package managers, then pip/pipx where Python is
	// there). With ffmpeg, the commands install it too. Cheap: file system
	// lookups only; the result does not change while the app runs.
	Hints(ffmpeg bool) []installHint
	// CanInstall reports what Install can set up on this platform: yt-dlp
	// everywhere, ffmpeg only where a build with published checksums exists.
	CanInstall() (ytdlp, ffmpeg bool)
	// Install downloads yt-dlp (and ffmpeg when asked and CanInstall allows)
	// into the app's data folder, verifies it, and makes Check find it.
	// progress is called from other goroutines; canceling ctx stops it and
	// leaves nothing half-installed.
	Install(ctx context.Context, ffmpeg bool, progress func(setupProgress)) error
}

var (
	modes       = media.Modes()
	reencodeMsg = "Re-encoding takes longer and uses more CPU."
)

// job is one row of the downloads list. All fields are touched on the main
// thread only.
type job struct {
	id    int
	h     jobHandle
	thumb string // the video's picture
	engine.Row
	key string // the request's media.Request.Key
}

// app is the window's state. The view only reads it; everything it shows is
// computed when an input changes, not per frame.
type app struct {
	be     backend
	update func(func()) // runs a function on the main thread (Window.Update)

	// Hooks set by main; tests replace them.
	pickFolder func(current string, done func(path string))
	reveal     func(path string)
	savePrefs  func(prefs)
	// version is the running app's, "v0.1.0"; newVersion a newer release
	// the updater found ("" when none), and checkUpdates opens the update
	// window. checkUpdates is nil in tests and development builds.
	version, newVersion string
	checkUpdates        func()
	// themeSource tells the system which appearance the app picked, for
	// the window controls and menus; nil in tests.
	themeSource func(theme string)

	// Look: the palette of the current frame, and a title bar to assume
	// where the window has none (tests).
	p       *palette
	testBar ui.TitleBar

	home       string
	prefs      prefs
	tools      toolset
	toolsLine  string // "yt-dlp 2026.12.06"
	ffNotFound string // tooltip of the "ffmpeg not found" chip

	// Setup: what the setup screen (yt-dlp missing) and the ffmpeg popover
	// show, computed when the tools change.
	hintsFor     [2]bool        // the (yt-dlp, ffmpeg) state hints were made for
	hintsReady   bool           //
	hints        []installHint  // ways to install yt-dlp (and ffmpeg)
	ffHints      []installHint  // ways to install ffmpeg alone
	hintOpts     []pick.ChipOpt // one chip per hint
	ffHintOpts   []pick.ChipOpt
	hintSel      int
	canYT, canFF bool // what Install can set up here
	ffAlso       bool // the setup screen's "Also install ffmpeg" box
	ffPop        bool // the ffmpeg popover is open
	inst         installState
	copiedAt     time.Time // when Copy last put a command on the clipboard

	// Keys: Fetch from anywhere is Cmd+Enter on a Mac and Shift+Enter
	// elsewhere.
	fetchMod ui.Modifiers
	fetchKey string // the modifier as the Fetch button shows it, before the Return glyph
	urlH     ui.Handle

	// What moves: when the page last turned from idle to loading (or back),
	// and the downloads panel last came or went.
	stageIdle  bool
	stageAt    time.Time
	panelShown bool
	panelAt    time.Time

	// Fetching. loaded is the link the shown video was fetched from.
	url       string
	loaded    string
	probing   bool
	probeSeq  int
	probeURL  string
	cancelPrb context.CancelFunc
	fetchErr  string

	// The loaded video and what is chosen on it. The zero Picker is the
	// state before a video is loaded (Info is nil).
	pick.Picker
	dirText string // Dir with the home folder shown as ~

	// Metadata: what the switch shows while ffmpeg is missing, and why.
	tagsDummy bool
	tagsTip   string

	prov source.Provider
	meta string // "jawed · 0:19 · youtube"

	jobs    []*job // newest first
	jobList ui.ListState

	// The same download as the form's: one still running disables Download;
	// one finished asks first (askAgain opens the alert).
	dupRunning bool
	askAgain   bool
	againMsg   string
}

// installState is the progress of Install, for both the setup screen and the
// ffmpeg popover.
type installState struct {
	running bool
	step    string  // "Downloading yt-dlp · 3.1 / 12.4 MB"
	frac    float64 // -1 when unknown
	err     string
	cancel  context.CancelFunc
	seq     int
}

type appOptions struct {
	Dir   string // default download folder
	Prefs prefs  // saved choices
}

func newApp(be backend, o appOptions) *app {
	registerFonts()
	a := &app{be: be, update: func(f func()) { f() }, prefs: o.Prefs, p: &darkPal}
	a.home, _ = os.UserHomeDir()
	a.jobList.Key = func(i int) any {
		if i < len(a.jobs) {
			return a.jobs[i].id
		}
		return -i - 1
	}
	a.setDir(o.Dir)
	if o.Prefs.Dir != "" {
		if st, err := os.Stat(o.Prefs.Dir); err == nil && st.IsDir() {
			a.setDir(o.Prefs.Dir)
		}
	}
	a.fetchMod, a.fetchKey = ui.Shift, "⇧"
	if ui.Cmd != ui.Ctrl {
		a.fetchMod, a.fetchKey = ui.Cmd, "⌘"
	}
	a.MetaOn = o.Prefs.Meta
	a.ffAlso, a.stageIdle = true, true
	a.FFInstall = "Click “ffmpeg not found” at the top right to install it."
	a.ffNotFound = "ffmpeg wasn't found. Without it the app can only save streams as the source serves them: " +
		"no combining video and audio, no converting, no MP3. Click to install it."
	a.tagsTip = "Writing tags needs ffmpeg. " + a.FFInstall
	a.checkTools()
	return a
}

func (a *app) setDir(d string) {
	a.Dir = d
	a.dirText = d
	if a.home != "" && (d == a.home || strings.HasPrefix(d, a.home+string(filepath.Separator))) {
		a.dirText = "~" + d[len(a.home):]
	}
}

// toolsOK reports whether downloading can work at all: yt-dlp is there.
func (a *app) toolsOK() bool { return a.tools.YTDLP }

// idle reports whether nothing was fetched yet and nothing is being: the
// link field is the whole page.
func (a *app) idle() bool { return a.Info == nil && !a.probing }

func (a *app) checkTools() {
	a.tools = a.be.Check()
	a.toolsLine = "yt-dlp"
	if a.tools.YTDLPVersion != "" {
		a.toolsLine += " " + a.tools.YTDLPVersion
	}
	if a.tools.FFmpeg {
		a.ffPop = false
	}
	a.refreshHints()
	a.SetFFmpeg(a.tools.FFmpeg)
}

// onFocus runs when the window gets the keyboard back: a user who ran the
// install command in a terminal finds the app ready. Check is cheap; it
// only runs while a tool is missing and no install is under way.
func (a *app) onFocus() {
	if a.inst.running || (a.tools.YTDLP && a.tools.FFmpeg) {
		return
	}
	if ts := a.be.Check(); ts != a.tools {
		a.checkTools()
	}
}

// refreshHints asks the backend how to install what is missing, when that
// changed. The hints only differ per what is missing, not per call.
func (a *app) refreshHints() {
	key := [2]bool{a.tools.YTDLP, a.tools.FFmpeg}
	if a.hintsReady && a.hintsFor == key {
		return
	}
	a.hintsReady, a.hintsFor = true, key
	a.canYT, a.canFF = a.be.CanInstall()
	a.hints, a.ffHints, a.hintSel = nil, nil, 0
	if !a.tools.YTDLP {
		a.hints = a.be.Hints(!a.tools.FFmpeg)
	} else if !a.tools.FFmpeg {
		a.ffHints = ffmpegHints(a.be.Hints(true))
	}
	a.hintOpts, a.ffHintOpts = hintChips(a.hints), hintChips(a.ffHints)
}

func hintChips(hs []installHint) []pick.ChipOpt {
	if len(hs) < 2 {
		return nil
	}
	o := make([]pick.ChipOpt, len(hs))
	for i, h := range hs {
		o[i].Label = h.Manager
	}
	return o
}

// ffmpegHints turns hints that install the tools into ones that install
// ffmpeg alone, for when yt-dlp is there: the package names of yt-dlp are
// left out, and hints that name no ffmpeg are dropped.
func ffmpegHints(hs []installHint) []installHint {
	var out []installHint
	for _, h := range hs {
		if !strings.Contains(strings.ToLower(h.Command), "ffmpeg") || strings.ContainsAny(h.Command, "&;|") {
			continue
		}
		var keep []string
		for _, w := range strings.Fields(h.Command) {
			if !strings.HasPrefix(strings.ToLower(w), "yt-dlp") {
				keep = append(keep, w)
			}
		}
		h.Command = strings.Join(keep, " ")
		out = append(out, h)
	}
	return out
}

// chosenHint is the hint the chips selected, in the list the screen shows.
func (a *app) chosenHint(hs []installHint) (h installHint, ok bool) {
	if len(hs) == 0 {
		return h, false
	}
	return hs[min(a.hintSel, len(hs)-1)], true
}

// runInstall has the backend set up yt-dlp (and ffmpeg) itself.
func (a *app) runInstall(ffmpeg bool) {
	if a.inst.running {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	seq := a.inst.seq + 1
	a.inst = installState{running: true, step: "Starting…", frac: -1, cancel: cancel, seq: seq}
	go func() {
		err := a.be.Install(ctx, ffmpeg, func(p setupProgress) {
			a.update(func() {
				if a.inst.seq != seq || !a.inst.running {
					return
				}
				a.inst.step, a.inst.frac = p.Step, -1
				if p.Total > 0 {
					a.inst.frac = min(1, float64(p.Done)/float64(p.Total))
					a.inst.step += " · " + engine.ProgressText(engine.Status{Done: p.Done, Total: p.Total})
				}
			})
		})
		canceled := ctx.Err() != nil
		a.update(func() {
			if a.inst.seq != seq {
				return
			}
			cancel()
			a.inst.running, a.inst.cancel = false, nil
			if err != nil {
				if !canceled {
					a.inst.err = err.Error()
				}
				return
			}
			a.checkTools()
			if !a.tools.YTDLP {
				a.inst.err = "yt-dlp was installed, but still isn't found."
			}
		})
	}()
}

// cancelInstall stops an install; the backend leaves nothing half-installed.
func (a *app) cancelInstall() {
	if a.inst.running && a.inst.cancel != nil {
		a.inst.cancel()
		a.inst.step, a.inst.frac = "Canceling…", -1
	}
}

// fetch probes the URL in the background; a new call abandons the last.
func (a *app) fetch() {
	url := strings.TrimSpace(a.url)
	if url == "" || !a.toolsOK() || (a.probing && url == a.probeURL) {
		return // Enter and its shortcut can both come for one press
	}
	if !a.probing && a.Info != nil && (url == a.loaded || url == a.Info.URL) {
		return // the video is the one on the page
	}
	if a.cancelPrb != nil {
		a.cancelPrb()
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.cancelPrb = cancel
	a.probeSeq++
	seq := a.probeSeq
	a.probing, a.fetchErr, a.probeURL = true, "", url
	go func() {
		p, info, err := a.be.Probe(ctx, url)
		// Reading yt-dlp's JSON (a megabyte or two) leaves garbage the
		// runtime would otherwise keep mapped while the app sits idle.
		debug.FreeOSMemory()
		a.update(func() {
			if seq != a.probeSeq {
				return // a newer fetch replaced this one
			}
			a.probing = false
			a.cancelPrb = nil
			cancel()
			if err != nil {
				a.fetchErr = err.Error()
				return
			}
			a.loaded = url
			a.load(p, info)
		})
	}()
}

// cancelProbe abandons the fetch in flight; what was shown before stays.
func (a *app) cancelProbe() {
	if !a.probing {
		return
	}
	if a.cancelPrb != nil {
		a.cancelPrb()
		a.cancelPrb = nil
	}
	a.probeSeq++
	a.probing = false
}

// load shows a probed video: choices, defaults, and the saved preferences.
func (a *app) load(p source.Provider, info *media.Info) {
	a.prov = p
	a.meta = info.Summary()

	pr := a.prefs.Prefs
	pr.Meta = a.MetaOn // the switch stays as it was, between videos
	a.Picker = *pick.New(info, a.tools.FFmpeg, a.FFInstall, a.Dir, pr)
	a.Changed = a.refreshDup
	a.refreshDup()
}

// download submits the current form to the backend.
// refreshDup notes whether the form's download is running already.
func (a *app) refreshDup() {
	key := a.Cur.Key()
	a.dupRunning = false
	for _, j := range a.jobs {
		if j.key == key && !j.Phase.Finished() {
			a.dupRunning = true
		}
	}
}

// download starts the form's download. The same one running already does
// nothing (Download is disabled then); the same one done in this run asks
// first.
func (a *app) download() {
	if a.Info == nil || a.PlanErr != "" || a.NeedFF || !a.toolsOK() || a.dupRunning {
		return
	}
	key := a.Cur.Key()
	for _, j := range a.jobs {
		if j.key == key && j.Phase == engine.Done {
			a.againMsg = "You already downloaded “" + a.Info.Title + "” with these options in this session. Download it again?"
			a.askAgain = true
			return
		}
	}
	a.startDownload()
}

// startDownload submits the form's download.
func (a *app) startDownload() {
	j := &job{Row: engine.Row{Phase: engine.Queued, Frac: -1, Names: a.OutNames, Detail: "Waiting for a free slot…"}, thumb: a.Info.Thumbnail, key: a.Cur.Key()}
	h, err := a.be.Submit(a.prov, a.Cur, func(st engine.Status) {
		a.update(func() {
			j.Apply(st)
			a.refreshDup()
		})
	})
	if err != nil {
		a.PlanErr = err.Error()
		return
	}
	j.h, j.id = h, h.ID()
	a.jobs = append(a.jobs, nil)
	copy(a.jobs[1:], a.jobs)
	a.jobs[0] = j
	a.refreshDup()
}

func (a *app) cancelJob(j *job) {
	if !j.Phase.Finished() {
		go j.h.Cancel() // may wait for cleanup; never on the main thread
	}
}

func (a *app) removeJob(j *job) {
	for i, x := range a.jobs {
		if x == j {
			a.jobs = append(a.jobs[:i], a.jobs[i+1:]...)
			a.refreshDup()
			return
		}
	}
}

func (a *app) choose() {
	if a.pickFolder == nil {
		return
	}
	a.pickFolder(a.Dir, func(path string) {
		a.update(func() {
			if path == "" {
				return
			}
			a.setDir(path)
			if a.Info != nil {
				a.changed()
			}
		})
	})
}

// offerClipboard prefills the URL field from the clipboard when it is empty
// and the text looks like a YouTube link.
func (a *app) offerClipboard(text string) {
	text = strings.TrimSpace(text)
	if a.url != "" || len(text) > 300 || strings.ContainsAny(text, " \n") {
		return
	}
	l := strings.ToLower(text)
	for _, p := range []string{"https://www.youtube.com/", "https://youtube.com/", "https://m.youtube.com/", "https://youtu.be/", "https://music.youtube.com/"} {
		if strings.HasPrefix(l, p) {
			a.url = text
			return
		}
	}
}

// toggleTheme switches between the light and the dark look, from the one
// showing, and remembers the choice.
func (a *app) toggleTheme() {
	a.prefs.Theme = "dark"
	if a.p == &darkPal {
		a.prefs.Theme = "light"
	}
	if a.savePrefs != nil {
		a.savePrefs(a.prefs)
	}
	if a.themeSource != nil {
		a.themeSource(a.prefs.Theme)
	}
}

// dark says whether the window shows the dark look: the user's choice, or
// the system's appearance before there is one.
func (a *app) dark(system bool) bool {
	switch a.prefs.Theme {
	case "light":
		return false
	case "dark":
		return true
	}
	return system
}

// changed runs after an edit the user made: it revalidates the form and
// remembers the choices.
func (a *app) changed() {
	a.Revalidate()
	a.save()
}

// save remembers the choices when they differ from the saved ones.
func (a *app) save() {
	p := prefs{Prefs: a.Prefs(), Theme: a.prefs.Theme}
	if p != a.prefs {
		a.prefs = p
		if a.savePrefs != nil {
			a.savePrefs(p)
		}
	}
}
