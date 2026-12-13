package main

import (
	"strconv"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/ast3rrr/vidego/internal/media"
)

// The Metadata section: a switch, and while it is on the tag fields the
// chosen containers keep, the cover switch, and the chapters. Every stop of
// it is an item: text fields are items of their own; a chapter is a row that
// takes the plain keys (a, x, r) and is edited after Enter, so that those
// keys never clash with typing.

type metaKind int

const (
	mkToggle   metaKind = iota // Write metadata
	mkTag                      // a tag field
	mkCover                    // Embed the thumbnail as cover art
	mkChapters                 // the Chapters heading
	mkChapter                  // one chapter row
)

type metaItem struct {
	kind  metaKind
	field media.Field // mkTag
	row   int         // mkChapter
}

// newField is a text field without a prompt.
func newField() textinput.Model {
	in := textinput.New()
	in.Prompt = ""
	return in
}

// metaItems lists the stops of the section as it is now.
func (m *model) metaItems() []metaItem {
	items := []metaItem{{kind: mkToggle}}
	p := m.p
	if p == nil || !p.MetaOn || !p.FFmpeg {
		return items
	}
	for _, f := range p.TagFields {
		items = append(items, metaItem{kind: mkTag, field: f})
	}
	if p.TagCover {
		items = append(items, metaItem{kind: mkCover})
	}
	if p.TagChapters {
		items = append(items, metaItem{kind: mkChapters})
		for i := range p.Chapters {
			items = append(items, metaItem{kind: mkChapter, row: i})
		}
	}
	return items
}

// clampMeta keeps the stop inside the list after the list shrank.
func (m *model) clampMeta() {
	if m.focus != secMeta {
		m.metaEdit = 0
		return
	}
	items := m.metaItems()
	m.sub = min(max(m.sub, 0), len(items)-1)
	if items[m.sub].kind != mkChapter || items[m.sub].row >= len(m.chIn) {
		m.metaEdit = 0
	}
}

func (m *model) metaCur() metaItem {
	items := m.metaItems()
	return items[min(max(m.sub, 0), len(items)-1)]
}

// metaInput is the text field being typed in, nil when there is none.
func (m *model) metaInput() *textinput.Model {
	it := m.metaCur()
	switch it.kind {
	case mkTag:
		return &m.tagIn[it.field]
	case mkChapter:
		if m.metaEdit > 0 && it.row < len(m.chIn) {
			return &m.chIn[it.row][m.metaEdit-1]
		}
	}
	return nil
}

// syncMetaInputs puts the form's tags and chapters into the fields; it runs
// on a load and when chapters come or go.
func (m *model) syncMetaInputs() {
	p := m.p
	if p == nil {
		return
	}
	for _, f := range media.Fields() {
		m.tagIn[f].SetValue(p.Tags.Get(f))
	}
	m.chIn = make([][2]textinput.Model, len(p.Chapters))
	for i, r := range p.Chapters {
		m.chIn[i] = [2]textinput.Model{newField(), newField()}
		m.chIn[i][0].SetValue(r.Start)
		m.chIn[i][1].SetValue(r.Title)
		m.chIn[i][0].Placeholder = "0:00"
		m.chIn[i][1].Placeholder = r.Placeholder
		m.chIn[i][0].SetStyles(m.inStyles)
		m.chIn[i][1].SetStyles(m.inStyles)
	}
}

// readMeta reads the fields into the form.
func (m *model) readMeta() {
	p := m.p
	for _, f := range media.Fields() {
		*p.Tags.Ptr(f) = m.tagIn[f].Value()
	}
	for i, r := range p.Chapters {
		if i < len(m.chIn) {
			r.Start, r.Title = m.chIn[i][0].Value(), m.chIn[i][1].Value()
		}
	}
}

// toggleMeta switches writing metadata; without ffmpeg it says why not.
func (m *model) toggleMeta() {
	p := m.p
	if !p.FFmpeg {
		m.flash = p.TagsTip()
		return
	}
	p.MetaOn = !p.MetaOn
	p.Revalidate()
	m.save()
	m.clampMeta()
}

