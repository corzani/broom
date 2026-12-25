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

func TestFitStaysInsideItsRoom(t *testing.T) {
	f, err := newFonts()
	if err != nil {
		t.Fatal(err)
	}
	long := "Free and complete megawad compatible with Doom II: 32 maps with original graphics"
	for _, w := range []weight{regular, semibold, display} {
		for _, track := range []float64{-1.2, 0, 1.6} {
			face := f.face(w, 17)
			whole := width(face, []rune(long), track)
			if got := fit(face, long, track, whole); got != long {
				t.Errorf("text that fits was cut to %q", got)
			}
			for _, room := range []float64{60, 200, 400} {
				got := fit(face, long, track, room)
				if n := width(face, []rune(got), track); n > room {
					t.Errorf("weight %d, track %v: %q is %.1f wide in a room of %.0f", w, track, got, n, room)
				}
				if len(got) < 7 || got[:3] != long[:3] {
					t.Errorf("room %.0f left only %q", room, got)
				}
			}
		}
	}
}
