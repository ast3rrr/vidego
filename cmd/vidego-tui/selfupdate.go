package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	releaseAPI   = "https://api.github.com/repos/ast3rrr/vidego/releases/latest"
	releaseFiles = "https://github.com/ast3rrr/vidego/releases/download"

	checkTimeout  = 5 * time.Second
	checkInterval = 24 * time.Hour
	maxArchive    = 200 << 20
)

// semver is a release version, major.minor.patch.
type semver [3]int

var versionRE = regexp.MustCompile(`^v?(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

func parseVersion(s string) (semver, bool) {
	m := versionRE.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return semver{}, false
	}
	var v semver
	for i := range v {
		n, err := strconv.Atoi(m[i+1])
		if err != nil {
			return semver{}, false
		}
		v[i] = n
	}
	return v, true
}

// isNewer reports whether release latest is newer than the running version
// current. A current version that is not a release ("dev") is never older.
func isNewer(latest, current string) bool {
	l, ok := parseVersion(latest)
	if !ok {
		return false
	}
	c, ok := parseVersion(current)
	if !ok {
		return false
	}
	for i := range l {
		if l[i] != c[i] {
			return l[i] > c[i]
		}
	}
	return false
}

// archiveName is the release archive of the terminal app for a platform:
// vidego-tui-1.2.3-linux-arm64.tar.gz, or .zip on Windows.
func archiveName(version, goos, goarch string) (string, error) {
	v, ok := parseVersion(version)
	if !ok {
		return "", fmt.Errorf("%q is not a release version", version)
	}
	switch goos {
	case "darwin", "linux", "windows":
	default:
		return "", fmt.Errorf("There is no vidego-tui build for %s.", goos)
	}
	switch goarch {
	case "amd64", "arm64":
	default:
		return "", fmt.Errorf("There is no vidego-tui build for %s.", goarch)
	}
	ext := ".tar.gz"
	if goos == "windows" {
		ext = ".zip"
	}
	return fmt.Sprintf("vidego-tui-%d.%d.%d-%s-%s%s", v[0], v[1], v[2], goos, goarch, ext), nil
}

// parseSums reads a SHA256SUMS file (sha256sum's format: a hash, a space,
// a space or "*" for binary mode, and the file name) into name -> hash.
func parseSums(text string) map[string]string {
	sums := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		hash, rest, ok := strings.Cut(line, " ")
		if !ok || len(hash) != 64 {
			continue
		}
		name := strings.TrimPrefix(strings.TrimPrefix(rest, " "), "*")
		if name != "" {
			sums[name] = strings.ToLower(hash)
		}
	}
	return sums
}

// latestRelease asks GitHub for the tag of the newest release.
func latestRelease(ctx context.Context, c *http.Client, api string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, api, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "vidego-tui")
	resp, err := c.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GitHub answered %s.", resp.Status)
	}
	var r struct {
		Tag string `json:"tag_name"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&r); err != nil {
		return "", err
	}
	if _, ok := parseVersion(r.Tag); !ok {
		return "", fmt.Errorf("GitHub named the latest release %q.", r.Tag)
	}
	return r.Tag, nil
}

// updateCache is what the daily check remembers.
type updateCache struct {
	Checked time.Time `json:"checked"`
	Latest  string    `json:"latest"`
}

// checkForUpdate says which release is the latest, asking GitHub at most
// once a day (the answer is kept in cachePath) and for at most 5 seconds.
// It returns "" when it does not know; nothing it does is an error to the
// user. current "dev" skips the check.
func checkForUpdate(ctx context.Context, c *http.Client, api, cachePath, current string, now time.Time) string {
	if _, ok := parseVersion(current); !ok {
		return ""
	}
	var cache updateCache
	if b, err := os.ReadFile(cachePath); err == nil {
		_ = json.Unmarshal(b, &cache)
	}
	if now.Sub(cache.Checked) >= checkInterval || cache.Checked.After(now) {
		ctx, cancel := context.WithTimeout(ctx, checkTimeout)
		tag, err := latestRelease(ctx, c, api)
		cancel()
		cache.Checked = now
		if err == nil {
			cache.Latest = tag
		}
		if cachePath != "" && os.MkdirAll(filepath.Dir(cachePath), 0o755) == nil {
			if b, err := json.Marshal(cache); err == nil {
				_ = os.WriteFile(cachePath, b, 0o644)
			}
		}
	}
	if isNewer(cache.Latest, current) {
		return cache.Latest
	}
	return ""
}

