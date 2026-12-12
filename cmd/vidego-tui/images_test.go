package main

import (
	"image"
	"image/color"
	"testing"
)

func TestDetectImages(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want imageMode
	}{
		{"nothing known", map[string]string{"TERM": "xterm-256color"}, imagesAuto},
		// kitty and Ghostty stay with Bubble Tea, which picks kitty graphics.
		{"kitty", map[string]string{"TERM": "xterm-kitty"}, imagesAuto},
		{"ghostty", map[string]string{"TERM_PROGRAM": "ghostty"}, imagesAuto},
		{"rex", map[string]string{"TERM_PROGRAM": "rex"}, imagesKitty},
		{"rex in tmux", map[string]string{"TERM_PROGRAM": "rex", "TMUX": "/tmp/t"}, imagesAuto},
		{"rex in screen", map[string]string{"TERM_PROGRAM": "rex", "STY": "1.x"}, imagesAuto},
		{"override kitty", map[string]string{"VIDEGO_TUI_IMAGES": " Kitty "}, imagesKitty},
		{"override sixel", map[string]string{"VIDEGO_TUI_IMAGES": "sixel"}, imagesSixel},
		{"override iterm2", map[string]string{"VIDEGO_TUI_IMAGES": "iterm2"}, imagesITerm2},
		{"override blocks in rex", map[string]string{"TERM_PROGRAM": "rex", "VIDEGO_TUI_IMAGES": "halfblocks"}, imagesHalfBlocks},
		{"override none", map[string]string{"VIDEGO_TUI_IMAGES": "none"}, imagesNone},
		{"unknown override", map[string]string{"VIDEGO_TUI_IMAGES": "what"}, imagesAuto},
	}
	for _, c := range cases {
		got := detectImages(func(k string) string { return c.env[k] })
		if got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
		if (got.protocol() == nil) != (got == imagesAuto || got == imagesNone) {
			t.Errorf("%s: a protocol is forced only when one is chosen", c.name)
		}
	}
}

func TestFitCells(t *testing.T) {
	// 16:9 in a box 32 cells wide, cells of 10×20 pixels: 32*9/16/2 = 9 rows.
	if c, r := fitCells(1600, 900, 10, 20, 32, 20); c != 32 || r != 9 {
		t.Errorf("16:9: got %dx%d", c, r)
	}
	// Too tall for the box: the height limits, the width follows.
	if c, r := fitCells(1600, 900, 10, 20, 80, 6); r != 6 || c != 21 {
		t.Errorf("limited by rows: got %dx%d", c, r)
	}
	// Square cells make the box half as wide for the same rows.
	if c, r := fitCells(1600, 900, 10, 10, 80, 6); r != 6 || c != 11 {
		t.Errorf("square cells: got %dx%d", c, r)
	}
	if c, r := fitCells(0, 0, 10, 20, 10, 10); c != 0 || r != 0 {
		t.Errorf("empty: got %dx%d", c, r)
	}
}

func TestCropBars(t *testing.T) {
	// 40 wide, 30 tall: 5 black rows above and below a bright picture.
	img := image.NewNRGBA(image.Rect(0, 0, 40, 30))
	for y := 0; y < 30; y++ {
		for x := 0; x < 40; x++ {
			c := color.NRGBA{200, 100, 50, 255}
			if y < 5 || y >= 25 {
				c = color.NRGBA{0, 0, 0, 255}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	if b := cropBars(img).Bounds(); b != image.Rect(0, 5, 40, 25) {
		t.Errorf("bars not cropped: %v", b)
	}
	// A picture that is dark all over is not bars.
	black := image.NewNRGBA(image.Rect(0, 0, 40, 30))
	if b := cropBars(black).Bounds(); b != black.Bounds() {
		t.Errorf("black picture cropped: %v", b)
	}
	// Two dark rows are noise, not bars.
	img2 := image.NewNRGBA(image.Rect(0, 0, 40, 30))
	for i := range img2.Pix {
		img2.Pix[i] = 255
	}
	for x := 0; x < 40; x++ {
		img2.SetNRGBA(x, 0, color.NRGBA{0, 0, 0, 255})
	}
	if b := cropBars(img2).Bounds(); b != img2.Bounds() {
		t.Errorf("one dark row cropped: %v", b)
	}
}
