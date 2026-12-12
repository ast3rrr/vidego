package main

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg" // thumbnails come as JPEG
	_ "image/png"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi/kitty"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // and as WebP
)

// imageMode is how the thumbnail is drawn.
type imageMode int

const (
	imagesHalfBlocks imageMode = iota // colored half blocks: works in any terminal with colors
	imagesKitty                       // kitty graphics with Unicode placeholders
	imagesNone                        // no picture
)

func (m imageMode) String() string {
	return [...]string{"halfblocks", "kitty", "none"}[m]
}

// detectImages picks the best way to draw a picture from the environment:
// VIDEGO_TUI_IMAGES (kitty, halfblocks or none) overrides the guess. Kitty
// and Ghostty draw pictures made of Unicode placeholders; a terminal
// multiplexer would have to pass the graphics through, so there it is half
// blocks.
func detectImages(getenv func(string) string) imageMode {
	switch strings.ToLower(strings.TrimSpace(getenv("VIDEGO_TUI_IMAGES"))) {
	case "kitty":
		return imagesKitty
	case "halfblocks", "half-blocks", "blocks":
		return imagesHalfBlocks
	case "none", "off":
		return imagesNone
	}
	if getenv("TMUX") != "" || strings.HasPrefix(getenv("TERM"), "screen") {
		return imagesHalfBlocks
	}
	term, prog := getenv("TERM"), strings.ToLower(getenv("TERM_PROGRAM"))
	switch {
	case getenv("KITTY_WINDOW_ID") != "",
		getenv("GHOSTTY_RESOURCES_DIR") != "",
		term == "xterm-kitty", term == "xterm-ghostty",
		prog == "ghostty":
		return imagesKitty
	}
	return imagesHalfBlocks
}

// fitCells is the size in cells of a picture of iw×ih pixels shown as large
// as fits in maxCols×maxRows, keeping its shape. A cell is about twice as
// tall as it is wide.
func fitCells(iw, ih, maxCols, maxRows int) (cols, rows int) {
	if iw <= 0 || ih <= 0 || maxCols <= 0 || maxRows <= 0 {
		return 0, 0
	}
	cols = maxCols
	rows = (cols*ih + iw) / (2 * iw) // rounded: height in cells is width*ih/iw/2
	if rows > maxRows {
		rows = maxRows
		cols = (rows*2*iw + ih/2) / ih
	}
	return max(cols, 1), max(rows, 1)
}

// scaled draws img into w×h pixels.
func scaled(img image.Image, w, h int) *image.NRGBA {
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, img.Bounds(), draw.Src, nil)
	return dst
}

// halfBlocks draws img in cols×rows cells: every cell is a "▀" whose
// foreground is the upper pixel and background the lower one.
func halfBlocks(img image.Image, cols, rows int) []string {
	px := scaled(img, cols, rows*2)
	lines := make([]string, rows)
	var b strings.Builder
	for y := 0; y < rows; y++ {
		b.Reset()
		var fg, bg color.NRGBA
		first := true
		for x := 0; x < cols; x++ {
			t, u := px.NRGBAAt(x, 2*y), px.NRGBAAt(x, 2*y+1)
			if first || t != fg || u != bg {
				fmt.Fprintf(&b, "\x1b[38;2;%d;%d;%d;48;2;%d;%d;%dm", t.R, t.G, t.B, u.R, u.G, u.B)
				fg, bg, first = t, u, false
			}
			b.WriteString("▀")
		}
		b.WriteString("\x1b[m")
		lines[y] = b.String()
	}
	return lines
}

// kittyID is the ID of the n-th picture sent to the terminal. It fits the 24
// bits of a foreground color, which is where placeholders carry it.
func kittyID(n int) int { return 1 + (n*7919)%0xFFFFFE }

// kittySend is the escape that sends img to the terminal as image id, to be
// shown in cols×rows cells by the placeholders of kittyCells. It places the
// image virtually, so nothing appears until a placeholder does, and asks for
// no reply (q=2), which the program would otherwise read as typing.
func kittySend(img image.Image, id, cols, rows int) string {
	var buf bytes.Buffer
	_ = kitty.EncodeGraphics(&buf, scaled(img, cols*10, rows*20), &kitty.Options{
		Action:           kitty.TransmitAndPut,
		ID:               id,
		Quiet:            2,
		Format:           kitty.PNG,
		Transmission:     kitty.Direct,
		VirtualPlacement: true,
		Columns:          cols,
		Rows:             rows,
		Chunk:            true,
	})
	return buf.String()
}

// kittyDelete is the escape that removes image id and frees its memory.
func kittyDelete(id int) string {
	o := kitty.Options{Action: kitty.Delete, Delete: kitty.DeleteID, DeleteResources: true, ID: id, Quiet: 2}
	var buf bytes.Buffer
	_ = kitty.EncodeGraphics(&buf, nil, &o)
	return buf.String()
}

// kittyCells is the text that makes image id appear: per row, a placeholder
// (U+10EEEE) for each cell with the diacritics of its row and column, in
// the 24-bit foreground color that names the image.
func kittyCells(id, cols, rows int) []string {
	fg := fmt.Sprintf("\x1b[38;2;%d;%d;%dm", id>>16&0xFF, id>>8&0xFF, id&0xFF)
	lines := make([]string, rows)
	var b strings.Builder
	for r := 0; r < rows; r++ {
		b.Reset()
		b.WriteString(fg)
		for c := 0; c < cols; c++ {
			b.WriteRune(kitty.Placeholder)
			b.WriteRune(kitty.Diacritic(r))
			b.WriteRune(kitty.Diacritic(c))
		}
		b.WriteString("\x1b[39m")
		lines[r] = b.String()
	}
	return lines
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
