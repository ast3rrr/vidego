package main

import (
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/ast3rrr/vidego/internal/core"
	"github.com/ast3rrr/vidego/internal/engine"
)

// TestRealSnapshot probes and downloads a real video through the view, with
// VIDEGO_NET=1 and VIDEGO_SNAP set.
func TestRealSnapshot(t *testing.T) {
	if os.Getenv("VIDEGO_NET") == "" || os.Getenv("VIDEGO_SNAP") == "" {
		t.Skip("set VIDEGO_NET=1 and VIDEGO_SNAP")
	}
	be := core.New(core.Options{})
	defer be.Close()
	q := make(chan func(), 256)
	a := newApp(be, appOptions{Dir: t.TempDir()})
	a.update = func(f func()) { q <- f }
	tt := ui.NewTester(a.view, 1040, 700)
	a.url = "https://www.youtube.com/watch?v=jNQXAC9IVRw"
	a.fetch()
	drain := func(until func() bool) {
		deadline := time.Now().Add(90 * time.Second)
		for !until() && time.Now().Before(deadline) {
			select {
			case f := <-q:
				f()
			case <-time.After(100 * time.Millisecond):
			}
			tt.Advance(100 * time.Millisecond)
			tt.Frame()
		}
	}
	drain(func() bool { return a.info != nil || a.fetchErr != "" })
	if a.info == nil {
		t.Fatal(a.fetchErr)
	}
	for i := 0; i < 20; i++ {
		tt.Advance(100 * time.Millisecond)
		tt.Frame()
		time.Sleep(50 * time.Millisecond)
	}
	saveSnap(t, tt, "5-real-loaded")
	a.download()
	tt.Advance(time.Second) // the downloads panel slides in
	drain(func() bool { return len(a.jobs) > 0 && a.jobs[0].phase.Finished() })
	if a.jobs[0].phase != engine.Done {
		t.Fatalf("job %v: %s", a.jobs[0].phase, a.jobs[0].detail)
	}
	tt.Frame()
	saveSnap(t, tt, "6-real-done")
}
