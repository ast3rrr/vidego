package install

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ast3rrr/vidego/internal/tools"
	"github.com/ulikunitz/xz"
)

func sum(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

func makeZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for name, body := range files {
		h := &zip.FileHeader{Name: name, Method: zip.Deflate}
		h.SetMode(0o755)
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(body))
	}
	zw.Close()
	return b.Bytes()
}

type tarEntry struct {
	name, body, link string
}

func makeTarXZ(t *testing.T, ents ...tarEntry) []byte {
	t.Helper()
	var b bytes.Buffer
	xw, err := xz.NewWriter(&b)
	if err != nil {
		t.Fatal(err)
	}
	tw := tar.NewWriter(xw)
	for _, e := range ents {
		h := &tar.Header{Name: e.name, Mode: 0o755, Size: int64(len(e.body)), Typeflag: tar.TypeReg}
		if e.link != "" {
			h = &tar.Header{Name: e.name, Typeflag: tar.TypeSymlink, Linkname: e.link}
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		tw.Write([]byte(e.body))
	}
	tw.Close()
	xw.Close()
	return b.Bytes()
}

// fake serves GitHub's layout from memory: yt-dlp's latest redirect and
// release files, QuickJS's and BtbN's.
type fake struct {
	*httptest.Server
	mu    sync.Mutex
	files map[string][]byte // URL path -> body
	hits  atomic.Int32      // requests of the latest redirect
	tag   string
}

func newFake(t *testing.T, tag string) *fake {
	t.Helper()
	f := &fake{files: map[string][]byte{}, tag: tag}
	mux := http.NewServeMux()
	mux.HandleFunc("/yt-dlp/yt-dlp/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		f.hits.Add(1)
		http.Redirect(w, r, "/yt-dlp/yt-dlp/releases/tag/"+f.tag, http.StatusFound)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		b, ok := f.files[r.URL.Path]
		f.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write(b)
	})
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	return f
}

func (f *fake) put(path string, body []byte) {
	f.mu.Lock()
	f.files[path] = body
	f.mu.Unlock()
}

// release publishes a yt-dlp release: files by name plus SHA2-256SUMS, where
// claim overrides what the sums say about a name.
func (f *fake) release(tag string, files map[string][]byte, claim map[string]string) {
	base := "/yt-dlp/yt-dlp/releases/download/" + tag + "/"
	var sums strings.Builder
	for name, b := range files {
		f.put(base+name, b)
		s := sum(b)
		if c, ok := claim[name]; ok {
			s = c
		}
		fmt.Fprintf(&sums, "%s  %s\n", s, name)
	}
	fmt.Fprintf(&sums, "%s  other.zip\n", strings.Repeat("0", 64))
	f.put(base+"SHA2-256SUMS", []byte(sums.String()))
}

