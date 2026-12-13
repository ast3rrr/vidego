package main

import (
	"context"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/ast3rrr/vidego/internal/engine"
)

// setup is the install screen: it takes the whole window while yt-dlp is
// missing, and opens over the form (key i) to install ffmpeg.
type setup struct {
	open bool // shown for ffmpeg, though yt-dlp is there

	hints        []installHint // ways to install by hand
	sel          int
	canYT, canFF bool // what Install can set up here
	ffAlso       bool // "Also install ffmpeg"
	copied       bool

	running bool
	step    string  // "Downloading yt-dlp · 3.1 / 12.4 MB"
	frac    float64 // -1 when unknown
	err     string
	cancel  context.CancelFunc
	seq     int
}

// refreshHints asks the backend how to install what is missing.
func (m *model) refreshHints() {
	s := &m.set
	s.canYT, s.canFF = m.be.CanInstall()
	s.hints, s.sel = nil, 0
	if !m.tools.YTDLP {
		s.hints = m.be.Hints(!m.tools.FFmpeg)
	} else if !m.tools.FFmpeg {
		s.hints = ffmpegHints(m.be.Hints(true))
	}
	if !s.running && !s.ffAlso && !m.tools.YTDLP {
		s.ffAlso = true
	}
}

// ffmpegHints turns hints that install the tools into ones that install
// ffmpeg alone, for when yt-dlp is there: the package names of yt-dlp are
// left out, and hints that name no ffmpeg are dropped. (A copy of the
// desktop app's.)
func ffmpegHints(hs []installHint) []installHint {
	var out []installHint
	for _, h := range hs {
		if !strings.Contains(strings.ToLower(h.Command), "ffmpeg") || strings.ContainsAny(h.Command, "&;|") {
			continue
		}
		var keep []string
		for _, w := range strings.Fields(h.Command) {
			if !strings.HasPrefix(strings.ToLower(w), "yt-dlp") {
				keep = append(keep, w)
			}
		}
		h.Command = strings.Join(keep, " ")
		out = append(out, h)
	}
	return out
}

// canInstallHere says whether "Install for me" has anything to do.
func (m *model) canInstallHere() bool {
	if !m.tools.YTDLP {
		return m.set.canYT
	}
	return m.set.canFF && !m.tools.FFmpeg
}

// setupKey handles a key on the install screen.
func (m *model) setupKey(k string) tea.Cmd {
	s := &m.set
	if s.running {
		if k == "esc" || k == "q" {
			m.cancelInstall()
		}
		return nil
	}
	switch k {
	case "esc", "q":
		if s.open {
			s.open, s.err = false, ""
			return m.refocus()
		}
		if k == "q" {
			return m.quit()
		}
	case "up", "k", "left", "h":
		s.sel = max(s.sel-1, 0)
		s.copied = false
	case "down", "j", "right", "l":
		s.sel = min(s.sel+1, max(len(s.hints)-1, 0))
		s.copied = false
	case "enter", "s":
		return m.runInstall()
	case "f":
		if !m.tools.YTDLP && !m.tools.FFmpeg && s.canFF {
			s.ffAlso = !s.ffAlso
		}
	case "c":
		if s.sel < len(s.hints) {
			s.copied = true
			return tea.SetClipboard(s.hints[s.sel].Command)
		}
	case "r":
		m.checkTools()
		if m.tools.YTDLP && !s.open {
			return m.refocus()
		}
		if m.tools.FFmpeg {
			s.open = false
			return m.refocus()
		}
	}
	return nil
}

// runInstall has the backend install yt-dlp (and ffmpeg) itself.
func (m *model) runInstall() tea.Cmd {
	s := &m.set
	if s.running || !m.canInstallHere() {
		return nil
	}
	ffmpeg := s.open || s.ffAlso && s.canFF && !m.tools.FFmpeg
	ctx, cancel := context.WithCancel(context.Background())
	s.seq++
	seq := s.seq
	s.running, s.step, s.frac, s.err, s.cancel = true, "Starting…", -1, "", cancel
	be, send := m.be, m.send
	run := func() tea.Msg {
		err := be.Install(ctx, ffmpeg, func(p setupProgress) { send(installProgressMsg{seq, p}) })
		return installDoneMsg{seq: seq, err: err, canceled: ctx.Err() != nil}
	}
	return tea.Batch(run, m.tick())
}

func (m *model) cancelInstall() {
	if m.set.running && m.set.cancel != nil {
		m.set.cancel()
		m.set.step, m.set.frac = "Canceling…", -1
	}
}

func (m *model) installProgress(msg installProgressMsg) {
	s := &m.set
	if msg.seq != s.seq || !s.running {
		return
	}
	s.step, s.frac = msg.p.Step, -1
	if msg.p.Total > 0 {
		s.frac = min(1, float64(msg.p.Done)/float64(msg.p.Total))
		s.step += " · " + engine.ProgressText(engine.Status{Done: msg.p.Done, Total: msg.p.Total})
	}
}

func (m *model) installDone(msg installDoneMsg) tea.Cmd {
	s := &m.set
	if msg.seq != s.seq {
		return nil
	}
	if s.cancel != nil {
		s.cancel()
	}
	s.running, s.cancel = false, nil
	if msg.err != nil {
		if !msg.canceled {
			s.err = msg.err.Error()
		}
		m.checkTools() // part of it may be there
		return nil
	}
	m.checkTools()
	if !m.tools.YTDLP {
		s.err = "yt-dlp was installed, but still isn't found."
		return nil
	}
	if s.open && m.tools.FFmpeg {
		s.open = false
	}
	return m.refocus()
}
