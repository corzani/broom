package gui

import (
	"image/color"
	"image/png"
	"os"
	"testing"
)

// TestRasteriseDump writes a line of text to a file so the lettering can be looked at without a
// graphics card in the way. It is skipped unless a destination is asked for.
func TestRasteriseDump(t *testing.T) {
	dst := os.Getenv("BROOM_LABEL_DUMP")
	if dst == "" {
		t.Skip("set BROOM_LABEL_DUMP to a path to write the picture")
	}
	f, err := newFonts()
	if err != nil {
		t.Fatal(err)
	}
	img, _ := rasterise(f.face(display, 74), 74, "Freedoom Phase 2", color.RGBA{247, 245, 252, 255}, 0)
	out, err := os.Create(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	if err := png.Encode(out, img); err != nil {
		t.Fatal(err)
	}
}
