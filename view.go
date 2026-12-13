package main

import (
	"runtime"
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/netimage"

	"github.com/ast3rrr/vidego/internal/engine"
	"github.com/ast3rrr/vidego/internal/media"
)

const (
	barH          = 40
	sidebarW      = 320
	sidebarCompW  = 288
	compactBelow  = 940 // window widths under this use the compact layout
	thumbW        = 224
	thumbH        = 126
	pagePad       = 32
	pagePadCompat = 24
	heroFieldH    = 44
	heroFieldMax  = 560
	animFor       = 500 * time.Millisecond // how long after a change its transitions stay on
	copiedFor     = 1500 * time.Millisecond
)

// revealLabel names what showing a file in the system's file manager is
// called on this platform.
var revealLabel = func() string {
	switch runtime.GOOS {
	case "darwin":
		return "Show in Finder"
	case "windows":
		return "Show in Explorer"
	}
	return "Show in folder"
}()

// Motion. Content that appears slides up a little as it fades in; the link
// field glides between the middle of the window and the top; the downloads
// panel slides in from the right while the main column makes room.
var (
	appear = ui.ElementTransition{Duration: 220 * time.Millisecond, Enter: &ui.Motion{Y: 8}}
	rowIn  = ui.ElementTransition{Duration: 200 * time.Millisecond, Enter: &ui.Motion{Y: -6}}
	fadeIO = ui.ElementTransition{Duration: 180 * time.Millisecond, Enter: &ui.Motion{}, Exit: &ui.Motion{}}
	// What fills the page waits for the idle page's parts to leave.
	afterHero = ui.ElementTransition{Duration: 200 * time.Millisecond, Enter: &ui.Motion{}, AfterExits: true}
	// Layout transitions stay off while nothing changed, so that dragging
	// the window's edge is not smoothed into a lag.
	glide  = ui.ElementTransition{Duration: 320 * time.Millisecond, Ease: ui.EaseInOut}
	makeRm = ui.ElementTransition{Size: true, Duration: 280 * time.Millisecond, Ease: ui.EaseOut}
	slide  = ui.ElementTransition{
		Duration: 280 * time.Millisecond, Ease: ui.EaseOut,
		Enter: &ui.Motion{X: sidebarW, Opacity: 1},
		Exit:  &ui.Motion{X: sidebarW, Opacity: 1},
	}
)

// view builds the window. It allocates nothing of its own: every string and
// option list it shows was computed when its input changed.
func (a *app) view(c *ui.Context) {
	if a.dark(c.Theme().Dark) {
		c.SetTheme(darkTheme)
		a.p = &darkPal
	} else {
		c.SetTheme(lightTheme)
		a.p = &lightPal
	}
	bar := c.TitleBar()
	if a.testBar != (ui.TitleBar{}) {
		bar = a.testBar
	}
	w, h := c.Size()
	compact := w < compactBelow

	ui.Column(c).Fill().Children(func() {
		a.topBar(c, bar)
		if !a.tools.YTDLP {
			a.setupScreen(c, w, h-barH)
			return
		}
		// Layout changes animate for a moment after they happen.
		if idle := a.idle(); idle != a.stageIdle {
			a.stageIdle, a.stageAt = idle, c.Now()
		}
		if shown := len(a.jobs) > 0; shown != a.panelShown {
			a.panelShown, a.panelAt = shown, c.Now()
		}
		ui.Row(c.Key("page")).Grow(1).Shrink(1).Basis(0).AlignItems(ui.Stretch).Transition(appear).Children(func() {
			a.mainColumn(c, compact)
			if len(a.jobs) > 0 {
				a.downloads(c, compact)
			}
		})
		c.OnWindowShortcut(a.fetchMod, ui.KeyEnter, a.fetch)
		c.OnWindowShortcut(ui.Cmd, ui.KeyL, func() { a.urlH.SelectAll() })
		if a.probing {
			c.OnWindowShortcut(0, ui.KeyEscape, a.cancelProbe)
		}
	})
}

