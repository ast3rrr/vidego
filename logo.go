package main

import (
	_ "embed"

	"github.com/egoist/mygo/ui"
)

// The Vidego mark: a V cut in two, the streams of a video coming down
// into one file. assets/logo/icon.svg is the app icon made from it
// (resources/icon.png is that SVG rendered at 1024 pixels).
//
//go:embed assets/logo/mark.svg
var markSVG []byte

var mark = ui.MustParseSVG(markSVG)

// logo draws the mark at size, in the color it inherits.
func logo(c *ui.Context, size float32) ui.Element {
	return ui.Icon(c, mark).Size(size, size)
}
