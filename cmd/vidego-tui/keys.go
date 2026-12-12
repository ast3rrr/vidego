package main

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/ast3rrr/vidego/internal/media"
	"github.com/ast3rrr/vidego/internal/pick"
)

// chip is one choice of a row.
type chip struct {
	label string
	off   bool   // unavailable: needs ffmpeg
	tip   string // why it is off
}

// chipRow is a row of choices of which one is chosen.
type chipRow struct {
	title string // "" when the section has one row
	chips []chip
	sel   int // -1 for none
	apply func(i int)
}

func chipsOf(os []pick.ChipOpt) []chip {
	out := make([]chip, len(os))
	for i, o := range os {
		out[i] = chip{o.Label, o.Off, o.Tip}
	}
	return out
}

func optChips[T comparable](os []pick.Opt[T]) ([]chip, func(v T) int) {
	cs := make([]chip, len(os))
	for i, o := range os {
		cs[i] = chip{o.Label, o.Off, o.Tip}
	}
	return cs, func(v T) int {
		for i, o := range os {
			if o.Val == v {
				return i
			}
		}
		return -1
	}
}

// rows lists the rows of choices of a section; none for the other kinds.
func (m *model) rows(s section) []chipRow {
	p := m.p
	if p == nil {
		return nil
	}
	switch s {
	case secMode:
		sel := 0
		for i, md := range media.Modes() {
			if md == p.F.Mode {
				sel = i
			}
		}
		return []chipRow{{chips: chipsOf(p.ModeOpts), sel: sel, apply: p.SetMode}}
	case secVideo:
		res := make([]chip, len(p.Groups))
		for i, g := range p.Groups {
			res[i] = chip{g.Label, g.Off, g.Tip}
		}
		rows := []chipRow{{title: "Resolution", chips: res, sel: p.GSel, apply: p.SetGroup}}
		if p.GSel >= 0 && len(p.Groups[p.GSel].Fmts) > 1 {
			g := p.Groups[p.GSel]
			fs := make([]chip, len(g.Fmts))
			for i, f := range g.Fmts {
				fs[i] = chip{f.Label, f.Off, f.Tip}
			}
			rows = append(rows, chipRow{title: "Format", chips: fs, sel: p.CSel,
				apply: func(i int) { p.SetVideo(g.Fmts[i].F.ID) }})
		}
		return rows
	case secAudio:
		cs := make([]chip, len(p.AOpts))
		for i, o := range p.AOpts {
			cs[i] = chip{o.Label, o.Off, o.Tip}
		}
		return []chipRow{{chips: cs, sel: p.ASel, apply: func(i int) { p.SetAudio(p.AOpts[i].F.ID) }}}
	case secContainer:
		var rows []chipRow
		md := p.F.Mode
		if md.WantsVideo() {
			cs, idx := optChips(p.VContOpts)
			rows = append(rows, chipRow{title: "Video", chips: cs, sel: idx(p.F.VCont),
				apply: func(i int) { p.F.VCont = p.VContOpts[i].Val; p.Revalidate() }})
		}
		if md == media.Separate || md == media.AudioOnly {
			cs, idx := optChips(p.AContOpts)
			rows = append(rows, chipRow{title: "Audio", chips: cs, sel: idx(p.F.ACont),
				apply: func(i int) { p.F.ACont = p.AContOpts[i].Val; p.Revalidate() }})
		}
		return rows
	case secCodec:
		var rows []chipRow
		if p.F.Mode.WantsVideo() {
			cs, idx := optChips(p.VCodecOpts)
			rows = append(rows, chipRow{title: "Video", chips: cs, sel: idx(p.F.VCodec),
				apply: func(i int) { p.F.VCodec = p.VCodecOpts[i].Val; p.Revalidate() }})
		}
		if p.F.Mode.WantsAudio() {
			cs, idx := optChips(p.ACodecOpts)
			rows = append(rows, chipRow{title: "Audio", chips: cs, sel: idx(p.F.ACodec),
				apply: func(i int) { p.F.ACodec = p.ACodecOpts[i].Val; p.Revalidate() }})
		}
		return rows
	}
	return nil
}