// recent reports whether a change at t is still moving, and has the view
// come back when it is over, so the transitions go off again.
func recent(c *ui.Context, t time.Time) bool {
	if t.IsZero() {
		return false
	}
	if d := c.Now().Sub(t); d < animFor {
		c.After(animFor - d)
		return true
	}
	return false
}

// topBar is the 40 px title bar the window leaves to the view: the app's
// name where the window controls are not, the tools' state at the other end.
func (a *app) topBar(c *ui.Context, bar ui.TitleBar) {
	p := a.p
	left, right := float32(16), float32(16)
	if bar.Left > 0 {
		left = bar.Left + 8
	}
	if bar.Right > 0 {
		right = bar.Right + 8
	}
	ui.Row(c).Height(max(bar.Height, barH)).Shrink(0).Padding(0, right, 0, left).Gap(8).AlignItems(ui.Center).
		Background(p.bg).BorderWidth(0, 0, 1, 0).BorderColor(p.line).DragWindow().Children(func() {
		logo(c, 22).TextColor(p.accent)
		ui.Text(c, "Vidego").Bold().SingleLine()
		if a.version != "" {
			ui.Text(c, a.version).FontSize(11).TextColor(p.muted).SingleLine()
		}
		if a.newVersion != "" && a.checkUpdates != nil {
			a.updateChip(c)
		}
		ui.Spacer(c)
		// Before yt-dlp is there the setup screen says what is missing.
		if a.tools.YTDLP {
			a.pill(c, a.toolsLine, "", p.muted, p.line2, "")
			if a.tools.FFmpeg {
				a.pill(c, "ffmpeg", icCheck, p.good, p.line2, "ffmpeg is installed: every format and conversion is available.")
			} else {
				a.ffmpegChip(c)
			}
			a.iconButton(c, icRefresh, "Check again", "Look for the tools again", 28, a.checkTools)
		}
		if p == &darkPal {
			a.iconButton(c, icSun, "Light theme", "Switch to the light theme", 28, a.toggleTheme)
		} else {
			a.iconButton(c, icMoon, "Dark theme", "Switch to the dark theme", 28, a.toggleTheme)
		}
	})
}

// mainColumn is the left side, one page in two states. Idle, the link field
// is the page's middle, under the app's mark. Once a link was fetched the
// field is at the top, and below it the skeleton of what is loading, then
// what was found and the footer to save it.
func (a *app) mainColumn(c *ui.Context, compact bool) {
	pad := float32(pagePad)
	if compact {
		pad = pagePadCompat
	}
	idle := a.idle()
	col := ui.Column(c.Key("main")).Grow(1).Shrink(1).Basis(0).MinWidth(0)
	if recent(c, a.panelAt) {
		col.Transition(makeRm)
	}
	col.Children(func() {
		if idle {
			ui.Box(c.Key("sp1")).Grow(1).Shrink(1).Basis(0)
			a.heroMark(c, pad)
		}
		a.fieldRow(c, pad, idle)
		if idle {
			a.heroHint(c, pad)
			ui.Box(c.Key("sp2")).Grow(1.25).Shrink(1).Basis(0)
			return
		}
		if a.fetchErr != "" {
			ui.Row(c.Key("err")).Gap(8).AlignItems(ui.Start).Margin(0, pad, 8, pad).Shrink(0).Transition(fadeIO).Children(func() {
				icon(c, icAlert, 14).TextColor(a.p.risk)
				ui.Text(c, a.fetchErr).FontSize(12).TextColor(a.p.risk).Grow(1).Shrink(1)
			})
		}
		ui.Column(c.Key("content")).Grow(1).Shrink(1).Basis(0).MinHeight(0).Transition(afterHero).Children(func() {
			if a.probing {
				a.skeleton(c, pad, compact)
				return
			}
			if a.Info == nil {
				return
			}
			ui.Column(c.Key("loaded")).Grow(1).Shrink(1).Basis(0).MinHeight(0).Transition(appear).Children(func() {
				ui.Scroll(c).Grow(1).Shrink(1).Basis(0).Children(func() {
					ui.Column(c).Gap(16).Padding(12, pad, 16, pad).Children(func() {
						a.hero(c, compact)
						a.streamSection(c)
						a.qualitySections(c)
						a.outputSection(c)
						a.tagsSection(c, compact)
					})
				})
				a.footer(c, pad, compact)
			})
		})
	})
}

