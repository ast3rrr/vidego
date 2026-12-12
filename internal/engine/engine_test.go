package engine

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ast3rrr/vidego/internal/media"
	"github.com/ast3rrr/vidego/internal/source"
)

const ffmpegBin = "/opt/homebrew/bin/ffmpeg"

var fixtures struct {
	dir                  string
	vid, aac, opus, prog string
	vp9, cover           string // for the metadata tests; vp9 is "" when ffmpeg cannot encode it
	ffmpeg, ffprobe      string
}

func TestMain(m *testing.M) {
	code := func() int {
		if p, err := exec.LookPath(ffmpegBin); err == nil {
			fixtures.ffmpeg = p
		} else if p, err := exec.LookPath("ffmpeg"); err == nil {
			fixtures.ffmpeg = p
		}
		fixtures.ffprobe, _ = exec.LookPath("ffprobe")
		if fixtures.ffmpeg != "" {
			dir, err := os.MkdirTemp("", "vidego-fixtures-*")
			if err != nil {
				panic(err)
			}
			defer os.RemoveAll(dir)
			fixtures.dir = dir
			gen := func(out string, args ...string) string {
				p := filepath.Join(dir, out)
				a := append([]string{"-hide_banner", "-loglevel", "error", "-y"}, args...)
				if b, err := exec.Command(fixtures.ffmpeg, append(a, p)...).CombinedOutput(); err != nil {
					panic(string(b))
				}
				return p
			}
			v := []string{"-f", "lavfi", "-i", "testsrc=size=160x120:rate=15:duration=2"}
			a := []string{"-f", "lavfi", "-i", "sine=frequency=440:duration=2"}
			fixtures.vid = gen("v.mp4", append(v, "-c:v", "libx264", "-pix_fmt", "yuv420p")...)
			fixtures.aac = gen("a.m4a", append(a, "-c:a", "aac")...)
			fixtures.opus = gen("o.webm", append(a, "-c:a", "libopus")...)
			fixtures.cover = gen("cover.jpg", append(v, "-frames:v", "1")...)
			// Not every ffmpeg build has a VP9 encoder; its tests skip without.
			vp9 := filepath.Join(dir, "v.webm")
			if exec.Command(fixtures.ffmpeg, append(append([]string{"-hide_banner", "-loglevel", "error", "-y"}, v...),
				"-c:v", "libvpx-vp9", "-b:v", "0", "-crf", "45", vp9)...).Run() == nil {
				fixtures.vp9 = vp9
			}
			fixtures.prog = gen("p.mp4", append(append(v, a...), "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac")...)
		}
		return m.Run()
	}()
	os.Exit(code)
}

func needFFmpeg(t *testing.T) {
	t.Helper()
	if fixtures.ffmpeg == "" || fixtures.ffprobe == "" {
		t.Skip("ffmpeg/ffprobe not available")
	}
}

// fakeProvider copies fixture files into the job's dir in chunks.
type fakeProvider struct {
	files map[string]string // format ID -> fixture path
	chunk int
	calls atomic.Int32

	barrier  int32 // when > 0, Fetch blocks until this many are in flight
	inflight atomic.Int32
	maxSeen  atomic.Int32

	failID string        // Fetch of this ID fails
	hold   chan struct{} // when set, Fetch blocks (after starting) until closed or canceled
	hammer int           // extra progress calls per chunk

	started chan string // receives the ID when a fetch starts, if non-nil
}

func (f *fakeProvider) Name() string      { return "fake" }
func (f *fakeProvider) Match(string) bool { return true }
func (f *fakeProvider) Probe(context.Context, string) (*media.Info, error) {
	return nil, errors.New("no")
}

