package main

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/ast3rrr/vidego/internal/engine"
	"github.com/ast3rrr/vidego/internal/media"
)

const (
	gutter    = 12 // the focus bar and the section's name
	minWidth  = 44
	minHeight = 12
)

var spinner = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// canvas collects the body's lines and what reacts to clicks.
type canvas struct {
	lines []string
	hits  []hit
	img   imgSpot
}

// imgSpot is the box the picture covers: x, y in cells from the body's
// first line, w×h cells. w is 0 when there is no picture.
type imgSpot struct{ x, y, w, h int }

// add appends lines and returns the index of the first.
func (c *canvas) add(lines ...string) int {
	i := len(c.lines)
	c.lines = append(c.lines, lines...)
	return i
}

// block is lines of one section, with hits whose x counts from the start of
// the lines and y from the first one.
type block struct {
	lines []string
	hits  []hit
}

// View draws the screen. It also records what it laid out, for the mouse.
func (m *model) View() tea.View {
	v := tea.NewView(m.render())
	if img, ok := m.placeImage(m.spot); ok {
		v.Images = []tea.Image{img}
	}
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.WindowTitle = "Vidego"
	return v
}

func (m *model) render() string {
	if m.w < minWidth || m.h < minHeight {
		return m.pal.dimmed().Render("Make the window a little bigger.")
	}
	head := m.header()
	foot := m.footer()
	var c canvas
	m.secY = map[section][2]int{}
	switch {
	case m.help:
		m.helpBody(&c)
	case !m.tools.YTDLP || m.set.open:
		m.setupBody(&c)
	default:
		m.formBody(&c)
	}
	m.bodyTop, m.bodyH = len(head), max(m.h-len(head)-len(foot), 1)
	m.hits = c.hits
	m.spot = c.img

	// Scroll to keep the focused section in view, unless the wheel moved it.
	maxScroll := max(len(c.lines)-m.bodyH, 0)
	if y, ok := m.secY[m.focus]; ok && m.follow {
		if y[1]-m.scroll > m.bodyH {
			m.scroll = y[1] - m.bodyH
		}
		if y[0] < m.scroll {
			m.scroll = y[0]
		}
		if y[1]-y[0] > m.bodyH {
			m.scroll = y[0]
		}
	}
	m.scroll = min(max(m.scroll, 0), maxScroll)
	body := c.lines[m.scroll:min(m.scroll+m.bodyH, len(c.lines))]

	out := make([]string, 0, m.h)
	out = append(out, head...)
	out = append(out, body...)
	for len(out) < m.h-len(foot) {
		out = append(out, "")
	}
	out = append(out, foot...)
	for i, l := range out {
		if ansi.StringWidth(l) > m.w {
			out[i] = ansi.Truncate(l, m.w, "")
		}
	}
	return strings.Join(out, "\n")
}

// fit cuts s to w cells.
func fit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	return ansi.Truncate(s, w, "…")
}

// wrap breaks text into lines of at most w cells.
func wrap(s string, w int) []string {
	if w < 1 {
		return nil
	}
	return strings.Split(ansi.Wrap(s, w, ""), "\n")
}

func pad(s string, w int) string {
	if d := w - ansi.StringWidth(s); d > 0 {
		return s + strings.Repeat(" ", d)
	}
	return s
}

// header is the title, the tools, and a note when a newer release is out.
func (m *model) header() []string {
	p := m.pal
	ver := m.opts.Version
	if _, ok := parseVersion(ver); ok {
		ver = "v" + strings.TrimPrefix(ver, "v")
	}
	left := " " + p.brand().Render("Vidego") + " " + p.faint().Render(ver)
	var parts []string
	if m.tools.YTDLP {
		y := "yt-dlp"
		if m.tools.YTDLPVersion != "" {
			y += " " + m.tools.YTDLPVersion
		}
		parts = append(parts, p.dimmed().Render(y))
	} else {
		parts = append(parts, p.caution().Render("yt-dlp not found"))
	}
	hintKey := ""
	if m.tools.YTDLP {
		hintKey = " (i)"
	}
	if m.tools.FFmpeg {
		parts = append(parts, p.dimmed().Render("ffmpeg"))
	} else {
		parts = append(parts, p.caution().Render("ffmpeg not found"+hintKey))
	}
	right := strings.Join(parts, p.faint().Render(" · ")) + " "
	room := m.w - ansi.StringWidth(left) - ansi.StringWidth(right)
	if room < 1 { // too narrow for both: drop the versions
		right = ""
		room = 0
	}
	lines := []string{left + strings.Repeat(" ", max(room, 0)) + right}
	if m.newVersion != "" {
		lines = append(lines, " "+p.brand().Render(displayVersion(m.newVersion))+p.dimmed().Render(" available. Run ")+
			p.text().Render("vidego-tui update")+p.dimmed().Render("."))
	}
	return lines
}

