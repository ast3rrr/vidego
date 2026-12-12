package main

import (
	"context"
	"fmt"
	"image"
	_ "image/jpeg" // thumbnails come as JPEG
	_ "image/png"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	_ "golang.org/x/image/webp" // and as WebP
)

// imageMode is how the thumbnail is drawn: Bubble Tea's pick for the
// terminal, a protocol the user forced, or no picture.
type imageMode int

const (
	imagesAuto       imageMode = iota // Bubble Tea asks the terminal
	imagesKitty                       // kitty graphics: kitty, Ghostty
	imagesSixel                       // Sixel: foot, xterm, WezTerm, Windows Terminal
	imagesITerm2                      // iTerm2 inline images: iTerm2, WezTerm
	imagesHalfBlocks                  // colored half blocks: any terminal with colors
	imagesNone                        // no picture
)

func (m imageMode) String() string {
	return [...]string{"auto", "kitty", "sixel", "iterm2", "halfblocks", "none"}[m]
}

// kittyTerminals are terminals, by TERM_PROGRAM, that draw kitty images
// placed with Unicode placeholders but that Bubble Tea doesn't know to,
// since it trusts only kitty and Ghostty with them. Rex runs Ghostty's
// terminal engine.
var kittyTerminals = []string{"rex"}

// detectImages picks how to draw pictures before the program starts.
// VIDEGO_TUI_IMAGES (kitty, sixel, iterm2, halfblocks or none) overrides
// everything. A terminal of kittyTerminals gets kitty graphics, unless a
// multiplexer stands between it and the program. Anything else is left to
// Bubble Tea, which asks the terminal.
func detectImages(getenv func(string) string) imageMode {
	if m, ok := forcedImages(getenv("VIDEGO_TUI_IMAGES")); ok {
		return m
	}
	if getenv("TMUX") == "" && getenv("STY") == "" &&
		slices.Contains(kittyTerminals, strings.ToLower(strings.TrimSpace(getenv("TERM_PROGRAM")))) {
		return imagesKitty
	}
	return imagesAuto
}

// forcedImages reads a value of VIDEGO_TUI_IMAGES.
func forcedImages(v string) (imageMode, bool) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "kitty":
		return imagesKitty, true
	case "sixel":
		return imagesSixel, true
	case "iterm2", "iterm":
		return imagesITerm2, true
	case "halfblocks", "half-blocks", "blocks":
		return imagesHalfBlocks, true
	case "none", "off":
		return imagesNone, true
	}
	return imagesAuto, false
}

// protocol is the Bubble Tea option that forces the mode's protocol, nil for
// auto and none.
func (m imageMode) protocol() tea.ProgramOption {
	p := map[imageMode]tea.ImageProtocol{imagesKitty: tea.ImageProtocolKitty, imagesSixel: tea.ImageProtocolSixel,
		imagesITerm2: tea.ImageProtocolITerm2, imagesHalfBlocks: tea.ImageProtocolHalfBlocks}[m]
	if p == tea.ImageProtocolAuto {
		return nil
	}
	return tea.WithImageProtocol(p)
}

// fitCells is the size in cells of a picture of iw×ih pixels shown as large
// as fits in maxCols×maxRows, keeping its shape, where a cell is cw×ch
// pixels.
func fitCells(iw, ih, cw, ch, maxCols, maxRows int) (cols, rows int) {
	if iw <= 0 || ih <= 0 || cw <= 0 || ch <= 0 || maxCols <= 0 || maxRows <= 0 {
		return 0, 0
	}
	cols = maxCols
	rows = (2*cols*ih*cw + iw*ch) / (2 * iw * ch) // rounded cols*ih*cw / (iw*ch)
	if rows > maxRows {
		rows = maxRows
		cols = (2*rows*iw*ch + ih*cw) / (2 * ih * cw)
	}
	return max(min(cols, maxCols), 1), max(rows, 1)
}

// fetchImage downloads and decodes a picture: JPEG, PNG or WebP.
func fetchImage(ctx context.Context, c *http.Client, url string) (image.Image, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("picture: %s", resp.Status)
	}
	img, _, err := image.Decode(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, err
	}
	return cropBars(img), nil
}

// cropBars removes the black bars YouTube puts above and below a 16:9
// picture it shows in a 4:3 frame, so the thumbnail fills its box. A picture
// without such bars comes back as it is.
func cropBars(img image.Image) image.Image {
	b := img.Bounds()
	if b.Dy() < 20 || b.Dx() < 20 {
		return img
	}
	dark := func(y int) bool {
		for x := b.Min.X; x < b.Max.X; x += 2 {
			r, g, bl, _ := img.At(x, y).RGBA()
			if (r+g+bl)/3 > 0x1400 { // above about 8% of full brightness
				return false
			}
		}
		return true
	}
	top, bottom := b.Min.Y, b.Max.Y
	for top < bottom && dark(top) {
		top++
	}
	for bottom > top && dark(bottom-1) {
		bottom--
	}
	cut := (top - b.Min.Y) + (b.Max.Y - bottom)
	if cut*100 < b.Dy()*8 || (bottom-top)*2 < b.Dy() { // under 8% is noise; over half is not bars
		return img
	}
	type sub interface {
		SubImage(image.Rectangle) image.Image
	}
	if s, ok := img.(sub); ok {
		return s.SubImage(image.Rect(b.Min.X, top, b.Max.X, bottom))
	}
	return img
}