func (f *fakeProvider) Fetch(ctx context.Context, info *media.Info, id, dir string, progress func(source.Progress)) (string, error) {
	f.calls.Add(1)
	n := f.inflight.Add(1)
	defer f.inflight.Add(-1)
	for {
		m := f.maxSeen.Load()
		if n <= m || f.maxSeen.CompareAndSwap(m, n) {
			break
		}
	}
	if f.started != nil {
		select {
		case f.started <- id:
		default:
		}
	}
	if f.barrier > 0 {
		deadline := time.After(5 * time.Second)
		for f.calls.Load() < f.barrier {
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-deadline:
				return "", errors.New("barrier timeout")
			case <-time.After(time.Millisecond):
			}
		}
	}
	if id == f.failID {
		return "", errors.New("boom " + id)
	}
	if f.hold != nil {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-f.hold:
		}
	}
	src := f.files[id]
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()
	st, _ := in.Stat()
	out := filepath.Join(dir, "dl"+filepath.Ext(src))
	w, err := os.Create(out)
	if err != nil {
		return "", err
	}
	defer w.Close()
	chunk := f.chunk
	if chunk == 0 {
		chunk = 1 << 20
	}
	buf := make([]byte, chunk)
	var done int64
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		k, rerr := in.Read(buf)
		if k > 0 {
			w.Write(buf[:k])
			done += int64(k)
			progress(source.Progress{Done: done, Total: st.Size(), Speed: 1000})
			for i := 0; i < f.hammer; i++ {
				progress(source.Progress{Done: done, Total: st.Size(), Speed: 1000})
			}
		}
		if rerr == io.EOF {
			return out, nil
		}
		if rerr != nil {
			return "", rerr
		}
	}
}

// sizeOf is 0 for a fixture that is not there, as without ffmpeg.
func sizeOf(p string) int64 {
	st, err := os.Stat(p)
	if err != nil {
		return 0
	}
	return st.Size()
}

// info builds an Info whose formats match the fixtures.
func info(f *fakeProvider) *media.Info {
	return &media.Info{Title: "t", Duration: 2 * time.Second, Formats: []media.Format{
		{ID: "v", Ext: "mp4", VCodec: media.H264, Width: 160, Height: 120, Bitrate: 200, Size: sizeOf(fixtures.vid)},
		{ID: "a", Ext: "m4a", ACodec: media.AAC, Bitrate: 128, Size: sizeOf(fixtures.aac)},
		{ID: "o", Ext: "webm", ACodec: media.Opus, Bitrate: 128, Size: sizeOf(fixtures.opus)},
		{ID: "p", Ext: "mp4", VCodec: media.H264, ACodec: media.AAC, Bitrate: 300, Size: sizeOf(fixtures.prog)},
	}}
}

func newProvider() *fakeProvider {
	return &fakeProvider{files: map[string]string{"v": fixtures.vid, "a": fixtures.aac, "o": fixtures.opus, "p": fixtures.prog}}
}

type recorder struct {
	mu   sync.Mutex
	got  []Status
	done chan struct{}
	once sync.Once
	busy atomic.Int32
	bad  atomic.Bool
}

func newRecorder() *recorder { return &recorder{done: make(chan struct{})} }

func (r *recorder) update(s Status) {
	if r.busy.Add(1) != 1 {
		r.bad.Store(true) // concurrent calls
	}
	defer r.busy.Add(-1)
	r.mu.Lock()
	if n := len(r.got); n > 0 && r.got[n-1].Phase.Finished() {
		r.bad.Store(true) // call after terminal status
	}
	r.got = append(r.got, s)
	r.mu.Unlock()
	if s.Phase.Finished() {
		r.once.Do(func() { close(r.done) })
	}
}

