package main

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

// backend is everything the program needs from the outside world, so tests
// run without a network, yt-dlp or ffmpeg. It is the desktop app's backend
// interface (state.go at the repository root).
type backend interface {
	// Check looks for the tools (again): file system lookups and at most a
	// yt-dlp --version, never the network.
	Check() toolset
	// Probe reads what a URL offers. Canceling ctx abandons it.
	Probe(ctx context.Context, url string) (source.Provider, *media.Info, error)
	// Submit starts a download. update is called from other goroutines.
	Submit(p source.Provider, req media.Request, update func(engine.Status)) (jobHandle, error)
	// Hints lists ways to install the tools by hand, best first.
	Hints(ffmpeg bool) []installHint
	// CanInstall reports what Install can set up on this platform.
	CanInstall() (ytdlp, ffmpeg bool)
	// Install downloads yt-dlp (and ffmpeg when asked) into the data folder
	// and makes Check find it. progress is called from other goroutines.
	Install(ctx context.Context, ffmpeg bool, progress func(setupProgress)) error
	// Close cancels what runs and waits for it.
	Close()
}

// jobHandle is what the program needs of a running download.
type jobHandle interface {
	Cancel()
	ID() int
}

// installHint is one way to install the tools by hand.
type installHint struct {
	Manager string // as the user knows it: "Homebrew", "apt", "winget", "pipx"…
	Command string // one line to paste in a terminal
	Note    string // short caveat, "" for none
}

// setupProgress is how far Install has come.
type setupProgress struct {
	Step  string // "Downloading yt-dlp", "Verifying", "Downloading ffmpeg"…
	Done  int64  // bytes of this step
	Total int64  // 0 when unknown
}

// toolset is what the backend found. yt-dlp is required, ffmpeg optional.
type toolset struct {
	YTDLP         bool   // a yt-dlp is ready
	YTDLPVersion  string // e.g. "2026.12.06"
	YTDLPManaged  bool   // installed (and kept updated) by Vidego
	FFmpeg        bool
	FFmpegManaged bool
	// JS is the JavaScript runtime yt-dlp uses for YouTube's challenges:
	// "deno", "node" or "bun", or "" when it runs without.
	JS string
}

// liveBackend runs yt-dlp and ffmpeg. Nothing is bundled: they are the
// system's, or copies Install put into the data folder. It is the desktop
// app's backend (backend.go at the repository root) without the window:
// the root package cannot be imported, so this is a copy.
type liveBackend struct {
	data string // the data folder shared with the desktop app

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
	hints     [2][]installHint
	envOnce   sync.Once
	env       tools.Env
}

// newLiveBackend makes the backend; data is the data folder shared with the
// desktop app ("" when unknown). It does not delete old installed yt-dlp
// copies as the desktop app does at startup: the app may be running a
// download with one.
func newLiveBackend(data string) *liveBackend {
	b := &liveBackend{data: data}
	b.ctx, b.cancel = context.WithCancel(context.Background())
	return b
}

// Check finds the tools again: file system lookups only, and a yt-dlp
// --version once per system yt-dlp file. The first call that finds an
// installed yt-dlp also starts its background update.
func (b *liveBackend) Check() toolset {
	y, yerr := tools.FindYTDLP(b.data)
	ff, hasFF := tools.FindFFmpeg(b.data)
	js := tools.FindJS()
	qjs := tools.QuickJS(b.data)

	b.mu.Lock()
	defer b.mu.Unlock()
	ts := toolset{YTDLP: yerr == nil, FFmpeg: hasFF, FFmpegManaged: ff.Managed}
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
func (b *liveBackend) update() {
	defer b.wg.Done()
	u := &install.Updater{
		Installer: install.Installer{Data: b.data, Logf: logf},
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
			logf("yt-dlp update: %v", err)
		}
		return
	}
	if v != "" {
		b.Check()
	}
}

func (b *liveBackend) Probe(ctx context.Context, url string) (source.Provider, *media.Info, error) {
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

func (b *liveBackend) Submit(p source.Provider, req media.Request, update func(engine.Status)) (jobHandle, error) {
	b.mu.Lock()
	eng := b.eng
	b.mu.Unlock()
	if eng == nil {
		return nil, errors.New("The program is not ready yet.")
	}
	j, err := eng.Submit(p, req, update)
	if err != nil {
		return nil, err
	}
	return j, nil
}

func (b *liveBackend) Close() {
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
func (b *liveBackend) withUpgradeHint(err error) error {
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

func (b *liveBackend) hintEnv() tools.Env {
	b.envOnce.Do(func() { b.env = tools.HintEnv() })
	return b.env
}

// Hints lists the install commands for this machine, computed once.
func (b *liveBackend) Hints(ffmpeg bool) []installHint {
	i := 0
	if ffmpeg {
		i = 1
	}
	b.hintsOnce[i].Do(func() {
		for _, h := range tools.Hints(b.hintEnv(), ffmpeg) {
			b.hints[i] = append(b.hints[i], installHint{Manager: h.Manager, Command: h.Command, Note: h.Note})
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
func (b *liveBackend) CanInstall() (ytdlp, ffmpeg bool) {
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
func (b *liveBackend) Install(ctx context.Context, ffmpeg bool, progress func(setupProgress)) error {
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
				progress(setupProgress{Step: p.Step, Done: p.Done, Total: p.Total})
			}
		},
		Logf: logf,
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

// logf drops what the installer and updater log: the screen is the
// program's, and a line written to it would break the layout.
func logf(string, ...any) {}
