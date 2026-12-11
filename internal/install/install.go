package install

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/ast3rrr/vidego/internal/proc"
	"github.com/ast3rrr/vidego/internal/tools"
)

// DefaultBase is where releases come from.
const DefaultBase = "https://github.com"

// Installer downloads the tools into Data. The zero value of every field
// but Data has a sensible default.
type Installer struct {
	Data   string // the user-data folder
	Base   string // default DefaultBase; every release URL is under it
	Client *http.Client
	// GOOS and GOARCH default to the runtime's.
	GOOS, GOARCH string
	// Python is a real Python >= 3.10. When set, yt-dlp is installed as its
	// 3 MB zipapp and run through it; when empty, as the platform's onedir
	// build.
	Python string
	// QJSSums are the SHA-256s of the QuickJS release files by name; the
	// default is the pinned list.
	QJSSums map[string]string
	// Verify runs a freshly unpacked program before it is installed: what
	// is "yt-dlp", "quickjs" or "ffmpeg", argv the command to start it,
	// version what yt-dlp must report. The default really runs it.
	Verify   func(ctx context.Context, what string, argv []string, version string) error
	Progress func(Progress)
	Logf     func(format string, args ...any)
}

func (i *Installer) fill() {
	if i.Base == "" {
		i.Base = DefaultBase
	}
	if i.Client == nil {
		i.Client = NewClient()
	}
	if i.GOOS == "" {
		i.GOOS = runtime.GOOS
	}
	if i.GOARCH == "" {
		i.GOARCH = runtime.GOARCH
	}
	if i.QJSSums == nil {
		i.QJSSums = qjsSums
	}
	if i.Verify == nil {
		i.Verify = defaultVerify
	}
	if i.Progress == nil {
		i.Progress = func(Progress) {}
	}
	if i.Logf == nil {
		i.Logf = func(string, ...any) {}
	}
}

func defaultVerify(ctx context.Context, what string, argv []string, version string) error {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	var args []string
	switch what {
	case "yt-dlp":
		args = []string{"--version"}
	case "quickjs":
		args = []string{"-e", "console.log(6 * 7)"}
	case "ffmpeg":
		args = []string{"-version"}
	}
	out, err := proc.Command(ctx, argv[0], append(append([]string(nil), argv[1:]...), args...)...).Output()
	if err != nil {
		return err
	}
	got := strings.TrimSpace(string(out))
	switch what {
	case "yt-dlp":
		if got != version {
			return fmt.Errorf("--version printed %q, want %q", got, version)
		}
	case "quickjs":
		if got != "42" {
			return fmt.Errorf("printed %q, want 42", got)
		}
	case "ffmpeg":
		if !strings.HasPrefix(got, "ffmpeg version") {
			return fmt.Errorf("-version printed %q", firstLine(got))
		}
	}
	return nil
}

func firstLine(s string) string { l, _, _ := strings.Cut(s, "\n"); return l }

// scratch makes the folder a step works in. Everything a step makes is in
// it until it is renamed into place, and removing it leaves nothing behind.
func (i *Installer) scratch() (string, error) {
	if i.Data == "" {
		return "", errors.New("no data folder")
	}
	if err := os.MkdirAll(i.Data, 0o755); err != nil {
		return "", err
	}
	return os.MkdirTemp(i.Data, tools.TempPrefix)
}

func (i *Installer) step(name string) func(done, total int64) {
	return func(done, total int64) { i.Progress(Progress{name, done, total}) }
}

func (i *Installer) ytdlpAsset() (tools.Asset, error) { return tools.YTDLPAsset(i.GOOS, i.GOARCH) }

// Zipapp reports whether yt-dlp would be installed as the zipapp.
func (i *Installer) zipapp() bool { return i.Python != "" && i.GOOS != "windows" }

// CanYTDLP reports whether yt-dlp can be installed for goos/goarch. The
// onedir builds need glibc (or Windows, or macOS); without Python on a musl
// system (Alpine) there is nothing to install.
func CanYTDLP(goos, goarch string, python, musl bool) bool {
	if _, err := tools.YTDLPAsset(goos, goarch); err != nil {
		return false
	}
	return !(goos == "linux" && musl && !python)
}