func (f *fake) installer(t *testing.T, goos, goarch string) *Installer {
	return &Installer{
		Data: filepath.Join(t.TempDir(), "data"), Base: f.URL, Client: f.Client(),
		GOOS: goos, GOARCH: goarch,
		Verify: func(context.Context, string, []string, string) error { return nil },
		Logf:   t.Logf,
	}
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// assertEmpty fails when the data folder holds anything.
func assertEmpty(t *testing.T, data string) {
	t.Helper()
	var left []string
	filepath.Walk(data, func(p string, info os.FileInfo, err error) error {
		if err == nil && p != data {
			left = append(left, strings.TrimPrefix(p, data))
		}
		return nil
	})
	if len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestYTDLPOnedir(t *testing.T) {
	f := newFake(t, "2099.01.02")
	z := makeZip(t, map[string]string{"yt-dlp_linux": "exe", "_internal/lib.so": "lib"})
	f.release("2099.01.02", map[string][]byte{"yt-dlp_linux.zip": z}, nil)
	in := f.installer(t, "linux", "amd64")
	var steps []string
	var sawBytes bool
	in.Progress = func(p Progress) {
		if len(steps) == 0 || steps[len(steps)-1] != p.Step {
			steps = append(steps, p.Step)
		}
		sawBytes = sawBytes || p.Done == int64(len(z)) && p.Total == int64(len(z))
	}
	v, err := in.YTDLP(context.Background())
	if err != nil || v != "2099.01.02" {
		t.Fatalf("YTDLP = %q, %v", v, err)
	}
	dir := filepath.Join(tools.UpdateDir(in.Data), "2099.01.02")
	if b, _ := os.ReadFile(filepath.Join(dir, "_internal", "lib.so")); string(b) != "lib" {
		t.Errorf("lib: %q", b)
	}
	if st, err := os.Stat(filepath.Join(dir, "yt-dlp_linux")); err != nil || st.Mode()&0o111 == 0 && runtime.GOOS != "windows" {
		t.Errorf("exe: %v %v", st, err)
	}
	if !sawBytes || strings.Join(steps, ",") != "Downloading yt-dlp,Unpacking yt-dlp,Verifying yt-dlp" {
		t.Errorf("progress %v, final byte count seen %v", steps, sawBytes)
	}
	ents, _ := os.ReadDir(in.Data)
	if len(ents) != 1 || ents[0].Name() != "yt-dlp" {
		t.Errorf("data holds %v", ents)
	}
	// Again: nothing to do.
	if _, err := in.YTDLP(context.Background()); err != nil {
		t.Error(err)
	}
}

func TestYTDLPMacRemovesPythonFramework(t *testing.T) {
	f := newFake(t, "2099.01.02")
	z := makeZip(t, map[string]string{"yt-dlp_macos": "exe", "_internal/Python": "py", "_internal/Python.framework/Versions/A/x": "x"})
	f.release("2099.01.02", map[string][]byte{"yt-dlp_macos.zip": z}, nil)
	in := f.installer(t, "darwin", "arm64")
	if _, err := in.YTDLP(context.Background()); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(tools.UpdateDir(in.Data), "2099.01.02", "_internal")
	if !exists(filepath.Join(dir, "Python")) || exists(filepath.Join(dir, "Python.framework")) {
		t.Error("Python.framework should be gone and Python kept")
	}
}

func TestYTDLPBadChecksum(t *testing.T) {
	f := newFake(t, "2099.01.02")
	z := makeZip(t, map[string]string{"yt-dlp_linux": "exe"})
	f.release("2099.01.02", map[string][]byte{"yt-dlp_linux.zip": z}, map[string]string{"yt-dlp_linux.zip": strings.Repeat("a", 64)})
	in := f.installer(t, "linux", "amd64")
	if _, err := in.YTDLP(context.Background()); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("err = %v", err)
	}
	assertEmpty(t, in.Data)
}

func TestYTDLPNotInSums(t *testing.T) {
	f := newFake(t, "2099.01.02")
	f.release("2099.01.02", map[string][]byte{"yt-dlp_other.zip": []byte("x")}, nil)
	in := f.installer(t, "linux", "amd64")
	if _, err := in.YTDLP(context.Background()); err == nil {
		t.Fatal("installed a file with no checksum")
	}
	assertEmpty(t, in.Data)
}

func TestYTDLPZipSlip(t *testing.T) {
	for _, name := range []string{"../evil", "a/../../evil", "/abs/evil", `..\evil`} {
		f := newFake(t, "2099.01.02")
		z := makeZip(t, map[string]string{"yt-dlp_linux": "exe", name: "x"})
		f.release("2099.01.02", map[string][]byte{"yt-dlp_linux.zip": z}, nil)
		in := f.installer(t, "linux", "amd64")
		if _, err := in.YTDLP(context.Background()); err == nil {
			t.Fatalf("%q accepted", name)
		}
		assertEmpty(t, in.Data)
		if exists(filepath.Join(filepath.Dir(in.Data), "evil")) || exists(filepath.Join(in.Data, "evil")) {
			t.Errorf("%q escaped", name)
		}
	}
}

func TestYTDLPRefusesSymlinkInZip(t *testing.T) {
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	h := &zip.FileHeader{Name: "yt-dlp_linux"}
	h.SetMode(0o755)
	w, _ := zw.CreateHeader(h)
	w.Write([]byte("exe"))
	h = &zip.FileHeader{Name: "link"}
	h.SetMode(os.ModeSymlink | 0o777)
	w, _ = zw.CreateHeader(h)
	w.Write([]byte("/etc/passwd"))
	zw.Close()
	f := newFake(t, "2099.01.02")
	f.release("2099.01.02", map[string][]byte{"yt-dlp_linux.zip": b.Bytes()}, nil)
	in := f.installer(t, "linux", "amd64")
	if _, err := in.YTDLP(context.Background()); err == nil {
		t.Fatal("symlink accepted")
	}
	assertEmpty(t, in.Data)
}

func TestYTDLPVerifyFailsOrExeMissing(t *testing.T) {
	f := newFake(t, "2099.01.02")
	z := makeZip(t, map[string]string{"yt-dlp_linux": "exe"})
	f.release("2099.01.02", map[string][]byte{"yt-dlp_linux.zip": z}, nil)
	in := f.installer(t, "linux", "amd64")
	in.Verify = func(context.Context, string, []string, string) error { return errors.New("crash") }
	if _, err := in.YTDLP(context.Background()); err == nil {
		t.Fatal("unverified build installed")
	}
	assertEmpty(t, in.Data)

	f2 := newFake(t, "2099.01.02")
	z2 := makeZip(t, map[string]string{"something": "exe"})
	f2.release("2099.01.02", map[string][]byte{"yt-dlp_linux.zip": z2}, nil)
	in = f2.installer(t, "linux", "amd64")
	if _, err := in.YTDLP(context.Background()); err == nil {
		t.Fatal("archive without the program accepted")
	}
	assertEmpty(t, in.Data)
}

func TestYTDLPRealVerify(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script")
	}
	a, _ := tools.YTDLPAsset(runtime.GOOS, runtime.GOARCH)
	for _, c := range []struct {
		printed string
		ok      bool
	}{{"2099.01.02", true}, {"2000.01.01", false}} {
		f := newFake(t, "2099.01.02")
		z := makeZip(t, map[string]string{a.Exe: "#!/bin/sh\necho " + c.printed + "\n"})
		f.release("2099.01.02", map[string][]byte{a.Zip: z}, nil)
		in := f.installer(t, runtime.GOOS, runtime.GOARCH)
		in.Verify = nil
		_, err := in.YTDLP(context.Background())
		if (err == nil) != c.ok {
			t.Fatalf("prints %s: %v", c.printed, err)
		}
		if !c.ok {
			assertEmpty(t, in.Data)
		}
	}
}

