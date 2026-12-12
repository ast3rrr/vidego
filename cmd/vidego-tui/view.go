package main

import (
	"fmt"
	"image"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/ast3rrr/vidego/internal/media"
)

const (
	gutter    = 4 // the focus bar and the indent of a section's body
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
	if !m.ask {
		if img, ok := m.placeImage(m.spot); ok {
			v.Images = []tea.Image{img}
		}
		v.Images = append(v.Images, m.dimgs...)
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
	m.fw, m.drawerX = m.w, 0
	if m.drawerWide() {
		m.fw = m.w - m.drawerW()
		m.drawerX = m.fw + 1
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
	body := make([]string, m.bodyH)
	copy(body, c.lines[m.scroll:min(m.scroll+m.bodyH, len(c.lines))])

	// The drawer: beside the form, or over it.
	m.dhits, m.dimgs = nil, nil
	busy := m.help || !m.tools.YTDLP || m.set.open
	switch {
	case busy:
	case m.drawerOpen():
		d := m.drawer(m.w, m.bodyH)
		body, m.dhits = d.lines, d.hits
		m.spot = imgSpot{}
		m.dimgs = m.placeDrawer(d.imgs, 0)
	case m.drawerX > 0:
		d := m.drawer(m.w-m.drawerX, m.bodyH)
		sep := lipgloss.NewStyle().Foreground(m.pal.line).Render("│")
		for i := range body {
			body[i] = pad(ansi.Truncate(body[i], m.fw, ""), m.fw) + sep + d.lines[i]
		}
		for _, h := range d.hits {
			h.x0, h.x1 = h.x0+m.drawerX, h.x1+m.drawerX
			m.dhits = append(m.dhits, h)
		}
		m.dimgs = m.placeDrawer(d.imgs, m.drawerX)
	}

	out := make([]string, 0, m.h)
	out = append(out, head...)
	out = append(out, body...)
	out = append(out, foot...)
	for i, l := range out {
		if ansi.StringWidth(l) > m.w {
			out[i] = ansi.Truncate(l, m.w, "")
		}
	}
	if m.ask {
		m.overlay(out, m.askBox())
	}
	return strings.Join(out, "\n")
}

// placeDrawer moves the drawer's pictures to the screen: x is the drawer's
// first column.
func (m *model) placeDrawer(imgs []tea.Image, x int) []tea.Image {
	for i := range imgs {
		im := &imgs[i]
		im.X += x
		im.Y += m.bodyTop
		c := im.Clip.Add(image.Pt(x, m.bodyTop))
		im.Clip = &c
	}
	return imgs
}

// askBox is the question asked before downloading again what was done with
// the very same options in this run.
func (m *model) askBox() []string {
	p := m.pal
	w := min(m.w-4, 60)
	inner := w - 4
	var lines []string
	lines = append(lines, p.title().Render("Download again?"), "")
	for _, l := range wrap(m.askMsg, inner) {
		lines = append(lines, p.dimmed().Render(l))
	}
	lines = append(lines, "", m.legendLine([]legend{{"⏎", "download again"}, {"esc", "cancel"}}, inner))
	border := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(p.accent).Padding(0, 1).Width(w)
	return strings.Split(border.Render(strings.Join(lines, "\n")), "\n")
}

// overlay draws box in the middle of the screen's lines.
func (m *model) overlay(out, box []string) {
	bw := 0
	for _, l := range box {
		bw = max(bw, ansi.StringWidth(l))
	}
	x := max((m.w-bw)/2, 0)
	y := max((len(out)-len(box))/2, 0)
	for i, l := range box {
		if y+i >= len(out) {
			break
		}
		under := pad(out[y+i], m.w)
		out[y+i] = ansi.Truncate(under, x, "") + l + ansi.Cut(under, x+bw, m.w)
	}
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

// header is the title and the tools, a rule under them, and a note when a
// newer release is out.
func (m *model) header() []string {
	p := m.pal
	ver := m.opts.Version
	if _, ok := parseVersion(ver); ok {
		ver = "v" + strings.TrimPrefix(ver, "v")
	}
	left := " " + p.brand().Render("▼ Vidego") + " " + p.faint().Render(ver)
	var parts []string
	if m.tools.YTDLP {
		y := "yt-dlp"
		if m.tools.YTDLPVersion != "" {
			y += " " + m.tools.YTDLPVersion
		}
		parts = append(parts, p.ok().Render("✓ ")+p.dimmed().Render(y))
	} else {
		parts = append(parts, p.caution().Render("✗ yt-dlp not found"))
	}
	if m.tools.FFmpeg {
		parts = append(parts, p.ok().Render("✓ ")+p.dimmed().Render("ffmpeg"))
	} else {
		hint := ""
		if m.tools.YTDLP {
			hint = p.faint().Render("  i install")
		}
		parts = append(parts, p.caution().Render("✗ ffmpeg not found")+hint)
	}
	right := strings.Join(parts, "   ") + " "
	room := m.w - ansi.StringWidth(left) - ansi.StringWidth(right)
	if room < 1 { // too narrow for both: drop the tools
		right = ""
		room = 0
	}
	lines := []string{left + strings.Repeat(" ", max(room, 0)) + right}
	if m.newVersion != "" {
		lines = append(lines, " "+p.brand().Render(displayVersion(m.newVersion))+p.dimmed().Render(" is out. Run ")+
			p.text().Render("vidego-tui update")+p.dimmed().Render(" to get it."))
	}
	return append(lines, m.rule())
}

// rule is a thin line across the screen.
func (m *model) rule() string {
	return lipgloss.NewStyle().Foreground(m.pal.line).Render(strings.Repeat("─", max(m.w, 0)))
}

// legend is a key and what it does, for the footer.
type legend struct{ key, does string }

// footer is a rule, a reason or a question when there is one, and the keys
// that work where the keyboard is.
func (m *model) footer() []string {
	p := m.pal
	lines := []string{m.rule()}
	switch {
	case m.confirm:
		lines = append(lines, " "+fit(p.caution().Render(fmt.Sprintf("%d download(s) still running. Quit and cancel them?", m.running())), m.w-2))
	case m.flash != "":
		lines = append(lines, " "+fit(p.caution().Render(m.flash), m.w-2))
	}
	if len(m.jobs) > 0 && !m.drawerWide() && !m.drawerOpen() && m.tools.YTDLP && !m.set.open && !m.help {
		lines = append(lines, m.jobsLine())
	}
	var keys []legend
	switch {
	case m.ask:
		keys = []legend{{"⏎", "download again"}, {"esc", "cancel"}}
	case m.confirm:
		keys = []legend{{"y", "quit"}, {"n", "stay"}}
	case m.help:
		keys = []legend{{"any key", "close the help"}}
	case m.set.running:
		keys = []legend{{"esc", "cancel"}}
	case !m.tools.YTDLP:
		keys = []legend{{"←→", "choose"}, {"⏎", "install"}, {"c", "copy command"}, {"r", "check again"}, {"q", "quit"}}
	case m.set.open:
		keys = []legend{{"←→", "choose"}, {"⏎", "install"}, {"c", "copy command"}, {"r", "check again"}, {"esc", "back"}}
	case m.focus == secLink:
		keys = []legend{{"⏎", "fetch"}}
		if m.p != nil {
			keys = append(keys, legend{"tab", "next"})
		}
		if m.probing {
			keys = append(keys, legend{"esc", "cancel"})
		}
		keys = append(keys, legend{"ctrl+c", "quit"})
	case m.focus == secJobs:
		keys = []legend{{"↑↓", "select"}, {"x", "cancel or remove"}, {"esc", "back"}, {"d", "close"}, {"?", "help"}, {"q", "quit"}}
	case m.focus == secMeta:
		keys = m.metaLegend()
	case m.focus == secName || m.focus == secFolder:
		keys = []legend{{"type", "edit"}, {"↑↓", "move"}, {"⏎", "download"}, {"esc", "to the link"}, {"ctrl+c", "quit"}}
	case m.focus == secDownload:
		keys = []legend{{"⏎", "download"}, {"↑↓", "move"}, {"esc", "to the link"}, {"?", "help"}, {"q", "quit"}}
	default:
		keys = []legend{{"←→", "choose"}, {"↑↓", "move"}, {"tab", "next section"}, {"⏎", "download"}, {"esc", "to the link"}, {"?", "help"}, {"q", "quit"}}
	}
	if m.drawerWide() && m.focus != secJobs && !m.confirm && !m.ask && !m.help && !m.isText(m.focus) {
		keys = append(keys[:min(len(keys), 3)], append([]legend{{"d", "downloads"}}, keys[min(len(keys), 3):]...)...)
	}
	return append(lines, " "+m.legendLine(keys, m.w-2))
}

// legendLine draws keys as caps with what they do, as many as fit in w.
func (m *model) legendLine(keys []legend, w int) string {
	p := m.pal
	cap := lipgloss.NewStyle().Foreground(p.fg).Background(p.chip).Bold(true)
	var b strings.Builder
	used := 0
	for i, k := range keys {
		part := cap.Render(" "+k.key+" ") + " " + p.faint().Render(k.does)
		pw := ansi.StringWidth(part)
		if i > 0 {
			pw += 3
		}
		if used+pw > w {
			break
		}
		if i > 0 {
			b.WriteString("   ")
		}
		b.WriteString(part)
		used += pw
	}
	return b.String()
}

func (m *model) helpBody(c *canvas) {
	c.add("", " "+m.pal.title().Render("Keys"), "")
	for _, l := range helpText() {
		c.add("  " + m.pal.dimmed().Render(l))
	}
}

// ---- the form

// heading is the title above a section, "" for none: the file name, the
// folder and the Download button stand under one "Save" title.
func heading(s section) string {
	return map[section]string{
		secLink: "Link", secMode: "Stream", secVideo: "Video quality", secAudio: "Audio quality",
		secContainer: "Container", secCodec: "Codecs", secMeta: "Metadata", secName: "Save", secJobs: "Downloads",
	}[s]
}

// inGroup reports whether s and the focus are parts of one titled group.
func (m *model) inGroup(s section) bool {
	save := func(x section) bool { return x == secName || x == secFolder || x == secDownload }
	return s == m.focus || save(s) && save(m.focus)
}

func (m *model) formBody(c *canvas) {
	cw := m.fw - gutter - 1
	for _, s := range m.sections() {
		if s == secJobs {
			continue // in the drawer
		}
		if s == secMode {
			m.previewBody(c)
		}
		on := s == m.focus
		bar := " "
		if on {
			bar = m.pal.brand().Render("▌")
		}
		y0 := c.add()
		if h := heading(s); h != "" {
			if s != secLink {
				c.add("")
				y0++
			}
			title := m.pal.title().Render(h)
			if m.inGroup(s) {
				title = m.pal.brand().Render(h)
			}
			c.add(bar + " " + title)
		}
		b := m.block(s, cw)
		for _, l := range b.lines {
			c.add(bar + strings.Repeat(" ", gutter-1) + l)
		}
		y1 := len(c.lines)
		m.secY[s] = [2]int{y0, y1}
		s := s
		c.hits = append(c.hits, hit{0, y0, m.fw, y1, func() tea.Cmd { return m.setFocus(s) }})
		top := y1 - len(b.lines)
		for _, h := range b.hits {
			h.x0, h.x1, h.y0, h.y1 = h.x0+gutter, h.x1+gutter, h.y0+top, h.y1+top
			c.hits = append(c.hits, h)
		}
	}
	if len(m.jobs) == 0 && m.p == nil && !m.probing {
		c.add("")
		for _, l := range wrap("Vidego saves YouTube videos and music. Paste a link, press Enter, choose the quality and format, and download. Press ? for the keys.", m.fw-4) {
			c.add("  " + m.pal.faint().Render(l))
		}
	}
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
	}
	return m.chipsBlock(s, cw)
}

// field draws a text field w cells wide; the cursor shows while focused,
// and a focused field is tinted.
func (m *model) field(in *textinput.Model, w int) string {
	in.SetWidth(max(w-2, 1))
	v := in.View()
	bg := m.pal.chip
	if in.Focused() {
		bg = m.pal.accentSoft
	}
	st := lipgloss.NewStyle().Background(bg)
	if d := w - 2 - ansi.StringWidth(v); d > 0 {
		v += st.Render(strings.Repeat(" ", d))
	}
	return st.Render(" ") + v + st.Render(" ")
}

func (m *model) button(label string, on bool, focused bool) string {
	p := m.pal
	switch {
	case !on:
		return lipgloss.NewStyle().Foreground(p.off).Background(p.chip).Render(" " + label + " ")
	case focused:
		return lipgloss.NewStyle().Foreground(p.onAccent).Background(p.accent).Bold(true).Render(" " + label + " ")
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

// saveLabel is the name of a field of the Save group, as wide as the widest.
func (m *model) saveLabel(s section, name string) string {
	st := m.pal.dimmed()
	if s == m.focus {
		st = m.pal.brand()
	}
	return st.Render(pad(name, 8))
}

func (m *model) nameBlock(cw int) block {
	ext := ""
	if m.p != nil {
		ext = m.p.ext
	}
	return block{lines: []string{m.saveLabel(secName, "Name") + m.field(&m.name, m.saveFieldW(cw)) + " " + m.pal.faint().Render(ext)}}
}

func (m *model) folderBlock(cw int) block {
	return block{lines: []string{m.saveLabel(secFolder, "Folder") + m.field(&m.dir, m.saveFieldW(cw))}}
}

// saveFieldW is the width of the name and folder fields: one width, with
// room after the name for its extension.
func (m *model) saveFieldW(cw int) int {
	ext := 4
	if m.p != nil {
		ext = max(ansi.StringWidth(m.p.ext), ext)
	}
	return max(cw-8-ext-1, 8)
}

func (m *model) downloadBlock(cw int) block {
	p := m.pal
	pk := m.p
	running, _ := m.dup()
	ready := pk.planErr == "" && !pk.needFF && !running
	btn := m.button("↓ Download", ready, m.focus == secDownload)
	text, style := pk.sizeText, p.dimmed()
	switch {
	case pk.planErr != "":
		text, style = pk.planErr, p.bad()
	case pk.needFF:
		text, style = pk.ffWhy, p.caution()
	case running:
		text, style = dupRunningMsg, p.faint()
	}
	bw := ansi.StringWidth(btn) + 8
	b := block{lines: []string{""}}
	for i, l := range wrap(text, max(cw-bw-2, 10)) {
		if i == 0 {
			b.lines = append(b.lines, strings.Repeat(" ", 8)+btn+"  "+style.Render(l))
		} else {
			b.lines = append(b.lines, strings.Repeat(" ", bw+2)+style.Render(l))
		}
	}
	if len(b.lines) == 1 {
		b.lines = append(b.lines, strings.Repeat(" ", 8)+btn)
	}
	b.hits = append(b.hits, hit{8, 1, bw, 2, func() tea.Cmd { return tea.Batch(m.setFocus(secDownload), m.download()) }})
	return b
}

// chipsBlock draws the rows of choices of a section, wrapping long rows.
// The chosen choice has a filled dot and bright text; under the keyboard
// it is a filled chip, so where the arrows act is plain to see.
func (m *model) chipsBlock(s section, cw int) block {
	p := m.pal
	rows := m.rows(s)
	var b block
	tw := 0
	for _, r := range rows {
		if r.title != "" {
			tw = max(tw, ansi.StringWidth(r.title)+2)
		}
	}
	for ri, r := range rows {
		live := s == m.focus && ri == m.sub
		title := p.faint()
		if live && len(rows) > 1 {
			title = p.brand()
		}
		x, first := tw, true
		line := title.Render(pad(r.title, tw))
		for ci, c := range r.chips {
			chosen := ci == r.sel
			dot := "○ "
			if chosen {
				dot = "● "
			}
			text := fit(" "+dot+c.label+" ", max(cw-tw, 6))
			w := ansi.StringWidth(text)
			if x+w > cw && !first {
				b.lines = append(b.lines, line)
				line, x = strings.Repeat(" ", tw), tw
			}
			line += p.choice(chosen, live && ci == m.cursor, c.off).Render(text) + " "
			b.hits = append(b.hits, hit{x, len(b.lines), x + w, len(b.lines) + 1, func() tea.Cmd { return m.clickChip(s, ri, ci) }})
			x += w + 1
			first = false
		}
		b.lines = append(b.lines, line)
	}
	if s == secVideo && m.p != nil && m.p.ownAud && m.p.f.mode == media.Muxed {
		b.lines = append(b.lines, p.faint().Render("The sound comes with this video."))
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
	room := m.fw - 2 - cols - 2
	if stacked {
		room = m.fw - 4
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
