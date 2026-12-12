package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/ast3rrr/vidego/internal/core"
	"github.com/ast3rrr/vidego/internal/engine"
	"github.com/ast3rrr/vidego/internal/media"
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

// chipOpt is one choice of a chip row, with everything the view shows of it
// computed: its text, whether it is unavailable and why.
type chipOpt struct {
	label string
	tip   string // why it is disabled (with how to fix it), or ""
	off   bool
}

// fmtOpt is a chip for one format.
type fmtOpt struct {
	chipOpt
	f media.Format
}

// vgroup is the video formats of one resolution: a chip for the resolution,
// and a row of codec chips when it has several formats.
type vgroup struct {
	chipOpt
	fmts []fmtOpt
}

// opt is one option of a select.
type opt[T comparable] struct {
	val T
	chipOpt
}

func newOpts[T comparable](vals []T, label func(T) string) []opt[T] {
	o := make([]opt[T], len(vals))
	for i, v := range vals {
		o[i] = opt[T]{val: v, chipOpt: chipOpt{label: label(v)}}
	}
	return o
}

func labelOf[T comparable](opts []opt[T], v T) string {
	for i := range opts {
		if opts[i].val == v {
			return opts[i].label
		}
	}
	return ""
}

// form is what the user chose: the request without the name and folder.
type form struct {
	mode         media.Mode
	video, audio string // format IDs
	vcont, acont media.Container
	vcodec       media.Codec
	acodec       media.Codec
}

// job is one row of the downloads list. All fields are touched on the main
// thread only.
type job struct {
	id     int
	h      jobHandle
	names  string // output file names, for the row's title
	thumb  string // the video's picture
	phase  engine.Phase
	frac   float64 // -1 when unknown
	word   string  // the finished state in a word: "Done", "Failed", "Canceled"
	detail string  // "12.3 / 45.1 MB · 3.4 MB/s", "Processing…", or the error
	first  string  // first output, once done
	key    string  // the request's media.Request.Key
}

func (j *job) apply(st engine.Status) {
	j.phase = st.Phase
	j.frac = st.Fraction
	switch st.Phase {
	case engine.Queued:
		j.detail = "Waiting for a free slot…"
	case engine.Downloading:
		j.detail = progressText(st)
	case engine.Processing:
		j.detail = "Processing…"
	case engine.Done:
		j.word, j.detail = "Done", ""
		if st.Total > 0 {
			j.detail = media.HumanSize(st.Total)
		}
		if len(st.Outputs) > 0 {
			j.first = st.Outputs[0]
			if len(st.Outputs) > 1 {
				names := make([]string, len(st.Outputs))
				for i, o := range st.Outputs {
					names[i] = filepath.Base(o)
				}
				j.names = strings.Join(names, " + ")
			} else {
				j.names = filepath.Base(j.first)
			}
		}
	case engine.Failed:
		j.word, j.detail = "Failed", "Failed."
		if st.Err != nil {
			j.detail = st.Err.Error()
		}
	case engine.Canceled:
		j.word, j.detail = "Canceled", ""
	}
}

// progressText is "12.3 / 45.1 MB · 3.4 MB/s".
func progressText(st engine.Status) string {
	s := media.HumanSize(st.Done)
	if st.Total > 0 {
		total := media.HumanSize(st.Total)
		if du, tu := unitOf(s), unitOf(total); du == tu {
			s = strings.TrimSuffix(s, " "+du)
		}
		s += " / " + total
	}
	if st.Speed > 0 {
		s += " · " + media.HumanSize(int64(st.Speed)) + "/s"
	}
	return s
}

