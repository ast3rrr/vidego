// Package e2e downloads a real video through yt-dlp, the engine and ffmpeg.
// It needs the network: run with VIDEGO_NET=1.
package e2e

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ast3rrr/vidego/internal/engine"
	"github.com/ast3rrr/vidego/internal/install"
	"github.com/ast3rrr/vidego/internal/media"
	"github.com/ast3rrr/vidego/internal/source/ytdlp"
	"github.com/ast3rrr/vidego/internal/tools"
)

const zoo = "https://www.youtube.com/watch?v=jNQXAC9IVRw"

// A real Install (yt-dlp and QuickJS from GitHub) into a temp data folder,
// once per form: "zipapp" runs through the machine's Python when it has a
// real one, "onedir" is the platform build.
var (
	fixMu sync.Mutex
	fixes = map[string]*fixture{}
)

type fixture struct {
	data string
	err  error
}

func TestMain(m *testing.M) {
	code := m.Run()
	for _, f := range fixes {
		os.RemoveAll(f.data)
	}
	os.Exit(code)
}

func netOnly(t *testing.T) {
	t.Helper()
	if os.Getenv("VIDEGO_NET") == "" {
		t.Skip("set VIDEGO_NET=1 to use the network")
	}
}

func installed(t *testing.T, form string) string {
	t.Helper()
	netOnly(t)
	fixMu.Lock()
	defer fixMu.Unlock()
	f := fixes[form]
	if f == nil {
		f = &fixture{}
		fixes[form] = f
		f.data, f.err = os.MkdirTemp("", "vidego-e2e-")
		if f.err == nil {
			in := install.Installer{Data: f.data, Logf: t.Logf}
			if form == "zipapp" {
				if py, ok := tools.FindPython(); ok {
					in.Python = py.Path
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			defer cancel()
			f.err = in.Run(ctx, true, false)
		}
	}
	if f.err != nil {
		t.Fatal(f.err)
	}
	if form == "zipapp" {
		if y, err := tools.FindYTDLP(f.data); err != nil || !y.Zipapp() {
			t.Skip("no real Python 3.10+ on this machine for the zipapp form")
		}
	}
	return f.data
}

// ytdlpOptions runs the installed yt-dlp with no JavaScript runtime, or with
// the installed QuickJS as the only one when quickjs is set.
func ytdlpOptions(t *testing.T, form string, quickjs bool) ytdlp.Options {
	t.Helper()
	data := installed(t, form)
	y, err := tools.FindYTDLP(data)
	if err != nil || !y.Managed {
		t.Fatalf("FindYTDLP: %+v %v", y, err)
	}
	t.Logf("yt-dlp %s: %s %v", y.Version, y.Path, y.Args)
	o := ytdlp.Options{Bin: y.Path, BinArgs: y.Args, QuickJS: tools.QuickJS(data)}
	if o.QuickJS == "" {
		t.Fatal("QuickJS was not installed")
	}
	if quickjs {
		o.JS, o.JSPath = "quickjs", o.QuickJS
	}
	return o
}

// Install on this machine, then a probe through it with QuickJS forced as
// the only JavaScript runtime.
func TestInstallThenProbeWithQuickJS(t *testing.T) {
	for _, form := range []string{"zipapp", "onedir"} {
		t.Run(form, func(t *testing.T) {
			o := ytdlpOptions(t, form, true)
			p := ytdlp.New(o)
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			start := time.Now()
			info, err := p.Probe(ctx, zoo)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("probe took %v", time.Since(start))
			if p.JS() != "quickjs" || len(info.Formats) == 0 {
				t.Fatalf("runtime %q, %d formats", p.JS(), len(info.Formats))
			}
			// And with no runtime at all, QuickJS is only the fallback.
			p2 := ytdlp.New(ytdlpOptions(t, form, false))
			if _, err := p2.Probe(ctx, zoo); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// The QuickJS binary the installer verified runs JavaScript.
func TestInstalledQuickJSRuns(t *testing.T) {
	data := installed(t, "onedir")
	out, err := exec.Command(tools.QuickJS(data), "-e", "console.log(6*7)").Output()
	if err != nil || strings.TrimSpace(string(out)) != "42" {
		t.Fatalf("%q %v", out, err)
	}
}

// Where Install can set up ffmpeg (Windows, glibc Linux), do it for real.
func TestInstallFFmpeg(t *testing.T) {
	netOnly(t)
	if !install.CanFFmpeg(runtime.GOOS, runtime.GOARCH, false) {
		t.Skip("Install does not set up ffmpeg on " + runtime.GOOS + "/" + runtime.GOARCH)
	}
	data := t.TempDir()
	in := install.Installer{Data: data, Logf: t.Logf}
	var last install.Progress
	in.Progress = func(p install.Progress) { last = p }
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	if err := in.FFmpeg(ctx); err != nil {
		t.Fatal(err)
	}
	p, ok := tools.ManagedFFmpeg(data)
	if !ok {
		t.Fatal("not found after install")
	}
	out, err := exec.Command(p, "-hide_banner", "-encoders").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, enc := range []string{"aac", "libmp3lame", "libopus"} {
		if !strings.Contains(string(out), " "+enc+" ") {
			t.Errorf("no %s encoder", enc)
		}
	}
	t.Logf("%s; last step %q", p, last.Step)
}

func TestDownload(t *testing.T) {
	ff, ok := tools.FindFFmpeg("")
	if !ok {
		t.Skip("no ffmpeg")
	}
	ffmpeg := ff.Path
	p := ytdlp.New(ytdlpOptions(t, "zipapp", false))
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	info, err := p.Probe(ctx, zoo)
	if err != nil {
		t.Fatal(err)
	}
	e := engine.New(engine.Options{FFmpeg: ffmpeg, TempDir: t.TempDir()})
	defer e.Close()

	cases := []struct {
		name   string
		edit   func(*media.Request)
		files  int
		stream []string // codec_type list of the first file, as ffprobe gives it
	}{
		{"muxed-mp4-copy", func(r *media.Request) {}, 1, []string{"video", "audio"}},
		{"separate", func(r *media.Request) { r.Mode = media.Separate }, 2, []string{"video"}},
		{"audio-mp3", func(r *media.Request) {
			r.Mode, r.AudioContainer, r.AudioCodec = media.AudioOnly, media.MP3File, media.MP3
		}, 1, []string{"audio"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := media.Defaults(info)
			req.Dir, req.Name = t.TempDir(), "zoo"
			tc.edit(&req)
			done := make(chan engine.Status, 1)
			var downloading bool
			_, err := e.Submit(p, req, func(s engine.Status) {
				if s.Phase == engine.Downloading {
					downloading = true
				}
				if s.Phase.Finished() {
					done <- s
				}
			})
			if err != nil {
				t.Fatal(err)
			}
			var s engine.Status
			select {
			case s = <-done:
			case <-ctx.Done():
				t.Fatal("timed out")
			}
			if s.Phase != engine.Done {
				t.Fatalf("phase %v: %v", s.Phase, s.Err)
			}
			if !downloading || len(s.Outputs) != tc.files {
				t.Fatalf("downloading seen %v, outputs %q", downloading, s.Outputs)
			}
			out, err := exec.Command(strings.TrimSuffix(ffmpeg, "ffmpeg")+"ffprobe", "-v", "error",
				"-show_entries", "stream=codec_type", "-of", "csv=p=0", s.Outputs[0]).Output()
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Fields(string(out)); strings.Join(got, ",") != strings.Join(tc.stream, ",") {
				t.Errorf("%s streams %q, want %q", s.Outputs[0], got, tc.stream)
			}
		})
	}
}

// TestDownloadQuickJS downloads with QuickJS as the JavaScript runtime.
func TestDownloadQuickJS(t *testing.T) {
	ff, ok := tools.FindFFmpeg("")
	if !ok {
		t.Skip("no ffmpeg")
	}
	ffmpeg := ff.Path
	p := ytdlp.New(ytdlpOptions(t, "onedir", true))
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	info, err := p.Probe(ctx, zoo)
	if err != nil {
		t.Fatal(err)
	}
	if p.JS() != "quickjs" {
		t.Fatalf("runtime %q", p.JS())
	}
	e := engine.New(engine.Options{FFmpeg: ffmpeg, TempDir: t.TempDir()})
	defer e.Close()
	req := media.Defaults(info)
	req.Dir, req.Name = t.TempDir(), "zoo"
	done := make(chan engine.Status, 1)
	if _, err := e.Submit(p, req, func(s engine.Status) {
		if s.Phase.Finished() {
			done <- s
		}
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case s := <-done:
		if s.Phase != engine.Done {
			t.Fatalf("phase %v: %v", s.Phase, s.Err)
		}
	case <-ctx.Done():
		t.Fatal("timed out")
	}
}