func (m *model) toggleCover() {
	m.p.Tags.Cover = !m.p.Tags.Cover
	m.p.Revalidate()
}

// metaStep moves to the next (d = 1) or previous stop; past the ends it
// moves to the next section.
func (m *model) metaStep(d int) tea.Cmd {
	n := len(m.metaItems())
	m.metaEdit = 0
	if m.sub+d < 0 || m.sub+d >= n {
		return m.moveFocus(d)
	}
	m.sub += d
	return m.refocus()
}

// metaStops moves the stop to item index i.
func (m *model) metaStop(i int) tea.Cmd {
	m.focus, m.sub, m.metaEdit = secMeta, i, 0
	return m.refocus()
}

// chapterStop is the item index of chapter row i.
func (m *model) chapterStop(row int) int {
	for i, it := range m.metaItems() {
		if it.kind == mkChapter && it.row == row {
			return i
		}
	}
	return 0
}

// metaKey handles a key in the Metadata section; ok says it was taken.
func (m *model) metaKey(msg tea.KeyPressMsg, k string) (tea.Cmd, bool) {
	m.clampMeta()
	it := m.metaCur()
	if m.metaEdit > 0 { // typing in a chapter's start or title
		switch k {
		case "esc", "enter":
			m.metaEdit = 0
			return m.refocus(), true
		case "tab":
			if m.metaEdit == 1 {
				m.metaEdit = 2
				return m.refocus(), true
			}
			return m.metaStep(1), true
		case "shift+tab":
			if m.metaEdit == 2 {
				m.metaEdit = 1
				return m.refocus(), true
			}
			return m.metaStep(-1), true
		case "up":
			return m.metaStep(-1), true
		case "down":
			return m.metaStep(1), true
		}
		return nil, false
	}
	switch k {
	case "tab", "down":
		return m.metaStep(1), true
	case "shift+tab", "up":
		return m.metaStep(-1), true
	}
	switch it.kind {
	case mkTag:
		return nil, false // typing
	case mkToggle:
		switch k {
		case "space", "enter":
			m.toggleMeta()
			return m.refocus(), true
		}
	case mkCover:
		switch k {
		case "space", "enter":
			m.toggleCover()
			return nil, true
		}
	}
	switch k {
	case "j":
		return m.metaStep(1), true
	case "k":
		return m.metaStep(-1), true
	}
	if it.kind != mkChapters && it.kind != mkChapter {
		return nil, false
	}
	switch k {
	case "a":
		m.p.AddChapter()
		m.syncMetaInputs()
		return m.metaStop(m.chapterStop(len(m.p.Chapters) - 1)), true
	case "r":
		m.p.ResetChapters()
		m.syncMetaInputs()
		return m.metaStop(m.chapterStop(0) * btoi(len(m.p.Chapters) > 0)), true
	case "x", "delete", "backspace":
		if it.kind == mkChapter {
			m.p.RemoveChapter(m.p.Chapters[it.row])
			m.syncMetaInputs()
			return m.metaStop(min(m.sub, len(m.metaItems())-1)), true
		}
	case "enter", "right", "e":
		if it.kind == mkChapter {
			m.metaEdit = 1
			return m.refocus(), true
		}
	}
	return nil, false
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// metaLegend is the keys of the section, for the stop it is on.
func (m *model) metaLegend() []legend {
	m.clampMeta()
	if m.metaEdit > 0 {
		return []legend{{"tab", "start or title"}, {"⏎", "done"}, {"esc", "done"}, {"ctrl+c", "quit"}}
	}
	switch m.metaCur().kind {
	case mkToggle, mkCover:
		return []legend{{"space", "switch"}, {"↑↓", "move"}, {"⏎", "download"}, {"esc", "to the link"}, {"?", "help"}}
	case mkTag:
		return []legend{{"type", "edit"}, {"↑↓", "move"}, {"⏎", "download"}, {"esc", "to the link"}}
	case mkChapters:
		return []legend{{"a", "add chapter"}, {"r", "reset to the video's"}, {"↑↓", "move"}, {"esc", "to the link"}, {"?", "help"}}
	}
	return []legend{{"⏎", "edit"}, {"a", "add"}, {"x", "remove"}, {"r", "reset"}, {"↑↓", "move"}, {"esc", "to the link"}}
}

// metaBlock draws the section.
func (m *model) metaBlock(cw int) block {
	p, pal := m.p, m.pal
	var b block
	n := 0 // the item being drawn
	focused := func() bool { return m.focus == secMeta && m.sub == n }
	stop := func(i int) func() tea.Cmd { return func() tea.Cmd { return m.metaStop(i) } }
	mark := func(on bool) string {
		if on {
			return pal.brand().Render("› ")
		}
		return "  "
	}
	box := func(on bool) string {
		if on {
			return "[x]"
		}
		return "[ ]"
	}

	// The switch.
	label := "Write metadata"
	line := box(p.MetaOn && p.FFmpeg) + " " + label
	switch {
	case !p.FFmpeg:
		b.lines = append(b.lines, pal.chipStyle(false, focused(), true).Render(line))
		for _, l := range wrap(p.TagsTip(), cw) {
			b.lines = append(b.lines, pal.caution().Render(l))
		}
	case focused():
		b.lines = append(b.lines, pal.chipStyle(true, false, false).Render(" "+line+" "))
	default:
		b.lines = append(b.lines, pal.dimmed().Render(line))
	}
	b.hits = append(b.hits, hit{0, 0, ansi.StringWidth(line) + 2, 1, func() tea.Cmd {
		cmd := m.metaStop(0)
		m.toggleMeta()
		return cmd
	}})
	if !p.MetaOn || !p.FFmpeg {
		return b
	}
	n++

	lw := 13
	for _, f := range p.TagFields {
		y := len(b.lines)
		st := pal.dimmed()
		if focused() {
			st = pal.brand()
		}
		b.lines = append(b.lines, pad(st.Render(f.Label()), lw)+m.field(&m.tagIn[f], max(cw-lw, 8)))
		b.hits = append(b.hits, hit{0, y, cw, y + 1, stop(n)})
		n++
	}
	if p.TagCover {
		y := len(b.lines)
		line := box(p.Tags.Cover) + " Embed the thumbnail as cover art"
		if focused() {
			line = pal.chipStyle(true, false, false).Render(" " + line + " ")
		} else {
			line = pal.dimmed().Render(line)
		}
		b.lines = append(b.lines, line)
		i := n
		b.hits = append(b.hits, hit{0, y, cw, y + 1, func() tea.Cmd {
			cmd := m.metaStop(i)
			m.toggleCover()
			return cmd
		}})
		n++
	}
	if p.TagNote != "" {
		for _, l := range wrap(p.TagNote, cw) {
			b.lines = append(b.lines, pal.faint().Render(l))
		}
	}
	if !p.TagChapters {
		return b
	}
	y := len(b.lines)
	head := pal.dimmed().Render("Chapters")
	if focused() {
		head = pal.brand().Render("Chapters") + pal.faint().Render("  a add · r reset")
	}
	b.lines = append(b.lines, head)
	b.hits = append(b.hits, hit{0, y, cw, y + 1, stop(n)})
	n++
	if len(p.Chapters) == 0 {
		b.lines = append(b.lines, pal.faint().Render("No chapters."))
	}
	sw := 9
	for i := range p.Chapters {
		y := len(b.lines)
		num := pad(strconv.Itoa(i+1), 3)
		on := focused()
		if on {
			num = pal.brand().Render(num)
		} else {
			num = pal.faint().Render(num)
		}
		tw := max(cw-2-3-sw-1, 6)
		b.lines = append(b.lines, mark(on)+num+m.field(&m.chIn[i][0], sw)+" "+m.field(&m.chIn[i][1], tw))
		at := n
		b.hits = append(b.hits,
			hit{0, y, 2 + 3 + sw, y + 1, func() tea.Cmd { cmd := m.metaStop(at); m.metaEdit = 1; return tea.Batch(cmd, m.refocus()) }},
			hit{2 + 3 + sw, y, cw, y + 1, func() tea.Cmd { cmd := m.metaStop(at); m.metaEdit = 2; return tea.Batch(cmd, m.refocus()) }})
		n++
	}
	return b
}
