package main

import (
	"github.com/ast3rrr/vidego/internal/pick"

	"github.com/egoist/mygo/ui"
)

// tagKeys name the tag inputs; they are keys, so they must not change.
var tagKeys = [...]string{"tag-title", "tag-artist", "tag-album", "tag-albumartist", "tag-genre", "tag-year", "tag-track", "tag-comment"}

// tagHints are what an empty tag input shows, where an example helps.
var tagHints = [...]string{"", "", "", "", "", "2024", "3 or 3/12", ""}

// tagsSection is the Metadata section: a switch in its header, and under it,
// while on, the fields the chosen containers keep, the cover, the chapters.
func (a *app) tagsSection(c *ui.Context, compact bool) {
	p := a.p
	changed := false
	canWrite := a.tools.FFmpeg
	on := &a.MetaOn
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
				a.MetaOn = !a.MetaOn
				changed = true
			}
		})
		if !a.MetaOn || !canWrite {
			return
		}
		per := 2
		if compact {
			per = 1
		}
		fs := a.TagFields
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
						if a.textBox(c, tagKeys[f], a.Tags.Ptr(f), f.Label()+" tag", tagHints[f]) {
							changed = true
						}
					})
				}
			})
		}
		if a.TagCover {
			if ui.Checkbox(c, &a.Tags.Cover, "Embed the thumbnail as cover art").Changed() {
				changed = true
			}
		}
		if a.TagNote != "" {
			ui.Text(c, a.TagNote).FontSize(11).TextColor(p.muted)
		}
		if a.TagChapters {
			if a.chaptersView(c) {
				changed = true
			}
		}
	})
	if changed {
		a.changed()
	}
}

// chaptersView is the list of chapters and the buttons under it. It reports
// an edit.
func (a *app) chaptersView(c *ui.Context) (changed bool) {
	p := a.p
	var gone *pick.ChRow
	ui.Column(c).Gap(8).Children(func() {
		ui.Text(c, "Chapters").FontSize(11).TextColor(p.muted).SingleLine()
		for _, r := range a.Chapters {
			ui.Row(c.Key(r)).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Column(c).Width(80).Shrink(0).Children(func() {
					if a.textBox(c, "start", &r.Start, r.StartLabel, "0:00") {
						changed = true
					}
				})
				ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
					if a.textBox(c, "title", &r.Title, r.TitleLabel, r.Placeholder) {
						changed = true
					}
				})
				if a.iconClick(c, icClose, r.RemoveLabel, "Remove this chapter", 28) {
					gone = r
				}
			})
		}
		if len(a.Chapters) == 0 {
			ui.Text(c, "No chapters.").FontSize(12).TextColor(p.muted)
		}
		ui.Row(c).Gap(8).Children(func() {
			if a.smallButton(c, "Add chapter", "") {
				a.AddChapter()
			}
			if a.smallButton(c, "Reset to the video's", "Bring back the chapters the video has") {
				a.ResetChapters()
			}
		})
	})
	if gone != nil {
		a.RemoveChapter(gone)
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