// A zipapp runs as "<python> <zipapp>".
func TestYTDLPZipapp(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script")
	}
	py := filepath.Join(t.TempDir(), "python3")
	// The fake python reports the version a real yt-dlp would.
	os.WriteFile(py, []byte("#!/bin/sh\ncase \"$2\" in --version) echo 2099.01.02;; esac\n"), 0o755)
	f := newFake(t, "2099.01.02")
	app := []byte("PK-zipapp")
	f.release("2099.01.02", map[string][]byte{"yt-dlp": app, "yt-dlp_linux.zip": []byte("must not be used")}, nil)
	in := f.installer(t, "linux", "amd64")
	in.Python, in.Verify = py, nil
	if _, err := in.YTDLP(context.Background()); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(tools.UpdateDir(in.Data), "2099.01.02")
	if b, _ := os.ReadFile(filepath.Join(dir, "yt-dlp")); string(b) != "PK-zipapp" {
		t.Fatalf("zipapp: %q", b)
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 1 {
		t.Errorf("extra files in %v", ents)
	}
	// A bad checksum of the zipapp.
	f2 := newFake(t, "2099.01.02")
	f2.release("2099.01.02", map[string][]byte{"yt-dlp": app}, map[string]string{"yt-dlp": strings.Repeat("b", 64)})
	in = f2.installer(t, "linux", "amd64")
	in.Python = py
	if _, err := in.YTDLP(context.Background()); err == nil {
		t.Fatal("bad zipapp checksum accepted")
	}
	assertEmpty(t, in.Data)
}

