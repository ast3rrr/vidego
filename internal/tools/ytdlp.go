package tools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ast3rrr/vidego/internal/proc"
)

// Asset names the yt-dlp release files for a platform.
type Asset struct {
	Zip string // the onedir zip, e.g. "yt-dlp_macos.zip"
	Exe string // the program inside it
}

// ZipappName is yt-dlp's platform-independent release file, a Python
// zipapp of about 3 MB. Installed, it keeps this name: run it as
// `<python> <dir>/yt-dlp`.
const ZipappName = "yt-dlp"

// YTDLPAsset is the yt-dlp onedir build for goos/goarch. The onedir zips
// start in a quarter of a second; the single-file builds unpack Python on
// every run and take about ten.
func YTDLPAsset(goos, goarch string) (Asset, error) {
	switch goos + "/" + goarch {
	case "darwin/arm64", "darwin/amd64": // one universal2 build
		return Asset{"yt-dlp_macos.zip", "yt-dlp_macos"}, nil
	case "linux/amd64":
		return Asset{"yt-dlp_linux.zip", "yt-dlp_linux"}, nil
	case "linux/arm64":
		return Asset{"yt-dlp_linux_aarch64.zip", "yt-dlp_linux_aarch64"}, nil
	case "windows/amd64":
		return Asset{"yt-dlp_win.zip", "yt-dlp.exe"}, nil
	case "windows/arm64":
		return Asset{"yt-dlp_win_arm64.zip", "yt-dlp_arm64.exe"}, nil
	}
	return Asset{}, fmt.Errorf("no yt-dlp build for %s/%s", goos, goarch)
}

var versionRE = regexp.MustCompile(`^\d{4}\.\d{2}\.\d{2}(\.\d+)?$`)

// ValidVersion reports whether s looks like a yt-dlp version ("2026.12.06",
// or "2026.12.06.232103" for a nightly). Versions become folder names, so
// anything else is refused.
func ValidVersion(s string) bool { return versionRE.MatchString(s) }

// CompareVersions orders yt-dlp versions: negative when a is older than b.
// An empty or invalid version is older than any valid one.
func CompareVersions(a, b string) int {
	va, vb := ValidVersion(a), ValidVersion(b)
	switch {
	case !va && !vb:
		return 0
	case !va:
		return -1
	case !vb:
		return 1
	}
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < max(len(pa), len(pb)); i++ {
		var x, y int
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		if x != y {
			return x - y
		}
	}
	return 0
}

// YTDLP is a yt-dlp ready to run: Path followed by Args and then yt-dlp's
// own arguments.
type YTDLP struct {
	Path    string   // the program: yt-dlp, or python for a zipapp
	Args    []string // the zipapp's path, else nil
	Version string
	Managed bool // installed (and kept updated) by the app
}

// Zipapp reports whether y runs through Python.
func (y YTDLP) Zipapp() bool { return len(y.Args) > 0 }

// UpdateDir is where the app's own yt-dlp copies live: <data>/yt-dlp/<version>.
func UpdateDir(data string) string { return filepath.Join(data, "yt-dlp") }

// Managed returns the newest yt-dlp the app installed. Only complete copies
// count: their folder is named by a plain version and was renamed into
// place after the download was verified. A zipapp counts only while a real
// Python is still there to run it.
func Managed(data string) (YTDLP, bool) {
	if data == "" {
		return YTDLP{}, false
	}
	a, err := YTDLPAsset(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return YTDLP{}, false
	}
	var best YTDLP
	ents, _ := os.ReadDir(UpdateDir(data))
	for _, e := range ents {
		if !e.IsDir() || !ValidVersion(e.Name()) {
			continue
		}
		if best.Path != "" && CompareVersions(e.Name(), best.Version) <= 0 {
			continue
		}
		dir := filepath.Join(UpdateDir(data), e.Name())
		if exe := filepath.Join(dir, a.Exe); isExe(exe) {
			best = YTDLP{Path: exe, Version: e.Name(), Managed: true}
		} else if za := filepath.Join(dir, ZipappName); runtime.GOOS != "windows" && isFile(za) {
			if py, ok := FindPython(); ok {
				best = YTDLP{Path: py.Path, Args: []string{za}, Version: e.Name(), Managed: true}
			}
		}
	}
	return best, best.Path != ""
}