// ReleaseURL is where a yt-dlp release file of tag is.
func ReleaseURL(base, tag, name string) string {
	return base + "/yt-dlp/yt-dlp/releases/download/" + url.PathEscape(tag) + "/" + url.PathEscape(name)
}

// LatestTag returns the newest yt-dlp release's tag by reading the redirect
// of <base>/yt-dlp/yt-dlp/releases/latest. It uses no API, so there is no
// rate limit.
func LatestTag(ctx context.Context, c *http.Client, base string) (string, error) {
	nc := *c
	nc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := get(ctx, &nc, base+"/yt-dlp/yt-dlp/releases/latest")
	if err != nil {
		return "", err
	}
	resp.Body.Close()
	loc, err := resp.Location()
	if err != nil {
		return "", fmt.Errorf("latest release: status %d without a redirect", resp.StatusCode)
	}
	tag := path.Base(loc.Path)
	if !tools.ValidVersion(tag) || !strings.Contains(loc.Path, "/tag/") {
		return "", fmt.Errorf("latest release: unexpected redirect %q", loc.Path)
	}
	return tag, nil
}

// YTDLP installs the newest yt-dlp into <Data>/yt-dlp/<version> and returns
// the version. It is a no-op returning that version when it is there.
func (i *Installer) YTDLP(ctx context.Context) (string, error) {
	i.fill()
	tag, err := LatestTag(ctx, i.Client, i.Base)
	if err != nil {
		return "", err
	}
	return tag, i.ytdlpTag(ctx, tag)
}

func (i *Installer) ytdlpTag(ctx context.Context, tag string) error {
	final := filepath.Join(tools.UpdateDir(i.Data), tag)
	if st, err := os.Stat(final); err == nil && st.IsDir() {
		return nil
	}
	a, err := i.ytdlpAsset()
	if err != nil {
		return err
	}
	name := a.Zip
	if i.zipapp() {
		name = tools.ZipappName
	}
	sums, err := fetchSums(ctx, i.Client, ReleaseURL(i.Base, tag, "SHA2-256SUMS"))
	if err != nil {
		return err
	}
	want := sums[name]
	if want == "" {
		return fmt.Errorf("SHA2-256SUMS does not list %s", name)
	}
	tmp, err := i.scratch()
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)

	dl := filepath.Join(tmp, "download")
	if err := download(ctx, i.Client, ReleaseURL(i.Base, tag, name), dl, want, MaxZip, i.step("Downloading yt-dlp")); err != nil {
		return err
	}
	dir := filepath.Join(tmp, "unpacked")
	if err := os.Mkdir(dir, 0o755); err != nil {
		return err
	}
	var argv []string
	if i.zipapp() {
		app := filepath.Join(dir, tools.ZipappName)
		if err := os.Rename(dl, app); err != nil {
			return err
		}
		if err := os.Chmod(app, 0o755); err != nil {
			return err
		}
		argv = []string{i.Python, app}
	} else {
		i.Progress(Progress{Step: "Unpacking yt-dlp"})
		if err := ExtractZip(dl, dir); err != nil {
			return err
		}
		exe := filepath.Join(dir, a.Exe)
		if st, err := os.Stat(exe); err != nil || st.IsDir() {
			return fmt.Errorf("%s is not in the archive", a.Exe)
		}
		if i.GOOS == "darwin" {
			// The macOS zip holds _internal/Python.framework with its
			// symlinks turned into copies. yt-dlp loads _internal/Python
			// and never touches the framework folder.
			if err := os.RemoveAll(filepath.Join(dir, "_internal", "Python.framework")); err != nil {
				return err
			}
		}
		argv = []string{exe}
	}
	i.Progress(Progress{Step: "Verifying yt-dlp"})
	if err := i.Verify(ctx, "yt-dlp", argv, tag); err != nil {
		return fmt.Errorf("the downloaded yt-dlp %s does not work: %w", tag, err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return place(dir, final)
}

// place moves a finished folder to final. An existing final (an update that
// raced) wins.
func place(dir, final string) error {
	if err := os.MkdirAll(filepath.Dir(final), 0o755); err != nil {
		return err
	}
	if err := os.Rename(dir, final); err != nil {
		if st, serr := os.Stat(final); serr == nil && st.IsDir() {
			return nil
		}
		return err
	}
	return nil
}