// Canceling mid-download leaves nothing at all.
func TestCancelMidDownload(t *testing.T) {
	body := bytes.Repeat([]byte{7}, 1<<20)
	started := make(chan struct{})
	mux := http.NewServeMux()
	tag := "2099.01.02"
	mux.HandleFunc("/yt-dlp/yt-dlp/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/yt-dlp/yt-dlp/releases/tag/"+tag, 302)
	})
	base := "/yt-dlp/yt-dlp/releases/download/" + tag + "/"
	mux.HandleFunc(base+"SHA2-256SUMS", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "%s  yt-dlp_linux.zip\n", sum(body))
	})
	mux.HandleFunc(base+"yt-dlp_linux.zip", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprint(len(body)))
		w.Write(body[:len(body)/2])
		w.(http.Flusher).Flush()
		close(started)
		<-r.Context().Done()
	})
	s := httptest.NewServer(mux)
	defer s.Close()
	in := &Installer{Data: filepath.Join(t.TempDir(), "data"), Base: s.URL, Client: s.Client(), GOOS: "linux", GOARCH: "amd64"}
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() { errc <- in.Run(ctx, true, true) }()
	<-started
	cancel()
	select {
	case err := <-errc:
		if err == nil {
			t.Fatal("canceled install succeeded")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("cancel did not stop the install")
	}
	assertEmpty(t, in.Data)
}

func TestQuickJS(t *testing.T) {
	f := newFake(t, "x")
	body := []byte("#!/bin/sh\necho qjs\n")
	base := "/quickjs-ng/quickjs/releases/download/" + QuickJSVersion + "/"
	f.put(base+"qjs-linux-x86_64", body)
	in := f.installer(t, "linux", "amd64")
	in.QJSSums = map[string]string{"qjs-linux-x86_64": sum(body)}
	if err := in.QuickJS(context.Background()); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(in.Data, "bin", "qjs")
	if st, err := os.Stat(p); err != nil || st.Mode()&0o111 == 0 {
		t.Fatalf("qjs: %v %v", st, err)
	}
	if tools.QuickJS(in.Data) == "" && runtime.GOOS == "linux" {
		t.Error("tools.QuickJS does not find it")
	}
	// The pinned checksum is the one that counts.
	in2 := f.installer(t, "linux", "amd64")
	in2.QJSSums = map[string]string{"qjs-linux-x86_64": strings.Repeat("c", 64)}
	if err := in2.QuickJS(context.Background()); err == nil {
		t.Fatal("QuickJS with the wrong checksum installed")
	}
	assertEmpty(t, in2.Data)
	// The real pins cover every platform we install for.
	for _, p := range [][2]string{{"darwin", "arm64"}, {"darwin", "amd64"}, {"linux", "amd64"}, {"linux", "arm64"}, {"windows", "amd64"}, {"windows", "arm64"}} {
		n, err := QuickJSAsset(p[0], p[1])
		if err != nil || len(qjsSums[n]) != 64 {
			t.Errorf("%v: %q %v", p, n, err)
		}
	}
}