func unitOf(size string) string {
	if i := strings.LastIndexByte(size, ' '); i >= 0 {
		return size[i+1:]
	}
	return ""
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
	ffInstall  string // where to find how to install ffmpeg, for tooltips
	ffNotFound string // tooltip of the "ffmpeg not found" chip

	// Setup: what the setup screen (yt-dlp missing) and the ffmpeg popover
	// show, computed when the tools change.
	hintsFor     [2]bool       // the (yt-dlp, ffmpeg) state hints were made for
	hintsReady   bool          //
	hints        []installHint // ways to install yt-dlp (and ffmpeg)
	ffHints      []installHint // ways to install ffmpeg alone
	hintOpts     []chipOpt     // one chip per hint
	ffHintOpts   []chipOpt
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

	// The loaded video.
	prov      source.Provider
	info      *media.Info
	meta      string // "jawed · 0:19 · youtube"
	bestVideo string // the best resolution on offer, for its tile
	bestAudio string

	// The form and the choices it is made from.
	f       form
	name    string
	dir     string
	dirText string // dir with the home folder shown as ~

	groups  []vgroup
	aopts   []fmtOpt
	gsel    int  // the group of the chosen video format; -1 for none
	csel    int  // its index in the group
	asel    int  // the chosen audio format; -1 for none
	ownAud  bool // Muxed with a video that has sound of its own: no audio choice
	modeOpt []chipOpt

	vcontOpts, acontOpts   []opt[media.Container]
	vcodecOpts, acodecOpts []opt[media.Codec]

	// Derived from the form by revalidate.
	cur      media.Request
	planErr  string
	ext      string // ".mp4" / ".mp4 + .m4a": what the file name gets
	outNames string // "a.mp4 + a.m4a"
	sizeText string // "≈45.1 MB"
	reencode bool
	needFF   bool   // the request needs ffmpeg and there is none
	ffWhy    string // why, with how to install it

	// Metadata: the Write metadata switch (remembered), what the inputs edit,
	// and what the chosen containers can hold, computed by revalidate.
	tagsOn      bool
	tagsDummy   bool // what the switch shows while ffmpeg is missing
	tagsTip     string
	tags        media.Meta // the text fields and Cover; chapters are in chRows
	chRows      []*chRow
	tagReq      *media.Meta // what the request carries; nil when off
	tagErr      string      // what is wrong with the chapters' starts
	tagFields   []media.Field
	tagCover    bool   // some output keeps a cover
	tagChapters bool   // some output keeps chapters
	tagNote     string // what the containers drop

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
	a := &app{be: be, update: func(f func()) { f() }, prefs: o.Prefs, p: &darkPal, gsel: -1, asel: -1}
	a.home, _ = os.UserHomeDir()
	a.jobList.Key = func(i int) any {
		if i < len(a.jobs) {
			return a.jobs[i].id
		}
		return -i - 1
	}
	a.vcontOpts = newOpts(media.VideoContainers(), media.Container.Label)
	a.acontOpts = newOpts(media.AudioContainers(), media.Container.Label)
	a.vcodecOpts = newOpts(media.VideoTargets(), media.Codec.Label)
	a.acodecOpts = newOpts(media.AudioTargets(), media.Codec.Label)
	a.modeOpt = make([]chipOpt, len(modes))
	for i, m := range modes {
		a.modeOpt[i].label = m.Label()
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
	a.tagsOn = o.Prefs.Meta
	a.ffAlso, a.stageIdle = true, true
	a.ffInstall = "Click “ffmpeg not found” at the top right to install it."
	a.ffNotFound = "ffmpeg wasn't found. Without it the app can only save streams as the source serves them: " +
		"no combining video and audio, no converting, no MP3. Click to install it."
	a.tagsTip = "Writing tags needs ffmpeg. " + a.ffInstall
	a.checkTools()
	return a
}

func (a *app) setDir(d string) {
	a.dir = d
	a.dirText = d
	if a.home != "" && (d == a.home || strings.HasPrefix(d, a.home+string(filepath.Separator))) {
		a.dirText = "~" + d[len(a.home):]
	}
}

// toolsOK reports whether downloading can work at all: yt-dlp is there.
func (a *app) toolsOK() bool { return a.tools.YTDLP }

// idle reports whether nothing was fetched yet and nothing is being: the
// link field is the whole page.
func (a *app) idle() bool { return a.info == nil && !a.probing }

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
	if a.info != nil {
		if !a.tools.FFmpeg {
			a.f, _ = a.settleAny(a.f)
		}
		a.revalidate(false)
	}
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

func hintChips(hs []installHint) []chipOpt {
	if len(hs) < 2 {
		return nil
	}
	o := make([]chipOpt, len(hs))
	for i, h := range hs {
		o[i].label = h.Manager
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
					a.inst.step += " · " + progressText(engine.Status{Done: p.Done, Total: p.Total})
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
	if !a.probing && a.info != nil && (url == a.loaded || url == a.info.URL) {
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
	a.prov, a.info = p, info
	meta := info.Uploader
	if info.Duration > 0 {
		if meta != "" {
			meta += " · "
		}
		meta += fmtDuration(info.Duration)
	}
	if info.Source != "" {
		if meta != "" {
			meta += " · "
		}
		meta += info.Source
	}
	a.meta = meta

	a.buildChoices()
	a.loadTags()
	d := media.Defaults(info)
	a.name = d.Name
	a.f = form{mode: d.Mode, video: d.Video, audio: d.Audio,
		vcont: d.VideoContainer, acont: d.AudioContainer, vcodec: d.VideoCodec, acodec: d.AudioCodec}

	pr := a.prefs
	if pr.Mode >= 0 && pr.Mode < len(modes) && pr.Set {
		a.f.mode = modes[pr.Mode]
	}
	if pr.VContainer != "" {
		a.f.vcont = media.Container(pr.VContainer)
	}
	if pr.AContainer != "" {
		a.f.acont = media.Container(pr.AContainer)
	}
	if pr.VCodec != "" {
		a.f.vcodec = media.Codec(pr.VCodec)
	}
	if pr.ACodec != "" {
		a.f.acodec = media.Codec(pr.ACodec)
	}
	if !a.tools.FFmpeg {
		a.f, _ = a.settleAny(a.f)
	}
	a.revalidate(false)
}

// qualityLabel is a video format's resolution as chips and tiles show it:
// "2160p60", "1080p", "720p HDR".
func qualityLabel(f media.Format) string {
	q := fmt.Sprintf("%dp", f.Height)
	if f.Height == 0 {
		q = fmt.Sprintf("%d×?", f.Width)
	}
	if fps := int(f.FPS + 0.5); fps > 30 {
		q += fmt.Sprint(fps)
	}
	if f.HDR {
		q += " HDR"
	}
	return q
}

func sizeSuffix(f media.Format) string {
	if f.Size <= 0 {
		return ""
	}
	s := media.HumanSize(f.Size)
	if f.Approx {
		s = "≈" + s
	}
	return " · " + s
}

// buildChoices makes the chip models of a loaded video: resolutions with
// their codecs, and audio formats. Done once per video.
func (a *app) buildChoices() {
	a.groups, a.aopts = nil, nil
	idx := map[string]int{}
	for _, f := range media.VideoChoices(a.info) {
		q := qualityLabel(f)
		gi, ok := idx[q]
		if !ok {
			gi = len(a.groups)
			idx[q] = gi
			a.groups = append(a.groups, vgroup{chipOpt: chipOpt{label: q}})
		}
		l := f.VCodec.Label()
		if f.HasAudio() {
			l += " + audio"
		}
		a.groups[gi].fmts = append(a.groups[gi].fmts, fmtOpt{chipOpt: chipOpt{label: l + sizeSuffix(f)}, f: f})
	}
	for _, f := range media.AudioChoices(a.info) {
		l := f.ACodec.Label()
		if f.Bitrate > 0 {
			l = fmt.Sprintf("%dk %s", int(f.Bitrate+0.5), l)
		}
		if f.Language != "" {
			l += " · " + f.Language
		}
		a.aopts = append(a.aopts, fmtOpt{chipOpt: chipOpt{label: l + sizeSuffix(f)}, f: f})
	}
	a.bestVideo, a.bestAudio = "—", "—"
	if len(a.groups) > 0 {
		a.bestVideo = a.groups[0].label
	}
	if len(a.aopts) > 0 && a.aopts[0].f.Bitrate > 0 {
		a.bestAudio = fmt.Sprintf("%d kbps", int(a.aopts[0].f.Bitrate+0.5))
	}
}

// request turns a form into a request; name and dir are given so that
// probing options doesn't depend on what is typed in the name field.
func (a *app) request(f form, name, dir string) media.Request {
	m := f.mode
	r := media.Request{Info: a.info, Mode: m, Dir: dir, Name: name}
	if m.WantsVideo() {
		r.Video, r.VideoCodec = f.video, f.vcodec
		r.VideoContainer = f.vcont
	}
	if m.WantsAudio() {
		r.Audio, r.AudioCodec = f.audio, f.acodec
		if vf, ok := a.info.Format(f.video); ok && m == media.Muxed && vf.HasAudio() {
			r.Audio = "" // the video's own sound
		}
	}
	if m == media.Separate || m == media.AudioOnly {
		r.AudioContainer = f.acont
	}
	r.Meta = a.tagReq
	return r
}

// ffNeed asks whether the form needs ffmpeg, and why. A form NewPlan
// rejects, as WebM with H.264, is not something ffmpeg could do without a
// conversion, so it counts as unavailable too; fix says whether installing
// ffmpeg would help.
func (a *app) ffNeed(f form) (need bool, why string, fix bool) {
	if vf, ok := a.info.Format(f.video); ok && f.mode == media.Muxed && !vf.HasAudio() {
		// Whatever the container, two streams become one file by ffmpeg.
		// Asked first, as such a pair may also fail NewPlan's check of what
		// the container holds, which says nothing about ffmpeg.
		return true, "Combining video and audio into one file needs ffmpeg.", true
	}
	plan, err := media.NewPlan(a.request(f, "x", "/"))
	if err != nil {
		return true, err.Error(), false
	}
	need, why = plan.NeedsFFmpeg(a.info)
	return need, why, need
}

// off decides a chip or option for a form: unavailable when it needs ffmpeg
// and there is none, with the reason and how to get ffmpeg as its tooltip.
func (a *app) off(f form) (bool, string) {
	if a.tools.FFmpeg {
		return false, ""
	}
	need, why, fix := a.ffNeed(f)
	switch {
	case !need:
		return false, ""
	case fix:
		return true, why + " " + a.ffInstall
	}
	return true, why
}

// asServed is the container a stream comes in, when it is one the app offers.
func asServed(f media.Format, cs []media.Container) media.Container {
	for _, c := range cs {
		if strings.EqualFold(f.Ext, c.Ext()) {
			return c
		}
	}
	return ""
}

// withVideo selects a video format. Without ffmpeg the file keeps the
// container the stream comes in, which needs none.
func (a *app) withVideo(f form, id string) form {
	f.video = id
	if !a.tools.FFmpeg {
		if vf, ok := a.info.Format(id); ok {
			if c := asServed(vf, media.VideoContainers()); c != "" {
				f.vcont = c
			}
		}
	}
	return f
}

// withAudio selects an audio format, likewise.
func (a *app) withAudio(f form, id string) form {
	f.audio = id
	if !a.tools.FFmpeg {
		if af, ok := a.info.Format(id); ok {
			if c := asServed(af, media.AudioContainers()); c != "" {
				f.acont = c
			}
		}
	}
	return f
}

// settle makes f, in its mode, a request that needs no ffmpeg when one
// exists: streams as the source serves them, nothing re-encoded. It keeps
// the user's choices where they already work. ok is false when the mode
// cannot be had without ffmpeg.
func (a *app) settle(f form) (form, bool) {
	if a.tools.FFmpeg {
		return f, true
	}
	f.vcodec, f.acodec = media.Copy, media.Copy
	m := f.mode
	if m.WantsVideo() {
		// The sound must come with the video in one file, and not at all
		// when the file is to be silent.
		// The current one stays where it works; else the best, taking an
		// H.264 or H.265 one of the best resolution if there is, which
		// every player plays.
		best, first := "", ""
		for gi := 0; gi < len(a.groups) && best == ""; gi++ {
			for _, o := range a.groups[gi].fmts {
				if (m == media.Muxed) != o.f.HasAudio() {
					continue
				}
				if o.f.ID == f.video {
					best = o.f.ID
					break
				}
			}
		}
		if best == "" {
			for gi := 0; gi < len(a.groups) && first == ""; gi++ {
				for _, o := range a.groups[gi].fmts {
					if (m == media.Muxed) != o.f.HasAudio() {
						continue
					}
					if first == "" || o.f.VCodec == media.H264 || o.f.VCodec == media.H265 {
						first = o.f.ID
						if o.f.VCodec == media.H264 || o.f.VCodec == media.H265 {
							break
						}
					}
				}
			}
			best = first
		}
		if best == "" {
			return f, false
		}
		f = a.withVideo(f, best)
	}
	if m.WantsAudio() && !(m == media.Muxed && a.hasOwnAudio(f.video)) {
		if _, ok := a.info.Format(f.audio); !ok && len(a.aopts) > 0 {
			f.audio = a.aopts[0].f.ID
		}
		f = a.withAudio(f, f.audio)
	}
	need, _, _ := a.ffNeed(f)
	return f, !need
}

func (a *app) hasOwnAudio(id string) bool {
	f, ok := a.info.Format(id)
	return ok && f.HasAudio()
}

// settleAny settles f in its own mode, or else in the first mode that can be
// had without ffmpeg.
func (a *app) settleAny(f form) (form, bool) {
	if g, ok := a.settle(f); ok {
		return g, true
	}
	for _, m := range modes {
		f2 := f
		f2.mode = m
		if g, ok := a.settle(f2); ok {
			return g, true
		}
	}
	return f, false
}

// revalidate reads the form into a request, checks it with media.NewPlan and
// caches the verdict, the file names and which options are available. It
// runs when an input changes.
func (a *app) revalidate(save bool) {
	f := &a.f
	a.refreshTags()
	a.buildTags()
	r := a.request(*f, a.name, a.dir)
	a.cur = r
	a.reencode = (f.mode.WantsVideo() && r.VideoCodec != media.Copy) || (f.mode.WantsAudio() && r.AudioCodec != media.Copy)
	a.ownAud = f.mode == media.Muxed && a.hasOwnAudio(f.video)

	a.planErr, a.ext, a.outNames, a.sizeText = "", "", "", ""
	a.needFF, a.ffWhy = false, ""
	plan, err := media.NewPlan(r)
	if err != nil {
		a.planErr = err.Error()
	} else {
		names := make([]string, len(plan.Outputs))
		exts := make([]string, len(plan.Outputs))
		for i, o := range plan.Outputs {
			names[i] = filepath.Base(o.Path)
			exts[i] = "." + o.Container.Ext()
		}
		a.outNames = strings.Join(names, " + ")
		a.ext = strings.Join(exts, " + ")
		a.sizeText = a.estimate(plan)
		if !a.tools.FFmpeg {
			if need, why := plan.NeedsFFmpeg(a.info); need {
				a.needFF, a.ffWhy = true, why+" "+a.ffInstall
			}
		}
	}
	if a.planErr == "" && a.tagErr != "" {
		a.planErr = a.tagErr
	}
	a.refreshOptions()
	a.refreshDup()
	if save {
		p := prefs{Set: true, Dir: a.dir, Mode: int(f.mode),
			VContainer: string(f.vcont), AContainer: string(f.acont),
			VCodec: string(f.vcodec), ACodec: string(f.acodec), Theme: a.prefs.Theme, Meta: a.tagsOn}
		if p != a.prefs {
			a.prefs = p
			if a.savePrefs != nil {
				a.savePrefs(p)
			}
		}
	}
}

// estimate is the size of what the plan downloads: "≈45.1 MB". Output of a
// re-encode differs, so it is only an estimate; "" when no size is known.
func (a *app) estimate(plan media.Plan) string {
	var sum int64
	for _, id := range plan.Fetch {
		if f, ok := a.info.Format(id); ok {
			sum += f.Size
		}
	}
	if sum <= 0 {
		return "—"
	}
	return "≈" + media.HumanSize(sum)
}

// refreshOptions recomputes which chips and options are chosen and which
// are unavailable without ffmpeg. With ffmpeg all of them are available.
func (a *app) refreshOptions() {
	f := a.f
	a.gsel, a.csel, a.asel = -1, -1, -1
	for gi := range a.groups {
		g := &a.groups[gi]
		g.off, g.tip = true, ""
		for ci := range g.fmts {
			o := &g.fmts[ci]
			if o.f.ID == f.video {
				a.gsel, a.csel = gi, ci
			}
			o.off, o.tip = a.off(a.withVideo(f, o.f.ID))
			if !o.off {
				g.off = false
			} else if g.tip == "" {
				g.tip = o.tip
			}
		}
		if !g.off {
			g.tip = ""
		}
	}
	for i := range a.aopts {
		o := &a.aopts[i]
		if o.f.ID == f.audio {
			a.asel = i
		}
		o.off, o.tip = a.off(a.withAudio(f, o.f.ID))
	}
	for i, m := range modes {
		o := &a.modeOpt[i]
		g := f
		g.mode = m
		o.off, o.tip = false, ""
		if !a.tools.FFmpeg {
			if _, ok := a.settle(g); !ok {
				// The mode as it would be with the current choices says why.
				_, o.tip = a.off(g)
				o.off = true
			}
		}
	}
	for i := range a.vcontOpts {
		g := f
		g.vcont = a.vcontOpts[i].val
		a.vcontOpts[i].off, a.vcontOpts[i].tip = a.off(g)
	}
	for i := range a.acontOpts {
		g := f
		g.acont = a.acontOpts[i].val
		a.acontOpts[i].off, a.acontOpts[i].tip = a.off(g)
	}
	for i := range a.vcodecOpts {
		g := f
		g.vcodec = a.vcodecOpts[i].val
		a.vcodecOpts[i].off, a.vcodecOpts[i].tip = a.off(g)
	}
	for i := range a.acodecOpts {
		g := f
		g.acodec = a.acodecOpts[i].val
		a.acodecOpts[i].off, a.acodecOpts[i].tip = a.off(g)
	}
}

// setMode switches the stream mode. Without ffmpeg the choices follow to
// ones that work in the new mode.
func (a *app) setMode(i int) {
	f := a.f
	f.mode = modes[i]
	f, _ = a.settle(f)
	a.f = f
	a.revalidate(true)
}

// setGroup chooses a resolution: the format of the codec already chosen if
// it has one there, else the first available one, as listed best first.
func (a *app) setGroup(gi int) {
	g := a.groups[gi]
	pick := -1
	if cur, ok := a.info.Format(a.f.video); ok {
		for ci, o := range g.fmts {
			if !o.off && o.f.VCodec == cur.VCodec && o.f.HasAudio() == cur.HasAudio() {
				pick = ci
				break
			}
		}
	}
	for ci, o := range g.fmts {
		if pick < 0 && !o.off {
			pick = ci
		}
	}
	if pick < 0 {
		return
	}
	a.setVideo(g.fmts[pick].f.ID)
}

func (a *app) setVideo(id string) {
	a.f = a.withVideo(a.f, id)
	a.revalidate(true)
}

func (a *app) setAudio(id string) {
	a.f = a.withAudio(a.f, id)
	a.revalidate(true)
}

// download submits the current form to the backend.
// refreshDup notes whether the form's download is running already.
func (a *app) refreshDup() {
	key := a.cur.Key()
	a.dupRunning = false
	for _, j := range a.jobs {
		if j.key == key && !j.phase.Finished() {
			a.dupRunning = true
		}
	}
}

// download starts the form's download. The same one running already does
// nothing (Download is disabled then); the same one done in this run asks
// first.
func (a *app) download() {
	if a.info == nil || a.planErr != "" || a.needFF || !a.toolsOK() || a.dupRunning {
		return
	}
	key := a.cur.Key()
	for _, j := range a.jobs {
		if j.key == key && j.phase == engine.Done {
			a.againMsg = "You already downloaded “" + a.info.Title + "” with these options in this session. Download it again?"
			a.askAgain = true
			return
		}
	}
	a.startDownload()
}

// startDownload submits the form's download.
func (a *app) startDownload() {
	j := &job{phase: engine.Queued, frac: -1, names: a.outNames, thumb: a.info.Thumbnail, detail: "Waiting for a free slot…", key: a.cur.Key()}
	h, err := a.be.Submit(a.prov, a.cur, func(st engine.Status) {
		a.update(func() {
			j.apply(st)
			a.refreshDup()
		})
	})
	if err != nil {
		a.planErr = err.Error()
		return
	}
	j.h, j.id = h, h.ID()
	a.jobs = append(a.jobs, nil)
	copy(a.jobs[1:], a.jobs)
	a.jobs[0] = j
	a.refreshDup()
}

func (a *app) cancelJob(j *job) {
	if !j.phase.Finished() {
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
	a.pickFolder(a.dir, func(path string) {
		a.update(func() {
			if path == "" {
				return
			}
			a.setDir(path)
			if a.info != nil {
				a.revalidate(true)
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

func fmtDuration(d time.Duration) string {
	s := int(d.Round(time.Second) / time.Second)
	if h := s / 3600; h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, s/60%60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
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