// syncCursor puts the cursor on the chosen chip of the row in use.
func (m *model) syncCursor() {
	if m.focus == secMeta {
		return // its stops are kept by the section
	}
	rows := m.rows(m.focus)
	if len(rows) == 0 {
		m.sub, m.cursor = 0, 0
		return
	}
	m.sub = min(max(m.sub, 0), len(rows)-1)
	m.cursor = max(rows[m.sub].sel, 0)
}

// choose moves the cursor to chip i of the row in use and, when it is
// available, chooses it. One that is not says why.
func (m *model) choose(i int) {
	rows := m.rows(m.focus)
	if len(rows) == 0 {
		return
	}
	m.sub = min(max(m.sub, 0), len(rows)-1)
	r := rows[m.sub]
	if len(r.chips) == 0 {
		return
	}
	i = min(max(i, 0), len(r.chips)-1)
	m.cursor = i
	if c := r.chips[i]; c.off {
		m.flash = c.tip
		return
	}
	m.flash = ""
	if i != r.sel {
		r.apply(i)
		m.save()
	}
	// A choice can change what the form shows: the rows, the sections.
	if m.focus == secVideo || m.focus == secMode {
		if len(m.rows(m.focus)) <= m.sub {
			m.sub = 0
		}
	}
	m.follow = true
}

// key handles a key press.
func (m *model) key(msg tea.KeyPressMsg) tea.Cmd {
	k := msg.String()
	m.follow = true
	if m.confirm {
		switch k {
		case "y", "Y", "enter", "ctrl+c":
			return m.exit()
		}
		m.confirm = false
		return nil
	}
	if k == "ctrl+c" {
		return m.quit()
	}
	if m.ask {
		switch k {
		case "enter", "y", "Y":
			m.ask = false
			return m.startDownload()
		case "esc", "n", "N", "q":
			m.ask = false
		}
		return nil
	}
	if m.help {
		m.help = false
		return m.refocus()
	}
	if !m.tools.YTDLP || m.set.open {
		return m.setupKey(k)
	}
	switch k {
	case "esc":
		if m.focus == secMeta && m.metaEdit > 0 {
			break // leaves the chapter's text
		}
		m.flash = ""
		if m.probing {
			m.cancelProbe()
			return nil
		}
		if m.focus == secJobs {
			return m.setFocus(m.back)
		}
		// Back to the link, to paste another.
		return m.setFocus(secLink)
	case "tab":
		if m.focus == secMeta {
			break // the section steps through its own stops
		}
		return m.moveFocus(1)
	case "shift+tab":
		if m.focus == secMeta {
			break
		}
		return m.moveFocus(-1)
	}
	if m.focus == secMeta {
		if cmd, ok := m.metaKey(msg, k); ok {
			return cmd
		}
	}
	if m.isText(m.focus) {
		return m.textKey(msg, k)
	}
	switch k {
	case "q":
		return m.quit()
	case "?":
		m.help = true
		return m.refocus()
	case "d":
		return m.toggleDrawer()
	case "i":
		if m.tools.FFmpeg {
			m.flash = "ffmpeg is installed."
			return nil
		}
		m.set.open = true
		m.refreshHints()
		return m.refocus()
	case "enter":
		return m.download()
	}
	switch m.focus {
	case secMeta:
		return nil
	case secDownload:
		if k == "space" {
			return m.download()
		}
		if k == "up" || k == "k" {
			return m.moveFocus(-1)
		}
		if k == "down" || k == "j" {
			return m.moveFocus(1)
		}
	case secJobs:
		m.jobKey(k)
	default:
		return m.chipKey(k)
	}
	return nil
}

// textKey handles a key in a text field.
func (m *model) textKey(msg tea.KeyPressMsg, k string) tea.Cmd {
	switch k {
	case "enter":
		if m.focus == secLink {
			return m.fetch()
		}
		return m.download()
	case "up":
		return m.moveFocus(-1)
	case "down":
		return m.moveFocus(1)
	}
	in := m.active()
	var cmd tea.Cmd
	*in, cmd = in.Update(msg)
	m.formChanged(m.focus)
	return cmd
}