func TestPickFFmpeg(t *testing.T) {
	sums := map[string]string{}
	for _, n := range []string{
		"ffmpeg-master-latest-win64-gpl-shared.zip",
		"ffmpeg-n8.1-latest-win64-gpl-shared-8.1.zip",
		"ffmpeg-n9.1-latest-win64-gpl-shared-9.1.zip",
		"ffmpeg-n9.1-latest-win64-gpl-9.1.zip",
		"ffmpeg-n10.0-latest-win64-lgpl-shared-10.0.zip",
		"ffmpeg-n9.1-latest-winarm64-gpl-shared-9.1.zip",
		"ffmpeg-n10.0-latest-linux64-gpl-10.0.tar.xz",
		"ffmpeg-n11.0-latest-linux64-lgpl-11.0.tar.xz",
		"ffmpeg-n9.1-latest-linux64-gpl-9.1.tar.xz",
		"ffmpeg-n9.1-latest-linux64-gpl-shared-9.1.tar.xz",
		"ffmpeg-n9.1-latest-linuxarm64-gpl-9.1.tar.xz",
	} {
		sums[n] = n
	}
	for _, tc := range []struct{ goos, goarch, want, ver string }{
		{"windows", "amd64", "ffmpeg-n9.1-latest-win64-gpl-shared-9.1.zip", "9.1"},
		{"windows", "arm64", "ffmpeg-n9.1-latest-winarm64-gpl-shared-9.1.zip", "9.1"},
		{"linux", "amd64", "ffmpeg-n10.0-latest-linux64-gpl-10.0.tar.xz", "10.0"},
		{"linux", "arm64", "ffmpeg-n9.1-latest-linuxarm64-gpl-9.1.tar.xz", "9.1"},
	} {
		b, err := PickFFmpeg(sums, tc.goos, tc.goarch)
		if err != nil || b.Name != tc.want || b.Version != tc.ver || b.SHA256 != tc.want {
			t.Errorf("%s/%s: %+v %v", tc.goos, tc.goarch, b, err)
		}
	}
	if _, err := PickFFmpeg(sums, "darwin", "arm64"); err == nil {
		t.Error("macOS has no build")
	}
	if _, err := PickFFmpeg(map[string]string{"x": "y"}, "linux", "amd64"); err == nil {
		t.Error("no match accepted")
	}
	if CanFFmpeg("darwin", "arm64", false) || CanFFmpeg("darwin", "amd64", false) || CanFFmpeg("linux", "amd64", true) || !CanFFmpeg("linux", "arm64", false) || !CanFFmpeg("windows", "arm64", false) {
		t.Error("CanFFmpeg")
	}
}

const ffBase = "/BtbN/FFmpeg-Builds/releases/download/latest/"

func (f *fake) ffmpeg(name string, archive []byte, claim string) {
	f.put(ffBase+name, archive)
	if claim == "" {
		claim = sum(archive)
	}
	f.put(ffBase+"checksums.sha256", []byte(claim+"  "+name+"\n"+strings.Repeat("0", 64)+"  other\n"))
}

