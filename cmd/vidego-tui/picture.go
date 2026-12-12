package main

import (
	"fmt"
	"image"

	tea "charm.land/bubbletea/v2"
)

// picture is the video's thumbnail. Bubble Tea draws it, with the best way
// the terminal has: kitty graphics, Sixel, iTerm2 images or half blocks.
type picture struct {
	mode imageMode
	seq  int         // the fetch the picture belongs to
	img  image.Image // nil until it came, or when there is none

	// The size of a cell in pixels, which gives the box its shape: 10×20
	// until the terminal tells (tea.ImageSupportMsg).
	cellW, cellH int
}

// thumbBox is the size in cells of the picture, and whether it stands above
// the video's text (a narrow terminal) rather than beside it.
func (m *model) thumbBox() (cols, rows int, stacked bool) {
	room := max(m.fw-2, 0)
	var maxCols, maxRows int
	if room >= 62 {
		maxCols, maxRows = min(max(room/3, 18), 36), 12
	} else {
		maxCols, maxRows, stacked = min(room, 32), 9, true
	}
	iw, ih := 16, 9
	if img := m.pic.img; img != nil {
		iw, ih = img.Bounds().Dx(), img.Bounds().Dy()
	}
	cw, ch := m.pic.cellW, m.pic.cellH
	if cw <= 0 || ch <= 0 {
		cw, ch = 10, 20
	}
	cols, rows = fitCells(iw, ih, cw, ch, maxCols, maxRows)
	return cols, rows, stacked
}

// gotPicture takes the thumbnail when it comes.
func (m *model) gotPicture(msg thumbMsg) {
	if msg.seq != m.pic.seq || msg.img == nil {
		return
	}
	m.pic.img = msg.img
}

// showing reports whether the picture is drawn over its box.
func (m *model) showing() bool { return m.pic.img != nil && m.pic.mode != imagesNone }

// placeImage is the picture at its box on screen: x, y in the body's lines
// at scroll, clipped to the body's rows. ok is false when nothing shows.
func (m *model) placeImage(spot imgSpot) (tea.Image, bool) {
	if !m.showing() || spot.w == 0 {
		return tea.Image{}, false
	}
	clip := image.Rect(0, m.bodyTop, m.fw, m.bodyTop+m.bodyH)
	return tea.Image{
		Image: m.pic.img,
		Key:   fmt.Sprintf("thumb-%d", m.pic.seq),
		X:     spot.x, Y: m.bodyTop + spot.y - m.scroll,
		Width: spot.w, Height: spot.h,
		Fit:  tea.FitContain,
		Clip: &clip,
	}, true
}