// heroMark is the app's mark above the field, while it is the page's middle.
func (a *app) heroMark(c *ui.Context, pad float32) {
	p := a.p
	ui.Column(c.Key("mark")).Shrink(0).AlignItems(ui.Center).Gap(14).Margin(0, pad, 24, pad).Transition(fadeIO).Children(func() {
		ui.Box(c).Size(56, 56).Radius(16).Background(p.accentSoft).Center().Children(func() {
			logo(c, 38).TextColor(p.accent)
		})
		ui.Text(c, "Paste a link to get started").FontSize(20).Bold().TextAlign(ui.Center)
	})
}

// heroHint is what stands under the field: how links get in, or what went
// wrong with the last one.
func (a *app) heroHint(c *ui.Context, pad float32) {
	p := a.p
	ui.Column(c.Key("hint")).Shrink(0).AlignItems(ui.Center).Margin(14, pad, 0, pad).Transition(fadeIO).Children(func() {
		if a.fetchErr != "" {
			ui.Row(c).Gap(8).AlignItems(ui.Start).MaxWidth(heroFieldMax).Children(func() {
				icon(c, icAlert, 14).TextColor(p.risk)
				ui.Text(c, a.fetchErr).FontSize(12).TextColor(p.risk).Grow(1).Shrink(1)
			})
			return
		}
		ui.Text(c, "A copied YouTube link is picked up when you come back to the window.").FontSize(11).TextColor(p.muted).TextAlign(ui.Center).MaxWidth(heroFieldMax)
	})
}

// fieldRow is the link field: the same elements idle and not, so that it
// glides between the two places, and between sizes.
func (a *app) fieldRow(c *ui.Context, pad float32, idle bool) {
	p := a.p
	h, bh, maxW := float32(inputH), float32(32), float32(100000)
	top, bottom := float32(16), float32(0)
	if idle {
		h, bh, maxW, top, bottom = heroFieldH, 36, heroFieldMax, 0, 0
	}
	// Armed while idle and loading so that a change finds them on, and for a
	// moment after; at rest they are off, so dragging the window's edge is
	// not smoothed into a lag.
	anim := a.idle() || a.probing || recent(c, a.stageAt)
	row := ui.Row(c.Key("fieldrow")).Shrink(0).Justify(ui.Center).Margin(top, pad, bottom, pad)
	if anim {
		row.Transition(ui.ElementTransition{Position: true, Height: true, Duration: glide.Duration, Ease: glide.Ease})
	}
	row.Children(func() {
		box := ui.Row(c.Key("field")).Grow(1).Basis(0).MaxWidth(maxW).Height(h).Padding(0, 4, 0, 14).Gap(10).Radius(radiusControl).
			Background(p.panel).Border(1, p.line2).AlignItems(ui.Center)
		if anim {
			box.Transition(ui.ElementTransition{Position: true, Size: true, Duration: glide.Duration, Ease: glide.Ease})
		}
		var in ui.Element
		box.Children(func() {
			icon(c, icLink, 16).TextColor(p.muted)
			in = ui.TextInputBase(c.Key("url"), &a.url).Placeholder("Paste a YouTube link").PlaceholderColor(p.muted).Label("Video link").
				Grow(1).Shrink(1).MinWidth(0).OnSubmit(a.fetch).Bind(&a.urlH)
			if a.probing {
				ui.Spinner(c).Label("Loading")
			}
			a.fetchButton(c, bh, idle)
		})
		if in.Focused() {
			box.BorderColor(p.accent2)
		}
	})
}

