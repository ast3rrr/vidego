// Package install sets up the programs vidego needs and does not ship:
// yt-dlp, QuickJS and ffmpeg, downloaded into the app's data folder, plus
// the daily update of that yt-dlp.
//
// Everything is https (the tests use plain http through Base) and every
// download is verified against a checksum before it is used: yt-dlp's
// SHA2-256SUMS, the SHA-256s of QuickJS pinned in this package, and
// BtbN's checksums.sha256. Archives are extracted only inside their
// destination, nothing is used before it ran --version, and a step either
// finishes whole (a rename) or leaves nothing.
package install

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/ulikunitz/xz"
)

// Progress is how far a step has come.
type Progress struct {
	Step  string
	Done  int64
	Total int64 // 0 when unknown
}

const (
	// MaxZip caps a downloaded yt-dlp archive: the largest is about 55 MB.
	MaxZip = 300 << 20
	// MaxUnpacked caps what a yt-dlp archive may unpack to: about 125 MB.
	MaxUnpacked = 600 << 20
	// MaxFFmpegDownload and MaxFFmpegUnpacked cap ffmpeg builds (60-85 MB
	// compressed, a few hundred unpacked).
	MaxFFmpegDownload = 400 << 20
	MaxFFmpegUnpacked = 1 << 30
	maxEntries        = 20000
	userAgent         = "vidego"
)

// NewClient returns an HTTP client that follows redirects but never from
// https to plain http.
func NewClient() *http.Client {
	return &http.Client{
		Timeout: 15 * time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("too many redirects")
			}
			if via[0].URL.Scheme == "https" && req.URL.Scheme != "https" {
				return errors.New("refusing a redirect to plain http")
			}
			return nil
		},
	}
}

func get(ctx context.Context, c *http.Client, u string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	return c.Do(req)
}

// Sums reads a sha256sum-style list ("<hex>  <name>") into name -> digest.
func Sums(r io.Reader) map[string]string {
	m := map[string]string{}
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && len(f[0]) == 64 {
			m[strings.TrimPrefix(f[1], "*")] = strings.ToLower(f[0])
		}
	}
	return m
}

// fetchSums downloads a checksum list from url.
func fetchSums(ctx context.Context, c *http.Client, url string) (map[string]string, error) {
	resp, err := get(ctx, c, url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("%s: %s", path.Base(url), resp.Status)
	}
	return Sums(io.LimitReader(resp.Body, 1<<20)), nil
}

// download saves url to dst (at most max bytes) and checks that its SHA-256
// is want. onBytes, when set, hears about the progress at most ten times a
// second. dst is removed on any failure.
func download(ctx context.Context, c *http.Client, url, dst, want string, max int64, onBytes func(done, total int64)) (err error) {
	if len(want) != 64 {
		return errors.New("no checksum to verify the download against")
	}
	resp, err := get(ctx, c, url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("download %s: %s", path.Base(url), resp.Status)
	}
	if resp.ContentLength > max {
		return errors.New("download too large")
	}
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer func() {
		f.Close()
		if err != nil {
			os.Remove(dst)
		}
	}()
	h := sha256.New()
	var body io.Reader = io.LimitReader(resp.Body, max+1)
	if onBytes != nil {
		body = &meter{r: body, total: max0(resp.ContentLength), on: onBytes}
	}
	n, err := io.Copy(io.MultiWriter(f, h), body)
	if err != nil {
		return err
	}
	if n > max {
		return errors.New("download too large")
	}
	if onBytes != nil {
		onBytes(n, max0(resp.ContentLength))
	}
	if got := hex.EncodeToString(h.Sum(nil)); !strings.EqualFold(got, want) {
		return fmt.Errorf("checksum mismatch for %s: got %s, want %s", path.Base(url), got, want)
	}
	return f.Close()
}

func max0(n int64) int64 { return max(n, 0) }

// meter reports how much was read, rarely.
type meter struct {
	r     io.Reader
	done  int64
	total int64
	last  time.Time
	on    func(done, total int64)
}

func (m *meter) Read(p []byte) (int, error) {
	n, err := m.r.Read(p)
	m.done += int64(n)
	if now := time.Now(); now.Sub(m.last) >= 100*time.Millisecond {
		m.last = now
		m.on(m.done, m.total)
	}
	return n, err
}

// ExtractZip unpacks the zip at src into dst, which must exist. It refuses
// names that would land outside dst, links, and archives that are huge.
func ExtractZip(src, dst string) error {
	return extractZip(src, dst, MaxUnpacked, nil)
}

// pick maps an archive entry name to a path relative to dst, or "" to skip
// the entry.
type pick func(name string) string

func extractZip(src, dst string, budget int64, pk pick) error {
	zr, err := zip.OpenReader(src)
	if err != nil {
		return err
	}
	defer zr.Close()
	if len(zr.File) > maxEntries {
		return errors.New("zip has too many entries")
	}
	for _, f := range zr.File {
		if strings.ContainsRune(f.Name, '\\') || strings.ContainsRune(f.Name, 0) || !filepath.IsLocal(filepath.FromSlash(f.Name)) {
			return fmt.Errorf("zip entry %q is outside the destination", f.Name)
		}
		mode := f.Mode()
		if !f.FileInfo().IsDir() && !mode.IsRegular() {
			return fmt.Errorf("zip entry %q is not a plain file", f.Name)
		}
		rel := f.Name
		if pk != nil {
			if rel = pk(f.Name); rel == "" {
				continue
			}
		}
		target := filepath.Join(dst, filepath.FromSlash(rel))
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if int64(f.UncompressedSize64) > budget {
			return errors.New("archive unpacks to too much data")
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		n, err := writeFile(rc, target, mode.Perm(), budget)
		rc.Close()
		if err != nil {
			return err
		}
		budget -= n
	}
	return nil
}

// writeFile creates target (which must not exist) from r.
func writeFile(r io.Reader, target string, mode os.FileMode, budget int64) (int64, error) {
	perm := os.FileMode(0o644)
	if mode&0o111 != 0 {
		perm = 0o755
	}
	out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(out, io.LimitReader(r, budget+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > budget {
		err = errors.New("archive unpacks to too much data")
	}
	if err == nil {
		err = os.Chmod(target, perm) // not subject to the umask
	}
	return n, err
}

// extractTarXZ unpacks the files pk selects from a .tar.xz into dst.
// Everything it does not select is skipped, but a name that would escape,
// or a link that is selected, is refused.
func extractTarXZ(src, dst string, budget int64, pk pick) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	xr, err := xz.NewReader(bufio.NewReader(f))
	if err != nil {
		return err
	}
	tr := tar.NewReader(xr)
	var entries int
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if entries++; entries > maxEntries {
			return errors.New("tar has too many entries")
		}
		if strings.ContainsRune(h.Name, '\\') || strings.ContainsRune(h.Name, 0) || !filepath.IsLocal(filepath.FromSlash(h.Name)) {
			return fmt.Errorf("tar entry %q is outside the destination", h.Name)
		}
		rel := pk(h.Name)
		if rel == "" {
			continue
		}
		if h.Typeflag != tar.TypeReg {
			return fmt.Errorf("tar entry %q is not a plain file", h.Name)
		}
		if h.Size > budget {
			return errors.New("archive unpacks to too much data")
		}
		target := filepath.Join(dst, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		n, err := writeFile(tr, target, os.FileMode(h.Mode), budget)
		if err != nil {
			return err
		}
		budget -= n
	}
}