// footer is a reason or a question, and the keys.
func (m *model) footer() []string {
	p := m.pal
	var note string
	switch {
	case m.confirm:
		note = p.caution().Render(fmt.Sprintf("%d download(s) still running. Quit and cancel them? (y/n)", m.running()))
	case m.flash != "":
		note = p.caution().Render(m.flash)
	}
	var keys string
	switch {
	case m.confirm:
		keys = "y quit · n stay"
	case m.help:
		keys = "any key closes the help"
	case m.set.running:
		keys = "Esc cancel"
	case !m.tools.YTDLP:
		keys = "←/→ choose · Enter install · c copy command · r check again · q quit"
	case m.set.open:
		keys = "←/→ choose · Enter install · c copy command · r check again · Esc back"
	case m.focus == secLink:
		keys = "Enter fetch · Tab next · Esc cancel fetch · ? help · Ctrl+C quit"
	case m.focus == secJobs:
		keys = "↑/↓ select · x cancel/remove · Tab next · ? help · q quit"
	case m.focus == secMeta:
		keys = m.metaFooter()
	case m.focus == secName || m.focus == secFolder:
		keys = "Enter download · Tab next · Shift+Tab back · Ctrl+C quit"
	case m.focus == secDownload:
		keys = "Enter download · Shift+Tab back · ? help · q quit"
	default:
		keys = "←/→ choose · ↑/↓ row · Tab next · Enter download · ? help · q quit"
	}
	return []string{" " + fit(note, m.w-2), " " + fit(p.faint().Render(keys), m.w-2)}
}

func (m *model) helpBody(c *canvas) {
	c.add("", " "+m.pal.title().Render("Keys"), "")
	for _, l := range helpText() {
		c.add("  " + m.pal.dimmed().Render(l))
	}
}

// ---- the form

func (m *model) formBody(c *canvas) {
	cw := m.w - gutter - 1
	for _, s := range m.sections() {
		if s == secMode {
			m.previewBody(c)
		}
		if s == secJobs {
			c.add("")
		}
		b := m.block(s, cw)
		y0 := c.add()
		bar := m.pal.faint().Render(" ")
		if s == m.focus {
			bar = m.pal.brand().Render("▌")
		}
		label := m.label(s)
		for i, l := range b.lines {
			lab := strings.Repeat(" ", gutter-1)
			if i == 0 {
				lab = pad(label, gutter-1)
			}
			c.add(bar + lab + l)
		}
		y1 := len(c.lines)
		m.secY[s] = [2]int{y0, y1}
		s := s
		c.hits = append(c.hits, hit{0, y0, m.w, y1, func() tea.Cmd { return m.setFocus(s) }})
		for _, h := range b.hits {
			h.x0, h.x1, h.y0, h.y1 = h.x0+gutter, h.x1+gutter, h.y0+y0, h.y1+y0
			c.hits = append(c.hits, h)
		}
	}
	if len(m.jobs) == 0 && m.p == nil && !m.probing {
		c.add("")
		for _, l := range wrap("Vidego saves YouTube videos and music. Paste a link, press Enter, choose the quality and format, and download. Press ? for the keys.", m.w-4) {
			c.add("  " + m.pal.faint().Render(l))
		}
	}
}

func (m *model) label(s section) string {
	name := map[section]string{
		secLink: "Link", secMode: "Mode", secVideo: "Video", secAudio: "Audio", secContainer: "Container",
		secCodec: "Codecs", secMeta: "Metadata", secName: "File name", secFolder: "Folder", secJobs: "Downloads",
	}[s]
	if s == m.focus {
		return m.pal.brand().Render(name)
	}
	return m.pal.dimmed().Render(name)
}

func (m *model) block(s section, cw int) block {
	switch s {
	case secLink:
		return m.linkBlock(cw)
	case secMeta:
		return m.metaBlock(cw)
	case secName:
		return m.nameBlock(cw)
	case secFolder:
		return m.folderBlock(cw)
	case secDownload:
		return m.downloadBlock(cw)
	case secJobs:
		return m.jobsBlock(cw)
	}
	return m.chipsBlock(s, cw)
}