func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

// FindYTDLP resolves yt-dlp: the app's own copy first, then the system's
// (PATH and the package managers' folders). It does no network I/O and runs
// yt-dlp only to read the version of a system install, once per file.
func FindYTDLP(data string) (YTDLP, error) {
	if y, ok := Managed(data); ok {
		return y, nil
	}
	p, err := Find("yt-dlp")
	if err != nil {
		return YTDLP{}, err
	}
	v := Version(p)
	if v == "" {
		return YTDLP{}, fmt.Errorf("%s does not run", p)
	}
	return YTDLP{Path: p, Version: v}, nil
}

// PruneUpdates deletes every installed yt-dlp but the one Managed would
// use, and leftovers of interrupted installs. Call it at startup only: a
// running job may still use an older copy.
func PruneUpdates(data string) {
	if data == "" {
		return
	}
	keep := ""
	if y, ok := Managed(data); ok {
		keep = y.Version
	} else if ents, _ := os.ReadDir(UpdateDir(data)); len(ents) > 0 {
		// A zipapp without Python: keep the newest, it works again if
		// Python comes back.
		for _, e := range ents {
			if e.IsDir() && ValidVersion(e.Name()) && CompareVersions(e.Name(), keep) > 0 {
				keep = e.Name()
			}
		}
	}
	ents, _ := os.ReadDir(UpdateDir(data))
	for _, e := range ents {
		if e.Name() != keep && e.Name() != StampName {
			os.RemoveAll(filepath.Join(UpdateDir(data), e.Name()))
		}
	}
	// Half-unpacked ffmpeg and temp downloads.
	if ents, _ := os.ReadDir(FFmpegDir(data)); len(ents) > 0 {
		for _, e := range ents {
			if strings.HasPrefix(e.Name(), ".") {
				os.RemoveAll(filepath.Join(FFmpegDir(data), e.Name()))
			}
		}
	}
	if ents, _ := os.ReadDir(data); len(ents) > 0 {
		for _, e := range ents {
			if strings.HasPrefix(e.Name(), TempPrefix) {
				os.RemoveAll(filepath.Join(data, e.Name()))
			}
		}
	}
}

// StampName is the file in the update folder that records the last check.
const StampName = "last-check"

// TempPrefix starts the names of the install's scratch folders in <data>.
const TempPrefix = ".install-"

var (
	versionsMu sync.Mutex
	versions   = map[string]string{}
)

var dateRE = regexp.MustCompile(`^\d{4}\.\d{2}\.\d{2}`)

// Version runs `<bin> <args> --version` and returns the version it prints
// ("" when it fails or prints something else). The answer is remembered
// per file (path, size and modification time), so a program is started at
// most once until it changes.
func Version(bin string, args ...string) string {
	key := bin + "\x00" + strings.Join(args, "\x00")
	if st, err := os.Stat(bin); err == nil {
		key += fmt.Sprintf("\x00%d\x00%d", st.Size(), st.ModTime().UnixNano())
	}
	versionsMu.Lock()
	v, ok := versions[key]
	versionsMu.Unlock()
	if ok {
		return v
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := proc.Command(ctx, bin, append(append([]string(nil), args...), "--version")...).Output()
	v = ""
	if line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n"); err == nil {
		if f := strings.Fields(line); len(f) > 0 && dateRE.MatchString(f[0]) {
			v = f[0]
		}
	}
	versionsMu.Lock()
	versions[key] = v
	versionsMu.Unlock()
	return v
}
