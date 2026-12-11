// Package ytdlp is a source.Provider for YouTube backed by the yt-dlp CLI.
package ytdlp

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/ast3rrr/vidego/internal/media"
	"github.com/ast3rrr/vidego/internal/proc"
	"github.com/ast3rrr/vidego/internal/source"
)

// Options say how to run yt-dlp.
type Options struct {
	Bin string // the yt-dlp program, or the interpreter that runs a zipapp
	// BinArgs go between Bin and yt-dlp's own arguments: the zipapp's path
	// when Bin is python.
	BinArgs []string
	// JS is the JavaScript runtime yt-dlp uses for YouTube's challenges:
	// "deno", "node" or "bun" (at JSPath), or "" for none. Without one,
	// yt-dlp still lists nearly every format.
	JS     string
	JSPath string
	// QuickJS is the QuickJS the app installed, "" when there is none. When there is
	// no JS runtime and a probe fails or finds no video, the probe runs
	// once more with QuickJS, which then stays in use.
	QuickJS string
}

// Provider reads YouTube through a yt-dlp binary.
type Provider struct {
	mu   sync.Mutex
	opts Options
	// modes remembers which JS arguments produced each Info, so its
	// download uses the same; only the latest few are kept.
	modes     map[*media.Info]jsMode
	modeOrder []*media.Info

	quickjs atomic.Bool // the fallback has been needed
}

var _ source.Provider = (*Provider)(nil)

// New returns a Provider that runs yt-dlp as o says.
func New(o Options) *Provider { return &Provider{opts: o, modes: map[*media.Info]jsMode{}} }

// SetBin changes the yt-dlp that later probes and downloads run (args as in
// Options.BinArgs); ones in flight keep theirs.
func (p *Provider) SetBin(bin string, args ...string) {
	p.mu.Lock()
	p.opts.Bin, p.opts.BinArgs = bin, append([]string(nil), args...)
	p.mu.Unlock()
}

// SetRuntime changes the JavaScript runtime and the QuickJS fallback.
func (p *Provider) SetRuntime(js, jsPath, quickjs string) {
	p.mu.Lock()
	p.opts.JS, p.opts.JSPath, p.opts.QuickJS = js, jsPath, quickjs
	p.mu.Unlock()
}

// JS is the runtime in use: "deno", "node", "bun", "quickjs" once the
// fallback kicked in, or "" for none.
func (p *Provider) JS() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.current().name
}

// jsMode is a JavaScript runtime choice.
type jsMode struct{ name, path string }

// current is the mode a new probe starts with. p.mu must be held.
func (p *Provider) current() jsMode {
	if p.opts.JS == "" && p.quickjs.Load() && p.opts.QuickJS != "" {
		return jsMode{"quickjs", p.opts.QuickJS}
	}
	return jsMode{p.opts.JS, p.opts.JSPath}
}

// jsArgs are the yt-dlp arguments for a runtime. Only deno is on by
// default, so the others turn the defaults off and name theirs.
func jsArgs(m jsMode) []string {
	switch {
	case m.name == "" || m.path == "":
		return []string{"--no-js-runtimes"}
	case m.name == "deno":
		return []string{"--js-runtimes", "deno:" + m.path}
	default: // node, bun, quickjs
		return []string{"--no-js-runtimes", "--js-runtimes", m.name + ":" + m.path}
	}
}

// probeArgs is the yt-dlp command line of a probe.
func probeArgs(m jsMode, rawURL string) []string {
	args := []string{"--ignore-config", "-J", "--no-playlist", "--no-warnings"}
	args = append(args, jsArgs(m)...)
	return append(args, rawURL)
}

// fetchArgs is the yt-dlp command line of a download.
func fetchArgs(m jsMode, infoPath, formatID, tmpl string) []string {
	args := []string{"--ignore-config", "--load-info-json", infoPath}
	args = append(args, jsArgs(m)...)
	return append(args,
		"-f", formatID,
		"-o", tmpl,
		"--newline", "--progress", "--no-warnings", "--no-mtime",
		"--concurrent-fragments", "4", "--http-chunk-size", "10M",
		"--progress-template", "download:"+progressPrefix+" %(progress.downloaded_bytes)s %(progress.total_bytes)s %(progress.total_bytes_estimate)s %(progress.speed)s",
		"--no-simulate", "--print", "after_move:filepath",
	)
}

func (p *Provider) remember(info *media.Info, m jsMode) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.modes[info] = m
	p.modeOrder = append(p.modeOrder, info)
	if len(p.modeOrder) > 16 {
		delete(p.modes, p.modeOrder[0])
		p.modeOrder = p.modeOrder[1:]
	}
}

func (*Provider) Name() string { return "youtube" }

