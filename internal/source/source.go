// Package source defines where videos come from. Each site is a Provider;
// the app asks a Registry which one handles a URL.
package source

import (
	"context"
	"errors"

	"github.com/ast3rrr/vidego/internal/media"
)

// Progress of one stream's download.
type Progress struct {
	Done  int64   // bytes written so far
	Total int64   // bytes expected, 0 when unknown
	Speed float64 // bytes per second, 0 when unknown
}

// Provider knows one site (or a family of them).
type Provider interface {
	// Name is a short lowercase name, e.g. "youtube".
	Name() string
	// Match reports whether the provider handles this URL. It must be
	// cheap: no network.
	Match(rawURL string) bool
	// Probe reads what the URL offers.
	Probe(ctx context.Context, rawURL string) (*media.Info, error)
	// Fetch downloads one format of info into dir, a folder of its own
	// that the caller made and removes, and returns the file's path.
	// progress may be called from any goroutine, often; it must be fast.
	// Canceling ctx stops the download and returns ctx.Err().
	Fetch(ctx context.Context, info *media.Info, formatID, dir string, progress func(Progress)) (string, error)
}

// ErrUnsupported is returned for a URL no provider handles.
var ErrUnsupported = errors.New("This link isn't supported yet. Paste a YouTube link.")

// Registry is the providers, asked in order.
type Registry []Provider

// For returns the first provider that matches the URL.
func (r Registry) For(rawURL string) (Provider, error) {
	for _, p := range r {
		if p.Match(rawURL) {
			return p, nil
		}
	}
	return nil, ErrUnsupported
}
