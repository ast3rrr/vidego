// Package core is what both Vidego programs, the desktop app and the
// terminal UI, run downloads with: it finds yt-dlp and ffmpeg, installs
// managed copies, and wires the yt-dlp provider to the engine.
package core

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/ast3rrr/vidego/internal/engine"
	"github.com/ast3rrr/vidego/internal/install"
	"github.com/ast3rrr/vidego/internal/media"
	"github.com/ast3rrr/vidego/internal/source"
	"github.com/ast3rrr/vidego/internal/source/ytdlp"
	"github.com/ast3rrr/vidego/internal/tools"
)

// Job is what a program needs of a running download.
type Job interface {
	Cancel()
	ID() int
}

// Hint is one way to install the tools by hand.
type Hint struct {
	Manager string // as the user knows it: "Homebrew", "apt", "winget", "pipx"…
	Command string // one line to paste in a terminal
	Note    string // short caveat, "" for none, e.g. "Debian's package can lag behind YouTube; pipx stays current."
}

// Progress is how far Install has come.
type Progress struct {
	Step  string // "Downloading yt-dlp", "Verifying", "Downloading ffmpeg"…
	Done  int64  // bytes of this step
	Total int64  // 0 when unknown
}

// Tools is what the backend found. Nothing ships with Vidego: yt-dlp is
// required and ffmpeg optional. Either is the user's own, or one Vidego
// installed into its data folder (Managed).
type Tools struct {
	YTDLP         bool   // a yt-dlp is ready
	YTDLPVersion  string // e.g. "2026.12.06"
	YTDLPManaged  bool   // installed (and kept updated) by Vidego
	FFmpeg        bool
	FFmpegManaged bool
	// JS is the JavaScript runtime yt-dlp uses for YouTube's challenges:
	// "deno", "node" or "bun" when the system has one, "" when it runs
	// without (falling back to QuickJS, which Install sets up beside a
	// managed yt-dlp, when it must).
	JS string
}

// Options configure a Backend.
type Options struct {
	// Data is the data folder both programs share: installed tools and
	// state. "" when unknown.
	Data string
	// Prune deletes installed yt-dlp copies no longer needed. Only the
	// desktop app does it, at startup: the terminal UI could start while
	// the app downloads with one.
	Prune bool
	// Logf logs what the installer and updater do; nil drops it.
	Logf func(format string, args ...any)
}

// Backend runs yt-dlp and ffmpeg. Nothing is bundled: they are the
// system's, or copies Install put into the data folder.
type Backend struct {
	data string // Options.Data
	logf func(format string, args ...any)

	ctx    context.Context // ends the background update
	cancel context.CancelFunc

	mu      sync.Mutex
	prov    *ytdlp.Provider // nil until a yt-dlp was found
	reg     source.Registry
	eng     *engine.Engine
	ytdlp   tools.YTDLP // the one the provider runs
	started bool        // the background update was started
	wg      sync.WaitGroup

	installMu sync.Mutex // one Install at a time, and not during an update

	hintsOnce [2]sync.Once
	hints     [2][]Hint
	envOnce   sync.Once
	env       tools.Env
}

// New makes the backend. With o.Prune, installed yt-dlp copies Vidego no
// longer needs are deleted here, when no download can be using them.
func New(o Options) *Backend {
	if o.Prune {
		tools.PruneUpdates(o.Data)
	}
	if o.Logf == nil {
		o.Logf = func(string, ...any) {}
	}
	b := &Backend{data: o.Data, logf: o.Logf}
	b.ctx, b.cancel = context.WithCancel(context.Background())
	return b
}

// Check finds the tools again: file system lookups only, and a yt-dlp
// --version once per system yt-dlp file. The first call that finds an
// installed yt-dlp also starts its background update.
func (b *Backend) Check() Tools {
	y, yerr := tools.FindYTDLP(b.data)
	ff, hasFF := tools.FindFFmpeg(b.data)
	js := tools.FindJS()
	qjs := tools.QuickJS(b.data)

	b.mu.Lock()
	defer b.mu.Unlock()
	ts := Tools{YTDLP: yerr == nil, FFmpeg: hasFF, FFmpegManaged: ff.Managed}
	if yerr == nil {
		if b.prov == nil {
			b.prov = ytdlp.New(ytdlp.Options{Bin: y.Path, BinArgs: y.Args, JS: js.Name, JSPath: js.Path, QuickJS: qjs})
			b.reg = source.Registry{b.prov}
		} else {
			b.prov.SetBin(y.Path, y.Args...)
			b.prov.SetRuntime(js.Name, js.Path, qjs)
		}
		b.ytdlp = y
		ts.YTDLPVersion, ts.YTDLPManaged, ts.JS = y.Version, y.Managed, b.prov.JS()
	} else {
		b.ytdlp = tools.YTDLP{}
	}
	// The engine works without ffmpeg; one installed later is picked up here.
	if b.eng == nil {
		b.eng = engine.New(engine.Options{FFmpeg: ff.Path})
	}
	b.eng.SetFFmpeg(ff.Path)
	if !b.started && b.data != "" && y.Managed {
		b.started = true
		b.wg.Add(1)
		go b.update()
	}
	return ts
}