// field draws a text field w cells wide; the cursor shows while focused.
func (m *model) field(in *textinput.Model, w int) string {
	in.SetWidth(max(w-2, 1))
	v := in.View()
	st := lipgloss.NewStyle().Background(m.pal.chip)
	if d := w - 2 - ansi.StringWidth(v); d > 0 {
		v += st.Render(strings.Repeat(" ", d))
	}
	return st.Render(" ") + v + st.Render(" ")
}

func (m *model) button(label string, on bool, focused bool) string {
	p := m.pal
	switch {
	case !on:
		return p.chipStyle(false, false, true).Render(" " + label + " ")
	case focused:
		return p.chipStyle(true, false, false).Render(" " + label + " ")
	}
	return lipgloss.NewStyle().Foreground(p.accent).Background(p.chip).Bold(true).Render(" " + label + " ")
}

func (m *model) linkBlock(cw int) block {
	p := m.pal
	btn := m.button("Fetch ⏎", m.url.Value() != "", false)
	bw := ansi.StringWidth(btn)
	b := block{lines: []string{m.field(&m.url, cw-bw-1) + " " + btn}}
	b.hits = append(b.hits, hit{cw - bw, 0, cw, 1, func() tea.Cmd { return tea.Batch(m.setFocus(secLink), m.fetch()) }})
	switch {
	case m.probing:
		b.lines = append(b.lines, p.dimmed().Render(spinner[m.frame%len(spinner)]+" Loading…")+p.faint().Render("  Esc cancels"))
	case m.fetchErr != "":
		for _, l := range wrap(m.fetchErr, cw) {
			b.lines = append(b.lines, p.bad().Render(l))
		}
	}
	return b
}

func (m *model) nameBlock(cw int) block {
	ext := ""
	if m.p != nil {
		ext = m.p.ext
	}
	e := m.pal.faint().Render(ext)
	w := cw - ansi.StringWidth(ext) - 1
	if ext == "" {
		w = cw
	}
	return block{lines: []string{m.field(&m.name, w) + " " + e}}
}

func (m *model) folderBlock(cw int) block {
	return block{lines: []string{m.field(&m.dir, cw)}}
}

func (m *model) downloadBlock(cw int) block {
	p := m.pal
	pk := m.p
	ready := pk.planErr == "" && !pk.needFF
	btn := m.button("↓ Download", ready, m.focus == secDownload)
	text, style := pk.sizeText, p.dimmed()
	switch {
	case pk.planErr != "":
		text, style = pk.planErr, p.bad()
	case pk.needFF:
		text, style = pk.ffWhy, p.caution()
	}
	bw := ansi.StringWidth(btn)
	b := block{}
	for i, l := range wrap(text, max(cw-bw-2, 10)) {
		if i == 0 {
			b.lines = append(b.lines, btn+"  "+style.Render(l))
		} else {
			b.lines = append(b.lines, strings.Repeat(" ", bw+2)+style.Render(l))
		}
	}
	if len(b.lines) == 0 {
		b.lines = []string{btn}
	}
	b.hits = append(b.hits, hit{0, 0, bw, 1, func() tea.Cmd { return tea.Batch(m.setFocus(secDownload), m.download()) }})
	return b
}

// chipsBlock draws the rows of choices of a section, wrapping long rows.
func (m *model) chipsBlock(s section, cw int) block {
	rows := m.rows(s)
	var b block
	tw := 0
	for _, r := range rows {
		if r.title != "" {
			tw = max(tw, ansi.StringWidth(r.title)+1)
		}
	}
	for ri, r := range rows {
		x, first := tw, true
		line := m.pal.faint().Render(pad(r.title, tw))
		for ci, c := range r.chips {
			focused := s == m.focus && ri == m.sub
			text := fit(" "+c.label+" ", max(cw-tw, 4))
			w := ansi.StringWidth(text)
			if x+w > cw && !first {
				b.lines = append(b.lines, line)
				line, x = strings.Repeat(" ", tw), tw
			}
			chosen := ci == r.sel
			style := m.pal.chipStyle(chosen, focused && ci == m.cursor, c.off)
			line += style.Render(text) + " "
			b.hits = append(b.hits, hit{x, len(b.lines), x + w, len(b.lines) + 1, func() tea.Cmd { return m.clickChip(s, ri, ci) }})
			x += w + 1
			first = false
		}
		b.lines = append(b.lines, line)
	}
	if s == secVideo && m.p != nil && m.p.ownAud && m.p.f.mode == media.Muxed {
		b.lines = append(b.lines, m.pal.faint().Render("The sound comes with this video."))
	}
	if len(b.lines) == 0 {
		b.lines = []string{""}
	}
	return b
}

