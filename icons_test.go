package main

import (
	"testing"

	"golang.org/x/image/font/sfnt"
)

// TestIconsInFont makes sure no icon is a missing-glyph box: every code
// point must have a glyph in all three weights.
func TestIconsInFont(t *testing.T) {
	for _, w := range []string{"Regular", "Medium", "Bold"} {
		data, err := fontFiles.ReadFile("assets/fonts/JetBrainsMonoNerdFont-" + w + ".ttf")
		if err != nil {
			t.Fatal(err)
		}
		f, err := sfnt.Parse(data)
		if err != nil {
			t.Fatal(err)
		}
		var buf sfnt.Buffer
		for _, s := range allIcons {
			r := []rune(s)[0]
			if g, err := f.GlyphIndex(&buf, r); err != nil || g == 0 {
				t.Errorf("%s: no glyph for U+%X", w, r)
			}
		}
	}
}