// update looks for a newer yt-dlp, at most once a day, and switches the
// provider to it: later probes and downloads use it, running ones keep
// theirs. Only the app's own copy is ever updated.
func (b *Backend) update() {
	defer b.wg.Done()
	u := &install.Updater{
		Installer: install.Installer{Data: b.data, Logf: b.logf},
		Current: func() tools.YTDLP {
			b.mu.Lock()
			defer b.mu.Unlock()
			return b.ytdlp
		},
	}
	b.installMu.Lock()
	v, err := u.Run(b.ctx)
	b.installMu.Unlock()
	if err != nil {
		if b.ctx.Err() == nil {
			b.logf("yt-dlp update: %v", err)
		}
		return
	}
	if v != "" {
		b.Check()
	}
}

func (b *Backend) Probe(ctx context.Context, url string) (source.Provider, *media.Info, error) {
	b.mu.Lock()
	reg := b.reg
	b.mu.Unlock()
	if len(reg) == 0 {
		return nil, nil, errors.New("yt-dlp isn't available.")
	}
	p, err := reg.For(url)
	if err != nil {
		return nil, nil, err
	}
	info, err := p.Probe(ctx, url)
	if err != nil {
		return nil, nil, b.withUpgradeHint(err)
	}
	return p, info, nil
}

func (b *Backend) Submit(p source.Provider, req media.Request, update func(engine.Status)) (Job, error) {
	b.mu.Lock()
	eng := b.eng
	b.mu.Unlock()
	if eng == nil {
		return nil, errors.New("Vidego isn't ready yet.")
	}
	j, err := eng.Submit(p, req, update)
	if err != nil {
		return nil, err
	}
	return j, nil
}

func (b *Backend) Close() {
	b.cancel()
	b.wg.Wait()
	b.mu.Lock()
	eng := b.eng
	b.mu.Unlock()
	if eng != nil {
		eng.Close()
	}
}

// withUpgradeHint adds how to update yt-dlp to an error that usually means
// it is out of date, when it is the system's (the app updates its own).
func (b *Backend) withUpgradeHint(err error) error {
	b.mu.Lock()
	y := b.ytdlp
	b.mu.Unlock()
	if y.Managed || y.Path == "" || ctxDone(err) || !tools.LooksOutdated(err.Error()) {
		return err
	}
	path := y.Path
	if y.Zipapp() {
		path = y.Args[0]
	}
	msg := strings.TrimRight(strings.TrimSpace(err.Error()), ".")
	return errors.New(msg + ". yt-dlp may be out of date: " + tools.UpgradeHint(b.hintEnv(), path))
}

func ctxDone(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

func (b *Backend) hintEnv() tools.Env {
	b.envOnce.Do(func() { b.env = tools.HintEnv() })
	return b.env
}

// Hints lists the install commands for this machine, computed once.
func (b *Backend) Hints(ffmpeg bool) []Hint {
	i := 0
	if ffmpeg {
		i = 1
	}
	b.hintsOnce[i].Do(func() {
		for _, h := range tools.Hints(b.hintEnv(), ffmpeg) {
			b.hints[i] = append(b.hints[i], Hint{Manager: h.Manager, Command: h.Command, Note: h.Note})
		}
	})
	return b.hints[i]
}

// isMusl reports whether this Linux uses musl (Alpine), where the
// prebuilt yt-dlp and ffmpeg builds do not run.
func isMusl() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	m, _ := filepath.Glob("/lib/ld-musl-*")
	return len(m) > 0
}

// CanInstall says what Install can set up here: yt-dlp where a build (or
// Python for the zipapp) exists, ffmpeg where a build with published
// checksums exists (not macOS).
func (b *Backend) CanInstall() (ytdlp, ffmpeg bool) {
	if b.data == "" {
		return false, false
	}
	py, hasPy := tools.FindPython()
	_ = py
	musl := isMusl()
	return install.CanYTDLP(runtime.GOOS, runtime.GOARCH, hasPy, musl), install.CanFFmpeg(runtime.GOOS, runtime.GOARCH, musl)
}

// Install sets up what is missing: yt-dlp with QuickJS beside it, and
// ffmpeg when asked. Something already there is left alone.
func (b *Backend) Install(ctx context.Context, ffmpeg bool, progress func(Progress)) error {
	canY, canF := b.CanInstall()
	have := b.Check()
	wantY := !have.YTDLP
	wantF := ffmpeg && !have.FFmpeg
	if wantY && !canY || wantF && !canF {
		return errors.New("Setting up is not available on this system. Use one of the commands instead.")
	}
	if !wantY && !wantF {
		return nil
	}
	in := install.Installer{
		Data: b.data,
		Progress: func(p install.Progress) {
			if progress != nil {
				progress(Progress{Step: p.Step, Done: p.Done, Total: p.Total})
			}
		},
		Logf: b.logf,
	}
	if py, ok := tools.FindPython(); ok {
		in.Python = py.Path
	}
	b.installMu.Lock()
	defer b.installMu.Unlock()
	err := in.Run(ctx, wantY, wantF)
	b.Check() // pick up whatever got installed, even part of it
	if err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}
