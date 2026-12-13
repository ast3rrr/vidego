package main

import (
	"github.com/ast3rrr/vidego/internal/pick"
	"github.com/egoist/mygo/ui"
)

// setupScreen is the whole window while yt-dlp is missing: how to get it,
// by hand or by the app. It goes by itself once a check finds yt-dlp, which
// happens when the window comes back to the front.
func (a *app) setupScreen(c *ui.Context, w, h float32) {
	p := a.p
	cw := min(520, w-48)
	ui.Scroll(c.Key("setup")).Grow(1).Shrink(1).Basis(0).Transition(appear).Children(func() {
		ui.Column(c).MinHeight(max(h, 0)).Center().Padding(24).Children(func() {
			ui.Column(c).Width(cw).Gap(16).Padding(24).Background(p.panel).Border(1, p.line).Radius(radiusCard).Children(func() {
				ui.Column(c).AlignItems(ui.Center).Gap(10).Children(func() {
					ui.Box(c).Size(48, 48).Radius(14).Background(p.accentSoft).Center().Children(func() {
						logo(c, 32).TextColor(p.accent)
					})
					ui.Text(c, "Almost ready").FontSize(20).Bold()
					ui.Text(c, "Vidego uses yt-dlp to read YouTube. Install it with your package manager, or let Vidego set it up.").
						FontSize(13).TextColor(p.dim).TextAlign(ui.Center).LineHeight(1.4)
				})
				a.installCommand(c, a.hints, a.hintOpts, "Install it yourself")
				if !a.tools.FFmpeg {
					ui.Text(c, "The command also installs ffmpeg. It is optional: it lets Vidego combine video and audio for higher qualities, and convert to MP3 and other formats.").
						FontSize(11).TextColor(p.muted).LineHeight(1.4)
				}
				ui.Divider(c)
				a.setupActions(c)
			})
		})
	})
}

// setupActions is the card's last part: the two ways on, or the progress of
// the one the app takes.
func (a *app) setupActions(c *ui.Context) {
	p := a.p
	if a.inst.running {
		a.installProgress(c)
		return
	}
	ui.Column(c).Gap(12).Children(func() {
		if a.inst.err != "" {
			a.installError(c)
		}
		if a.canYT && !a.tools.FFmpeg && a.canFF {
			ui.Checkbox(c, &a.ffAlso, "Also install ffmpeg (for combining and converting)")
		}
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			if a.canYT {
				label := "Set up for me"
				if a.inst.err != "" {
					label = "Try again"
				}
				b := ui.PrimaryButton(c, label).Height(inputH).PaddingX(20)
				if b.Clicked() {
					a.runInstall(a.ffAlso && a.canFF && !a.tools.FFmpeg)
				}
			}
			ui.Spacer(c)
			b := ui.Button(c, "I've installed it").Height(inputH).PaddingX(16)
			if !a.canYT {
				b.Background(p.accent).TextColor(p.onAccent).FontWeight(700).Border(0, p.accent)
			}
			if b.Clicked() {
				a.checkTools()
			}
		})
	})
}

// installProgress shows an install running: its step, a bar, and Cancel.
func (a *app) installProgress(c *ui.Context) {
	p := a.p
	ui.Column(c).Gap(10).Children(func() {
		ui.Text(c, a.inst.step).FontSize(12).TextColor(p.dim).SingleLine()
		ui.Progress(c, a.inst.frac).Label("Installing").Height(6).Radius(3)
		ui.Row(c).Children(func() {
			ui.Spacer(c)
			ui.Button(c, "Cancel").Height(30).OnClick(a.cancelInstall)
		})
	})
}

func (a *app) installError(c *ui.Context) {
	ui.Row(c).Gap(8).AlignItems(ui.Start).Children(func() {
		icon(c, icAlert, 14).TextColor(a.p.risk)
		ui.Text(c, a.inst.err).FontSize(12).TextColor(a.p.risk).Grow(1).Shrink(1)
	})
}

// installCommand is the command to paste in a terminal: chips to choose
// among the ways, the command in a block with Copy, and a word of caution.
func (a *app) installCommand(c *ui.Context, hs []installHint, opts []pick.ChipOpt, title string) {
	p := a.p
	h, ok := a.chosenHint(hs)
	ui.Column(c).Gap(10).Children(func() {
		ui.Text(c, title).FontWeight(500).TextColor(p.dim)
		if !ok {
			ui.Text(c, "Use your system's package manager to install it.").FontSize(12).TextColor(p.muted)
			return
		}
		if len(opts) > 1 {
			ui.Row(c).Wrap().GapX(6).GapY(6).Children(func() {
				for i := range opts {
					if a.chip(c, &opts[i], i == min(a.hintSel, len(opts)-1), true) {
						a.hintSel = i
					}
				}
			})
		}
		a.codeBlock(c, h.Command)
		if h.Note != "" {
			ui.Text(c, h.Note).FontSize(11).TextColor(p.muted).LineHeight(1.4)
		}
	})
}

// ffmpegChip is the top bar's "ffmpeg not found": it opens a popover with
// how to get ffmpeg.
func (a *app) ffmpegChip(c *ui.Context) {
	p := a.p
	b := ui.ButtonBase(c).Height(24).PaddingX(10).Gap(6).Radius(8).Border(1, p.warn).Label("ffmpeg not found").Tooltip(a.ffNotFound).TextColor(p.warn)
	hoverVeil(b, p.hover, 8)
	b.Children(func() {
		icon(c, icAlert, 12)
		ui.Text(c, "ffmpeg not found").FontSize(11).SingleLine()
	})
	if b.Clicked() {
		a.ffPop = !a.ffPop
	}
	ui.PopoverBase(c, b, &a.ffPop, func(panel ui.Element) {
		panel.AttachTo(b, ui.AnchorBottomRight, ui.AnchorTopRight).Margin(8, 0, 0, 0).Width(400).Padding(16).Gap(12).
			Radius(radiusCard).Background(p.panel2).Border(1, p.line2).Shadow(0, 8, 24, 0, ui.RGBA(0, 0, 0, 0.35))
		ui.Text(c, "ffmpeg is not installed").FontSize(15).Bold()
		ui.Text(c, "It is optional. With it, Vidego can combine video and audio for higher qualities, and convert to MP3 and other formats.").
			FontSize(12).TextColor(p.dim).LineHeight(1.4)
		if len(a.ffHints) > 0 {
			a.installCommand(c, a.ffHints, a.ffHintOpts, "In a terminal")
		}
		switch {
		case a.inst.running:
			a.installProgress(c)
		case a.canFF:
			if a.inst.err != "" {
				a.installError(c)
			}
			ui.Row(c).Children(func() {
				ui.Spacer(c)
				b := ui.PrimaryButton(c, "Install ffmpeg").Height(34).PaddingX(16)
				if b.Clicked() {
					a.runInstall(true)
				}
			})
		}
	})
}