// chipKey handles a key in a section of choices.
func (m *model) chipKey(k string) tea.Cmd {
	rows := m.rows(m.focus)
	if len(rows) == 0 {
		return nil
	}
	switch k {
	case "left", "h":
		m.choose(m.cursor - 1)
	case "right", "l":
		m.choose(m.cursor + 1)
	case "home":
		m.choose(0)
	case "end":
		m.choose(len(rows[min(m.sub, len(rows)-1)].chips) - 1)
	case "up", "k":
		if m.sub > 0 {
			m.sub--
			m.syncCursor()
			return nil
		}
		return m.moveFocus(-1)
	case "down", "j":
		if m.sub < len(rows)-1 {
			m.sub++
			m.syncCursor()
			return nil
		}
		return m.moveFocus(1)
	case "space":
		m.choose(m.cursor)
	}
	return nil
}

// jobKey handles a key in the downloads list.
func (m *model) jobKey(k string) {
	switch k {
	case "up", "k":
		m.moveSel(-1)
	case "down", "j":
		m.moveSel(1)
	case "x", "c", "delete", "backspace":
		if j := m.selected(); j != nil {
			m.cancelJob(j)
		}
	}
}

// toggleDrawer takes the keyboard to the downloads, or back from them.
func (m *model) toggleDrawer() tea.Cmd {
	if m.focus == secJobs {
		return m.setFocus(m.back)
	}
	if len(m.jobs) == 0 {
		m.flash = "No downloads yet."
		return nil
	}
	m.back = m.focus
	return m.setFocus(secJobs)
}

// click handles a mouse click on the body.
func (m *model) click(ms tea.Mouse) tea.Cmd {
	if ms.Button != tea.MouseLeft || m.confirm {
		return nil
	}
	x, y := ms.X, ms.Y-m.bodyTop+m.scroll
	if ms.Y < m.bodyTop || ms.Y >= m.bodyTop+m.bodyH {
		return nil
	}
	if m.drawerOpen() || m.drawerX > 0 && x >= m.drawerX {
		for i := len(m.dhits) - 1; i >= 0; i-- {
			h := m.dhits[i]
			if x >= h.x0 && x < h.x1 && ms.Y-m.bodyTop >= h.y0 && ms.Y-m.bodyTop < h.y1 {
				return h.act()
			}
		}
		return nil
	}
	for i := len(m.hits) - 1; i >= 0; i-- {
		h := m.hits[i]
		if x >= h.x0 && x < h.x1 && y >= h.y0 && y < h.y1 {
			return h.act()
		}
	}
	return nil
}

func (m *model) scrollBy(n int) {
	m.scroll += n
	m.follow = false
}

// hit is a part of the body that reacts to a click; the later of several
// that overlap wins.
type hit struct {
	x0, y0, x1, y1 int // cells of the body, x1 and y1 not included
	act            func() tea.Cmd
}

// clickChip chooses chip i of row r of the focused section.
func (m *model) clickChip(s section, r, i int) tea.Cmd {
	cmd := m.setFocus(s)
	m.sub = r
	m.choose(i)
	return cmd
}

// helpText is the help screen.
func helpText() []string {
	return strings.Split(strings.TrimSpace(`
Tab / Shift+Tab    next / previous section
← →  (h l)         choose in a row of options
↑ ↓  (k j)         next row, or the section above / below
Enter              fetch the link; anywhere else, download
                   (in a chapter row: edit it)
Esc                cancel a fetch; anywhere else, back to the link
d                  show the downloads, or go back from them
x                  in the downloads: cancel one, or remove a finished one
Space              in Metadata: switch writing on or off, or the cover
a  x  r            on a chapter row: add one, remove it, reset to the video's
Esc                leave a chapter's text (Tab goes from start to title)
i                  how to install ffmpeg
?                  this help
q  or  Ctrl+C      quit (it asks first while downloads run)

Mouse: click a section or an option; scroll with the wheel.
Options that need ffmpeg are dimmed; move onto one to see why.`), "\n")
}
