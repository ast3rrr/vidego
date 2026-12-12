package main

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"math/rand"
	"strings"
	"testing"
)

func TestDetectImages(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want imageMode
	}{
		{"plain", map[string]string{"TERM": "xterm-256color"}, imagesHalfBlocks},
		{"kitty", map[string]string{"TERM": "xterm-kitty"}, imagesKitty},
		{"kitty window", map[string]string{"KITTY_WINDOW_ID": "3"}, imagesKitty},
		{"ghostty term", map[string]string{"TERM": "xterm-ghostty"}, imagesKitty},
		{"ghostty program", map[string]string{"TERM_PROGRAM": "ghostty"}, imagesKitty},
		{"ghostty resources", map[string]string{"GHOSTTY_RESOURCES_DIR": "/x"}, imagesKitty},
		{"tmux in ghostty", map[string]string{"TERM_PROGRAM": "ghostty", "TMUX": "/tmp/t"}, imagesHalfBlocks},
		{"override none", map[string]string{"TERM": "xterm-kitty", "VIDEGO_TUI_IMAGES": "none"}, imagesNone},
		{"override kitty", map[string]string{"VIDEGO_TUI_IMAGES": "Kitty"}, imagesKitty},
		{"override blocks", map[string]string{"KITTY_WINDOW_ID": "1", "VIDEGO_TUI_IMAGES": "halfblocks"}, imagesHalfBlocks},
	}
	for _, c := range cases {
		if got := detectImages(func(k string) string { return c.env[k] }); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestFitCells(t *testing.T) {
	// 16:9 in a box of 32 cells wide: 32*9/16/2 = 9 rows.
	if c, r := fitCells(1600, 900, 32, 20); c != 32 || r != 9 {
		t.Errorf("16:9: got %dx%d", c, r)
	}
	// Too tall for the box: the height limits, the width follows.
	if c, r := fitCells(1600, 900, 80, 6); r != 6 || c != 21 {
		t.Errorf("limited by rows: got %dx%d", c, r)
	}
	if c, r := fitCells(0, 0, 10, 10); c != 0 || r != 0 {
		t.Errorf("empty: got %dx%d", c, r)
	}
}

func tiny() *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	img.SetNRGBA(0, 0, color.NRGBA{255, 0, 0, 255})
	img.SetNRGBA(1, 0, color.NRGBA{0, 255, 0, 255})
	img.SetNRGBA(0, 1, color.NRGBA{0, 0, 255, 255})
	img.SetNRGBA(1, 1, color.NRGBA{255, 255, 255, 255})
	return img
}

func TestHalfBlocks(t *testing.T) {
	// One cell of a solid picture: red above, red below.
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i+1], img.Pix[i+2] = 0, 0
	}
	got := halfBlocks(img, 2, 1)
	want := []string{"\x1b[38;2;255;0;0;48;2;255;0;0m▀▀\x1b[m"}
	if len(got) != 1 || got[0] != want[0] {
		t.Errorf("got %q, want %q", got, want)
	}
	// Two rows of two columns: a new color pair starts a new escape.
	two := image.NewNRGBA(image.Rect(0, 0, 2, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 2; x++ {
			c := color.NRGBA{0, 0, 255, 255}
			if y >= 2 {
				c = color.NRGBA{0, 255, 0, 255}
			}
			two.SetNRGBA(x, y, c)
		}
	}
	got = halfBlocks(two, 2, 2)
	if got[0] != "\x1b[38;2;0;0;255;48;2;0;0;255m▀▀\x1b[m" || got[1] != "\x1b[38;2;0;255;0;48;2;0;255;0m▀▀\x1b[m" {
		t.Errorf("got %q", got)
	}
}

func TestKittyCells(t *testing.T) {
	// Image 0x010203, two columns, two rows: the first diacritics are
	// U+0305 and U+030D.
	got := kittyCells(0x010203, 2, 2)
	want := []string{
		"\x1b[38;2;1;2;3m" + "\U0010EEEE̅̅" + "\U0010EEEE̅̍" + "\x1b[39m",
		"\x1b[38;2;1;2;3m" + "\U0010EEEE̍̅" + "\U0010EEEE̍̍" + "\x1b[39m",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

func TestKittySend(t *testing.T) {
	seq := kittySend(tiny(), 77, 3, 2)
	// A single chunk for a picture this small: graphics APC, the options,
	// then the base64 PNG, then ST. No reply is asked for (q=2).
	const head = "\x1b_Gf=100,q=2,i=77,U=1,c=3,r=2,a=T;"
	if !strings.HasPrefix(seq, head) || !strings.HasSuffix(seq, "\x1b\\") {
		t.Fatalf("unexpected escape %q", seq[:min(len(seq), 80)])
	}
	b64 := strings.TrimSuffix(strings.TrimPrefix(seq, head), "\x1b\\")
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		t.Fatal(err)
	}
	pic, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if b := pic.Bounds(); b.Dx() != 30 || b.Dy() != 40 {
		t.Errorf("the picture is %v, want 30x40 pixels", b)
	}
	if got := kittyDelete(77); got != "\x1b_Gq=2,i=77,d=I,a=d\x1b\\" {
		t.Errorf("delete: %q", got)
	}
}

func TestKittySendChunks(t *testing.T) {
	// A bigger picture goes in chunks of 4096 base64 bytes, all but the
	// last marked m=1.
	big := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	rng := rand.New(rand.NewSource(1))
	for i := range big.Pix {
		big.Pix[i] = byte(rng.Intn(256))
	}
	seq := kittySend(big, 5, 20, 10)
	parts := strings.Split(strings.TrimSuffix(seq, "\x1b\\"), "\x1b\\")
	if len(parts) < 2 {
		t.Fatalf("expected chunks, got %d", len(parts))
	}
	for i, p := range parts {
		if !strings.HasPrefix(p, "\x1b_G") {
			t.Fatalf("chunk %d: %q", i, p[:10])
		}
		more := strings.Contains(p[:strings.IndexByte(p, ';')], "m=1")
		if more != (i < len(parts)-1) {
			t.Errorf("chunk %d: m=1 is %v", i, more)
		}
	}
}

func TestKittyIDFitsColor(t *testing.T) {
	seen := map[int]bool{}
	for n := 0; n < 1000; n++ {
		id := kittyID(n)
		if id < 1 || id > 0xFFFFFF || seen[id] {
			t.Fatalf("id %d for %d", id, n)
		}
		seen[id] = true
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