// fetchButton is Fetch with its shortcut, which turns into Cancel (and Esc)
// while the link is being read.
func (a *app) fetchButton(c *ui.Context, h float32, idle bool) {
	p := a.p
	label, mod, glyph := "Fetch", a.fetchKey, true
	if a.probing {
		label, mod, glyph = "Cancel", "Esc", false
	}
	b := ui.ButtonBase(c.Key("go")).Height(h).PaddingX(14).Gap(10).Radius(8).Label(label).Shrink(0).Disabled(!a.toolsOK())
	switch {
	case idle:
		b.Background(p.accent).TextColor(p.onAccent)
		hoverVeil(b, ui.RGBA(255, 255, 255, 0.16), 8)
	default:
		b.Border(1, p.line2).Background(p.btn).TextColor(p.fg)
		hoverVeil(b, p.hover, 8)
	}
	b.Children(func() {
		ui.Text(c, label).FontWeight(700).SingleLine()
		ui.Row(c).Gap(1).AlignItems(ui.Center).Opacity(0.6).Children(func() {
			ui.Text(c, mod).FontSize(11).SingleLine()
			if glyph {
				icon(c, icReturn, 12)
			}
		})
	})
	if b.Clicked() {
		if a.probing {
			a.cancelProbe()
		} else {
			a.fetch()
		}
	}
}

// skeleton stands where the video's details will be, with the same blocks
// in the same places, pulsing softly while they load.
func (a *app) skeleton(c *ui.Context, pad float32, compact bool) {
	p := a.p
	bone := func(w, h float32) ui.Element {
		return ui.Box(c).Width(w).Height(h).Radius(6).Background(p.line).Shrink(0)
	}
	grow := func(h float32) ui.Element {
		return ui.Box(c).Height(h).Radius(6).Background(p.line).Grow(1).Basis(0).MinWidth(0)
	}
	chips := func(n int, w, h float32) {
		ui.Row(c).GapX(8).Children(func() {
			for i := 0; i < n; i++ {
				bone(w, h).Radius(radiusControl)
			}
		})
	}
	section := func(title float32, body func()) {
		ui.Column(c).Gap(10).Children(func() {
			bone(title, 12)
			body()
		})
	}
	col := ui.Column(c.Key("skeleton")).Grow(1).Shrink(1).Basis(0).MinHeight(0).Padding(12, pad, 0, pad).Gap(16).Transition(fadeIO)
	col.Opacity(0.55 + 0.45*col.Loop("pulse", 1400*time.Millisecond, ui.Bounce(ui.EaseInOut)))
	col.Children(func() {
		ui.Row(c).Gap(16).Padding(12).Radius(radiusCard).Background(p.panel).Border(1, p.line).AlignItems(ui.Stretch).Shrink(0).Children(func() {
			bone(thumbW, thumbH).Radius(8).Background(p.line)
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(8).Children(func() {
				grow(18)
				grow(18).MaxWidthPercent(60)
				bone(120, 12).Margin(4, 0, 0, 0)
				ui.Spacer(c)
				if !compact {
					ui.Row(c).Gap(8).Children(func() {
						for i := 0; i < 3; i++ {
							grow(48).Radius(radiusControl)
						}
					})
				}
			})
		})
		section(48, func() { chips(4, 112, chipH) })
		section(96, func() { chips(6, 76, chipH) })
		section(96, func() { chips(2, 160, chipH) })
		section(56, func() {
			ui.Row(c).Gap(8).Children(func() {
				for i := 0; i < 3; i++ {
					grow(48).Radius(8)
				}
			})
		})
	})
}

// hero is the card with the video's picture, title and numbers.
func (a *app) hero(c *ui.Context, compact bool) {
	p := a.p
	tiles := func() {
		ui.Row(c).Gap(8).Children(func() {
			a.statTile(c, "Best video", a.BestVideo)
			a.statTile(c, "Best audio", a.BestAudio)
			a.statTile(c, "Size", a.SizeText)
		})
	}
	card := ui.Column(c).Gap(12).Padding(12).Background(p.panel).Border(1, p.line).Radius(radiusCard).Shrink(0)
	card.Children(func() {
		ui.Row(c).Gap(16).AlignItems(ui.Stretch).Children(func() {
			a.thumb(c, a.Info.Thumbnail, thumbW, thumbH, 8, 480)
			ui.Column(c).Grow(1).Shrink(1).Basis(0).MinWidth(0).Gap(4).Children(func() {
				ui.Text(c, a.Info.Title).FontSize(18).Bold().MaxLines(2).LineHeight(1.25)
				if a.meta != "" {
					ui.Text(c, a.meta).FontSize(12).TextColor(p.muted).SingleLine()
				}
				if !compact {
					ui.Spacer(c)
					tiles()
				}
			})
		})
		if compact {
			tiles()
		}
	})
}