// previewBody is the thumbnail with what is known of the video.
func (m *model) previewBody(c *canvas) {
	p := m.pal
	pk := m.p
	cols, rows, stacked := m.thumbBox()
	var pic []string
	if m.showing() {
		// The picture is drawn over these cells.
		pic = make([]string, rows)
		for i := range pic {
			pic[i] = strings.Repeat(" ", cols)
		}
	} else {
		word := "Loading…"
		if m.pic.img == nil && (m.pic.mode == imagesNone || pk.info.Thumbnail == "") {
			word = "No picture"
		}
		bg := lipgloss.NewStyle().Background(p.chip).Foreground(p.muted)
		pic = make([]string, rows)
		for i := range pic {
			pic[i] = bg.Render(strings.Repeat(" ", cols))
		}
		if m.pic.mode == imagesNone || pk.info.Thumbnail == "" || m.pic.img == nil {
			mid := rows / 2
			pic[mid] = bg.Render(pad(strings.Repeat(" ", max((cols-len(word))/2, 0))+word, cols))
		}
	}

	var info []string
	room := m.w - 2 - cols - 2
	if stacked {
		room = m.w - 4
	}
	for i, l := range wrap(pk.info.Title, max(room, 10)) {
		if i == 2 {
			info[1] = fit(info[1], max(room-1, 1)-1) + "…"
			break
		}
		info = append(info, p.title().Render(l))
	}
	if m.meta != "" {
		info = append(info, p.dimmed().Render(fit(m.meta, room)))
	}
	info = append(info, "")
	kv := func(k, v string) string {
		return p.faint().Render(pad(k, 11)) + p.text().Render(fit(v, max(room-11, 1)))
	}
	info = append(info, kv("Best video", pk.bestVideo), kv("Best audio", pk.bestAudio), kv("Size", pk.sizeText))
	if pk.outNames != "" {
		info = append(info, kv("Saves as", pk.outNames))
	}

	c.add("")
	if m.showing() {
		c.img = imgSpot{x: 2, y: len(c.lines), w: cols, h: rows}
	}
	if stacked {
		for _, l := range pic {
			c.add("  " + l)
		}
		for _, l := range info {
			c.add("  " + l)
		}
	} else {
		right := lipgloss.JoinVertical(lipgloss.Left, info...)
		rl := strings.Split(right, "\n")
		for i := 0; i < max(len(pic), len(rl)); i++ {
			left := strings.Repeat(" ", cols)
			if i < len(pic) {
				left = pic[i]
			}
			r := ""
			if i < len(rl) {
				r = rl[i]
			}
			c.add("  " + left + "  " + r)
		}
	}
	c.add("")
}

// ---- downloads

func (m *model) jobsBlock(cw int) block {
	p := m.pal
	var b block
	for i, j := range m.jobs {
		y := len(b.lines)
		mark := " "
		if i == m.jobSel && m.focus == secJobs {
			mark = p.brand().Render("›")
		}
		b.lines = append(b.lines, mark+p.text().Render(fit(j.names, cw-1)))
		var detail string
		switch j.phase {
		case engine.Downloading, engine.Processing:
			bw := min(max(cw/3, 8), 28)
			pct := "  …"
			if j.frac >= 0 {
				pct = fmt.Sprintf("%3d%%", int(j.frac*100+0.5))
			}
			detail = m.bar(bw, j.frac) + " " + p.dimmed().Render(pct+"  "+j.detail)
		case engine.Queued:
			detail = p.faint().Render(j.detail)
		default:
			style := p.faint()
			switch j.phase {
			case engine.Done:
				style = p.ok()
			case engine.Failed:
				style = p.bad()
			}
			detail = style.Render(j.word)
			if j.phase == engine.Done && j.detail != "" {
				detail += p.dimmed().Render(" · " + j.detail)
			}
			if j.phase == engine.Done && j.first != "" {
				detail += p.faint().Render(" · " + tilde(j.first))
			}
		}
		b.lines = append(b.lines, " "+fit(detail, cw-1))
		if j.phase == engine.Failed {
			for k, l := range wrap(j.detail, cw-1) {
				if k == 3 {
					break
				}
				b.lines = append(b.lines, " "+p.dimmed().Render(l))
			}
		}
		i := i
		b.hits = append(b.hits, hit{0, y, cw, len(b.lines), func() tea.Cmd { m.jobSel = i; return m.setFocus(secJobs) }})
	}
	return b
}

