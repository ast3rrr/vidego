package main

import (
	"context"

	"github.com/ast3rrr/vidego/internal/core"
	"github.com/ast3rrr/vidego/internal/engine"
	"github.com/ast3rrr/vidego/internal/media"
	"github.com/ast3rrr/vidego/internal/source"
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

// The types the backend speaks in are the core package's, which the
// terminal UI shares with the desktop app.
type (
	jobHandle     = core.Job
	installHint   = core.Hint
	setupProgress = core.Progress
	toolset       = core.Tools
)
