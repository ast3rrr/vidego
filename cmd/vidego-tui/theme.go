package main

import (
	"image/color"

	"charm.land/lipgloss/v2"
)

// palette is the look, in the desktop app's colors, for a dark or a light
// terminal background.
type palette struct {
	dark                         bool
	fg, dim, muted, line         color.Color
	accent, onAccent, accentSoft color.Color
	good, risk, warn             color.Color
	chip                         color.Color // the face of a choice that is not chosen
}

func newPalette(dark bool) palette {
	ld := lipgloss.LightDark(dark)
	return palette{
		dark:       dark,
		fg:         ld(lipgloss.Color("#0A0A0A"), lipgloss.Color("#EBEBEB")),
		dim:        ld(lipgloss.Color("#4D4D4D"), lipgloss.Color("#B3B3B3")),
		muted:      ld(lipgloss.Color("#6B6B6B"), lipgloss.Color("#8A8A8A")),
		line:       ld(lipgloss.Color("#CACACA"), lipgloss.Color("#3A3A3A")),
		accent:     ld(lipgloss.Color("#995677"), lipgloss.Color("#E2B4CD")),
		onAccent:   ld(lipgloss.Color("#FFFFFF"), lipgloss.Color("#121212")),
		accentSoft: ld(lipgloss.Color("#EBD5E1"), lipgloss.Color("#3B2D36")),
		good:       ld(lipgloss.Color("#177A52"), lipgloss.Color("#8CE0B4")),
		risk:       ld(lipgloss.Color("#CF403D"), lipgloss.Color("#FF9B9B")),
		warn:       ld(lipgloss.Color("#94620F"), lipgloss.Color("#E8C48A")),
		chip:       ld(lipgloss.Color("#E4E4E4"), lipgloss.Color("#262626")),
	}
}

// Styles of the parts of the screen.
func (p palette) text() lipgloss.Style    { return lipgloss.NewStyle().Foreground(p.fg) }
func (p palette) dimmed() lipgloss.Style  { return lipgloss.NewStyle().Foreground(p.dim) }
func (p palette) faint() lipgloss.Style   { return lipgloss.NewStyle().Foreground(p.muted) }
func (p palette) title() lipgloss.Style   { return lipgloss.NewStyle().Foreground(p.fg).Bold(true) }
func (p palette) brand() lipgloss.Style   { return lipgloss.NewStyle().Foreground(p.accent).Bold(true) }
func (p palette) bad() lipgloss.Style     { return lipgloss.NewStyle().Foreground(p.risk) }
func (p palette) ok() lipgloss.Style      { return lipgloss.NewStyle().Foreground(p.good) }
func (p palette) caution() lipgloss.Style { return lipgloss.NewStyle().Foreground(p.warn) }

// chipStyle is a choice of a row: chosen, under the cursor, or unavailable.
func (p palette) chipStyle(chosen, cursor, off bool) lipgloss.Style {
	s := lipgloss.NewStyle()
	switch {
	case off && cursor:
		return s.Foreground(p.muted).Background(p.chip).Strikethrough(true).Underline(true)
	case off:
		return s.Foreground(p.muted).Faint(true).Strikethrough(true)
	case chosen:
		return s.Foreground(p.onAccent).Background(p.accent).Bold(true)
	case cursor:
		return s.Foreground(p.fg).Background(p.chip).Underline(true)
	}
	return s.Foreground(p.dim).Background(p.chip)
}