func (r *recorder) wait(t *testing.T) Status {
	t.Helper()
	select {
	case <-r.done:
	case <-time.After(30 * time.Second):
		t.Fatal("job did not finish")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.bad.Load() {
		t.Error("update called concurrently or after the terminal status")
	}
	return r.got[len(r.got)-1]
}

func (r *recorder) phases() []Phase {
	r.mu.Lock()
	defer r.mu.Unlock()
	var p []Phase
	for _, s := range r.got {
		p = append(p, s.Phase)
	}
	return p
}

type rig struct {
	t         *testing.T
	e         *Engine
	p         *fakeProvider
	dest, tmp string
	ffruns    atomic.Int32
}

func newRig(t *testing.T, maxJobs int) *rig {
	r := &rig{t: t, p: newProvider(), dest: t.TempDir(), tmp: t.TempDir()}
	r.e = New(Options{FFmpeg: fixtures.ffmpeg, MaxJobs: maxJobs, TempDir: r.tmp})
	real := r.e.run
	r.e.run = func(ctx context.Context, bin string, args []string, on func(time.Duration)) error {
		r.ffruns.Add(1)
		return real(ctx, bin, args, on)
	}
	t.Cleanup(r.e.Close)
	return r
}

func (r *rig) req(mode media.Mode, v, a string) media.Request {
	return media.Request{Info: info(r.p), Mode: mode, Video: v, Audio: a,
		VideoContainer: media.MP4, AudioContainer: media.M4A,
		VideoCodec: media.Copy, AudioCodec: media.Copy, Dir: r.dest, Name: "Name"}
}

func (r *rig) run(req media.Request) (Status, *recorder) {
	r.t.Helper()
	rec := newRecorder()
	if _, err := r.e.Submit(r.p, req, rec.update); err != nil {
		r.t.Fatal(err)
	}
	return rec.wait(r.t), rec
}

func (r *rig) assertClean(want ...string) {
	r.t.Helper()
	ents, _ := os.ReadDir(r.dest)
	var names []string
	for _, e := range ents {
		names = append(names, e.Name())
	}
	if len(names) != len(want) {
		r.t.Errorf("dest has %v, want %v", names, want)
	}
	if ents, _ := os.ReadDir(r.tmp); len(ents) != 0 {
		r.t.Errorf("temp dir not empty: %v", ents)
	}
}

type probeStream struct {
	CodecType string `json:"codec_type"`
	CodecName string `json:"codec_name"`
}

func probe(t *testing.T, path string) (video, audio int) {
	t.Helper()
	out, err := exec.Command(fixtures.ffprobe, "-v", "error", "-show_streams", "-of", "json", path).Output()
	if err != nil {
		t.Fatalf("ffprobe %s: %v", path, err)
	}
	var d struct{ Streams []probeStream }
	if err := json.Unmarshal(out, &d); err != nil {
		t.Fatal(err)
	}
	for _, s := range d.Streams {
		switch s.CodecType {
		case "video":
			video++
		case "audio":
			audio++
		}
	}
	return
}

func TestMuxedCopy(t *testing.T) {
	needFFmpeg(t)
	r := newRig(t, 2)
	st, rec := r.run(r.req(media.Muxed, "v", "a"))
	if st.Phase != Done || st.Fraction != 1 || len(st.Outputs) != 1 {
		t.Fatalf("status %+v", st)
	}
	if v, a := probe(t, st.Outputs[0]); v != 1 || a != 1 {
		t.Errorf("streams v=%d a=%d", v, a)
	}
	if st.Outputs[0] != filepath.Join(r.dest, "Name.mp4") {
		t.Errorf("path %s", st.Outputs[0])
	}
	if ph := rec.phases(); ph[0] != Queued {
		t.Errorf("first phase %v", ph[0])
	}
	r.assertClean("Name.mp4")
}

func TestSeparate(t *testing.T) {
	needFFmpeg(t)
	r := newRig(t, 2)
	st, _ := r.run(r.req(media.Separate, "v", "a"))
	if st.Phase != Done || len(st.Outputs) != 2 {
		t.Fatalf("status %+v", st)
	}
	if v, a := probe(t, filepath.Join(r.dest, "Name.mp4")); v != 1 || a != 0 {
		t.Errorf("video file v=%d a=%d", v, a)
	}
	if v, a := probe(t, filepath.Join(r.dest, "Name.m4a")); v != 0 || a != 1 {
		t.Errorf("audio file v=%d a=%d", v, a)
	}
	r.assertClean("Name.mp4", "Name.m4a")
}

func TestFastPath(t *testing.T) {
	needFFmpeg(t)
	r := newRig(t, 2)
	st, _ := r.run(r.req(media.AudioOnly, "", "a"))
	if st.Phase != Done {
		t.Fatalf("status %+v", st)
	}
	if n := r.ffruns.Load(); n != 0 {
		t.Errorf("ffmpeg ran %d times on the fast path", n)
	}
	if v, a := probe(t, st.Outputs[0]); v != 0 || a != 1 {
		t.Errorf("v=%d a=%d", v, a)
	}
	r.assertClean("Name.m4a")
}

func TestOpusToMP3(t *testing.T) {
	needFFmpeg(t)
	r := newRig(t, 2)
	req := r.req(media.AudioOnly, "", "o")
	req.AudioContainer = media.MP3File
	req.AudioCodec = media.MP3
	st, _ := r.run(req)
	if st.Phase != Done {
		t.Fatalf("status %+v", st)
	}
	if r.ffruns.Load() != 1 {
		t.Errorf("ffmpeg runs %d", r.ffruns.Load())
	}
	if _, a := probe(t, st.Outputs[0]); a != 1 || filepath.Ext(st.Outputs[0]) != ".mp3" {
		t.Errorf("output %v", st.Outputs)
	}
}

func TestVideoEncode(t *testing.T) {
	needFFmpeg(t)
	r := newRig(t, 2)
	req := r.req(media.VideoOnly, "v", "")
	req.VideoCodec = media.H265
	st, _ := r.run(req)
	if st.Phase != Done {
		t.Fatalf("status %+v", st)
	}
	if v, a := probe(t, st.Outputs[0]); v != 1 || a != 0 {
		t.Errorf("v=%d a=%d", v, a)
	}
}

func TestVideoOnlyDropsAudio(t *testing.T) {
	needFFmpeg(t)
	r := newRig(t, 2)
	st, _ := r.run(r.req(media.VideoOnly, "p", ""))
	if st.Phase != Done {
		t.Fatalf("status %+v", st)
	}
	if r.ffruns.Load() != 1 {
		t.Errorf("ffmpeg should run to strip audio; runs=%d", r.ffruns.Load())
	}
	if v, a := probe(t, st.Outputs[0]); v != 1 || a != 0 {
		t.Errorf("v=%d a=%d", v, a)
	}
}

func TestMuxedFetchesAtOnce(t *testing.T) {
	needFFmpeg(t)
	r := newRig(t, 2)
	r.p.barrier = 2
	st, _ := r.run(r.req(media.Muxed, "v", "a"))
	if st.Phase != Done {
		t.Fatalf("status %+v", st)
	}
	if r.p.maxSeen.Load() != 2 {
		t.Errorf("max in flight %d", r.p.maxSeen.Load())
	}
}

func TestNameClash(t *testing.T) {
	needFFmpeg(t)
	r := newRig(t, 2)
	os.WriteFile(filepath.Join(r.dest, "Name.mp4"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(r.dest, "Name (1).mp4"), []byte("x"), 0o644)
	st, _ := r.run(r.req(media.Muxed, "v", "a"))
	if st.Phase != Done || st.Outputs[0] != filepath.Join(r.dest, "Name (2).mp4") {
		t.Fatalf("status %+v", st)
	}
	if b, _ := os.ReadFile(filepath.Join(r.dest, "Name.mp4")); string(b) != "x" {
		t.Error("existing file was touched")
	}
	r.assertClean("Name.mp4", "Name (1).mp4", "Name (2).mp4")
}

func TestCancelDuringDownload(t *testing.T) {
	needFFmpeg(t)
	r := newRig(t, 2)
	r.p.hold = make(chan struct{})
	r.p.started = make(chan string, 4)
	rec := newRecorder()
	j, err := r.e.Submit(r.p, r.req(media.Muxed, "v", "a"), rec.update)
	if err != nil {
		t.Fatal(err)
	}
	<-r.p.started
	j.Cancel()
	j.Cancel()
	st := rec.wait(t)
	if st.Phase != Canceled {
		t.Fatalf("status %+v", st)
	}
	j.Cancel() // after finish
	r.assertClean()
}

func TestCancelDuringProcessing(t *testing.T) {
	if fixtures.ffmpeg == "" {
		t.Skip("fixtures need ffmpeg")
	}
	r := newRig(t, 2)
	started := make(chan struct{})
	r.e.run = func(ctx context.Context, bin string, args []string, on func(time.Duration)) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	}
	req := r.req(media.Muxed, "v", "a")
	rec := newRecorder()
	j, _ := r.e.Submit(r.p, req, rec.update)
	<-started
	j.Cancel()
	if st := rec.wait(t); st.Phase != Canceled {
		t.Fatalf("status %+v", st)
	}
	r.assertClean()
}

func TestFetchError(t *testing.T) {
	needFFmpeg(t)
	r := newRig(t, 2)
	r.p.failID = "a"
	r.p.hold = make(chan struct{}) // "v" waits until canceled by the sibling's failure
	st, _ := r.run(r.req(media.Muxed, "v", "a"))
	if st.Phase != Failed || st.Err == nil || !strings.Contains(st.Err.Error(), "boom a") {
		t.Fatalf("status %+v", st)
	}
	if r.p.inflight.Load() != 0 {
		t.Error("sibling fetch still running")
	}
	r.assertClean()
}

func TestFFmpegFailure(t *testing.T) {
	needFFmpeg(t)
	r := newRig(t, 2)
	r.p.files["v"] = fixtures.aac // not a video: ffmpeg must fail
	st, _ := r.run(r.req(media.Muxed, "v", "a"))
	if st.Phase != Failed || st.Err == nil || !strings.HasPrefix(st.Err.Error(), "ffmpeg failed: ") {
		t.Fatalf("status %+v", st)
	}
	r.assertClean()
}

func TestMissingEncoder(t *testing.T) {
	needFFmpeg(t)
	r := newRig(t, 2)
	r.e.probe = func(string) (map[string]bool, error) { return map[string]bool{}, nil }
	req := r.req(media.VideoOnly, "v", "")
	req.VideoCodec = media.AV1
	st, _ := r.run(req)
	if st.Phase != Failed || !strings.Contains(st.Err.Error(), "AV1") {
		t.Fatalf("status %+v", st)
	}
	r.assertClean()
}

func TestMaxJobsOne(t *testing.T) {
	needFFmpeg(t)
	r := newRig(t, 1)
	r.p.hold = make(chan struct{})
	r.p.started = make(chan string, 8)
	rec1, rec2 := newRecorder(), newRecorder()
	req := r.req(media.AudioOnly, "", "a")
	req.Name = "one"
	if _, err := r.e.Submit(r.p, req, rec1.update); err != nil {
		t.Fatal(err)
	}
	<-r.p.started
	req.Name = "two"
	if _, err := r.e.Submit(r.p, req, rec2.update); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if r.p.calls.Load() != 1 {
		t.Errorf("second job started early: %d fetches", r.p.calls.Load())
	}
	if ph := rec2.phases(); len(ph) != 1 || ph[0] != Queued {
		t.Errorf("second job phases %v", ph)
	}
	close(r.p.hold)
	if st := rec1.wait(t); st.Phase != Done {
		t.Fatalf("%+v", st)
	}
	if st := rec2.wait(t); st.Phase != Done {
		t.Fatalf("%+v", st)
	}
}

func TestThrottle(t *testing.T) {
	needFFmpeg(t)
	r := newRig(t, 2)
	r.p.chunk = 64
	r.p.hammer = 5
	_, rec := r.run(r.req(media.AudioOnly, "", "a"))
	ph := rec.phases()
	if ph[0] != Queued || ph[len(ph)-1] != Done {
		t.Errorf("phases %v", ph)
	}
	terminal := 0
	for _, p := range ph {
		if p.Finished() {
			terminal++
		}
	}
	if terminal != 1 {
		t.Errorf("%d terminal statuses", terminal)
	}
	// ~700 chunks * 6 progress calls, over a short run: only a handful of updates.
	if len(ph) > 40 {
		t.Errorf("%d updates", len(ph))
	}
}

func TestProgressAggregation(t *testing.T) {
	needFFmpeg(t)
	r := newRig(t, 2)
	r.p.chunk = 512
	_, rec := r.run(r.req(media.Muxed, "v", "a"))
	rec.mu.Lock()
	defer rec.mu.Unlock()
	want := sizeOf(fixtures.vid) + sizeOf(fixtures.aac)
	for _, s := range rec.got {
		if s.Phase == Downloading && s.Total != 0 && s.Total != want {
			t.Errorf("total %d, want %d", s.Total, want)
		}
		if s.Fraction > 1 {
			t.Errorf("fraction %v", s.Fraction)
		}
	}
}

func TestCloseNoLeaks(t *testing.T) {
	needFFmpeg(t)
	before := runtime.NumGoroutine()
	r := newRig(t, 1)
	r.p.hold = make(chan struct{})
	for i := 0; i < 3; i++ {
		rec := newRecorder()
		if _, err := r.e.Submit(r.p, r.req(media.Muxed, "v", "a"), rec.update); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(100 * time.Millisecond)
	r.e.Close()
	r.e.Close()
	if _, err := r.e.Submit(r.p, r.req(media.Muxed, "v", "a"), nil); err == nil {
		t.Error("submit after close should fail")
	}
	time.Sleep(100 * time.Millisecond)
	if after := runtime.NumGoroutine(); after > before+1 {
		t.Errorf("goroutines %d -> %d", before, after)
	}
	r.assertClean()
}

func TestPlanErrorReturned(t *testing.T) {
	e := New(Options{})
	defer e.Close()
	_, err := e.Submit(nil, media.Request{}, nil)
	if err == nil || err.Error() != "Nothing loaded yet." {
		t.Errorf("err %v", err)
	}
}

func TestParseProgress(t *testing.T) {
	cases := []struct {
		in string
		d  time.Duration
		ok bool
	}{
		{"out_time_us=1500000", 1500 * time.Millisecond, true},
		{"out_time_ms=2000000", 2 * time.Second, true},
		{"out_time_us=N/A", 0, false},
		{"out_time_us=-9223372036854775808", 0, false},
		{"out_time=00:00:01.5", 0, false},
		{"progress=continue", 0, false},
		{"", 0, false},
	}
	for _, c := range cases {
		d, ok := parseProgress([]byte(c.in))
		if d != c.d || ok != c.ok {
			t.Errorf("%q: %v %v", c.in, d, ok)
		}
	}
}

func TestParseEncoders(t *testing.T) {
	out := "Encoders:\n V..... = Video\n ------\n V....D libx264              libx264 H.264\n A....D aac                  AAC\n V....D h264_videotoolbox    VideoToolbox\n"
	s := parseEncoders(out)
	if !s["libx264"] || !s["aac"] || !s["h264_videotoolbox"] || s["Video"] || len(s) != 3 {
		t.Errorf("%v", s)
	}
}

func TestTailBuf(t *testing.T) {
	var b tailBuf
	for i := 0; i < 1000; i++ {
		b.Write([]byte("line of noise\n"))
	}
	b.Write([]byte("the end\n"))
	if len(b.b) > tailSize || b.lastLine() != "the end" {
		t.Errorf("len %d last %q", len(b.b), b.lastLine())
	}
	b.Write(make([]byte, 3*tailSize))
	if len(b.b) != tailSize {
		t.Errorf("len %d", len(b.b))
	}
}

func TestBuildArgs(t *testing.T) {
	inf := &media.Info{Formats: []media.Format{{ID: "p", VCodec: media.H264, ACodec: media.AAC, Bitrate: 100}}}
	o := media.Output{Container: media.MP4,
		Video: &media.Track{Format: "p", From: media.H264, Codec: media.H265},
		Audio: &media.Track{Format: "p", From: media.AAC, Codec: media.Copy}}
	args, err := buildArgs(o, map[string]string{"p": "in.mp4"}, inf, map[string]bool{"hevc_videotoolbox": true}, "out.mp4", extras{})
	if err != nil {
		t.Fatal(err)
	}
	s := strings.Join(args, " ")
	for _, w := range []string{"-i in.mp4 -map 0:v:0 -map 0:a:0", "-c:v hevc_videotoolbox -b:v 1000k", "-c:a copy", "-movflags +faststart", "-tag:v:0 hvc1", "-progress pipe:1 -nostats out.mp4"} {
		if !strings.Contains(s, w) {
			t.Errorf("missing %q in %s", w, s)
		}
	}
	if strings.Count(s, "-i ") != 1 {
		t.Errorf("input should be shared: %s", s)
	}
}
