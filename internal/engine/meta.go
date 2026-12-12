package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ast3rrr/vidego/internal/media"
)

const (
	coverTimeout = 15 * time.Second
	coverMax     = 10 << 20 // bytes; a cover larger than this is not worth embedding
)

// ffmetadata is o's tags and chapters in ffmpeg's metadata file format.
func ffmetadata(m *media.Meta, duration time.Duration) string {
	var b strings.Builder
	b.WriteString(";FFMETADATA1\n")
	for _, f := range media.Fields() {
		if v := m.Get(f); v != "" {
			b.WriteString(f.Key() + "=" + escapeMeta(v) + "\n")
		}
	}
	for i, c := range m.Chapters {
		fmt.Fprintf(&b, "[CHAPTER]\nTIMEBASE=1/1000\nSTART=%d\nEND=%d\ntitle=%s\n",
			c.Start.Milliseconds(), m.ChapterEnd(i, duration).Milliseconds(), escapeMeta(c.Title))
	}
	return b.String()
}

// escapeMeta writes a value as the metadata file format reads it: = ; # \
// and a line break each take a backslash before them.
func escapeMeta(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '=', ';', '#', '\\', '\n':
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// writeMetaFile saves m's metadata file in dir and returns its path.
func writeMetaFile(dir string, m *media.Meta, duration time.Duration) (string, error) {
	f, err := os.CreateTemp(dir, "meta-*.txt")
	if err != nil {
		return "", err
	}
	_, werr := f.WriteString(ffmetadata(m, duration))
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	return f.Name(), werr
}

// fetchCover downloads the first of urls that is a JPEG within the size
// limit into dir and returns its path; "" when none is.
func (e *Engine) fetchCover(ctx context.Context, urls []string, dir string) string {
	tried := map[string]bool{}
	for _, u := range urls {
		if u == "" || tried[u] {
			continue
		}
		tried[u] = true
		if p, err := e.downloadCover(ctx, u, dir); err == nil {
			return p
		}
		if ctx.Err() != nil {
			return ""
		}
	}
	return ""
}

func (e *Engine) downloadCover(ctx context.Context, url, dir string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, coverTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	resp, err := e.opts.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("status %s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, coverMax+1))
	if err != nil {
		return "", err
	}
	if len(data) > coverMax {
		return "", errors.New("the picture is too large")
	}
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 || data[2] != 0xFF {
		return "", errors.New("the picture is not a JPEG")
	}
	p := filepath.Join(dir, "cover.jpg")
	return p, os.WriteFile(p, data, 0o644)
}
