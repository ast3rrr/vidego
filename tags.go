package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/ast3rrr/vidego/internal/media"
)

// chRow is one chapter as the form edits it: its start as the user typed
// it, and the texts the view shows of it, computed when rows come or go.
type chRow struct {
	start, title string
	startLabel   string // "Chapter 2 start"
	titleLabel   string
	removeLabel  string
	placeholder  string // "Chapter 2": what an empty title becomes
}

// tagKeys name the tag inputs; they are keys, so they must not change.
var tagKeys = [...]string{"tag-title", "tag-artist", "tag-album", "tag-albumartist", "tag-genre", "tag-year", "tag-track", "tag-comment"}

// tagHints are what an empty tag input shows, where an example helps.
var tagHints = [...]string{"", "", "", "", "", "2024", "3 or 3/12", ""}

// loadTags prefills the tags from what the video says. The user's edits
// stay until the next load.
func (a *app) loadTags() {
	a.tags = media.DefaultMeta(a.info)
	a.setChapterRows(a.tags.Chapters)
	a.tags.Chapters = nil
}

// setChapterRows replaces the chapter rows.
func (a *app) setChapterRows(cs []media.Chapter) {
	a.chRows = make([]*chRow, len(cs))
	for i, c := range cs {
		a.chRows[i] = &chRow{start: media.FormatClock(c.Start), title: c.Title}
	}
	a.labelChapters()
}

// labelChapters gives every row the texts that carry its number.
func (a *app) labelChapters() {
	for i, r := range a.chRows {
		n := strconv.Itoa(i + 1)
		r.startLabel = "Chapter " + n + " start"
		r.titleLabel = "Chapter " + n + " title"
		r.removeLabel = "Remove chapter " + n
		r.placeholder = "Chapter " + n
	}
}

// addChapter adds a chapter after the last: half a minute on, or half way
// to the end of a short video.
func (a *app) addChapter() {
	var start time.Duration
	if n := len(a.chRows); n > 0 {
		last, err := media.ParseClock(a.chRows[n-1].start)
		if err != nil {
			last = 0
		}
		start = last + 30*time.Second
		if d := a.info.Duration; d > 0 && start >= d {
			start = (last + (d-last)/2).Round(time.Second)
			if start <= last {
				start = last + time.Second
			}
		}
	}
	a.chRows = append(a.chRows, &chRow{start: media.FormatClock(start)})
	a.labelChapters()
	a.revalidate(false)
}

func (a *app) removeChapter(r *chRow) {
	if i := slices.Index(a.chRows, r); i >= 0 {
		a.chRows = slices.Delete(a.chRows, i, i+1)
		a.labelChapters()
		a.revalidate(false)
	}
}

// resetChapters brings back the video's own chapters.
func (a *app) resetChapters() {
	a.setChapterRows(a.info.Chapters)
	a.revalidate(false)
}

// refreshTags works out what the current choice of containers can hold, for
// the section to offer: the fields, chapters and cover of at least one
// output, and a line on what the containers drop.
func (a *app) refreshTags() {
	var cs []media.Container
	if a.f.mode.WantsVideo() {
		cs = append(cs, a.f.vcont)
	}
	if a.f.mode == media.Separate || a.f.mode == media.AudioOnly {
		cs = append(cs, a.f.acont)
	}
	a.tagFields, a.tagCover, a.tagChapters = a.tagFields[:0], false, false
	var notes []string
	for _, c := range cs {
		s := c.MetaSupport()
		a.tagCover = a.tagCover || s.Cover
		a.tagChapters = a.tagChapters || s.Chapters
		if d := c.Drops(); d != "" && !slices.Contains(notes, d) {
			notes = append(notes, d)
		}
	}
	for _, f := range media.Fields() {
		for _, c := range cs {
			if c.MetaSupport().Has(f) {
				a.tagFields = append(a.tagFields, f)
				break
			}
		}
	}
	a.tagNote = strings.Join(notes, " ")
}

// buildTags reads the form into the request's Meta: nil unless writing
// metadata is on (and possible), and says what is wrong with a chapter's
// start in tagErr.
func (a *app) buildTags() {
	a.tagReq, a.tagErr = nil, ""
	if !a.tagsOn || !a.tools.FFmpeg {
		return
	}
	m := a.tags
	m.Chapters = nil
	for i, r := range a.chRows {
		d, err := media.ParseClock(r.start)
		if err != nil {
			if a.tagChapters && a.tagErr == "" {
				a.tagErr = fmt.Sprintf("Chapter %d: %s", i+1, err.Error())
			}
			continue
		}
		m.Chapters = append(m.Chapters, media.Chapter{Start: d, Title: r.title})
	}
	a.tagReq = &m
}