// bar is a progress bar w cells wide; frac below 0 is a block that moves.
func (m *model) bar(w int, frac float64) string {
	p := m.pal
	fill := lipgloss.NewStyle().Foreground(p.accent)
	rest := lipgloss.NewStyle().Foreground(p.line)
	if frac < 0 {
		pos := m.frame % max(w-3, 1)
		return rest.Render(strings.Repeat("━", pos)) + fill.Render("━━━") + rest.Render(strings.Repeat("━", max(w-pos-3, 0)))
	}
	n := min(int(frac*float64(w)+0.5), w)
	return fill.Render(strings.Repeat("━", n)) + rest.Render(strings.Repeat("━", w-n))
}

// ---- setup

func (m *model) setupBody(c *canvas) {
	p := m.pal
	s := &m.set
	w := min(m.w-4, 76)
	text := func(st lipgloss.Style, str string) {
		for _, l := range wrap(str, w) {
			c.add("  " + st.Render(l))
		}
	}
	c.add("")
	if !m.tools.YTDLP {
		c.add("  " + p.title().Render("Almost ready"))
		text(p.dimmed(), "Vidego uses yt-dlp to read YouTube. Install it with your package manager, or let Vidego install it.")
	} else {
		c.add("  " + p.title().Render("Install ffmpeg"))
		text(p.dimmed(), "ffmpeg is optional. It lets Vidego combine video and audio for higher qualities, and convert to MP3 and other formats.")
	}
	c.add("")
	if len(s.hints) > 0 {
		c.add("  " + p.text().Render("Install it yourself"))
		if len(s.hints) > 1 {
			line, x := "  ", 2
			for i, h := range s.hints {
				t := " " + h.Manager + " "
				line += p.chipStyle(i == s.sel, false, false).Render(t) + " "
				i := i
				c.hits = append(c.hits, hit{x, len(c.lines), x + ansi.StringWidth(t), len(c.lines) + 1, func() tea.Cmd { s.sel, s.copied = i, false; return nil }})
				x += ansi.StringWidth(t) + 1
			}
			c.add(line)
		}
		h := s.hints[min(s.sel, len(s.hints)-1)]
		c.add("")
		c.add("  " + p.faint().Render("$ ") + p.text().Render(fit(h.Command, w-2)))
		if h.Note != "" {
			text(p.faint(), h.Note)
		}
		if s.copied {
			c.add("  " + p.ok().Render("Copied."))
		}
		c.add("")
	}
	if !m.tools.YTDLP && !m.tools.FFmpeg && s.canYT && s.canFF && !s.running {
		box := "[ ]"
		if s.ffAlso {
			box = "[x]"
		}
		c.add("  " + p.dimmed().Render(box+" Also install ffmpeg, for combining and converting (f)"))
	} else if !m.tools.YTDLP && !m.tools.FFmpeg {
		text(p.faint(), "The command also installs ffmpeg. It is optional.")
	}
	c.add("")
	switch {
	case s.running:
		c.add("  " + p.dimmed().Render(fit(s.step, w)))
		c.add("  " + m.bar(min(w, 50), s.frac))
	default:
		if s.err != "" {
			text(p.bad(), s.err)
			c.add("")
		}
		label := "Install for me"
		if s.err != "" {
			label = "Try again"
		}
		line := "  "
		x := 2
		if m.canInstallHere() {
			b := m.button(label+" ⏎", true, true)
			line += b + "  "
			c.hits = append(c.hits, hit{x, len(c.lines), x + ansi.StringWidth(b), len(c.lines) + 1, func() tea.Cmd { return m.runInstall() }})
			x += ansi.StringWidth(b) + 2
		}
		b := m.button("I've installed it (r)", true, !m.canInstallHere())
		line += b
		c.hits = append(c.hits, hit{x, len(c.lines), x + ansi.StringWidth(b), len(c.lines) + 1, func() tea.Cmd { return m.setupKey("r") }})
		c.add(line)
		if !m.canInstallHere() && !m.tools.YTDLP {
			c.add("")
			text(p.faint(), "Installing for you is not available on this system. Use one of the commands above.")
		}
	}
}