// thumb shows a video's picture, or a calm placeholder where there is none
// yet.
func (a *app) thumb(c *ui.Context, url string, w, h, radius float32, maxSide int) {
	p := a.p
	ph := ui.Box(c).Size(w, h).Radius(radius).Background(p.thumbBg).Shrink(0).Clip().Center()
	ph.Children(func() {
		logo(c, h/2.5).TextColor(p.line2)
		if url != "" {
			// Over the placeholder: the picture fades in once it came.
			netimage.Image(c, url, netimage.Options{MaxSide: maxSide, Placeholder: ui.RGBA(0, 0, 0, 0.004)}).Absolute().Top(0).Left(0).Size(w, h)
		}
	})
}

func (a *app) streamSection(c *ui.Context) {
	a.section(c, "Stream", "", func() {
		ui.Row(c).Wrap().GapX(8).GapY(8).Children(func() {
			for i := range a.ModeOpts {
				if a.chip(c, &a.ModeOpts[i], int(a.F.Mode) == i, false) {
					a.SetMode(i)
					a.save()
				}
			}
		})
	})
}

func (a *app) qualitySections(c *ui.Context) {
	p := a.p
	m := a.F.Mode
	if m.WantsVideo() {
		note := ""
		if !a.tools.FFmpeg && m == media.Muxed {
			note = "Higher qualities need ffmpeg to add the sound."
		}
		a.section(c, "Video quality", note, func() {
			ui.Row(c).Wrap().GapX(8).GapY(8).Children(func() {
				for gi := range a.Groups {
					if a.chip(c, &a.Groups[gi].ChipOpt, gi == a.GSel, false) {
						a.SetGroup(gi)
						a.save()
					}
				}
			})
			if a.GSel >= 0 && len(a.Groups[a.GSel].Fmts) > 1 {
				g := &a.Groups[a.GSel]
				ui.Row(c).Wrap().GapX(6).GapY(6).Margin(2, 0, 0, 0).Children(func() {
					for ci := range g.Fmts {
						if a.chip(c, &g.Fmts[ci].ChipOpt, ci == a.CSel, true) {
							a.SetVideo(g.Fmts[ci].F.ID)
							a.save()
						}
					}
				})
			}
		})
	}
	if m.WantsAudio() {
		a.section(c, "Audio quality", "", func() {
			if a.OwnAud {
				ui.Text(c, "The sound comes with this video.").FontSize(12).TextColor(p.muted)
				return
			}
			ui.Row(c).Wrap().GapX(8).GapY(8).Children(func() {
				for i := range a.AOpts {
					if a.chip(c, &a.AOpts[i].ChipOpt, i == a.ASel, false) {
						a.SetAudio(a.AOpts[i].F.ID)
						a.save()
					}
				}
			})
		})
	}
}