func TestFFmpegLinuxTarXZ(t *testing.T) {
	top := "ffmpeg-n9.1-latest-linux64-gpl-9.1/"
	a := makeTarXZ(t,
		tarEntry{name: top + "bin/ffmpeg", body: "ff"},
		tarEntry{name: top + "bin/ffprobe", body: "fp"},
		tarEntry{name: top + "bin/ffplay", body: "play"},
		tarEntry{name: top + "doc/manual.html", body: "doc"},
		tarEntry{name: top + "lib/libx.so", link: "libx.so.1"},
	)
	f := newFake(t, "x")
	f.ffmpeg("ffmpeg-n9.1-latest-linux64-gpl-9.1.tar.xz", a, "")
	in := f.installer(t, "linux", "amd64")
	var last Progress
	in.Progress = func(p Progress) { last = p }
	if err := in.FFmpeg(context.Background()); err != nil {
		t.Fatal(err)
	}
	p, ok := tools.ManagedFFmpeg(in.Data)
	if !ok {
		t.Fatal("ManagedFFmpeg finds nothing")
	}
	dir := filepath.Dir(p)
	if !strings.HasPrefix(filepath.Base(dir), "9.1-") {
		t.Errorf("folder %s", dir)
	}
	ents, _ := os.ReadDir(dir)
	var names []string
	for _, e := range ents {
		names = append(names, e.Name())
	}
	if strings.Join(names, ",") != "ffmpeg" {
		t.Errorf("installed %v, want ffmpeg only", names)
	}
	if st, _ := os.Stat(p); runtime.GOOS != "windows" && st.Mode()&0o111 == 0 {
		t.Error("ffmpeg is not executable")
	}
	if last.Step != "Verifying ffmpeg" {
		t.Errorf("last step %q", last.Step)
	}
	// Installed: again is a no-op, and an older build is replaced.
	if err := in.FFmpeg(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestFFmpegWindowsZipKeepsDLLs(t *testing.T) {
	top := "ffmpeg-n9.1-latest-win64-gpl-shared-9.1/"
	a := makeZip(t, map[string]string{top + "bin/ffmpeg.exe": "ff", top + "bin/avcodec-62.dll": "dll", top + "bin/ffplay.exe": "p", top + "LICENSE.txt": "l"})
	f := newFake(t, "x")
	f.ffmpeg("ffmpeg-n9.1-latest-win64-gpl-shared-9.1.zip", a, "")
	in := f.installer(t, "windows", "amd64")
	if err := in.FFmpeg(context.Background()); err != nil {
		t.Fatal(err)
	}
	ents, _ := os.ReadDir(tools.FFmpegDir(in.Data))
	if len(ents) != 1 {
		t.Fatal(ents)
	}
	d := filepath.Join(tools.FFmpegDir(in.Data), ents[0].Name())
	if !exists(filepath.Join(d, "ffmpeg.exe")) || !exists(filepath.Join(d, "avcodec-62.dll")) || exists(filepath.Join(d, "ffplay.exe")) {
		t.Errorf("layout wrong in %s", d)
	}
}

func TestFFmpegRefusals(t *testing.T) {
	top := "ffmpeg-n9.1-latest-linux64-gpl-9.1/"
	name := "ffmpeg-n9.1-latest-linux64-gpl-9.1.tar.xz"
	good := makeTarXZ(t, tarEntry{name: top + "bin/ffmpeg", body: "ff"})
	for _, c := range []struct {
		what    string
		archive []byte
		claim   string
	}{
		{"bad checksum", good, strings.Repeat("d", 64)},
		{"escaping name", makeTarXZ(t, tarEntry{name: top + "bin/ffmpeg", body: "ff"}, tarEntry{name: "../evil", body: "x"}), ""},
		{"a selected symlink", makeTarXZ(t, tarEntry{name: top + "bin/ffmpeg", link: "/bin/sh"}), ""},
		{"no ffmpeg", makeTarXZ(t, tarEntry{name: top + "bin/ffprobe", body: "x"}), ""},
		{"not xz", []byte("plain"), ""},
	} {
		f := newFake(t, "x")
		f.ffmpeg(name, c.archive, c.claim)
		in := f.installer(t, "linux", "amd64")
		if err := in.FFmpeg(context.Background()); err == nil {
			t.Errorf("%s: installed", c.what)
		}
		assertEmpty(t, in.Data)
	}
	// Verification failing.
	f := newFake(t, "x")
	f.ffmpeg(name, good, "")
	in := f.installer(t, "linux", "amd64")
	in.Verify = func(context.Context, string, []string, string) error { return errors.New("musl?") }
	if err := in.FFmpeg(context.Background()); err == nil {
		t.Error("unverified ffmpeg installed")
	}
	assertEmpty(t, in.Data)
	// No build for macOS.
	in = f.installer(t, "darwin", "arm64")
	if err := in.FFmpeg(context.Background()); err == nil {
		t.Error("macOS ffmpeg installed")
	}
}

func TestRunInstallsEverything(t *testing.T) {
	f := newFake(t, "2099.01.02")
	f.release("2099.01.02", map[string][]byte{"yt-dlp_linux.zip": makeZip(t, map[string]string{"yt-dlp_linux": "exe"})}, nil)
	q := []byte("qjs")
	f.put("/quickjs-ng/quickjs/releases/download/"+QuickJSVersion+"/qjs-linux-x86_64", q)
	f.ffmpeg("ffmpeg-n9.1-latest-linux64-gpl-9.1.tar.xz", makeTarXZ(t, tarEntry{name: "ffmpeg-n9.1-latest-linux64-gpl-9.1/bin/ffmpeg", body: "ff"}), "")
	in := f.installer(t, "linux", "amd64")
	in.QJSSums = map[string]string{"qjs-linux-x86_64": sum(q)}
	if err := in.Run(context.Background(), true, true); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"yt-dlp/2099.01.02/yt-dlp_linux", "bin/qjs"} {
		if !exists(filepath.Join(in.Data, p)) {
			t.Errorf("missing %s", p)
		}
	}
	if _, ok := tools.ManagedFFmpeg(in.Data); !ok {
		t.Error("missing ffmpeg")
	}
	// Only ffmpeg asked for: yt-dlp is not touched.
	in2 := f.installer(t, "linux", "amd64")
	if err := in2.Run(context.Background(), false, true); err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Join(in2.Data, "yt-dlp")) {
		t.Error("installed yt-dlp unasked")
	}
}