// updater replaces the running program with the latest release.
type updater struct {
	client       *http.Client
	api, files   string // the release API and the download folder of releases
	goos, goarch string
	exe          string // the file to replace
	out          io.Writer
}

// run updates to the latest release, if it is newer than current.
func (u *updater) run(ctx context.Context, current string) error {
	tag, err := latestRelease(ctx, u.client, u.api)
	if err != nil {
		return fmt.Errorf("Couldn't look for updates: %w", err)
	}
	if _, ok := parseVersion(current); ok && !isNewer(tag, current) {
		fmt.Fprintf(u.out, "vidego-tui %s is up to date.\n", displayVersion(current))
		return nil
	}
	name, err := archiveName(tag, u.goos, u.goarch)
	if err != nil {
		return err
	}
	fmt.Fprintf(u.out, "Downloading %s…\n", name)
	sumsText, err := u.get(ctx, u.files+"/"+tag+"/SHA256SUMS", 1<<20)
	if err != nil {
		return fmt.Errorf("Couldn't download SHA256SUMS: %w", err)
	}
	want, ok := parseSums(string(sumsText))[name]
	if !ok {
		return fmt.Errorf("SHA256SUMS of %s doesn't list %s.", tag, name)
	}
	archive, err := u.get(ctx, u.files+"/"+tag+"/"+name, maxArchive)
	if err != nil {
		return fmt.Errorf("Couldn't download %s: %w", name, err)
	}
	if sum := sha256.Sum256(archive); hex.EncodeToString(sum[:]) != want {
		return fmt.Errorf("%s doesn't match its checksum. Nothing was changed.", name)
	}
	bin, err := extractBinary(archive, u.goos)
	if err != nil {
		return err
	}
	if err := replaceExe(u.exe, bin, u.goos); err != nil {
		return fmt.Errorf("Couldn't replace %s: %w", u.exe, err)
	}
	fmt.Fprintf(u.out, "Updated to vidego-tui %s.\n", displayVersion(tag))
	return nil
}

func (u *updater) get(ctx context.Context, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "vidego-tui")
	resp, err := u.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New(resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, errors.New("the file is too big")
	}
	return b, nil
}

// extractBinary finds the program in a release archive (a .zip for Windows,
// else a .tar.gz): the file named vidego-tui, or vidego-tui.exe.
func extractBinary(archive []byte, goos string) ([]byte, error) {
	want := "vidego-tui"
	if goos == "windows" {
		want += ".exe"
	}
	read := func(r io.Reader) ([]byte, error) {
		b, err := io.ReadAll(io.LimitReader(r, maxArchive+1))
		if err == nil && len(b) > maxArchive {
			err = errors.New("the program is too big")
		}
		return b, err
	}
	if goos == "windows" {
		zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
		if err != nil {
			return nil, err
		}
		for _, f := range zr.File {
			if filepath.Base(f.Name) == want && !f.FileInfo().IsDir() {
				rc, err := f.Open()
				if err != nil {
					return nil, err
				}
				defer rc.Close()
				return read(rc)
			}
		}
		return nil, fmt.Errorf("The archive has no %s.", want)
	}
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil, fmt.Errorf("The archive has no %s.", want)
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag == tar.TypeReg && filepath.Base(h.Name) == want {
			return read(tr)
		}
	}
}

// replaceExe puts bin in place of the file exe without ever leaving a
// half-written program: it writes a file next to it and renames that over
// it. Windows does not let a running program be overwritten, but does let it
// be renamed, so the old file is moved aside first (and removed by a later
// run, see removeOld).
func replaceExe(exe string, bin []byte, goos string) error {
	mode := os.FileMode(0o755)
	if st, err := os.Stat(exe); err == nil {
		mode = st.Mode().Perm() | 0o111
	}
	tmp, err := os.CreateTemp(filepath.Dir(exe), ".vidego-tui-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // a no-op once renamed
	if _, err := tmp.Write(bin); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), mode); err != nil {
		return err
	}
	if goos != "windows" {
		return os.Rename(tmp.Name(), exe)
	}
	old := exe + ".old"
	_ = os.Remove(old)
	if err := os.Rename(exe, old); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), exe); err != nil {
		_ = os.Rename(old, exe)
		return err
	}
	return nil
}

// removeOld deletes the file a Windows update moved aside, once it is not
// running any more.
func removeOld(exe string) { _ = os.Remove(exe + ".old") }

// displayVersion writes a version the way the screen shows it: "v1.2.3".
func displayVersion(v string) string {
	if _, ok := parseVersion(v); ok {
		return "v" + strings.TrimPrefix(v, "v")
	}
	return v
}