// outputSection is the row of selects: the container and codecs that apply
// to the chosen stream mode, each with its name above.
func (a *app) outputSection(c *ui.Context) {
	p := a.p
	m := a.F.Mode
	changed := false
	cell := func(label string, sel func()) {
		ui.Column(c).Grow(1).Basis(120).MinWidth(0).Gap(4).Children(func() {
			ui.Text(c, label).FontSize(11).TextColor(p.muted).SingleLine()
			sel()
		})
	}
	a.section(c, "Output", "", func() {
		ui.Row(c).Wrap().GapX(8).GapY(8).Children(func() {
			if m.WantsVideo() {
				l := "Container"
				if m == media.Separate {
					l = "Video container"
				}
				cell(l, func() { changed = optSelect(a, c, "vcont", &a.F.VCont, a.VContOpts, l) || changed })
			}
			if m == media.Separate || m == media.AudioOnly {
				l := "Container"
				if m == media.Separate {
					l = "Audio container"
				}
				cell(l, func() { changed = optSelect(a, c, "acont", &a.F.ACont, a.AContOpts, l) || changed })
			}
			if m.WantsVideo() {
				cell("Video codec", func() { changed = optSelect(a, c, "vcodec", &a.F.VCodec, a.VCodecOpts, "Video codec") || changed })
			}
			if m.WantsAudio() {
				cell("Audio codec", func() { changed = optSelect(a, c, "acodec", &a.F.ACodec, a.ACodecOpts, "Audio codec") || changed })
			}
		})
		if a.Reencode {
			ui.Text(c, reencodeMsg).FontSize(11).TextColor(p.muted)
		}
		if !a.tools.FFmpeg {
			ui.Row(c).Gap(6).AlignItems(ui.Start).Children(func() {
				icon(c, icAlert, 12).TextColor(p.warn)
				ui.Text(c, "Greyed-out options need ffmpeg. Hover one to see why.").FontSize(11).TextColor(p.muted).Grow(1).Shrink(1)
			})
		}
	})
	if changed {
		a.changed()
	}
}

// footer is pinned under the scrolling choices: the file name, the folder
// and the one primary button.
func (a *app) footer(c *ui.Context, pad float32, compact bool) {
	p := a.p
	changed := false
	ui.Column(c).Shrink(0).Gap(8).Padding(12, pad, 16, pad).Background(p.bg).BorderWidth(1, 0, 0, 0).BorderColor(p.line).Children(func() {
		if a.PlanErr != "" {
			ui.Row(c).Gap(8).AlignItems(ui.Start).Children(func() {
				icon(c, icAlert, 14).TextColor(p.risk)
				ui.Text(c, a.PlanErr).FontSize(12).TextColor(p.risk).Grow(1).Shrink(1)
			})
		} else if a.NeedFF {
			ui.Row(c).Gap(8).AlignItems(ui.Start).Children(func() {
				icon(c, icAlert, 14).TextColor(p.warn)
				ui.Text(c, a.FFWhy).FontSize(12).TextColor(p.warn).Grow(1).Shrink(1)
			})
		} else if a.dupRunning {
			ui.Row(c).Gap(8).AlignItems(ui.Start).Children(func() {
				icon(c, icDownload, 14).TextColor(p.muted)
				ui.Text(c, dupRunningMsg).FontSize(12).TextColor(p.muted).Grow(1).Shrink(1)
			})
		}
		nameField := func() {
			box := ui.Row(c).Grow(1).Basis(0).MinWidth(0).Height(inputH).PaddingX(14).Gap(6).Radius(radiusControl).Background(p.panel).Border(1, p.line2).AlignItems(ui.Center)
			var in ui.Element
			box.Children(func() {
				in = ui.TextInputBase(c.Key("name"), &a.Name).Label("File name").FontSize(13).Grow(1).Shrink(1).MinWidth(0)
				if in.Changed() {
					changed = true
				}
				if a.Ext != "" {
					ui.Text(c, a.Ext).FontSize(12).TextColor(p.muted).SingleLine().Shrink(0)
				}
			})
			if in.Focused() {
				box.BorderColor(p.accent2)
			}
		}
		folderMax := float32(220)
		if compact {
			folderMax = 132
		}
		folder := func() {
			b := ui.ButtonBase(c).Height(inputH).PaddingX(14).Gap(8).Radius(radiusControl).Border(1, p.line2).Background(p.btn).Shrink(1).MinWidth(0).MaxWidth(folderMax).
				Label("Folder").Tooltip(a.Dir).Disabled(a.pickFolder == nil)
			hoverVeil(b, p.hover, radiusControl)
			b.Children(func() {
				icon(c, icFolder, 16).TextColor(p.muted)
				ui.Text(c, a.dirText).FontSize(12).MaxLines(1).TruncateStart().Shrink(1)
			})
			if b.Clicked() {
				a.choose()
			}
		}
		button := func() {
			tip := ""
			switch {
			case a.NeedFF:
				tip = a.FFWhy
			case a.dupRunning:
				tip = dupRunningMsg
			}
			b := ui.PrimaryButton(c, "").Label("Download").Height(inputH).PaddingX(20).Gap(8).Shrink(0).
				Disabled(a.PlanErr != "" || a.NeedFF || a.dupRunning || !a.toolsOK())
			if tip != "" {
				b.Tooltip(tip)
			}
			b.Children(func() {
				icon(c, icDownload, 16)
				ui.Text(c, "Download").FontWeight(700).SingleLine()
			})
			if b.Clicked() {
				a.download()
			}
		}
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			nameField()
			folder()
			button()
		})
	})
	if changed {
		a.changed()
	}
	if a.askAgain {
		if ui.AlertDialog(c, &a.askAgain, "Download again?", a.againMsg, "Cancel", "Download Again") == 1 {
			a.startDownload()
		}
	}
}

