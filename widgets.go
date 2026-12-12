package main

import (
	"github.com/ast3rrr/vidego/internal/pick"
	"github.com/egoist/mygo/ui"
)

// Control metrics from the design tokens.
const (
	radiusCard    = 14
	radiusControl = 10
	chipH         = 30
	chipSmallH    = 26
	inputH        = 40
)

// hoverVeil gives an element the hover look of a custom control: a faint
// veil over its face. It is drawn by the element's own Draw, which reads
// Hovered as it paints, so the pointer coming over does not run the view.
func hoverVeil(e ui.Element, veil ui.Color, radius float32) {
	e.Draw(func(p *ui.Painter, r ui.Rect) {
		if hovered(e) {
			p.Fill(r, veil, radius)
		}
	})
}

// hovered is e.Hovered for a Draw callback. The callback may run for the
// copy of an element that is leaving (a transition's Exit) after the pass
// that built it, which development builds of the toolkit report as a panic;
// such a copy is not hovered.
func hovered(e ui.Element) (h bool) {
	defer func() { _ = recover() }()
	return e.Hovered()
}

// chip is a pill that chooses one of a row: selected ones take the accent
// at a soft fill with the stronger accent as border, as the tokens say.
// Unavailable ones are dimmed, and still show their tooltip.
func (a *app) chip(c *ui.Context, o *pick.ChipOpt, selected, small bool) bool {
	p := a.p
	h, fs, px := float32(chipH), float32(13), float32(12)
	if small {
		h, fs, px = chipSmallH, 11, 10
	}
	b := ui.ButtonBase(c).Height(h).PaddingX(px).Radius(radiusControl).Border(1, p.line2).Background(p.btn).Disabled(o.Off)
	txt := p.fg
	if selected {
		b.BorderColor(p.accent2).Background(p.accentSoft)
		txt = p.accent
	} else if !o.Off {
		hoverVeil(b, p.hover, radiusControl)
	}
	b.TextColor(txt).AccessSelected(selected)
	if o.Tip != "" {
		b.Tooltip(o.Tip)
	}
	b.Children(func() {
		ui.Text(c, o.Label).FontSize(fs).SingleLine().FontWeight(500)
	})
	return b.Clicked()
}

// iconButton is a small square button with a glyph, named for assistive
// technology and the tester by label, and described by its tooltip.
func (a *app) iconButton(c *ui.Context, glyph, label, tip string, size float32, onClick func()) {
	p := a.p
	b := ui.ButtonBase(c).Size(size, size).Radius(8).Label(label).Tooltip(tip).TextColor(p.dim).OnClick(onClick)
	hoverVeil(b, p.hover, 8)
	b.Children(func() { icon(c, glyph, 16) })
}

// iconClick is iconButton for a view that must not allocate a function per
// frame: it reports the click instead of calling one.
func (a *app) iconClick(c *ui.Context, glyph, label, tip string, size float32) bool {
	p := a.p
	b := ui.ButtonBase(c).Size(size, size).Radius(8).Label(label).Tooltip(tip).TextColor(p.dim).Shrink(0)
	hoverVeil(b, p.hover, 8)
	b.Children(func() { icon(c, glyph, 16) })
	return b.Clicked()
}

// pill is a small read-only status chip of the top bar.
func (a *app) pill(c *ui.Context, text, glyph string, col ui.Color, border ui.Color, tip string) {
	p := a.p
	r := ui.Row(c).Height(24).PaddingX(10).Gap(6).Radius(8).Border(1, border).AlignItems(ui.Center).TextColor(p.muted)
	if tip != "" {
		r.Tooltip(tip)
	}
	r.Children(func() {
		if glyph != "" {
			icon(c, glyph, 12).TextColor(col)
		}
		ui.Text(c, text).FontSize(11).SingleLine().TextColor(col)
	})
}

// card is a bordered panel; rows given to it are divided by lines.
func (a *app) card(c *ui.Context) ui.Element {
	p := a.p
	return ui.Column(c).Background(p.panel).Border(1, p.line).Radius(radiusCard).Clip().Gap(1).Dividers(1, p.line)
}

// section is a titled group of controls, with an optional muted note at the
// right of the title.
func (a *app) section(c *ui.Context, title, note string, body func()) {
	p := a.p
	ui.Column(c).Gap(8).Children(func() {
		ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Text(c, title).FontWeight(500).TextColor(p.dim)
			if note != "" {
				ui.Text(c, note).FontSize(11).TextColor(p.muted).Grow(1).Shrink(1).TextAlign(ui.End)
			}
		})
		body()
	})
}