// tagsSection is the Metadata section: a switch in its header, and under it,
// while on, the fields the chosen containers keep, the cover, the chapters.
func (a *app) tagsSection(c *ui.Context, compact bool) {
	p := a.p
	changed := false
	canWrite := a.tools.FFmpeg
	on := &a.tagsOn
	if !canWrite {
		a.tagsDummy = false
		on = &a.tagsDummy
	}
	ui.Column(c).Gap(10).Children(func() {
		ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "Metadata").FontWeight(500).TextColor(p.dim)
			ui.Spacer(c)
			sw := ui.Switch(c, on).Label("Write metadata").Disabled(!canWrite)
			// The words beside the switch toggle it too.
			lb := ui.ButtonBase(c.Key("tagsword")).Disabled(!canWrite)
			var label ui.Element
			lb.Children(func() {
				label = ui.Text(c, "Write metadata").FontSize(12).TextColor(p.muted).SingleLine()
			})
			if canWrite {
				label.TextColor(p.dim)
			} else {
				sw.Tooltip(a.tagsTip)
				lb.Tooltip(a.tagsTip)
			}
			if sw.Changed() {
				changed = true
			}
			if lb.Clicked() && canWrite {
				a.tagsOn = !a.tagsOn
				changed = true
			}
		})
		if !a.tagsOn || !canWrite {
			return
		}
		per := 2
		if compact {
			per = 1
		}
		fs := a.tagFields
		for i := 0; i < len(fs); i += per {
			ui.Row(c).Gap(8).Children(func() {
				for j := i; j < i+per; j++ {
					if j >= len(fs) {
						ui.Box(c).Grow(1).Basis(0).MinWidth(0) // keeps the last cell as wide as the others
						continue
					}
					f := fs[j]
					ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(4).Children(func() {
						ui.Text(c, f.Label()).FontSize(11).TextColor(p.muted).SingleLine()
						if a.textBox(c, tagKeys[f], a.tags.Ptr(f), f.Label()+" tag", tagHints[f]) {
							changed = true
						}
					})
				}
			})
		}
		if a.tagCover {
			if ui.Checkbox(c, &a.tags.Cover, "Embed the thumbnail as cover art").Changed() {
				changed = true
			}
		}
		if a.tagNote != "" {
			ui.Text(c, a.tagNote).FontSize(11).TextColor(p.muted)
		}
		if a.tagChapters {
			if a.chaptersView(c) {
				changed = true
			}
		}
	})
	if changed {
		a.revalidate(true)
	}
}

// chaptersView is the list of chapters and the buttons under it. It reports
// an edit.
func (a *app) chaptersView(c *ui.Context) (changed bool) {
	p := a.p
	var gone *chRow
	ui.Column(c).Gap(8).Children(func() {
		ui.Text(c, "Chapters").FontSize(11).TextColor(p.muted).SingleLine()
		for _, r := range a.chRows {
			ui.Row(c.Key(r)).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Column(c).Width(80).Shrink(0).Children(func() {
					if a.textBox(c, "start", &r.start, r.startLabel, "0:00") {
						changed = true
					}
				})
				ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
					if a.textBox(c, "title", &r.title, r.titleLabel, r.placeholder) {
						changed = true
					}
				})
				if a.iconClick(c, icClose, r.removeLabel, "Remove this chapter", 28) {
					gone = r
				}
			})
		}
		if len(a.chRows) == 0 {
			ui.Text(c, "No chapters.").FontSize(12).TextColor(p.muted)
		}
		ui.Row(c).Gap(8).Children(func() {
			if a.smallButton(c, "Add chapter", "") {
				a.addChapter()
			}
			if a.smallButton(c, "Reset to the video's", "Bring back the chapters the video has") {
				a.resetChapters()
			}
		})
	})
	if gone != nil {
		a.removeChapter(gone)
	}
	return changed
}

// textBox is a text input in the look of the file name field, a little
// lower, as wide as what it is in. The label names it for assistive technology and the tester. It
// reports an edit.
func (a *app) textBox(c *ui.Context, key string, value *string, label, placeholder string) bool {
	p := a.p
	box := ui.Row(c).MinWidth(0).Height(34).PaddingX(12).Radius(radiusControl).Background(p.panel).Border(1, p.line2).AlignItems(ui.Center)
	var in ui.Element
	box.Children(func() {
		in = ui.TextInputBase(c.Key(key), value).Label(label).Placeholder(placeholder).PlaceholderColor(p.muted).FontSize(13).Grow(1).Shrink(1).MinWidth(0)
	})
	if in.Focused() {
		box.BorderColor(p.accent2)
	}
	return in.Changed()
}

// smallButton is a small outlined button with a text; tip may be "".
func (a *app) smallButton(c *ui.Context, label, tip string) bool {
	p := a.p
	b := ui.ButtonBase(c).Height(28).PaddingX(12).Radius(8).Border(1, p.line2).Background(p.btn).Shrink(0).Label(label).TextColor(p.fg)
	if tip != "" {
		b.Tooltip(tip)
	}
	hoverVeil(b, p.hover, 8)
	b.Children(func() {
		ui.Text(c, label).FontSize(12).FontWeight(500).SingleLine()
	})
	return b.Clicked()
}