// dupRunningMsg says why Download is off while the same download runs.
const dupRunningMsg = "This download is already running with these options."

// downloads is the panel at the right: every download of this run. It is
// only built while there is one, and slides in with the first.
func (a *app) downloads(c *ui.Context, compact bool) {
	p := a.p
	w := float32(sidebarW)
	if compact {
		w = sidebarCompW
	}
	ui.Column(c.Key("downloads")).Width(w).Shrink(0).Background(p.panel).BorderWidth(0, 0, 0, 1).BorderColor(p.line).Transition(slide).Children(func() {
		ui.Row(c).Padding(16, 20, 12, 20).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "Downloads").FontWeight(500)
			ui.Spacer(c)
			ui.Text(c, strconv.Itoa(len(a.jobs))).FontSize(12).TextColor(p.muted)
		})
		ui.Divider(c)
		ui.List(c, &a.jobList, len(a.jobs), func(i int) {
			a.jobRow(c, a.jobs[i])
		}).Grow(1).Shrink(1).Basis(0).Dividers(1, p.line).Gap(1)
	})
}

func (a *app) jobRow(c *ui.Context, j *job) {
	p := a.p
	row := ui.Row(c).Gap(12).Padding(12, 16).AlignItems(ui.Start).Transition(rowIn)
	row.Children(func() {
		a.thumb(c, j.thumb, 64, 36, 6, 160)
		ui.Column(c).Grow(1).Shrink(1).Basis(0).MinWidth(0).Gap(6).Children(func() {
			ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
				ui.Text(c, j.Names).FontSize(12).FontWeight(500).MaxLines(1).Grow(1).Shrink(1).MinWidth(0)
				if !j.Phase.Finished() {
					a.iconButton(c, icClose, "Cancel", "Cancel download", 24, func() { a.cancelJob(j) })
					return
				}
				if j.Phase == engine.Done && j.First != "" && a.reveal != nil {
					a.iconButton(c, icFolderOp, revealLabel, revealLabel, 24, func() { a.reveal(j.First) })
				}
				a.iconButton(c, icTrash, "Remove", "Remove from the list", 24, func() { a.removeJob(j) })
			})
			switch j.Phase {
			case engine.Downloading, engine.Processing:
				ui.Progress(c, j.Frac).Label("Progress").Height(4).Radius(2)
				ui.Text(c, j.Detail).FontSize(11).TextColor(p.muted).SingleLine()
			case engine.Queued:
				ui.Text(c, j.Detail).FontSize(11).TextColor(p.muted).SingleLine()
			default:
				col := p.muted
				switch j.Phase {
				case engine.Done:
					col = p.good
				case engine.Failed:
					col = p.risk
				}
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					a.dot(c, col)
					ui.Text(c, j.Word).FontSize(12)
					if j.Detail != "" && j.Phase == engine.Done {
						ui.Text(c, j.Detail).FontSize(11).TextColor(p.muted).SingleLine()
					}
				})
				if j.Phase == engine.Failed {
					ui.Text(c, j.Detail).FontSize(11).TextColor(p.muted).MaxLines(2).Tooltip(j.Detail)
				}
			}
		})
	})
}
