package main

import (
	"fmt"
	"image"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/ast3rrr/vidego/internal/engine"
	"github.com/ast3rrr/vidego/internal/media"
)

// The downloads drawer: every download of this run, grouped as downloading,
// queued and finished, each a card with the video's picture, its title,
// the streams and what they become, and its progress. In a wide terminal it
// stands at the right of the form while there are downloads; in a narrow one
// a line above the keys sums them up and d opens the drawer over the form.

const (
	drawerFrom = 110 // terminals this wide keep the drawer beside the form
	cardThumbW = 12  // the picture of a card, in cells
	cardThumbH = 4
)

// drawerWide reports whether the drawer stands beside the form.
func (m *model) drawerWide() bool { return len(m.jobs) > 0 && m.w >= drawerFrom }

// drawerOpen reports whether the drawer takes the whole body (narrow).
func (m *model) drawerOpen() bool {
	return len(m.jobs) > 0 && !m.drawerWide() && m.focus == secJobs
}

// drawerW is the drawer's width beside the form, its border included.
func (m *model) drawerW() int { return min(max(m.w*2/5, 46), 64) }

// order is the downloads as the drawer lists them: downloading, then
// queued, then finished, newest first in each group.
func (m *model) order() []*job {
	var run, wait, done []*job
	for _, j := range m.jobs {
		switch j.phase {
		case engine.Downloading, engine.Processing:
			run = append(run, j)
		case engine.Queued:
			wait = append(wait, j)
		default:
			done = append(done, j)
		}
	}
	return append(append(run, wait...), done...)
}

// group is the name of the group a download is listed under.
func group(j *job) string {
	switch j.phase {
	case engine.Downloading, engine.Processing:
		return "Downloading"
	case engine.Queued:
		return "Queued"
	}
	return "Finished"
}

// selected is the download the keyboard is on: m.sel when it is still
// listed, else the first.
func (m *model) selected() *job {
	for _, j := range m.jobs {
		if j == m.sel {
			return j
		}
	}
	if len(m.jobs) == 0 {
		return nil
	}
	m.sel = m.order()[0]
	return m.sel
}

// moveSel moves the keyboard d downloads down the list.
func (m *model) moveSel(d int) {
	o := m.order()
	cur := m.selected()
	for i, j := range o {
		if j == cur {
			m.sel = o[min(max(i+d, 0), len(o)-1)]
			return
		}
	}
}

// counts sums the downloads up: "1 downloading · 1 queued · 2 finished".
func (m *model) counts() string {
	n := map[string]int{}
	for _, j := range m.jobs {
		n[group(j)]++
	}
	var parts []string
	for _, g := range []string{"Downloading", "Queued", "Finished"} {
		if n[g] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n[g], strings.ToLower(g)))
		}
	}
	return strings.Join(parts, " · ")
}

// jobsLine is the line that stands for the drawer in a narrow terminal: the
// download in progress, or what there is, and the key that opens it.
func (m *model) jobsLine() string {
	p := m.pal
	var lead string
	for _, j := range m.order() {
		if j.phase == engine.Downloading || j.phase == engine.Processing {
			pct := ""
			if j.frac >= 0 {
				pct = fmt.Sprintf(" %d%%", int(j.frac*100+0.5))
			}
			lead = p.brand().Render("↓ ") + p.text().Render(j.title) + p.dimmed().Render(pct)
			if j.speed > 0 && j.phase == engine.Downloading {
				lead += p.faint().Render(" · " + speedText(j.speed))
			}
			break
		}
	}
	if lead == "" {
		lead = p.brand().Render("↓ ") + p.dimmed().Render(m.counts())
	}
	key := m.legendLine([]legend{{"d", "downloads"}}, 20)
	room := m.w - 2 - ansi.StringWidth(key) - 2
	return " " + pad(fit(lead, room), room) + "  " + key
}

// speedText is "3.4 MB/s".
func speedText(bps float64) string { return media.HumanSize(int64(bps)) + "/s" }

// drawerPart is what the drawer laid out: its lines, its pictures and what
// reacts to clicks, at x and y counted from its own top left cell.
type drawerPart struct {
	lines []string
	imgs  []tea.Image
	hits  []hit
}

