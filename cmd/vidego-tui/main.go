// Command vidego-tui is Vidego in a terminal: paste a link, choose the
// quality and format, and download. It shares the desktop app's core (the
// yt-dlp provider, the download engine, the plan) and its data folder.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/term"

	"github.com/ast3rrr/vidego/internal/core"
)

// version is set at build time: -ldflags "-X main.version=1.2.3".
var version = "dev"

const usage = `Vidego in your terminal: download YouTube videos and music.

Usage:
  vidego-tui [URL]     open the screen, and fetch URL at once when given
  vidego-tui update    update to the latest release
  vidego-tui --version
  vidego-tui -h

Needs yt-dlp (the screen offers to install it); ffmpeg is optional.

Environment:
  VIDEGO_TUI_IMAGES=kitty|halfblocks|none   how the thumbnail is drawn
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	var url string
	for _, a := range args {
		switch {
		case a == "-h" || a == "--help" || a == "-help" || a == "help":
			fmt.Fprint(stdout, usage)
			return 0
		case a == "--version" || a == "-version" || a == "-v" || a == "version":
			fmt.Fprintf(stdout, "vidego-tui %s\n", displayVersion(version))
			return 0
		case a == "update":
			return runUpdate(stdout, stderr)
		case strings.HasPrefix(a, "-") || url != "":
			fmt.Fprintf(stderr, "Unknown option %q. Run vidego-tui -h for help.\n", a)
			return 2
		default:
			url = a
		}
	}
	if !term.IsTerminal(os.Stdin.Fd()) || !term.IsTerminal(os.Stdout.Fd()) {
		fmt.Fprintln(stderr, "vidego-tui needs a terminal.")
		return 1
	}
	return runUI(url, stderr)
}

func runUpdate(stdout, stderr io.Writer) int {
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		fmt.Fprintf(stderr, "Couldn't find where vidego-tui is: %v\n", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	u := &updater{client: &http.Client{Timeout: 5 * time.Minute}, api: releaseAPI, files: releaseFiles,
		goos: runtime.GOOS, goarch: runtime.GOARCH, exe: exe, out: stdout}
	if err := u.run(ctx, version); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

func runUI(url string, stderr io.Writer) int {
	data := dataDir()
	if exe, err := os.Executable(); err == nil && runtime.GOOS == "windows" {
		removeOld(exe) // left by the last update
	}
	be := core.New(core.Options{Data: data})
	defer be.Close()

	dir := downloadsDir()
	if dir == "" {
		dir, _ = os.Getwd()
	}
	o := options{
		Version: version,
		URL:     url,
		Images:  detectImages(os.Getenv),
		Dir:     dir,
		Prefs:   loadPrefs(prefsPath(data)),
		Dark:    true,
	}
	if path := prefsPath(data); path != "" {
		o.Save = func(p prefs) { writePrefs(path, p) }
	}
	if data != "" {
		cache := filepath.Join(data, "tui-update.json")
		o.Updates = func() string {
			return checkForUpdate(context.Background(), &http.Client{}, releaseAPI, cache, version, time.Now())
		}
	}
	m := newModel(be, o)
	var popts []tea.ProgramOption
	if po := o.Images.protocol(); po != nil {
		popts = append(popts, po)
	}
	p := tea.NewProgram(m, popts...)
	m.send = p.Send
	if _, err := p.Run(); err != nil {
		if errors.Is(err, tea.ErrInterrupted) {
			return 130
		}
		fmt.Fprintf(stderr, "vidego-tui: %v\n", err)
		return 1
	}
	return 0
}