// statTile is a small muted label above a big number.
func (a *app) statTile(c *ui.Context, label, value string) {
	p := a.p
	ui.Column(c).Grow(1).Basis(0).MinWidth(0).Padding(6, 10).Radius(radiusControl).Background(p.bg).Border(1, p.line).Children(func() {
		ui.Text(c, label).FontSize(11).TextColor(p.muted).SingleLine()
		ui.Text(c, value).FontSize(14).Bold().SingleLine()
	})
}

// dot is a status dot; pair it with a word.
func (a *app) dot(c *ui.Context, col ui.Color) {
	ui.Box(c).Size(7, 7).Radius(4).Background(col).Shrink(0)
}

// optSelect is a compact select over options that may be unavailable:
// those show dimmed with a tooltip saying why, and cannot be chosen. It
// reports a new choice.
func optSelect[T comparable](a *app, c *ui.Context, key string, v *T, opts []pick.Opt[T], label string) bool {
	p := a.p
	sel := ui.SelectBase(c.Key(key), v)
	sel.Trigger.Label(label).Height(30).PaddingX(10).Gap(8).Radius(8).Border(1, p.line2).Background(p.btn).TextColor(p.fg)
	hoverVeil(sel.Trigger, p.hover, 8)
	sel.Trigger.Children(func() {
		ui.Text(c, pick.LabelOf(opts, *v)).FontSize(12).SingleLine().Grow(1)
		icon(c, icChevron, 14).TextColor(p.muted)
	})
	sel.Popup(func(panel ui.Element) {
		panel.AttachTo(sel.Trigger, ui.AnchorBottomRight, ui.AnchorTopRight).Margin(4, 0, 0, 0).MinWidth(200)
		panel.Padding(4).Radius(radiusControl).Background(p.panel2).Border(1, p.line2).Shadow(0, 8, 24, 0, ui.RGBA(0, 0, 0, 0.35)).Gap(2)
		for i := range opts {
			o := &opts[i]
			item := sel.Item(o.Val).Height(30).PaddingX(10).Radius(6).Gap(8).Disabled(o.Off).AlignItems(ui.Center)
			if o.Tip != "" {
				item.Tooltip(o.Tip)
			}
			if !o.Off && item.Highlighted() {
				item.Background(p.accentSoft)
			}
			item.Children(func() {
				ui.Text(c, o.Label).FontSize(12).SingleLine().Grow(1)
				if o.Val == *v {
					icon(c, icCheck, 14).TextColor(p.accent)
				}
			})
		}
	})
	return sel.Trigger.Changed()
}

// codeBlock is a command in a mono block with a Copy button.
func (a *app) codeBlock(c *ui.Context, cmd string) {
	p := a.p
	ui.Row(c).Gap(10).Padding(8, 8, 8, 14).Radius(radiusControl).Background(p.panel2).Border(1, p.line2).AlignItems(ui.Center).Children(func() {
		ui.Text(c, cmd).FontSize(12).Grow(1).Shrink(1).MinWidth(0).LineHeight(1.4)
		a.copyButton(c, cmd)
	})
}

// copyButton puts text on the clipboard and says "Copied" for a moment.
func (a *app) copyButton(c *ui.Context, text string) {
	p := a.p
	done := !a.copiedAt.IsZero() && c.Now().Sub(a.copiedAt) < copiedFor
	label, glyph := "Copy", icCopy
	if done {
		label, glyph = "Copied", icCheck
		c.After(copiedFor - c.Now().Sub(a.copiedAt))
	}
	b := ui.ButtonBase(c).Height(28).PaddingX(10).Gap(6).Radius(8).Border(1, p.line2).Background(p.btn).Shrink(0).Label(label).TextColor(p.fg)
	if done {
		b.TextColor(p.good)
	} else {
		hoverVeil(b, p.hover, 8)
	}
	b.Children(func() {
		icon(c, glyph, 14)
		ui.Text(c, label).FontSize(12).FontWeight(500).SingleLine()
	})
	if b.Clicked() {
		now := c.Now()
		c.WriteClipboardThen(text, func(err error) {
			if err == nil {
				a.copiedAt = now
			}
		})
	}
}

// updateChip says a newer version is out; it opens the update window, which
// shows what changed and installs it.
func (a *app) updateChip(c *ui.Context) {
	p := a.p
	b := ui.ButtonBase(c).Height(24).PaddingX(10).Gap(6).Radius(8).Background(p.accentSoft).TextColor(p.accent).
		Label("Update to " + a.newVersion).Tooltip("A new version of Vidego is out. Click to see what changed and install it.").OnClick(a.checkUpdates)
	b.Children(func() {
		icon(c, icDownload, 12)
		ui.Text(c, a.newVersion).FontSize(11).SingleLine()
	})
}
