package engine

import (
	"strings"
	"testing"

	"github.com/ast3rrr/vidego/internal/media"
)

// Without ffmpeg, files saved as they come still download, and the others
// fail with the reason the UI shows.
func TestWithoutFFmpeg(t *testing.T) {
	needFFmpeg(t) // for the fixtures
	r := newRig(t, 2)
	r.e.SetFFmpeg("")

	st, _ := r.run(r.req(media.AudioOnly, "", "a"))
	if st.Phase != Done {
		t.Fatalf("audio as served: %+v", st)
	}
	o := r.req(media.AudioOnly, "", "o")
	o.AudioContainer, o.Name = media.WebM, "Opus"
	if st, _ = r.run(o); st.Phase != Done {
		t.Fatalf("opus as webm: %+v", st)
	}
	p := r.req(media.Muxed, "p", "")
	p.Name = "Prog"
	if st, _ = r.run(p); st.Phase != Done {
		t.Fatalf("progressive muxed: %+v", st)
	}
	if v, a := probe(t, st.Outputs[0]); v != 1 || a != 1 {
		t.Errorf("progressive streams v=%d a=%d", v, a)
	}
	if n := r.ffruns.Load(); n != 0 {
		t.Errorf("ffmpeg ran %d times", n)
	}

	m := r.req(media.Muxed, "v", "a")
	m.Name = "Muxed"
	st, _ = r.run(m)
	if st.Phase != Failed || st.Err == nil || !strings.Contains(st.Err.Error(), "needs ffmpeg") {
		t.Fatalf("muxed without ffmpeg: %+v", st)
	}
	r.assertClean("Name.m4a", "Opus.webm", "Prog.mp4")

	r.e.SetFFmpeg(fixtures.ffmpeg) // installed while the app runs
	m.Name = "Muxed2"
	if st, _ = r.run(m); st.Phase != Done {
		t.Fatalf("muxed after SetFFmpeg: %+v", st)
	}
}