// --- the updater

func newUpdater(f *fake, t *testing.T, cur tools.YTDLP) *Updater {
	return &Updater{
		Installer: *f.installer(t, "linux", "amd64"),
		Current:   func() tools.YTDLP { return cur },
	}
}

func managed(v string) tools.YTDLP {
	return tools.YTDLP{Path: "/d/yt-dlp_linux", Version: v, Managed: true}
}

func TestUpdateInstallsAndRespectsInterval(t *testing.T) {
	f := newFake(t, "2099.01.02")
	f.release("2099.01.02", map[string][]byte{"yt-dlp_linux.zip": makeZip(t, map[string]string{"yt-dlp_linux": "exe", "_internal/lib.so": "lib"})}, nil)
	u := newUpdater(f, t, managed("2026.12.06"))
	now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	u.Now = func() time.Time { return now }

	got, err := u.Run(context.Background())
	if err != nil || got != "2099.01.02" {
		t.Fatalf("Run = %q, %v", got, err)
	}
	dir := filepath.Join(tools.UpdateDir(u.Data), "2099.01.02")
	if b, _ := os.ReadFile(filepath.Join(dir, "_internal", "lib.so")); string(b) != "lib" {
		t.Errorf("lib: %q", b)
	}
	ents, _ := os.ReadDir(tools.UpdateDir(u.Data))
	for _, e := range ents {
		if e.Name() != "2099.01.02" && e.Name() != tools.StampName {
			t.Errorf("leftover %s", e.Name())
		}
	}
	// Within 24 hours: no request at all.
	n := f.hits.Load()
	now = now.Add(23 * time.Hour)
	if got, err := u.Run(context.Background()); got != "" || err != nil || f.hits.Load() != n {
		t.Fatalf("second run: %q %v, hits %d->%d", got, err, n, f.hits.Load())
	}
	// After 24 hours it asks again, and finds nothing newer.
	now = now.Add(2 * time.Hour)
	u.Current = func() tools.YTDLP { return managed("2099.01.02") }
	if got, err := u.Run(context.Background()); got != "" || err != nil || f.hits.Load() != n+1 {
		t.Fatalf("third run: %q %v, hits %d", got, err, f.hits.Load())
	}
}

func TestUpdateNeverTouchesASystemYTDLP(t *testing.T) {
	f := newFake(t, "2099.01.02")
	f.release("2099.01.02", map[string][]byte{"yt-dlp_linux.zip": makeZip(t, map[string]string{"yt-dlp_linux": "exe"})}, nil)
	u := newUpdater(f, t, tools.YTDLP{Path: "/usr/bin/yt-dlp", Version: "2020.01.01"})
	if got, err := u.Run(context.Background()); got != "" || err != nil || f.hits.Load() != 0 {
		t.Fatalf("%q %v hits=%d", got, err, f.hits.Load())
	}
	assertEmpty(t, u.Data)
}

