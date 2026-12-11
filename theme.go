package main

import "github.com/egoist/mygo/ui"

// palette holds the design tokens shared with Filr and Daydreamr.
type palette struct {
	bg, panel, panel2 ui.Color
	line, line2       ui.Color
	fg, dim, muted    ui.Color
	accent, accent2   ui.Color
	accentSoft        ui.Color
	onAccent          ui.Color
	good, risk, warn  ui.Color
	hover             ui.Color // a faint veil for the hover look of custom controls
	thumbBg           ui.Color // behind a picture that has not come yet
	btn               ui.Color // the face of buttons and chips: a hair off the background
}

var (
	darkPal = palette{
		bg: ui.Hex("#121212"), panel: ui.Hex("#191919"), panel2: ui.Hex("#212121"),
		line: ui.Hex("#262626"), line2: ui.Hex("#3A3A3A"),
		fg: ui.Hex("#EBEBEB"), dim: ui.Hex("#B3B3B3"), muted: ui.Hex("#8A8A8A"),
		accent: ui.Hex("#E2B4CD"), accent2: ui.Hex("#B56F97"),
		accentSoft: ui.RGBA(226, 180, 205, 0.14), onAccent: ui.Hex("#121212"),
		good: ui.Hex("#8CE0B4"), risk: ui.Hex("#FF9B9B"), warn: ui.Hex("#E8C48A"),
		hover: ui.RGBA(255, 255, 255, 0.05), thumbBg: ui.Hex("#212121"), btn: ui.RGBA(255, 255, 255, 0.03),
	}
	lightPal = palette{
		bg: ui.Hex("#F5F5F5"), panel: ui.Hex("#FAFAFA"), panel2: ui.Hex("#FFFFFF"),
		line: ui.Hex("#E2E2E2"), line2: ui.Hex("#CACACA"),
		fg: ui.Hex("#0A0A0A"), dim: ui.Hex("#4D4D4D"), muted: ui.Hex("#6B6B6B"),
		accent: ui.Hex("#995677"), accent2: ui.Hex("#7D4560"),
		accentSoft: ui.RGBA(153, 86, 119, 0.12), onAccent: ui.Hex("#FFFFFF"),
		good: ui.Hex("#177A52"), risk: ui.Hex("#CF403D"), warn: ui.Hex("#94620F"),
		hover: ui.RGBA(0, 0, 0, 0.04), thumbBg: ui.Hex("#E8E8E8"), btn: ui.RGBA(0, 0, 0, 0.02),
	}
)

// themes are built once; the view picks one per frame by the system's
// appearance.
var darkTheme, lightTheme = makeTheme(true), makeTheme(false)

func makeTheme(dark bool) *ui.Theme {
	var t ui.Theme
	p := &lightPal
	if dark {
		t, p = *ui.DarkTheme(), &darkPal
	} else {
		t = *ui.LightTheme()
	}
	t.Background = p.bg
	t.Surface = p.panel
	t.SurfaceHover = p.panel2
	t.SurfacePressed = p.line
	t.Border = p.line2
	t.Text = p.fg
	t.TextMuted = p.muted
	t.Accent = p.accent
	t.AccentText = p.onAccent
	if dark {
		t.AccentHover = ui.Hex("#EBC6DA")
		t.AccentPressed = ui.Hex("#D09FBB")
		// Tooltips are dark panels with the foreground color, not light ones.
		t.Inverse, t.InverseText = p.panel2, p.fg
	} else {
		t.AccentHover = ui.Hex("#A8638A")
		t.AccentPressed = ui.Hex("#7D4560")
	}
	t.InactiveAccent = p.accent
	t.Danger = p.risk
	t.Warning = p.warn
	t.Success = p.good
	t.Selection = ui.RGBA(226, 180, 205, 0.28)
	if !dark {
		t.Selection = ui.RGBA(153, 86, 119, 0.25)
	}
	t.Focus = p.accent2
	t.Scrollbar = p.line2
	t.Radius = 10
	t.Spacing = 4
	t.FontSize = 13
	t.Font = fontFamily
	return &t
}
