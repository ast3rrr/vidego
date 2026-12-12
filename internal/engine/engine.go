// Package engine runs downloads: it fetches a plan's streams at the same
// time, then writes each output file with ffmpeg (or a rename when the
// stream is already in the right form), with progress and cancellation.
package engine

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"

	"github.com/ast3rrr/vidego/internal/media"
	"github.com/ast3rrr/vidego/internal/source"
)

// Phase of a job.
type Phase uint8

const (
	Queued      Phase = iota // waiting for a free slot
	Downloading              // fetching streams
	Processing               // muxing / encoding with ffmpeg
	Done
	Failed
	Canceled
)

// Finished reports whether the job will not change any more.
func (p Phase) Finished() bool { return p >= Done }

// String is the phase as the UI shows it.
func (p Phase) String() string {
	return [...]string{"Queued", "Downloading", "Processing", "Done", "Failed", "Canceled"}[p]
}

// Status is a snapshot of a job, safe to keep: it shares nothing with the
// engine.
type Status struct {
	Phase    Phase
	Fraction float64  // 0..1 within the phase; -1 when unknown
	Done     int64    // Downloading: bytes so far, all streams together
	Total    int64    // Downloading: bytes expected, 0 when unknown
	Speed    float64  // Downloading: bytes per second, all streams together
	Outputs  []string // Done: the files written (paths after resolving clashes)
	Err      error    // Failed: why, written for the user
}

// Options configure an engine.
type Options struct {
	FFmpeg  string // path of the ffmpeg binary; "" when there is none (see SetFFmpeg)
	MaxJobs int    // jobs running at once; queued ones wait. 0 means 2.
	TempDir string // parent of each job's work folder; "" means os.TempDir()
	// HTTP fetches cover pictures; nil means a client that gives up after
	// 15 seconds.
	HTTP *http.Client
}

// Engine runs jobs.
type Engine struct {
	opts   Options
	sem    chan struct{}
	nextID atomic.Int64

	ctx  context.Context
	stop context.CancelFunc

	mu     sync.Mutex // guards closed and wg.Add against Close
	closed bool
	wg     sync.WaitGroup

	// run and probe are replaced in tests.
	run   runFunc
	probe func(ffmpeg string) (map[string]bool, error)

	ffMu   sync.Mutex // guards the fields below
	ffmpeg string     // "" when there is none
	encFor string     // the ffmpeg encs and encErr were probed from
	encs   map[string]bool
	encErr error
}

// New makes an engine.
func New(o Options) *Engine {
	if o.MaxJobs <= 0 {
		o.MaxJobs = 2
	}
	if o.HTTP == nil {
		o.HTTP = &http.Client{Timeout: coverTimeout}
	}
	e := &Engine{opts: o, sem: make(chan struct{}, o.MaxJobs), run: runFFmpeg,
		probe: probeEncoders, ffmpeg: o.FFmpeg}
	e.ctx, e.stop = context.WithCancel(context.Background())
	return e
}

// SetFFmpeg changes the ffmpeg binary jobs use from now on, as when the
// user installs it while the app runs; "" means there is none, and jobs
// that need it fail with the reason media.Plan.NeedsFFmpeg gives.
func (e *Engine) SetFFmpeg(path string) {
	e.ffMu.Lock()
	e.ffmpeg = path
	e.ffMu.Unlock()
}

// FFmpeg is the ffmpeg binary jobs use, "" when there is none.
func (e *Engine) FFmpeg() string {
	e.ffMu.Lock()
	defer e.ffMu.Unlock()
	return e.ffmpeg
}

// Job is one submitted request.
type Job struct {
	e      *Engine
	id     int
	p      source.Provider
	req    media.Request
	plan   media.Plan
	update func(Status)
	ctx    context.Context
	cancel context.CancelFunc
	last   Status // last status delivered; touched by the job goroutine only
	cover  string // the downloaded cover picture; "" when none (yet)
}

// Submit plans req and starts it (or queues it). update gets the job's
// status from the engine's goroutines: at once with Queued, on every phase
// change, and at most about 8 times a second in between. It must not block.
// The error is NewPlan's, for the user.
func (e *Engine) Submit(p source.Provider, req media.Request, update func(Status)) (*Job, error) {
	plan, err := media.NewPlan(req)
	if err != nil {
		return nil, err
	}
	if update == nil {
		update = func(Status) {}
	}
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return nil, errors.New("The app is closing.")
	}
	e.wg.Add(1)
	e.mu.Unlock()

	ctx, cancel := context.WithCancel(e.ctx)
	j := &Job{e: e, id: int(e.nextID.Add(1)), p: p, req: req, plan: plan,
		update: update, ctx: ctx, cancel: cancel}
	go j.main()
	return j, nil
}

// Cancel stops the job and removes its partial files. It is safe to call
// more than once and after the job finished.
func (j *Job) Cancel() { j.cancel() }

// ID is unique per engine, from 1.
func (j *Job) ID() int { return j.id }

// Close cancels every job and waits for them.
func (e *Engine) Close() {
	e.mu.Lock()
	e.closed = true
	e.mu.Unlock()
	e.stop()
	e.wg.Wait()
}