// drawer draws the drawer w cells wide and h high.
func (m *model) drawer(w, h int) drawerPart {
	p := m.pal
	var d drawerPart
	inner := w - 2
	add := func(s string) { d.lines = append(d.lines, " "+pad(fit(s, inner), inner)+" ") }

	title := p.title().Render("Downloads")
	if m.focus == secJobs {
		title = p.brand().Render("Downloads")
	}
	sum := p.faint().Render(m.counts())
	add(title + strings.Repeat(" ", max(inner-ansi.StringWidth(title)-ansi.StringWidth(sum), 1)) + sum)

	// The cards, then the window of them that fits, keeping the selected
	// one in view.
	type card struct {
		j      *job
		y0, y1 int // its lines, from the first card's
		thumb  int // the line of its picture
	}
	var body []string
	var cards []card
	last := ""
	sel := m.selected()
	for _, j := range m.order() {
		if g := group(j); g != last {
			if last != "" {
				body = append(body, "")
			}
			body = append(body, p.faint().Render(strings.ToUpper(g)))
			last = g
		}
		c := card{j: j, y0: len(body)}
		lines := m.cardLines(j, inner-1)
		bar := " "
		if j == sel && m.focus == secJobs {
			bar = p.brand().Render("▌")
		}
		c.thumb = len(body)
		for _, l := range lines {
			body = append(body, bar+l)
		}
		body = append(body, "")
		c.y1 = len(body)
		cards = append(cards, c)
	}

	room := h - 2 // the title and the blank line under it
	add("")
	off := 0
	for _, c := range cards {
		if c.j == sel {
			if c.y1 > room {
				off = c.y1 - room
			}
			if c.y0 < off {
				off = c.y0
			}
		}
	}
	off = min(off, max(len(body)-room, 0))
	top := len(d.lines)
	for i := off; i < min(off+room, len(body)); i++ {
		add(body[i])
	}
	for len(d.lines) < h {
		add("")
	}

	// Pictures and clicks of the cards in view.
	clip := image.Rect(0, top, w, h)
	for _, c := range cards {
		y := top + c.thumb - off
		j := c.j
		d.hits = append(d.hits, hit{0, top + c.y0 - off, w, top + c.y1 - off, func() tea.Cmd {
			m.sel = j
			return m.setFocus(secJobs)
		}})
		if j.img == nil || m.pic.mode == imagesNone || y+cardThumbH <= top || y >= h {
			continue
		}
		cl := clip
		d.imgs = append(d.imgs, tea.Image{Image: j.img, Key: fmt.Sprintf("job-%d", j.id),
			X: 2, Y: y, Width: cardThumbW, Height: cardThumbH, Fit: tea.FitContain, Clip: &cl})
	}
	return d
}

// cardLines draws a download w cells wide: its picture's box with the title
// and the streams beside it, then its progress or how it ended.
func (m *model) cardLines(j *job, w int) []string {
	p := m.pal
	tw := max(w-cardThumbW-2, 8)
	var right []string
	for i, l := range wrap(j.title, tw) {
		if i == 2 {
			right[1] = fit(right[1], tw-1) + "…"
			break
		}
		right = append(right, p.title().Render(l))
	}
	right = append(right, p.dimmed().Render(fit(j.what, tw)), p.faint().Render(fit(j.into, tw)))
	box := lipgloss.NewStyle().Background(p.chip)
	var lines []string
	for i := 0; i < max(cardThumbH, len(right)); i++ {
		left := strings.Repeat(" ", cardThumbW)
		if i < cardThumbH && (j.img == nil || m.pic.mode == imagesNone) {
			left = box.Render(left)
		}
		r := ""
		if i < len(right) {
			r = right[i]
		}
		lines = append(lines, left+"  "+r)
	}

	switch j.phase {
	case engine.Downloading, engine.Processing:
		pct := "  …"
		if j.frac >= 0 {
			pct = fmt.Sprintf("%3d%%", int(j.frac*100+0.5))
		}
		lines = append(lines, m.bar(max(w-5, 4), j.frac)+" "+p.text().Render(pct))
		lines = append(lines, p.dimmed().Render(fit(j.detail, w)))
	case engine.Queued:
		lines = append(lines, p.faint().Render(fit(j.detail, w)))
	default:
		word := p.faint()
		mark := "– "
		switch j.phase {
		case engine.Done:
			word, mark = p.ok(), "✓ "
		case engine.Failed:
			word, mark = p.bad(), "✗ "
		}
		s := word.Render(mark + j.word)
		if j.phase == engine.Done && j.detail != "" {
			s += p.dimmed().Render(" · " + j.detail)
		}
		lines = append(lines, s)
		switch j.phase {
		case engine.Done:
			if j.first != "" {
				lines = append(lines, p.faint().Render(fit(tilde(j.first), w)))
			}
		case engine.Failed:
			for k, l := range wrap(j.detail, w) {
				if k == 2 {
					break
				}
				lines = append(lines, p.dimmed().Render(l))
			}
		}
	}
	return lines
}