func isID(s string) bool {
	if len(s) != 11 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// Match reports whether rawURL is a YouTube video link. It does no I/O.
func (*Provider) Match(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	host := strings.ToLower(u.Hostname())
	path := u.Path
	switch host {
	case "youtu.be":
		id, _, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
		return isID(id)
	case "youtube.com", "www.youtube.com", "m.youtube.com", "music.youtube.com", "youtube-nocookie.com", "www.youtube-nocookie.com":
	default:
		return false
	}
	if path == "/watch" {
		return isID(u.Query().Get("v"))
	}
	for _, p := range []string{"/shorts/", "/live/", "/embed/"} {
		if rest, ok := strings.CutPrefix(path, p); ok {
			id, _, _ := strings.Cut(rest, "/")
			return isID(id)
		}
	}
	return false
}

// Probe asks yt-dlp what rawURL offers.
func (p *Provider) Probe(ctx context.Context, rawURL string) (*media.Info, error) {
	p.mu.Lock()
	bin, m, qjs := p.argv(), p.current(), p.opts.QuickJS
	p.mu.Unlock()
	info, err := probe(ctx, bin, m, rawURL)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if (err != nil || !hasVideo(info)) && m.name == "" && qjs != "" {
		// Without a runtime YouTube may hide its formats: try QuickJS.
		q := jsMode{"quickjs", qjs}
		if info2, err2 := probe(ctx, bin, q, rawURL); err2 == nil && hasVideo(info2) {
			p.quickjs.Store(true)
			info, err, m = info2, nil, q
		} else if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	if err != nil {
		return nil, err
	}
	p.remember(info, m)
	return info, nil
}

func hasVideo(in *media.Info) bool {
	if in == nil {
		return false
	}
	for _, f := range in.Formats {
		if f.HasVideo() {
			return true
		}
	}
	return false
}

// argv is the command prefix that starts yt-dlp. p.mu must be held.
func (p *Provider) argv() []string {
	return append([]string{p.opts.Bin}, p.opts.BinArgs...)
}

func probe(ctx context.Context, argv []string, m jsMode, rawURL string) (*media.Info, error) {
	cmd := proc.Command(ctx, argv[0], append(argv[1:len(argv):len(argv)], probeArgs(m, rawURL)...)...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, runError(err, errb.Bytes())
	}
	info, err := parseInfo(out.Bytes())
	if err != nil {
		return nil, err
	}
	if info.URL == "" {
		info.URL = rawURL
	}
	return info, nil
}

// runError turns a failed yt-dlp run into a message for the user.
func runError(err error, stderr []byte) error {
	if msg := lastError(stderr); msg != "" {
		return errors.New(msg)
	}
	var pe *os.PathError
	if errors.Is(err, exec.ErrNotFound) || errors.As(err, &pe) {
		return errors.New("yt-dlp could not be started.")
	}
	return fmt.Errorf("yt-dlp failed: %v", err)
}

// lastError extracts the last "ERROR:" line of yt-dlp's stderr, without the
// "[extractor] id:" prefix.
func lastError(stderr []byte) string {
	var msg string
	for _, line := range strings.Split(string(stderr), "\n") {
		line = strings.TrimSpace(line)
		if rest, ok := strings.CutPrefix(line, "ERROR:"); ok {
			msg = strings.TrimSpace(rest)
		}
	}
	if strings.HasPrefix(msg, "[") {
		if i := strings.Index(msg, "] "); i > 0 {
			msg = msg[i+2:]
			// "<id>: message"
			if j := strings.Index(msg, ": "); j > 0 && !strings.Contains(msg[:j], " ") {
				msg = msg[j+2:]
			}
		}
	}
	return msg
}

// Fetch downloads one format into dir and returns the file's path.
func (p *Provider) Fetch(ctx context.Context, info *media.Info, formatID, dir string, progress func(source.Progress)) (string, error) {
	if len(info.Raw) == 0 {
		return "", errors.New("Nothing to download: the video data is missing.")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	infoPath := filepath.Join(dir, "info.json")
	if err := os.WriteFile(infoPath, info.Raw, 0o600); err != nil {
		return "", err
	}
	tmpl := strings.ReplaceAll(filepath.Join(dir, "stream"), "%", "%%") + ".%(ext)s"
	p.mu.Lock()
	argv := p.argv()
	m, ok := p.modes[info]
	if !ok {
		m = p.current()
	}
	p.mu.Unlock()
	cmd := proc.Command(ctx, argv[0], append(argv[1:len(argv):len(argv)], fetchArgs(m, infoPath, formatID, tmpl)...)...)
	var errb bytes.Buffer
	cmd.Stderr = &limitedBuf{b: &errb, max: 64 << 10}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		return "", runError(err, nil)
	}
	var path string
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 0, 4096), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if pr, ok := parseProgress(line); ok {
			if progress != nil {
				progress(pr)
			}
			continue
		}
		if line != "" && !strings.HasPrefix(line, progressPrefix) && !strings.HasPrefix(line, "[") {
			path = line
		}
	}
	werr := cmd.Wait()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if werr != nil {
		return "", runError(werr, errb.Bytes())
	}
	if path == "" {
		return "", errors.New("yt-dlp did not report a file.")
	}
	if st, err := os.Stat(path); err != nil || st.IsDir() {
		return "", errors.New("The download finished but the file is missing.")
	}
	return path, nil
}

// limitedBuf keeps at most max bytes of the tail-agnostic head of stderr.
type limitedBuf struct {
	b   *bytes.Buffer
	max int
}

func (l *limitedBuf) Write(p []byte) (int, error) {
	if room := l.max - l.b.Len(); room > 0 {
		l.b.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

const progressPrefix = "vidego-progress"

// parseProgress reads "vidego-progress <done> <total> <estimate> <speed>".
func parseProgress(line string) (source.Progress, bool) {
	rest, ok := strings.CutPrefix(line, progressPrefix+" ")
	if !ok {
		return source.Progress{}, false
	}
	var f [4]string
	for i := range f {
		rest = strings.TrimLeft(rest, " ")
		f[i], rest = cut(rest)
	}
	done, ok := num(f[0])
	if !ok {
		return source.Progress{}, false
	}
	total, ok := num(f[1])
	if !ok {
		total, _ = num(f[2])
	}
	speed, _ := num(f[3])
	return source.Progress{Done: int64(done), Total: int64(total), Speed: speed}, true
}

func cut(s string) (tok, rest string) {
	if i := strings.IndexByte(s, ' '); i >= 0 {
		return s[:i], s[i+1:]
	}
	return s, ""
}

func num(s string) (float64, bool) {
	if s == "" || s == "NA" || s == "None" {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v < 0 || v != v {
		return 0, false
	}
	return v, true
}