func TestUpdateFailuresLeaveNothingAndAreNotStamped(t *testing.T) {
	f := newFake(t, "2099.01.02")
	z := makeZip(t, map[string]string{"yt-dlp_linux": "exe"})
	f.release("2099.01.02", map[string][]byte{"yt-dlp_linux.zip": z}, map[string]string{"yt-dlp_linux.zip": strings.Repeat("a", 64)})
	u := newUpdater(f, t, managed("2026.12.06"))
	got, err := u.Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "checksum") || got != "" {
		t.Fatalf("%q %v", got, err)
	}
	assertEmpty(t, u.Data)
	n := f.hits.Load()
	u.Run(context.Background())
	if f.hits.Load() != n+1 {
		t.Error("a failed update was stamped")
	}
}

func TestUpdateKeepsTheZipappForm(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script")
	}
	py := filepath.Join(t.TempDir(), "python3")
	os.WriteFile(py, []byte("#!/bin/sh\necho 2099.01.02\n"), 0o755)
	f := newFake(t, "2099.01.02")
	f.release("2099.01.02", map[string][]byte{"yt-dlp": []byte("app"), "yt-dlp_linux.zip": []byte("no")}, nil)
	u := newUpdater(f, t, tools.YTDLP{Path: py, Args: []string{"/d/yt-dlp"}, Version: "2026.12.06", Managed: true})
	u.Verify = nil
	if got, err := u.Run(context.Background()); err != nil || got != "2099.01.02" {
		t.Fatalf("%q %v", got, err)
	}
	if b, _ := os.ReadFile(filepath.Join(tools.UpdateDir(u.Data), "2099.01.02", "yt-dlp")); string(b) != "app" {
		t.Errorf("zipapp: %q", b)
	}
}

// --- transport

func TestLatestTagRejects(t *testing.T) {
	for _, loc := range []string{"/yt-dlp/yt-dlp/releases/tag/..%2f..%2fx", "/yt-dlp/yt-dlp/releases/tag/nightly", "/login"} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, loc, 302) }))
		if tag, err := LatestTag(context.Background(), s.Client(), s.URL); err == nil {
			t.Errorf("%s: accepted %q", loc, tag)
		}
		s.Close()
	}
}

func TestDownloadLimitsAndUserAgent(t *testing.T) {
	body := bytes.Repeat([]byte{1}, 1000)
	var ua atomic.Value
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { ua.Store(r.UserAgent()); w.Write(body) }))
	defer s.Close()
	dst := filepath.Join(t.TempDir(), "f")
	if err := download(context.Background(), s.Client(), s.URL, dst, sum(body), 500, nil); err == nil {
		t.Error("over the limit accepted")
	}
	if exists(dst) {
		t.Error("file kept")
	}
	if err := download(context.Background(), s.Client(), s.URL, dst, "", 5000, nil); err == nil {
		t.Error("download without a checksum accepted")
	}
	if err := download(context.Background(), s.Client(), s.URL, dst, sum(body), 5000, nil); err != nil {
		t.Error(err)
	}
	if ua.Load() != "vidego" {
		t.Errorf("User-Agent %q", ua.Load())
	}
}

func TestClientRefusesDowngrade(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("x")) }))
	defer plain.Close()
	tls := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, plain.URL, 302) }))
	defer tls.Close()
	c := NewClient()
	c.Transport = tls.Client().Transport
	resp, err := get(context.Background(), c, tls.URL)
	if err == nil {
		resp.Body.Close()
		t.Fatal("followed https -> http")
	}
}

func TestCanYTDLP(t *testing.T) {
	for _, tc := range []struct {
		goos, goarch string
		py, musl     bool
		want         bool
	}{
		{"darwin", "arm64", false, false, true},
		{"linux", "amd64", false, false, true},
		{"linux", "amd64", false, true, false},
		{"linux", "amd64", true, true, true},
		{"windows", "arm64", false, false, true},
		{"freebsd", "amd64", true, false, false},
	} {
		if got := CanYTDLP(tc.goos, tc.goarch, tc.py, tc.musl); got != tc.want {
			t.Errorf("%+v = %v", tc, got)
		}
	}
}
