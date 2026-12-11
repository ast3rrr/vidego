package install

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/ast3rrr/vidego/internal/tools"
)

// ffmpegPath is where BtbN's "latest" release is under Base.
const ffmpegPath = "/BtbN/FFmpeg-Builds/releases/download/latest/"

// CanFFmpeg reports whether Install can set up ffmpeg for goos/goarch: only
// where a build with a published checksum exists. BtbN's builds cover Windows
// and glibc Linux on x86-64 and ARM64. macOS has none we trust (the only
// arm64 source is one person's server, whose checksums sit on that same
// server), so there Homebrew is the way.
func CanFFmpeg(goos, goarch string, musl bool) bool {
	_, ok := ffmpegPlatform(goos, goarch)
	return ok && !(goos == "linux" && musl)
}

func ffmpegPlatform(goos, goarch string) (string, bool) {
	switch goos + "/" + goarch {
	case "windows/amd64":
		return "win64", true
	case "windows/arm64":
		return "winarm64", true
	case "linux/amd64":
		return "linux64", true
	case "linux/arm64":
		return "linuxarm64", true
	}
	return "", false
}

// FFmpegBuild is one release file of BtbN's builds.
type FFmpegBuild struct {
	Name    string // file name, e.g. "ffmpeg-n9.1-latest-win64-gpl-shared-9.1.zip"
	SHA256  string
	Version string // "9.1"
}

// PickFFmpeg chooses the build for goos/goarch from a checksums.sha256 list:
// the newest stable release (nX.Y; the master builds are skipped) of the
// GPL flavor, the full one with the x264 and x265 encoders (the LGPL one
// leaves them out). The app only downloads and runs it, as a separate
// program, so the GPL puts nothing on vidego. Windows gets the shared build
// (its DLLs sit beside the exe, a smaller download than the static one),
// Linux the static one, which needs no library path.
func PickFFmpeg(sums map[string]string, goos, goarch string) (FFmpegBuild, error) {
	plat, ok := ffmpegPlatform(goos, goarch)
	if !ok {
		return FFmpegBuild{}, fmt.Errorf("no ffmpeg build for %s/%s", goos, goarch)
	}
	var re *regexp.Regexp
	if goos == "windows" {
		re = regexp.MustCompile(`^ffmpeg-n(\d+)\.(\d+)-latest-` + plat + `-gpl-shared-\d+\.\d+\.zip$`)
	} else {
		re = regexp.MustCompile(`^ffmpeg-n(\d+)\.(\d+)-latest-` + plat + `-gpl-\d+\.\d+\.tar\.xz$`)
	}
	var best FFmpegBuild
	var bj, bn int
	for name, sum := range sums {
		m := re.FindStringSubmatch(name)
		if m == nil {
			continue
		}
		j, _ := strconv.Atoi(m[1])
		n, _ := strconv.Atoi(m[2])
		if best.Name == "" || j > bj || j == bj && n > bn {
			best, bj, bn = FFmpegBuild{name, sum, m[1] + "." + m[2]}, j, n
		}
	}
	if best.Name == "" {
		return FFmpegBuild{}, errors.New("checksums.sha256 lists no suitable ffmpeg build")
	}
	return best, nil
}

// pickBin selects <top>/bin/<file> of an ffmpeg archive as <file>, leaving
// out ffplay and ffprobe, which the app does not use (each is about as big
// as ffmpeg itself in a static build).
func pickBin(name string) string {
	parts := strings.Split(name, "/")
	if len(parts) != 3 || parts[1] != "bin" || parts[2] == "" || strings.HasPrefix(parts[2], "ffplay") || strings.HasPrefix(parts[2], "ffprobe") {
		return ""
	}
	return parts[2]
}

// FFmpeg installs ffmpeg into <Data>/ffmpeg/<version>-<digest>/ and removes
// older builds. It does nothing when a build is already installed.
func (i *Installer) FFmpeg(ctx context.Context) error {
	i.fill()
	if !CanFFmpeg(i.GOOS, i.GOARCH, false) {
		return fmt.Errorf("no ffmpeg build for %s/%s", i.GOOS, i.GOARCH)
	}
	if _, ok := tools.ManagedFFmpeg(i.Data); ok {
		return nil
	}
	sums, err := fetchSums(ctx, i.Client, i.Base+ffmpegPath+"checksums.sha256")
	if err != nil {
		return err
	}
	b, err := PickFFmpeg(sums, i.GOOS, i.GOARCH)
	if err != nil {
		return err
	}
	tmp, err := i.scratch()
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	dl := filepath.Join(tmp, "download")
	if err := download(ctx, i.Client, i.Base+ffmpegPath+path.Base(b.Name), dl, b.SHA256, MaxFFmpegDownload, i.step("Downloading ffmpeg")); err != nil {
		return err
	}
	i.Progress(Progress{Step: "Unpacking ffmpeg"})
	dir := filepath.Join(tmp, "unpacked")
	if err := os.Mkdir(dir, 0o755); err != nil {
		return err
	}
	if strings.HasSuffix(b.Name, ".zip") {
		err = extractZip(dl, dir, MaxFFmpegUnpacked, pickBin)
	} else {
		err = extractTarXZ(dl, dir, MaxFFmpegUnpacked, pickBin)
	}
	if err != nil {
		return err
	}
	exe := "ffmpeg"
	if i.GOOS == "windows" {
		exe += ".exe"
	}
	if st, err := os.Stat(filepath.Join(dir, exe)); err != nil || st.IsDir() {
		return fmt.Errorf("%s is not in the archive", exe)
	}
	i.Progress(Progress{Step: "Verifying ffmpeg"})
	if err := i.Verify(ctx, "ffmpeg", []string{filepath.Join(dir, exe)}, ""); err != nil {
		return fmt.Errorf("the downloaded ffmpeg does not work: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	root := tools.FFmpegDir(i.Data)
	final := filepath.Join(root, b.Version+"-"+b.SHA256[:8])
	if err := place(dir, final); err != nil {
		return err
	}
	ents, _ := os.ReadDir(root)
	for _, e := range ents {
		if filepath.Join(root, e.Name()) != final {
			os.RemoveAll(filepath.Join(root, e.Name()))
		}
	}
	return nil
}
