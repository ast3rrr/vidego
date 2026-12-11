package main

import (
	"embed"
	"sync"

	"github.com/egoist/mygo/ui"
)

// fontFamily is the one family the whole UI uses: JetBrains Mono with the
// Nerd Font symbols, whose Material Design glyphs are the icons.
const fontFamily = "JetBrains Mono Nerd Font"

//go:embed assets/fonts/*.ttf
var fontFiles embed.FS

var fontOnce sync.Once

// registerFonts adds the three weights under one family, where the toolkit
// matches Regular, Medium and Bold by the weight each declares. It runs
// once, before the first window draws.
func registerFonts() {
	fontOnce.Do(func() {
		for _, w := range []string{"Regular", "Medium", "Bold"} {
			data, err := fontFiles.ReadFile("assets/fonts/JetBrainsMonoNerdFont-" + w + ".ttf")
			if err != nil {
				panic(err)
			}
			if err := ui.RegisterFont(data, fontFamily); err != nil {
				panic(err)
			}
		}
	})
}
